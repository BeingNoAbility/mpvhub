package mpvconf_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

func TestSetBridgeLocaleWritesWithoutSnapshotSpam(t *testing.T) {
	cfgDir := t.TempDir()
	scriptPath := filepath.Join(cfgDir, "scripts", "mpvhub.lua")
	confPath := filepath.Join(cfgDir, "script-opts", "mpvhub.conf")
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(confPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptPath, []byte("-- mpvhub bridge\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(confPath, []byte("open_key=Ctrl+,\nlocale=en\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Toggle locale EN -> zh-CN -> en -> zh-CN: script-opts/mpvhub.conf updates cleanly with 0 snapshots!
	for _, loc := range []string{"zh-CN", "en", "zh-CN", "zh-CN"} {
		if err := mpvconf.SetBridgeLocale(cfgDir, loc); err != nil {
			t.Fatalf("SetBridgeLocale(%q) failed: %v", loc, err)
		}
		raw, err := os.ReadFile(confPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "locale="+loc) {
			t.Fatalf("expected locale=%s in mpvhub.conf, got:\n%s", loc, string(raw))
		}
		if st := mpvconf.InspectBridge(cfgDir, nil); st.Locale != loc {
			t.Fatalf("InspectBridge locale = %q, want %q", st.Locale, loc)
		}
		snaps, err := mpvconf.ListSnapshots(cfgDir)
		if err != nil {
			t.Fatalf("ListSnapshots failed: %v", err)
		}
		if len(snaps) != 0 {
			t.Fatalf("SetBridgeLocale(%q) must create 0 transaction snapshots, got %d: %+v", loc, len(snaps), snaps)
		}
	}
	if _, err := os.Stat(mpvconf.SnapshotsDir(cfgDir)); !os.IsNotExist(err) {
		t.Fatalf("expected no snapshots directory created by SetBridgeLocale, stat err=%v", err)
	}

	// Uninitialized configDir is a safe no-op; invalid locale is rejected.
	emptyDir := t.TempDir()
	if err := mpvconf.SetBridgeLocale(emptyDir, "en"); err != nil {
		t.Fatalf("SetBridgeLocale on uninitialized dir failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(emptyDir, "script-opts", "mpvhub.conf")); !os.IsNotExist(err) {
		t.Fatal("SetBridgeLocale must not create files in uninitialized configDir")
	}
	if err := mpvconf.SetBridgeLocale(cfgDir, "en=bad\n"); !errors.Is(err, mpvconf.ErrInvalidBridgeOption) {
		t.Fatalf("expected ErrInvalidBridgeOption for invalid locale, got %v", err)
	}
}
