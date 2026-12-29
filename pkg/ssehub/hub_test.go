package ssehub_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/ssehub"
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
	defer func() { _ = resp.Body.Close() }()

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

func TestHubDisconnectAllTerminatesActiveStreamAndRemainsReusable(t *testing.T) {
	var lastCount atomic.Int64
	lastCount.Store(-1)
	hub := ssehub.NewHub(func() any {
		return map[string]string{"state": "ok"}
	}, func(n int) {
		lastCount.Store(int64(n))
	})

	srv := httptest.NewServer(hub)
	defer srv.Close()

	// 1. Connect active SSE client and read initial snapshot
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect sse: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	buf := make([]byte, 4096)
	n, err := resp.Body.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), "event: snapshot") {
		t.Fatalf("failed reading initial snapshot: n=%d err=%v", n, err)
	}
	if hub.ActiveCount() != 1 {
		t.Fatalf("expected ActiveCount=1, got %d", hub.ActiveCount())
	}

	// 2. DisconnectAll MUST terminate the live HTTP SSE stream immediately (EOF)
	eofCh := make(chan error, 1)
	go func(r io.Reader) {
		b := make([]byte, 256)
		for {
			_, rerr := r.Read(b)
			if rerr != nil {
				eofCh <- rerr
				return
			}
		}
	}(resp.Body)

	disconnected := hub.DisconnectAll()
	if disconnected != 1 {
		t.Fatalf("expected DisconnectAll() == 1, got %d", disconnected)
	}
	if hub.ActiveCount() != 0 || lastCount.Load() != 0 {
		t.Fatalf("expected ActiveCount=0 and onCountChange(0), got active=%d last=%d", hub.ActiveCount(), lastCount.Load())
	}
	select {
	case rerr := <-eofCh:
		if !errors.Is(rerr, io.EOF) {
			t.Fatalf("expected io.EOF after DisconnectAll, got %v", rerr)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("active SSE HTTP handler did not terminate promptly after DisconnectAll()")
	}

	// 3. Hub remains reusable for subsequent newly authenticated SSE clients
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	req2, _ := http.NewRequestWithContext(ctx2, http.MethodGet, srv.URL, nil)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("reconnect sse after DisconnectAll failed: %v", err)
	}
	defer func() { _ = resp2.Body.Close() }()
	n2, err := resp2.Body.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n2]), "event: snapshot") {
		t.Fatalf("reconnected client did not receive snapshot: n=%d err=%v", n2, err)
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
