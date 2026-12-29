package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHumanizeScriptOptKey(t *testing.T) {
	cases := []struct {
		key  string
		want string
	}{
		{"auto-pause", "Auto Pause"},
		{"osd-color", "OSD Color"},
		{"min-duration", "Min Duration"},
		{"hwdec", "Hwdec"},
		{"url", "URL"},
		{"ipc", "IPC"},
		{"http", "HTTP"},
		{"ass", "ASS"},
		{"fps", "FPS"},
		{"ui", "UI"},
		{"osd_language", "OSD Language"},
		{"reload_on_premature_eof", "Reload On Premature EOF"},
		{"api_token", "API Token"},
		{"http_proxy_url", "HTTP Proxy URL"},
		{"myHTTPServer", "My HTTP Server"},
		{"maxItems", "Max Items"},
		{"---", "---"},
	}
	for _, tc := range cases {
		if got := humanizeScriptOptKey(tc.key); got != tc.want {
			t.Errorf("humanizeScriptOptKey(%q) = %q, want %q", tc.key, got, tc.want)
		}
	}
}

func TestParseTemplateConfBannerGuard(t *testing.T) {
	// 1. Single-line banner immediately above key #1 must NOT bleed into key #1's Description.
	singleBanner := "# mpvhub/sample-skip default options template\nenabled=yes\n# Maximum seconds\nmax_duration_sec=240\n"
	fields := ParseTemplateConf([]byte(singleBanner))
	if len(fields) != 2 {
		t.Fatalf("expected 2 fields, got %d: %+v", len(fields), fields)
	}
	if fields[0].Key != "enabled" || fields[0].Label != "Enabled" || fields[0].Description != "" {
		t.Fatalf("banner bled into key #1 or label not humanized: %+v", fields[0])
	}
	if fields[1].Key != "max_duration_sec" || fields[1].Label != "Max Duration Sec" || fields[1].Description != "Maximum seconds" {
		t.Fatalf("subsequent option comment/label corrupted: %+v", fields[1])
	}

	// 2. Multi-line leading banner block (without blank line) must NOT bleed into key #1.
	multiBanner := "# mpvhub/sample-sub default options template\n# Automatically pause at subtitle boundaries.\nauto-pause=no\n# Highlight color\nosd-color=#5FA8FF\n"
	fields2 := ParseTemplateConf([]byte(multiBanner))
	if len(fields2) != 2 {
		t.Fatalf("expected 2 fields, got %d: %+v", len(fields2), fields2)
	}
	if fields2[0].Key != "auto-pause" || fields2[0].Label != "Auto Pause" || fields2[0].Description != "" {
		t.Fatalf("multi-line banner bled into auto-pause: %+v", fields2[0])
	}
	if fields2[1].Key != "osd-color" || fields2[1].Label != "OSD Color" || fields2[1].Description != "Highlight color" {
		t.Fatalf("expected osd-color humanized with comment preserved: %+v", fields2[1])
	}

	// 3. Banner with "default configuration" + continuation comment must NOT bleed.
	cfgBanner := "# mpvhub/sample-remote default configuration\n# User comments here are preserved!\nroot_dir=\n"
	fields3 := ParseTemplateConf([]byte(cfgBanner))
	if len(fields3) != 1 || fields3[0].Key != "root_dir" || fields3[0].Label != "Root Dir" || fields3[0].Description != "" {
		t.Fatalf("default configuration banner bled into root_dir: %+v", fields3)
	}

	// 4. Banner followed by blank line and real option comment MUST preserve the real option comment.
	bannerThenBlank := "# mpvhub/sample default options\n\n# Enable automatic pause\nauto-pause=no\n"
	fields4 := ParseTemplateConf([]byte(bannerThenBlank))
	if len(fields4) != 1 || fields4[0].Description != "Enable automatic pause" {
		t.Fatalf("option comment after blank line lost: %+v", fields4)
	}

	// 5. Real per-option comment at line 1 (no banner) MUST be preserved.
	noBanner := "# Enable dark border around OSD\nenable_border=yes\n"
	fields5 := ParseTemplateConf([]byte(noBanner))
	if len(fields5) != 1 || fields5[0].Description != "Enable dark border around OSD" || fields5[0].Label != "Enable Border" {
		t.Fatalf("legitimate line-1 option comment dropped: %+v", fields5)
	}

	// 6. Decorative separator banner at line 1 must NOT bleed.
	sepBanner := "# ================\n# Sample Options\n# ================\nhwdec=auto\n"
	fields6 := ParseTemplateConf([]byte(sepBanner))
	if len(fields6) != 1 || fields6[0].Key != "hwdec" || fields6[0].Label != "Hwdec" || fields6[0].Description != "" {
		t.Fatalf("decorative separator banner bled into hwdec: %+v", fields6)
	}
}

