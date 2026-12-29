package studio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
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
)

func TestIsSafeRPCEndpointRejectsPercentEncodingAndTraversal(t *testing.T) {
	for _, okPath := range []string{
		"/ext/v1/admin/tune",
		"/ext/v1/companion/review-detail",
		"/ext/v1/admin/schema",
	} {
		if !isSafeRPCEndpoint(okPath) {
			t.Fatalf("expected valid RPC endpoint %q to be accepted", okPath)
		}
	}
	for _, badPath := range []string{
		"ext/v1/no-leading-slash",
		"/ext/v1/companion/../admin/schema",
		"/ext/v1/companion/%2e%2e/admin",
		"/ext/v1/companion/%252e%252e%252fadmin",
		"/ext/v1/companion/123%2fextra",
		"/ext/v1/companion/reviews?x=1",
		"/ext/v1/companion/reviews#frag",
		"/ext/v1/companion/reviews\r\nX-Injected: 1",
	} {
		if isSafeRPCEndpoint(badPath) {
			t.Fatalf("unsafe RPC endpoint %q MUST be rejected", badPath)
		}
	}
}

func TestIsCompanionRouteAllowedExactMatchAndBuiltins(t *testing.T) {
	decl := runtimehub.ExtensionDecl{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        "dev/demo",
		DisplayName:     "Demo",
		Capabilities: runtimehub.ExtensionCapabilities{
			CompanionManifest: true,
			CompanionState:    true,
			CompanionTune:     true,
			CompanionAction:   true,
		},
		AllowedCompanionRoutes: []string{
			"GET /ext/v1/companion/items",
			"GET /ext/v1/companion/wild/*", // must NOT match arbitrary subpaths!
		},
	}
	// Built-in canonical routes auto-allowed by capability
	for _, ok := range [][2]string{
		{"GET", "/ext/v1/companion/manifest"},
		{"GET", "/ext/v1/companion/state"},
		{"POST", "/ext/v1/companion/tune"},
		{"POST", "/ext/v1/companion/action"},
		{"GET", "/ext/v1/companion/items"},
	} {
		if !isCompanionRouteAllowed(ok[0], ok[1], decl) {
			t.Fatalf("expected allowed companion route %s %s", ok[0], ok[1])
		}
	}
	// Admin paths, wrong method, and wildcard prefix expansion MUST be denied
	for _, bad := range [][2]string{
		{"GET", "/ext/v1/admin/schema"},
		{"POST", "/ext/v1/admin/reload"},
		{"POST", "/ext/v1/companion/items"},
		{"GET", "/ext/v1/companion/wild/123"},
		{"GET", "/ext/v1/other/data"},
	} {
		if isCompanionRouteAllowed(bad[0], bad[1], decl) {
			t.Fatalf("expected denied companion route %s %s", bad[0], bad[1])
		}
	}
}

