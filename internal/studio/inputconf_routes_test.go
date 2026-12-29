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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/inputconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

type fakeMpvIPCServer struct {
	sockPath string
	logPath  string
	mu       sync.Mutex
	cmds     [][]any
}

func (f *fakeMpvIPCServer) commands(t *testing.T) [][]any {
	t.Helper()
	if runtime.GOOS == "windows" {
		raw, _ := os.ReadFile(f.logPath)
		var out [][]any
		for _, ln := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var req struct {
				Command []any `json:"command"`
			}
			if json.Unmarshal([]byte(strings.TrimSpace(ln)), &req) == nil && len(req.Command) > 0 {
				out = append(out, req.Command)
			}
		}
		return out
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]any(nil), f.cmds...)
}

func (f *fakeMpvIPCServer) clearCommands() {
	if runtime.GOOS == "windows" {
		_ = os.WriteFile(f.logPath, nil, 0o600)
		return
	}
	f.mu.Lock()
	f.cmds = nil
	f.mu.Unlock()
}

func (f *fakeMpvIPCServer) hasCmd(t *testing.T, args ...string) bool {
	t.Helper()
	for _, cmd := range f.commands(t) {
		if len(cmd) < len(args) {
			continue
		}
		ok := true
		for i, want := range args {
			if got, _ := cmd[i].(string); got != want {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func (f *fakeMpvIPCServer) hasExactCmd(t *testing.T, args ...string) bool {
	t.Helper()
	for _, cmd := range f.commands(t) {
		if len(cmd) != len(args) {
			continue
		}
		ok := true
		for i, want := range args {
			if got, _ := cmd[i].(string); got != want {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func startFakeMpvIPC(t *testing.T, tag, inputConfVal string, bindings []LiveBindingEntry) *fakeMpvIPCServer {
	t.Helper()
	return startFakeMpvIPCWithMode(t, tag, inputConfVal, bindings, false)
}

func startFakeMpvIPCWithMode(t *testing.T, tag, inputConfVal string, bindings []LiveBindingEntry, rejectThreeArgKeybind bool) *fakeMpvIPCServer {
	t.Helper()
	bindJSON, _ := json.Marshal(bindings)
	if runtime.GOOS == "windows" {
		return startFakeMpvIPCWindows(t, tag, inputConfVal, string(bindJSON), rejectThreeArgKeybind)
	}
	sockPath := filepath.Join(newShortRuntimeDir(t), tag+".sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix %s: %v", sockPath, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	srv := &fakeMpvIPCServer{sockPath: sockPath}
	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				for sc := bufio.NewScanner(c); sc.Scan(); {
					var req struct {
						Command   []any `json:"command"`
						RequestID int64 `json:"request_id"`
					}
					if json.Unmarshal(sc.Bytes(), &req) != nil || len(req.Command) == 0 {
						continue
					}
					srv.mu.Lock()
					srv.cmds = append(srv.cmds, req.Command)
					srv.mu.Unlock()
					resp := map[string]any{"request_id": req.RequestID, "error": "success"}
					if op, _ := req.Command[0].(string); op == "get_property" && len(req.Command) >= 2 {
						switch p, _ := req.Command[1].(string); p {
						case "input-conf":
							resp["data"] = inputConfVal
						case "input-bindings":
							resp["data"] = json.RawMessage(bindJSON)
						default:
							resp["error"] = "property unavailable"
						}
					} else if op == "expand-path" && len(req.Command) >= 2 {
						resp["data"] = req.Command[1]
					} else if op == "keybind" && rejectThreeArgKeybind && len(req.Command) > 3 {
						resp["error"] = "invalid parameter"
					}
					raw, _ := json.Marshal(resp)
					_, _ = c.Write(append(raw, '\n'))
				}
			}(conn)
		}
	}()
	return srv
}

func startFakeMpvIPCWindows(t *testing.T, tag, inputConfVal, bindJSON string, rejectThreeArgKeybind bool) *fakeMpvIPCServer {
	t.Helper()
	td := t.TempDir()
	pipeName := fmt.Sprintf("mpvhub-ic-%s-%d-%d", tag, os.Getpid(), time.Now().UnixNano())
	logPath, cfgPath, scriptPath := filepath.Join(td, "cmds.jsonl"), filepath.Join(td, "cfg.json"), filepath.Join(td, "ipc.ps1")
	cfgBytes, _ := json.Marshal(map[string]any{"pipeName": pipeName, "logPath": logPath, "inputConf": inputConfVal, "bindings": bindJSON, "rejectThreeArgKeybind": rejectThreeArgKeybind})
	_ = os.WriteFile(cfgPath, cfgBytes, 0o600)
	psCode := `$ErrorActionPreference = 'SilentlyContinue'
$cfg = Get-Content -Raw -Encoding UTF8 -Path $args[0] | ConvertFrom-Json; $bindingsObj = $cfg.bindings | ConvertFrom-Json
$utf8 = New-Object System.Text.UTF8Encoding($false); $nl = [char]10; $ready = $false
while ($true) {
  $p = New-Object System.IO.Pipes.NamedPipeServerStream([string]$cfg.pipeName, [System.IO.Pipes.PipeDirection]::InOut, 4, [System.IO.Pipes.PipeTransmissionMode]::Byte, [System.IO.Pipes.PipeOptions]::Asynchronous)
  if (-not $ready) { $ready = $true; [Console]::Out.WriteLine('READY'); [Console]::Out.Flush() }
  $p.WaitForConnection()
  $sr = New-Object System.IO.StreamReader($p, $utf8, $false, 4096, $true); $sw = New-Object System.IO.StreamWriter($p, $utf8, 4096, $true); $sw.NewLine = [string]$nl
  while ($p.IsConnected) {
    $line = $sr.ReadLine(); if ($null -eq $line) { break }; if ($line.Trim() -eq '') { continue }
    [System.IO.File]::AppendAllText([string]$cfg.logPath, $line + $nl, $utf8)
    $req = $line | ConvertFrom-Json; $resp = [ordered]@{ request_id = [int64]$req.request_id; error = 'success' }
    if ([string]$req.command[0] -eq 'get_property') {
      if ([string]$req.command[1] -eq 'input-conf') { $resp['data'] = [string]$cfg.inputConf }
      elseif ([string]$req.command[1] -eq 'input-bindings') { $resp['data'] = @($bindingsObj) }
      else { $resp['error'] = 'property unavailable' }
    } elseif ([string]$req.command[0] -eq 'expand-path') { $resp['data'] = [string]$req.command[1] }
    elseif ([string]$req.command[0] -eq 'keybind' -and $cfg.rejectThreeArgKeybind -and $req.command.Count -gt 3) { $resp['error'] = 'invalid parameter' }
    $sw.WriteLine(($resp | ConvertTo-Json -Compress -Depth 6)); $sw.Flush()
  }
  $p.Dispose()
}`
	_ = os.WriteFile(scriptPath, []byte(psCode), 0o600)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath, cfgPath)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})
	readyCh := make(chan error, 1)
	go func() {
		if sc := bufio.NewScanner(stdout); sc.Scan() && sc.Text() == "READY" {
			readyCh <- nil
		} else {
			readyCh <- io.ErrUnexpectedEOF
		}
	}()
	select {
	case rerr := <-readyCh:
		if rerr != nil {
			t.Fatalf("fake Windows IPC server failed: %v", rerr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for fake Windows IPC server")
	}
	return &fakeMpvIPCServer{sockPath: `\\.\pipe\` + pipeName, logPath: logPath}
}

func newInputConfTestServer(t *testing.T, cfgDir, rtDir, mpvBin string) (string, *http.Client, string) {
	t.Helper()
	td := t.TempDir()
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(td, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(td, "cache"))
	if rtDir == "" {
		rtDir = newShortRuntimeDir(t)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, tok, err := StartForTest(ctx, Options{RuntimeDir: rtDir, MpvConfigDir: cfgDir, MpvBin: mpvBin, NoBrowser: true, NoIdleExit: true})
	if err != nil {
		t.Fatalf("StartForTest: %v", err)
	}
	t.Cleanup(srv.Close)
	base := "http://" + srv.AdminAddr()
	client, csrf := exchangeTestSession(t, base, tok)
	return base, client, csrf
}

func doStudioJSON(t *testing.T, client *http.Client, method, url, csrf string, body any) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func TestInputConfAuthCSRFAndFourSourceConflicts(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "mpv")
	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "scripts", "mpvhub.lua"), []byte("-- bridge\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "opt_plug.conf"), []byte("toggle_key=v\n"), 0o644)

	initInput := "f show-text before-anchor\n" + inputconf.ManagedAnchorBegin + "\n# --- Plugin: dev/hold-plug ---\nf script-binding hold_speed/hold # Hold 2x\nCtrl+, script-binding hold_speed/menu\n" + inputconf.ManagedAnchorEnd + "\nCtrl+, show-text user-wins-after-anchor\n"
	_ = os.WriteFile(filepath.Join(cfgDir, "input.conf"), []byte(initInput), 0o644)

	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"dev/hold-plug": {
				ID: "dev/hold-plug", Version: "1.0.0", Status: "enabled",
				InputBindings: []mpvconf.InputBinding{
					{Key: "f", Command: "script-binding hold_speed/hold", Comment: "Hold 2x", Mode: "hold"},
					{Key: "Ctrl+,", Command: "script-binding hold_speed/menu", Comment: "Menu"},
				},
			},
			"dev/opt-plug": {
				ID: "dev/opt-plug", Version: "1.0.0", Status: "enabled", ScriptOptsName: "opt_plug",
				OptionsSchema: []registry.OptionSchemaField{{Key: "toggle_key", Label: "Toggle", Type: "keybinding", Default: "g"}},
			},
		},
	}
	if err := registry.SaveLockfile(cfgDir, lf); err != nil {
		t.Fatal(err)
	}
	base, client, csrf := newInputConfTestServer(t, cfgDir, "", "")

	// Auth & CSRF gates
	unauth := &http.Client{Timeout: 3 * time.Second}
	if code, _ := doStudioJSON(t, unauth, http.MethodGet, base+"/api/admin/inputconf", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth GET /api/admin/inputconf, got %d", code)
	}
	if code, _ := doStudioJSON(t, unauth, http.MethodGet, base+"/api/admin/inputconf/live?windowId=mpv-1", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth GET /api/admin/inputconf/live, got %d", code)
	}
	for _, ep := range []string{"/api/admin/inputconf/stage", "/api/admin/inputconf/commit", "/api/admin/inputconf/rollback"} {
		if code, _ := doStudioJSON(t, client, http.MethodPost, base+ep, "", map[string]any{}); code != http.StatusForbidden {
			t.Fatalf("expected 403 missing CSRF on %s, got %d", ep, code)
		}
	}

	// GET /api/admin/inputconf 4-source aggregation, bridge default, pluginTargets mode="hold"
	code, raw := doStudioJSON(t, client, http.MethodGet, base+"/api/admin/inputconf", "", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/admin/inputconf status=%d body=%s", code, raw)
	}
	var state struct {
		FileRevision      mpvconf.FileRevision      `json:"fileRevision"`
		UserBindings      []inputconf.Line          `json:"userBindings"`
		ManagedBindings   []ManagedBindingItem      `json:"managedBindings"`
		ScriptOptBindings []ManagedBindingItem      `json:"scriptOptBindings"`
		HostBridgeBinding HostBridgeBinding         `json:"hostBridgeBinding"`
		Conflicts         []inputconf.ConflictItem  `json:"conflicts"`
		Catalog           []inputconf.CatalogAction `json:"catalog"`
		PluginTargets     []PluginBindingTarget     `json:"pluginTargets"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if !state.FileRevision.Exists || len(state.UserBindings) != 2 || len(state.ManagedBindings) != 2 || len(state.ScriptOptBindings) != 1 || len(state.Catalog) == 0 {
		t.Fatalf("unexpected state counts: user=%d managed=%d scriptOpt=%d cat=%d", len(state.UserBindings), len(state.ManagedBindings), len(state.ScriptOptBindings), len(state.Catalog))
	}
	if !state.HostBridgeBinding.Installed || state.HostBridgeBinding.OpenKey != "Ctrl+," {
		t.Fatalf("expected installed hostBridgeBinding with default Ctrl+,, got %+v", state.HostBridgeBinding)
	}
	var sawHold, sawBridge, sawStats bool
	for _, tg := range state.PluginTargets {
		sawHold = sawHold || (tg.Command == "script-binding hold_speed/hold" && tg.Mode == "hold")
		sawBridge = sawBridge || tg.Command == "script-message mpvhub-open"
		sawStats = sawStats || tg.Command == "script-binding stats/display-stats"
	}
	if !sawHold || !sawBridge || !sawStats {
		t.Fatalf("pluginTargets missing entries: hold=%v bridge=%v stats=%v", sawHold, sawBridge, sawStats)
	}

	byKey := make(map[string]inputconf.ConflictItem, len(state.Conflicts))
	for _, c := range state.Conflicts {
		byKey[c.NormKey] = c
	}
	if cf := byKey["f"]; cf.Winner.Source != "plugin-managed" || cf.Winner.LineNo != 4 || len(cf.Sources) != 3 {
		t.Fatalf("unexpected conflict for 'f': %+v", cf)
	}
	if cc := byKey["ctrl+,"]; cc.Winner.Source != "user-input-conf" || cc.Winner.LineNo != 7 || len(cc.Sources) != 3 {
		t.Fatalf("unexpected conflict for 'ctrl+,': %+v", cc)
	}
	if cv := byKey["v"]; cv.Winner.Source != "plugin-script-opt" || len(cv.Sources) != 2 {
		t.Fatalf("unexpected conflict for 'v': %+v", cv)
	}

	// Anchor protection (400 managed_anchor_protected) on BOTH /stage and /commit
	anchorEdit := map[string]any{"edits": []inputconf.BindingEdit{{Op: "upsert", LineNo: 4, Key: "g", Command: "cycle pause"}}}
	for _, ep := range []string{"/api/admin/inputconf/stage", "/api/admin/inputconf/commit"} {
		if sc, body := doStudioJSON(t, client, http.MethodPost, base+ep, csrf, anchorEdit); sc != http.StatusBadRequest || !strings.Contains(string(body), "managed_anchor_protected") {
			t.Fatalf("%s anchor edit: expected 400 managed_anchor_protected, got %d (%s)", ep, sc, body)
		}
	}
}

func TestInputConfCASDryRunHighRiskAndFilteredRollback(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "mpv")
	_ = os.MkdirAll(cfgDir, 0o755)
	initText := "SPACE cycle pause\n" + inputconf.ManagedAnchorBegin + "\nk script-binding foo\n" + inputconf.ManagedAnchorEnd + "\n"
	inputPath := filepath.Join(cfgDir, "input.conf")
	_ = os.WriteFile(inputPath, []byte(initText), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "mpv.conf"), []byte("volume=80\n"), 0o644)
	mpvOnlySnap, err := mpvconf.CreateSnapshot(cfgDir, "", "mpvconf-only", []string{"mpv.conf"})
	if err != nil {
		t.Fatal(err)
	}

	dummyName := "mpv"
	if runtime.GOOS == "windows" {
		dummyName = "mpv.exe"
	}
	dummyBin := filepath.Join(t.TempDir(), dummyName)
	_ = os.WriteFile(dummyBin, []byte("stub"), 0o755)
	origDryRun := dryRunInputConfDiffFn
	dryRunInputConfDiffFn = func(_ context.Context, _, _, nextContent string) (mpvenv.DryRunResult, error) {
		if strings.Contains(nextContent, "BAD_DRYRUN_CMD") {
			return mpvenv.DryRunResult{OK: false, Issues: []mpvenv.DryRunIssue{{Severity: "error", File: "input.conf", Line: 5, Message: "Command 'BAD_DRYRUN_CMD' not found."}}}, nil
		}
		return mpvenv.DryRunResult{OK: true}, nil
	}
	t.Cleanup(func() { dryRunInputConfDiffFn = origDryRun })

	base, client, csrf := newInputConfTestServer(t, cfgDir, "", dummyBin)

	// Unrelated mpv.conf snapshot excluded from GET snapshots and rejected with 400 on rollback
	code, raw := doStudioJSON(t, client, http.MethodGet, base+"/api/admin/inputconf", "", nil)
	if code != http.StatusOK {
		t.Fatalf("GET inputconf: %d %s", code, raw)
	}
	var initState struct {
		FileRevision mpvconf.FileRevision   `json:"fileRevision"`
		Snapshots    []mpvconf.SnapshotMeta `json:"snapshots"`
	}
	_ = json.Unmarshal(raw, &initState)
	if len(initState.Snapshots) != 0 {
		t.Fatalf("expected mpv.conf-only snapshot filtered out, got %+v", initState.Snapshots)
	}
	if sc, body := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/rollback", csrf, map[string]string{"snapshotId": mpvOnlySnap.ID}); sc != http.StatusBadRequest || !strings.Contains(string(body), "snapshot_missing_input_conf") {
		t.Fatalf("expected 400 rejecting unrelated snapshot, got %d (%s)", sc, body)
	}

	// CAS 409 conflict with DiskDiffFromExpected
	staleRev := initState.FileRevision
	staleRev.SHA256 = strings.Repeat("0", 64)
	code, raw = doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/commit", csrf, map[string]any{
		"edits":            []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F7", Command: "show-text hi"}},
		"expectedRevision": staleRev,
	})
	var casResp struct {
		ConflictFile         string               `json:"conflictFile"`
		ActualRevision       mpvconf.FileRevision `json:"actualRevision"`
		DiskDiffFromExpected string               `json:"diskDiffFromExpected"`
	}
	_ = json.Unmarshal(raw, &casResp)
	if code != http.StatusConflict || casResp.ConflictFile != "input.conf" || casResp.ActualRevision.SHA256 != initState.FileRevision.SHA256 || casResp.DiskDiffFromExpected == "" {
		t.Fatalf("unexpected 409 CAS response (%d): %+v", code, casResp)
	}

	// 422 dry_run_failed
	if sc, body := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/commit", csrf, map[string]any{
		"edits":            []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F6", Command: "BAD_DRYRUN_CMD"}},
		"expectedRevision": initState.FileRevision,
	}); sc != http.StatusUnprocessableEntity || !strings.Contains(string(body), "dry_run_failed") {
		t.Fatalf("expected 422 dry_run_failed, got %d (%s)", sc, body)
	}

	// 422 high_risk_confirmation_required -> allowed with acknowledgeHighRisk: true
	hrEdits := []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F9", Command: `run "/bin/echo" "hi"`}}
	code, raw = doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/stage", csrf, map[string]any{"edits": hrEdits})
	var stageResp struct {
		HighRiskChanges     []inputconf.HighRiskChange `json:"highRiskChanges"`
		LiveApplicableCount int                        `json:"liveApplicableCount"`
		RestartRequired     bool                       `json:"restartRequired"`
	}
	_ = json.Unmarshal(raw, &stageResp)
	if code != http.StatusOK || len(stageResp.HighRiskChanges) != 1 || stageResp.LiveApplicableCount != 0 || !stageResp.RestartRequired {
		t.Fatalf("unexpected high-risk stage (%d): %+v", code, stageResp)
	}
	if sc, body := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/commit", csrf, map[string]any{
		"edits": hrEdits, "expectedRevision": initState.FileRevision,
	}); sc != http.StatusUnprocessableEntity || !strings.Contains(string(body), "high_risk_confirmation_required") {
		t.Fatalf("expected 422 high_risk_confirmation_required, got %d (%s)", sc, body)
	}
	code, raw = doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/commit", csrf, map[string]any{
		"edits": hrEdits, "expectedRevision": initState.FileRevision, "acknowledgeHighRisk": true,
	})
	var commitResp struct {
		Snapshot        mpvconf.SnapshotMeta `json:"snapshot"`
		RestartRequired bool                 `json:"restartRequired"`
	}
	_ = json.Unmarshal(raw, &commitResp)
	if code != http.StatusOK || commitResp.Snapshot.ID == "" || !commitResp.RestartRequired {
		t.Fatalf("high-risk acknowledged commit failed (%d): %s", code, raw)
	}
	if diskAfter, _ := os.ReadFile(inputPath); !strings.Contains(string(diskAfter), `F9 run "/bin/echo" "hi"`) {
		t.Fatalf("high-risk binding missing on disk:\n%s", diskAfter)
	}

	// Rollback restores original input.conf; edge error statuses + delete restartRequired
	if sc, body := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/rollback", csrf, map[string]string{"snapshotId": commitResp.Snapshot.ID}); sc != http.StatusOK {
		t.Fatalf("rollback failed: %d %s", sc, body)
	}
	if diskRestored, _ := os.ReadFile(inputPath); string(diskRestored) != initText {
		t.Fatalf("rollback mismatch:\ngot:\n%s\nwant:\n%s", diskRestored, initText)
	}
	if sc, _ := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/rollback", csrf, map[string]string{"snapshotId": "no-such-snap"}); sc != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown snapshotId, got %d", sc)
	}
	if sc, _ := doStudioJSON(t, client, http.MethodGet, base+"/api/admin/inputconf/live", "", nil); sc != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing windowId, got %d", sc)
	}
	if sc, _ := doStudioJSON(t, client, http.MethodGet, base+"/api/admin/inputconf/live?windowId=mpv-999999", "", nil); sc != http.StatusNotFound {
		t.Fatalf("expected 404 on offline windowId, got %d", sc)
	}
	if sc, delRaw := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/commit", csrf, map[string]any{
		"edits": []inputconf.BindingEdit{{Op: "delete", LineNo: 1}},
	}); sc != http.StatusOK || !strings.Contains(string(delRaw), `"binding_deleted"`) {
		t.Fatalf("delete commit unexpected: %d %s", sc, delRaw)
	}
}

