package mpvconf

import (
	"fmt"
	"sort"
	"strings"
)

// InputBindingL10n holds optional localized display text for an InputBinding (UI-only;
// input.conf always keeps canonical Comment for uosc #! / #menu: compatibility).
type InputBindingL10n struct {
	Comment string `json:"comment,omitempty"`
}

// InputBinding represents one managed keybinding line for input.conf.
type InputBinding struct {
	PluginID string                      `json:"pluginId,omitempty"`
	Key      string                      `json:"key,omitempty"`
	Command  string                      `json:"command"`
	Comment  string                      `json:"comment,omitempty"`
	Mode     string                      `json:"mode,omitempty"`     // press (default) | hold
	Disabled bool                        `json:"disabled,omitempty"` // used by osOverrides to disable a binding on a specific OS
	L10n     map[string]InputBindingL10n `json:"l10n,omitempty"`
}

// NormalizeBindingCommand canonicalizes whitespace in an mpv input command so overrides
// remain stably keyed by (pluginId, normalizedCommand) across plugin updates.
func NormalizeBindingCommand(cmd string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(cmd)), " ")
}

// NormalizeKeyToken canonicalizes modifier order and casing (e.g. "Shift+Alt+right" -> "alt+shift+right",
// "D" -> "shift+d", "Alt+J" -> "alt+shift+j") for consistent cross-plugin and input.conf hotkey conflict detection.
// In mpv key syntax, a single uppercase ASCII letter A..Z implies Shift+<lowercase>; multi-char key names
// (SPACE, RIGHT, F1, MBTN_RIGHT) do not.
func NormalizeKeyToken(k string) string {
	raw := strings.TrimSpace(k)
	if raw == "" {
		return ""
	}
	if raw == "+" {
		return "+"
	}
	var modParts []string
	var last string
	if strings.HasSuffix(raw, "++") {
		prefix := raw[:len(raw)-2]
		if prefix != "" {
			modParts = strings.Split(prefix, "+")
		}
		last = "+"
	} else {
		parts := strings.Split(raw, "+")
		if len(parts) > 1 {
			modParts = parts[:len(parts)-1]
		}
		last = strings.TrimSpace(parts[len(parts)-1])
		if last == "" {
			return strings.ToLower(raw)
		}
	}
	modSet := make(map[string]struct{}, len(modParts)+1)
	for _, p := range modParts {
		t := strings.ToLower(strings.TrimSpace(p))
		if t != "" {
			modSet[t] = struct{}{}
		}
	}
	if len(last) == 1 && last[0] >= 'A' && last[0] <= 'Z' {
		modSet["shift"] = struct{}{}
		last = strings.ToLower(last)
	} else {
		last = strings.ToLower(last)
	}
	if len(modSet) == 0 {
		return last
	}
	mods := make([]string, 0, len(modSet))
	for m := range modSet {
		mods = append(mods, m)
	}
	sort.Strings(mods)
	return strings.Join(append(mods, last), "+")
}

// IsValidManagedKey validates a single mpv input.conf key token for user keybinding overrides.
// Rejects control characters, whitespace, comments (#), and command separators (;).
func IsValidManagedKey(k string) bool {
	t := strings.TrimSpace(k)
	if t == "" || len(t) > 48 || hasControlChar(t) {
		return false
	}
	return !strings.ContainsAny(t, " \t\r\n#;")
}

// ParseUserInputKeys extracts hand-written key -> command bindings OUTSIDE paired mpvhub managed anchors
// so package installs can detect and warn about conflicts with user-customized shortcuts.
func ParseUserInputKeys(existingRaw []byte) map[string]string {
	norm, _ := DetectFormat(existingRaw)
	lines := strings.Split(norm, "\n")
	anchorMask := findPairedAnchorMask(lines)
	out := make(map[string]string)
	for idx, line := range lines {
		if anchorMask[idx] {
			continue
		}
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		fields := strings.Fields(trim)
		if len(fields) >= 2 {
			out[fields[0]] = strings.Join(fields[1:], " ")
		}
	}
	return out
}

type cleanInputBinding struct {
	pluginID string
	line     string
}