func TestAdminExtSaveHeaders0600NonDowngradeAndAllSiblingReload(t *testing.T) {
	cfgDir := t.TempDir()
	rtDir := newShortRuntimeDir(t)
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	confPath := filepath.Join(cfgDir, "script-opts", "demo_toml.toml")
	// Pre-existing 0600 file on disk: MUST NEVER be downgraded to 0644 even if extension says configMode="0644" & hasSecrets=false!
	_ = os.WriteFile(confPath, []byte("token = \"OLD_DISK_SECRET\"\nrate = 1\n"), 0o600)

	var mpvSock string
	if runtime.GOOS == "windows" {
		mpvSock = fmt.Sprintf(`\\.\pipe\mpvhub-ext-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	} else {
		sockDir, serr := os.MkdirTemp("", "mh-ext-*")
		if serr != nil {
			t.Fatal(serr)
		}
		defer func() { _ = os.RemoveAll(sockDir) }()
		mpvSock = filepath.Join(sockDir, "m.sock")
		mpvLn, err := net.Listen("unix", mpvSock)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = mpvLn.Close() }()
		go func() {
			for {
				c, aerr := mpvLn.Accept()
				if aerr != nil {
					return
				}
				_ = c.Close()
			}
		}()
	}

	started := time.Now().UnixMilli()
	sec := runtimehub.NewID(32)
	var reloadedPlugins []string
	gotCurrentDiskText := ""
	gotPluginHdr := ""
	gotLocaleHdr := ""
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
				InstanceID:      "svc-toml",
				StartedAt:       started,
				Extensions: []runtimehub.ExtensionDecl{
					{
						ProtocolVersion: "ext-v1",
						PluginID:        "dev/toml-ext",
						DisplayName:     "TOML Ext",
						ConfigFile:      "script-opts/demo_toml.toml",
						ConfigMode:      "0644", // intentionally lower than existing 0600 to test non-downgrade safeguard!
						Capabilities:    runtimehub.ExtensionCapabilities{AdminSchema: true, AdminSave: true},
					},
					{
						ProtocolVersion: "ext-v1",
						PluginID:        "dev/toml-sibling",
						DisplayName:     "TOML Sibling",
						ConfigFile:      "script-opts/demo_toml.toml", // shares exact same canonical configFile!
						Capabilities:    runtimehub.ExtensionCapabilities{AdminSave: true},
					},
				},
			})
		case "/ext/v1/admin/schema":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"protocolVersion": "ext-v1",
				"schemaVersion":   1,
				"pluginId":        "dev/toml-ext",
				"fields": []map[string]any{
					{"key": "rate", "label": "Rate", "type": "number"},
				},
			})
		case "/ext/v1/admin/validate":
			gotPluginHdr = r.Header.Get("X-Mpvhub-Plugin-Id")
			gotLocaleHdr = r.Header.Get("X-Mpvhub-Locale")
			var req struct {
				Values          map[string]any `json:"values"`
				CurrentDiskText string         `json:"currentDiskText"`
				ClearSecrets    []string       `json:"clearSecrets"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotCurrentDiskText = req.CurrentDiskText
			_ = json.NewEncoder(w).Encode(map[string]any{
				"valid":        true,
				"renderedText": "token = \"OLD_DISK_SECRET\"\nrate = 5\n",
				"hasSecrets":   false,
			})
		case "/ext/v1/admin/reload":
			reloadedPlugins = append(reloadedPlugins, r.Header.Get("X-Mpvhub-Plugin-Id"))
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer extSrv.Close()

	pid := os.Getpid()
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID:   "mpv-host",
		Role:         "mpv",
		PID:          pid,
		MpvPID:       pid,
		MpvSocket:    mpvSock,
		MpvConfigDir: cfgDir,
		StartedAt:    started,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "svc-toml",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		MpvSocket:  mpvSock,
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(extSrv.URL, "http://"),
		RPCSecret:  sec,
		StartedAt:  started,
	}); err != nil {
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

	wins, err := srv.rtIndex.ListWindows(context.Background())
	if err != nil || len(wins) != 1 {
		t.Fatalf("expected 1 window, got %+v err=%v", wins, err)
	}
	winID := wins[0].WindowID

	client, csrf := exchangeTestSession(t, "http://"+srv.AdminAddr(), tok)
	saveBody, _ := json.Marshal(map[string]any{"values": map[string]any{"rate": 5}})
	req, _ := http.NewRequest(http.MethodPost, "http://"+srv.AdminAddr()+"/api/admin/ext/"+winID+"/dev/toml-ext/save", bytes.NewReader(saveBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("X-Mpvhub-Locale", "zh-CN")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 save, got %d", resp.StatusCode)
	}
	if gotPluginHdr != "dev/toml-ext" || gotLocaleHdr != "zh-CN" {
		t.Fatalf("expected X-Mpvhub-Plugin-Id=dev/toml-ext & X-Mpvhub-Locale=zh-CN, got %q / %q", gotPluginHdr, gotLocaleHdr)
	}
	if !strings.Contains(gotCurrentDiskText, "OLD_DISK_SECRET") {
		t.Fatalf("Studio must pass currentDiskText to /ext/v1/admin/validate, got %q", gotCurrentDiskText)
	}
	disk, _ := os.ReadFile(confPath)
	if string(disk) != "token = \"OLD_DISK_SECRET\"\nrate = 5\n" {
		t.Fatalf("expected non-JSON TOML renderedText on disk, got %q", string(disk))
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(confPath)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("existing 0600 file MUST NOT downgrade to %o!", st.Mode().Perm())
		}
	}
	if len(reloadedPlugins) != 2 {
		t.Fatalf("expected BOTH extensions sharing canonical configFile to receive /reload, got %v", reloadedPlugins)
	}
}

func TestExtEventsMultiplexerOnDemandAndRouting(t *testing.T) {
	cfgDir := t.TempDir()
	rtDir := newShortRuntimeDir(t)

	started := time.Now().UnixMilli()
	sec := runtimehub.NewID(32)
	var sseConnects atomic.Int32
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
				InstanceID:      "svc-sse",
				StartedAt:       started,
				Extensions: []runtimehub.ExtensionDecl{{
					ProtocolVersion: "ext-v1",
					PluginID:        "dev/live-push",
					DisplayName:     "Live Push",
					Capabilities:    runtimehub.ExtensionCapabilities{Events: true, CompanionState: true},
				}},
			})
		case "/ext/v1/events":
			if r.Header.Get("X-Mpvhub-Plugin-Id") != "dev/live-push" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			sseConnects.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fl, ok := w.(http.Flusher)
			if !ok {
				return
			}
			_, _ = fmt.Fprintf(w, "event: state.changed\ndata: {\"revision\":7,\"patch\":{\"enabled\":true}}\n\n")
			fl.Flush()
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer extSrv.Close()

	pid := os.Getpid()
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID:   "svc-sse",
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

	// Without any frontend SSE client, zero upstream /ext/v1/events connections should be opened!
	time.Sleep(150 * time.Millisecond)
	if sseConnects.Load() != 0 {
		t.Fatalf("expected 0 upstream SSE connections with 0 subscribers, got %d", sseConnects.Load())
	}

	// Subscribe to Admin /api/events -> Studio opens 1 upstream stream and forwards ext.state!
	client, _ := exchangeTestSession(t, "http://"+srv.AdminAddr(), tok)
	sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer scancel()
	req, _ := http.NewRequestWithContext(sctx, http.MethodGet, "http://"+srv.AdminAddr()+"/api/events", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("open /api/events: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	scanner := bufio.NewScanner(resp.Body)
	gotExtState := false
	lastEvent := ""
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event:") {
			lastEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
		if lastEvent == "ext.state" && strings.HasPrefix(line, "data:") {
			if strings.Contains(line, `"dev/live-push"`) && strings.Contains(line, `"revision":7`) {
				gotExtState = true
				break
			}
		}
	}
	if !gotExtState {
		t.Fatalf("did not receive multiplexed ext.state SSE event from /ext/v1/events (connects=%d)", sseConnects.Load())
	}
}

