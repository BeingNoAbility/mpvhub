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

// UpdateInputConf updates ONLY the anchored mpvhub-managed block inside input.conf,
// grouping bindings cleanly under `# --- Plugin: <id> ---` when PluginID is set, while
// leaving all user bindings and special comments (including uosc #menu: / #! metadata)
// outside the anchors 100% untouched byte-for-byte (with BOM and CRLF preservation).
func UpdateInputConf(existingRaw []byte, bindings []InputBinding) ([]byte, error) {
	norm, fmtInfo := DetectFormat(existingRaw)

	type cleanBinding struct {
		pluginID string
		line     string
	}
	var cleaned []cleanBinding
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
		cleaned = append(cleaned, cleanBinding{pluginID: strings.TrimSpace(b.PluginID), line: line})
	}

	sort.SliceStable(cleaned, func(i, j int) bool {
		return cleaned[i].pluginID < cleaned[j].pluginID
	})

	var blockLines []string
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
	block := strings.Join(blockLines, "\n")

	lines := strings.Split(norm, "\n")
	var updated string
	if beginIdx, endIdx, found := findAnchorLineRange(lines); found {
		if len(cleaned) == 0 {
			before := strings.TrimRight(strings.Join(lines[:beginIdx], "\n"), "\n")
			after := strings.TrimLeft(strings.Join(lines[endIdx+1:], "\n"), "\n")
			if before == "" {
				updated = after
			} else if after == "" {
				updated = before + "\n"
			} else {
				updated = before + "\n\n" + after
			}
		} else {
			outLines := make([]string, 0, len(lines)-(endIdx-beginIdx+1)+len(blockLines))
			outLines = append(outLines, lines[:beginIdx]...)
			outLines = append(outLines, blockLines...)
			outLines = append(outLines, lines[endIdx+1:]...)
			updated = strings.Join(outLines, "\n")
		}
	} else {
		if len(cleaned) == 0 {
			return existingRaw, nil
		}
		trimmed := strings.TrimRight(norm, "\n")
		if trimmed == "" {
			updated = block + "\n"
		} else {
			updated = trimmed + "\n\n" + block + "\n"
		}
	}
	if updated != "" && !strings.HasSuffix(updated, "\n") {
		updated += "\n"
	}
	return ApplyFormat(updated, fmtInfo), nil
}