func TestInputConfLiveHelpersAndBridgeKeyModes(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "mpv")
	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)

	if isCustomInputConf(context.Background(), nil, "", cfgDir) || isCustomInputConf(context.Background(), nil, filepath.Join(cfgDir, "input.conf"), cfgDir) {
		t.Fatal("default or matching env.ConfigDir/input.conf must not be flagged custom")
	}
	if !isCustomInputConf(context.Background(), nil, filepath.Join(t.TempDir(), "other.conf"), cfgDir) {
		t.Fatal("external input-conf path MUST be flagged custom")
	}
	filtered := filterSafeLiveBinds([]inputconf.SafeLiveBind{
		{Key: "F1", Command: ""},
		{Key: "F2", Command: "run /bin/sh"},
		{Key: "F3", Command: "load-input-conf /tmp/x"},
		{Key: "F4", Command: "define-section foo bar"},
		{Key: "bad key", Command: "cycle pause"},
		{Key: "F5", Command: "cycle pause", Comment: "Toggle"},
	})
	if len(filtered) != 1 || filtered[0].Key != "F5" {
		t.Fatalf("expected only F5 safe bind, got %+v", filtered)
	}
	if b := resolveHostBridgeBinding(cfgDir); b.Installed || b.OpenKey != "" {
		t.Fatalf("expected uninstalled bridge, got %+v", b)
	}
	_ = os.WriteFile(filepath.Join(cfgDir, "scripts", "mpvhub.lua"), []byte("-- bridge\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "mpvhub.conf"), []byte("open_key=Alt+m\n"), 0o644)
	if b := resolveHostBridgeBinding(cfgDir); !b.Installed || b.OpenKey != "Alt+m" {
		t.Fatalf("expected custom open_key Alt+m, got %+v", b)
	}
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "mpvhub.conf"), []byte("open_key=\n"), 0o644)
	if b := resolveHostBridgeBinding(cfgDir); !b.Installed || b.OpenKey != "" {
		t.Fatalf("expected disabled empty open_key, got %+v", b)
	}
}

