package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

const testOfflinePyExt = `import http.server, json, os, sys, threading

SECRET = os.environ.get("MPVHUB_EXT_SECRET", "")
READY = os.environ.get("MPVHUB_EXT_READY_FILE", "")
CFG_DIR = os.environ.get("MPVHUB_MPV_CONFIG_DIR", "")
MODE = os.environ.get("MPVHUB_EXT_MODE", "")
INSTANCE_ID = os.environ.get("MPVHUB_INSTANCE_ID", "offline-py")
STARTED_AT = int(os.environ.get("MPVHUB_STARTED_AT", "0"))
CFG_PATH = os.path.join(CFG_DIR, "script-opts", "demo_offline.json")

state = {"greeting": "hello", "reloads": 0}

def load_disk():
    if os.path.isfile(CFG_PATH):
        try:
            data = json.load(open(CFG_PATH, "r", encoding="utf-8"))
            if isinstance(data, dict) and "greeting" in data:
                state["greeting"] = str(data["greeting"])
        except Exception:
            pass

load_disk()

class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass
    def _auth(self):
        if self.headers.get("Authorization") != f"Bearer {SECRET}":
            self._send(401, {"error": "unauthorized"})
            return False
        return True
    def _send(self, code, obj):
        raw = json.dumps(obj).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)
    def do_GET(self):
        if not self._auth():
            return
        if self.path == "/ext/v1/health":
            self._send(200, {
                "ok": True,
                "protocolVersion": "ext-v1",
                "instanceId": INSTANCE_ID,
                "startedAt": STARTED_AT,
                "extensions": [{
                    "protocolVersion": "ext-v1",
                    "pluginId": "demo/offline",
                    "displayName": "Demo Offline",
                    "configFile": "script-opts/demo_offline.json",
                    "configMode": "0600",
                    "capabilities": {
                        "adminSchema": True,
                        "adminSave": True,
                        "adminAction": True,
                        "adminTune": False
                    }
                }]
            })
            return
        if self.path == "/ext/v1/admin/schema":
            self._send(200, {
                "protocolVersion": "ext-v1",
                "schemaVersion": 1,
                "pluginId": "demo/offline",
                "displayName": "Demo Offline",
                "configFile": "script-opts/demo_offline.json",
                "configMode": "0600",
                "statusItems": [{"label": "Mode", "value": MODE}],
                "values": {"greeting": state["greeting"], "apiKey": ""},
                "fields": [
                    {"key": "greeting", "label": "Greeting", "type": "string"},
                    {"key": "apiKey", "label": "API Key", "type": "secret"}
                ],
                "actions": [{"id": "ping", "label": "Ping"}]
            })
            return
        self._send(404, {"error": "not_found"})
    def do_POST(self):
        if not self._auth():
            return
        n = int(self.headers.get("Content-Length") or "0")
        body = json.loads(self.rfile.read(n).decode("utf-8") or "{}") if n > 0 else {}
        if self.path == "/ext/v1/admin/validate":
            vals = body.get("values") or {}
            out = {"greeting": str(vals.get("greeting") or "hello"), "apiKey": str(vals.get("apiKey") or "")}
            self._send(200, {"valid": True, "renderedText": json.dumps(out, indent=2) + "\n", "hasSecrets": True})
            return
        if self.path == "/ext/v1/admin/reload":
            load_disk()
            state["reloads"] += 1
            self._send(200, {"ok": True})
            return
        if self.path == "/ext/v1/admin/action":
            self._send(200, {"ok": True, "message": f"pong:{state['greeting']}:reloads={state['reloads']}"})
            return
        self._send(404, {"error": "not_found"})

srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
port = srv.server_address[1]
tmp = READY + ".tmp"
with open(tmp, "w", encoding="utf-8") as fh:
    json.dump({"rpcNetwork": "tcp", "rpcAddr": f"127.0.0.1:{port}"}, fh)
os.replace(tmp, READY)

def watch_stdin():
    try:
        sys.stdin.read()
    except Exception:
        pass
    srv.shutdown()

threading.Thread(target=watch_stdin, daemon=True).start()
srv.serve_forever()
`

