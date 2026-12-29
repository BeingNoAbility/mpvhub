package inputconf

import (
	"fmt"
	"sort"
	"strings"
)

const maxKeyTokenLen = 64

var legacyKeyAliases = map[string]string{
	"#":              "sharp",
	"mouse_btn0":     "mbtn_left",
	"mouse_btn1":     "mbtn_mid",
	"mouse_btn2":     "mbtn_right",
	"mouse_btn0_dbl": "mbtn_left_dbl",
	"mouse_btn1_dbl": "mbtn_mid_dbl",
	"mouse_btn2_dbl": "mbtn_right_dbl",
	"mouse_btn3":     "wheel_up",
	"mouse_btn4":     "wheel_down",
	"mouse_btn5":     "wheel_left",
	"mouse_btn6":     "wheel_right",
	"axis_up":        "wheel_up",
	"axis_down":      "wheel_down",
	"axis_left":      "wheel_left",
	"axis_right":     "wheel_right",
}

// splitKeyChord splits an mpv key sequence on '-' chord separators while keeping
// literal '-' keys and modifier+'-' combos (e.g. "-", "Ctrl+-", "g--", "Ctrl+--a")
// intact, and correctly splitting chords after literal '+' keys ("+-a", "Ctrl++-Shift+a").
func splitKeyChord(raw string) []string {
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch == '-' && cur.Len() > 0 && i+1 < len(raw) {
			s := cur.String()
			trailingModPlus := len(s) >= 2 && strings.HasSuffix(s, "+") && !strings.HasSuffix(s, "++")
			if !trailingModPlus {
				parts = append(parts, s)
				cur.Reset()
				continue
			}
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func splitComboModifiers(raw string) (mods []string, base string, malformed bool) {
	if raw == "+" {
		return nil, "+", false
	}
	if strings.HasSuffix(raw, "++") {
		prefix := raw[:len(raw)-2]
		if prefix != "" {
			mods = strings.Split(prefix, "+")
		}
		return mods, "+", false
	}
	parts := strings.Split(raw, "+")
	if len(parts) > 1 {
		mods = parts[:len(parts)-1]
	}
	base = strings.TrimSpace(parts[len(parts)-1])
	if base == "" {
		return nil, "", true
	}
	return mods, base, false
}

func normalizeSingleKeyCombo(token string) string {
	raw := strings.TrimSpace(token)
	if raw == "" {
		return ""
	}
	modParts, last, malformed := splitComboModifiers(raw)
	if malformed {
		return strings.ToLower(raw)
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
	if mapped, ok := legacyKeyAliases[last]; ok {
		last = mapped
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

func normalizeKeyTokenOnce(raw string) string {
	if raw == "" {
		return ""
	}
	steps := splitKeyChord(raw)
	out := make([]string, 0, len(steps))
	for _, step := range steps {
		norm := normalizeSingleKeyCombo(step)
		if norm != "" {
			out = append(out, norm)
		}
	}
	return strings.Join(out, "-")
}

// NormalizeKeyToken canonicalizes an mpv key or multi-key chord for deterministic conflict detection:
//   - splits chords on '-' (so "g-T" and "g-Shift+t" both normalize to "g-shift+t", while "Ctrl+-" stays "ctrl+-")
//   - maps legacy mpv aliases (MOUSE_BTN0..6[_DBL], AXIS_UP..RIGHT -> MBTN_*/WHEEL_*, "#" -> "sharp")
//   - normalizes single uppercase ASCII letters A..Z to "shift+<lower>"
//   - deduplicates and sorts modifiers alphabetically (alt, ctrl, meta, shift)
//
// Always idempotent, trimmed, and lowercased for arbitrary inputs.
func NormalizeKeyToken(k string) string {
	cur := strings.TrimSpace(k)
	if cur == "" {
		return ""
	}
	for range 4 {
		next := normalizeKeyTokenOnce(cur)
		if next == cur {
			return next
		}
		cur = next
	}
	return cur
}

// CanonicalizeKeyForFile maps literal "#" base keys (e.g. "#", "Ctrl+#", "g-#") to mpv's
// canonical "SHARP" key token before writing to input.conf so '#' is never parsed as a comment.
func CanonicalizeKeyForFile(k string) string {
	raw := strings.TrimSpace(k)
	if raw == "" {
		return ""
	}
	steps := splitKeyChord(raw)
	out := make([]string, 0, len(steps))
	for _, step := range steps {
		modParts, last, malformed := splitComboModifiers(step)
		if !malformed && last == "#" {
			if len(modParts) == 0 {
				out = append(out, "SHARP")
			} else {
				out = append(out, strings.Join(modParts, "+")+"+SHARP")
			}
			continue
		}
		out = append(out, step)
	}
	return strings.Join(out, "-")
}

func validateChordStepSemicolon(step string, allowSemicolon bool) error {
	if !strings.Contains(step, ";") {
		return nil
	}
	if !allowSemicolon {
		return fmt.Errorf("%w: ';' is not allowed in key %q", ErrInvalidKey, step)
	}
	_, last, malformed := splitComboModifiers(step)
	if malformed || last != ";" {
		return fmt.Errorf("%w: ';' is only valid as a standalone or modified key token, got %q", ErrInvalidKey, step)
	}
	return nil
}

// ValidateKeyToken validates an mpv key or chord token.
// Rejects empty tokens, tokens > 64 bytes, control characters (< 0x20, 0x7f), whitespace,
// '#' (use SHARP instead), section braces like "{sec}", trailing dangling '+', and ';' when
// allowSemicolon is false (or embedded ';' like "a;run" even when allowSemicolon is true).
func ValidateKeyToken(k string, allowSemicolon bool) error {
	if k == "" {
		return fmt.Errorf("%w: key must not be empty", ErrInvalidKey)
	}
	if hasControlChar(k) {
		return fmt.Errorf("%w: key contains disallowed control characters", ErrInvalidKey)
	}
	if strings.ContainsAny(k, " \t\r\n") {
		return fmt.Errorf("%w: key must not contain whitespace", ErrInvalidKey)
	}
	if len(k) > maxKeyTokenLen {
		return fmt.Errorf("%w: key exceeds maximum length (%d)", ErrInvalidKey, maxKeyTokenLen)
	}
	if strings.Contains(k, "#") {
		return fmt.Errorf("%w: use SHARP instead of '#' for the hash key", ErrInvalidKey)
	}
	if len(k) > 1 && strings.HasPrefix(k, "{") && strings.HasSuffix(k, "}") {
		return fmt.Errorf("%w: %q looks like a section name, not a key token", ErrInvalidKey, k)
	}
	steps := splitKeyChord(k)
	if len(steps) == 0 {
		return fmt.Errorf("%w: key must not be empty", ErrInvalidKey)
	}
	for _, step := range steps {
		if _, _, malformed := splitComboModifiers(step); malformed {
			return fmt.Errorf("%w: incomplete modifier sequence in %q", ErrInvalidKey, k)
		}
		if err := validateChordStepSemicolon(step, allowSemicolon); err != nil {
			return err
		}
	}
	return nil
}

// CheckKeyWarnings detects mpv key syntax pitfalls where mpv silently alters a binding at runtime:
//   - Shift+SPACE: mpv silently strips Shift+ and overwrites SPACE (Play/Pause)
//   - Shift+<digit> (0..9): mpv silently strips Shift+ and overwrites the bare digit key
func CheckKeyWarnings(k string) []string {
	raw := strings.TrimSpace(k)
	if raw == "" {
		return nil
	}
	seen := make(map[string]bool)
	var warnings []string
	addWarn := func(w string) {
		if !seen[w] {
			seen[w] = true
			warnings = append(warnings, w)
		}
	}
	for _, step := range splitKeyChord(raw) {
		modParts, last, malformed := splitComboModifiers(step)
		if malformed {
			continue
		}
		hasShift := false
		for _, m := range modParts {
			if strings.EqualFold(strings.TrimSpace(m), "shift") {
				hasShift = true
				break
			}
		}
		if !hasShift {
			continue
		}
		lowLast := strings.ToLower(last)
		if lowLast == "space" {
			addWarn("Shift+SPACE: mpv silently strips Shift+ from SPACE and binds SPACE instead")
		} else if len(lowLast) == 1 && lowLast[0] >= '0' && lowLast[0] <= '9' {
			addWarn(fmt.Sprintf("Shift+%s: mpv silently strips Shift+ from digit %s; bind the shifted symbol key instead", lowLast, lowLast))
		}
	}
	return warnings
}
