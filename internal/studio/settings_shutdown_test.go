package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/settings"
)

func exchangeTestSession(t *testing.T, base, tok string) (*http.Client, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	cl := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	body, _ := json.Marshal(map[string]string{"token": tok})
	resp, err := cl.Post(base+"/api/auth/exchange", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("exchange failed: status=%v err=%v", resp, err)
	}
	defer resp.Body.Close()
	var out struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.CSRFToken == "" {
		t.Fatalf("missing csrfToken in exchange response: err=%v", err)
	}
	return cl, out.CSRFToken
}

func TestSettingsAndGracefulShutdownRoutes(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(tmp, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(tmp, "cache"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rtDir := filepath.Join(tmp, "rt")
	if err := os.MkdirAll(rtDir, 0o700); err != nil {
		t.Fatal(err)
	}
	srv, tok, err := StartForTest(ctx, Options{
		RuntimeDir:   rtDir,
		MpvConfigDir: filepath.Join(tmp, "mpv"),
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatalf("StartForTest failed: %v", err)
	}
	defer srv.Close()

	base := "http://" + srv.AdminAddr()
	client, csrf := exchangeTestSession(t, base, tok)

	// 1. GET /api/admin/settings
	resp, err := client.Get(base + "/api/admin/settings")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /api/admin/settings failed: status=%v err=%v", resp, err)
	}
	var got struct {
		Settings settings.Settings `json:"settings"`
		Env      mpvenv.EnvInfo    `json:"env"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if got.Settings.ProxyMode != "system" || got.Settings.IdleExitSec != 30 {
		t.Fatalf("unexpected default settings: %+v", got.Settings)
	}

	// 2. POST /api/admin/settings (valid update)
	body, _ := json.Marshal(map[string]any{
		"proxyMode":      "direct",
		"githubMirror":   "https://ghfast.top/",
		"autoExitOnIdle": true,
		"idleExitSec":    45,
	})
	req, _ := http.NewRequest(http.MethodPost, base+"/api/admin/settings", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST /api/admin/settings failed: err=%v status=%v", err, resp)
	}
	resp.Body.Close()
	persisted := settings.Load()
	if persisted.ProxyMode != "direct" || persisted.GithubMirror != "https://ghfast.top" || persisted.IdleExitSec != 45 {
		t.Fatalf("settings not persisted properly: %+v", persisted)
	}

	// 3. POST /api/admin/settings (reject invalid proxyMode)
	badBody := []byte(`{"proxyMode":"bogus"}`)
	req, _ = http.NewRequest(http.MethodPost, base+"/api/admin/settings", bytes.NewReader(badBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid settings, got err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	// 3b. POST /api/admin/settings (reject proxy credential leakage & verify write-only redaction!)
	authBody, _ := json.Marshal(map[string]any{
		"proxyMode":      "custom",
		"proxyUrl":       "http://alice:SuperSecret99@127.0.0.1:7890",
		"autoExitOnIdle": true,
		"idleExitSec":    45,
	})
	req, _ = http.NewRequest(http.MethodPost, base+"/api/admin/settings", bytes.NewReader(authBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST auth proxy settings failed: err=%v status=%v", err, resp)
	}
	var authResp struct {
		Settings     settings.Settings `json:"settings"`
		ProxyHasAuth bool              `json:"proxyHasAuth"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&authResp)
	resp.Body.Close()
	if !authResp.ProxyHasAuth || strings.Contains(authResp.Settings.ProxyURL, "SuperSecret99") {
		t.Fatalf("proxy password MUST be redacted in API response: %+v", authResp)
	}
	// Re-submitting unchanged redacted placeholder preserves secret on disk!
	keepBody, _ := json.Marshal(authResp.Settings)
	req, _ = http.NewRequest(http.MethodPost, base+"/api/admin/settings", bytes.NewReader(keepBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST preserving redacted proxy failed: err=%v status=%v", err, resp)
	}
	resp.Body.Close()
	if disk := settings.Load(); !strings.Contains(disk.ProxyURL, "SuperSecret99") {
		t.Fatalf("expected disk settings to preserve stored proxy secret, got %q", disk.ProxyURL)
	}

	// 3c. POST /api/admin/settings rejects non-mpv fake executable (even named "mpv") via --version probe
	fakeBadMpv := filepath.Join(tmp, "mpv")
	if runtime.GOOS == "windows" {
		fakeBadMpv = filepath.Join(tmp, "mpv.exe")
	}
	_ = os.WriteFile(fakeBadMpv, []byte("#!/bin/sh\necho not-a-player\n"), 0o755)
	badMpvBody, _ := json.Marshal(map[string]any{
		"mpvBin":    fakeBadMpv,
		"proxyMode": "direct",
	})
	req, _ = http.NewRequest(http.MethodPost, base+"/api/admin/settings", bytes.NewReader(badMpvBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 400 {
		t.Fatalf("expected 400 rejecting fake non-mpv executable, got err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	// 4. POST /api/admin/settings/clear-cache
	req, _ = http.NewRequest(http.MethodPost, base+"/api/admin/settings/clear-cache", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("clear-cache failed: err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	// 5. POST /api/admin/shutdown cancels server runCtx cleanly!
	req, _ = http.NewRequest(http.MethodPost, base+"/api/admin/shutdown", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("shutdown failed: err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	select {
	case <-srv.runCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatalf("expected server runCtx to cancel after /api/admin/shutdown")
	}
}

func TestFlatpakCommandBuilderAndSiblingDiscovery(t *testing.T) {
	cmd := mpvenv.BuildMpvCommand(context.Background(), "flatpak:io.mpv.Mpv", []string{"/tmp/a", "/tmp/b", "/tmp/a"}, "--version")
	joined := strings.Join(cmd.Args, " ")
	if !strings.Contains(joined, "flatpak run --command=mpv --filesystem=/tmp/a --filesystem=/tmp/b io.mpv.Mpv --version") {
		t.Fatalf("unexpected flatpak cmd args: %q", joined)
	}

	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "portable_config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mpvName := "mpv"
	if runtime.GOOS == "windows" {
		mpvName = "mpv.exe"
	}
	fakeMpv := filepath.Join(tmp, mpvName)
	if err := os.WriteFile(fakeMpv, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin, kind, ok := mpvenv.DiscoverBinaryForConfig("", cfgDir)
	if !ok || kind != "native" || bin != fakeMpv {
		t.Fatalf("expected sibling discovery %q, got bin=%q kind=%q ok=%v", fakeMpv, bin, kind, ok)
	}
	if sug := mpvenv.SuggestPortableConfigDir(fakeMpv); sug != cfgDir {
		t.Fatalf("expected SuggestPortableConfigDir=%q, got %q", cfgDir, sug)
	}
}
