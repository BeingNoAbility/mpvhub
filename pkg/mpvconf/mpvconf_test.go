package mpvconf_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

func TestMountManagedAnchorResetsTrailingProfileAndPreservesBOMCRLF(t *testing.T) {
	// User file with UTF-8 BOM, CRLF endings, and a trailing [4k-hdr] profile!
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

	// Idempotent re-mount produces identical output
	mounted2 := mpvconf.MountManagedAnchor(mounted)
	if !bytes.Equal(mounted, mounted2) {
		t.Fatalf("MountManagedAnchor is not idempotent!\n---1---\n%s\n---2---\n%s", mounted, mounted2)
	}

	// Parsing strips BOM so line 1 is properly recognized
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

func TestInputConfPreservesUoscMenuCommentsVerbatim(t *testing.T) {
	orig := strings.Join([]string{
		"SPACE cycle pause #! Play/Pause",
		"MBTN_RIGHT script-binding uosc/menu #menu: Open Menu",
		"o script-binding uosc/open-file #menu: File > Open",
		"",
	}, "\n")
	updated, err := mpvconf.UpdateInputConf([]byte(orig), []mpvconf.InputBinding{
		{Key: "Ctrl+,", Command: "script-message mpvhub-open", Comment: "mpvhub Studio"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(updated)
	for _, keep := range []string{
		"SPACE cycle pause #! Play/Pause",
		"MBTN_RIGHT script-binding uosc/menu #menu: Open Menu",
		"o script-binding uosc/open-file #menu: File > Open",
		"Ctrl+, script-message mpvhub-open # mpvhub Studio",
	} {
		if !strings.Contains(s, keep) {
			t.Fatalf("missing expected line %q in:\n%s", keep, s)
		}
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

	// Modify mpv.conf & create managed.mpv.conf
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

	// Rollback must restore exact original mpv.conf bytes, delete newly-created managed.mpv.conf, AND keep symlink intact!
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

	// Persist ignore and verify ignored flag + lowered warning count
	if err := mpvconf.SaveDoctorIgnores(cfgDir, []string{"deprecated-gpu-hq"}); err != nil {
		t.Fatal(err)
	}
	rep2 := mpvconf.RunDoctor(context.Background(), env, nil)
	if rep2.WarningCount >= rep.WarningCount {
		t.Fatalf("expected warning count to drop after ignoring finding: before=%d after=%d", rep.WarningCount, rep2.WarningCount)
	}

	// Verify Doctor merges PluginPatches (installing uosc with osc=no clears dual-osc-conflict!)
	managedWithUosc, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"deband": "yes"},
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID:    "tomasklaen/uosc",
				Options:     map[string]string{"osc": "no", "osd-bar": "no"},
				ShaderFiles: []string{"~~/shaders/stage1.glsl", "~~/shaders/stage2.glsl"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(cfgDir, ".mpvhub"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, ".mpvhub", "managed.mpv.conf"), managedWithUosc, 0o644)

	parsed := mpvconf.ParseManagedMpvConf(managedWithUosc)
	if len(parsed.PluginPatches) != 1 || len(parsed.PluginPatches[0].ShaderFiles) != 2 || parsed.PluginPatches[0].ShaderFiles[1] != "~~/shaders/stage2.glsl" {
		t.Fatalf("ordered ShaderFiles did not round-trip cleanly: %+v", parsed.PluginPatches)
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

func TestAtomicWriteWithCASRecordsRelativeSnapshotPathAndRollsBack(t *testing.T) {
	cfgDir := t.TempDir()
	optFile := filepath.Join(cfgDir, "script-opts", "demo.json")
	_ = os.MkdirAll(filepath.Dir(optFile), 0o755)
	_ = os.WriteFile(optFile, []byte(`{"v":1}`), 0o644)

	_, rev1, err := mpvconf.ReadFileWithRevision(optFile)
	if err != nil {
		t.Fatal(err)
	}
	snapRoot := mpvconf.SnapshotsDir(cfgDir)
	_, conflict, err := mpvconf.AtomicWriteWithCAS(cfgDir, optFile, snapRoot, "ext-save", []byte(`{"v":2}`), &rev1)
	if err != nil || conflict != nil {
		t.Fatalf("AtomicWriteWithCAS failed: conflict=%+v err=%v", conflict, err)
	}
	snaps, err := mpvconf.ListSnapshots(cfgDir)
	if err != nil || len(snaps) != 1 || snaps[0].Files[0].RelPath != "script-opts/demo.json" {
		t.Fatalf("snapshot must preserve full script-opts/ relpath: %+v err=%v", snaps, err)
	}
	if _, err := mpvconf.RollbackSnapshot(cfgDir, snaps[0].ID); err != nil {
		t.Fatalf("RollbackSnapshot failed: %v", err)
	}
	got, _ := os.ReadFile(optFile)
	if string(got) != `{"v":1}` {
		t.Fatalf("expected script-opts/demo.json rolled back to v:1, got %q", string(got))
	}
	if _, err := os.Stat(filepath.Join(cfgDir, "demo.json")); !os.IsNotExist(err) {
		t.Fatal("rollback polluted mpv config root instead of restoring script-opts/demo.json!")
	}
}

func TestRenderManagedMpvConfFixedLengthQuotingAndInjectionGuards(t *testing.T) {
	// Values containing quotes, '#', leading '%', or trailing whitespace MUST use mpv native %<len>%value syntax and round-trip cleanly.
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
		t.Fatalf("trailing-whitespace fixed-length value failed to round-trip in ParseManagedMpvConf: %+v", parsed.PluginPatches)
	}
	entries, _ := mpvconf.ParseMpvConf(raw)
	foundTrailing := false
	for _, e := range entries {
		if e.Key == "title" && e.Value == "Playing: " {
			foundTrailing = true
		}
	}
	if !foundTrailing {
		t.Fatalf("trailing-whitespace fixed-length value failed to round-trip in ParseMpvConf: %+v", entries)
	}

	// Newline/control-char injection in value, key, plugin ID, and input binding MUST be rejected!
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
