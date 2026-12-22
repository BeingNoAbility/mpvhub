package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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

func TestAdminExtSaveNonJSONRenderedText0600AndCanonicalReload(t *testing.T) {
	cfgDir := t.TempDir()
	rtDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	confPath := filepath.Join(cfgDir, "script-opts", "demo_toml.toml")
	_ = os.WriteFile(confPath, []byte("token = \"OLD_DISK_SECRET\"\nrate = 1\n"), 0o644)

	// Start a mock mpv socket so WindowGroup is live
	mpvSock := filepath.Join(rtDir, "m-test.sock")
	mpvLn, err := net.Listen("unix", mpvSock)
	if err != nil {
		t.Fatal(err)
	}
	defer mpvLn.Close()
	go func() {
		for {
			c, aerr := mpvLn.Accept()
			if aerr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	started := time.Now().UnixMilli()
	sec := runtimehub.NewID(32)
	reloaded := false
	gotCurrentDiskText := ""
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+sec {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/ext/v1/ping":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"protocolVersion": "ext-v1",
				"instanceId":      "svc-toml",
				"startedAt":       started,
			})
		case "/ext/v1/admin/validate":
			var req struct {
				Values          map[string]any `json:"values"`
				CurrentDiskText string         `json:"currentDiskText"`
				ClearSecrets    []string       `json:"clearSecrets"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotCurrentDiskText = req.CurrentDiskText
			// Return non-JSON TOML renderedText!
			_ = json.NewEncoder(w).Encode(map[string]any{
				"valid":        true,
				"renderedText": "token = \"OLD_DISK_SECRET\"\nrate = 5\n",
				"hasSecrets":   true,
			})
		case "/ext/v1/admin/reload":
			reloaded = true
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer extSrv.Close()

	pid := os.Getpid()
	// Register mpv window holding MpvConfigDir, while extension omits MpvConfigDir to verify
	// reload broadcast inherits WindowGroup.MpvConfigDir cleanly!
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
		Extensions: []runtimehub.ExtensionDecl{{
			ProtocolVersion: "ext-v1",
			PluginID:        "dev/toml-ext",
			DisplayName:     "TOML Ext",
			ConfigFile:      "script-opts/demo_toml.toml",
			ConfigMode:      "0600",
			Capabilities:    runtimehub.ExtensionCapabilities{AdminSchema: true, AdminSave: true},
		}},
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

	wins, err := runtimehub.ListWindows(context.Background(), rtDir)
	if err != nil || len(wins) != 1 {
		t.Fatalf("expected 1 window, got %+v err=%v", wins, err)
	}
	winID := wins[0].WindowID

	// Exchange bootstrap token -> session cookie + CSRF
	exBody, _ := json.Marshal(map[string]string{"token": tok})
	exResp, err := http.Post("http://"+srv.AdminAddr()+"/api/auth/exchange", "application/json", bytes.NewReader(exBody))
	if err != nil || exResp.StatusCode != http.StatusOK {
		t.Fatalf("exchange failed: %v %+v", err, exResp)
	}
	var exData struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.NewDecoder(exResp.Body).Decode(&exData)
	cookie := exResp.Cookies()[0]
	exResp.Body.Close()

	// Call POST /api/admin/ext/{winId}/dev/toml-ext/save
	saveBody, _ := json.Marshal(map[string]any{"values": map[string]any{"rate": 5}})
	req, _ := http.NewRequest(http.MethodPost, "http://"+srv.AdminAddr()+"/api/admin/ext/"+winID+"/dev/toml-ext/save", bytes.NewReader(saveBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", exData.CSRFToken)
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 save, got %d", resp.StatusCode)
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
			t.Fatalf("expected 0600 file mode on saved secret TOML, got %o", st.Mode().Perm())
		}
	}
	if !reloaded {
		t.Fatal("expected Studio to broadcast POST /ext/v1/admin/reload to matching canonical path instance")
	}
}
