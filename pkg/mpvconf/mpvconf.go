package mpvconf

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var reValidMpvOptionKey = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

const (
	ManagedAnchorBegin = "# >>> mpvhub-managed-begin (managed by mpvhub, do not edit inside) >>>"
	ManagedAnchorEnd   = "# <<< mpvhub-managed-end <<<"
	ManagedRelPath     = ".mpvhub/managed.mpv.conf"
	ManagedIncludeLine = `include="~~/.mpvhub/managed.mpv.conf"`
)

// ParsedEntry represents one key=value option line parsed from an mpv.conf file.
type ParsedEntry struct {
	Key          string `json:"key"`
	Value        string `json:"value"`
	Line         int    `json:"line"`    // 1-based line number
	Profile      string `json:"profile"` // "" or "default" for top-level
	InsideAnchor bool   `json:"insideAnchor,omitempty"`
	AfterAnchor  bool   `json:"afterAnchor,omitempty"`
}

// ProfileBlock represents a conditional [profile] block inside managed.mpv.conf.
type ProfileBlock struct {
	Name    string            `json:"name"`
	Options map[string]string `json:"options"`
}

// ShaderWhen restricts when a shader or preset is active using a safe declarative 1D height interval.
// Arbitrary mpv profile-cond Lua expressions are strictly forbidden.
type ShaderWhen struct {
	MinHeight int `json:"minHeight,omitempty"` // inclusive lower bound (>0)
	MaxHeight int `json:"maxHeight,omitempty"` // inclusive upper bound (>0)
}

// ShaderEntry describes one stage-ordered GLSL shader contributed by an enabled plugin.
type ShaderEntry struct {
	Path  string      `json:"path"`            // e.g. "~~/shaders/fsrcnnx.glsl"
	Stage string      `json:"stage"`           // pre-scale | chroma-upscale | luma-upscale | post-scale | sharpen
	Order int         `json:"order,omitempty"` // deterministic sub-ordering within the same stage
	When  *ShaderWhen `json:"when,omitempty"`  // optional 1D height guard
}

// ShaderPresetL10n provides optional localized display text for a shader preset.
type ShaderPresetL10n struct {
	Label string `json:"label,omitempty"`
}

// ShaderPreset defines one selectable shader chain preset for multi-tier shader packs (e.g. Anime4K).
type ShaderPreset struct {
	ID      string                      `json:"id"`
	Label   string                      `json:"label"`
	L10n    map[string]ShaderPresetL10n `json:"l10n,omitempty"`
	Default bool                        `json:"default,omitempty"`
	When    *ShaderWhen                 `json:"when,omitempty"`
	Shaders []ShaderEntry               `json:"shaders"`
}

// ShaderStageRank returns the canonical GLSL rendering pipeline execution rank.
func ShaderStageRank(stage string) int {
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "pre-scale":
		return 10
	case "chroma-upscale":
		return 20
	case "luma-upscale":
		return 30
	case "post-scale":
		return 40
	case "sharpen":
		return 50
	default:
		return 60
	}
}

// PluginPatch holds declarative mpv.conf overrides and stage-ordered GLSL shaders contributed by one enabled plugin.
type PluginPatch struct {
	PluginID string            `json:"pluginId"`
	Options  map[string]string `json:"options,omitempty"`
	Shaders  []ShaderEntry     `json:"shaders,omitempty"`
}

// ManagedState is the declarative source of truth used to deterministically regenerate
// ~~/.mpvhub/managed.mpv.conf from scratch on every commit.
type ManagedState struct {
	GlobalOptions map[string]string `json:"globalOptions"`
	PluginPatches []PluginPatch     `json:"pluginPatches,omitempty"`
	Profiles      []ProfileBlock    `json:"profiles,omitempty"`
}