func TestInputConfLiveInspectorBroadcastGuardAndStoreKeybindingsSync(t *testing.T) {
	cfgDir, rtDir := filepath.Join(t.TempDir(), "mpv"), newShortRuntimeDir(t)
	_ = os.MkdirAll(cfgDir, 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "input.conf"), []byte("SPACE cycle pause\n"), 0o644)
	lf := registry.Lockfile{Version: 1, Packages: map[string]registry.LockedPackage{
		"dev/plug": {ID: "dev/plug", Version: "1.0.0", Status: "enabled", InputBindings: []mpvconf.InputBinding{{Key: "Alt+1", Command: "script-binding plug/act", Comment: "Plug Action"}}},
	}}
	if err := registry.SaveLockfile(cfgDir, lf); err != nil {
		t.Fatal(err)
	}

	customConfPath := filepath.Join(t.TempDir(), "custom-input.conf")
	sampleBindings := []LiveBindingEntry{{Key: "SPACE", Cmd: "cycle pause", Section: "default", Priority: 13}}
	ipcDefault, ipcCustom := startFakeMpvIPC(t, "def", "", sampleBindings), startFakeMpvIPC(t, "cust", customConfPath, sampleBindings)

	pid := os.Getpid()
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{InstanceID: "mpv-default", Role: "mpv", PID: pid, MpvPID: pid, MpvSocket: ipcDefault.sockPath, MpvConfigDir: cfgDir, MediaTitle: "Default Window"}); err != nil {
		t.Fatal(err)
	}
	helperCmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 30")
	if runtime.GOOS != "windows" {
		helperCmd = exec.Command("sleep", "30")
	}
	if err := helperCmd.Start(); err != nil {
		t.Fatalf("start dummy pid process: %v", err)
	}
	t.Cleanup(func() {
		if helperCmd.Process != nil {
			_ = helperCmd.Process.Kill()
		}
		_ = helperCmd.Wait()
	})
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{InstanceID: "mpv-custom", Role: "mpv", PID: helperCmd.Process.Pid, MpvPID: helperCmd.Process.Pid, MpvSocket: ipcCustom.sockPath, MpvConfigDir: cfgDir, MediaTitle: "Custom Window"}); err != nil {
		t.Fatal(err)
	}

	origDryRun := dryRunInputConfDiffFn
	dryRunInputConfDiffFn = func(_ context.Context, _, _, _ string) (mpvenv.DryRunResult, error) {
		return mpvenv.DryRunResult{OK: true}, nil
	}
	t.Cleanup(func() { dryRunInputConfDiffFn = origDryRun })

	base, client, csrf := newInputConfTestServer(t, cfgDir, rtDir, "")
	winDefID, winCustID := fmt.Sprintf("mpv-%d", pid), fmt.Sprintf("mpv-%d", helperCmd.Process.Pid)

	// GET /api/admin/inputconf/live on default & custom windows
	var liveDef, liveCust struct {
		WindowID        string             `json:"windowId"`
		MpvInputConf    string             `json:"mpvInputConf"`
		CustomInputConf bool               `json:"customInputConf"`
		Bindings        []LiveBindingEntry `json:"bindings"`
	}
	code, raw := doStudioJSON(t, client, http.MethodGet, base+"/api/admin/inputconf/live?windowId="+winDefID, "", nil)
	_ = json.Unmarshal(raw, &liveDef)
	if code != http.StatusOK || liveDef.WindowID != winDefID || liveDef.CustomInputConf || len(liveDef.Bindings) != 1 {
		t.Fatalf("unexpected live default (%d): %+v", code, liveDef)
	}
	code, raw = doStudioJSON(t, client, http.MethodGet, base+"/api/admin/inputconf/live?windowId="+winCustID, "", nil)
	_ = json.Unmarshal(raw, &liveCust)
	if code != http.StatusOK || !liveCust.CustomInputConf || liveCust.MpvInputConf != customConfPath {
		t.Fatalf("unexpected live custom (%d): %+v", code, liveCust)
	}

	// Safe commit -> live-pushes to winDefID ONLY and skips winCustID
	ipcDefault.clearCommands()
	ipcCustom.clearCommands()
	code, raw = doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/commit", csrf, map[string]any{
		"edits": []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F8", Command: "show-text hello", Comment: "Greet"}},
	})
	var cResp struct {
		LiveAppliedWindows            []string `json:"liveAppliedWindows"`
		SkippedCustomInputConfWindows []string `json:"skippedCustomInputConfWindows"`
		RestartRequired               bool     `json:"restartRequired"`
	}
	_ = json.Unmarshal(raw, &cResp)
	if code != http.StatusOK || cResp.RestartRequired || len(cResp.LiveAppliedWindows) != 1 || cResp.LiveAppliedWindows[0] != winDefID || len(cResp.SkippedCustomInputConfWindows) != 1 || cResp.SkippedCustomInputConfWindows[0] != winCustID {
		t.Fatalf("unexpected safe commit resp (%d): %+v", code, cResp)
	}
	if !ipcDefault.hasCmd(t, "keybind", "F8", "show-text hello", "Greet") {
		t.Fatalf("expected keybind on default window, got %+v", ipcDefault.commands(t))
	}
	if ipcCustom.hasCmd(t, "keybind") || ipcCustom.hasCmd(t, "load-input-conf") || ipcCustom.hasCmd(t, "define-section") {
		t.Fatalf("SECURITY VIOLATION: pushed forbidden IPC cmd to custom --input-conf window: %+v", ipcCustom.commands(t))
	}

	// High-risk commit with acknowledgeHighRisk MUST NEVER live-push via IPC
	ipcDefault.clearCommands()
	if sc, body := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/commit", csrf, map[string]any{
		"edits": []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F10", Command: "run /bin/true"}}, "acknowledgeHighRisk": true,
	}); sc != http.StatusOK || ipcDefault.hasCmd(t, "keybind") {
		t.Fatalf("high-risk commit error or leaked live keybind: status=%d body=%s cmds=%+v", sc, body, ipcDefault.commands(t))
	}

	// POST /api/admin/store/keybindings updates Track A shortcut -> reuses broadcastSafeKeybindsToMpv; disable never pushes
	ipcDefault.clearCommands()
	ipcCustom.clearCommands()
	if sc, body := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/store/keybindings", csrf, map[string]any{
		"packageId": "dev/plug", "overrides": map[string]any{"script-binding plug/act": map[string]any{"key": "Alt+2"}},
	}); sc != http.StatusOK || !ipcDefault.hasCmd(t, "keybind", "Alt+2", "script-binding plug/act") || ipcCustom.hasCmd(t, "keybind") {
		t.Fatalf("store keybindings live sync unexpected: status=%d body=%s def=%+v cust=%+v", sc, body, ipcDefault.commands(t), ipcCustom.commands(t))
	}
	ipcDefault.clearCommands()
	if sc, body := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/store/keybindings", csrf, map[string]any{
		"packageId": "dev/plug", "overrides": map[string]any{"script-binding plug/act": map[string]any{"disabled": true}},
	}); sc != http.StatusOK || ipcDefault.hasCmd(t, "keybind") {
		t.Fatalf("disabled shortcut error or leaked live keybind: status=%d body=%s cmds=%+v", sc, body, ipcDefault.commands(t))
	}
}