func TestDiscoverScriptOptsFormL1PreservesJSCommentsAndHumanizesLabels(t *testing.T) {
	cfgDir := t.TempDir()
	tmplRel := ".mpvhub/templates/demo_l1"
	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, filepath.FromSlash(tmplRel), "script-opts"), 0o755)

	jsSrc := `
var opts = {
    // Enable automatic pause at the end of each subtitle line
    "auto-pause": false,
    // Minimum subtitle duration in seconds
    "min-duration": 0.25,
    // Highlight OSD color
    "osd-color": "#5FA8FF",
};
mp.options.read_options(opts, "demo_l1");
`
	tmplConf := "# mpvhub/demo-l1 default options template\n# Automatically pause at subtitle boundaries.\nauto-pause=no\nmin-duration=0.25\nosd-color=#5FA8FF\n"
	_ = os.WriteFile(filepath.Join(cfgDir, "scripts", "demo_l1.js"), []byte(jsSrc), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, filepath.FromSlash(tmplRel), "script-opts", "demo_l1.conf"), []byte(tmplConf), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "demo_l1.conf"), []byte(tmplConf), 0o644)

	locked := &LockedPackage{
		ID:             "mpvhub/demo-l1",
		Status:         "enabled",
		ScriptOptsName: "demo_l1",
		TemplateDir:    tmplRel,
		Files: []OwnedFile{
			{Path: "scripts/demo_l1.js", Kind: "script"},
			{Path: "script-opts/demo_l1.conf", Kind: "script-opts"},
		},
	}

	form, err := DiscoverScriptOptsForm(cfgDir, nil, locked)
	if err != nil {
		t.Fatalf("DiscoverScriptOptsForm failed: %v", err)
	}
	byKey := make(map[string]ScriptOptField, len(form.Fields))
	for _, f := range form.Fields {
		byKey[f.Key] = f
	}

	ap := byKey["auto-pause"]
	if ap.Key != "auto-pause" || ap.Label != "Auto Pause" {
		t.Fatalf("auto-pause key/label mismatch: %+v", ap)
	}
	if ap.Description != "Enable automatic pause at the end of each subtitle line" {
		t.Fatalf("auto-pause JS comment was overwritten by template banner: %q", ap.Description)
	}

	md := byKey["min-duration"]
	if md.Key != "min-duration" || md.Label != "Min Duration" {
		t.Fatalf("min-duration key/label mismatch: %+v", md)
	}

	oc := byKey["osd-color"]
	if oc.Key != "osd-color" || oc.Label != "OSD Color" || oc.Type != "color" {
		t.Fatalf("osd-color mismatch: %+v", oc)
	}

	// L2 OptionsSchema explicit Label must still override humanized L1 Label.
	pkg := &PackageManifest{
		SchemaVersion:  1,
		ID:             "mpvhub/demo-l1",
		ScriptOptsName: "demo_l1",
		OptionsSchema: []OptionSchemaField{
			{Key: "auto-pause", Label: "Custom L2 Pause Label", Type: "bool", Default: "no"},
		},
	}
	l2Form, err := DiscoverScriptOptsForm(cfgDir, pkg, locked)
	if err != nil {
		t.Fatalf("DiscoverScriptOptsForm L2 failed: %v", err)
	}
	if l2Form.Fields[0].Key != "auto-pause" || l2Form.Fields[0].Label != "Custom L2 Pause Label" {
		t.Fatalf("L2 explicit Label should win over humanized L1 Label: %+v", l2Form.Fields[0])
	}
}
