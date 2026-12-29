package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

// TestHelperExtServeChild acts as a tiny self-hosted ext-v1 child process invoked by TestExtServeLifecycleAndCheck.
func TestHelperExtServeChild(t *testing.T) {
	if os.Getenv("MPVHUB_TEST_EXT_CHILD") != "1" {
		return
	}
	secret := os.Getenv("MPVHUB_EXT_SECRET")
	readyFile := os.Getenv("MPVHUB_EXT_READY_FILE")
	instanceID := os.Getenv("MPVHUB_INSTANCE_ID")
	startedAt, _ := strconv.ParseInt(os.Getenv("MPVHUB_STARTED_AT"), 10, 64)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(2)
	}
	defer func() { _ = ln.Close() }()

	var mu sync.Mutex
	lastSeq := int64(0)
	rev := int64(1)

	mux := http.NewServeMux()
	auth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if secret != "" {
				want := "Bearer " + secret
				if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(want)) != 1 {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
			}
			next(w, r)
		}
	}

	mux.HandleFunc("/ext/v1/health", auth(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(runtimehub.HealthResponse{
			OK:              true,
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			InstanceID:      instanceID,
			StartedAt:       startedAt,
			Extensions: []runtimehub.ExtensionDecl{{
				ProtocolVersion: runtimehub.ProtocolVersionV1,
				PluginID:        "dev/helper-ext",
				DisplayName:     "Helper Ext",
				DisplayNameL10n: map[string]string{
					"zh-CN": "辅助扩展",
					"en":    "Helper Ext",
				},
				ConfigFile: "script-opts/helper_ext.conf",
				Capabilities: runtimehub.ExtensionCapabilities{
					AdminSchema:       true,
					AdminTune:         true,
					AdminSave:         true,
					CompanionManifest: true,
					CompanionState:    true,
					Events:            true,
				},
			}},
		})
	}))

	mux.HandleFunc("/ext/v1/admin/schema", auth(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"protocolVersion": "ext-v1",
			"schemaVersion":   1,
			"pluginId":        "dev/helper-ext",
			"groups":          []map[string]any{{"id": "general", "label": "General"}},
			"fields":          []map[string]any{{"key": "enabled", "group": "general", "label": "Enabled", "type": "bool", "live": true}},
			"values":          map[string]any{"enabled": true},
		})
	}))

	mux.HandleFunc("/ext/v1/admin/tune", auth(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		defer mu.Unlock()
		if seqF, ok := req["clientSeq"].(float64); ok && int64(seqF) > 0 {
			seq := int64(seqF)
			if seq <= lastSeq {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "stale": true, "clientSeq": lastSeq, "revision": rev, "state": map[string]any{"enabled": true}})
				return
			}
			lastSeq = seq
		}
		rev++
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "stale": false, "clientSeq": lastSeq, "revision": rev, "state": map[string]any{"enabled": true}})
	}))

	mux.HandleFunc("/ext/v1/admin/validate", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			CurrentDiskText string `json:"currentDiskText"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"valid":        true,
			"renderedText": req.CurrentDiskText + "\nenabled=yes\n",
		})
	}))

	mux.HandleFunc("/ext/v1/admin/reload", auth(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		rev++
		curRev := rev
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":       true,
			"message":  "reloaded",
			"revision": curRev,
			"state":    map[string]any{"enabled": true},
		})
	}))

	mux.HandleFunc("/ext/v1/companion/manifest", auth(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"protocolVersion": "ext-v1",
			"schemaVersion":   1,
			"pluginId":        "dev/helper-ext",
			"tabs": []map[string]any{
				{"id": "ctrl", "label": "Controls", "primitive": "controls", "toggles": []map[string]any{{"key": "enabled", "onLabel": "On", "offLabel": "Off"}}},
			},
		})
	}))

	mux.HandleFunc("/ext/v1/companion/state", auth(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		curRev := rev
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"revision": curRev, "state": map[string]any{"enabled": true}})
	}))

	mux.HandleFunc("/ext/v1/events", auth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if fl, ok := w.(http.Flusher); ok {
			_, _ = w.Write([]byte(": ping\n\n"))
			fl.Flush()
		}
		<-r.Context().Done()
	}))

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	// Publish ready file atomically
	payload, _ := json.Marshal(readyFilePayload{
		RPCNetwork: "tcp",
		RPCAddr:    ln.Addr().String(),
	})
	tmp := readyFile + ".tmp"
	//nolint:gosec // G703: readyFile is provided by ext-serve test harness via MPVHUB_EXT_READY_FILE
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		os.Exit(3)
	}
	//nolint:gosec // G703: readyFile is provided by ext-serve test harness via MPVHUB_EXT_READY_FILE
	if err := os.Rename(tmp, readyFile); err != nil {
		os.Exit(4)
	}

	// Block until ext-serve terminates us
	select {}
}

func TestExtServeLifecycleAndContractVerification(t *testing.T) {
	rtDir := t.TempDir()
	_ = os.Chmod(rtDir, 0o700)

	t.Setenv("MPVHUB_TEST_EXT_CHILD", "1")
	selfBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- executeExtServe(ctx, extServeOptions{
			RuntimeDir:   rtDir,
			MpvPID:       os.Getpid(),
			MpvConfigDir: t.TempDir(),
			ReadyTimeout: 5 * time.Second,
			Command:      []string{selfBin, "-test.run=^TestHelperExtServeChild$"},
		})
	}()

	// Wait for transport-only registration file + live RuntimeIndex discovery
	idx := runtimehub.NewRuntimeIndex(rtDir)
	defer idx.Close()
	deadline := time.Now().Add(4 * time.Second)
	var wins []runtimehub.WindowGroup
	for time.Now().Before(deadline) {
		wins, _ = idx.Refresh(context.Background())
		if len(wins) == 1 && len(wins[0].Extensions) == 1 {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if len(wins) != 1 || len(wins[0].Extensions) != 1 || wins[0].Extensions[0].Decl.PluginID != "dev/helper-ext" {
		t.Fatalf("expected live dev/helper-ext via ext-serve, got %+v", wins)
	}

	// Verify registration file is strictly transport-only (no extensions[])
	entries, _ := os.ReadDir(filepath.Join(rtDir, "instances"))
	if len(entries) != 1 {
		t.Fatalf("expected 1 instance file, got %d", len(entries))
	}
	rawReg, _ := os.ReadFile(filepath.Join(rtDir, "instances", entries[0].Name()))
	if strings.Contains(string(rawReg), `"extensions"`) {
		t.Fatalf("ext-serve must write transport-only registration without extensions[], got:\n%s", rawReg)
	}

	// Run full ext-check against our live ext-serve wrapped child!
	// Calling runExtCheck directly exits only on failure; let's invoke it via normal flow and assert it returns!
	runExtCheck([]string{"--runtime-dir", rtDir, "dev/helper-ext"})

	// Cancel ext-serve context -> must cleanly unregister & kill child process tree!
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("executeExtServe returned unexpected error on graceful cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("executeExtServe hung during shutdown")
	}

	afterEntries, _ := os.ReadDir(filepath.Join(rtDir, "instances"))
	if len(afterEntries) != 0 {
		t.Fatalf("expected 0 registration files after ext-serve shutdown, got %d", len(afterEntries))
	}
}

func TestResolveExtServeCommandPythonDiscoveryAndIsolatedFlags(t *testing.T) {
	if _, _, ok := mpvenv.DiscoverPython3(); !ok {
		t.Skip("python3 not available in test environment")
	}

	// Non-python command must pass through verbatim.
	bin, args, err := resolveExtServeCommand(context.Background(), []string{"/usr/local/bin/my-ext", "--flag", "x"})
	if err != nil || bin != "/usr/local/bin/my-ext" || len(args) != 2 || args[0] != "--flag" {
		t.Fatalf("non-python command altered: bin=%q args=%v err=%v", bin, args, err)
	}

	// Bare python3 + .py script injects -I -B.
	pyBin, pyArgs, err := resolveExtServeCommand(context.Background(), []string{"python3", "server.py", "--port", "0"})
	if err != nil || pyBin == "" {
		t.Fatalf("resolve python3 failed: bin=%q err=%v", pyBin, err)
	}
	joined := strings.Join(pyArgs, " ")
	if !strings.Contains(joined, "-I -B server.py --port 0") {
		t.Fatalf("expected -I -B injected before server.py, got args=%v", pyArgs)
	}

	// Already passing -I -B (or combined -IB) must NOT duplicate flags.
	_, pyArgsDup, err := resolveExtServeCommand(context.Background(), []string{"python", "-I", "-B", "server.py"})
	if err != nil {
		t.Fatal(err)
	}
	countI, countB := 0, 0
	for _, a := range pyArgsDup {
		if a == "-I" {
			countI++
		}
		if a == "-B" {
			countB++
		}
	}
	if countI != 1 || countB != 1 {
		t.Fatalf("must not duplicate -I/-B when already passed: args=%v", pyArgsDup)
	}
	_, pyArgsComb, err := resolveExtServeCommand(context.Background(), []string{"python3", "-IB", "server.py"})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range pyArgsComb {
		if a == "-I" || a == "-B" {
			t.Fatalf("must not inject -I/-B when combined -IB is already passed: args=%v", pyArgsComb)
		}
	}

	// `py -3 server.py` must not produce duplicate `-3 -3`.
	_, py3Args, err := resolveExtServeCommand(context.Background(), []string{"py", "-3", "server.py"})
	if err != nil {
		t.Fatal(err)
	}
	count3 := 0
	for _, a := range py3Args {
		if a == "-3" {
			count3++
		}
	}
	if count3 > 1 {
		t.Fatalf("py -3 produced duplicate -3 flags: %v", py3Args)
	}

	// `-c` and `-m` invocations are NOT .py scripts -> must NOT inject -I -B!
	for _, cmd := range [][]string{
		{"python3", "-c", "print('ok.py')"},
		{"python", "-m", "http.server"},
	} {
		_, cArgs, cerr := resolveExtServeCommand(context.Background(), cmd)
		if cerr != nil {
			t.Fatalf("resolve %v failed: %v", cmd, cerr)
		}
		for _, a := range cArgs {
			if a == "-I" || a == "-B" {
				t.Fatalf("must NOT inject -I/-B for non-script invocation %v, got %v", cmd, cArgs)
			}
		}
	}
}

func TestExtServeMpvPIDZeroIPCConnectTimeoutExitsCleanly(t *testing.T) {
	rtDir := t.TempDir()
	_ = os.Chmod(rtDir, 0o700)

	t.Setenv("MPVHUB_TEST_EXT_CHILD", "1")
	selfBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	unreachableSock := filepath.Join(rtDir, "nonexistent-mpv.sock")
	if runtime.GOOS == "windows" {
		unreachableSock = `\\.\pipe\mpvhub-nonexistent-` + runtimehub.NewID(6)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- executeExtServe(ctx, extServeOptions{
			RuntimeDir:        rtDir,
			MpvPID:            0,
			MpvSocket:         unreachableSock,
			MpvConfigDir:      t.TempDir(),
			ReadyTimeout:      4 * time.Second,
			IPCConnectTimeout: 400 * time.Millisecond,
			Command:           []string{selfBin, "-test.run=^TestHelperExtServeChild$"},
		})
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("executeExtServe returned unexpected error on IPC connect timeout: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("executeExtServe hung forever with MpvPID==0 after IPC connect timeout!")
	}
}

func TestExtCheckAdminReloadAndDisplayNameL10nValidators(t *testing.T) {
	// Valid admin/reload responses
	validReloads := []map[string]any{
		{"ok": true},
		{"ok": false, "message": "failed"},
		{"ok": true, "revision": float64(0), "state": map[string]any{"x": 1}},
		{"ok": true, "message": "reloaded", "revision": float64(42), "state": map[string]any{}},
	}
	for i, obj := range validReloads {
		if err := validateAdminReloadResponse(obj); err != nil {
			t.Fatalf("valid reload response #%d rejected: %v (%+v)", i, err, obj)
		}
	}

	// Invalid admin/reload responses
	invalidReloads := []map[string]any{
		nil,
		{},
		{"ok": "yes"},
		{"ok": true, "message": 123},
		{"ok": true, "revision": float64(-1)},
		{"ok": true, "revision": float64(1.5)},
		{"ok": true, "revision": "1"},
		{"ok": true, "state": []any{}},
		{"ok": true, "state": nil},
		{"ok": true, "unexpectedField": "nope"},
	}
	for i, obj := range invalidReloads {
		if err := validateAdminReloadResponse(obj); err == nil {
			t.Fatalf("invalid reload response #%d MUST be rejected: %+v", i, obj)
		}
	}

	// DisplayNameL10n validation
	if err := validateExtCheckDisplayNameL10n(map[string]string{"en": "Demo", "zh-CN": "演示"}); err != nil {
		t.Fatalf("valid displayNameL10n rejected: %v", err)
	}
	for _, bad := range []map[string]string{
		{"bad locale!": "Demo"},
		{" zh-CN ": "演示"},
		{"en": "   "},
	} {
		if err := validateExtCheckDisplayNameL10n(bad); err == nil {
			t.Fatalf("invalid displayNameL10n %+v MUST be rejected", bad)
		}
	}
}