func TestMpvConfLanguagePresetsAndInvalidLangList400(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "mpv")
	_ = os.MkdirAll(cfgDir, 0o755)
	base, client, csrf := newInputConfTestServer(t, cfgDir, "", "")

	code, raw := doStudioJSON(t, client, http.MethodGet, base+"/api/admin/mpvconf", "", nil)
	var confResp struct {
		LanguagePresets []mpvconf.LanguagePreset `json:"languagePresets"`
	}
	if code != http.StatusOK || json.Unmarshal(raw, &confResp) != nil || len(confResp.LanguagePresets) != 6 || confResp.LanguagePresets[0].ID != "anime-zh-hans" {
		t.Fatalf("unexpected GET /api/admin/mpvconf languagePresets (%d): %s", code, raw)
	}
	for _, opts := range []map[string]string{{"slang": "zh-CN\nrun=evil"}, {"alang": "en,,ja"}, {"slang": "en,bad tag"}, {"alang": "en;rm"}, {"slang": `en,"ja"`}} {
		for _, ep := range []string{"/api/admin/mpvconf/stage", "/api/admin/mpvconf/commit"} {
			if sc, body := doStudioJSON(t, client, http.MethodPost, base+ep, csrf, map[string]any{"globalOptions": opts}); sc != http.StatusBadRequest {
				t.Fatalf("%s with %v: expected 400, got %d (%s)", ep, opts, sc, body)
			}
		}
	}
	p := confResp.LanguagePresets[0]
	if sc, body := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/mpvconf/stage", csrf, map[string]any{"globalOptions": map[string]string{"alang": p.Alang, "slang": p.Slang}}); sc != http.StatusOK || !strings.Contains(string(body), "slang="+p.Slang) {
		t.Fatalf("valid preset stage failed: %d %s", sc, body)
	}
	if sc, body := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/mpvconf/stage", csrf, map[string]any{"globalOptions": map[string]string{"alang": "", "slang": "   "}}); sc != http.StatusOK || strings.Contains(string(body), "slang=") {
		t.Fatalf("reset preset stage failed: %d %s", sc, body)
	}
}

