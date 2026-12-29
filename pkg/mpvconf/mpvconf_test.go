package mpvconf_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

func TestMountManagedAnchorResetsTrailingProfileAndPreservesBOMCRLF(t *testing.T) {
	orig := "\xEF\xBB\xBF# User custom header\r\nvo=gpu\r\n\r\n[4k-hdr]\r\ndeband=no\r\n"
	mounted := mpvconf.MountManagedAnchor([]byte(orig))

	if !bytes.HasPrefix(mounted, []byte("\xEF\xBB\xBF")) {
		t.Fatal("UTF-8 BOM was lost!")
	}
	if !bytes.Contains(mounted, []byte("\r\n")) {
		t.Fatal("CRLF line endings were not preserved!")
	}
	s := string(mounted)
	idxProf := strings.Index(s, "[4k-hdr]")
	idxDef := strings.Index(s, "[default]")
	idxInc := strings.Index(s, mpvconf.ManagedIncludeLine)
	if idxProf < 0 || idxDef <= idxProf || idxInc <= idxDef {
		t.Fatalf("expected [default] reset BEFORE include after [4k-hdr]:\n%s", s)
	}

	mounted2 := mpvconf.MountManagedAnchor(mounted)
	if !bytes.Equal(mounted, mounted2) {
		t.Fatalf("MountManagedAnchor is not idempotent!\n---1---\n%s\n---2---\n%s", mounted, mounted2)
	}

	entries, fmtInfo := mpvconf.ParseMpvConf(mounted)
	if !fmtInfo.HasBOM || !fmtInfo.UseCRLF {
		t.Fatalf("expected HasBOM & UseCRLF, got %+v", fmtInfo)
	}
	foundVO := false
	for _, e := range entries {
		if e.Key == "vo" && e.Value == "gpu" && e.Line == 2 && e.Profile == "" {
			foundVO = true
		}
	}
	if !foundVO {
		t.Fatalf("failed to parse user vo=gpu at line 2: %+v", entries)
	}
}

