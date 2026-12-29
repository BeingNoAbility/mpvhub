package mpvconf_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
	if !(idxProf >= 0 && idxDef > idxProf && idxInc > idxDef) {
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
	if !(idxPlugin >= 0 && idxPipeline > idxPlugin && idxGlobal > idxPipeline) {
		t.Fatalf("expected PluginPatches -> Shader Pipeline -> GlobalOptions order:\n%s", s)
	}
	idxFSR := strings.Index(s, "FSRCNNX.glsl")
	idxSharp := strings.Index(s, "adaptive-sharpen.glsl")
	if !(idxFSR >= 0 && idxSharp > idxFSR) {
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

func TestSnapshotAndRollbackByteIdenticalAndSymlinkSafe(t *testing.T) {
	td := t.TempDir()
	realDir := filepath.Join(td, "stow")
	cfgDir := filepath.Join(td, "mpv")
	_ = os.MkdirAll(realDir, 0o755)
	_ = os.MkdirAll(cfgDir, 0o755)

	realConf := filepath.Join(realDir, "mpv.conf")
	origBytes := []byte("# original\nvo=gpu\n")
	_ = os.WriteFile(realConf, origBytes, 0o644)

	linkConf := filepath.Join(cfgDir, "mpv.conf")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(realConf, linkConf); err != nil {
			t.Fatal(err)
		}
	} else {
		linkConf = realConf
	}

	snap, err := mpvconf.CreateSnapshot(cfgDir, "", "test-commit", []string{"mpv.conf", mpvconf.ManagedRelPath})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := mpvconf.AtomicWriteFile(linkConf, mpvconf.MountManagedAnchor(origBytes)); err != nil {
		t.Fatal(err)
	}
	managedPath := filepath.Join(cfgDir, filepath.FromSlash(mpvconf.ManagedRelPath))
	rendered, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"deband": "yes"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mpvconf.AtomicWriteFile(managedPath, rendered); err != nil {
		t.Fatal(err)
	}

	if _, err := mpvconf.RollbackSnapshot(cfgDir, snap.ID); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(realConf)
	if !bytes.Equal(restored, origBytes) {
		t.Fatalf("rollback mismatch:\ngot:  %q\nwant: %q", restored, origBytes)
	}
	if _, err := os.Stat(managedPath); !os.IsNotExist(err) {
		t.Fatalf("expected newly-created managed.mpv.conf to be removed on rollback")
	}
	if runtime.GOOS != "windows" {
		st, err := os.Lstat(linkConf)
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Fatal("rollback destroyed dotfiles symlink")
		}
	}
}

func TestConfigDoctorDetectsPitfallsAndPersistsIgnores(t *testing.T) {
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts", "uosc"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "mpv.conf"), []byte("profile=gpu-hq\nsub-ass-override=force\n"), 0o644)

	env := mpvenv.EnvInfo{MpvFound: false, ConfigDir: cfgDir}
	rep := mpvconf.RunDoctor(context.Background(), env, nil)
	ids := make(map[string]bool)
	for _, f := range rep.Findings {
		ids[f.ID] = true
	}
	for _, want := range []string{"deprecated-gpu-hq", "dual-osc-conflict", "sub-ass-override-destructive"} {
		if !ids[want] {
			t.Fatalf("expected Config Doctor finding %q, got %+v", want, rep.Findings)
		}
	}

	if err := mpvconf.SaveDoctorIgnores(cfgDir, []string{"deprecated-gpu-hq"}); err != nil {
		t.Fatal(err)
	}
	rep2 := mpvconf.RunDoctor(context.Background(), env, nil)
	if rep2.WarningCount >= rep.WarningCount {
		t.Fatalf("expected warning count to drop after ignoring finding: before=%d after=%d", rep.WarningCount, rep2.WarningCount)
	}

	managedWithUosc, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"deband": "yes"},
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "tomasklaen/uosc",
				Options:  map[string]string{"osc": "no", "osd-bar": "no"},
				Shaders: []mpvconf.ShaderEntry{
					{Path: "~~/shaders/stage1.glsl", Stage: "pre-scale", Order: 10},
					{Path: "~~/shaders/stage2.glsl", Stage: "post-scale", Order: 20},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(cfgDir, ".mpvhub"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, ".mpvhub", "managed.mpv.conf"), managedWithUosc, 0o644)

	parsed := mpvconf.ParseManagedMpvConf(managedWithUosc)
	if len(parsed.PluginPatches) != 1 || len(parsed.PluginPatches[0].Shaders) != 2 || parsed.PluginPatches[0].Shaders[1].Path != "~~/shaders/stage2.glsl" {
		t.Fatalf("ordered Shaders did not round-trip cleanly: %+v", parsed.PluginPatches)
	}
	if _, leaked := parsed.GlobalOptions["osc"]; leaked {
		t.Fatalf("PluginPatch option leaked into GlobalOptions: %+v", parsed.GlobalOptions)
	}

	rep3 := mpvconf.RunDoctor(context.Background(), env, nil)
	for _, f := range rep3.Findings {
		if f.ID == "dual-osc-conflict" {
			t.Fatalf("Doctor falsely reported dual-osc-conflict even though uosc PluginPatch sets osc=no!")
		}
	}
}

