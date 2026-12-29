package runtimehub_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func startMockMpvSocket(t *testing.T, rtDir string) (sockPath string, shorthand string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		pipeName := fmt.Sprintf("mpvhub-rt-test-%d-%s", os.Getpid(), runtimehub.NewID(4))
		psScript := fmt.Sprintf(`
$ErrorActionPreference = 'SilentlyContinue'
$p = New-Object System.IO.Pipes.NamedPipeServerStream('%s', [System.IO.Pipes.PipeDirection]::InOut, 4, [System.IO.Pipes.PipeTransmissionMode]::Byte, [System.IO.Pipes.PipeOptions]::Asynchronous)
[Console]::Out.WriteLine('READY')
[Console]::Out.Flush()
try { $p.WaitForConnection() } catch {}
Start-Sleep -Seconds 30
$p.Dispose()
`, pipeName)
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psScript)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatalf("pipe server stdout: %v", err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatalf("start Windows NamedPipeServerStream: %v", err)
		}
		t.Cleanup(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})
		readyCh := make(chan error, 1)
		go func() {
			sc := bufio.NewScanner(stdout)
			if sc.Scan() && strings.TrimSpace(sc.Text()) == "READY" {
				readyCh <- nil
				return
			}
			readyCh <- io.ErrUnexpectedEOF
		}()
		select {
		case err := <-readyCh:
			if err != nil {
				t.Fatalf("Windows NamedPipeServerStream failed to start: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for Windows NamedPipeServerStream")
		}
		return `\\.\pipe\` + pipeName, pipeName
	}

	sockPath = filepath.Join(rtDir, "m-test.sock")
	if len(sockPath) > 90 {
		shortDir, err := os.MkdirTemp(os.TempDir(), "mh-rt-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(shortDir) })
		sockPath = filepath.Join(shortDir, "m.sock")
	}
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix sock: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			_ = c.Close()
		}
	}()
	return sockPath, sockPath
}

func startMockExtV1Server(t *testing.T, instanceID, secret string, started int64, exts []runtimehub.ExtensionDecl, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if secret != "" && r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/ext/v1/health" {
			if hits != nil {
				hits.Add(1)
			}
			_ = json.NewEncoder(w).Encode(runtimehub.HealthResponse{
				OK:              true,
				ProtocolVersion: runtimehub.ProtocolVersionV1,
				InstanceID:      instanceID,
				StartedAt:       started,
				Extensions:      exts,
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
}

func TestListWindowsAggregatesMultipleConcurrentExtensionsOnSingleMpvWindow(t *testing.T) {
	rtDir := t.TempDir()
	_ = os.Chmod(rtDir, 0o700)
	pid := os.Getpid()
	sockPath, _ := startMockMpvSocket(t, rtDir)

	started := time.Now().UnixMilli()
	sec1 := runtimehub.NewID(32)
	sec2 := runtimehub.NewID(32)
	var hits1, hits2 atomic.Int32
	srv1 := startMockExtV1Server(t, "ext-a", sec1, started, []runtimehub.ExtensionDecl{{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        "dev/plugin-alpha",
		DisplayName:     "Alpha",
		ConfigFile:      "script-opts/alpha.json",
		ConfigMode:      "0600",
		Capabilities:    runtimehub.ExtensionCapabilities{AdminSchema: true, AdminSave: true, CompanionManifest: true, CompanionState: true, Events: true},
	}}, &hits1)
	defer srv1.Close()
	srv2 := startMockExtV1Server(t, "ext-b", sec2, started+10, []runtimehub.ExtensionDecl{{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        "dev/plugin-beta",
		DisplayName:     "Beta",
		Capabilities:    runtimehub.ExtensionCapabilities{AdminSchema: true, CompanionManifest: true},
	}}, &hits2)
	defer srv2.Close()

	// Register 1 plain mpv window + 2 independent transport-only L3 extension services bound to the SAME MpvPID!
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "mpv-plain",
		Role:       "mpv",
		PID:        pid,
		MpvPID:     pid,
		MpvSocket:  sockPath,
		MediaTitle: "Episode 01",
		StartedAt:  started,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "ext-a",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		MpvSocket:  sockPath,
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(srv1.URL, "http://"),
		RPCSecret:  sec1,
		StartedAt:  started,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "ext-b",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		MpvSocket:  sockPath,
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(srv2.URL, "http://"),
		RPCSecret:  sec2,
		StartedAt:  started + 10,
	}); err != nil {
		t.Fatal(err)
	}

	// Verify transport-only registration file contains NO extensions[]
	rawReg, _ := os.ReadFile(filepath.Join(rtDir, "instances", "ext-a.json"))
	if strings.Contains(string(rawReg), `"extensions"`) {
		t.Fatalf("registration file must be transport-only without extensions[], got:\n%s", rawReg)
	}

	// Verify RuntimeIndex O(1) cache & single-fetch extensions[] from GET /ext/v1/health
	idx := runtimehub.NewRuntimeIndex(rtDir)
	defer idx.Close()

	wins, err := idx.ListWindows(context.Background())
	if err != nil {
		t.Fatalf("ListWindows error: %v", err)
	}
	if len(wins) != 1 {
		t.Fatalf("expected 1 aggregated mpv WindowGroup, got %d: %+v", len(wins), wins)
	}
	if len(wins[0].Extensions) != 2 {
		t.Fatalf("expected BOTH concurrent L3 extensions preserved on 1 mpv window, got %d: %+v", len(wins[0].Extensions), wins[0].Extensions)
	}
	if hits1.Load() != 1 || hits2.Load() != 1 {
		t.Fatalf("expected 1 initial /ext/v1/health probe each, got hits1=%d hits2=%d", hits1.Load(), hits2.Load())
	}

	// Hot path O(1) lookup MUST NOT re-probe /ext/v1/health within TTL!
	_, boundA, err := idx.FindWindowExtension(context.Background(), wins[0].WindowID, "dev/plugin-alpha")
	if err != nil || boundA.Service.InstanceID != "ext-a" || !boundA.Decl.Capabilities.Events {
		t.Fatalf("expected dev/plugin-alpha -> ext-a (events=true), got %+v err=%v", boundA, err)
	}
	_, boundB, err := idx.FindWindowExtension(context.Background(), wins[0].WindowID, "dev/plugin-beta")
	if err != nil || boundB.Service.InstanceID != "ext-b" {
		t.Fatalf("expected dev/plugin-beta -> ext-b, got %+v err=%v", boundB, err)
	}
	if hits1.Load() != 1 || hits2.Load() != 1 {
		t.Fatalf("RuntimeIndex hot lookup triggered redundant health probes: hits1=%d hits2=%d", hits1.Load(), hits2.Load())
	}

	// ClientFor reuses Keep-Alive client pool for same instance
	c1 := idx.ClientFor(boundA.Service)
	c2 := idx.ClientFor(boundA.Service)
	if c1 != c2 {
		t.Fatal("ClientFor should reuse pooled Keep-Alive client for identical instance")
	}

	// EvictInstance clears cached service & forces clean re-probe
	idx.EvictInstance("ext-a")
	if _, _, err := idx.FindWindowExtension(context.Background(), wins[0].WindowID, "dev/plugin-alpha"); err != nil {
		t.Fatalf("expected re-probe after eviction to succeed: %v", err)
	}
	if hits1.Load() != 2 {
		t.Fatalf("expected 2nd health probe after eviction, got %d", hits1.Load())
	}

	// Verify CompanionPublicInstance strips ALL Admin-private fields structurally (never substring-matching startedAt).
	rawComp, merr := json.Marshal(wins[0].ToCompanionPublic())
	if merr != nil {
		t.Fatalf("marshal CompanionPublicInstance: %v", merr)
	}
	var compObj map[string]any
	if uerr := json.Unmarshal(rawComp, &compObj); uerr != nil {
		t.Fatalf("unmarshal CompanionPublicInstance: %v", uerr)
	}
	for _, k := range []string{"mpvSocket", "mpvConfigDir", "rpcNetwork", "rpcAddr", "rpcSecret", "socketPath", "adminToken", "perm", "mode"} {
		if _, leaked := compObj[k]; leaked {
			t.Fatalf("CompanionPublicInstance leaked field %q: %s", k, string(rawComp))
		}
	}
	extsAny, _ := compObj["extensions"].([]any)
	hasEvents := false
	for _, item := range extsAny {
		extObj, _ := item.(map[string]any)
		for _, k := range []string{"configFile", "configMode", "adminSchema", "adminTune", "adminSave", "adminAction", "perm", "mode"} {
			if _, leaked := extObj[k]; leaked {
				t.Fatalf("CompanionExtensionDecl leaked field %q: %s", k, string(rawComp))
			}
		}
		hasEvents = hasEvents || (extObj["pluginId"] == "dev/plugin-alpha" && extObj["events"] == true)
	}
	if len(extsAny) != 2 || !hasEvents {
		t.Fatalf("CompanionPublicInstance missing expected extensions/events: %s", string(rawComp))
	}
}

func TestValidateRPCTransportAndUnixSecurityGuards(t *testing.T) {
	rtDir, err := os.MkdirTemp("", "mh-rt-*")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(rtDir, 0o700); err != nil {
			_ = os.RemoveAll(rtDir)
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(rtDir) })
	validSec := runtimehub.NewID(32)

	if err := runtimehub.ValidateRPCTransport(rtDir, "tcp", "127.0.0.1:43210", validSec); err != nil {
		t.Fatalf("valid loopback TCP rejected: %v", err)
	}
	if err := runtimehub.ValidateRPCTransport(rtDir, "tcp", "[::1]:43210", validSec); err != nil {
		t.Fatalf("valid IPv6 loopback TCP rejected: %v", err)
	}
	for _, tc := range []struct {
		net, addr, sec string
	}{
		{"tcp", "0.0.0.0:43210", validSec},
		{"tcp", "192.168.1.5:43210", validSec},
		{"tcp", "localhost:43210", validSec},                // must be IP literal, not hostname
		{"tcp", "127.0.0.1:43210", ""},                      // missing secret
		{"tcp", "127.0.0.1:43210", "short"},                 // < 64 hex chars
		{"tcp", "127.0.0.1:43210", strings.Repeat("z", 64)}, // non-hex
		{"unix", filepath.Join(rtDir, "..", "escape.sock"), ""},
		{"unix", strings.Repeat("/a", 55) + ".sock", ""},
	} {
		if err := runtimehub.ValidateRPCTransport(rtDir, tc.net, tc.addr, tc.sec); err == nil {
			t.Fatalf("unsafe RPC transport (%q, %q, %q) MUST be rejected", tc.net, tc.addr, tc.sec)
		}
	}

	if runtime.GOOS != "windows" {
		// Valid 0600 unix socket strictly inside 0700 rtDir
		okSock := filepath.Join(rtDir, "ok.sock")
		ln, err := net.Listen("unix", okSock)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		_ = os.Chmod(okSock, 0o600)
		if err := runtimehub.ValidateRPCTransport(rtDir, "unix", okSock, ""); err != nil {
			t.Fatalf("valid 0600 unix socket inside 0700 rtDir rejected: %v", err)
		}
		// World-readable 0644 unix socket MUST be rejected
		_ = os.Chmod(okSock, 0o644)
		if err := runtimehub.ValidateRPCTransport(rtDir, "unix", okSock, ""); err == nil {
			t.Fatal("0644 unix socket MUST be rejected")
		}
		_ = os.Chmod(okSock, 0o600)

		// Sibling directory sharing string prefix (rtDir + "-evil") MUST NOT be treated as inside rtDir!
		siblingDir := rtDir + "-evil"
		_ = os.MkdirAll(siblingDir, 0o700)
		defer func() { _ = os.RemoveAll(siblingDir) }()
		siblingSock := filepath.Join(siblingDir, "s.sock")
		if err := os.WriteFile(siblingSock, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		runtimehub.Unregister(rtDir, "nonexistent", "unix", siblingSock)
		if _, err := os.Stat(siblingSock); err != nil {
			t.Fatalf("Unregister deleted file in prefix-matching sibling dir: %v", err)
		}
	}

	// ValidateExtensionDecl rejects dots in pluginId, bad protocolVersion, /* wildcard routes, /admin/ companion routes, and bad displayNameL10n
	badDecls := []runtimehub.ExtensionDecl{
		{ProtocolVersion: "v0", PluginID: "dev/ok", DisplayName: "Ok"},
		{ProtocolVersion: "ext-v1", PluginID: "dev/bad.dot", DisplayName: "Bad"},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", ConfigMode: "0777"},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", AllowedCompanionRoutes: []string{"GET /ext/v1/companion/reviews/*"}},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", AllowedCompanionRoutes: []string{"POST /ext/v1/admin/reload"}},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", DisplayNameL10n: map[string]string{"bad locale!": "X"}},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", DisplayNameL10n: map[string]string{" zh-CN ": "演示"}},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", DisplayNameL10n: map[string]string{"en ": "Demo"}},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", DisplayNameL10n: map[string]string{"\tzh": "演示"}},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", DisplayNameL10n: map[string]string{"zh-CN": "   "}},
	}
	for i, d := range badDecls {
		if err := runtimehub.ValidateExtensionDecl(d); err == nil {
			t.Fatalf("bad ExtensionDecl #%d MUST be rejected: %+v", i, d)
		}
	}

	goodL10n := runtimehub.ExtensionDecl{
		ProtocolVersion: "ext-v1",
		PluginID:        "dev/ok",
		DisplayName:     "Demo Ext",
		DisplayNameL10n: map[string]string{"zh-CN": "演示扩展", "en": "Demo Ext"},
	}
	if err := runtimehub.ValidateExtensionDecl(goodL10n); err != nil {
		t.Fatalf("valid DisplayNameL10n rejected: %v", err)
	}
	comp := goodL10n.ToCompanion()
	if comp.DisplayNameL10n["zh-CN"] != "演示扩展" {
		t.Fatalf("ToCompanion lost DisplayNameL10n: %+v", comp)
	}
	comp.DisplayNameL10n["zh-CN"] = "mutated"
	if goodL10n.DisplayNameL10n["zh-CN"] != "演示扩展" {
		t.Fatal("ToCompanion did not clone DisplayNameL10n map")
	}
}

func TestNewRPCClientDoesNotFollowRedirects(t *testing.T) {
	redirected := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/secret-sink", http.StatusFound)
			return
		}
		redirected = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rec := runtimehub.InstanceRecord{
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(srv.URL, "http://"),
	}
	client := runtimehub.NewRPCClient(rec, 2*time.Second)
	resp, err := client.Get(srv.URL + "/start")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound || redirected {
		t.Fatalf("NewRPCClient MUST NOT follow redirects (got status=%d redirected=%v)", resp.StatusCode, redirected)
	}
}

func TestListWindowsNeverDeletesAliveExtensionOnContextCancelOrTransientHealthFailure(t *testing.T) {
	rtDir := t.TempDir()
	_ = os.Chmod(rtDir, 0o700)
	pid := os.Getpid()
	sec := runtimehub.NewID(32)
	started := time.Now().UnixMilli()

	// Extension server that fails /ext/v1/health transiently on call 1, then succeeds on call 2
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(runtimehub.HealthResponse{
			OK:              true,
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			InstanceID:      "alive-ext",
			StartedAt:       started,
			Extensions: []runtimehub.ExtensionDecl{{
				ProtocolVersion: runtimehub.ProtocolVersionV1,
				PluginID:        "dev/transient",
				DisplayName:     "Transient",
			}},
		})
	}))
	defer srv.Close()

	regPath, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "alive-ext",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(srv.URL, "http://"),
		RPCSecret:  sec,
		StartedAt:  started,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Canceled context must NOT delete registration file
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, lerr := runtimehub.ListWindows(canceledCtx, rtDir); lerr == nil {
		t.Fatal("expected context.Canceled error")
	}
	if _, serr := os.Stat(regPath); serr != nil {
		t.Fatalf("ListWindows deleted alive extension registration on canceled context: %v", serr)
	}

	// 2. Transient 503 health failure on an ALIVE process must NOT delete registration file!
	live1, err := runtimehub.ListWindows(context.Background(), rtDir)
	if err != nil || len(live1) != 0 {
		t.Fatalf("expected 0 live during 503, got %+v err=%v", live1, err)
	}
	if _, serr := os.Stat(regPath); serr != nil {
		t.Fatalf("ListWindows deleted alive extension registration on transient health failure: %v", serr)
	}

	// 3. Subsequent ListWindows recovers cleanly without re-registering!
	live2, err := runtimehub.ListWindows(context.Background(), rtDir)
	if err != nil || len(live2) != 1 || len(live2[0].Extensions) != 1 || live2[0].Extensions[0].ServiceID != "alive-ext" {
		t.Fatalf("alive extension failed to recover on subsequent ListWindows: %+v err=%v", live2, err)
	}
}

func TestWindowsShorthandPipeNormalizationInRegisterAndProbe(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows named pipe normalization test")
	}
	rtDir := t.TempDir()
	fullPipe, shortPipe := startMockMpvSocket(t, rtDir)

	if !runtimehub.ProbeMpvSocket(shortPipe) {
		t.Fatalf("ProbeMpvSocket must normalize shorthand %q -> %q and return true", shortPipe, fullPipe)
	}
	if !runtimehub.ProbeMpvSocket("/" + shortPipe) {
		t.Fatalf("ProbeMpvSocket must normalize leading-slash shorthand %q and return true", "/"+shortPipe)
	}

	regPath, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "mpv-short",
		Role:       "mpv",
		PID:        os.Getpid(),
		MpvPID:     os.Getpid(),
		MpvSocket:  shortPipe,
		MediaTitle: "Short Pipe Window",
		StartedAt:  time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatalf("Register shorthand pipe failed: %v", err)
	}
	raw, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	var persisted runtimehub.InstanceRecord
	if uerr := json.Unmarshal(raw, &persisted); uerr != nil {
		t.Fatal(uerr)
	}
	if persisted.MpvSocket != fullPipe {
		t.Fatalf("Register did not normalize shorthand MpvSocket: got %q want %q", persisted.MpvSocket, fullPipe)
	}

	wins, err := runtimehub.ListWindows(context.Background(), rtDir)
	if err != nil || len(wins) != 1 || wins[0].MpvSocket != fullPipe {
		t.Fatalf("expected live window with normalized MpvSocket=%q, got wins=%+v err=%v", fullPipe, wins, err)
	}
}

func TestRuntimeIndexConcurrentRefreshAndStaleScanNeverOverwritesFresher(t *testing.T) {
	rtDir := t.TempDir()
	_ = os.Chmod(rtDir, 0o700)
	pid := os.Getpid()
	sec := runtimehub.NewID(32)
	startedV1 := time.Now().UnixMilli()
	startedV2 := startedV1 + 5000

	slowEntered := make(chan struct{})
	releaseSlow := make(chan struct{})
	var reqCount atomic.Int32
	var curStarted atomic.Int64
	curStarted.Store(startedV1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := reqCount.Add(1)
		if n == 1 {
			close(slowEntered)
			<-releaseSlow
			_ = json.NewEncoder(w).Encode(runtimehub.HealthResponse{
				OK:              true,
				ProtocolVersion: runtimehub.ProtocolVersionV1,
				InstanceID:      "ext-gen",
				StartedAt:       startedV1,
				Extensions: []runtimehub.ExtensionDecl{{
					ProtocolVersion: runtimehub.ProtocolVersionV1,
					PluginID:        "dev/gen-test",
					DisplayName:     "Stale-V1",
				}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(runtimehub.HealthResponse{
			OK:              true,
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			InstanceID:      "ext-gen",
			StartedAt:       curStarted.Load(),
			Extensions: []runtimehub.ExtensionDecl{{
				ProtocolVersion: runtimehub.ProtocolVersionV1,
				PluginID:        "dev/gen-test",
				DisplayName:     "Fresh-V2",
			}},
		})
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "ext-gen",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		RPCNetwork: "tcp",
		RPCAddr:    addr,
		RPCSecret:  sec,
		StartedAt:  startedV1,
	}); err != nil {
		t.Fatal(err)
	}

	idx := runtimehub.NewRuntimeIndex(rtDir)
	defer idx.Close()

	// Start slow scan #1 (sees V1)
	slowDone := make(chan error, 1)
	go func() {
		_, err := idx.Refresh(context.Background())
		slowDone <- err
	}()
	select {
	case <-slowEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("slow scan never reached health endpoint")
	}

	// Update on-disk registration to V2 and evict -> fast scan #2 commits Fresh-V2!
	curStarted.Store(startedV2)
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "ext-gen",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		RPCNetwork: "tcp",
		RPCAddr:    addr,
		RPCSecret:  sec,
		StartedAt:  startedV2,
	}); err != nil {
		t.Fatal(err)
	}
	idx.EvictInstance("ext-gen")

	winsFresh, err := idx.Refresh(context.Background())
	if err != nil || len(winsFresh) != 1 || winsFresh[0].Extensions[0].Decl.DisplayName != "Fresh-V2" {
		t.Fatalf("expected Fresh-V2 from fast scan, got wins=%+v err=%v", winsFresh, err)
	}

	// Release slow scan #1 and verify it does NOT overwrite Fresh-V2 with Stale-V1!
	close(releaseSlow)
	select {
	case serr := <-slowDone:
		if serr != nil {
			t.Fatalf("slow scan returned error: %v", serr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("slow scan did not finish")
	}

	winsAfter, err := idx.ListWindows(context.Background())
	if err != nil || len(winsAfter) != 1 || winsAfter[0].Extensions[0].Decl.DisplayName != "Fresh-V2" {
		t.Fatalf("slow earlier scan overwrote fresher snapshot! got %+v err=%v", winsAfter, err)
	}

	// Stress concurrent Refresh + ListWindows + ClientFor + EvictInstance (must pass -race cleanly).
	recV2 := runtimehub.InstanceRecord{
		InstanceID: "ext-gen",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		RPCNetwork: "tcp",
		RPCAddr:    addr,
		RPCSecret:  sec,
		StartedAt:  startedV2,
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				switch (id + i) % 4 {
				case 0:
					_, _ = idx.ListWindows(context.Background())
				case 1:
					_, _ = idx.Refresh(context.Background())
				case 2:
					_ = idx.ClientFor(recV2)
				case 3:
					idx.EvictInstance("ext-gen")
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestProbeHealthCapsOversizedResponseBody(t *testing.T) {
	rtDir := t.TempDir()
	_ = os.Chmod(rtDir, 0o700)
	sec := runtimehub.NewID(32)
	started := time.Now().UnixMilli()

	// Rogue server returning a 256 KiB /ext/v1/health JSON payload (exceeds 64 KiB cap).
	bigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+sec {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(runtimehub.HealthResponse{
			OK:              true,
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			InstanceID:      "rogue-big",
			StartedAt:       started,
			Extensions: []runtimehub.ExtensionDecl{{
				ProtocolVersion: runtimehub.ProtocolVersionV1,
				PluginID:        "dev/big",
				DisplayName:     strings.Repeat("A", 256*1024),
			}},
		})
	}))
	defer bigSrv.Close()

	rec := runtimehub.InstanceRecord{
		InstanceID: "rogue-big",
		Role:       "extension",
		PID:        os.Getpid(),
		MpvPID:     os.Getpid(),
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(bigSrv.URL, "http://"),
		RPCSecret:  sec,
		StartedAt:  started,
	}
	if _, err := runtimehub.ProbeHealth(context.Background(), nil, rtDir, rec); err == nil {
		t.Fatal("expected ProbeHealth to reject > 64 KiB health response body")
	}
}

func TestInstanceScanIgnoresMismatchedSpoofedFilenames(t *testing.T) {
	rtDir := t.TempDir()
	_ = os.Chmod(rtDir, 0o700)
	pid := os.Getpid()
	started := time.Now().UnixMilli()
	sec := runtimehub.NewID(32)

	srv := startMockExtV1Server(t, "real-ext", sec, started, []runtimehub.ExtensionDecl{{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        "dev/legit",
		DisplayName:     "Legit",
	}}, nil)
	defer srv.Close()

	realPath, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "real-ext",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(srv.URL, "http://"),
		RPCSecret:  sec,
		StartedAt:  started,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Spoofed file claiming real-ext with a dead PID must NEVER trigger Unregister on real-ext.json!
	forgedDead, _ := json.Marshal(runtimehub.InstanceRecord{
		InstanceID: "real-ext",
		Role:       "extension",
		PID:        99999999,
		MpvPID:     99999999,
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(srv.URL, "http://"),
		RPCSecret:  sec,
		StartedAt:  started,
	})
	if werr := os.WriteFile(filepath.Join(rtDir, "instances", "forged-dead.json"), forgedDead, 0o600); werr != nil {
		t.Fatal(werr)
	}

	// 2. Spoofed file whose stem does not match instanceId even with a live server must be ignored!
	aliasSrv := startMockExtV1Server(t, "spoofed-id", sec, started+1, []runtimehub.ExtensionDecl{{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        "dev/spoofed",
		DisplayName:     "Spoofed",
	}}, nil)
	defer aliasSrv.Close()
	forgedLive, _ := json.Marshal(runtimehub.InstanceRecord{
		InstanceID: "spoofed-id",
		Role:       "extension",
		PID:        pid,
		MpvPID:     pid,
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(aliasSrv.URL, "http://"),
		RPCSecret:  sec,
		StartedAt:  started + 1,
	})
	if werr := os.WriteFile(filepath.Join(rtDir, "instances", "wrong-name.json"), forgedLive, 0o600); werr != nil {
		t.Fatal(werr)
	}

	// ListRawRecords ignores both forged files.
	rawRecs, err := runtimehub.ListRawRecords(rtDir)
	if err != nil {
		t.Fatalf("ListRawRecords: %v", err)
	}
	if len(rawRecs) != 1 || rawRecs[0].InstanceID != "real-ext" {
		t.Fatalf("expected only real-ext from ListRawRecords, got %+v", rawRecs)
	}

	// ListWindows ignores both forged files AND does not delete real-ext.json.
	wins, err := runtimehub.ListWindows(context.Background(), rtDir)
	if err != nil {
		t.Fatalf("ListWindows: %v", err)
	}
	if len(wins) != 1 || len(wins[0].Extensions) != 1 || wins[0].Extensions[0].Decl.PluginID != "dev/legit" {
		t.Fatalf("expected only dev/legit from ListWindows, got %+v", wins)
	}
	if _, serr := os.Stat(realPath); serr != nil {
		t.Fatalf("forged-dead.json caused deletion of real-ext.json: %v", serr)
	}

	// RuntimeIndex.ListWindows also ignores both forged files AND preserves real-ext.json.
	idx := runtimehub.NewRuntimeIndex(rtDir)
	defer idx.Close()
	idxWins, err := idx.ListWindows(context.Background())
	if err != nil {
		t.Fatalf("RuntimeIndex.ListWindows: %v", err)
	}
	if len(idxWins) != 1 || len(idxWins[0].Extensions) != 1 || idxWins[0].Extensions[0].Decl.PluginID != "dev/legit" {
		t.Fatalf("expected only dev/legit from RuntimeIndex, got %+v", idxWins)
	}
	if _, serr := os.Stat(realPath); serr != nil {
		t.Fatalf("RuntimeIndex deleted real-ext.json due to forged file: %v", serr)
	}
}