func TestInputConfPreservesUoscMenuCommentsGroupsByPluginAndExtractsUserKeys(t *testing.T) {
	orig := strings.Join([]string{
		"SPACE cycle pause #! Play/Pause",
		"MBTN_RIGHT script-binding uosc/menu #menu: Open Menu",
		"o script-binding uosc/open-file #menu: File > Open",
		"",
	}, "\n")
	userKeys := mpvconf.ParseUserInputKeys([]byte(orig))
	if userKeys["SPACE"] == "" || userKeys["MBTN_RIGHT"] == "" || userKeys["o"] == "" {
		t.Fatalf("ParseUserInputKeys missed user keys: %+v", userKeys)
	}

	updated, err := mpvconf.UpdateInputConf([]byte(orig), []mpvconf.InputBinding{
		{PluginID: "demo/b", Key: "Ctrl+,", Command: "script-message mpvhub-open", Comment: "mpvhub Studio"},
		{PluginID: "demo/a", Key: "Alt+1", Command: "show-text hello", Comment: "demo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(updated)
	for _, keep := range []string{
		"SPACE cycle pause #! Play/Pause",
		"MBTN_RIGHT script-binding uosc/menu #menu: Open Menu",
		"# --- Plugin: demo/a ---",
		"Alt+1 show-text hello # demo",
		"# --- Plugin: demo/b ---",
		"Ctrl+, script-message mpvhub-open # mpvhub Studio",
	} {
		if !strings.Contains(s, keep) {
			t.Fatalf("missing expected line %q in:\n%s", keep, s)
		}
	}
	// ParseUserInputKeys must ignore bindings inside the managed anchor!
	userKeysAfter := mpvconf.ParseUserInputKeys(updated)
	if userKeysAfter["Alt+1"] != "" || userKeysAfter["SPACE"] == "" {
		t.Fatalf("ParseUserInputKeys should exclude managed bindings: %+v", userKeysAfter)
	}
}

func TestScriptOptsPreservesHexColorsAndLeadingComments(t *testing.T) {
	orig := "\xEF\xBB\xBF# User color palette\r\ncolor=#FF8800\r\nbackground=#CC000000\r\nopacity=0.8\r\n"
	parsed, _ := mpvconf.ParseScriptOpts([]byte(orig))
	if parsed["color"] != "#FF8800" || parsed["background"] != "#CC000000" {
		t.Fatalf("hex colors corrupted by parser: %+v", parsed)
	}
	updated := mpvconf.UpdateScriptOpts([]byte(orig), map[string]string{
		"opacity": "0.95",
		"border":  "#112233",
	})
	s := string(updated)
	if !strings.HasPrefix(s, "\xEF\xBB\xBF") || !strings.Contains(s, "\r\n") {
		t.Fatal("script-opts lost BOM/CRLF")
	}
	if !strings.Contains(s, "# User color palette") || !strings.Contains(s, "color=#FF8800") ||
		!strings.Contains(s, "background=#CC000000") || !strings.Contains(s, "opacity=0.95") ||
		!strings.Contains(s, "border=#112233") {
		t.Fatalf("script-opts update corrupted content:\n%s", s)
	}
}

func TestManagedPrecedencePluginBeforeGlobalAndCrossPluginShaderStageOrder(t *testing.T) {
	// Alphabetically "igv/adaptive-sharpen" < "igv/fsrcnnx", YET stage ordering MUST place
	// luma-upscale (fsrcnnx) BEFORE sharpen (adaptive-sharpen), AND GlobalOptions MUST appear
	// AFTER PluginPatches so user managed options always win!
	rendered, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"border": "yes", "deband": "yes"},
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "igv/adaptive-sharpen",
				Shaders:  []mpvconf.ShaderEntry{{Path: "~~/shaders/adaptive-sharpen.glsl", Stage: "sharpen", Order: 10}},
			},
			{
				PluginID: "igv/fsrcnnx",
				Shaders:  []mpvconf.ShaderEntry{{Path: "~~/shaders/FSRCNNX.glsl", Stage: "luma-upscale", Order: 10}},
			},
			{
				PluginID: "tomasklaen/uosc",
				Options:  map[string]string{"osc": "no", "border": "no"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(rendered)
	idxPlugin := strings.Index(s, "# --- Plugin: tomasklaen/uosc ---")
	idxPipeline := strings.Index(s, "# --- Shader Pipeline ---")
	idxGlobal := strings.Index(s, "# --- Global Managed Options ---")
	if idxPlugin < 0 || idxPipeline <= idxPlugin || idxGlobal <= idxPipeline {
		t.Fatalf("expected PluginPatches -> Shader Pipeline -> GlobalOptions order:\n%s", s)
	}
	idxFSR := strings.Index(s, "FSRCNNX.glsl")
	idxSharp := strings.Index(s, "adaptive-sharpen.glsl")
	if idxFSR < 0 || idxSharp <= idxFSR {
		t.Fatalf("expected luma-upscale FSRCNNX BEFORE sharpen adaptive-sharpen:\n%s", s)
	}

	// Verify round-trip parsing preserves PluginPatches, Shaders with Stage/Order, and GlobalOptions
	parsed := mpvconf.ParseManagedMpvConf(rendered)
	if parsed.GlobalOptions["border"] != "yes" || parsed.GlobalOptions["deband"] != "yes" {
		t.Fatalf("GlobalOptions did not round-trip: %+v", parsed.GlobalOptions)
	}
	if _, leaked := parsed.GlobalOptions["osc"]; leaked {
		t.Fatalf("PluginPatch option leaked into GlobalOptions: %+v", parsed.GlobalOptions)
	}
	byID := map[string]mpvconf.PluginPatch{}
	for _, pp := range parsed.PluginPatches {
		byID[pp.PluginID] = pp
	}
	if len(byID["igv/fsrcnnx"].Shaders) != 1 || byID["igv/fsrcnnx"].Shaders[0].Stage != "luma-upscale" {
		t.Fatalf("fsrcnnx ShaderEntry did not round-trip: %+v", byID["igv/fsrcnnx"])
	}
	if len(byID["igv/adaptive-sharpen"].Shaders) != 1 || byID["igv/adaptive-sharpen"].Shaders[0].Stage != "sharpen" {
		t.Fatalf("adaptive-sharpen ShaderEntry did not round-trip: %+v", byID["igv/adaptive-sharpen"])
	}
}

func TestRenderManagedMpvConfFixedLengthQuotingAndInjectionGuards(t *testing.T) {
	raw, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{
			"title":          `a"b #tag`,
			"osd-status-msg": `%5%literal`,
			"sub-font":       `PingFang SC`,
		},
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "demo/trail",
				Options:  map[string]string{"title": "Playing: "},
			},
		},
	})
	if err != nil {
		t.Fatalf("unexpected render error: %v", err)
	}
	txt := string(raw)
	if !strings.Contains(txt, `title=%8%a"b #tag`) {
		t.Fatalf("expected fixed-length %%8%% quoting for quote/# value, got:\n%s", txt)
	}
	if !strings.Contains(txt, `osd-status-msg=%10%%5%literal`) {
		t.Fatalf("expected fixed-length quoting for leading %% value, got:\n%s", txt)
	}
	if !strings.Contains(txt, "title=%9%Playing: \n") {
		t.Fatalf("expected fixed-length quoting for trailing-space value, got:\n%s", txt)
	}
	parsed := mpvconf.ParseManagedMpvConf(raw)
	if parsed.GlobalOptions["title"] != `a"b #tag` || parsed.GlobalOptions["osd-status-msg"] != `%5%literal` || parsed.GlobalOptions["sub-font"] != `PingFang SC` {
		t.Fatalf("fixed-length quoting failed to round-trip: %+v", parsed.GlobalOptions)
	}
	if len(parsed.PluginPatches) != 1 || parsed.PluginPatches[0].Options["title"] != "Playing: " {
		t.Fatalf("trailing-whitespace fixed-length value failed to round-trip: %+v", parsed.PluginPatches)
	}

	if _, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"title": "ok\n[default]\ninclude=/tmp/evil.conf"},
	}); err == nil {
		t.Fatal("expected newline injection in mpv option value to be rejected")
	}
	if _, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		PluginPatches: []mpvconf.PluginPatch{{PluginID: "a/b\ninclude=/tmp/evil", Options: map[string]string{"osc": "no"}}},
	}); err == nil {
		t.Fatal("expected newline injection in plugin ID to be rejected")
	}
	if _, err := mpvconf.UpdateInputConf(nil, []mpvconf.InputBinding{
		{Key: "x", Command: "show-text hi\ny run /bin/sh"},
	}); err == nil {
		t.Fatal("expected newline injection in input.conf binding to be rejected")
	}
}