func TestAtomicWriteWithCASModeEnforces0600AndRedacts409Secrets(t *testing.T) {
	cfgDir := t.TempDir()
	optFile := filepath.Join(cfgDir, "script-opts", "secret_demo.json")
	_ = os.MkdirAll(filepath.Dir(optFile), 0o755)
	_ = os.WriteFile(optFile, []byte(`{"apiKey":"SUPER_SECRET_V1"}`), 0o644)

	_, rev1, err := mpvconf.ReadFileWithRevision(optFile)
	if err != nil {
		t.Fatal(err)
	}
	snapRoot := mpvconf.SnapshotsDir(cfgDir)
	_, conflict, err := mpvconf.AtomicWriteWithCASMode(cfgDir, optFile, snapRoot, "ext-save", []byte(`{"apiKey":"SUPER_SECRET_V2"}`), &rev1, 0o600, true)
	if err != nil || conflict != nil {
		t.Fatalf("AtomicWriteWithCASMode failed: conflict=%+v err=%v", conflict, err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(optFile)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 permissions on secret file, got %o", st.Mode().Perm())
		}
	}

	// Simulate stale CAS write with redactSecretsOnConflict=true -> 409 MUST NOT leak SUPER_SECRET_V2!
	_, conflict2, err := mpvconf.AtomicWriteWithCASMode(cfgDir, optFile, snapRoot, "ext-save", []byte(`{"apiKey":"NEW"}`), &rev1, 0o600, true)
	if err != nil || conflict2 == nil {
		t.Fatalf("expected CAS conflict, got conflict=%+v err=%v", conflict2, err)
	}
	if !conflict2.SecretsRedacted || strings.Contains(conflict2.CurrentDiskText, "SUPER_SECRET_V2") || strings.Contains(conflict2.DiskDiffFromExpected, "SUPER_SECRET_V2") {
		t.Fatalf("409 CAS conflict leaked secret plaintext: %+v", conflict2)
	}

	snaps, err := mpvconf.ListSnapshots(cfgDir)
	if err != nil || len(snaps) != 1 || snaps[0].Files[0].RelPath != "script-opts/secret_demo.json" {
		t.Fatalf("snapshot must preserve full script-opts/ relpath: %+v err=%v", snaps, err)
	}
	if _, err := mpvconf.RollbackSnapshot(cfgDir, snaps[0].ID); err != nil {
		t.Fatalf("RollbackSnapshot failed: %v", err)
	}
	got, _ := os.ReadFile(optFile)
	if string(got) != `{"apiKey":"SUPER_SECRET_V1"}` {
		t.Fatalf("expected rollback to V1, got %q", string(got))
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

func TestRunDoctorMissingSystemDepsWarning(t *testing.T) {
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, ".mpvhub"), 0o755)
	lockJSON := `{
		"version": 1,
		"packages": {
			"dev/enabled-pkg": {"id": "dev/enabled-pkg", "status": "enabled", "systemDeps": ["definitely_missing_doctor_cli_777"]},
			"dev/disabled-pkg": {"id": "dev/disabled-pkg", "status": "disabled", "systemDeps": ["definitely_missing_disabled_cli_888"]}
		}
	}`
	if err := os.WriteFile(filepath.Join(cfgDir, ".mpvhub", "lockfile.json"), []byte(lockJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := mpvconf.RunDoctor(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgDir, MpvFound: false}, nil)
	foundEnabled := false
	for _, f := range rep.Findings {
		if f.Severity == "warning" && strings.Contains(f.ID, "definitely_missing_doctor_cli_777") {
			foundEnabled = true
		}
		if strings.Contains(f.ID, "definitely_missing_disabled_cli_888") {
			t.Fatalf("disabled package systemDeps must not warn in doctor: %+v", f)
		}
	}
	if !foundEnabled {
		t.Fatalf("expected doctor warning for enabled package missing systemDeps, got findings=%+v", rep.Findings)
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

func TestFileRevisionCASJavaScriptSafeIntegerAndForceOverwrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mpv.conf")
	if err := os.WriteFile(cfgPath, []byte("vo=gpu-next\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Simulate Windows NTFS 100ns timestamp that loses precision if serialized as 19-digit UnixNano in JS float64.
	ntfsTime := time.Unix(1766484320, 123456700)
	_ = os.Chtimes(cfgPath, ntfsTime, ntfsTime)

	_, rev, err := mpvconf.ReadFileWithRevision(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	const jsMaxSafeInt = int64(9007199254740991)
	if rev.MtimeUnixMilli <= 0 || rev.MtimeUnixMilli > jsMaxSafeInt {
		t.Fatalf("MtimeUnixMilli=%d must be strictly within JS Number.MAX_SAFE_INTEGER", rev.MtimeUnixMilli)
	}

	// Simulate exact browser JSON.parse -> float64 -> JSON.stringify round-trip.
	wire, _ := json.Marshal(rev)
	var jsObj map[string]any
	if err := json.Unmarshal(wire, &jsObj); err != nil {
		t.Fatal(err)
	}
	roundTripBytes, _ := json.Marshal(jsObj)
	var fromJS mpvconf.FileRevision
	if err := json.Unmarshal(roundTripBytes, &fromJS); err != nil {
		t.Fatal(err)
	}

	// Touch mtime without changing content bytes: CAS MUST succeed (no spurious Windows 409 loop).
	touched := ntfsTime.Add(3 * time.Second)
	_ = os.Chtimes(cfgPath, touched, touched)
	newRev, conflict, err := mpvconf.AtomicWriteWithCAS(dir, cfgPath, mpvconf.SnapshotsDir(dir), "js-roundtrip", []byte("vo=gpu-next\r\nhwdec=auto-safe\r\n"), &fromJS)
	if err != nil || conflict != nil {
		t.Fatalf("expected CAS write to succeed after JS float64 roundtrip & mtime touch, conflict=%+v err=%v", conflict, err)
	}

	// External byte modification MUST trigger 409 conflict, and retrying with conflict.ActualRevision MUST succeed!
	if err := os.WriteFile(cfgPath, []byte("vo=gpu\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, conflict2, err := mpvconf.AtomicWriteWithCAS(dir, cfgPath, mpvconf.SnapshotsDir(dir), "stale-write", []byte("vo=gpu-next\r\n"), &newRev)
	if err != nil || conflict2 == nil {
		t.Fatalf("expected CASConflictError after external byte edit, got conflict=%+v err=%v", conflict2, err)
	}
	actual := conflict2.ActualRevision
	if _, conflict3, err := mpvconf.AtomicWriteWithCAS(dir, cfgPath, mpvconf.SnapshotsDir(dir), "force-overwrite", []byte("vo=gpu-next\r\n"), &actual); err != nil || conflict3 != nil {
		t.Fatalf("expected force overwrite with conflict.ActualRevision to succeed, conflict=%+v err=%v", conflict3, err)
	}
}

func TestPostAnchorUserLinesOverrideManagedInCatalogAndDoctor(t *testing.T) {
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, ".mpvhub"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts", "uosc"), 0o755)

	// mpv.conf has:
	//   L1: vo=gpu (BEFORE anchor -> overridden by managed vo=gpu-next)
	//   L2: keep-open=no (BEFORE anchor -> overridden by managed keep-open=yes)
	//   L4-L7: managed anchor block
	//   L9: hwdec=no (AFTER anchor -> overrides managed hwdec=auto-safe!)
	//   L10: osc=yes (AFTER anchor -> overrides uosc plugin patch osc=no!)
	//   L11-L12: [custom-hdr] deband=no (profile block after anchor -> does NOT override top-level)
	userConf := strings.Join([]string{
		"vo=gpu",
		"keep-open=no",
		"",
		mpvconf.ManagedAnchorBegin,
		"[default]",
		mpvconf.ManagedIncludeLine,
		mpvconf.ManagedAnchorEnd,
		"",
		"hwdec=no",
		"osc=yes",
		"[custom-hdr]",
		"deband=no",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cfgDir, "mpv.conf"), []byte(userConf), 0o644); err != nil {
		t.Fatal(err)
	}

	managedState := mpvconf.ManagedState{
		GlobalOptions: map[string]string{
			"vo":        "gpu-next",
			"keep-open": "yes",
			"hwdec":     "auto-safe",
			"deband":    "yes",
		},
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "tomasklaen/uosc",
				Options:  map[string]string{"osc": "no", "osd-bar": "no"},
			},
		},
	}
	managedBytes, err := mpvconf.RenderManagedMpvConf(managedState)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, ".mpvhub", "managed.mpv.conf"), managedBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	entries, _ := mpvconf.ParseMpvConf([]byte(userConf))
	byKey := map[string]mpvconf.ParsedEntry{}
	for _, e := range entries {
		if e.Profile == "" && !e.InsideAnchor {
			byKey[e.Key] = e
		}
	}
	if byKey["vo"].AfterAnchor || byKey["keep-open"].AfterAnchor {
		t.Fatalf("pre-anchor entries must have AfterAnchor=false: %+v", byKey)
	}
	if !byKey["hwdec"].AfterAnchor || byKey["hwdec"].Line != 9 {
		t.Fatalf("expected hwdec at L9 to have AfterAnchor=true, got %+v", byKey["hwdec"])
	}
	if !byKey["osc"].AfterAnchor || byKey["osc"].Line != 10 {
		t.Fatalf("expected osc at L10 to have AfterAnchor=true, got %+v", byKey["osc"])
	}

	cat := mpvconf.BuildEnrichedCatalog(nil, entries, managedState)
	catByKey := map[string]mpvconf.EnrichedOption{}
	for _, opt := range cat {
		catByKey[opt.Key] = opt
	}
	if opt := catByKey["vo"]; opt.Source != "managed" || opt.EffectiveValue != "gpu-next" || opt.UserAfterAnchor || opt.SourceLocation != mpvconf.ManagedRelPath || opt.UserLocation != "mpv.conf:L1" {
		t.Fatalf("pre-anchor vo should be overridden by managed while preserving UserLocation: %+v", opt)
	}
	if opt := catByKey["hwdec"]; opt.Source != "user" || opt.EffectiveValue != "no" || opt.ManagedValue != "auto-safe" || !opt.UserAfterAnchor || opt.SourceLocation != "mpv.conf:L9" || opt.UserLocation != "mpv.conf:L9" {
		t.Fatalf("post-anchor hwdec must override managed and preserve UserLocation: %+v", opt)
	}
	if opt := catByKey["deband"]; opt.Source != "managed" || opt.EffectiveValue != "yes" || opt.UserAfterAnchor || opt.UserLocation != "" {
		t.Fatalf("profile-scoped deband after anchor must NOT override top-level managed option or set UserLocation: %+v", opt)
	}

	rep := mpvconf.RunDoctor(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgDir, MpvFound: false}, nil)
	found := map[string]mpvconf.DoctorFinding{}
	for _, f := range rep.Findings {
		found[f.ID] = f
	}
	if f, ok := found["user-after-anchor-override-hwdec"]; !ok || f.Severity != "warning" || f.Source != "mpv.conf:L9" {
		t.Fatalf("expected user-after-anchor-override-hwdec warning at L9, got %+v", rep.Findings)
	}
	if f, ok := found["user-after-anchor-override-osc"]; !ok || f.Severity != "warning" || f.Source != "mpv.conf:L10" {
		t.Fatalf("expected user-after-anchor-override-osc warning at L10, got %+v", rep.Findings)
	}
	// Because post-anchor osc=yes overrides uosc's osc=no, Doctor MUST detect dual-osc-conflict AND omit futile FixOptions with FixShadowedBy!
	if f, ok := found["dual-osc-conflict"]; !ok || len(f.FixOptions) != 0 || f.FixShadowedBy != "mpv.conf:L10" {
		t.Fatalf("expected dual-osc-conflict with empty FixOptions and FixShadowedBy=mpv.conf:L10, got %+v", f)
	}
	// Similarly hwdec-disabled fires because post-anchor hwdec=no wins, and omits futile FixOptions with FixShadowedBy!
	if f, ok := found["hwdec-disabled"]; !ok || len(f.FixOptions) != 0 || f.FixShadowedBy != "mpv.conf:L9" {
		t.Fatalf("expected hwdec-disabled with empty FixOptions and FixShadowedBy=mpv.conf:L9, got %+v", f)
	}

	// Also test manual Nix/Home Manager style include without anchor comments!
	manualConf := "vo=gpu\ninclude=\"~~/.mpvhub/managed.mpv.conf\"\nvo=sdl\n"
	mEntries, _ := mpvconf.ParseMpvConf([]byte(manualConf))
	var preVO, postVO *mpvconf.ParsedEntry
	for i := range mEntries {
		if mEntries[i].Key == "vo" {
			if mEntries[i].AfterAnchor {
				postVO = &mEntries[i]
			} else {
				preVO = &mEntries[i]
			}
		}
	}
	if preVO == nil || preVO.Value != "gpu" || postVO == nil || postVO.Value != "sdl" || postVO.Line != 3 {
		t.Fatalf("manual include without anchor comments failed AfterAnchor split: %+v", mEntries)
	}
}

func TestDoctorFixShadowedByDeterminismValueEqualityRules7And8AndLocaleGating(t *testing.T) {
	findByID := func(rep mpvconf.DoctorReport, id string) (mpvconf.DoctorFinding, bool) {
		for _, f := range rep.Findings {
			if f.ID == id {
				return f, true
			}
		}
		return mpvconf.DoctorFinding{}, false
	}

	// 1. Value-equality non-shadowing: post-anchor osd-bar=NO already matches desired "no" (case-insensitive),
	//    so dual-osc-conflict MUST NOT be marked shadowed when osc is only set before the anchor!
	cfgEq := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgEq, "scripts", "uosc"), 0o755)
	confEq := strings.Join([]string{
		"osc=yes",
		mpvconf.ManagedAnchorBegin,
		"[default]",
		mpvconf.ManagedIncludeLine,
		mpvconf.ManagedAnchorEnd,
		"osd-bar=NO",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cfgEq, "mpv.conf"), []byte(confEq), 0o644); err != nil {
		t.Fatal(err)
	}
	repEq := mpvconf.RunDoctorWithOptions(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgEq, MpvFound: false}, nil, mpvconf.DoctorOptions{Locale: "en"})
	fEq, ok := findByID(repEq, "dual-osc-conflict")
	if !ok {
		t.Fatalf("expected dual-osc-conflict finding, got %+v", repEq.Findings)
	}
	if fEq.FixShadowedBy != "" || fEq.FixOptions["osc"] != "no" || fEq.FixOptions["osd-bar"] != "no" {
		t.Fatalf("matching post-anchor value osd-bar=NO must NOT shadow dual-osc-conflict fix: %+v", fEq)
	}

	// 2. Deterministic sorted-key shadowing: both osd-bar=yes (L6) and osc=yes (L7) sit after anchor;
	//    "osc" sorts before "osd-bar", so FixShadowedBy MUST ALWAYS be mpv.conf:L7 across repeated runs!
	cfgDet := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDet, "scripts", "uosc"), 0o755)
	confDet := strings.Join([]string{
		mpvconf.ManagedAnchorBegin,
		"[default]",
		mpvconf.ManagedIncludeLine,
		mpvconf.ManagedAnchorEnd,
		"",
		"osd-bar=yes",
		"osc=yes",
		"keep-open=",
		"sub-font=",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cfgDet, "mpv.conf"), []byte(confDet), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		repDet := mpvconf.RunDoctorWithOptions(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgDet, MpvFound: false}, nil, mpvconf.DoctorOptions{Locale: "zh-CN"})
		fDual, ok := findByID(repDet, "dual-osc-conflict")
		if !ok || fDual.FixShadowedBy != "mpv.conf:L7" || len(fDual.FixOptions) != 0 {
			t.Fatalf("run %d: expected deterministic FixShadowedBy=mpv.conf:L7 for dual-osc-conflict, got %+v", i, fDual)
		}
		// Rule 8 (tip-keep-open) post-anchor shadowing via empty keep-open= at L8
		fKeep, ok := findByID(repDet, "tip-keep-open")
		if !ok || fKeep.FixShadowedBy != "mpv.conf:L8" || len(fKeep.FixOptions) != 0 || fKeep.FixSummary != "" {
			t.Fatalf("run %d: expected Rule 8 tip-keep-open shadowed by mpv.conf:L8, got %+v", i, fKeep)
		}
		// Rule 7 (windows-cjk-sub-font) post-anchor shadowing via empty sub-font= at L9 on Windows zh-CN
		fFont, hasFont := findByID(repDet, "windows-cjk-sub-font")
		if runtime.GOOS == "windows" {
			if !hasFont || fFont.FixShadowedBy != "mpv.conf:L9" || len(fFont.FixOptions) != 0 || fFont.FixSummary != "" {
				t.Fatalf("run %d: expected Rule 7 windows-cjk-sub-font shadowed by mpv.conf:L9, got %+v", i, fFont)
			}
		} else if hasFont {
			t.Fatalf("Rule 7 must not fire on non-Windows: %+v", fFont)
		}
	}

	// 3. Rule 7 locale gating: triggers strictly on Windows + zh* locales (NOT en, ja-JP, zha, or empty).
	cfgLoc := t.TempDir()
	for _, tc := range []struct {
		locale   string
		wantRule bool
	}{
		{"en", false},
		{"en-US", false},
		{"ja-JP", false},
		{"zha", false},
		{"", false},
		{"zh", runtime.GOOS == "windows"},
		{"zh-CN", runtime.GOOS == "windows"},
		{"zh-TW", runtime.GOOS == "windows"},
	} {
		rep := mpvconf.RunDoctorWithOptions(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgLoc, MpvFound: false}, nil, mpvconf.DoctorOptions{Locale: tc.locale})
		f, found := findByID(rep, "windows-cjk-sub-font")
		if found != tc.wantRule {
			t.Fatalf("locale=%q (goos=%s): windows-cjk-sub-font found=%v want=%v", tc.locale, runtime.GOOS, found, tc.wantRule)
		}
		if tc.wantRule && (f.FixOptions["sub-font"] != "Microsoft YaHei UI" || f.FixShadowedBy != "") {
			t.Fatalf("locale=%q: expected Microsoft YaHei UI fix without shadowing, got %+v", tc.locale, f)
		}
	}
}
