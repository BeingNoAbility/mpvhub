package runtimehub_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func startMockExtV1Server(t *testing.T, instanceID, secret string, started int64) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if secret != "" && r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/ext/v1/ping" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"protocolVersion": runtimehub.ProtocolVersionV1,
				"instanceId":      instanceID,
				"startedAt":       started,
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
}

func TestListWindowsAggregatesMultipleConcurrentExtensionsOnSingleMpvWindow(t *testing.T) {
	rtDir := t.TempDir()
	pid := os.Getpid()
	sockPath := filepath.Join(rtDir, "m-test.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix sock: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	started := time.Now().UnixMilli()
	sec1 := runtimehub.NewID(32)
	sec2 := runtimehub.NewID(32)
	srv1 := startMockExtV1Server(t, "ext-a", sec1, started)
	defer srv1.Close()
	srv2 := startMockExtV1Server(t, "ext-b", sec2, started+10)
	defer srv2.Close()

	// Register 1 plain mpv window + 2 independent L3 extension services bound to the SAME MpvPID!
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
		Extensions: []runtimehub.ExtensionDecl{{
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			PluginID:        "dev/plugin-alpha",
			DisplayName:     "Alpha",
			ConfigFile:      "script-opts/alpha.json",
			ConfigMode:      "0600",
			Capabilities:    runtimehub.ExtensionCapabilities{AdminSchema: true, AdminSave: true, CompanionManifest: true, CompanionState: true},
		}},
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
		Extensions: []runtimehub.ExtensionDecl{{
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			PluginID:        "dev/plugin-beta",
			DisplayName:     "Beta",
			Capabilities:    runtimehub.ExtensionCapabilities{AdminSchema: true, CompanionManifest: true},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	wins, err := runtimehub.ListWindows(context.Background(), rtDir)
	if err != nil {
		t.Fatalf("ListWindows error: %v", err)
	}
	if len(wins) != 1 {
		t.Fatalf("expected 1 aggregated mpv WindowGroup, got %d: %+v", len(wins), wins)
	}
	if len(wins[0].Extensions) != 2 {
		t.Fatalf("expected BOTH concurrent L3 extensions preserved on 1 mpv window, got %d: %+v", len(wins[0].Extensions), wins[0].Extensions)
	}

	// Verify (windowId, pluginId) routes to the exact distinct hosting RPC service!
	_, boundA, err := runtimehub.FindWindowExtension(context.Background(), rtDir, wins[0].WindowID, "dev/plugin-alpha")
	if err != nil || boundA.Service.InstanceID != "ext-a" {
		t.Fatalf("expected dev/plugin-alpha -> ext-a, got %+v err=%v", boundA, err)
	}
	_, boundB, err := runtimehub.FindWindowExtension(context.Background(), rtDir, wins[0].WindowID, "dev/plugin-beta")
	if err != nil || boundB.Service.InstanceID != "ext-b" {
		t.Fatalf("expected dev/plugin-beta -> ext-b, got %+v err=%v", boundB, err)
	}

	// Verify CompanionPublicInstance strips ALL Admin-private fields (configFile, configMode, admin caps)
	compPub := wins[0].ToCompanionPublic()
	rawComp, _ := json.Marshal(compPub)
	if strings.Contains(string(rawComp), "script-opts/alpha.json") || strings.Contains(string(rawComp), "0600") || strings.Contains(string(rawComp), "adminSchema") {
		t.Fatalf("CompanionPublicInstance leaked Admin-only fields: %s", string(rawComp))
	}
}

func TestValidateRPCTransportAndExtensionDeclSecurityGuards(t *testing.T) {
	validSec := runtimehub.NewID(32)
	if err := runtimehub.ValidateRPCTransport("tcp", "127.0.0.1:43210", validSec); err != nil {
		t.Fatalf("valid loopback TCP rejected: %v", err)
	}
	if err := runtimehub.ValidateRPCTransport("tcp", "[::1]:43210", validSec); err != nil {
		t.Fatalf("valid IPv6 loopback TCP rejected: %v", err)
	}
	for _, tc := range []struct {
		net, addr, sec string
	}{
		{"tcp", "0.0.0.0:43210", validSec},
		{"tcp", "192.168.1.5:43210", validSec},
		{"tcp", "localhost:43210", validSec}, // must be IP literal, not hostname
		{"tcp", "127.0.0.1:43210", ""},       // missing secret
		{"tcp", "127.0.0.1:43210", "short"},  // < 64 hex chars
		{"tcp", "127.0.0.1:43210", strings.Repeat("z", 64)}, // non-hex
	} {
		if err := runtimehub.ValidateRPCTransport(tc.net, tc.addr, tc.sec); err == nil {
			t.Fatalf("unsafe RPC transport (%q, %q, %q) MUST be rejected", tc.net, tc.addr, tc.sec)
		}
	}

	// ValidateExtensionDecl rejects dots in pluginId, bad protocolVersion, /* wildcard routes, and /admin/ companion routes
	badDecls := []runtimehub.ExtensionDecl{
		{ProtocolVersion: "v0", PluginID: "dev/ok", DisplayName: "Ok"},
		{ProtocolVersion: "ext-v1", PluginID: "dev/bad.dot", DisplayName: "Bad"},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", ConfigMode: "0777"},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", AllowedCompanionRoutes: []string{"GET /ext/v1/companion/reviews/*"}},
		{ProtocolVersion: "ext-v1", PluginID: "dev/ok", DisplayName: "Ok", AllowedCompanionRoutes: []string{"POST /ext/v1/admin/reload"}},
	}
	for i, d := range badDecls {
		if err := runtimehub.ValidateExtensionDecl(d); err == nil {
			t.Fatalf("bad ExtensionDecl #%d MUST be rejected: %+v", i, d)
		}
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
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || redirected {
		t.Fatalf("NewRPCClient MUST NOT follow redirects (got status=%d redirected=%v)", resp.StatusCode, redirected)
	}
}

func TestListLiveNeverDeletesAliveExtensionOnContextCancelOrTransientPingFailure(t *testing.T) {
	rtDir := t.TempDir()
	pid := os.Getpid()
	sec := runtimehub.NewID(32)
	started := time.Now().UnixMilli()

	// Extension server that fails ping transiently on call 1, then succeeds on call 2
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"protocolVersion": runtimehub.ProtocolVersionV1,
			"instanceId":      "alive-ext",
			"startedAt":       started,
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
		Extensions: []runtimehub.ExtensionDecl{{
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			PluginID:        "dev/transient",
			DisplayName:     "Transient",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Canceled context must NOT delete registration file
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runtimehub.ListLive(canceledCtx, rtDir); err == nil {
		t.Fatal("expected context.Canceled error")
	}
	if _, err := os.Stat(regPath); err != nil {
		t.Fatalf("ListLive deleted alive extension registration on canceled context: %v", err)
	}

	// 2. Transient 503 Ping failure on an ALIVE process must NOT delete registration file!
	live1, err := runtimehub.ListLive(context.Background(), rtDir)
	if err != nil || len(live1) != 0 {
		t.Fatalf("expected 0 live during 503, got %+v err=%v", live1, err)
	}
	if _, err := os.Stat(regPath); err != nil {
		t.Fatalf("ListLive deleted alive extension registration on transient Ping failure: %v", err)
	}

	// 3. Subsequent ListLive recovers cleanly without re-registering!
	live2, err := runtimehub.ListLive(context.Background(), rtDir)
	if err != nil || len(live2) != 1 || live2[0].InstanceID != "alive-ext" {
		t.Fatalf("alive extension failed to recover on subsequent ListLive: %+v err=%v", live2, err)
	}
}
