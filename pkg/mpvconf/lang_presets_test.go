package mpvconf_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

func TestLanguagePresetsExactContractAndDefensiveCopy(t *testing.T) {
	presets := mpvconf.LanguagePresets()
	if len(presets) != 6 {
		t.Fatalf("expected exactly 6 curated language presets, got %d", len(presets))
	}
	wantIDs := []string{
		"anime-zh-hans",
		"anime-zh-hant",
		"anime-en",
		"zh-hans",
		"zh-hant",
		"en-priority",
	}
	for i, wantID := range wantIDs {
		p := presets[i]
		if p.ID != wantID {
			t.Fatalf("preset[%d].ID = %q, want %q", i, p.ID, wantID)
		}
		if p.LabelEN == "" || p.LabelZH == "" || p.DescEN == "" || p.DescZH == "" {
			t.Fatalf("preset %s missing bilingual metadata: %+v", p.ID, p)
		}
		if _, err := mpvconf.ValidateLangList(p.Alang); err != nil {
			t.Fatalf("preset %s alang %q failed ValidateLangList: %v", p.ID, p.Alang, err)
		}
		if _, err := mpvconf.ValidateLangList(p.Slang); err != nil {
			t.Fatalf("preset %s slang %q failed ValidateLangList: %v", p.ID, p.Slang, err)
		}
	}

	// Mutating returned slice must not affect subsequent calls.
	presets[0].ID = "tampered"
	if again := mpvconf.LanguagePresets(); again[0].ID != "anime-zh-hans" {
		t.Fatalf("LanguagePresets did not return a defensive copy: %+v", again[0])
	}
}

func TestValidateLangListValidAndInvalidCases(t *testing.T) {
	validCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"en", "en"},
		{"zh-Hans,zh-CN,chs,sc,zh,chi,zho,en", "zh-Hans,zh-CN,chs,sc,zh,chi,zho,en"},
		{"jpn, ja, en-US, en_GB", "jpn,ja,en-US,en_GB"},
		{strings.Repeat("en,", 31) + "ja", strings.Repeat("en,", 31) + "ja"}, // exactly 32 tags
	}
	for _, tc := range validCases {
		got, err := mpvconf.ValidateLangList(tc.in)
		if err != nil {
			t.Errorf("ValidateLangList(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ValidateLangList(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalidCases := []string{
		"en,,ja",
		",en",
		"en,",
		"en, ,ja",
		"en ja",
		"en\nja",
		"en\rja",
		"en\tja",
		"en\x00ja",
		"en\x7fja",
		`en,"ja"`,
		"en,'ja'",
		"en#comment",
		"en;run",
		strings.Repeat("a", 33),          // tag > 32 chars
		strings.Repeat("en,", 32) + "ja", // 33 tags > 32
		strings.Repeat("abcdefghij,", 24) + "abcdef", // > 256 normalized length
	}
	for _, bad := range invalidCases {
		if got, err := mpvconf.ValidateLangList(bad); !errors.Is(err, mpvconf.ErrInvalidLangList) {
			t.Errorf("ValidateLangList(%q) = (%q, %v), want ErrInvalidLangList", bad, got, err)
		}
	}
}

func TestRenderManagedMpvConfValidatesAndNormalizesLangLists(t *testing.T) {
	// 1. Valid preset + whitespace around commas normalizes cleanly.
	raw, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{
			"alang": "jpn, ja, en",
			"slang": "zh-Hans, chs, sc, en",
		},
	})
	if err != nil {
		t.Fatalf("RenderManagedMpvConf valid slang/alang failed: %v", err)
	}
	txt := string(raw)
	if !strings.Contains(txt, "alang=jpn,ja,en\n") || !strings.Contains(txt, "slang=zh-Hans,chs,sc,en\n") {
		t.Fatalf("expected normalized alang/slang lines in:\n%s", txt)
	}

	// 2. Empty string "" (Reset to Default) succeeds and omits slang/alang from managed.mpv.conf.
	resetRaw, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"alang": "", "slang": "   ", "deband": "yes"},
	})
	if err != nil {
		t.Fatalf("RenderManagedMpvConf reset slang/alang failed: %v", err)
	}
	if strings.Contains(string(resetRaw), "alang=") || strings.Contains(string(resetRaw), "slang=") {
		t.Fatalf("expected empty slang/alang omitted on reset:\n%s", string(resetRaw))
	}

	// 3. Invalid slang/alang rejected with ErrInvalidLangList in GlobalOptions, PluginPatches, and Profiles.
	for _, badState := range []mpvconf.ManagedState{
		{GlobalOptions: map[string]string{"slang": "en,,ja"}},
		{GlobalOptions: map[string]string{"alang": `en,"ja"`}},
		{PluginPatches: []mpvconf.PluginPatch{{PluginID: "demo/p", Options: map[string]string{"slang": "en#bad"}}}},
		{Profiles: []mpvconf.ProfileBlock{{Name: "anime", Options: map[string]string{"alang": "en ja"}}}},
	} {
		if _, err := mpvconf.RenderManagedMpvConf(badState); !errors.Is(err, mpvconf.ErrInvalidLangList) {
			t.Fatalf("expected ErrInvalidLangList for %+v, got %v", badState, err)
		}
	}

	// 4. Real mpv dry-run verifies all 6 presets pass mpv option parsing when mpv is installed.
	if bin, ok := mpvenv.DiscoverBinary(""); ok {
		userConf := string(mpvconf.MountManagedAnchor(nil))
		for _, p := range mpvconf.LanguagePresets() {
			rendered, rerr := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
				GlobalOptions: map[string]string{"alang": p.Alang, "slang": p.Slang},
			})
			if rerr != nil {
				t.Fatalf("render preset %s: %v", p.ID, rerr)
			}
			dr, derr := mpvenv.DryRunConfig(context.Background(), bin, "", userConf, string(rendered))
			if derr != nil || !dr.OK {
				t.Fatalf("real mpv DryRunConfig failed for preset %s: err=%v res=%+v", p.ID, derr, dr)
			}
		}
	}
}

