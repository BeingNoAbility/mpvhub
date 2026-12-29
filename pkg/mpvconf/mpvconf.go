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

// RenderManagedMpvConf deterministically regenerates ~~/.mpvhub/managed.mpv.conf from scratch
// in strict precedence order:
//   1. Enabled plugin baseline patches (PluginPatches)
//   2. Cross-plugin stage-ordered GLSL shader pipeline (pre-scale -> chroma-upscale -> luma-upscale -> post-scale -> sharpen)
//   3. Global user-managed options (GlobalOptions ALWAYS win over plugin baselines!)
//   4. Conditional [profile] blocks
// Returns an error if any key, value, plugin ID, shader ref, or profile name contains invalid characters
// or control characters (such as \r or \n) that could inject arbitrary mpv config lines.
func RenderManagedMpvConf(state ManagedState) ([]byte, error) {
	var b strings.Builder
	b.WriteString("# Auto-generated by mpvhub (deterministic declarative output)\n")
	b.WriteString("# Manual edits here will be overwritten on next mpvhub commit; put custom rules in mpv.conf.\n\n")

	type stagedShader struct {
		pluginID string
		entry    ShaderEntry
	}
	var allShaders []stagedShader

	if len(state.PluginPatches) > 0 {
		patches := append([]PluginPatch(nil), state.PluginPatches...)
		sort.Slice(patches, func(i, j int) bool { return patches[i].PluginID < patches[j].PluginID })
		for _, p := range patches {
			if len(p.Options) == 0 && len(p.Shaders) == 0 {
				continue
			}
			if strings.TrimSpace(p.PluginID) == "" || hasControlChar(p.PluginID) {
				return nil, fmt.Errorf("invalid plugin id %q in managed config", p.PluginID)
			}
			pid := strings.TrimSpace(p.PluginID)
			if len(p.Options) > 0 {
				fmt.Fprintf(&b, "# --- Plugin: %s ---\n", pid)
				keys := make([]string, 0, len(p.Options))
				for k := range p.Options {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					line, err := formatMpvOptionLine(k, p.Options[k])
					if err != nil {
						return nil, fmt.Errorf("plugin %s option %q: %w", pid, k, err)
					}
					b.WriteString(line)
					b.WriteByte('\n')
				}
				b.WriteByte('\n')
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
	}

	if len(allShaders) > 0 {
		sortStaged := func(list []stagedShader) {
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

		const maxIntHeight = int(^uint(0) >> 1)
		type boundedShader struct {
			s  stagedShader
			lo int
			hi int
		}
		var bounded []boundedShader
		var uncond []stagedShader
		hasCond := false
		breakSet := map[int]bool{1: true}
		for _, item := range allShaders {
			lo, hi := 1, maxIntHeight
			if item.entry.When != nil {
				if item.entry.When.MinHeight > 0 {
					lo = item.entry.When.MinHeight
				}
				if item.entry.When.MaxHeight > 0 {
					hi = item.entry.When.MaxHeight
				}
			}
			if lo > hi {
				return nil, fmt.Errorf("plugin %s shader %q has empty height range [%d,%d]", item.pluginID, item.entry.Path, lo, hi)
			}
			bounded = append(bounded, boundedShader{s: item, lo: lo, hi: hi})
			if lo == 1 && hi == maxIntHeight {
				uncond = append(uncond, item)
			} else {
				hasCond = true
				breakSet[lo] = true
				if hi < maxIntHeight {
					breakSet[hi+1] = true
				}
			}
		}

		sortStaged(uncond)
		if len(uncond) > 0 {
			b.WriteString("# --- Shader Pipeline ---\n")
			for _, item := range uncond {
				stage := item.entry.Stage
				if stage == "" {
					stage = "post-scale"
				}
				fmt.Fprintf(&b, "# shader: %s [%s:%d]\n", item.pluginID, stage, item.entry.Order)
				line, err := formatMpvOptionLine("glsl-shaders-append", item.entry.Path)
				if err != nil {
					return nil, fmt.Errorf("plugin %s shader %q: %w", item.pluginID, item.entry.Path, err)
				}
				b.WriteString(line)
				b.WriteByte('\n')
			}
			b.WriteByte('\n')
		}

		// When any shader carries a declarative 1D height interval, partition the positive height axis into
		// strictly disjoint contiguous intervals and emit deterministic [mpvhub-shaders-tier-N] profiles
		// containing the full globally 5-stage-sorted chain for each interval that differs from baseline.
		if hasCond {
			var pts []int
			for p := range breakSet {
				pts = append(pts, p)
			}
			sort.Ints(pts)

			chainKey := func(list []stagedShader) string {
				var sb strings.Builder
				for _, x := range list {
					sb.WriteString(x.entry.Path)
					sb.WriteByte('\x00')
				}
				return sb.String()
			}
			baseKey := chainKey(uncond)
			uncondPaths := make(map[string]bool, len(uncond))
			for _, u := range uncond {
				uncondPaths[u.entry.Path] = true
			}
			tierIdx := 0

			for i := 0; i < len(pts); i++ {
				segLo := pts[i]
				segHi := maxIntHeight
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
				sortStaged(active)
				if chainKey(active) == baseKey {
					continue
				}
				tierIdx++
				var cond string
				switch {
				case segLo <= 1 && segHi < maxIntHeight:
					cond = fmt.Sprintf("height > 0 and height <= %d", segHi)
				case segLo > 1 && segHi == maxIntHeight:
					cond = fmt.Sprintf("height >= %d", segLo)
				default:
					cond = fmt.Sprintf("height >= %d and height <= %d", segLo, segHi)
				}
				fmt.Fprintf(&b, "[mpvhub-shaders-tier-%d]\n", tierIdx)
				fmt.Fprintf(&b, "profile-cond=%s\n", cond)
				b.WriteString("profile-restore=copy\n")
				// NEVER emit bare glsl-shaders="" here: that would wipe user custom glsl-shaders-append
				// entries from mpv.conf. Instead, remove each baseline unconditional managed shader right
				// before re-appending it at its exact 5-stage slot so user custom shaders survive entering
				// and exiting the tier via profile-restore=copy without duplicating unconditional shaders.
				removed := make(map[string]bool, len(uncondPaths))
				for _, item := range active {
					stage := item.entry.Stage
					if stage == "" {
						stage = "post-scale"
					}
					fmt.Fprintf(&b, "# shader: %s [%s:%d]\n", item.pluginID, stage, item.entry.Order)
					if uncondPaths[item.entry.Path] && !removed[item.entry.Path] {
						rmLine, err := formatMpvOptionLine("glsl-shaders-remove", item.entry.Path)
						if err != nil {
							return nil, fmt.Errorf("plugin %s shader %q: %w", item.pluginID, item.entry.Path, err)
						}
						b.WriteString(rmLine)
						b.WriteByte('\n')
						removed[item.entry.Path] = true
					}
					line, err := formatMpvOptionLine("glsl-shaders-append", item.entry.Path)
					if err != nil {
						return nil, fmt.Errorf("plugin %s shader %q: %w", item.pluginID, item.entry.Path, err)
					}
					b.WriteString(line)
					b.WriteByte('\n')
				}
				for _, u := range uncond {
					if removed[u.entry.Path] {
						continue
					}
					rmLine, err := formatMpvOptionLine("glsl-shaders-remove", u.entry.Path)
					if err != nil {
						return nil, fmt.Errorf("plugin %s shader %q: %w", u.pluginID, u.entry.Path, err)
					}
					b.WriteString(rmLine)
					b.WriteByte('\n')
					removed[u.entry.Path] = true
				}
				b.WriteByte('\n')
			}
			if tierIdx > 0 {
				// Immediately reset mpv parser scope back to [default] so Global Managed Options
				// and any subsequent mpv.conf lines are NEVER swallowed by [mpvhub-shaders-tier-N].
				b.WriteString("[default]\n\n")
			}
		}
	}

	if len(state.GlobalOptions) > 0 {
		b.WriteString("# --- Global Managed Options ---\n")
		keys := make([]string, 0, len(state.GlobalOptions))
		for k, v := range state.GlobalOptions {
			if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			line, err := formatMpvOptionLine(k, state.GlobalOptions[k])
			if err != nil {
				return nil, fmt.Errorf("global option %q: %w", k, err)
			}
			b.WriteString(line)
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}

	if len(state.Profiles) > 0 {
		profs := append([]ProfileBlock(nil), state.Profiles...)
		sort.Slice(profs, func(i, j int) bool { return profs[i].Name < profs[j].Name })
		emittedUserProfile := false
		for _, pr := range profs {
			if strings.TrimSpace(pr.Name) == "" || len(pr.Options) == 0 {
				continue
			}
			if hasControlChar(pr.Name) || strings.ContainsAny(pr.Name, "[]") {
				return nil, fmt.Errorf("invalid profile name %q", pr.Name)
			}
			fmt.Fprintf(&b, "[%s]\n", strings.TrimSpace(pr.Name))
			keys := make([]string, 0, len(pr.Options))
			for k := range pr.Options {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				line, err := formatMpvOptionLine(k, pr.Options[k])
				if err != nil {
					return nil, fmt.Errorf("profile %s option %q: %w", pr.Name, k, err)
				}
				b.WriteString(line)
				b.WriteByte('\n')
			}
			b.WriteByte('\n')
			emittedUserProfile = true
		}
		if emittedUserProfile {
			// Reset scope back to [default] so user lines below the mpv.conf include anchor are never swallowed.
			b.WriteString("[default]\n")
		}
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
	if strings.ContainsAny(v, "\"'#") || v != strings.TrimSpace(v) || strings.HasPrefix(v, "%") {
		return fmt.Sprintf("%s=%%%d%%%s", key, len(v), v), nil
	}
	if strings.ContainsAny(v, " \t") {
		return fmt.Sprintf(`%s="%s"`, key, v), nil
	}
	return fmt.Sprintf("%s=%s", key, v), nil
}

var reShaderMetaComment = regexp.MustCompile(`^# shader:\s+(\S+)\s+\[([a-z-]+):(-?\d+)\]$`)

// ParseManagedMpvConf parses an existing ~~/.mpvhub/managed.mpv.conf back into ManagedState,
// strictly separating PluginPatches, stage-ordered Shader Pipeline, GlobalOptions, and [profile] blocks.
func ParseManagedMpvConf(raw []byte) ManagedState {
	norm, _ := DetectFormat(raw)
	st := ManagedState{
		GlobalOptions: make(map[string]string),
	}
	patchMap := make(map[string]map[string]string)
	shaderMap := make(map[string][]ShaderEntry)
	profMap := make(map[string]map[string]string)

	curSection := "global" // "global" | "plugin" | "shaders" | "profile"
	curName := ""
	pendingShaderPlugin := ""
	pendingShaderStage := "post-scale"
	pendingShaderOrder := 0

	for _, line := range strings.Split(norm, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		if trim == "# --- Global Managed Options ---" {
			curSection = "global"
			curName = ""
			continue
		}
		if trim == "# --- Shader Pipeline ---" {
			curSection = "shaders"
			curName = ""
			pendingShaderPlugin = ""
			continue
		}
		if strings.HasPrefix(trim, "# --- Plugin: ") && strings.HasSuffix(trim, " ---") {
			curSection = "plugin"
			curName = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trim, "# --- Plugin: "), " ---"))
			continue
		}
		if curSection == "shaders" {
			if m := reShaderMetaComment.FindStringSubmatch(trim); m != nil {
				pendingShaderPlugin = m[1]
				pendingShaderStage = m[2]
				pendingShaderOrder, _ = strconv.Atoi(m[3])
				continue
			}
		}
		if strings.HasPrefix(trim, "#") {
			continue
		}
		if strings.HasPrefix(trim, "[") {
			if end := strings.IndexByte(trim, ']'); end > 1 {
				prof := strings.TrimSpace(trim[1:end])
				if prof == "default" {
					curSection = "global"
					curName = ""
				} else if strings.HasPrefix(prof, "mpvhub-shaders-tier-") {
					curSection = "auto-shader-tier"
					curName = prof
				} else {
					curSection = "profile"
					curName = prof
				}
				continue
			}
		}
		key, val := parseOptionLineRaw(strings.TrimLeft(line, " \t"))
		if key == "" {
			continue
		}
		switch curSection {
		case "auto-shader-tier":
			// Auto-generated conditional shader tier profiles are recomputed deterministically from lockfile + shader-presets.json
			continue
		case "shaders":
			if key == "glsl-shaders-append" && pendingShaderPlugin != "" {
				shaderMap[pendingShaderPlugin] = append(shaderMap[pendingShaderPlugin], ShaderEntry{
					Path:  val,
					Stage: pendingShaderStage,
					Order: pendingShaderOrder,
				})
				pendingShaderPlugin = ""
			}
		case "plugin":
			if key == "glsl-shaders-append" {
				shaderMap[curName] = append(shaderMap[curName], ShaderEntry{Path: val, Stage: "post-scale"})
			} else {
				if patchMap[curName] == nil {
					patchMap[curName] = make(map[string]string)
				}
				patchMap[curName][key] = val
			}
		case "profile":
			if profMap[curName] == nil {
				profMap[curName] = make(map[string]string)
			}
			profMap[curName][key] = val
		default:
			st.GlobalOptions[key] = val
		}
	}

	seenPatch := make(map[string]bool)
	for id, opts := range patchMap {
		seenPatch[id] = true
		st.PluginPatches = append(st.PluginPatches, PluginPatch{PluginID: id, Options: opts, Shaders: shaderMap[id]})
	}
	for id, shaders := range shaderMap {
		if !seenPatch[id] {
			st.PluginPatches = append(st.PluginPatches, PluginPatch{PluginID: id, Shaders: shaders})
		}
	}
	sort.Slice(st.PluginPatches, func(i, j int) bool { return st.PluginPatches[i].PluginID < st.PluginPatches[j].PluginID })

	for name, opts := range profMap {
		st.Profiles = append(st.Profiles, ProfileBlock{Name: name, Options: opts})
	}
	sort.Slice(st.Profiles, func(i, j int) bool { return st.Profiles[i].Name < st.Profiles[j].Name })
	return st
}