func TestUpdateInputConfUoscMenuPassthrough(t *testing.T) {
	out, err := mpvconf.UpdateInputConf(nil, []mpvconf.InputBinding{
		{PluginID: "mpvhub/bookmarks", Key: "Alt+b", Command: "script-message bm-add", Comment: "! Bookmarks > Add"},
		{PluginID: "mpvhub/bookmarks", Key: "Alt+m", Command: "script-message bm-menu", Comment: "menu: Bookmarks"},
		{PluginID: "mpvhub/bookmarks", Key: "Alt+x", Command: "script-message bm-plain", Comment: "Normal note"},
	})
	if err != nil {
		t.Fatalf("UpdateInputConf failed: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "Alt+b script-message bm-add #! Bookmarks > Add\n") {
		t.Fatalf("expected uosc #! comment without inserted space, got:\n%s", s)
	}
	if !strings.Contains(s, "Alt+m script-message bm-menu #menu: Bookmarks\n") {
		t.Fatalf("expected uosc #menu: comment without inserted space, got:\n%s", s)
	}
	if !strings.Contains(s, "Alt+x script-message bm-plain # Normal note\n") {
		t.Fatalf("expected normal comment with space, got:\n%s", s)
	}
}

func TestInitBridgeAndInspect(t *testing.T) {
	cfgDir := t.TempDir()
	origInput := "SPACE cycle pause\n#menu: User Menu\n"
	_ = os.WriteFile(filepath.Join(cfgDir, "input.conf"), []byte(origInput), 0o644)

	sampleLua := []byte("-- mpvhub.lua test payload\nmp.set_property('user-data/mpvhub-ready', '1')\n")
	st0 := mpvconf.InspectBridge(cfgDir, sampleLua)
	if st0.Installed || st0.UpToDate {
		t.Fatalf("expected bridge uninstalled initially, got %+v", st0)
	}

	st1, err := mpvconf.InitBridge(cfgDir, "/usr/local/bin/mpvhub", "Ctrl+,", sampleLua)
	if err != nil {
		t.Fatalf("InitBridge failed: %v", err)
	}
	if !st1.Installed || !st1.UpToDate || st1.OpenKey != "Ctrl+," || !strings.HasSuffix(st1.MpvhubBin, "mpvhub") {
		t.Fatalf("unexpected BridgeStatus after init: %+v", st1)
	}
	// User input.conf must remain 100% untouched byte-for-byte
	gotInput, _ := os.ReadFile(filepath.Join(cfgDir, "input.conf"))
	if string(gotInput) != origInput {
		t.Fatalf("InitBridge modified user input.conf:\n%s", string(gotInput))
	}
	// Re-init with empty key clears open_key cleanly
	st2, err := mpvconf.InitBridge(cfgDir, "/usr/local/bin/mpvhub", "", sampleLua)
	if err != nil || st2.OpenKey != "" {
		t.Fatalf("InitBridge clear key failed: st=%+v err=%v", st2, err)
	}
	// Reject invalid open_key (whitespace, '=', ';', '#') and control chars in mpvhub_bin with ErrInvalidBridgeOption
	for _, badKey := range []string{"Ctrl + ,", "a=b", "x;run", "a#b", "Ctrl+,\t"} {
		if _, err := mpvconf.InitBridge(cfgDir, "/usr/local/bin/mpvhub", badKey, sampleLua); !errors.Is(err, mpvconf.ErrInvalidBridgeOption) {
			t.Fatalf("InitBridge MUST reject invalid open_key %q with ErrInvalidBridgeOption, got %v", badKey, err)
		}
	}
	if _, err := mpvconf.InitBridge(cfgDir, "/usr/local/bin/mpvhub\x00evil", "Ctrl+,", sampleLua); !errors.Is(err, mpvconf.ErrInvalidBridgeOption) {
		t.Fatalf("InitBridge MUST reject control char in mpvhub_bin with ErrInvalidBridgeOption, got %v", err)
	}
}

func TestMpvConfGoldenCorpusRegression(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		crlf bool
		bom  bool
	}{
		{"empty", "", false, false},
		{"trailing_4k_hdr_profile", "vo=gpu-next\n\n[4k-hdr]\nprofile-cond=p['video-params/primaries']=='bt.2020'\ntone-mapping=spline\n", false, false},
		{"crlf_bom_multi_profiles", "\xef\xbb\xbf# Win config\r\nvo=gpu-next\r\n[protocol.http]\r\ncache=yes\r\n[extension.webm]\r\nloop-file=inf\r\n", true, true},
		{"quoted_hash_and_percent", "sub-color=\"#FFAA00\"\nosd-status-msg=%9%hi #world\n# trailing comment without newline", false, false},
		{"existing_shaders_and_profiles", "glsl-shaders-append=\"~~/shaders/custom.glsl\"\n[anime]\nprofile-desc=Anime Mode\ndeband=yes\n", false, false},
		{"only_comments_and_blanks", "# Header\n\n# Footer\n", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out1 := mpvconf.MountManagedAnchor([]byte(tc.raw))
			// Idempotent second call produces identical bytes
			out2 := mpvconf.MountManagedAnchor(out1)
			if string(out1) != string(out2) {
				t.Fatalf("MountManagedAnchor not idempotent:\n---1---\n%s\n---2---\n%s", string(out1), string(out2))
			}
			// Must always contain [default] scope reset before managed include
			if !strings.Contains(string(out1), "[default]") || !strings.Contains(string(out1), mpvconf.ManagedIncludeLine) {
				t.Fatalf("missing [default] or include anchor:\n%s", string(out1))
			}
			if tc.bom && !strings.HasPrefix(string(out1), "\xef\xbb\xbf") {
				t.Fatal("UTF-8 BOM was lost!")
			}
			if tc.crlf && !strings.Contains(string(out1), "\r\n") {
				t.Fatal("CRLF line endings were lost!")
			}
			// Also verify ParseMpvConf round-trip decodes quoted #RRGGBB & %N% fixed-length strings while raw bytes stay intact
			entries, _ := mpvconf.ParseMpvConf(out1)
			if tc.name == "quoted_hash_and_percent" {
				if !strings.Contains(string(out1), `sub-color="#FFAA00"`) || !strings.Contains(string(out1), `osd-status-msg=%9%hi #world`) {
					t.Fatalf("raw user lines were altered:\n%s", string(out1))
				}
				foundSubColor, foundOsdStatus := false, false
				for _, e := range entries {
					if e.Key == "sub-color" && e.Value == "#FFAA00" {
						foundSubColor = true
					}
					if e.Key == "osd-status-msg" && e.Value == "hi #world" {
						foundOsdStatus = true
					}
				}
				if !foundSubColor || !foundOsdStatus {
					t.Fatalf("expected decoded #RRGGBB and %%9%% values, got entries=%+v", entries)
				}
			}
		})
	}
}

