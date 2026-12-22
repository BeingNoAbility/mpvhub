package mpvconf_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvenv"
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
	updated := mpvconf.UpdateInputConf([]byte(orig), []mpvconf.InputBinding{
		{Key: "Ctrl+,", Command: "script-message mpvhub-open", Comment: "mpvhub Studio"},
	})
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
	if _, err := mpvconf.AtomicWriteFile(managedPath, mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"deband": "yes"},
	})); err != nil {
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
}