func isManagedIncludeValue(val string) bool {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(val), `\`, "/"))
	return norm == ManagedRelPath || strings.HasSuffix(norm, "/"+ManagedRelPath)
}

func findAnchorLineRange(lines []string) (int, int, bool) {
	beginIdx := -1
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == ManagedAnchorBegin {
			beginIdx = i
		} else if trim == ManagedAnchorEnd && beginIdx >= 0 {
			return beginIdx, i, true
		}
	}
	return -1, -1, false
}

func findPairedAnchorMask(lines []string) []bool {
	mask := make([]bool, len(lines))
	beginIdx := -1
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == ManagedAnchorBegin {
			beginIdx = i
		} else if trim == ManagedAnchorEnd && beginIdx >= 0 {
			for j := beginIdx; j <= i; j++ {
				mask[j] = true
			}
			beginIdx = -1
		}
	}
	return mask
}

// ParseMpvConf parses user or managed mpv.conf lines cleanly, tracking active [profile] sections,
// whether each option sits inside a paired managed anchor block or after the last top-level managed
// include, and 1-based line numbers (stripping optional UTF-8 BOM before parsing line 1).
func ParseMpvConf(raw []byte) ([]ParsedEntry, FileFormat) {
	norm, fmtInfo := DetectFormat(raw)
	lines := strings.Split(norm, "\n")
	anchorMask := findPairedAnchorMask(lines)
	var out []ParsedEntry
	curProfile := ""
	lastManagedIncludeLine := 0

	for idx, line := range lines {
		inAnchor := anchorMask[idx]
		trim := strings.TrimSpace(line)
		if trim == ManagedAnchorBegin || trim == ManagedAnchorEnd {
			continue
		}
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if strings.HasPrefix(trim, "[") {
			if end := strings.IndexByte(trim, ']'); end > 1 {
				prof := strings.TrimSpace(trim[1:end])
				if prof == "default" {
					curProfile = ""
				} else {
					curProfile = prof
				}
				continue
			}
		}
		key, val := parseOptionLineRaw(strings.TrimLeft(line, " \t"))
		if key == "" {
			continue
		}
		lineNum := idx + 1
		isTopLevelManagedInc := curProfile == "" && strings.EqualFold(key, "include") && isManagedIncludeValue(val)
		if isTopLevelManagedInc {
			lastManagedIncludeLine = lineNum
		}
		out = append(out, ParsedEntry{
			Key:          key,
			Value:        val,
			Line:         lineNum,
			Profile:      curProfile,
			InsideAnchor: inAnchor,
		})
	}
	if lastManagedIncludeLine > 0 {
		for i := range out {
			if !out[i].InsideAnchor && out[i].Line > lastManagedIncludeLine {
				out[i].AfterAnchor = true
			}
		}
	}
	return out, fmtInfo
}

func parseOptionLineRaw(trim string) (string, string) {
	eq := strings.IndexByte(trim, '=')
	if eq > 0 {
		rawKey := strings.TrimPrefix(strings.TrimSpace(trim[:eq]), "--")
		rest := strings.TrimLeft(trim[eq+1:], " \t")
		if strings.HasPrefix(rest, "%") {
			if p2 := strings.IndexByte(rest[1:], '%'); p2 > 0 {
				if n, err := strconv.Atoi(rest[1 : 1+p2]); err == nil && n >= 0 {
					start := 1 + p2 + 1
					if start+n <= len(rest) {
						return rawKey, rest[start : start+n]
					}
				}
			}
		}
	}
	cleaned := stripInlineComment(trim)
	if cleaned == "" {
		return "", ""
	}
	return splitOptionLine(cleaned)
}

func stripInlineComment(line string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch ch {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return strings.TrimSpace(line[:i])
			}
		}
	}
	return strings.TrimSpace(line)
}

func splitOptionLine(line string) (string, string) {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		// Bare flag option (e.g. "deband" or "no-osc")
		k := strings.TrimPrefix(strings.TrimSpace(line), "--")
		if strings.HasPrefix(k, "no-") && len(k) > 3 {
			return k[3:], "no"
		}
		return k, "yes"
	}
	k := strings.TrimPrefix(strings.TrimSpace(line[:eq]), "--")
	v := strings.TrimSpace(line[eq+1:])
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		v = v[1 : len(v)-1]
	}
	return k, v
}

// MountManagedAnchor ensures user mpv.conf contains the isolated anchored block with a
// mandatory [default] scope reset header before include="~~/.mpvhub/managed.mpv.conf",
// guaranteeing trailing user [profile] blocks NEVER swallow the include.
// Uses strict full-line anchor pairing (ignoring comment-quoted or orphaned markers) and
// preserves all untouched user content, UTF-8 BOM, and CRLF/LF endings byte-for-byte.
func MountManagedAnchor(existingRaw []byte) []byte {
	norm, fmtInfo := DetectFormat(existingRaw)
	anchorLines := []string{
		ManagedAnchorBegin,
		"[default]",
		ManagedIncludeLine,
		ManagedAnchorEnd,
	}
	anchorBlock := strings.Join(anchorLines, "\n")

	lines := strings.Split(norm, "\n")
	var updated string
	if beginIdx, endIdx, found := findAnchorLineRange(lines); found {
		outLines := make([]string, 0, len(lines)-(endIdx-beginIdx+1)+len(anchorLines))
		outLines = append(outLines, lines[:beginIdx]...)
		outLines = append(outLines, anchorLines...)
		outLines = append(outLines, lines[endIdx+1:]...)
		updated = strings.Join(outLines, "\n")
	} else {
		trimmed := strings.TrimRight(norm, "\n")
		if trimmed == "" {
			updated = anchorBlock + "\n"
		} else {
			updated = trimmed + "\n\n" + anchorBlock + "\n"
		}
	}
	if !strings.HasSuffix(updated, "\n") {
		updated += "\n"
	}
	return ApplyFormat(updated, fmtInfo)
}

const maxShaderHeight = int(^uint(0) >> 1)

type stagedShader struct {
	pluginID string
	entry    ShaderEntry
}

type boundedShader struct {
	s  stagedShader
	lo int
	hi int
}

func sortStagedShaders(list []stagedShader) {
	sort.Slice(list, func(i, j int) bool {
		ri, rj := ShaderStageRank(list[i].entry.Stage), ShaderStageRank(list[j].entry.Stage)
		if ri != rj {
			return ri < rj
		}
		if list[i].entry.Order != list[j].entry.Order {
			return list[i].entry.Order < list[j].entry.Order
		}
		if list[i].pluginID != list[j].pluginID {
			return list[i].pluginID < list[j].pluginID
		}
		return list[i].entry.Path < list[j].entry.Path
	})
}

func shaderChainKey(list []stagedShader) string {
	var sb strings.Builder
	for _, x := range list {
		sb.WriteString(x.entry.Path)
		sb.WriteByte('\x00')
	}
	return sb.String()
}

func renderPluginPatchesSection(b *strings.Builder, pluginPatches []PluginPatch) ([]stagedShader, error) {
	if len(pluginPatches) == 0 {
		return nil, nil
	}
	patches := append([]PluginPatch(nil), pluginPatches...)
	sort.Slice(patches, func(i, j int) bool { return patches[i].PluginID < patches[j].PluginID })
	var allShaders []stagedShader
	for _, p := range patches {
		if len(p.Options) == 0 && len(p.Shaders) == 0 {
			continue
		}
		pid := strings.TrimSpace(p.PluginID)
		if pid == "" || hasControlChar(p.PluginID) {
			return nil, fmt.Errorf("invalid plugin id %q in managed config", p.PluginID)
		}
		if len(p.Options) > 0 {
			if err := writeSortedOptionLines(b, fmt.Sprintf("# --- Plugin: %s ---\n", pid), p.Options, fmt.Sprintf("plugin %s option", pid)); err != nil {
				return nil, err
			}
		}
		for _, sh := range p.Shaders {
			sh.Path = strings.TrimSpace(sh.Path)
			sh.Stage = strings.TrimSpace(sh.Stage)
			if sh.Path == "" {
				continue
			}
			if hasControlChar(sh.Stage) {
				return nil, fmt.Errorf("plugin %s shader stage %q contains control chars", pid, sh.Stage)
			}
			allShaders = append(allShaders, stagedShader{pluginID: pid, entry: sh})
		}
	}
	return allShaders, nil
}

func writeSortedOptionLines(b *strings.Builder, header string, opts map[string]string, errPrefix string) error {
	b.WriteString(header)
	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		line, err := formatMpvOptionLine(k, opts[k])
		if err != nil {
			return fmt.Errorf("%s %q: %w", errPrefix, k, err)
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return nil
}

func partitionStagedShaders(allShaders []stagedShader) ([]boundedShader, []stagedShader, []int, bool, error) {
	var bounded []boundedShader
	var uncond []stagedShader
	hasCond := false
	breakSet := map[int]bool{1: true}
	for _, item := range allShaders {
		lo, hi := 1, maxShaderHeight
		if item.entry.When != nil {
			if item.entry.When.MinHeight > 0 {
				lo = item.entry.When.MinHeight
			}
			if item.entry.When.MaxHeight > 0 {
				hi = item.entry.When.MaxHeight
			}
		}
		if lo > hi {
			return nil, nil, nil, false, fmt.Errorf("plugin %s shader %q has empty height range [%d,%d]", item.pluginID, item.entry.Path, lo, hi)
		}
		bounded = append(bounded, boundedShader{s: item, lo: lo, hi: hi})
		if lo == 1 && hi == maxShaderHeight {
			uncond = append(uncond, item)
			continue
		}
		hasCond = true
		breakSet[lo] = true
		if hi < maxShaderHeight {
			breakSet[hi+1] = true
		}
	}
	sortStagedShaders(uncond)
	pts := make([]int, 0, len(breakSet))
	for p := range breakSet {
		pts = append(pts, p)
	}
	sort.Ints(pts)
	return bounded, uncond, pts, hasCond, nil
}

func writeShaderAppendLine(b *strings.Builder, item stagedShader, op string) error {
	line, err := formatMpvOptionLine(op, item.entry.Path)
	if err != nil {
		return fmt.Errorf("plugin %s shader %q: %w", item.pluginID, item.entry.Path, err)
	}
	b.WriteString(line)
	b.WriteByte('\n')
	return nil
}

func writeShaderMetaComment(b *strings.Builder, item stagedShader) {
	stage := item.entry.Stage
	if stage == "" {
		stage = "post-scale"
	}
	fmt.Fprintf(b, "# shader: %s [%s:%d]\n", item.pluginID, stage, item.entry.Order)
}

func renderUnconditionalShaders(b *strings.Builder, uncond []stagedShader) error {
	if len(uncond) == 0 {
		return nil
	}
	b.WriteString("# --- Shader Pipeline ---\n")
	for _, item := range uncond {
		writeShaderMetaComment(b, item)
		if err := writeShaderAppendLine(b, item, "glsl-shaders-append"); err != nil {
			return err
		}
	}
	b.WriteByte('\n')
	return nil
}

func shaderTierCondition(segLo, segHi int) string {
	switch {
	case segLo <= 1 && segHi < maxShaderHeight:
		return fmt.Sprintf("height > 0 and height <= %d", segHi)
	case segLo > 1 && segHi == maxShaderHeight:
		return fmt.Sprintf("height >= %d", segLo)
	default:
		return fmt.Sprintf("height >= %d and height <= %d", segLo, segHi)
	}
}

func renderShaderTierProfile(b *strings.Builder, tierIdx, segLo, segHi int, active, uncond []stagedShader, uncondPaths map[string]bool) error {
	fmt.Fprintf(b, "[mpvhub-shaders-tier-%d]\n", tierIdx)
	fmt.Fprintf(b, "profile-cond=%s\n", shaderTierCondition(segLo, segHi))
	b.WriteString("profile-restore=copy\n")
	// NEVER emit bare glsl-shaders="" here: that would wipe user custom glsl-shaders-append
	// entries from mpv.conf. Instead, remove each baseline unconditional managed shader right
	// before re-appending it at its exact 5-stage slot so user custom shaders survive entering
	// and exiting the tier via profile-restore=copy without duplicating unconditional shaders.
	removed := make(map[string]bool, len(uncondPaths))
	for _, item := range active {
		writeShaderMetaComment(b, item)
		if uncondPaths[item.entry.Path] && !removed[item.entry.Path] {
			if err := writeShaderAppendLine(b, item, "glsl-shaders-remove"); err != nil {
				return err
			}
			removed[item.entry.Path] = true
		}
		if err := writeShaderAppendLine(b, item, "glsl-shaders-append"); err != nil {
			return err
		}
	}
	for _, u := range uncond {
		if removed[u.entry.Path] {
			continue
		}
		if err := writeShaderAppendLine(b, u, "glsl-shaders-remove"); err != nil {
			return err
		}
		removed[u.entry.Path] = true
	}
	b.WriteByte('\n')
	return nil
}

func renderShaderPipelineSection(b *strings.Builder, allShaders []stagedShader) error {
	if len(allShaders) == 0 {
		return nil
	}
	bounded, uncond, pts, hasCond, err := partitionStagedShaders(allShaders)
	if err != nil {
		return err
	}
	if err := renderUnconditionalShaders(b, uncond); err != nil {
		return err
	}
	if !hasCond {
		return nil
	}
	// Partition the positive height axis into strictly disjoint contiguous intervals and emit
	// deterministic [mpvhub-shaders-tier-N] profiles for each interval that differs from baseline.
	baseKey := shaderChainKey(uncond)
	uncondPaths := make(map[string]bool, len(uncond))
	for _, u := range uncond {
		uncondPaths[u.entry.Path] = true
	}
	tierIdx := 0
	for i := 0; i < len(pts); i++ {
		segLo := pts[i]
		segHi := maxShaderHeight
		if i+1 < len(pts) {
			segHi = pts[i+1] - 1
		}
		if segLo > segHi {
			continue
		}
		var active []stagedShader
		for _, bs := range bounded {
			if bs.lo <= segLo && bs.hi >= segHi {
				active = append(active, bs.s)
			}
		}
		sortStagedShaders(active)
		if shaderChainKey(active) == baseKey {
			continue
		}
		tierIdx++
		if err := renderShaderTierProfile(b, tierIdx, segLo, segHi, active, uncond, uncondPaths); err != nil {
			return err
		}
	}
	if tierIdx > 0 {
		// Immediately reset mpv parser scope back to [default] so Global Managed Options
		// and any subsequent mpv.conf lines are NEVER swallowed by [mpvhub-shaders-tier-N].
		b.WriteString("[default]\n\n")
	}
	return nil
}

func renderGlobalOptionsSection(b *strings.Builder, opts map[string]string) error {
	if len(opts) == 0 {
		return nil
	}
	b.WriteString("# --- Global Managed Options ---\n")
	keys := make([]string, 0, len(opts))
	for k, v := range opts {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		line, err := formatMpvOptionLine(k, opts[k])
		if err != nil {
			return fmt.Errorf("global option %q: %w", k, err)
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return nil
}

func renderProfilesSection(b *strings.Builder, profiles []ProfileBlock) error {
	if len(profiles) == 0 {
		return nil
	}
	profs := append([]ProfileBlock(nil), profiles...)
	sort.Slice(profs, func(i, j int) bool { return profs[i].Name < profs[j].Name })
	emittedUserProfile := false
	for _, pr := range profs {
		if strings.TrimSpace(pr.Name) == "" || len(pr.Options) == 0 {
			continue
		}
		if hasControlChar(pr.Name) || strings.ContainsAny(pr.Name, "[]") {
			return fmt.Errorf("invalid profile name %q", pr.Name)
		}
		header := fmt.Sprintf("[%s]\n", strings.TrimSpace(pr.Name))
		if err := writeSortedOptionLines(b, header, pr.Options, fmt.Sprintf("profile %s option", pr.Name)); err != nil {
			return err
		}
		emittedUserProfile = true
	}
	if emittedUserProfile {
		// Reset scope back to [default] so user lines below the mpv.conf include anchor are never swallowed.
		b.WriteString("[default]\n")
	}
	return nil
}

// RenderManagedMpvConf deterministically regenerates ~~/.mpvhub/managed.mpv.conf from scratch
// in strict precedence order:
//  1. Enabled plugin baseline patches (PluginPatches)
//  2. Cross-plugin stage-ordered GLSL shader pipeline (pre-scale -> chroma-upscale -> luma-upscale -> post-scale -> sharpen)
//  3. Global user-managed options (GlobalOptions ALWAYS win over plugin baselines!)
//  4. Conditional [profile] blocks
//
// Returns an error if any key, value, plugin ID, shader ref, or profile name contains invalid characters
// or control characters (such as \r or \n) that could inject arbitrary mpv config lines.
func RenderManagedMpvConf(state ManagedState) ([]byte, error) {
	var b strings.Builder
	b.WriteString("# Auto-generated by mpvhub (deterministic declarative output)\n")
	b.WriteString("# Manual edits here will be overwritten on next mpvhub commit; put custom rules in mpv.conf.\n\n")

	allShaders, err := renderPluginPatchesSection(&b, state.PluginPatches)
	if err != nil {
		return nil, err
	}
	if err := renderShaderPipelineSection(&b, allShaders); err != nil {
		return nil, err
	}
	if err := renderGlobalOptionsSection(&b, state.GlobalOptions); err != nil {
		return nil, err
	}
	if err := renderProfilesSection(&b, state.Profiles); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

// formatMpvOptionLine validates key/value and formats an mpv.conf option line safely.
// Note: mpv.conf does NOT support \" escaping inside double quotes (verified on mpv 0.37),
// so values containing quotes, '#', leading/trailing whitespace, or leading '%' use mpv's
// native fixed-length %<byte-len>%<value> syntax which round-trips unambiguously.
func formatMpvOptionLine(k, v string) (string, error) {
	key := strings.TrimSpace(k)
	if !reValidMpvOptionKey.MatchString(key) {
		return "", fmt.Errorf("invalid mpv option key %q", k)
	}
	if hasControlChar(v) {
		return "", fmt.Errorf("mpv option value for %q contains disallowed control characters", key)
	}
	if strings.EqualFold(key, "slang") || strings.EqualFold(key, "alang") {
		norm, err := ValidateLangList(v)
		if err != nil {
			return "", fmt.Errorf("invalid %s value: %w", key, err)
		}
		v = norm
	}
	if strings.ContainsAny(v, "\"'#") || v != strings.TrimSpace(v) || strings.HasPrefix(v, "%") {
		return fmt.Sprintf("%s=%%%d%%%s", key, len(v), v), nil
	}
	if strings.ContainsAny(v, " \t") {
		return fmt.Sprintf(`%s="%s"`, key, v), nil
	}
	return fmt.Sprintf("%s=%s", key, v), nil
}

var reShaderMetaComment = regexp.MustCompile(`^# shader:\s+(\S+)\s+\[([a-z-]+):(-?\d+)\]$`)

type managedConfParser struct {
	globalOpts  map[string]string
	patchMap    map[string]map[string]string
	shaderMap   map[string][]ShaderEntry
	profMap     map[string]map[string]string
	curSection  string
	curName     string
	shaderPlug  string
	shaderStage string
	shaderOrder int
}

func (p *managedConfParser) handleCommentLine(trim string) bool {
	if !strings.HasPrefix(trim, "#") {
		return false
	}
	switch {
	case trim == "# --- Global Managed Options ---":
		p.curSection, p.curName = "global", ""
	case trim == "# --- Shader Pipeline ---":
		p.curSection, p.curName, p.shaderPlug = "shaders", "", ""
	case strings.HasPrefix(trim, "# --- Plugin: ") && strings.HasSuffix(trim, " ---"):
		p.curSection = "plugin"
		p.curName = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trim, "# --- Plugin: "), " ---"))
	case p.curSection == "shaders":
		if m := reShaderMetaComment.FindStringSubmatch(trim); m != nil {
			p.shaderPlug = m[1]
			p.shaderStage = m[2]
			p.shaderOrder, _ = strconv.Atoi(m[3])
		}
	}
	return true
}

