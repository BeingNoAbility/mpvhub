package mpvconf

import (
	"fmt"
	"strings"
)

// InputBinding represents one managed keybinding line for input.conf.
type InputBinding struct {
	Key     string `json:"key"`
	Command string `json:"command"`
	Comment string `json:"comment,omitempty"`
}

// UpdateInputConf updates ONLY the anchored mpvhub-managed block inside input.conf,
// leaving all user bindings and special comments (including uosc #menu: / #! metadata)
// outside the anchors 100% untouched byte-for-byte (with BOM and CRLF preservation).
// Returns an error if any binding contains disallowed control characters or invalid keys.
func UpdateInputConf(existingRaw []byte, bindings []InputBinding) ([]byte, error) {
	norm, fmtInfo := DetectFormat(existingRaw)

	var blockLines []string
	blockLines = append(blockLines, ManagedAnchorBegin)
	for _, b := range bindings {
		if hasControlChar(b.Key) || hasControlChar(b.Command) || hasControlChar(b.Comment) {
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
			line += " # " + c
		}
		blockLines = append(blockLines, line)
	}
	blockLines = append(blockLines, ManagedAnchorEnd)
	block := strings.Join(blockLines, "\n")

	beginIdx := strings.Index(norm, ManagedAnchorBegin)
	endIdx := strings.Index(norm, ManagedAnchorEnd)
	var updated string
	if beginIdx >= 0 && endIdx > beginIdx {
		afterEnd := endIdx + len(ManagedAnchorEnd)
		if len(bindings) == 0 {
			// Remove empty anchor cleanly
			before := strings.TrimRight(norm[:beginIdx], "\n")
			after := strings.TrimLeft(norm[afterEnd:], "\n")
			if before == "" {
				updated = after
			} else if after == "" {
				updated = before + "\n"
			} else {
				updated = before + "\n\n" + after
			}
		} else {
			updated = norm[:beginIdx] + block + norm[afterEnd:]
		}
	} else {
		if len(bindings) == 0 {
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