func TestStoreShaderPresetsAndGlobalDualTrackKeybindingsAPI(t *testing.T) {
	cfgDir := t.TempDir()
	rtDir := newShortRuntimeDir(t)
	_ = os.MkdirAll(filepath.Join(cfgDir, "shaders"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "shaders", "a.glsl"), []byte("// a\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "shaders", "b.glsl"), []byte("// b\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "uosc_like.conf"), []byte("toggle_key=Ctrl+k\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "input.conf"), []byte("SPACE cycle pause\n"), 0o644)

	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"bloc97/anime4k": {
				ID:      "bloc97/anime4k",
				Version: "4.0.1",
				Status:  "enabled",
				ShaderPresets: []mpvconf.ShaderPreset{
					{
						ID:      "mode-a",
						Label:   "Mode A",
						Default: true,
						When:    &mpvconf.ShaderWhen{MaxHeight: 1080},
						Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/a.glsl", Stage: "luma-upscale", Order: 10}},
					},
					{
						ID:      "mode-b",
						Label:   "Mode B",
						Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/b.glsl", Stage: "post-scale", Order: 10}},
					},
				},
			},
			"dev/dual": {
				ID:             "dev/dual",
				Version:        "1.0.0",
				Status:         "enabled",
				ScriptOptsName: "uosc_like",
				InputBindings: []mpvconf.InputBinding{
					{Key: "Alt+k", Command: "script-binding dual/run", Comment: "Dual Run"},
				},
				OptionsSchema: []registry.OptionSchemaField{
					{Key: "toggle_key", Label: "Toggle Key", Type: "keybinding", Default: "Ctrl+k"},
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

	// 1. Switch shader preset -> mode-b, then off
	body, _ := json.Marshal(map[string]string{"packageId": "bloc97/anime4k", "presetId": "mode-b"})
	req, _ := http.NewRequest(http.MethodPost, base+"/api/admin/store/shader-presets", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST shader-presets failed: err=%v resp=%+v", err, resp)
	}
	_ = resp.Body.Close()

	managed, _ := os.ReadFile(filepath.Join(cfgDir, filepath.FromSlash(mpvconf.ManagedRelPath)))
	if !strings.Contains(string(managed), "~~/shaders/b.glsl") || strings.Contains(string(managed), "~~/shaders/a.glsl") {
		t.Fatalf("expected mode-b shader b.glsl in managed.mpv.conf, got:\n%s", managed)
	}

	// Switch to off -> no shader lines!
	offBody, _ := json.Marshal(map[string]string{"packageId": "bloc97/anime4k", "presetId": "off"})
	req2, _ := http.NewRequest(http.MethodPost, base+"/api/admin/store/shader-presets", bytes.NewReader(offBody))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-CSRF-Token", csrf)
	resp2, err := client.Do(req2)
	if err != nil || resp2.StatusCode != 200 {
		t.Fatalf("POST shader-presets off failed: err=%v resp=%+v", err, resp2)
	}
	_ = resp2.Body.Close()
	managedOff, _ := os.ReadFile(filepath.Join(cfgDir, filepath.FromSlash(mpvconf.ManagedRelPath)))
	if strings.Contains(string(managedOff), "glsl-shaders-append") {
		t.Fatalf("expected zero shaders when preset=off, got:\n%s", managedOff)
	}

	// 2. Global dual-track GET /api/admin/store/keybindings (no packageId) returns BOTH input-binding & script-opt!
	kbResp, err := client.Get(base + "/api/admin/store/keybindings")
	if err != nil || kbResp.StatusCode != 200 {
		t.Fatalf("GET global keybindings failed: err=%v resp=%+v", err, kbResp)
	}
	defer func() { _ = kbResp.Body.Close() }()
	var kbPayload struct {
		Bindings []registry.ResolvedPluginBinding `json:"bindings"`
	}
	_ = json.NewDecoder(kbResp.Body).Decode(&kbPayload)
	hasInput, hasOpt := false, false
	for _, b := range kbPayload.Bindings {
		if b.Source == "input-binding" && b.EffectiveKey == "Alt+k" {
			hasInput = true
		}
		if b.Source == "script-opt" && b.OptionKey == "toggle_key" && b.EffectiveKey == "Ctrl+k" {
			hasOpt = true
		}
	}
	if !hasInput || !hasOpt {
		t.Fatalf("expected global dual-track keybindings with both input-binding and script-opt, got %+v", kbPayload.Bindings)
	}
}

func TestAdminOnlyExtensionSSEEventsNeverLeakToCompanionPlane(t *testing.T) {
	rtDir := newShortRuntimeDir(t)
	cfgDir := t.TempDir()
	secret := strings.Repeat("b", 64)
	var sseHits atomic.Int32

	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ext/v1/events" {
			sseHits.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			_, _ = fmt.Fprint(w, "event: state.changed\ndata: {\"revision\":1,\"patch\":{\"secretAdminMetric\":42}}\n\n")
			if fl != nil {
				fl.Flush()
			}
			<-r.Context().Done()
			return
		}
		http.NotFound(w, r)
	}))
	defer extSrv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, tok, err := StartForTest(ctx, Options{
		RuntimeDir:   rtDir,
		MpvConfigDir: cfgDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Admin-only extension: capabilities.events=true, ALL companion* capabilities=false!
	wins := []runtimehub.WindowGroup{
		{
			WindowID: "mpv-999",
			Extensions: []runtimehub.BoundExtension{
				{
					Service: runtimehub.InstanceRecord{
						InstanceID: "adm-only-1",
						Role:       "extension",
						RPCNetwork: "tcp",
						RPCAddr:    extSrv.Listener.Addr().String(),
						RPCSecret:  secret,
						StartedAt:  1700000000000,
					},
					Decl: runtimehub.ExtensionDecl{
						ProtocolVersion: runtimehub.ProtocolVersionV1,
						PluginID:        "acme/admin-only",
						DisplayName:     "Admin Only",
						Capabilities: runtimehub.ExtensionCapabilities{
							AdminSchema: true,
							Events:      true,
						},
					},
				},
			},
		},
	}

	// 1. Companion-only subscriber demand MUST NOT even connect to an Admin-only extension!
	srv.extEvents.Reconcile(wins, false, true)
	time.Sleep(120 * time.Millisecond)
	if sseHits.Load() != 0 {
		t.Fatalf("expected 0 upstream SSE connections for Admin-only ext under Companion-only demand, got %d", sseHits.Load())
	}

	// 2. Subscribe both Admin (/api/events) and a real HTTP Companion SSE stream; Admin receives ext.state while Companion receives ZERO events!
	compHubSrv := httptest.NewServer(srv.companionSSE)
	defer compHubSrv.Close()
	cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer ccancel()
	creq, _ := http.NewRequestWithContext(cctx, http.MethodGet, compHubSrv.URL, nil)
	cresp, err := http.DefaultClient.Do(creq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cresp.Body.Close() }()
	compLeaked := make(chan string, 1)
	go func(body io.Reader) {
		sc := bufio.NewScanner(body)
		for sc.Scan() {
			ln := sc.Text()
			if strings.Contains(ln, "secretAdminMetric") || strings.Contains(ln, "acme/admin-only") {
				compLeaked <- ln
				return
			}
		}
	}(cresp.Body)

	client, _ := exchangeTestSession(t, "http://"+srv.AdminAddr(), tok)
	actx, acancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer acancel()
	areq, _ := http.NewRequestWithContext(actx, http.MethodGet, "http://"+srv.AdminAddr()+"/api/events", nil)
	aresp, err := client.Do(areq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = aresp.Body.Close() }()

	srv.extEvents.Reconcile(wins, true, true)
	gotAdmin := false
	asc := bufio.NewScanner(aresp.Body)
	for asc.Scan() {
		if strings.Contains(asc.Text(), "secretAdminMetric") {
			gotAdmin = true
			break
		}
	}
	if !gotAdmin {
		t.Fatal("expected Admin SSE to receive ext.state from Admin-only extension")
	}

	select {
	case leaked := <-compLeaked:
		t.Fatalf("SECURITY LEAK: Admin-only extension event leaked to Companion LAN SSE: %s", leaked)
	case <-time.After(150 * time.Millisecond):
		// Expected: zero leakage to Companion plane!
	}
}
