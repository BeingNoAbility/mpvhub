package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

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
	binPath := filepath.Join(t.TempDir(), "mpvhub-bookmarks-test")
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
			var stderr bytes.Buffer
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