func TestParseUserInputKeysDelegatesSingleParserTruth(t *testing.T) {
	raw := strings.Join([]string{
		`SPACE cycle pause #! Play/Pause`,
		`UP {discnav} discnav up # section binding excluded from default map`,
		`a show-text "color #FF0000" # inline comment`,
		`g-T seek 5`,
		mpvconf.ManagedAnchorBegin,
		`TAB script-binding uosc/toggle-ui`,
		mpvconf.ManagedAnchorEnd,
		`MOUSE_BTN0_DBL cycle fullscreen`,
		"",
	}, "\n")

	keys := mpvconf.ParseUserInputKeys([]byte(raw))
	if keys["SPACE"] != "cycle pause" {
		t.Fatalf("expected clean command without #! comment, got %q", keys["SPACE"])
	}
	if keys["a"] != `show-text "color #FF0000"` {
		t.Fatalf("expected quoted # preserved and comment stripped, got %q", keys["a"])
	}
	if _, hasSection := keys["UP"]; hasSection {
		t.Fatalf("{discnav} section binding must not pollute default-section user keys: %+v", keys)
	}
	if _, hasManaged := keys["TAB"]; hasManaged {
		t.Fatalf("managed anchor binding must not appear in user keys: %+v", keys)
	}
	if keys["g-T"] != "seek 5" || keys["MOUSE_BTN0_DBL"] != "cycle fullscreen" {
		t.Fatalf("chord or legacy alias user binding missing: %+v", keys)
	}
	if mpvconf.NormalizeKeyToken("g-T") != mpvconf.NormalizeKeyToken("g-Shift+t") {
		t.Fatal("mpvconf.NormalizeKeyToken must delegate chord normalization")
	}
	if mpvconf.NormalizeKeyToken("MOUSE_BTN0_DBL") != mpvconf.NormalizeKeyToken("MBTN_LEFT_DBL") {
		t.Fatal("mpvconf.NormalizeKeyToken must delegate legacy mouse aliases")
	}
	if mpvconf.NormalizeKeyToken("#") != mpvconf.NormalizeKeyToken("SHARP") {
		t.Fatal("mpvconf.NormalizeKeyToken must delegate # -> sharp")
	}
}
