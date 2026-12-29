package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitReadyPayload(t *testing.T, readyPath string, timeout time.Duration) readyFilePayload {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(readyPath)
		if err == nil && len(bytes.TrimSpace(raw)) > 0 {
			var p readyFilePayload
			if json.Unmarshal(raw, &p) == nil && p.RPCNetwork != "" && p.RPCAddr != "" {
				return p
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for ready file %s", readyPath)
	return readyFilePayload{}
}

func doTestJSON(t *testing.T, client *http.Client, method, url, secret, locale string, body any) (*http.Response, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	if locale != "" {
		req.Header.Set("X-Mpvhub-Locale", locale)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func TestAdminOnlyLifecycleAuthSchemaValidateReloadAndStdinEOF(t *testing.T) {
	rtDir := t.TempDir()
	mpvCfgDir := t.TempDir()
	cacheDir := t.TempDir()

	cfgPath := filepath.Join(mpvCfgDir, "script-opts", "mpvhub_bookmarks.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	initialDisk := `{
  "leadInSec": 1.0,
  "autoResume": false,
  "sortOrder": "recent",
  "syncEndpoint": "https://dav.example.com/bm",
  "syncToken": "disk-secret-1234",
  "customKey": "keep-me"
}
`
	if err := os.WriteFile(cfgPath, []byte(initialDisk), 0o600); err != nil {
		t.Fatal(err)
	}

	seedBookmarks := map[string][]Bookmark{
		"/videos/ep01.mkv": {
			{ID: "a1", TimeSec: 12.5, Label: "OP", CreatedAt: 1000},
			{ID: "a2", TimeSec: 95.0, Label: "Scene", CreatedAt: 2000},
		},
		"/videos/ep02.mkv": {
			{ID: "b1", TimeSec: 42.0, Label: "Clip", CreatedAt: 3000},
		},
	}
	bmRaw, _ := json.Marshal(seedBookmarks)
	if err := os.WriteFile(filepath.Join(cacheDir, "bookmarks.json"), bmRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	instID := "offline-" + runtimehub.NewID(6)
	secret := runtimehub.NewID(32)
	startedAt := time.Now().UnixMilli()
	readyPath := filepath.Join(rtDir, "offline-ready-"+instID+".json")
	if err := os.WriteFile(readyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	stdinR, stdinW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- runAdminOnly(ctx, adminOnlyOptions{
			MpvConfigDir: mpvCfgDir,
			CacheDir:     cacheDir,
			RPCSecret:    secret,
			ReadyFile:    readyPath,
			InstanceID:   instID,
			StartedAt:    startedAt,
		}, stdinR)
	}()

	ready := waitReadyPayload(t, readyPath, 3*time.Second)
	if ready.RPCNetwork != "tcp" || !strings.HasPrefix(ready.RPCAddr, "127.0.0.1:") || ready.StartedAt != startedAt {
		t.Fatalf("unexpected ready payload: %+v", ready)
	}
	if err := runtimehub.ValidateRPCTransport(rtDir, ready.RPCNetwork, ready.RPCAddr, secret); err != nil {
		t.Fatalf("ValidateRPCTransport failed: %v", err)
	}

	// Zero instances/*.json pollution
	if entries, _ := os.ReadDir(filepath.Join(rtDir, "instances")); len(entries) != 0 {
		t.Fatalf("admin-only mode must never write runtimeDir/instances, found: %v", entries)
	}

	rec := runtimehub.InstanceRecord{
		InstanceID: instID,
		Role:       "extension-offline",
		RPCNetwork: ready.RPCNetwork,
		RPCAddr:    ready.RPCAddr,
		RPCSecret:  secret,
		StartedAt:  startedAt,
	}
	client := runtimehub.NewRPCClient(rec, 5*time.Second)
	baseURL := runtimehub.RPCBaseURL(rec)

	// Bearer auth enforcement
	unauthResp, _ := doTestJSON(t, client, http.MethodGet, baseURL+"/ext/v1/health", "", "en", nil)
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Authorization header, got %d", unauthResp.StatusCode)
	}
	wrongResp, _ := doTestJSON(t, client, http.MethodGet, baseURL+"/ext/v1/admin/schema", "wrong-secret", "en", nil)
	if wrongResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong Bearer token, got %d", wrongResp.StatusCode)
	}

	// Health cross-check via runtimehub.ProbeHealth
	health, err := runtimehub.ProbeHealth(context.Background(), client, rtDir, rec)
	if err != nil {
		t.Fatalf("ProbeHealth failed: %v", err)
	}
	if health.InstanceID != instID || health.StartedAt != startedAt || len(health.Extensions) != 1 {
		t.Fatalf("unexpected health response: %+v", health)
	}
	ext := health.Extensions[0]
	if ext.PluginID != pluginID || ext.ConfigFile != configRel || ext.ConfigMode != "0600" {
		t.Fatalf("unexpected extension decl: %+v", ext)
	}
	if ext.DisplayName != displayNameEN || ext.DisplayNameL10n["en"] != displayNameEN || ext.DisplayNameL10n["zh-CN"] != displayNameZH {
		t.Fatalf("unexpected canonical displayName/displayNameL10n in /health: %+v", ext)
	}
	if !ext.Capabilities.AdminSchema || !ext.Capabilities.AdminSave || !ext.Capabilities.AdminAction || ext.Capabilities.AdminTune {
		t.Fatalf("unexpected admin capabilities in offline mode: %+v", ext.Capabilities)
	}
	if ext.Capabilities.CompanionManifest || ext.Capabilities.CompanionState || ext.Capabilities.CompanionTune || ext.Capabilities.CompanionAction || len(ext.AllowedCompanionRoutes) != 0 {
		t.Fatalf("companion capabilities must be disabled in offline mode: %+v", ext)
	}

	// Schema in zh-CN: denoised statusItems, secret masked, offline-safe actions
	schemaResp, schema := doTestJSON(t, client, http.MethodGet, baseURL+"/ext/v1/admin/schema", secret, "zh-CN", nil)
	if schemaResp.StatusCode != http.StatusOK {
		t.Fatalf("schema failed: status=%d body=%+v", schemaResp.StatusCode, schema)
	}
	if schema["displayName"] != displayNameZH {
		t.Fatalf("expected canonical zh-CN schema displayName %q, got %v", displayNameZH, schema["displayName"])
	}
	_, schemaEn := doTestJSON(t, client, http.MethodGet, baseURL+"/ext/v1/admin/schema", secret, "en", nil)
	if schemaEn["displayName"] != displayNameEN {
		t.Fatalf("expected canonical en schema displayName %q, got %v", displayNameEN, schemaEn["displayName"])
	}
	vals := schema["values"].(map[string]any)
	if vals["syncToken"] != "" {
		t.Fatalf("syncToken must never leak plaintext in schema values, got %v", vals["syncToken"])
	}
	if vals["leadInSec"].(float64) != 1.0 || vals["autoResume"].(bool) != false || vals["sortOrder"].(string) != "recent" {
		t.Fatalf("unexpected loaded values from disk: %+v", vals)
	}
	secState := schema["secretState"].(map[string]any)["syncToken"].(map[string]any)
	if secState["configured"] != true || secState["source"] != "file" || secState["maskedHint"] != "••••1234" {
		t.Fatalf("unexpected secretState: %+v", secState)
	}
	statusItems := schema["statusItems"].([]any)
	if len(statusItems) != 2 {
		t.Fatalf("expected 2 denoised offline statusItems, got %+v", statusItems)
	}
	firstStatus := statusItems[0].(map[string]any)
	if !strings.Contains(firstStatus["value"].(string), "3") || !strings.Contains(firstStatus["value"].(string), "2") {
		t.Fatalf("expected saved bookmark summary (3 bookmarks, 2 videos), got %+v", firstStatus)
	}
	actions := schema["actions"].([]any)
	if len(actions) != 1 || actions[0].(map[string]any)["id"] != "validate_sync" {
		t.Fatalf("offline schema should only expose offline-safe validate_sync action, got %+v", actions)
	}

	// Tune and Companion routes are rejected in offline mode
	tuneResp, tuneBody := doTestJSON(t, client, http.MethodPost, baseURL+"/ext/v1/admin/tune", secret, "en", map[string]any{"leadInSec": 2.0})
	if tuneResp.StatusCode != http.StatusBadRequest || tuneBody["code"] != "offline_tune_unsupported" {
		t.Fatalf("expected 400 offline_tune_unsupported on /admin/tune, got %d %+v", tuneResp.StatusCode, tuneBody)
	}
	compResp, _ := doTestJSON(t, client, http.MethodGet, baseURL+"/ext/v1/companion/manifest", secret, "en", nil)
	if compResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for companion route in offline mode, got %d", compResp.StatusCode)
	}

	// Validate preserves unknown keys and disk secret when syncToken is blank
	valResp, valBody := doTestJSON(t, client, http.MethodPost, baseURL+"/ext/v1/admin/validate", secret, "zh-CN", map[string]any{
		"currentDiskText": initialDisk,
		"values": map[string]any{
			"leadInSec":    -1.5,
			"autoResume":   true,
			"sortOrder":    "time",
			"syncEndpoint": "https://dav.example.com/v2",
			"syncToken":    "",
		},
	})
	if valResp.StatusCode != http.StatusOK || valBody["valid"] != true || valBody["hasSecrets"] != true {
		t.Fatalf("validate failed: status=%d body=%+v", valResp.StatusCode, valBody)
	}
	rendered := valBody["renderedText"].(string)
	if !strings.Contains(rendered, `"customKey": "keep-me"`) || !strings.Contains(rendered, `"syncToken": "disk-secret-1234"`) {
		t.Fatalf("validate must preserve unknown keys and disk secret:\n%s", rendered)
	}

	// Env secret must NEVER be persisted to disk by validate
	t.Setenv(envSyncTok, "env-only-secret-9999")
	envValResp, envValBody := doTestJSON(t, client, http.MethodPost, baseURL+"/ext/v1/admin/validate", secret, "en", map[string]any{
		"currentDiskText": "",
		"values": map[string]any{
			"leadInSec":  0.5,
			"autoResume": true,
			"sortOrder":  "time",
			"syncToken":  "",
		},
	})
	if envValResp.StatusCode != http.StatusOK || strings.Contains(envValBody["renderedText"].(string), "env-only-secret-9999") {
		t.Fatalf("env secret must never be written to renderedText: %+v", envValBody)
	}

	// Validation error for bad URL
	badValResp, badValBody := doTestJSON(t, client, http.MethodPost, baseURL+"/ext/v1/admin/validate", secret, "en", map[string]any{
		"currentDiskText": "",
		"values": map[string]any{
			"leadInSec":    10.0,
			"syncEndpoint": "http://insecure.example.com",
		},
	})
	if badValResp.StatusCode != http.StatusBadRequest || badValBody["valid"] != false {
		t.Fatalf("expected 400 validation_failed, got %d %+v", badValResp.StatusCode, badValBody)
	}

	// Write renderedText to disk and reload
	if err := os.WriteFile(cfgPath, []byte(rendered), 0o600); err != nil {
		t.Fatal(err)
	}
	relResp, relBody := doTestJSON(t, client, http.MethodPost, baseURL+"/ext/v1/admin/reload", secret, "en", map[string]any{
		"configPath": cfgPath,
	})
	if relResp.StatusCode != http.StatusOK || relBody["ok"] != true {
		t.Fatalf("reload failed: %d %+v", relResp.StatusCode, relBody)
	}
	_, schemaAfter := doTestJSON(t, client, http.MethodGet, baseURL+"/ext/v1/admin/schema", secret, "en", nil)
	valsAfter := schemaAfter["values"].(map[string]any)
	if valsAfter["leadInSec"].(float64) != -1.5 || valsAfter["autoResume"].(bool) != true || valsAfter["sortOrder"].(string) != "time" {
		t.Fatalf("schema after reload did not reflect updated config: %+v", valsAfter)
	}

	// Offline actions: validate_sync works; clear_bookmarks returns clean bilingual offline notice (not 500)
	actOKResp, actOK := doTestJSON(t, client, http.MethodPost, baseURL+"/ext/v1/admin/action", secret, "zh-CN", map[string]any{
		"actionId":    "validate_sync",
		"draftValues": map[string]any{"syncEndpoint": "https://dav.example.com/ok"},
	})
	if actOKResp.StatusCode != http.StatusOK || actOK["ok"] != true {
		t.Fatalf("validate_sync action failed: %d %+v", actOKResp.StatusCode, actOK)
	}
	actClearResp, actClear := doTestJSON(t, client, http.MethodPost, baseURL+"/ext/v1/admin/action", secret, "zh-CN", map[string]any{
		"actionId": "clear_bookmarks",
	})
	if actClearResp.StatusCode != http.StatusOK || actClear["ok"] != false || !strings.Contains(actClear["message"].(string), "离线") {
		t.Fatalf("clear_bookmarks in offline mode should return clear bilingual notice, got %d %+v", actClearResp.StatusCode, actClear)
	}

	// Closing stdin causes graceful exit
	_ = stdinW.Close()
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("runAdminOnly returned error on stdin EOF: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runAdminOnly did not exit promptly after stdin EOF")
	}

	if entries, _ := os.ReadDir(filepath.Join(rtDir, "instances")); len(entries) != 0 {
		t.Fatalf("admin-only mode left files in runtimeDir/instances: %v", entries)
	}
}

func TestAdminOnlySubprocessFlagAndEnvMode(t *testing.T) {
	binName := "mpvhub-bookmarks-test"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(t.TempDir(), binName)
	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	cases := []struct {
		name    string
		args    []string
		envMode string
	}{
		{name: "flag", args: []string{"--admin-only"}, envMode: ""},
		{name: "env", args: nil, envMode: "admin-only"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rtDir := t.TempDir()
			cfgDir := t.TempDir()
			instID := "offline-" + runtimehub.NewID(6)
			secret := runtimehub.NewID(32)
			startedAt := time.Now().UnixMilli()
			readyPath := filepath.Join(rtDir, "offline-ready-"+instID+".json")
			if err := os.WriteFile(readyPath, nil, 0o600); err != nil {
				t.Fatal(err)
			}

			cmd := exec.Command(binPath, tc.args...)
			cmd.Env = append(os.Environ(),
				"MPVHUB_EXT_SECRET="+secret,
				"MPVHUB_EXT_READY_FILE="+readyPath,
				"MPVHUB_INSTANCE_ID="+instID,
				"MPVHUB_STARTED_AT="+json.Number(string(bytes.TrimSpace(mustMarshal(startedAt)))).String(),
				"MPVHUB_RUNTIME_DIR="+rtDir,
				"MPVHUB_MPV_CONFIG_DIR="+cfgDir,
			)
			if tc.envMode != "" {
				cmd.Env = append(cmd.Env, "MPVHUB_EXT_MODE="+tc.envMode)
			}
			stdinPipe, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr syncBuffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatalf("start failed: %v", err)
			}
			waitCh := make(chan error, 1)
			go func() { waitCh <- cmd.Wait() }()

			ready := waitReadyPayload(t, readyPath, 5*time.Second)
			rec := runtimehub.InstanceRecord{
				InstanceID: instID,
				Role:       "extension-offline",
				RPCNetwork: ready.RPCNetwork,
				RPCAddr:    ready.RPCAddr,
				RPCSecret:  secret,
				StartedAt:  startedAt,
			}
			client := runtimehub.NewRPCClient(rec, 5*time.Second)
			health, err := runtimehub.ProbeHealth(context.Background(), client, rtDir, rec)
			if err != nil {
				t.Fatalf("ProbeHealth failed: %v (stderr=%s)", err, stderr.String())
			}
			if health.InstanceID != instID || health.StartedAt != startedAt {
				t.Fatalf("health identity mismatch: %+v", health)
			}
			if entries, _ := os.ReadDir(filepath.Join(rtDir, "instances")); len(entries) != 0 {
				t.Fatalf("subprocess polluted instances/: %v", entries)
			}

			// Close stdin -> graceful exit 0
			_ = stdinPipe.Close()
			select {
			case err := <-waitCh:
				if err != nil {
					t.Fatalf("subprocess exited with error after stdin EOF: %v (stderr=%s)", err, stderr.String())
				}
			case <-time.After(4 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("subprocess did not exit after stdin EOF (stderr=%s)", stderr.String())
			}
		})
	}
}

func mustMarshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

type mockIPC struct {
	mu          sync.Mutex
	timePos     float64
	path        string
	title       string
	locale      string
	abLoopA     float64
	abLoopB     float64
	abStateIdx  int
	osdMessages []string
	seeks       []float64
	onCommand   func(cmd []any)
	events      chan mpvipc.Event
	done        chan struct{}
}

func newMockIPC() *mockIPC {
	return &mockIPC{
		abLoopA: math.NaN(),
		abLoopB: math.NaN(),
		events:  make(chan mpvipc.Event, 16),
		done:    make(chan struct{}),
	}
}

func (m *mockIPC) Command(_ context.Context, cmd any) (mpvipc.Response, error) {
	arr, _ := cmd.([]any)
	if m.onCommand != nil {
		m.onCommand(arr)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(arr) > 0 {
		switch arr[0] {
		case "show-text":
			if len(arr) >= 2 {
				m.osdMessages = append(m.osdMessages, fmt.Sprint(arr[1]))
			}
		case "seek":
			if len(arr) >= 2 {
				if f, ok := arr[1].(float64); ok {
					m.timePos = f
					m.seeks = append(m.seeks, f)
				}
			}
		case "ab-loop":
			m.abStateIdx = (m.abStateIdx + 1) % 3
			switch m.abStateIdx {
			case 0:
				m.abLoopA, m.abLoopB = math.NaN(), math.NaN()
			case 1:
				m.abLoopA, m.abLoopB = m.timePos, math.NaN()
			case 2:
				m.abLoopB = m.timePos + 5
			}
		}
	}
	return mpvipc.Response{Error: "success"}, nil
}

func (m *mockIPC) GetPropertyFloat(_ context.Context, name string) (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch name {
	case "time-pos":
		return m.timePos, nil
	case "ab-loop-a":
		if math.IsNaN(m.abLoopA) {
			return 0, fmt.Errorf("property unavailable")
		}
		return m.abLoopA, nil
	case "ab-loop-b":
		if math.IsNaN(m.abLoopB) {
			return 0, fmt.Errorf("property unavailable")
		}
		return m.abLoopB, nil
	default:
		return 0, fmt.Errorf("unknown prop %s", name)
	}
}

func (m *mockIPC) GetPropertyString(_ context.Context, name string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch name {
	case "path":
		return m.path, nil
	case "media-title":
		return m.title, nil
	case "user-data/mpvhub-locale":
		return m.locale, nil
	default:
		return "", fmt.Errorf("unknown prop %s", name)
	}
}

func (m *mockIPC) SetProperty(_ context.Context, _ string, _ any) error { return nil }
func (m *mockIPC) ObserveProperty(_ context.Context, _ int64, _ string) error {
	return nil
}
func (m *mockIPC) Events() <-chan mpvipc.Event { return m.events }
func (m *mockIPC) Done() <-chan struct{}       { return m.done }

func TestFormatStampRounding(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{0, "00:00.0"},
		{-3.5, "00:00.0"},
		{math.NaN(), "00:00.0"},
		{math.Inf(1), "00:00.0"},
		{5.4, "00:05.4"},
		{59.94, "00:59.9"},
		{59.95, "01:00.0"},
		{59.96, "01:00.0"},
		{119.99, "02:00.0"},
		{3661.26, "61:01.3"},
	}
	for _, tc := range cases {
		got := formatStamp(tc.in)
		if got != tc.want {
			t.Errorf("formatStamp(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestJumpPrevBookmarkNegativeLeadInAndEmptyOSD(t *testing.T) {
	ipc := newMockIPC()
	ipc.path = "/videos/movie.mkv"
	ipc.title = "Movie"
	ipc.timePos = 35.0
	ipc.locale = "en"

	app := newApp(ipc, filepath.Join(t.TempDir(), "cfg.json"), t.TempDir(), false)
	app.currentFile = ipc.path
	app.locale = "en"
	app.cfg.LeadInSec = -2.0 // jump lands at bm.TimeSec + 2.0

	// Empty bookmark list must show localized OSD
	if _, err := app.jumpPrevBookmark(context.Background()); err == nil {
		t.Fatal("expected error when bookmark list is empty")
	}
	if len(ipc.osdMessages) != 1 || !strings.Contains(ipc.osdMessages[0], "No bookmarks") {
		t.Fatalf("expected English empty OSD, got %v", ipc.osdMessages)
	}
	app.locale = "zh-CN"
	if _, err := app.jumpPrevBookmark(context.Background()); err == nil {
		t.Fatal("expected error when bookmark list is empty in zh-CN")
	}
	if len(ipc.osdMessages) != 2 || !strings.Contains(ipc.osdMessages[1], "暂无书签") {
		t.Fatalf("expected Chinese empty OSD, got %v", ipc.osdMessages)
	}

	// Add 3 bookmarks at 10s, 20s, 30s with leadInSec = -2.0.
	// Repeated jumpPrevBookmark must walk 30 -> 20 -> 10 -> wrap to 30, never looping on 30.
	app.byFile[ipc.path] = []Bookmark{
		{ID: "b1", TimeSec: 10.0, Label: "B1"},
		{ID: "b2", TimeSec: 20.0, Label: "B2"},
		{ID: "b3", TimeSec: 30.0, Label: "B3"},
	}

	wantTargets := []float64{32.0, 22.0, 12.0, 32.0}
	for i, want := range wantTargets {
		if _, err := app.jumpPrevBookmark(context.Background()); err != nil {
			t.Fatalf("jump #%d failed: %v", i, err)
		}
		if got := ipc.timePos; math.Abs(got-want) > 0.001 {
			t.Fatalf("jump #%d landed at %.2f, want %.2f (seeks=%v)", i, got, want, ipc.seeks)
		}
	}
}

func TestAddCurrentBookmarkReleasesLockBeforeIPCAndBumpsRevision(t *testing.T) {
	ipc := newMockIPC()
	ipc.path = "/videos/demo.mkv"
	ipc.title = "Demo"
	ipc.timePos = 59.96
	ipc.locale = "en"

	app := newApp(ipc, filepath.Join(t.TempDir(), "cfg.json"), t.TempDir(), false)
	lockVerified := false
	ipc.onCommand = func(cmd []any) {
		if len(cmd) > 0 && cmd[0] == "show-text" {
			// Must NOT deadlock: app.mu must already be released before IPC show-text.
			app.mu.Lock()
			lockVerified = true
			app.mu.Unlock()
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		app.runIPCWatcher(ctx)
	}()

	revBefore, _ := app.extStateEnvelope()
	// Trigger hotkey add via observed user-data property
	ipc.events <- mpvipc.Event{
		Event: "property-change",
		Name:  "user-data/mpvhub-locale",
		Data:  json.RawMessage(`"en"`),
	}
	ipc.events <- mpvipc.Event{
		Event: "property-change",
		Name:  "user-data/mpvhub-bookmarks-cmd",
		Data:  json.RawMessage(`"{\"seq\":1,\"cmd\":\"add\"}"`),
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rev, st := app.extStateEnvelope()
		if st["bookmarkCount"].(int) == 1 && rev > revBefore {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	revAfterAdd, stAfterAdd := app.extStateEnvelope()
	if stAfterAdd["bookmarkCount"].(int) != 1 {
		t.Fatalf("expected bookmarkCount=1 after hotkey add, got %v", stAfterAdd["bookmarkCount"])
	}
	if revAfterAdd <= revBefore {
		t.Fatalf("expected revision to increment on hotkey add: before=%d after=%d", revBefore, revAfterAdd)
	}
	if !lockVerified {
		t.Fatal("expected show-text IPC callback to run with app.mu unlocked")
	}

	// Verify English OSD + 01:00.0 stamp (not 00:60.0)
	ipc.mu.Lock()
	osds := append([]string(nil), ipc.osdMessages...)
	ipc.mu.Unlock()
	if len(osds) == 0 || !strings.Contains(osds[0], "Added bookmark 01:00.0") {
		t.Fatalf("expected English OSD with 01:00.0, got %v", osds)
	}

	// Delete bookmark must also increment revision
	app.mu.Lock()
	bmID := app.byFile[ipc.path][0].ID
	app.mu.Unlock()
	if !app.deleteBookmark(bmID) {
		t.Fatal("deleteBookmark returned false")
	}
	revAfterDel, stAfterDel := app.extStateEnvelope()
	if revAfterDel <= revAfterAdd || stAfterDel["bookmarkCount"].(int) != 0 {
		t.Fatalf("expected revision++ and count=0 after delete: rev=%d->%d count=%v", revAfterAdd, revAfterDel, stAfterDel["bookmarkCount"])
	}

	cancel()
	<-watcherDone
}

func TestCompanionLocaleAndListNodes(t *testing.T) {
	ipc := newMockIPC()
	ipc.path = "/videos/ep1.mkv"
	ipc.title = "Episode 1"
	ipc.timePos = 12.0
	ipc.locale = "en"

	app := newApp(ipc, filepath.Join(t.TempDir(), "cfg.json"), t.TempDir(), false)
	app.currentFile = ipc.path
	app.currentTitle = ipc.title
	app.locale = "en"

	secret := runtimehub.NewID(32)
	srv := httptest.NewServer(buildHTTPHandler(app, "inst-loc", time.Now().UnixMilli(), secret, false))
	defer srv.Close()
	client := srv.Client()

	// Verify canonical displayName on /companion/manifest in both locales
	mRespEn, mEn := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/manifest", secret, "en", nil)
	if mRespEn.StatusCode != http.StatusOK || mEn["displayName"] != displayNameEN {
		t.Fatalf("expected canonical en companion displayName %q, got %d %+v", displayNameEN, mRespEn.StatusCode, mEn)
	}
	mRespZh, mZh := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/manifest", secret, "zh-CN", nil)
	if mRespZh.StatusCode != http.StatusOK || mZh["displayName"] != displayNameZH {
		t.Fatalf("expected canonical zh-CN companion displayName %q, got %d %+v", displayNameZH, mRespZh.StatusCode, mZh)
	}

	// Add bookmark under en locale
	resp, body := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/action", secret, "en", map[string]any{
		"actionId": "add_bookmark",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body["message"].(string), "Added bookmark") {
		t.Fatalf("expected English add_bookmark message, got %d %+v", resp.StatusCode, body)
	}

	// Browse under en locale -> Delete action label & confirmText in English
	bRespEn, bEn := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/browse", secret, "en", nil)
	if bRespEn.StatusCode != http.StatusOK {
		t.Fatalf("browse en failed: %d", bRespEn.StatusCode)
	}
	itemsEn := bEn["items"].([]any)
	actEn := itemsEn[0].(map[string]any)["actions"].([]any)[0].(map[string]any)
	if actEn["label"] != "Delete" || !strings.HasPrefix(actEn["confirmText"].(string), "Delete ") {
		t.Fatalf("expected English delete action in listNodes, got %+v", actEn)
	}

	// Browse under zh-CN locale -> 删除 action label & confirmText in Chinese
	bRespZh, bZh := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/browse", secret, "zh-CN", nil)
	if bRespZh.StatusCode != http.StatusOK {
		t.Fatalf("browse zh-CN failed: %d", bRespZh.StatusCode)
	}
	itemsZh := bZh["items"].([]any)
	actZh := itemsZh[0].(map[string]any)["actions"].([]any)[0].(map[string]any)
	if actZh["label"] != "删除" || !strings.Contains(actZh["confirmText"].(string), "确认删除") {
		t.Fatalf("expected Chinese delete action in listNodes, got %+v", actZh)
	}

	bmID := itemsEn[0].(map[string]any)["id"].(string)

	// Select (jump) under en vs zh-CN
	sRespEn, sEn := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/select", secret, "en", map[string]any{"id": bmID})
	if sRespEn.StatusCode != http.StatusOK || !strings.Contains(sEn["message"].(string), "Jumped to") {
		t.Fatalf("expected English select message, got %d %+v", sRespEn.StatusCode, sEn)
	}
	sRespZh, sZh := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/select", secret, "zh-CN", map[string]any{"id": bmID})
	if sRespZh.StatusCode != http.StatusOK || !strings.Contains(sZh["message"].(string), "已跳转至") {
		t.Fatalf("expected Chinese select message, got %d %+v", sRespZh.StatusCode, sZh)
	}

	// lead_in_delta & toggle_ab_loop & delete_bookmark under zh-CN
	lRespZh, lZh := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/action", secret, "zh-CN", map[string]any{
		"actionId": "lead_in_delta", "value": 0.5,
	})
	if lRespZh.StatusCode != http.StatusOK || !strings.Contains(lZh["message"].(string), "提前回退") {
		t.Fatalf("expected Chinese lead_in_delta message, got %d %+v", lRespZh.StatusCode, lZh)
	}
	abRespZh, abZh := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/action", secret, "zh-CN", map[string]any{
		"actionId": "toggle_ab_loop",
	})
	if abRespZh.StatusCode != http.StatusOK || !strings.Contains(abZh["message"].(string), "A-B 循环") {
		t.Fatalf("expected Chinese toggle_ab_loop message, got %d %+v", abRespZh.StatusCode, abZh)
	}
	dRespZh, dZh := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/action", secret, "zh-CN", map[string]any{
		"actionId": "delete_bookmark", "itemId": bmID,
	})
	if dRespZh.StatusCode != http.StatusOK || dZh["message"] != "已删除书签" {
		t.Fatalf("expected Chinese delete_bookmark message, got %d %+v", dRespZh.StatusCode, dZh)
	}
}

func TestABStatusLabelLocalizedAndTimestamps(t *testing.T) {
	ipc := newMockIPC()
	ipc.path = "/videos/ep2.mkv"
	ipc.title = "Episode 2"
	ipc.timePos = 4.0
	ipc.locale = "en"

	app := newApp(ipc, filepath.Join(t.TempDir(), "cfg.json"), t.TempDir(), false)
	app.currentFile = ipc.path
	app.currentTitle = ipc.title
	app.locale = "en"

	secret := runtimehub.NewID(32)
	srv := httptest.NewServer(buildHTTPHandler(app, "inst-ab", time.Now().UnixMilli(), secret, false))
	defer srv.Close()
	client := srv.Client()

	// 1) /companion/manifest metric key points to "abStatusLabel" (not raw "abStatus")
	mResp, mBody := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/manifest", secret, "en", nil)
	if mResp.StatusCode != http.StatusOK {
		t.Fatalf("manifest failed: %d", mResp.StatusCode)
	}
	tabs := mBody["tabs"].([]any)
	ctrlMetrics := tabs[1].(map[string]any)["metrics"].([]any)
	foundABMetric := false
	for _, rawM := range ctrlMetrics {
		m := rawM.(map[string]any)
		if m["key"] == "abStatus" {
			t.Fatalf("companion manifest metric must use abStatusLabel instead of raw abStatus: %+v", ctrlMetrics)
		}
		if m["key"] == "abStatusLabel" {
			foundABMetric = true
		}
	}
	if !foundABMetric {
		t.Fatalf("companion manifest missing abStatusLabel metric: %+v", ctrlMetrics)
	}

	// 2) Off state across /state in EN and ZH
	_, stOffEn := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/state", secret, "en", nil)
	sOffEn := stOffEn["state"].(map[string]any)
	if sOffEn["abStatus"] != "off" || sOffEn["abStatusLabel"] != "Off" {
		t.Fatalf("unexpected EN off state: %+v", sOffEn)
	}
	_, stOffZh := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/state", secret, "zh-CN", nil)
	sOffZh := stOffZh["state"].(map[string]any)
	if sOffZh["abStatus"] != "off" || sOffZh["abStatusLabel"] != "已关闭" {
		t.Fatalf("unexpected ZH off state: %+v", sOffZh)
	}

	// 3) A-set state (4.0s): test via toggle_ab_loop action, /state, /tune, /select, and /admin/schema
	_, actAEn := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/action", secret, "en", map[string]any{
		"actionId": "toggle_ab_loop",
	})
	sAEn := actAEn["state"].(map[string]any)
	if sAEn["abStatus"] != "a-set" || sAEn["abStatusLabel"] != "A 00:04.0" {
		t.Fatalf("unexpected EN a-set action state: %+v", sAEn)
	}
	_, stAZh := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/state", secret, "zh-CN", nil)
	sAZh := stAZh["state"].(map[string]any)
	if sAZh["abStatus"] != "a-set" || sAZh["abStatusLabel"] != "已设 A 00:04.0" {
		t.Fatalf("unexpected ZH a-set state: %+v", sAZh)
	}

	// Verify /tune preserves localized abStatusLabel in both EN and ZH
	_, tuneEn := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/tune", secret, "en", map[string]any{
		"clientSeq": 1, "autoResume": true,
	})
	if tuneEn["state"].(map[string]any)["abStatusLabel"] != "A 00:04.0" {
		t.Fatalf("expected EN /tune abStatusLabel 'A 00:04.0', got %+v", tuneEn["state"])
	}
	_, tuneZh := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/tune", secret, "zh-CN", map[string]any{
		"clientSeq": 2, "autoResume": false,
	})
	if tuneZh["state"].(map[string]any)["abStatusLabel"] != "已设 A 00:04.0" {
		t.Fatalf("expected ZH /tune abStatusLabel '已设 A 00:04.0', got %+v", tuneZh["state"])
	}

	// 4) Active A-B state (4.0s -> 7.0s): set mock abLoopB = 7.0
	ipc.mu.Lock()
	ipc.abLoopA = 4.0
	ipc.abLoopB = 7.0
	ipc.abStateIdx = 2
	ipc.mu.Unlock()

	_, stActEn := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/state", secret, "en", nil)
	sActEn := stActEn["state"].(map[string]any)
	if sActEn["abStatus"] != "active" || sActEn["abStatusLabel"] != "00:04.0 → 00:07.0" {
		t.Fatalf("unexpected EN active state: %+v", sActEn)
	}
	_, stActZh := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/state", secret, "zh-CN", nil)
	sActZh := stActZh["state"].(map[string]any)
	if sActZh["abStatus"] != "active" || sActZh["abStatusLabel"] != "循环 00:04.0 → 00:07.0" {
		t.Fatalf("unexpected ZH active state: %+v", sActZh)
	}

	// Add a bookmark and check /select returns localized abStatusLabel
	_, addRes := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/action", secret, "zh-CN", map[string]any{
		"actionId": "add_bookmark",
	})
	if addRes["state"].(map[string]any)["abStatusLabel"] != "循环 00:04.0 → 00:07.0" {
		t.Fatalf("expected ZH add_bookmark abStatusLabel, got %+v", addRes["state"])
	}
	_, brRes := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/browse", secret, "en", nil)
	bmID := brRes["items"].([]any)[0].(map[string]any)["id"].(string)
	_, selEn := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/select", secret, "en", map[string]any{"id": bmID})
	if selEn["state"].(map[string]any)["abStatusLabel"] != "00:04.0 → 00:07.0" {
		t.Fatalf("expected EN /select abStatusLabel, got %+v", selEn["state"])
	}
	_, selZh := doTestJSON(t, client, http.MethodPost, srv.URL+"/ext/v1/companion/select", secret, "zh-CN", map[string]any{"id": bmID})
	if selZh["state"].(map[string]any)["abStatusLabel"] != "循环 00:04.0 → 00:07.0" {
		t.Fatalf("expected ZH /select abStatusLabel, got %+v", selZh["state"])
	}

	// 5) Zero timestamp A=0.0 must still display timestamp (not fallback)
	ipc.mu.Lock()
	ipc.abLoopA = 0.0
	ipc.abLoopB = math.NaN()
	ipc.mu.Unlock()
	_, stZeroEn := doTestJSON(t, client, http.MethodGet, srv.URL+"/ext/v1/companion/state", secret, "en", nil)
	if stZeroEn["state"].(map[string]any)["abStatusLabel"] != "A 00:00.0" {
		t.Fatalf("expected 'A 00:00.0' for A=0.0, got %+v", stZeroEn["state"])
	}

	// 6) Fallback labels when timestamp unavailable
	appNoTS := newApp(nil, filepath.Join(t.TempDir(), "cfg.json"), t.TempDir(), false)
	appNoTS.abState = "a-set"
	_, envASetEn := appNoTS.extStateEnvelopeForLocale(false)
	_, envASetZh := appNoTS.extStateEnvelopeForLocale(true)
	if envASetEn["abStatusLabel"] != "A Set" || envASetZh["abStatusLabel"] != "已设 A 点" {
		t.Fatalf("unexpected a-set fallback labels: en=%v zh=%v", envASetEn["abStatusLabel"], envASetZh["abStatusLabel"])
	}
	appNoTS.abState = "active"
	_, envActEn := appNoTS.extStateEnvelopeForLocale(false)
	_, envActZh := appNoTS.extStateEnvelopeForLocale(true)
	if envActEn["abStatusLabel"] != "Active" || envActZh["abStatusLabel"] != "循环中" {
		t.Fatalf("unexpected active fallback labels: en=%v zh=%v", envActEn["abStatusLabel"], envActZh["abStatusLabel"])
	}
}
