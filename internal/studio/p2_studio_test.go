package studio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/settings"
)

func TestStoreScriptOptsOwnershipMpvhubProtectionAndL1SecretRedaction(t *testing.T) {
	td := t.TempDir()
	cfgDir := filepath.Join(td, "mpv_cfg")
	rtDir := filepath.Join(td, "rt")
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(td, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(td, "cache"))

	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	_ = os.MkdirAll(rtDir, 0o700)

	// Bridge config MUST NEVER be writable through handleStoreScriptOpts!
	bridgeConf := filepath.Join(cfgDir, "script-opts", "mpvhub.conf")
	_ = os.WriteFile(bridgeConf, []byte("locale=en\n"), 0o644)

	// Pure L1 plugin (NO L2 OptionsSchema) with sensitive key name api_token!
	_ = os.WriteFile(filepath.Join(cfgDir, "scripts", "l1_plug.lua"), []byte(`
local options = require 'mp.options'
local opts = { theme = "light", api_token = "" }
options.read_options(opts, "l1_plug")
`), 0o644)
	l1Conf := filepath.Join(cfgDir, "script-opts", "l1_plug.conf")
	_ = os.WriteFile(l1Conf, []byte("theme=light\napi_token=SUPER_L1_SECRET_8888\n"), 0o644)

	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"dev/l1-plug": {
				ID:       "dev/l1-plug",
				Version:  "1.0.0",
				SourceID: "local-dev",
				Status:   "enabled",
				Files: []registry.OwnedFile{
					{Path: "scripts/l1_plug.lua", Kind: "script"},
					{Path: "script-opts/l1_plug.conf", Kind: "script-opts"},
				},
			},
		},
	}
	if err := registry.SaveLockfile(cfgDir, lf); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, tok, err := StartForTest(ctx, Options{
		MpvConfigDir: cfgDir,
		RuntimeDir:   rtDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	base := "http://" + srv.AdminAddr()
	client, csrf := exchangeTestSession(t, base, tok)

	postJSON := func(path string, body any) (*http.Response, []byte) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrf)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp, buf.Bytes()
	}

	// 1. Reject overwriting protected "mpvhub" bridge conf!
	for _, target := range []string{"mpvhub", "MPVHUB"} {
		resp, body := postJSON("/api/admin/store/script-opts", map[string]any{
			"packageId":      "dev/l1-plug",
			"scriptOptsName": target,
			"updates":        map[string]string{"locale": "pwned"},
		})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("target=%q: expected 403 rejecting mpvhub bridge overwrite, got %d (%s)", target, resp.StatusCode, body)
		}
	}
	if raw, _ := os.ReadFile(bridgeConf); string(raw) != "locale=en\n" {
		t.Fatalf("mpvhub.conf was mutated: %q", string(raw))
	}

	// 2. Reject writing another plugin's scriptOptsName not owned by packageId!
	resp, body := postJSON("/api/admin/store/script-opts", map[string]any{
		"packageId":      "dev/l1-plug",
		"scriptOptsName": "some_other_plugin",
		"updates":        map[string]string{"foo": "bar"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 rejecting unowned scriptOptsName, got %d (%s)", resp.StatusCode, body)
	}

	// 3. Stale CAS on L1 plugin with sensitive key on disk MUST return 409 with secretsRedacted=true and ZERO plaintext!
	staleRev := mpvconf.FileRevision{Path: l1Conf, Exists: true, SHA256: strings.Repeat("0", 64)}
	resp, body = postJSON("/api/admin/store/script-opts", map[string]any{
		"packageId":        "dev/l1-plug",
		"scriptOptsName":   "l1_plug",
		"updates":          map[string]string{"theme": "dark"},
		"expectedRevision": staleRev,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 CAS conflict, got %d (%s)", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "SUPER_L1_SECRET_8888") {
		t.Fatalf("SECURITY VIOLATION: L1 sensitive secret leaked in 409 response: %s", body)
	}
	var conflict mpvconf.CASConflictError
	_ = json.Unmarshal(body, &conflict)
	if !conflict.SecretsRedacted || conflict.CurrentDiskText != "" {
		t.Fatalf("expected SecretsRedacted=true & empty CurrentDiskText, got %+v", conflict)
	}

	// 4. Valid save updating theme="dark" with empty api_token MUST preserve existing L1 secret on disk and tighten mode to 0600!
	resp, body = postJSON("/api/admin/store/script-opts", map[string]any{
		"packageId":      "dev/l1-plug",
		"scriptOptsName": "l1_plug",
		"updates":        map[string]string{"theme": "dark", "api_token": ""},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 save, got %d (%s)", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "SUPER_L1_SECRET_8888") {
		t.Fatalf("SECURITY VIOLATION: L1 secret leaked in 200 response: %s", body)
	}
	disk, _ := os.ReadFile(l1Conf)
	if !strings.Contains(string(disk), "theme=dark") || !strings.Contains(string(disk), "api_token=SUPER_L1_SECRET_8888") {
		t.Fatalf("expected theme=dark and preserved api_token on disk, got:\n%s", disk)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(l1Conf)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("expected sensitive L1 script-opts tightened to 0600, got %o", st.Mode().Perm())
		}
	}
}

func TestExtProxyNon200SchemaDoesNotPoisonExtSecretsAndSettingsFallback(t *testing.T) {
	td := t.TempDir()
	cfgDir := filepath.Join(td, "settings_cfg")
	rtDir := filepath.Join(td, "rt")
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(td, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(td, "cache"))

	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	_ = os.MkdirAll(rtDir, 0o700)
	if _, err := settings.SaveWithOptions(settings.Settings{
		MpvConfigDir: cfgDir,
		ProxyMode:    "system",
		IdleExitSec:  30,
	}, settings.ValidateOptions{CheckMpvBinExists: false}); err != nil {
		t.Fatal(err)
	}

	confPath := filepath.Join(cfgDir, "script-opts", "sec_ext.json")
	_ = os.WriteFile(confPath, []byte(`{"x":"SECRET_VALUE_42"}`+"\n"), 0o644)

	started := time.Now().UnixMilli()
	sec := runtimehub.NewID(32)
	var failSchema atomic.Bool
	failSchema.Store(true)

	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+sec {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/ext/v1/health":
			_ = json.NewEncoder(w).Encode(runtimehub.HealthResponse{
				OK:              true,
				ProtocolVersion: "ext-v1",
				InstanceID:      "svc-sec",
				StartedAt:       started,
				Extensions: []runtimehub.ExtensionDecl{{
					ProtocolVersion: "ext-v1",
					PluginID:        "dev/sec-ext",
					DisplayName:     "Sec Ext",
					ConfigFile:      "script-opts/sec_ext.json",
					Capabilities:    runtimehub.ExtensionCapabilities{AdminSchema: true, AdminSave: true},
				}},
			})
		case "/ext/v1/admin/schema":
			if failSchema.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"temporary_upstream_error"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"protocolVersion": "ext-v1",
				"schemaVersion":   1,
				"pluginId":        "dev/sec-ext",
				"fields": []map[string]any{
					{"key": "x", "label": "X", "type": "secret"},
				},
			})
		case "/ext/v1/admin/validate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"valid":        true,
				"renderedText": `{"x":"SECRET_VALUE_42"}`,
				"hasSecrets":   false,
			})
		case "/ext/v1/admin/reload":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer extSrv.Close()

	pid := os.Getpid()
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "svc-sec",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(extSrv.URL, "http://"),
		RPCSecret:  sec,
		StartedAt:  started,
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Intentionally omit MpvConfigDir on Options AND on InstanceRecord to test settings.MpvConfigDir fallback!
	srv, tok, err := StartForTest(ctx, Options{
		RuntimeDir: rtDir,
		NoBrowser:  true,
		NoIdleExit: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	wins, err := srv.rtIndex.ListWindows(context.Background())
	if err != nil || len(wins) != 1 {
		t.Fatalf("expected 1 window, got %+v err=%v", wins, err)
	}
	winID := wins[0].WindowID

	// Verify resolveConfigDirForWindow falls back to settings.MpvConfigDir!
	if gotDir := srv.resolveConfigDirForWindow(&wins[0], nil); !samePath(gotDir, cfgDir) {
		t.Fatalf("expected resolveConfigDirForWindow fallback=%q, got %q", cfgDir, gotDir)
	}

	base := "http://" + srv.AdminAddr()
	client, csrf := exchangeTestSession(t, base, tok)

	// 1. Trigger 500 on GET /schema -> MUST NOT inject fileRevision AND MUST NOT cache extSecrets=false!
	resp, err := client.Get(base + "/api/admin/ext/" + winID + "/dev/sec-ext/schema")
	if err != nil {
		t.Fatal(err)
	}
	var errBody bytes.Buffer
	_, _ = errBody.ReadFrom(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500 from failing /schema, got %d", resp.StatusCode)
	}
	if strings.Contains(errBody.String(), "fileRevision") {
		t.Fatalf("500 /schema error must NOT have fileRevision injected: %s", errBody.String())
	}
	srv.extSecretMu.RLock()
	_, poisoned := srv.extSecrets["svc-sec|dev/sec-ext"]
	srv.extSecretMu.RUnlock()
	if poisoned {
		t.Fatal("non-200 /schema MUST NOT poison s.extSecrets cache!")
	}

	// 2. Now allow /schema to return 200 with secret field, and trigger CAS 409 on /save ->
	//    because s.extSecrets was NOT poisoned, extSchemaHasSecrets fetches real schema and redacts 409!
	failSchema.Store(false)
	saveBody, _ := json.Marshal(map[string]any{
		"values":           map[string]any{"x": "NEW_VAL"},
		"expectedRevision": mpvconf.FileRevision{Path: confPath, Exists: true, SHA256: strings.Repeat("0", 64)},
	})
	req, _ := http.NewRequest(http.MethodPost, base+"/api/admin/ext/"+winID+"/dev/sec-ext/save", bytes.NewReader(saveBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	sResp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var sBuf bytes.Buffer
	_, _ = sBuf.ReadFrom(sResp.Body)
	sResp.Body.Close()
	if sResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 CAS conflict, got %d (%s)", sResp.StatusCode, sBuf.String())
	}
	if strings.Contains(sBuf.String(), "SECRET_VALUE_42") {
		t.Fatalf("secret leaked in 409 after prior 500 /schema: %s", sBuf.String())
	}
}

func TestCompanionPairAndLogoutPublishCompanionStatusSSE(t *testing.T) {
	td := t.TempDir()
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(td, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(td, "cache"))
	rtDir := filepath.Join(td, "rt")
	_ = os.MkdirAll(rtDir, 0o700)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, tok, err := StartForTest(ctx, Options{
		MpvConfigDir: filepath.Join(td, "mpv"),
		RuntimeDir:   rtDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	base := "http://" + srv.AdminAddr()
	client, _ := exchangeTestSession(t, base, tok)

	// Open Admin SSE stream
	sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer scancel()
	sseReq, _ := http.NewRequestWithContext(sctx, http.MethodGet, base+"/api/events", nil)
	sseResp, err := client.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	statusCh := make(chan map[string]any, 8)
	readyCh := make(chan struct{}, 1)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		buf := make([]byte, 64*1024)
		sc.Buffer(buf, 512*1024)
		lastEv := ""
		for sc.Scan() {
			ln := sc.Text()
			if strings.HasPrefix(ln, "event:") {
				lastEv = strings.TrimSpace(strings.TrimPrefix(ln, "event:"))
				if lastEv == "snapshot" {
					select {
					case readyCh <- struct{}{}:
					default:
					}
				}
			} else if lastEv == "companion.status" && strings.HasPrefix(ln, "data:") {
				var payload map[string]any
				if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(ln, "data:"))), &payload) == nil {
					statusCh <- payload
				}
			}
		}
	}()

	select {
	case <-readyCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial Admin SSE snapshot")
	}

	// Start Companion and pair a phone -> Admin SSE MUST immediately receive companion.status with activeDevices=1!
	port, err := srv.StartCompanion("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	pairing, ok := srv.CompanionGuard().CurrentPairing()
	if !ok {
		t.Fatal("expected active pairing")
	}
	compBase := fmt.Sprintf("http://127.0.0.1:%d", port)
	compJar, _ := cookiejar.New(nil)
	compClient := &http.Client{Jar: compJar, Timeout: 3 * time.Second}
	pairBody, _ := json.Marshal(map[string]string{"token": pairing.QRToken})
	pResp, err := compClient.Post(compBase+"/api/companion/pair", "application/json", bytes.NewReader(pairBody))
	if err != nil || pResp.StatusCode != http.StatusOK {
		t.Fatalf("companion pair failed: resp=%v err=%v", pResp, err)
	}
	var pData struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.NewDecoder(pResp.Body).Decode(&pData)
	pResp.Body.Close()

	select {
	case st := <-statusCh:
		payload, _ := st["payload"].(map[string]any)
		if cnt, _ := payload["activeDevices"].(float64); cnt != 1 {
			t.Fatalf("expected activeDevices=1 in companion.status SSE after pair, got %+v", st)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for companion.status SSE event after successful pair")
	}

	// Logout -> Admin SSE MUST receive companion.status with activeDevices=0!
	outReq, _ := http.NewRequest(http.MethodPost, compBase+"/api/companion/logout", nil)
	outReq.Header.Set("X-CSRF-Token", pData.CSRFToken)
	outResp, err := compClient.Do(outReq)
	if err != nil || outResp.StatusCode != http.StatusOK {
		t.Fatalf("companion logout failed: resp=%v err=%v", outResp, err)
	}
	outResp.Body.Close()

	select {
	case st := <-statusCh:
		payload, _ := st["payload"].(map[string]any)
		if cnt, _ := payload["activeDevices"].(float64); cnt != 0 {
			t.Fatalf("expected activeDevices=0 in companion.status SSE after logout, got %+v", st)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for companion.status SSE event after logout")
	}
}

func TestCompanionSessionShadersRollbackOnIPCErrorAndStalePrune(t *testing.T) {
	td := t.TempDir()
	cfgDir := filepath.Join(td, "mpv_cfg")
	rtDir := filepath.Join(td, "rt")
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(td, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(td, "cache"))

	_ = os.MkdirAll(filepath.Join(cfgDir, "shaders"), 0o755)
	_ = os.MkdirAll(rtDir, 0o700)
	_ = os.WriteFile(filepath.Join(cfgDir, "shaders", "a.glsl"), []byte("// a\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "shaders", "b.glsl"), []byte("// b\n"), 0o644)

	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"dev/shaders": {
				ID:      "dev/shaders",
				Version: "1.0.0",
				Status:  "enabled",
				ShaderPresets: []mpvconf.ShaderPreset{
					{ID: "mode-a", Label: "A", Default: true, Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/a.glsl", Stage: "luma-upscale"}}},
					{ID: "mode-b", Label: "B", Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/b.glsl", Stage: "post-scale"}}},
				},
			},
		},
	}
	if err := registry.SaveLockfile(cfgDir, lf); err != nil {
		t.Fatal(err)
	}

	// Register a live extension service whose window has an UNREACHABLE MpvSocket so pushShadersToMpvWindow fails!
	started := time.Now().UnixMilli()
	sec := runtimehub.NewID(32)
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ext/v1/health" && r.Header.Get("Authorization") == "Bearer "+sec {
			_ = json.NewEncoder(w).Encode(runtimehub.HealthResponse{
				OK:              true,
				ProtocolVersion: "ext-v1",
				InstanceID:      "svc-shader",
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
	deadSock := filepath.Join(td, "no-such-mpv.sock")
	if runtime.GOOS == "windows" {
		deadSock = fmt.Sprintf(`\\.\pipe\mpvhub-nonexistent-%d-%d`, pid, time.Now().UnixNano())
	}
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID:   "svc-shader",
		Role:         "extension",
		PID:          pid,
		MpvPID:       pid,
		MpvSocket:    deadSock,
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

	// Seed a stale window entry to verify pruning!
	srv.sessionShadersMu.Lock()
	srv.sessionShaders["mpv-999999"] = map[string]string{"dev/shaders": "mode-b"}
	srv.sessionShadersMu.Unlock()

	port, err := srv.StartCompanion("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	pairing, _ := srv.CompanionGuard().CurrentPairing()
	compBase := fmt.Sprintf("http://127.0.0.1:%d", port)
	compJar, _ := cookiejar.New(nil)
	compClient := &http.Client{Jar: compJar, Timeout: 6 * time.Second}
	pBody, _ := json.Marshal(map[string]string{"token": pairing.QRToken})
	pResp, err := compClient.Post(compBase+"/api/companion/pair", "application/json", bytes.NewReader(pBody))
	if err != nil || pResp.StatusCode != 200 {
		t.Fatalf("pair failed: resp=%v err=%v", pResp, err)
	}
	var pData struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.NewDecoder(pResp.Body).Decode(&pData)
	pResp.Body.Close()

	// GET /api/companion/instances prunes stale mpv-999999!
	iResp, err := compClient.Get(compBase + "/api/companion/instances")
	if err != nil || iResp.StatusCode != 200 {
		t.Fatalf("GET companion instances failed: %v %v", iResp, err)
	}
	iResp.Body.Close()
	srv.sessionShadersMu.Lock()
	_, staleStillThere := srv.sessionShaders["mpv-999999"]
	srv.sessionShadersMu.Unlock()
	if staleStillThere {
		t.Fatal("stale sessionShaders entry for exited window was NOT pruned!")
	}

	winID := fmt.Sprintf("mpv-%d", pid)
	// POST shader switch against unreachable MpvSocket -> 502 AND MUST NOT commit mode-b to sessionShaders!
	shBody, _ := json.Marshal(map[string]string{"packageId": "dev/shaders", "presetId": "mode-b"})
	req, _ := http.NewRequest(http.MethodPost, compBase+"/api/companion/instances/"+winID+"/shaders", bytes.NewReader(shBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", pData.CSRFToken)
	shResp, err := compClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	shResp.Body.Close()
	if shResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 on IPC failure, got %d", shResp.StatusCode)
	}
	srv.sessionShadersMu.Lock()
	committed := srv.sessionShaders[winID]["dev/shaders"]
	srv.sessionShadersMu.Unlock()
	if committed != "" {
		t.Fatalf("sessionShaders MUST NOT be committed when pushShadersToMpvWindow fails, got %q", committed)
	}
}

func TestWatchInstancesResetsPrevHashOnSSEDisconnectAndReconnect(t *testing.T) {
	td := t.TempDir()
	rtDir := filepath.Join(td, "rt")
	_ = os.MkdirAll(rtDir, 0o700)
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(td, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(td, "cache"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, tok, err := StartForTest(ctx, Options{
		MpvConfigDir: filepath.Join(td, "mpv"),
		RuntimeDir:   rtDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	base := "http://" + srv.AdminAddr()
	client, _ := exchangeTestSession(t, base, tok)

	openSSE := func() (*http.Response, context.CancelFunc, <-chan string) {
		sctx, scancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(sctx, http.MethodGet, base+"/api/events", nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		evCh := make(chan string, 16)
		go func() {
			sc := bufio.NewScanner(resp.Body)
			buf := make([]byte, 64*1024)
			sc.Buffer(buf, 512*1024)
			for sc.Scan() {
				ln := sc.Text()
				if strings.HasPrefix(ln, "event:") {
					evCh <- strings.TrimSpace(strings.TrimPrefix(ln, "event:"))
				}
			}
		}()
		// Wait for initial snapshot so ActiveCount() == 1
		select {
		case ev := <-evCh:
			if ev != "snapshot" {
				t.Fatalf("expected snapshot first, got %q", ev)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for SSE snapshot")
		}
		return resp, scancel, evCh
	}

	var prevAdmin, prevComp string

	// 1. Connect #1 -> watchInstancesStep sets prevAdmin and emits instances.changed
	r1, c1, ev1 := openSSE()
	srv.watchInstancesStep(ctx, &prevAdmin, &prevComp)
	if prevAdmin == "" {
		t.Fatal("expected prevAdminHash populated while admin SSE active")
	}
	select {
	case ev := <-ev1:
		if ev != "instances.changed" {
			t.Fatalf("expected instances.changed, got %q", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first instances.changed")
	}

	// 2. Disconnect #1 and wait until ActiveCount() drops to 0 -> watchInstancesStep MUST reset prevAdmin to ""!
	c1()
	r1.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	for srv.adminSSE.ActiveCount() > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if srv.adminSSE.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount==0 after disconnect, got %d", srv.adminSSE.ActiveCount())
	}
	srv.watchInstancesStep(ctx, &prevAdmin, &prevComp)
	if prevAdmin != "" {
		t.Fatalf("expected prevAdminHash reset to empty when adminActive=false, got %q", prevAdmin)
	}

	// 3. Reconnect #2 -> even with unchanged instance set, watchInstancesStep MUST emit instances.changed again!
	r2, c2, ev2 := openSSE()
	defer func() {
		c2()
		r2.Body.Close()
	}()
	srv.watchInstancesStep(ctx, &prevAdmin, &prevComp)
	if prevAdmin == "" {
		t.Fatal("expected prevAdminHash repopulated after reconnect")
	}
	select {
	case ev := <-ev2:
		if ev != "instances.changed" {
			t.Fatalf("expected instances.changed after reconnect, got %q", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for instances.changed after reconnect")
	}
}

func TestRegisterPlainMpvInstanceNormalizesWindowsPipeName(t *testing.T) {
	rtDir := t.TempDir()
	pid := os.Getpid()
	if err := RegisterPlainMpvInstance(rtDir, pid, "mpv-short-pipe", t.TempDir(), "Demo"); err != nil {
		t.Fatalf("RegisterPlainMpvInstance failed: %v", err)
	}
	recs, err := runtimehub.ListRawRecords(rtDir)
	if err != nil || len(recs) != 1 {
		t.Fatalf("expected 1 record, got %+v err=%v", recs, err)
	}
	want := "mpv-short-pipe"
	if runtime.GOOS == "windows" {
		want = `\\.\pipe\mpv-short-pipe`
	}
	if recs[0].MpvSocket != want {
		t.Fatalf("MpvSocket mismatch: got %q, want %q", recs[0].MpvSocket, want)
	}
}

func TestSamePathCaseInsensitivityOnWindowsAndMacOS(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "MpvConfig")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if !samePath(sub, sub) {
		t.Fatalf("samePath(%q, %q) should be true", sub, sub)
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		alt := filepath.Join(dir, "mpvconfig")
		if !samePath(sub, alt) {
			t.Fatalf("samePath(%q, %q) MUST match case-insensitively on %s", sub, alt, runtime.GOOS)
		}
	}
}