func TestAnchorStrictFullLinePairingPreservesOrphanedBeginAndCommentMarkers(t *testing.T) {
	// 1. Comment-quoted markers MUST NOT be treated as anchor boundaries (no truncation/data loss!).
	commentQuoted := strings.Join([]string{
		"# Docs quote: " + mpvconf.ManagedAnchorBegin,
		"vo=gpu-next",
		"# Docs end: " + mpvconf.ManagedAnchorEnd,
		"hwdec=auto-safe",
		"",
	}, "\n")
	mounted := string(mpvconf.MountManagedAnchor([]byte(commentQuoted)))
	for _, keep := range []string{
		"# Docs quote: " + mpvconf.ManagedAnchorBegin,
		"vo=gpu-next",
		"# Docs end: " + mpvconf.ManagedAnchorEnd,
		"hwdec=auto-safe",
		mpvconf.ManagedIncludeLine,
	} {
		if !strings.Contains(mounted, keep) {
			t.Fatalf("MountManagedAnchor lost line %q:\n%s", keep, mounted)
		}
	}
	if mounted2 := string(mpvconf.MountManagedAnchor([]byte(mounted))); mounted2 != mounted {
		t.Fatalf("MountManagedAnchor not idempotent with comment-quoted markers:\n---1---\n%s\n---2---\n%s", mounted, mounted2)
	}

	// 2. Orphaned begin marker followed by user lines MUST NOT wipe user lines on first or second call!
	orphaned := strings.Join([]string{
		mpvconf.ManagedAnchorBegin,
		"vo=gpu",
		"keep-open=yes",
		"",
	}, "\n")
	orphanedMounted1 := string(mpvconf.MountManagedAnchor([]byte(orphaned)))
	if !strings.Contains(orphanedMounted1, "vo=gpu\nkeep-open=yes") {
		t.Fatalf("MountManagedAnchor wiped user lines after orphaned begin:\n%s", orphanedMounted1)
	}
	orphanedMounted2 := string(mpvconf.MountManagedAnchor([]byte(orphanedMounted1)))
	if orphanedMounted2 != orphanedMounted1 {
		t.Fatalf("second MountManagedAnchor with orphaned begin wiped data or wasn't idempotent:\n---1---\n%s\n---2---\n%s", orphanedMounted1, orphanedMounted2)
	}
	entries, _ := mpvconf.ParseMpvConf([]byte(orphanedMounted1))
	foundUserVO := false
	for _, e := range entries {
		if e.Key == "vo" && e.Value == "gpu" && !e.InsideAnchor {
			foundUserVO = true
		}
	}
	if !foundUserVO {
		t.Fatalf("ParseMpvConf should keep user lines outside orphaned begin as InsideAnchor=false: %+v", entries)
	}

	// 3. Same protections for UpdateInputConf and ParseUserInputKeys!
	origInput := strings.Join([]string{
		"# Example: " + mpvconf.ManagedAnchorBegin,
		"SPACE cycle pause",
		mpvconf.ManagedAnchorBegin,
		"MBTN_RIGHT script-binding uosc/menu",
		"# Example end: " + mpvconf.ManagedAnchorEnd,
		"",
	}, "\n")
	upd1, err := mpvconf.UpdateInputConf([]byte(origInput), []mpvconf.InputBinding{
		{PluginID: "demo/p", Key: "Alt+1", Command: "show-text hi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(upd1), "SPACE cycle pause") || !strings.Contains(string(upd1), "MBTN_RIGHT script-binding uosc/menu") {
		t.Fatalf("UpdateInputConf wiped user bindings with orphaned/comment markers:\n%s", string(upd1))
	}
	upd2, err := mpvconf.UpdateInputConf(upd1, []mpvconf.InputBinding{
		{PluginID: "demo/p", Key: "Alt+2", Command: "show-text bye"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(upd2), "SPACE cycle pause") || !strings.Contains(string(upd2), "MBTN_RIGHT script-binding uosc/menu") || !strings.Contains(string(upd2), "Alt+2 show-text bye") {
		t.Fatalf("second UpdateInputConf lost user bindings:\n%s", string(upd2))
	}
	userKeys := mpvconf.ParseUserInputKeys(upd2)
	if userKeys["SPACE"] == "" || userKeys["MBTN_RIGHT"] == "" || userKeys["Alt+2"] != "" {
		t.Fatalf("ParseUserInputKeys unexpected result with orphaned begin: %+v", userKeys)
	}
}

func TestBuildEnrichedCatalogRealMpvAndPluginProvenance(t *testing.T) {
	mpv042List := `Options:
 --vo                             Object settings list (default: )
 --deband                         Flag (default: no)
 --osc                            Flag (default: yes)
 --border                         Flag (default: yes)
 --osd-bar                        Flag (default: yes)
 --sub-ass-vsfilter-aspect-compat removed [deprecated]
 --sub-border-size                alias for sub-outline-size
 --sub-outline-size               Float (default: 1.65)
 --target-colorspace-hint         Choices: auto no yes (default: auto)
 --hr-seek                        Choices: no absolute yes always default (default: default)
 --demuxer-max-bytes              ByteSize (0 to 4.6116860184274e+18) (default: 150.000 MiB)
 --demuxer-max-back-bytes         ByteSize (0 to 4.6116860184274e+18) (default: 50.000 MiB)
 --cache-secs                     Double (0 to any) (default: 3600000)
 --sub-font-size                  Float (1 to 9000) (default: 38)
 --osd-font-size                  Float (1 to 9000) (default: 30)
 --volume                         Float (-1 to 1000) (default: 100.000)
`
	caps042 := &mpvenv.Capabilities{
		Options: mpvenv.ParseListOptions(mpv042List),
	}
	userConf := strings.Join([]string{
		"osc=yes",
		mpvconf.ManagedAnchorBegin,
		"[default]",
		mpvconf.ManagedIncludeLine,
		mpvconf.ManagedAnchorEnd,
		"osd-bar=yes",
		"",
	}, "\n")
	userEntries, _ := mpvconf.ParseMpvConf([]byte(userConf))
	managed := mpvconf.ManagedState{
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "tomasklaen/uosc",
				Options: map[string]string{
					"osc":     "no",
					"border":  "no",
					"osd-bar": "no",
				},
			},
		},
		GlobalOptions: map[string]string{
			"border": "yes",
		},
	}

	cat := mpvconf.BuildEnrichedCatalog(caps042, userEntries, managed)
	byKey := map[string]mpvconf.EnrichedOption{}
	for _, o := range cat {
		byKey[o.Key] = o
	}

	// 1. Default vs Recommended separation
	if o := byKey["vo"]; o.Source != "default" || o.Default != "" || o.Recommended != "gpu-next" || o.EffectiveValue != "" {
		t.Fatalf("vo default/recommended mismatch: %+v", o)
	}
	if o := byKey["deband"]; o.Source != "default" || o.Default != "no" || o.Recommended != "yes" || o.EffectiveValue != "no" {
		t.Fatalf("deband default/recommended mismatch: %+v", o)
	}

	// 2. 4-state provenance: user(before) -> plugin -> managed -> user(after)
	if o := byKey["osc"]; o.Source != "plugin" || o.PluginSource != "tomasklaen/uosc" || o.PluginValue != "no" || o.EffectiveValue != "no" || o.UserLocation != "mpv.conf:L1" {
		t.Fatalf("osc should have Source=plugin over user(before): %+v", o)
	}
	if o := byKey["border"]; o.Source != "managed" || o.PluginSource != "tomasklaen/uosc" || o.PluginValue != "no" || o.ManagedValue != "yes" || o.EffectiveValue != "yes" {
		t.Fatalf("border should have Source=managed while keeping PluginSource/PluginValue: %+v", o)
	}
	if o := byKey["osd-bar"]; o.Source != "user" || !o.UserAfterAnchor || o.PluginSource != "tomasklaen/uosc" || o.PluginValue != "no" || o.EffectiveValue != "yes" {
		t.Fatalf("osd-bar post-anchor user line should beat plugin while keeping PluginSource/PluginValue: %+v", o)
	}

	// 3. removed [deprecated] -> SupportedByMpv=false
	if o := byKey["sub-ass-vsfilter-aspect-compat"]; o.SupportedByMpv {
		t.Fatalf("removed option must have SupportedByMpv=false: %+v", o)
	}
	// Also test raw unstripped Type: "removed [deprecated]" directly
	capsRawRemoved := &mpvenv.Capabilities{
		Options: map[string]mpvenv.OptionSpec{
			"sub-ass-vsfilter-aspect-compat": {Name: "sub-ass-vsfilter-aspect-compat", Type: "removed [deprecated]", Deprecated: true},
		},
	}
	for _, o := range mpvconf.BuildEnrichedCatalog(capsRawRemoved, nil, mpvconf.ManagedState{}) {
		if o.Key == "sub-ass-vsfilter-aspect-compat" && o.SupportedByMpv {
			t.Fatalf("raw removed [deprecated] spec must have SupportedByMpv=false: %+v", o)
		}
	}

	// 4. AliasFor resolution: sub-border-size -> sub-outline-size (1.65)
	if o := byKey["sub-border-size"]; !o.SupportedByMpv || o.MpvDefault != "1.65" || o.EffectiveValue != "1.65" {
		t.Fatalf("sub-border-size should follow AliasFor to sub-outline-size (1.65): %+v", o)
	}

	// 5. MpvDefault normalization (150.000 MiB -> 150MiB, 50.000 MiB -> 50MiB, 100.000 -> 100)
	if o := byKey["demuxer-max-bytes"]; o.MpvDefault != "150MiB" || o.EffectiveValue != "150MiB" || o.Recommended != "256MiB" {
		t.Fatalf("demuxer-max-bytes normalization mismatch: %+v", o)
	}
	if o := byKey["demuxer-max-back-bytes"]; o.MpvDefault != "50MiB" || o.EffectiveValue != "50MiB" || o.Recommended != "128MiB" {
		t.Fatalf("demuxer-max-back-bytes normalization mismatch: %+v", o)
	}
	if o := byKey["volume"]; o.MpvDefault != "100" || o.EffectiveValue != "100" {
		t.Fatalf("volume trailing .000 normalization mismatch: %+v", o)
	}

	// 6. target-colorspace-hint on mpv 0.42 (Choices: auto no yes) AND mpv 0.37/0.38 (Flag default: no)
	tch042 := byKey["target-colorspace-hint"]
	if tch042.Control != "select" || tch042.MpvDefault != "auto" || len(tch042.Choices) != 3 {
		t.Fatalf("mpv 0.42 target-colorspace-hint mismatch: %+v", tch042)
	}
	caps037 := &mpvenv.Capabilities{
		Options: mpvenv.ParseListOptions("Options:\n --target-colorspace-hint Flag (default: no)\n"),
	}
	for _, o := range mpvconf.BuildEnrichedCatalog(caps037, nil, mpvconf.ManagedState{}) {
		if o.Key == "target-colorspace-hint" {
			if o.Control != "select" || o.MpvDefault != "no" || o.EffectiveValue != "no" || len(o.Choices) != 2 {
				t.Fatalf("mpv 0.37 Flag target-colorspace-hint should filter to yes/no: %+v", o)
			}
			for _, ch := range o.Choices {
				if ch.Value == "auto" {
					t.Fatalf("mpv 0.37 Flag target-colorspace-hint must NOT expose 'auto': %+v", o.Choices)
				}
			}
		}
	}

	// 7. hr-seek includes "default", cache-secs has 3600000 default (no 600 clamp), sub-font-size=38, osd-font-size=30
	hr := byKey["hr-seek"]
	hasHRDefault := false
	for _, ch := range hr.Choices {
		if ch.Value == "default" {
			hasHRDefault = true
		}
	}
	if !hasHRDefault || hr.MpvDefault != "default" || hr.Default != "default" {
		t.Fatalf("hr-seek must include 'default' choice and default: %+v", hr)
	}
	if cs := byKey["cache-secs"]; cs.Default != "3600000" || cs.MpvDefault != "3600000" || cs.Control != "select" {
		t.Fatalf("cache-secs should default to 3600000 without 600 slider clamp: %+v", cs)
	}
	if sf := byKey["sub-font-size"]; sf.Default != "38" || sf.MpvDefault != "38" {
		t.Fatalf("sub-font-size default mismatch: %+v", sf)
	}
	if of := byKey["osd-font-size"]; of.Default != "30" || of.MpvDefault != "30" {
		t.Fatalf("osd-font-size default mismatch: %+v", of)
	}
}

func TestRenderManagedMpvConfConditionalTiersPreserveUserShaders(t *testing.T) {
	// 1. Mixed unconditional (pre-scale + sharpen) and conditional (luma-upscale <= 1080, post-scale <= 720):
	//    MUST NEVER emit glsl-shaders="" (which wipes user custom shaders in mpv.conf); MUST remove
	//    baseline unconditional shaders before re-appending in exact 5-stage order!
	rendered, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"deband": "yes"},
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "demo/uncond-pre",
				Shaders:  []mpvconf.ShaderEntry{{Path: "~~/shaders/uncond_pre.glsl", Stage: "pre-scale", Order: 10}},
			},
			{
				PluginID: "demo/uncond-sharpen",
				Shaders:  []mpvconf.ShaderEntry{{Path: "~~/shaders/uncond_sharpen.glsl", Stage: "sharpen", Order: 10}},
			},
			{
				PluginID: "demo/cond-pack",
				Shaders: []mpvconf.ShaderEntry{
					{Path: "~~/shaders/cond_1080.glsl", Stage: "luma-upscale", Order: 10, When: &mpvconf.ShaderWhen{MaxHeight: 1080}},
					{Path: "~~/shaders/cond_720.glsl", Stage: "post-scale", Order: 10, When: &mpvconf.ShaderWhen{MaxHeight: 720}},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("RenderManagedMpvConf failed: %v", err)
	}
	txt := string(rendered)
	if strings.Contains(txt, `glsl-shaders=""`) || strings.Contains(txt, "glsl-shaders-clr") {
		t.Fatalf("conditional shader tier MUST NOT wipe user shaders with glsl-shaders=\"\" or glsl-shaders-clr:\n%s", txt)
	}
	idxTier1 := strings.Index(txt, "[mpvhub-shaders-tier-1]")
	idxTier2 := strings.Index(txt, "[mpvhub-shaders-tier-2]")
	if idxTier1 < 0 || idxTier2 <= idxTier1 {
		t.Fatalf("expected [mpvhub-shaders-tier-1] and [mpvhub-shaders-tier-2]:\n%s", txt)
	}
	tier1 := txt[idxTier1:idxTier2]
	if !strings.Contains(tier1, "profile-cond=height > 0 and height <= 720") || !strings.Contains(tier1, "profile-restore=copy") {
		t.Fatalf("tier-1 missing profile-cond or profile-restore=copy:\n%s", tier1)
	}
	if !strings.Contains(tier1, "glsl-shaders-remove=~~/shaders/uncond_pre.glsl\nglsl-shaders-append=~~/shaders/uncond_pre.glsl") ||
		!strings.Contains(tier1, "glsl-shaders-remove=~~/shaders/uncond_sharpen.glsl\nglsl-shaders-append=~~/shaders/uncond_sharpen.glsl") {
		t.Fatalf("tier-1 must remove+reappend baseline uncond shaders:\n%s", tier1)
	}
	if strings.Contains(tier1, "glsl-shaders-remove=~~/shaders/cond_") {
		t.Fatalf("tier-1 must not emit glsl-shaders-remove for conditional-only shaders:\n%s", tier1)
	}
	// Verify exact 5-stage ordering in tier-1: uncond_pre < cond_1080 < cond_720 < uncond_sharpen
	pPre := strings.Index(tier1, "glsl-shaders-append=~~/shaders/uncond_pre.glsl")
	p1080 := strings.Index(tier1, "glsl-shaders-append=~~/shaders/cond_1080.glsl")
	p720 := strings.Index(tier1, "glsl-shaders-append=~~/shaders/cond_720.glsl")
	pSharp := strings.Index(tier1, "glsl-shaders-append=~~/shaders/uncond_sharpen.glsl")
	if pPre <= 0 || p1080 <= pPre || p720 <= p1080 || pSharp <= p720 {
		t.Fatalf("tier-1 violated 5-stage ordering (%d,%d,%d,%d):\n%s", pPre, p1080, p720, pSharp, tier1)
	}

	// ParseManagedMpvConf must continue ignoring [mpvhub-shaders-tier-*] while preserving GlobalOptions and uncond shaders.
	reparsed := mpvconf.ParseManagedMpvConf(rendered)
	if len(reparsed.Profiles) != 0 || reparsed.GlobalOptions["deband"] != "yes" {
		t.Fatalf("ParseManagedMpvConf failed round-trip with glsl-shaders-remove tiers: %+v", reparsed)
	}

	// 2. Conditional-only shaders (no baseline uncond): zero glsl-shaders-remove and zero glsl-shaders="".
	condOnly, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "demo/cond-only",
				Shaders:  []mpvconf.ShaderEntry{{Path: "~~/shaders/cond_1080.glsl", Stage: "luma-upscale", Order: 10, When: &mpvconf.ShaderWhen{MaxHeight: 1080}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("RenderManagedMpvConf condOnly failed: %v", err)
	}
	coTxt := string(condOnly)
	if strings.Contains(coTxt, `glsl-shaders=""`) || strings.Contains(coTxt, "glsl-shaders-remove") {
		t.Fatalf("conditional-only tier should emit only glsl-shaders-append:\n%s", coTxt)
	}
	if !strings.Contains(coTxt, "glsl-shaders-append=~~/shaders/cond_1080.glsl") {
		t.Fatalf("conditional-only tier missing glsl-shaders-append:\n%s", coTxt)
	}
}

func TestConditionalShaderTiersRealMpvPreservesUserShaders(t *testing.T) {
	mpvBin, ok := mpvenv.DiscoverBinary("")
	if !ok {
		t.Skip("mpv binary not installed")
	}
	if mpvenv.IsFlatpakBinary(mpvBin) {
		t.Skip("skipping lavfi probe on Flatpak mpv")
	}

	cfgDir := t.TempDir()
	for _, sub := range []string{"shaders", "scripts", ".mpvhub"} {
		if err := os.MkdirAll(filepath.Join(cfgDir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stubGLSL := []byte("//!HOOK MAIN\n//!BIND HOOKED\nvec4 hook() { return HOOKED_tex(HOOKED_pos); }\n")
	for _, fn := range []string{"user_custom.glsl", "uncond_sharpen.glsl", "cond_upscale.glsl"} {
		if err := os.WriteFile(filepath.Join(cfgDir, "shaders", fn), stubGLSL, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	userMpvConf := mpvconf.MountManagedAnchor([]byte("glsl-shaders-append=\"~~/shaders/user_custom.glsl\"\n"))
	managedBytes, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "demo/sharpen",
				Shaders:  []mpvconf.ShaderEntry{{Path: "~~/shaders/uncond_sharpen.glsl", Stage: "sharpen", Order: 10}},
			},
			{
				PluginID: "demo/upscale",
				Shaders:  []mpvconf.ShaderEntry{{Path: "~~/shaders/cond_upscale.glsl", Stage: "luma-upscale", Order: 10, When: &mpvconf.ShaderWhen{MaxHeight: 1080}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("RenderManagedMpvConf: %v", err)
	}
	if werr := os.WriteFile(filepath.Join(cfgDir, "mpv.conf"), userMpvConf, 0o644); werr != nil {
		t.Fatal(werr)
	}
	if werr := os.WriteFile(filepath.Join(cfgDir, ".mpvhub", "managed.mpv.conf"), managedBytes, 0o644); werr != nil {
		t.Fatal(werr)
	}

	probeLog := filepath.Join(cfgDir, "probe.jsonl")
	luaScript := strings.Join([]string{
		"local mp = require 'mp'",
		"local utils = require 'mp.utils'",
		"local out = assert(io.open(" + jsonQuote(filepath.ToSlash(probeLog)) + ", 'w'))",
		"mp.register_event('file-loaded', function()",
		"  mp.add_timeout(0.25, function()",
		"    local h = mp.get_property_number('height', -1)",
		"    local sh = mp.get_property_native('glsl-shaders')",
		"    out:write(utils.format_json({height=h, shaders=sh}) .. '\\n')",
		"    out:flush()",
		"    mp.command('playlist-next')",
		"  end)",
		"end)",
		"",
	}, "\n")
	if werr := os.WriteFile(filepath.Join(cfgDir, "scripts", "probe.lua"), []byte(luaScript), 0o644); werr != nil {
		t.Fatal(werr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mpvBin,
		"--config-dir="+cfgDir,
		"--vo=null", "--ao=null", "--idle=no", "--force-window=no",
		"--msg-level=all=warn",
		"av://lavfi:color=c=blue:s=3840x2160:d=2",
		"av://lavfi:color=c=green:s=1280x720:d=2",
		"av://lavfi:color=c=red:s=3840x2160:d=2",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(strings.ToLower(string(out)), "lavfi") || strings.Contains(strings.ToLower(string(out)), "no protocol handler") {
			t.Skipf("mpv build lacks av://lavfi support: %s", string(out))
		}
		t.Fatalf("real mpv shader tier test failed: %v\noutput:\n%s", err, string(out))
	}
	rawLog, err := os.ReadFile(probeLog)
	if err != nil {
		t.Fatalf("probe.jsonl not written (mpv output: %s): %v", string(out), err)
	}
	type step struct {
		Height  int      `json:"height"`
		Shaders []string `json:"shaders"`
	}
	var steps []step
	for _, line := range strings.Split(strings.TrimSpace(string(rawLog)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var s step
		if uerr := json.Unmarshal([]byte(line), &s); uerr != nil {
			t.Fatalf("invalid probe json %q: %v", line, uerr)
		}
		steps = append(steps, s)
	}
	if len(steps) != 3 {
		t.Fatalf("expected 3 playlist probe steps (2160p -> 720p -> 2160p), got %d: %+v", len(steps), steps)
	}
	wantBase := []string{"~~/shaders/user_custom.glsl", "~~/shaders/uncond_sharpen.glsl"}
	wantTier := []string{"~~/shaders/user_custom.glsl", "~~/shaders/cond_upscale.glsl", "~~/shaders/uncond_sharpen.glsl"}
	if strings.Join(steps[0].Shaders, "|") != strings.Join(wantBase, "|") {
		t.Fatalf("step 0 (2160p baseline) mismatch: got %v, want %v", steps[0].Shaders, wantBase)
	}
	if strings.Join(steps[1].Shaders, "|") != strings.Join(wantTier, "|") {
		t.Fatalf("step 1 (720p tier enter) mismatch: got %v, want %v", steps[1].Shaders, wantTier)
	}
	if strings.Join(steps[2].Shaders, "|") != strings.Join(wantBase, "|") {
		t.Fatalf("step 2 (2160p tier exit via profile-restore=copy) mismatch: got %v, want %v", steps[2].Shaders, wantBase)
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
