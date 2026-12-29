package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func TestCompanionShadersEndpointExposesLocalizedNamesAndBuiltinFallback(t *testing.T) {
	td := t.TempDir()
	cfgDir := filepath.Join(td, "mpv_cfg")
	rtDir := newShortRuntimeDir(t)
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(td, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(td, "cache"))

	_ = os.MkdirAll(filepath.Join(cfgDir, "shaders"), 0o755)

	// Three enabled shader packages covering all three localization paths:
	// 1. Lockfile explicitly carries Name & L10n (preferred over builtin)
	// 2. Older lockfile lacks Name & L10n -> falls back cleanly to BuiltinPreviewIndex()
	// 3. Unknown custom shader lacks Name & L10n -> omits name/l10n cleanly (omitempty)
	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"dev/locked-shader": {
				ID:      "dev/locked-shader",
				Name:    "Locked Custom Shader",
				L10n:    map[string]registry.PackageL10n{"zh-CN": {Name: "锁文件着色器", Summary: "自定义简介"}},
				Version: "1.0.0",
				Status:  "enabled",
				Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/custom.glsl", Stage: "sharpen"}},
			},
			"mpvhub/sharpen-lite": {
				ID:      "mpvhub/sharpen-lite",
				Version: "1.0.0",
				Status:  "enabled",
				// Name and L10n intentionally omitted to test legacy lockfile fallback!
				Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/mpvhub_sharpen_lite.glsl", Stage: "sharpen"}},
			},
			"dev/unnamed-shader": {
				ID:      "dev/unnamed-shader",
				Version: "1.0.0",
				Status:  "enabled",
				Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/unnamed.glsl", Stage: "post-scale"}},
			},
		},
	}
	if err := registry.SaveLockfile(cfgDir, lf); err != nil {
		t.Fatal(err)
	}

	// Direct unit check on buildShaderPackagesSummary including deep-clone non-aliasing.
	summaries := buildShaderPackagesSummary(lf, registry.ShaderPresetsStore{Version: 1, Active: map[string]string{}})
	byID := make(map[string]shaderPackageSummary, len(summaries))
	for _, s := range summaries {
		byID[s.PackageID] = s
	}
	if s := byID["dev/locked-shader"]; s.Name != "Locked Custom Shader" || s.L10n["zh-CN"].Name != "锁文件着色器" {
		t.Fatalf("expected locked Name/L10n preserved, got %+v", s)
	}
	byID["dev/locked-shader"].L10n["zh-CN"] = registry.PackageL10n{Name: "MUTATED"}
	if lf.Packages["dev/locked-shader"].L10n["zh-CN"].Name != "锁文件着色器" {
		t.Fatal("buildShaderPackagesSummary aliased lockfile L10n map")
	}
	if s := byID["mpvhub/sharpen-lite"]; s.Name != "Sharpen Lite" || s.L10n["zh-CN"].Name != "轻度画面锐化" {
		t.Fatalf("expected BuiltinPreviewIndex fallback for legacy lockfile entry, got %+v", s)
	}
	if s := byID["dev/unnamed-shader"]; s.Name != "" || len(s.L10n) != 0 {
		t.Fatalf("expected empty Name/L10n for unknown shader without metadata, got %+v", s)
	}

	// Live HTTP check over Companion GET /api/companion/instances/{winId}/shaders
	started := time.Now().UnixMilli()
	sec := runtimehub.NewID(32)
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ext/v1/health" && r.Header.Get("Authorization") == "Bearer "+sec {
			_ = json.NewEncoder(w).Encode(runtimehub.HealthResponse{
				OK:              true,
				ProtocolVersion: "ext-v1",
				InstanceID:      "svc-sh-l10n",
				StartedAt:       started,
				Extensions: []runtimehub.ExtensionDecl{{
					ProtocolVersion: "ext-v1",
					PluginID:        "dev/helper",
					DisplayName:     "Helper",
					Capabilities:    runtimehub.ExtensionCapabilities{CompanionState: true},
				}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer extSrv.Close()

	pid := os.Getpid()
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID:   "svc-sh-l10n",
		Role:         "extension",
		PID:          pid,
		MpvPID:       pid,
		MpvConfigDir: cfgDir,
		RPCNetwork:   "tcp",
		RPCAddr:      strings.TrimPrefix(extSrv.URL, "http://"),
		RPCSecret:    sec,
		StartedAt:    started,
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, _, err := StartForTest(ctx, Options{
		MpvConfigDir: cfgDir,
		RuntimeDir:   rtDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	port, err := srv.StartCompanion("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	pairing, _ := srv.CompanionGuard().CurrentPairing()
	compBase := fmt.Sprintf("http://127.0.0.1:%d", port)
	compJar, _ := cookiejar.New(nil)
	compClient := &http.Client{Jar: compJar, Timeout: 5 * time.Second}
	pBody, _ := json.Marshal(map[string]string{"token": pairing.QRToken})
	pResp, err := compClient.Post(compBase+"/api/companion/pair", "application/json", bytes.NewReader(pBody))
	if err != nil || pResp.StatusCode != http.StatusOK {
		t.Fatalf("companion pair failed: resp=%v err=%v", pResp, err)
	}
	_ = pResp.Body.Close()

	winID := fmt.Sprintf("mpv-%d", pid)
	resp, err := compClient.Get(compBase + "/api/companion/instances/" + winID + "/shaders")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET companion shaders failed: resp=%v err=%v", resp, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var payload struct {
		WindowID string                 `json:"windowId"`
		Packages []shaderPackageSummary `json:"packages"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode companion shaders response: %v", err)
	}
	got := make(map[string]shaderPackageSummary, len(payload.Packages))
	for _, p := range payload.Packages {
		got[p.PackageID] = p
	}
	if p := got["dev/locked-shader"]; p.Name != "Locked Custom Shader" || p.L10n["zh-CN"].Name != "锁文件着色器" {
		t.Fatalf("wire response missing locked shader name/l10n: %+v", p)
	}
	if p := got["mpvhub/sharpen-lite"]; p.Name != "Sharpen Lite" || p.L10n["zh-CN"].Name != "轻度画面锐化" {
		t.Fatalf("wire response missing builtin fallback shader name/l10n: %+v", p)
	}
}

func TestPreferSiblingGUIExe(t *testing.T) {
	dir := t.TempDir()
	comPath := filepath.Join(dir, "mpvhub.com")
	comUpper := filepath.Join(dir, "MPVHUB.COM")
	exePath := filepath.Join(dir, "mpvhub.exe")
	if err := os.WriteFile(comPath, []byte("cui"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Without sibling mpvhub.exe, keeps mpvhub.com.
	if got := preferSiblingGUIExe(comPath, "windows"); got != comPath {
		t.Fatalf("missing sibling exe: got %q, want %q", got, comPath)
	}

	// When mpvhub.exe is a directory (not a file), keeps mpvhub.com.
	if err := os.Mkdir(exePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := preferSiblingGUIExe(comPath, "windows"); got != comPath {
		t.Fatalf("directory named mpvhub.exe must not match: got %q, want %q", got, comPath)
	}
	if err := os.Remove(exePath); err != nil {
		t.Fatal(err)
	}

	// With sibling mpvhub.exe file, Windows .com resolves to sibling mpvhub.exe (case-insensitive).
	if err := os.WriteFile(exePath, []byte("gui"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := preferSiblingGUIExe(comPath, "windows"); got != exePath {
		t.Fatalf("windows .com -> sibling .exe failed: got %q, want %q", got, exePath)
	}
	if got := preferSiblingGUIExe(comUpper, "windows"); got != exePath {
		t.Fatalf("windows .COM -> sibling .exe failed: got %q, want %q", got, exePath)
	}
	// Already .exe stays untouched; non-Windows stays untouched.
	if got := preferSiblingGUIExe(exePath, "windows"); got != exePath {
		t.Fatalf("windows .exe changed unexpectedly: got %q", got)
	}
	if got := preferSiblingGUIExe(comPath, "linux"); got != comPath {
		t.Fatalf("non-windows must not rewrite .com: got %q, want %q", got, comPath)
	}
}

func TestCompanionLoopbackBindDisplaysLoopbackBaseURL(t *testing.T) {
	td := t.TempDir()
	cfgDir := filepath.Join(td, "mpv_cfg")
	rtDir := newShortRuntimeDir(t)
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(td, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(td, "cache"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, _, err := StartForTest(ctx, Options{
		MpvConfigDir: cfgDir,
		RuntimeDir:   rtDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Explicit 127.0.0.1 bind (as used by `mpvhub companion -addr 127.0.0.1:... -lan=false`) MUST pin 127.0.0.1.
	port, err := srv.StartCompanion("127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartCompanion(127.0.0.1:0) failed: %v", err)
	}
	wantBase := fmt.Sprintf("http://127.0.0.1:%d/companion/", port)
	for _, pref := range []string{"", "192.168.1.99"} {
		st := srv.buildCompanionStatusPayload(pref)
		if st["selectedIp"] != "127.0.0.1" {
			t.Fatalf("pref=%q: selectedIp = %v, want 127.0.0.1", pref, st["selectedIp"])
		}
		if st["baseUrl"] != wantBase {
			t.Fatalf("pref=%q: baseUrl = %v, want %q", pref, st["baseUrl"], wantBase)
		}
		pairing, ok := st["pairing"].(map[string]any)
		if !ok {
			t.Fatalf("pref=%q: expected pairing payload, got %+v", pref, st)
		}
		if pairURL, _ := pairing["pairUrl"].(string); !strings.HasPrefix(pairURL, wantBase+"#pair=") {
			t.Fatalf("pref=%q: pairUrl = %q, want prefix %q", pref, pairURL, wantBase+"#pair=")
		}
	}

	// Stopping companion clears companionBindIP.
	srv.stopCompanion()
	srv.companionMu.Lock()
	cleared := srv.companionBindIP == nil
	srv.companionMu.Unlock()
	if !cleared {
		t.Fatal("stopCompanion must clear companionBindIP")
	}

	// IPv6 loopback bind formats bracketed host:port safely via net.JoinHostPort.
	if probeLn, perr := net.Listen("tcp", "[::1]:0"); perr == nil {
		_ = probeLn.Close()
		port6, err := srv.StartCompanion("[::1]:0")
		if err != nil {
			t.Fatalf("StartCompanion([::1]:0) failed: %v", err)
		}
		st6 := srv.buildCompanionStatusPayload("")
		wantBase6 := "http://" + net.JoinHostPort("::1", strconv.Itoa(port6)) + "/companion/"
		if st6["selectedIp"] != "::1" || st6["baseUrl"] != wantBase6 {
			t.Fatalf("IPv6 loopback payload mismatch: selectedIp=%v baseUrl=%v want=%q", st6["selectedIp"], st6["baseUrl"], wantBase6)
		}
		srv.stopCompanion()
	}
}