func (p *managedConfParser) handleProfileHeader(trim string) bool {
	if !strings.HasPrefix(trim, "[") {
		return false
	}
	end := strings.IndexByte(trim, ']')
	if end <= 1 {
		return false
	}
	prof := strings.TrimSpace(trim[1:end])
	switch {
	case prof == "default":
		p.curSection, p.curName = "global", ""
	case strings.HasPrefix(prof, "mpvhub-shaders-tier-"):
		p.curSection, p.curName = "auto-shader-tier", prof
	default:
		p.curSection, p.curName = "profile", prof
	}
	return true
}

func (p *managedConfParser) handleOption(key, val string) {
	switch p.curSection {
	case "auto-shader-tier":
		// Auto-generated conditional shader tier profiles are recomputed deterministically from lockfile + shader-presets.json
	case "shaders":
		if key == "glsl-shaders-append" && p.shaderPlug != "" {
			p.shaderMap[p.shaderPlug] = append(p.shaderMap[p.shaderPlug], ShaderEntry{
				Path:  val,
				Stage: p.shaderStage,
				Order: p.shaderOrder,
			})
			p.shaderPlug = ""
		}
	case "plugin":
		if key == "glsl-shaders-append" {
			p.shaderMap[p.curName] = append(p.shaderMap[p.curName], ShaderEntry{Path: val, Stage: "post-scale"})
			return
		}
		if p.patchMap[p.curName] == nil {
			p.patchMap[p.curName] = make(map[string]string)
		}
		p.patchMap[p.curName][key] = val
	case "profile":
		if p.profMap[p.curName] == nil {
			p.profMap[p.curName] = make(map[string]string)
		}
		p.profMap[p.curName][key] = val
	default:
		p.globalOpts[key] = val
	}
}

