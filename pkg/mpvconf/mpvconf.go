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
	Key     string `json:"key"`
	Value   string `json:"value"`
	Line    int    `json:"line"`    // 1-based line number
	Profile string `json:"profile"` // "" or "default" for top-level
	InsideAnchor bool `json:"insideAnchor,omitempty"`
}

// ProfileBlock represents a conditional [profile] block inside managed.mpv.conf.
type ProfileBlock struct {
	Name    string            `json:"name"`
	Options map[string]string `json:"options"`
}

// ShaderEntry describes one stage-ordered GLSL shader contributed by an enabled plugin.
type ShaderEntry struct {
	Path  string `json:"path"`            // e.g. "~~/shaders/fsrcnnx.glsl"
	Stage string `json:"stage"`           // pre-scale | chroma-upscale | luma-upscale | post-scale | sharpen
	Order int    `json:"order,omitempty"` // deterministic sub-ordering within the same stage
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

// ParseMpvConf parses user or managed mpv.conf lines cleanly, tracking active [profile] sections
// and 1-based line numbers (stripping optional UTF-8 BOM before parsing line 1).
func ParseMpvConf(raw []byte) ([]ParsedEntry, FileFormat) {
	norm, fmtInfo := DetectFormat(raw)
	lines := strings.Split(norm, "\n")
	var out []ParsedEntry
	curProfile := ""
	inAnchor := false

	for idx, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == ManagedAnchorBegin {
			inAnchor = true
			continue
		}
		if trim == ManagedAnchorEnd {
			inAnchor = false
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
		out = append(out, ParsedEntry{
			Key:          key,
			Value:        val,
			Line:         idx + 1,
			Profile:      curProfile,
			InsideAnchor: inAnchor,
		})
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
// Preserves all untouched user content, UTF-8 BOM, and CRLF/LF endings byte-for-byte.
func MountManagedAnchor(existingRaw []byte) []byte {
	norm, fmtInfo := DetectFormat(existingRaw)
	anchorBlock := strings.Join([]string{
		ManagedAnchorBegin,
		"[default]",
		ManagedIncludeLine,
		ManagedAnchorEnd,
	}, "\n")

	beginIdx := strings.Index(norm, ManagedAnchorBegin)
	endIdx := strings.Index(norm, ManagedAnchorEnd)
	var updated string
	if beginIdx >= 0 && endIdx > beginIdx {
		afterEnd := endIdx + len(ManagedAnchorEnd)
		updated = norm[:beginIdx] + anchorBlock + norm[afterEnd:]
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
		sort.Slice(allShaders, func(i, j int) bool {
			ri, rj := ShaderStageRank(allShaders[i].entry.Stage), ShaderStageRank(allShaders[j].entry.Stage)
			if ri != rj {
				return ri < rj
			}
			if allShaders[i].entry.Order != allShaders[j].entry.Order {
				return allShaders[i].entry.Order < allShaders[j].entry.Order
			}
			if allShaders[i].pluginID != allShaders[j].pluginID {
				return allShaders[i].pluginID < allShaders[j].pluginID
			}
			return allShaders[i].entry.Path < allShaders[j].entry.Path
		})
		b.WriteString("# --- Shader Pipeline ---\n")
		for _, item := range allShaders {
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