func TestInputConfKeybindTwoArgFallback037AndThreeArg040(t *testing.T) {
	cfgDir, rtDir := filepath.Join(t.TempDir(), "mpv"), newShortRuntimeDir(t)
	_ = os.MkdirAll(cfgDir, 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "input.conf"), []byte("SPACE cycle pause\n"), 0o644)

	ipc040 := startFakeMpvIPCWithMode(t, "mpv040", "", nil, false)
	ipc037 := startFakeMpvIPCWithMode(t, "mpv037", "", nil, true)

	pid040 := os.Getpid()
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "mpv-040", Role: "mpv", PID: pid040, MpvPID: pid040, MpvSocket: ipc040.sockPath, MpvConfigDir: cfgDir,
	}); err != nil {
		t.Fatal(err)
	}
	helperCmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 30")
	if runtime.GOOS != "windows" {
		helperCmd = exec.Command("sleep", "30")
	}
	if err := helperCmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if helperCmd.Process != nil {
			_ = helperCmd.Process.Kill()
		}
		_ = helperCmd.Wait()
	})
	pid037 := helperCmd.Process.Pid
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "mpv-037", Role: "mpv", PID: pid037, MpvPID: pid037, MpvSocket: ipc037.sockPath, MpvConfigDir: cfgDir,
	}); err != nil {
		t.Fatal(err)
	}

	origDryRun := dryRunInputConfDiffFn
	dryRunInputConfDiffFn = func(_ context.Context, _, _, _ string) (mpvenv.DryRunResult, error) {
		return mpvenv.DryRunResult{OK: true}, nil
	}
	t.Cleanup(func() { dryRunInputConfDiffFn = origDryRun })

	base, client, csrf := newInputConfTestServer(t, cfgDir, rtDir, "")
	win040, win037 := fmt.Sprintf("mpv-%d", pid040), fmt.Sprintf("mpv-%d", pid037)

	// 1. Empty comment -> MUST send 2-arg ["keybind", key, cmd] to BOTH 0.40+ and 0.37-0.39 servers.
	ipc040.clearCommands()
	ipc037.clearCommands()
	code, raw := doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/commit", csrf, map[string]any{
		"edits": []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F6", Command: "show-text plain"}},
	})
	var resp1 struct {
		LiveAppliedWindows []string `json:"liveAppliedWindows"`
	}
	_ = json.Unmarshal(raw, &resp1)
	if code != http.StatusOK || len(resp1.LiveAppliedWindows) != 2 {
		t.Fatalf("empty-comment commit failed (%d): %s", code, raw)
	}
	if !ipc040.hasExactCmd(t, "keybind", "F6", "show-text plain") || ipc040.hasExactCmd(t, "keybind", "F6", "show-text plain", "") {
		t.Fatalf("0.40+ server should receive exact 2-arg keybind when comment is empty, got %+v", ipc040.commands(t))
	}
	if !ipc037.hasExactCmd(t, "keybind", "F6", "show-text plain") || ipc037.hasExactCmd(t, "keybind", "F6", "show-text plain", "") {
		t.Fatalf("0.37 server should receive exact 2-arg keybind when comment is empty, got %+v", ipc037.commands(t))
	}

	// 2. Non-empty comment -> 0.40+ accepts 3-arg directly; 0.37 rejects 3-arg and succeeds via 2-arg fallback!
	ipc040.clearCommands()
	ipc037.clearCommands()
	code, raw = doStudioJSON(t, client, http.MethodPost, base+"/api/admin/inputconf/commit", csrf, map[string]any{
		"edits": []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F7", Command: "show-text noted", Comment: "My Note"}},
	})
	var resp2 struct {
		LiveAppliedWindows []string `json:"liveAppliedWindows"`
	}
	_ = json.Unmarshal(raw, &resp2)
	if code != http.StatusOK || len(resp2.LiveAppliedWindows) != 2 {
		t.Fatalf("commented commit should succeed on BOTH 0.40+ and 0.37-0.39 windows (%d): %s (want %s and %s)", code, raw, win040, win037)
	}
	if !ipc040.hasExactCmd(t, "keybind", "F7", "show-text noted", "My Note") || ipc040.hasExactCmd(t, "keybind", "F7", "show-text noted") {
		t.Fatalf("0.40+ server should accept 3-arg keybind without 2-arg fallback, got %+v", ipc040.commands(t))
	}
	if !ipc037.hasExactCmd(t, "keybind", "F7", "show-text noted", "My Note") || !ipc037.hasExactCmd(t, "keybind", "F7", "show-text noted") {
		t.Fatalf("0.37 server should try 3-arg then fall back to 2-arg keybind, got %+v", ipc037.commands(t))
	}
}

