package runtimehub_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func TestListLiveDeduplicatesSameMpvPIDPreferringExtensionRecord(t *testing.T) {
	rtDir := t.TempDir()
	pid := os.Getpid()
	fakeSock := filepath.Join(rtDir, "fake-mpv.sock")
	if err := os.WriteFile(fakeSock, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	extID := "ext-rich-1"
	started := time.Now().UnixMilli()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/ping" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"instanceId": extID,
				"startedAt":  started,
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	// Register BOTH a lightweight plain mpv record AND a rich extension record for the SAME MpvPID
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: "mpv-plain",
		Kind:       "mpv",
		PID:        pid,
		MpvPID:     pid,
		MpvSocket:  fakeSock,
		StartedAt:  started + 5000, // even if newer, rich record must win!
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID: extID,
		Kind:       "extension",
		PID:        pid,
		MpvPID:     pid,
		MpvSocket:  fakeSock,
		RPCNetwork: "tcp",
		RPCAddr:    strings.TrimPrefix(srv.URL, "http://"),
		Extensions: []runtimehub.ExtensionDecl{{PluginID: "demo-ext", DisplayName: "Demo"}},
		StartedAt:  started,
	}); err != nil {
		t.Fatal(err)
	}

	live, err := runtimehub.ListLive(context.Background(), rtDir)
	if err != nil {
		t.Fatalf("ListLive error: %v", err)
	}
	if len(live) != 1 || live[0].InstanceID != extID {
		t.Fatalf("expected ListLive to deduplicate same MpvPID keeping rich extension %q, got %+v", extID, live)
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
