package mpvconf

import (
	"bytes"
	"strings"
	"testing"
)

func FuzzParseMpvConfRoundTrip(f *testing.F) {
	f.Add([]byte("vo=gpu-next\nhwdec=auto-safe\nno-osc\ndeband\n"), "vo", "gpu-next")
	f.Add([]byte("\xEF\xBB\xBFvolume=80\r\n[high-quality]\r\nscale=ewa_lanczos\r\n[default]\r\n"), "osd-font", `Foo "Bar" #1`)
	f.Add([]byte("osd-font=%11%Foo \"Bar\" #1\nbad=%999%abc\nneg=%-1%abc\nzero=%0%\n"), "sub-font", "%percent-val")
	f.Add([]byte(ManagedAnchorBegin+"\n[default]\n"+ManagedIncludeLine+"\n"+ManagedAnchorEnd+"\nvolume=60\n"), "title", "  padded  ")
	f.Add([]byte("title=\"a # b\" # inline comment\n--mute=yes\n"), "volume", "50\nscript=evil.lua")
	f.Add([]byte{}, "hwdec", "auto-safe")

	f.Fuzz(func(t *testing.T, raw []byte, key, val string) {
		if len(raw) > 64*1024 {
			return
		}
		entries, _ := ParseMpvConf(raw)
		for _, e := range entries {
			if e.Line < 1 {
				t.Fatalf("ParseMpvConf returned invalid Line %d for key %q", e.Line, e.Key)
			}
			if e.Key == "" {
				t.Fatal("ParseMpvConf returned empty Key")
			}
		}

		_ = ParseManagedMpvConf(raw)
		_ = ParseUserInputKeys(raw)

		mounted1 := MountManagedAnchor(raw)
		mounted2 := MountManagedAnchor(mounted1)
		mounted3 := MountManagedAnchor(mounted2)
		if !bytes.Equal(mounted2, mounted3) {
			t.Fatalf("MountManagedAnchor failed to stabilize: len2=%d len3=%d", len(mounted2), len(mounted3))
		}
		if !bytes.Contains(raw, []byte("\r")) && !bytes.Equal(mounted1, mounted2) {
			t.Fatalf("MountManagedAnchor not idempotent on LF input: len1=%d len2=%d", len(mounted1), len(mounted2))
		}

		// Safe ManagedState round-trip for fuzzed (key, val).
		state := ManagedState{
			GlobalOptions: map[string]string{key: val},
		}
		rendered, err := RenderManagedMpvConf(state)
		if err != nil {
			return
		}
		trimmedKey := strings.TrimSpace(key)
		if trimmedKey == "" || strings.TrimSpace(val) == "" {
			return
		}
		if hasControlChar(trimmedKey) || hasControlChar(val) {
			t.Fatalf("RenderManagedMpvConf accepted control char in key=%q val=%q", trimmedKey, val)
		}
		parsed := ParseManagedMpvConf(rendered)
		wantVal := val
		if strings.EqualFold(trimmedKey, "slang") || strings.EqualFold(trimmedKey, "alang") {
			if norm, nerr := ValidateLangList(val); nerr == nil {
				wantVal = norm
			}
		}
		if got, ok := parsed.GlobalOptions[trimmedKey]; !ok || got != wantVal {
			t.Fatalf("round-trip mismatch for key=%q: got=%q (ok=%v) want=%q\nrendered:\n%s",
				trimmedKey, got, ok, wantVal, string(rendered))
		}
		rendered2, err2 := RenderManagedMpvConf(parsed)
		if err2 != nil {
			t.Fatalf("second RenderManagedMpvConf failed: %v", err2)
		}
		if !bytes.Equal(rendered, rendered2) {
			t.Fatalf("RenderManagedMpvConf round-trip not deterministic:\n1:\n%s\n2:\n%s", string(rendered), string(rendered2))
		}
	})
}

func FuzzNormalizeKeyToken(f *testing.F) {
	for _, seed := range []string{
		"",
		"   ",
		"+",
		"++",
		"+++",
		"Ctrl++",
		"Alt+Ctrl++",
		"d",
		"D",
		"Shift+d",
		"Shift+D",
		"Alt+Shift+RIGHT",
		"Shift+Alt+J",
		"MBTN_RIGHT",
		"Ctrl+Alt+Shift+Meta+F12",
		"Ctrl+",
		"+a",
		"Shift+++",
		"ctrl+shift+s",
		"SPACE",
		"a + b",
		"Ctrl+中文",
		"a\x00b",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		norm1 := NormalizeKeyToken(raw)
		norm2 := NormalizeKeyToken(norm1)
		if norm1 != norm2 {
			t.Fatalf("NormalizeKeyToken not idempotent: in=%q norm1=%q norm2=%q", raw, norm1, norm2)
		}
		if norm1 != strings.ToLower(norm1) {
			t.Fatalf("NormalizeKeyToken not lowercased: in=%q out=%q", raw, norm1)
		}
		if norm1 != strings.TrimSpace(norm1) {
			t.Fatalf("NormalizeKeyToken not trimmed: in=%q out=%q", raw, norm1)
		}
		if IsValidManagedKey(raw) {
			tr := strings.TrimSpace(raw)
			if tr == "" || len(tr) > 48 || hasControlChar(tr) || strings.ContainsAny(tr, " \t\r\n#;") {
				t.Fatalf("IsValidManagedKey accepted invalid token %q", raw)
			}
		}
	})
}
