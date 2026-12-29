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

func TestLocaleDetectionAndNormalization(t *testing.T) {
	cases := map[string]string{
		"":              "",
		"C":             "",
		"POSIX":         "",
		"zh":            "zh-CN",
		"zh_CN.UTF-8":   "zh-CN",
		"zh-Hans-CN":    "zh-CN",
		"zh-TW":         "zh-CN",
		"en":            "en",
		"en_US.UTF-8":   "en",
		"en-GB@euro":    "en",
		"ja_JP.UTF-8":   "ja-JP",
		"zha":           "zha", // valid 3-letter BCP-47 code; must NOT normalize to zh-CN
		"eng":           "eng", // valid 3-letter BCP-47 code; must NOT normalize to en
		"zh!!bad":       "",
		"english!\n":    "",
		"zh_CN!!":       "",
		"en_US!":        "",
		"zh-123456789":  "",
		"bad locale!\n": "",
	}
	for in, want := range cases {
		if got := NormalizeSystemLocale(in); got != want {
			t.Fatalf("NormalizeSystemLocale(%q) = %q, want %q", in, got, want)
		}
	}

	t.Setenv("MPVHUB_LOCALE", "zh_CN.UTF-8")
	if got := DetectSystemLocale(); got != "zh-CN" {
		t.Fatalf("DetectSystemLocale env override = %q, want zh-CN", got)
	}
	if got := EffectiveLocale("en"); got != "en" {
		t.Fatalf("EffectiveLocale explicit en = %q, want en", got)
	}
	if got := EffectiveLocale(""); got != "zh-CN" {
		t.Fatalf("EffectiveLocale fallback = %q, want zh-CN", got)
	}
}

func TestUIPrefsAndValidateWithOptions(t *testing.T) {
	tmp := t.TempDir()
	cfgFile := filepath.Join(tmp, "settings.json")
	t.Setenv("MPVHUB_SETTINGS_PATH", cfgFile)

	// 1. Valid UIPrefs persistence and allowlist normalization
	saved, err := Save(Settings{
		Locale:         "zh-CN",
		UIMode:         "PRO",
		Theme:          "Dark",
		OnboardingDone: true,
		ProxyMode:      "system",
		IdleExitSec:    30,
	})
	if err != nil {
		t.Fatalf("Save UIPrefs failed: %v", err)
	}
	if saved.UIMode != "pro" || saved.Theme != "dark" || !saved.OnboardingDone {
		t.Fatalf("expected normalized UIPrefs, got %+v", saved)
	}
	prefs := Load().UIPrefs()
	if prefs.UIMode != "pro" || prefs.Theme != "dark" || !prefs.OnboardingDone {
		t.Fatalf("Load().UIPrefs() mismatch: %+v", prefs)
	}

	// 2. Reject invalid UIMode / Theme values
	for _, badMode := range []string{"expert", "simple\n", "admin"} {
		if _, err := Validate(Settings{UIMode: badMode}); err == nil {
			t.Fatalf("expected invalid uiMode %q to be rejected", badMode)
		}
	}
	for _, badTheme := range []string{"neon", "dark\r", "system"} {
		if _, err := Validate(Settings{Theme: badTheme}); err == nil {
			t.Fatalf("expected invalid theme %q to be rejected", badTheme)
		}
	}

	// 3. ValidateWithOptions / SaveWithOptions with CheckMpvBinExists: false
	vanishedBin := filepath.Join(tmp, "gone", "mpv.exe")
	if _, err := Validate(Settings{MpvBin: vanishedBin}); err == nil {
		t.Fatalf("Validate (CheckMpvBinExists=true) MUST reject vanished mpvBin %q", vanishedBin)
	}
	if _, err := SaveWithOptions(Settings{
		MpvBin:         vanishedBin,
		UIMode:         "simple",
		Theme:          "light",
		OnboardingDone: true,
	}, ValidateOptions{CheckMpvBinExists: false}); err != nil {
		t.Fatalf("SaveWithOptions(CheckMpvBinExists: false) should allow vanished mpvBin: %v", err)
	}
	if got := Load(); got.MpvBin != vanishedBin || got.UIMode != "simple" || got.Theme != "light" {
		t.Fatalf("SaveWithOptions roundtrip mismatch: %+v", got)
	}

	// 4. Security invariants MUST STILL be enforced even when CheckMpvBinExists is false!
	badBins := []string{
		filepath.Join(tmp, "cmd.exe"),
		filepath.Join(tmp, "sh"),
		"relative/mpv.exe",
		filepath.Join(tmp, "mpv\n.exe"),
		"flatpak:--command=/bin/sh",
	}
	for _, bad := range badBins {
		if _, err := ValidateWithOptions(Settings{MpvBin: bad}, ValidateOptions{CheckMpvBinExists: false}); err == nil {
			t.Fatalf("ValidateWithOptions(CheckMpvBinExists: false) MUST still reject unsafe mpvBin %q", bad)
		}
	}
}