func TestInputConfCapabilityFiltering037And042(t *testing.T) {
	caps037 := &mpvenv.Capabilities{
		Version: "0.37.0",
		Options: map[string]mpvenv.OptionSpec{
			"load-stats-overlay": {Name: "load-stats-overlay", Type: "flag"},
			"load-osd-console":   {Name: "load-osd-console", Type: "flag"},
		},
	}
	caps042 := &mpvenv.Capabilities{
		Version: "0.42.0",
		Options: map[string]mpvenv.OptionSpec{
			"load-stats-overlay": {Name: "load-stats-overlay", Type: "flag"},
			"load-console":       {Name: "load-console", Type: "flag"},
			"load-select":        {Name: "load-select", Type: "flag"},
			"load-positioning":   {Name: "load-positioning", Type: "flag"},
			"load-context-menu":  {Name: "load-context-menu", Type: "flag"},
		},
	}

	for label, c := range map[string]*mpvenv.Capabilities{"nil": nil, "0.37": caps037} {
		tgs := buildPluginBindingTargets(registry.Lockfile{}, c)
		if len(tgs) != 4 {
			t.Fatalf("%s caps: expected 4 targets (mpvhub-open + stats + console), got %d: %+v", label, len(tgs), tgs)
		}
		for _, tg := range tgs {
			if strings.Contains(tg.Command, "select/") || strings.Contains(tg.Command, "positioning/") {
				t.Fatalf("%s caps must exclude select/* and positioning/* target: %+v", label, tg)
			}
		}
	}
	if tgs42 := buildPluginBindingTargets(registry.Lockfile{}, caps042); len(tgs42) != 7 {
		t.Fatalf("0.42 caps: expected 7 targets, got %d: %+v", len(tgs42), tgs42)
	}

	doc := inputconf.ParseDocument([]byte("MBTN_RIGHT ignore\n"))
	findMbtnDefault := func(c *mpvenv.Capabilities) string {
		for _, cf := range buildInputConfConflicts(doc, nil, nil, HostBridgeBinding{}, c) {
			if cf.NormKey == "mbtn_right" {
				for _, src := range cf.Sources {
					if src.Source == "mpv-default" {
						return src.Command
					}
				}
			}
		}
		return ""
	}
	if got := findMbtnDefault(caps037); got != "cycle pause" {
		t.Fatalf("0.37 MBTN_RIGHT default = %q, want cycle pause", got)
	}
	if got := findMbtnDefault(nil); got != "cycle pause" {
		t.Fatalf("nil-caps MBTN_RIGHT default = %q, want cycle pause", got)
	}
	if got := findMbtnDefault(caps042); got != "script-binding select/context-menu" {
		t.Fatalf("0.42 MBTN_RIGHT default = %q, want script-binding select/context-menu", got)
	}
}
