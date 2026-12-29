package mpvconf

import (
	"fmt"
	"sort"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/inputconf"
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

// NormalizeKeyToken delegates to pkg/inputconf.NormalizeKeyToken for single-source-of-truth
// canonicalization of modifiers, chords, legacy mouse/wheel aliases, SHARP/#, and uppercase Shift.
func NormalizeKeyToken(k string) string {
	return inputconf.NormalizeKeyToken(k)
}

// IsValidManagedKey validates a single mpv input.conf key token for user keybinding overrides.
// Rejects control characters, whitespace, comments (#), command separators (;), and tokens > 48 bytes.
func IsValidManagedKey(k string) bool {
	t := strings.TrimSpace(k)
	if t == "" || len(t) > 48 {
		return false
	}
	return inputconf.ValidateKeyToken(t, false) == nil
}

// ParseUserInputKeys extracts hand-written default-section key -> command bindings OUTSIDE paired
// mpvhub managed anchors via pkg/inputconf.ParseDocument so package installs detect conflicts
// accurately without false positives from {section} bindings or inline # / #! / #menu: comments.
func ParseUserInputKeys(existingRaw []byte) map[string]string {
	doc := inputconf.ParseDocument(existingRaw)
	out := make(map[string]string)
	for _, line := range doc.Lines {
		if line.Kind != inputconf.LineBinding || line.InsideAnchor {
			continue
		}
		if line.Section != "" || line.Key == "" || line.Command == "" {
			continue
		}
		out[line.Key] = line.Command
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