func normalizeInputBindings(bindings []InputBinding) ([]cleanInputBinding, error) {
	var cleaned []cleanInputBinding
	for _, b := range bindings {
		if hasControlChar(b.PluginID) || hasControlChar(b.Key) || hasControlChar(b.Command) || hasControlChar(b.Comment) {
			return nil, fmt.Errorf("input binding for key %q contains disallowed control characters", b.Key)
		}
		k := strings.TrimSpace(b.Key)
		cmd := strings.TrimSpace(b.Command)
		if k == "" || cmd == "" {
			continue
		}
		if strings.ContainsAny(k, " \t") {
			return nil, fmt.Errorf("input binding key %q must not contain whitespace", k)
		}
		line := k + " " + cmd
		if c := strings.TrimSpace(b.Comment); c != "" {
			if strings.HasPrefix(c, "!") || strings.HasPrefix(c, "menu:") {
				line += " #" + c
			} else {
				line += " # " + c
			}
		}
		cleaned = append(cleaned, cleanInputBinding{pluginID: strings.TrimSpace(b.PluginID), line: line})
	}
	sort.SliceStable(cleaned, func(i, j int) bool {
		return cleaned[i].pluginID < cleaned[j].pluginID
	})
	return cleaned, nil
}

func buildManagedInputBlock(cleaned []cleanInputBinding) []string {
	blockLines := make([]string, 0, len(cleaned)+2)
	blockLines = append(blockLines, ManagedAnchorBegin)
	lastPlugin := ""
	for _, item := range cleaned {
		if item.pluginID != "" && item.pluginID != lastPlugin {
			blockLines = append(blockLines, "# --- Plugin: "+item.pluginID+" ---")
			lastPlugin = item.pluginID
		}
		blockLines = append(blockLines, item.line)
	}
	blockLines = append(blockLines, ManagedAnchorEnd)
	return blockLines
}

func spliceInputAnchorBlock(norm string, blockLines []string, hasBindings bool) (string, bool) {
	lines := strings.Split(norm, "\n")
	if beginIdx, endIdx, found := findAnchorLineRange(lines); found {
		if !hasBindings {
			before := strings.TrimRight(strings.Join(lines[:beginIdx], "\n"), "\n")
			after := strings.TrimLeft(strings.Join(lines[endIdx+1:], "\n"), "\n")
			if before == "" {
				return after, true
			}
			if after == "" {
				return before + "\n", true
			}
			return before + "\n\n" + after, true
		}
		outLines := make([]string, 0, len(lines)-(endIdx-beginIdx+1)+len(blockLines))
		outLines = append(outLines, lines[:beginIdx]...)
		outLines = append(outLines, blockLines...)
		outLines = append(outLines, lines[endIdx+1:]...)
		return strings.Join(outLines, "\n"), true
	}
	if !hasBindings {
		return "", false
	}
	block := strings.Join(blockLines, "\n")
	trimmed := strings.TrimRight(norm, "\n")
	if trimmed == "" {
		return block + "\n", true
	}
	return trimmed + "\n\n" + block + "\n", true
}

// UpdateInputConf updates ONLY the anchored mpvhub-managed block inside input.conf,
// grouping bindings cleanly under `# --- Plugin: <id> ---` when PluginID is set, while
// leaving all user bindings and special comments (including uosc #menu: / #! metadata)
// outside the anchors 100% untouched byte-for-byte (with BOM and CRLF preservation).
func UpdateInputConf(existingRaw []byte, bindings []InputBinding) ([]byte, error) {
	norm, fmtInfo := DetectFormat(existingRaw)
	cleaned, err := normalizeInputBindings(bindings)
	if err != nil {
		return nil, err
	}
	blockLines := buildManagedInputBlock(cleaned)
	updated, changed := spliceInputAnchorBlock(norm, blockLines, len(cleaned) > 0)
	if !changed {
		return existingRaw, nil
	}
	if updated != "" && !strings.HasSuffix(updated, "\n") {
		updated += "\n"
	}
	return ApplyFormat(updated, fmtInfo), nil
}