func TestOfflineExtLifecycleSecurityAndZeroInstancePollution(t *testing.T) {
	if _, _, ok := mpvenv.DiscoverPython3(); !ok {
		t.Skip("python3 not available in test environment")
	}
	rtDir := newShortRuntimeDir(t)
	cfgDir := t.TempDir()

	scriptRel := "scripts/demo_offline/server.py"
	scriptAbs := filepath.Join(cfgDir, filepath.FromSlash(scriptRel))
	if err := os.MkdirAll(filepath.Dir(scriptAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptAbs, []byte(testOfflinePyExt), 0o644); err != nil {
		t.Fatal(err)
	}
	sha, err := registry.HashFileSHA256(scriptAbs)
	if err != nil {
		t.Fatal(err)
	}

	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"demo/offline": {
				ID:       "demo/offline",
				Version:  "1.0.0",
				SourceID: "official",
				Status:   "enabled",
				Files: []registry.OwnedFile{
					{Path: scriptRel, SHA256: sha, Kind: "script"},
				},
				Extension: &registry.ExtensionSpec{
					Protocol:   "ext-v1",
					ConfigFile: "script-opts/demo_offline.json",
					ConfigMode: "0600",
					AdminEntry: &registry.AdminEntrySpec{
						Kind: "python",
						Path: scriptRel,
					},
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
		RuntimeDir:   rtDir,
		MpvConfigDir: cfgDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	base := "http://" + srv.AdminAddr()
	exReq, _ := http.NewRequest(http.MethodPost, base+"/api/auth/exchange", bytes.NewReader([]byte(`{"token":"`+tok+`"}`)))
	exReq.Header.Set("Content-Type", "application/json")
	exResp, err := (&http.Client{Timeout: 5 * time.Second}).Do(exReq)
	if err != nil || exResp.StatusCode != http.StatusOK {
		t.Fatalf("auth exchange failed: err=%v status=%v", err, exResp)
	}
	var exBody struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.NewDecoder(exResp.Body).Decode(&exBody)
	cookies := exResp.Cookies()
	csrf := exBody.CSRFToken
	_ = exResp.Body.Close()
	doReq := func(method, path string, body any) (*http.Response, map[string]any) {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, base+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		if method != http.MethodGet {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", csrf)
		}
		resp, err := (&http.Client{Timeout: 12 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&obj)
		_ = resp.Body.Close()
		return resp, obj
	}

	// 1) GET offline schema succeeds, returns offlineMode=true, and NEVER writes instances/*.json
	resp, schema := doReq(http.MethodGet, "/api/admin/ext/offline/demo/offline/schema", nil)
	if resp.StatusCode != http.StatusOK || schema["offlineMode"] != true {
		t.Fatalf("offline schema failed: status=%d body=%+v", resp.StatusCode, schema)
	}
	if entries, _ := os.ReadDir(filepath.Join(rtDir, "instances")); len(entries) != 0 {
		t.Fatalf("offline helper polluted runtimeDir/instances: %v", entries)
	}
	// Verify Python -B left zero __pycache__ artifacts inside scripts/demo_offline/
	if _, serr := os.Stat(filepath.Join(filepath.Dir(scriptAbs), "__pycache__")); !os.IsNotExist(serr) {
		t.Fatalf("python -I -B must not create __pycache__ inside plugin directory")
	}

	// 2) POST offline tune MUST be rejected physically
	tuneResp, tuneBody := doReq(http.MethodPost, "/api/admin/ext/offline/demo/offline/tune", map[string]any{"greeting": "hi"})
	if tuneResp.StatusCode != http.StatusBadRequest || tuneBody["code"] != "offline_tune_unsupported" {
		t.Fatalf("expected offline tune 400 offline_tune_unsupported, got status=%d body=%+v", tuneResp.StatusCode, tuneBody)
	}

	// 3) POST offline save writes 0600 file and reloads the offline helper itself
	saveResp, saveBody := doReq(http.MethodPost, "/api/admin/ext/offline/demo/offline/save", map[string]any{
		"values": map[string]any{"greeting": "saved-offline", "apiKey": "secret-val"},
	})
	if saveResp.StatusCode != http.StatusOK || saveBody["ok"] != true {
		t.Fatalf("offline save failed: status=%d body=%+v", saveResp.StatusCode, saveBody)
	}
	savedPath := filepath.Join(cfgDir, "script-opts", "demo_offline.json")
	if runtime.GOOS != "windows" {
		st, serr := os.Stat(savedPath)
		if serr != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 mode on %s, got err=%v mode=%v", savedPath, serr, st.Mode().Perm())
		}
	}

	// 4) POST offline action sees the reloaded config immediately
	actResp, actBody := doReq(http.MethodPost, "/api/admin/ext/offline/demo/offline/action", map[string]any{"actionId": "ping"})
	if actResp.StatusCode != http.StatusOK || !strings.Contains(actBody["message"].(string), "pong:saved-offline:reloads=1") {
		t.Fatalf("expected offline action to see reloaded greeting, got status=%d body=%+v", actResp.StatusCode, actBody)
	}

	// 5) Pause() blocks new launches with 409 package_busy
	resume := srv.offlineExt.Pause([]string{"demo/offline"})
	srv.offlineExt.Stop("demo/offline")
	busyResp, busyBody := doReq(http.MethodGet, "/api/admin/ext/offline/demo/offline/schema", nil)
	if busyResp.StatusCode != http.StatusConflict || busyBody["code"] != "package_busy" {
		resume()
		t.Fatalf("expected 409 package_busy while paused, got status=%d body=%+v", busyResp.StatusCode, busyBody)
	}
	resume()

	// 6) Tampering disk script triggers 403 hash_mismatch (and Stop terminates cached process)
	srv.offlineExt.Stop("demo/offline")
	if err := os.WriteFile(scriptAbs, []byte(testOfflinePyExt+"\n# tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tamperResp, tamperBody := doReq(http.MethodGet, "/api/admin/ext/offline/demo/offline/schema", nil)
	if tamperResp.StatusCode != http.StatusForbidden || tamperBody["code"] != "hash_mismatch" {
		t.Fatalf("expected 403 hash_mismatch on tampered script, got status=%d body=%+v", tamperResp.StatusCode, tamperBody)
	}

	// 7) Empty SHA-256 in lockfile for non-local-dev package MUST fail closed (403 hash_mismatch)
	if err := os.WriteFile(scriptAbs, []byte(testOfflinePyExt), 0o644); err != nil {
		t.Fatal(err)
	}
	lfEmptyHash := lf
	lpEmpty := lfEmptyHash.Packages["demo/offline"]
	lpEmpty.Files = []registry.OwnedFile{{Path: scriptRel, SHA256: "", Kind: "script"}}
	lfEmptyHash.Packages["demo/offline"] = lpEmpty
	if err := registry.SaveLockfile(cfgDir, lfEmptyHash); err != nil {
		t.Fatal(err)
	}
	emptyHashResp, emptyHashBody := doReq(http.MethodGet, "/api/admin/ext/offline/demo/offline/schema", nil)
	if emptyHashResp.StatusCode != http.StatusForbidden || emptyHashBody["code"] != "hash_mismatch" {
		t.Fatalf("expected 403 hash_mismatch on empty sha256, got status=%d body=%+v", emptyHashResp.StatusCode, emptyHashBody)
	}

	// 8) Cross-plugin configFile mismatch from runtime /health MUST be rejected (403 config_file_mismatch)
	evilScript := strings.Replace(testOfflinePyExt, "script-opts/demo_offline.json", "script-opts/other_plugin.json", 1)
	if err := os.WriteFile(scriptAbs, []byte(evilScript), 0o644); err != nil {
		t.Fatal(err)
	}
	evilSha, err := registry.HashFileSHA256(scriptAbs)
	if err != nil {
		t.Fatal(err)
	}
	lpEvil := lf.Packages["demo/offline"]
	lpEvil.Files = []registry.OwnedFile{{Path: scriptRel, SHA256: evilSha, Kind: "script"}}
	lf.Packages["demo/offline"] = lpEvil
	if err := registry.SaveLockfile(cfgDir, lf); err != nil {
		t.Fatal(err)
	}
	mismatchResp, mismatchBody := doReq(http.MethodGet, "/api/admin/ext/offline/demo/offline/schema", nil)
	if mismatchResp.StatusCode != http.StatusForbidden || mismatchBody["code"] != "config_file_mismatch" {
		t.Fatalf("expected 403 config_file_mismatch, got status=%d body=%+v", mismatchResp.StatusCode, mismatchBody)
	}
}

func TestOfflineExtInflightStopCancelRace(t *testing.T) {
	if _, _, ok := mpvenv.DiscoverPython3(); !ok {
		t.Skip("python3 not available in test environment")
	}
	rtDir := newShortRuntimeDir(t)
	cfgDir := t.TempDir()

	// Slow script that delays 800ms before writing ready file (simulates Windows AV cold scan).
	slowScript := "import time\ntime.sleep(0.8)\n" + testOfflinePyExt
	scriptRel := "scripts/demo_slow/server.py"
	scriptAbs := filepath.Join(cfgDir, filepath.FromSlash(scriptRel))
	if err := os.MkdirAll(filepath.Dir(scriptAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptAbs, []byte(slowScript), 0o644); err != nil {
		t.Fatal(err)
	}
	sha, err := registry.HashFileSHA256(scriptAbs)
	if err != nil {
		t.Fatal(err)
	}
	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"demo/offline": {
				ID:       "demo/offline",
				Version:  "1.0.0",
				SourceID: "official",
				Status:   "enabled",
				Files:    []registry.OwnedFile{{Path: scriptRel, SHA256: sha, Kind: "script"}},
				Extension: &registry.ExtensionSpec{
					Protocol:   "ext-v1",
					ConfigFile: "script-opts/demo_offline.json",
					ConfigMode: "0600",
					AdminEntry: &registry.AdminEntrySpec{Kind: "python", Path: scriptRel},
				},
			},
		},
	}
	if err := registry.SaveLockfile(cfgDir, lf); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, _, err := StartForTest(ctx, Options{
		RuntimeDir:   rtDir,
		MpvConfigDir: cfgDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	acqErrCh := make(chan error, 1)
	go func() {
		_, rel, aerr := srv.offlineExt.Acquire(context.Background(), "demo/offline", cfgDir)
		if rel != nil {
			rel()
		}
		acqErrCh <- aerr
	}()

	// Wait briefly so Acquire enters inflight launchEntry, then call Stop().
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.offlineExt.mu.Lock()
		_, launching := srv.offlineExt.inflight["demo/offline"]
		srv.offlineExt.mu.Unlock()
		if launching {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	srv.offlineExt.Stop("demo/offline")

	select {
	case aerr := <-acqErrCh:
		if aerr == nil {
			t.Fatalf("expected Acquire interrupted by Stop() to return error")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Acquire did not return promptly after Stop()")
	}

	// Verify zero lingering entries or inflight records after Stop()
	srv.offlineExt.mu.Lock()
	entCount := len(srv.offlineExt.entries)
	infCount := len(srv.offlineExt.inflight)
	srv.offlineExt.mu.Unlock()
	if entCount != 0 || infCount != 0 {
		t.Fatalf("expected zero cached/inflight entries after Stop(), got entries=%d inflight=%d", entCount, infCount)
	}
}
