package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSettingsLoadSaveAndValidation(t *testing.T) {
	tmp := t.TempDir()
	cfgFile := filepath.Join(tmp, "settings.json")
	t.Setenv("MPVHUB_SETTINGS_PATH", cfgFile)

	// Missing file -> safe defaults
	def := Load()
	if def.ProxyMode != "system" || !def.AutoExitEnabled() || def.IdleExitSec != 30 {
		t.Fatalf("unexpected defaults: %+v", def)
	}
	dur, disabled := def.EffectiveIdleTimeout()
	if disabled || dur != 30*time.Second {
		t.Fatalf("unexpected idle timeout: dur=%v disabled=%v", dur, disabled)
	}

	// Create dummy mpv binary + config dir
	fakeBin := filepath.Join(tmp, "mpv")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeCfg := filepath.Join(tmp, "portable_config")
	if err := os.MkdirAll(fakeCfg, 0o755); err != nil {
		t.Fatal(err)
	}

	saved, err := Save(Settings{
		MpvBin:         fakeBin,
		MpvConfigDir:   fakeCfg,
		ProxyMode:      "custom",
		ProxyURL:       "socks5://127.0.0.1:1080",
		GithubMirror:   "https://ghfast.top/",
		AutoExitOnIdle: boolPtr(false),
		IdleExitSec:    60,
	})
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if saved.GithubMirror != "https://ghfast.top" {
		t.Fatalf("expected trimmed githubMirror, got %q", saved.GithubMirror)
	}

	loaded := Load()
	if loaded.MpvBin != fakeBin || loaded.MpvConfigDir != fakeCfg || loaded.ProxyMode != "custom" || loaded.ProxyURL != "socks5://127.0.0.1:1080" || loaded.AutoExitEnabled() {
		t.Fatalf("roundtrip mismatch: %+v", loaded)
	}

	// Reject insecure mirror & private host mirror
	if _, err := Validate(Settings{GithubMirror: "http://example.com"}); err == nil {
		t.Fatalf("expected http githubMirror to be rejected")
	}
	if _, err := Validate(Settings{GithubMirror: "https://127.0.0.1:8443"}); err == nil {
		t.Fatalf("expected loopback githubMirror to be rejected")
	}
	if _, err := Validate(Settings{ProxyMode: "custom"}); err == nil {
		t.Fatalf("expected custom proxy without proxyUrl to be rejected")
	}
	if _, err := Validate(Settings{ProxyMode: "custom", ProxyURL: "ftp://127.0.0.1:21"}); err == nil {
		t.Fatalf("expected ftp proxy scheme to be rejected")
	}
	if _, err := Validate(Settings{MpvBin: tmp}); err == nil {
		t.Fatalf("expected directory as mpvBin to be rejected")
	}
	// Reject Flatpak CLI injection & arbitrary non-mpv binaries
	if _, err := Validate(Settings{MpvBin: "flatpak:--command=/bin/sh"}); err == nil {
		t.Fatalf("expected flatpak flag injection to be rejected")
	}
	fakeSh := filepath.Join(tmp, "sh")
	_ = os.WriteFile(fakeSh, []byte("#!/bin/sh\n"), 0o755)
	if _, err := Validate(Settings{MpvBin: fakeSh}); err == nil {
		t.Fatalf("expected non-mpv executable name to be rejected")
	}
	// Reject relative & root config dirs
	if _, err := Validate(Settings{MpvConfigDir: "relative/dir"}); err == nil {
		t.Fatalf("expected relative mpvConfigDir to be rejected")
	}
	if _, err := Validate(Settings{MpvConfigDir: string(filepath.Separator)}); err == nil {
		t.Fatalf("expected root mpvConfigDir to be rejected")
	}
	// Verify proxy credential redaction & preservation
	withAuth := Settings{ProxyMode: "custom", ProxyURL: "http://alice:TopSecret123@127.0.0.1:7890"}
	san, hasAuth := SanitizeForClient(withAuth)
	if !hasAuth || san.ProxyURL == withAuth.ProxyURL {
		t.Fatalf("expected proxy password to be redacted: san=%+v hasAuth=%v", san, hasAuth)
	}
	merged := MergePreservingProxySecret(Settings{ProxyMode: "custom", ProxyURL: san.ProxyURL}, withAuth)
	if merged.ProxyURL != withAuth.ProxyURL {
		t.Fatalf("expected unchanged redacted proxyUrl to preserve original secret, got %q", merged.ProxyURL)
	}
}