func (p *managedConfParser) toState() ManagedState {
	st := ManagedState{GlobalOptions: p.globalOpts}
	seenPatch := make(map[string]bool, len(p.patchMap))
	for id, opts := range p.patchMap {
		seenPatch[id] = true
		st.PluginPatches = append(st.PluginPatches, PluginPatch{PluginID: id, Options: opts, Shaders: p.shaderMap[id]})
	}
	for id, shaders := range p.shaderMap {
		if !seenPatch[id] {
			st.PluginPatches = append(st.PluginPatches, PluginPatch{PluginID: id, Shaders: shaders})
		}
	}
	sort.Slice(st.PluginPatches, func(i, j int) bool { return st.PluginPatches[i].PluginID < st.PluginPatches[j].PluginID })
	for name, opts := range p.profMap {
		st.Profiles = append(st.Profiles, ProfileBlock{Name: name, Options: opts})
	}
	sort.Slice(st.Profiles, func(i, j int) bool { return st.Profiles[i].Name < st.Profiles[j].Name })
	return st
}

// ParseManagedMpvConf parses an existing ~~/.mpvhub/managed.mpv.conf back into ManagedState,
// strictly separating PluginPatches, stage-ordered Shader Pipeline, GlobalOptions, and [profile] blocks.
func ParseManagedMpvConf(raw []byte) ManagedState {
	norm, _ := DetectFormat(raw)
	p := managedConfParser{
		globalOpts:  make(map[string]string),
		patchMap:    make(map[string]map[string]string),
		shaderMap:   make(map[string][]ShaderEntry),
		profMap:     make(map[string]map[string]string),
		curSection:  "global",
		shaderStage: "post-scale",
	}
	for _, line := range strings.Split(norm, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || p.handleCommentLine(trim) || p.handleProfileHeader(trim) {
			continue
		}
		if key, val := parseOptionLineRaw(strings.TrimLeft(line, " \t")); key != "" {
			p.handleOption(key, val)
		}
	}
	return p.toState()
}
