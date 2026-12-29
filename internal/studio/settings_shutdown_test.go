package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	luabridge "github.com/BeingNoAbility/mpvhub/lua"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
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

func TestPhase1UIPrefsCompanionDefaultsLocaleVanishedMpvAndRevokeAllSSE(t *testing.T) {
	tmp := t.TempDir()
	settingsPath := filepath.Join(tmp, "settings.json")
	t.Setenv("MPVHUB_SETTINGS_PATH", settingsPath)
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(tmp, "cache"))

	cfgDir := filepath.Join(tmp, "mpv")
	rtDir := filepath.Join(tmp, "rt")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rtDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Pre-install bridge so we can verify POST /api/admin/settings syncs SetBridgeLocale when locale changes.
	if _, err := mpvconf.InitBridge(cfgDir, "/usr/local/bin/mpvhub", "Ctrl+,", luabridge.MpvhubLua); err != nil {
		t.Fatalf("InitBridge failed: %v", err)
	}

	// Seed settings.json with a vanished mpvBin to prove UI prefs & locale routes STILL work!
	vanishedBin := filepath.Join(tmp, "vanished", "mpv.exe")
	if _, err := settings.SaveWithOptions(settings.Settings{
		MpvBin:         vanishedBin,
		ProxyMode:      "system",
		IdleExitSec:    30,
		UIMode:         "simple",
		Theme:          "auto",
		OnboardingDone: false,
	}, settings.ValidateOptions{CheckMpvBinExists: false}); err != nil {
		t.Fatalf("seed settings failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, tok, err := StartForTest(ctx, Options{
		RuntimeDir:   rtDir,
		MpvConfigDir: cfgDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatalf("StartForTest failed: %v", err)
	}
	defer srv.Close()

	base := "http://" + srv.AdminAddr()

	// 1. Exchange returns initial uiPrefs
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	exBody, _ := json.Marshal(map[string]string{"token": tok})
	exResp, err := client.Post(base+"/api/auth/exchange", "application/json", bytes.NewReader(exBody))
	if err != nil || exResp.StatusCode != 200 {
		t.Fatalf("exchange failed: status=%v err=%v", exResp, err)
	}
	var exJSON struct {
		CSRFToken string           `json:"csrfToken"`
		UIPrefs   settings.UIPrefs `json:"uiPrefs"`
	}
	_ = json.NewDecoder(exResp.Body).Decode(&exJSON)
	exResp.Body.Close()
	csrf := exJSON.CSRFToken
	if exJSON.UIPrefs.UIMode != "simple" || exJSON.UIPrefs.Theme != "auto" || exJSON.UIPrefs.OnboardingDone {
		t.Fatalf("unexpected initial exchange uiPrefs: %+v", exJSON.UIPrefs)
	}

	adminPostJSON := func(path string, payload any) *http.Response {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrf)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST %s failed: %v", path, err)
		}
		return resp
	}

	// 2. Partial POST /api/admin/ui-prefs updates preserve omitted fields even with vanished mpvBin
	resp := adminPostJSON("/api/admin/ui-prefs", map[string]any{"uiMode": "pro"})
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("POST /api/admin/ui-prefs uiMode failed: %d %s", resp.StatusCode, string(b))
	}
	resp.Body.Close()

	resp = adminPostJSON("/api/admin/ui-prefs", map[string]any{"theme": "dark", "onboardingDone": true})
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("POST /api/admin/ui-prefs theme failed: %d %s", resp.StatusCode, string(b))
	}
	var uiPrefsResp struct {
		OK      bool             `json:"ok"`
		UIPrefs settings.UIPrefs `json:"uiPrefs"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&uiPrefsResp)
	resp.Body.Close()
	if !uiPrefsResp.OK || uiPrefsResp.UIPrefs.UIMode != "pro" || uiPrefsResp.UIPrefs.Theme != "dark" || !uiPrefsResp.UIPrefs.OnboardingDone {
		t.Fatalf("partial /api/admin/ui-prefs response mismatch: %+v", uiPrefsResp)
	}

	// Reject invalid theme value
	badResp := adminPostJSON("/api/admin/ui-prefs", map[string]any{"theme": "neon"})
	badResp.Body.Close()
	if badResp.StatusCode != 400 {
		t.Fatalf("expected 400 on invalid ui-prefs theme, got %d", badResp.StatusCode)
	}

	// 3. GET /api/auth/session and GET /api/admin/status both reflect updated uiPrefs
	sessResp, err := client.Get(base + "/api/auth/session")
	if err != nil || sessResp.StatusCode != 200 {
		t.Fatalf("GET /api/auth/session failed: %v %v", sessResp, err)
	}
	var sessJSON struct {
		UIPrefs settings.UIPrefs `json:"uiPrefs"`
	}
	_ = json.NewDecoder(sessResp.Body).Decode(&sessJSON)
	sessResp.Body.Close()
	if sessJSON.UIPrefs.UIMode != "pro" || sessJSON.UIPrefs.Theme != "dark" || !sessJSON.UIPrefs.OnboardingDone {
		t.Fatalf("/api/auth/session uiPrefs mismatch: %+v", sessJSON.UIPrefs)
	}

	statusResp, err := client.Get(base + "/api/admin/status")
	if err != nil || statusResp.StatusCode != 200 {
		t.Fatalf("GET /api/admin/status failed: %v %v", statusResp, err)
	}
	var statusJSON struct {
		UIPrefs settings.UIPrefs `json:"uiPrefs"`
	}
	_ = json.NewDecoder(statusResp.Body).Decode(&statusJSON)
	statusResp.Body.Close()
	if statusJSON.UIPrefs.UIMode != "pro" || statusJSON.UIPrefs.Theme != "dark" || !statusJSON.UIPrefs.OnboardingDone {
		t.Fatalf("/api/admin/status uiPrefs mismatch: %+v", statusJSON.UIPrefs)
	}

	// 4. POST /api/admin/settings omitting uiPrefs MUST preserve uiMode/theme/onboardingDone
	//    AND sync SetBridgeLocale when locale changes!
	saveResp := adminPostJSON("/api/admin/settings", map[string]any{
		"locale":         "zh-CN",
		"mpvBin":         vanishedBin, // unchanged from disk -> allowed despite vanished file!
		"proxyMode":      "direct",
		"autoExitOnIdle": true,
		"idleExitSec":    45,
	})
	if saveResp.StatusCode != 200 {
		b, _ := io.ReadAll(saveResp.Body)
		saveResp.Body.Close()
		t.Fatalf("POST /api/admin/settings failed: %d %s", saveResp.StatusCode, string(b))
	}
	saveResp.Body.Close()
	disk := settings.Load()
	if disk.UIMode != "pro" || disk.Theme != "dark" || !disk.OnboardingDone || disk.Locale != "zh-CN" {
		t.Fatalf("POST /api/admin/settings clobbered uiPrefs or locale: %+v", disk)
	}
	if br := mpvconf.InspectBridge(cfgDir, luabridge.MpvhubLua); br.Locale != "zh-CN" {
		t.Fatalf("expected bridge locale synced to zh-CN after /api/admin/settings, got %q", br.Locale)
	}

	// 5. POST /api/admin/locale MUST succeed even when persisted mpvBin has vanished!
	locResp := adminPostJSON("/api/admin/locale", map[string]any{"locale": "en"})
	if locResp.StatusCode != 200 {
		b, _ := io.ReadAll(locResp.Body)
		locResp.Body.Close()
		t.Fatalf("POST /api/admin/locale failed with vanished mpvBin: %d %s", locResp.StatusCode, string(b))
	}
	locResp.Body.Close()
	if gotLoc := settings.Load().Locale; gotLoc != "en" {
		t.Fatalf("expected locale updated to en, got %q", gotLoc)
	}

	// 6. Start Companion, pair via /api/companion/pair -> check defaultLocale & defaultTheme
	port, err := srv.StartCompanion("127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartCompanion failed: %v", err)
	}
	pairing, ok := srv.CompanionGuard().CurrentPairing()
	if !ok {
		t.Fatal("expected active pairing after StartCompanion")
	}

	compBase := fmt.Sprintf("http://127.0.0.1:%d", port)
	compJar, _ := cookiejar.New(nil)
	compClient := &http.Client{Jar: compJar, Timeout: 5 * time.Second}
	pairBody, _ := json.Marshal(map[string]string{"token": pairing.QRToken})
	pairResp, err := compClient.Post(compBase+"/api/companion/pair", "application/json", bytes.NewReader(pairBody))
	if err != nil || pairResp.StatusCode != 200 {
		t.Fatalf("POST /api/companion/pair failed: %v %v", pairResp, err)
	}
	var pairJSON struct {
		Authenticated bool   `json:"authenticated"`
		DefaultLocale string `json:"defaultLocale"`
		DefaultTheme  string `json:"defaultTheme"`
	}
	_ = json.NewDecoder(pairResp.Body).Decode(&pairJSON)
	pairResp.Body.Close()
	if !pairJSON.Authenticated || pairJSON.DefaultLocale != "en" || pairJSON.DefaultTheme != "dark" {
		t.Fatalf("/api/companion/pair extra fields mismatch: %+v", pairJSON)
	}

	// 7. Connect live Companion SSE stream, then call POST /api/admin/companion/revoke-all ->
	//    live SSE stream MUST terminate immediately (io.EOF)!
	sseClient := &http.Client{Jar: compJar}
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, compBase+"/api/companion/events", nil)
	sseResp, err := sseClient.Do(sseReq)
	if err != nil || sseResp.StatusCode != 200 {
		t.Fatalf("GET /api/companion/events failed: %v %v", sseResp, err)
	}
	defer sseResp.Body.Close()

	buf := make([]byte, 4096)
	n, err := sseResp.Body.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), "event: snapshot") {
		t.Fatalf("expected initial Companion SSE snapshot, got n=%d err=%v", n, err)
	}

	eofCh := make(chan error, 1)
	go func() {
		b := make([]byte, 256)
		for {
			_, rerr := sseResp.Body.Read(b)
			if rerr != nil {
				eofCh <- rerr
				return
			}
		}
	}()

	revResp := adminPostJSON("/api/admin/companion/revoke-all", map[string]any{})
	if revResp.StatusCode != 200 {
		b, _ := io.ReadAll(revResp.Body)
		revResp.Body.Close()
		t.Fatalf("POST /api/admin/companion/revoke-all failed: %d %s", revResp.StatusCode, string(b))
	}
	revResp.Body.Close()

	select {
	case rerr := <-eofCh:
		if rerr != io.EOF {
			t.Fatalf("expected io.EOF on revoked Companion SSE stream, got %v", rerr)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("live Companion SSE stream did NOT terminate promptly after /api/admin/companion/revoke-all")
	}

	// Subsequent /api/companion/session with revoked cookie MUST return 401
	afterRev, err := compClient.Get(compBase + "/api/companion/session")
	if err != nil {
		t.Fatalf("GET /api/companion/session after revoke: %v", err)
	}
	afterRev.Body.Close()
	if afterRev.StatusCode != 401 {
		t.Fatalf("expected 401 after RevokeAll, got %d", afterRev.StatusCode)
	}
}
