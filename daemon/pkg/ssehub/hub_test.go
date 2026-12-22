package ssehub_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeingNoAbility/uvu-mpv-plugin/daemon/pkg/ssehub"
)

func TestSSEInitialSnapshotAndBroadcast(t *testing.T) {
	hub := ssehub.NewHub(func() any {
		return map[string]string{"hello": "world"}
	}, nil)

	srv := httptest.NewServer(hub)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect sse: %v", err)
	}
	defer resp.Body.Close()

	buf := make([]byte, 4096)
	n, err := resp.Body.Read(buf)
	if err != nil {
		t.Fatalf("read initial snapshot: %v", err)
	}
	chunk := string(buf[:n])
	if !strings.Contains(chunk, "event: snapshot") || !strings.Contains(chunk, hub.BootID()) || !strings.Contains(chunk, `"hello":"world"`) {
		t.Fatalf("unexpected initial SSE frame:\n%s", chunk)
	}
}

func TestIdleControllerDualThresholdsAndFourConditions(t *testing.T) {
	// 1. Initial no-connect exit
	initialFired := make(chan string, 1)
	ic1 := ssehub.NewIdleController(40*time.Millisecond, 200*time.Millisecond, false, func(reason string) {
		initialFired <- reason
	})
	defer ic1.Stop()
	select {
	case reason := <-initialFired:
		if reason != "initial_connect_timeout" {
			t.Fatalf("want initial_connect_timeout, got %q", reason)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("initial connect timeout did not fire")
	}

	// 2. Active jobs / companion / sandbox preview block idle exit
	var fired atomic.Int32
	idleFired := make(chan string, 1)
	ic2 := ssehub.NewIdleController(200*time.Millisecond, 50*time.Millisecond, false, func(reason string) {
		fired.Add(1)
		idleFired <- reason
	})
	defer ic2.Stop()

	ic2.SetAdminSSECount(1)
	ic2.SetCompanionRunning(true)
	ic2.AddInFlightJob(1)
	ic2.SetSandboxPreviewActive(true)
	ic2.SetAdminSSECount(0)

	time.Sleep(100 * time.Millisecond)
	if fired.Load() != 0 {
		t.Fatal("idle exit fired while companion/job/sandbox were still active")
	}

	ic2.SetCompanionRunning(false)
	ic2.AddInFlightJob(-1)
	time.Sleep(80 * time.Millisecond)
	if fired.Load() != 0 {
		t.Fatal("idle exit fired while sandboxPreviewActive was still true")
	}

	ic2.SetSandboxPreviewActive(false)
	select {
	case reason := <-idleFired:
		if reason != "idle_timeout" {
			t.Fatalf("want idle_timeout, got %q", reason)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("idle exit did not fire after all 4 conditions cleared")
	}
}
