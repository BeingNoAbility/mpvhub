package mpvipc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestEnqueueEventShedsTimePosBeforeCriticalEvents(t *testing.T) {
	c := &Client{
		events: make(chan Event, 4),
		done:   make(chan struct{}),
	}

	c.enqueueEvent(Event{Event: "file-loaded"})
	c.enqueueEvent(Event{Event: "property-change", Name: "time-pos", Data: json.RawMessage(`1.0`)})
	c.enqueueEvent(Event{Event: "property-change", Name: "time-pos", Data: json.RawMessage(`2.0`)})
	c.enqueueEvent(Event{Event: "property-change", Name: "sid", Data: json.RawMessage(`1`)})

	// Buffer is now full (4/4). Incoming time-pos must be dropped immediately without evicting anything.
	c.enqueueEvent(Event{Event: "property-change", Name: "time-pos", Data: json.RawMessage(`3.0`)})

	// Incoming critical user-data/plugin-cmd MUST shed queued time-pos events and preserve FIFO of critical events.
	c.enqueueEvent(Event{Event: "property-change", Name: "user-data/plugin-cmd", Data: json.RawMessage(`"toggle_overlay"`)})

	var got []string
	for len(c.events) > 0 {
		ev := <-c.events
		key := ev.Event
		if ev.Name != "" {
			key += ":" + ev.Name
		}
		got = append(got, key)
	}

	want := []string{
		"file-loaded",
		"property-change:sid",
		"property-change:user-data/plugin-cmd",
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected queued events: got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event[%d] mismatch: got=%v want=%v", i, got, want)
		}
	}
}

func TestEnqueueEventDropsOldestWhenAllEventsCritical(t *testing.T) {
	c := &Client{
		events: make(chan Event, 2),
		done:   make(chan struct{}),
	}

	c.enqueueEvent(Event{Event: "file-loaded"})
	c.enqueueEvent(Event{Event: "property-change", Name: "sid", Data: json.RawMessage(`1`)})
	c.enqueueEvent(Event{Event: "property-change", Name: "user-data/plugin-cmd", Data: json.RawMessage(`"esc"`)})

	ev1 := <-c.events
	ev2 := <-c.events
	if ev1.Name != "sid" || ev2.Name != "user-data/plugin-cmd" {
		t.Fatalf("expected oldest critical event dropped on full critical buffer, got %+v, %+v", ev1, ev2)
	}
}

func TestDialSocketConcurrentReadWriteCloseStress(t *testing.T) {
	const iterations = 25

	var dialAddr func(i int) string
	if runtime.GOOS == "windows" {
		pipeBase := fmt.Sprintf("mpvhub-ipc-stress-%d-%d", os.Getpid(), time.Now().UnixNano())
		psScript := fmt.Sprintf(`
$ErrorActionPreference = 'SilentlyContinue'
$base = '%s'
for ($i = 0; $i -lt %d; $i++) {
  $p = New-Object System.IO.Pipes.NamedPipeServerStream(($base + '-' + $i), [System.IO.Pipes.PipeDirection]::InOut, 1, [System.IO.Pipes.PipeTransmissionMode]::Byte, [System.IO.Pipes.PipeOptions]::Asynchronous)
  if ($i -eq 0) { [Console]::Out.WriteLine('READY'); [Console]::Out.Flush() }
  $p.WaitForConnection()
  $buf = New-Object byte[] 4096
  while ($p.IsConnected) {
    $ar = $p.BeginRead($buf, 0, $buf.Length, $null, $null)
    if (-not $ar.AsyncWaitHandle.WaitOne(150)) { break }
    $n = $p.EndRead($ar)
    if ($n -le 0) { break }
  }
  $p.Dispose()
}
`, pipeBase, iterations)
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psScript)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatalf("stdout pipe: %v", err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatalf("start pipe server: %v", err)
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
			if sc.Scan() && sc.Text() == "READY" {
				readyCh <- nil
				return
			}
			readyCh <- io.ErrUnexpectedEOF
		}()
		select {
		case err := <-readyCh:
			if err != nil {
				t.Fatalf("pipe server failed to become ready: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for Windows NamedPipeServerStream")
		}
		dialAddr = func(i int) string {
			return fmt.Sprintf(`\\.\pipe\%s-%d`, pipeBase, i)
		}
	} else {
		sockPath := filepath.Join(t.TempDir(), "mpv-stress.sock")
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			t.Fatalf("listen unix: %v", err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer func() { _ = conn.Close() }()
					_, _ = io.Copy(io.Discard, conn)
				}(c)
			}
		}()
		dialAddr = func(_ int) string { return sockPath }
	}

	payload := []byte("{\"command\":[\"get_property\",\"pause\"],\"request_id\":1}\n")
	for i := 0; i < iterations; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		conn, err := dialSocket(ctx, dialAddr(i))
		cancel()
		if err != nil {
			t.Fatalf("iter %d: dialSocket failed: %v", i, err)
		}

		var ioWG sync.WaitGroup
		ioWG.Add(2)
		go func() {
			defer ioWG.Done()
			buf := make([]byte, 256)
			for {
				if _, rerr := conn.Read(buf); rerr != nil {
					return
				}
			}
		}()
		go func() {
			defer ioWG.Done()
			for j := 0; j < 20; j++ {
				if _, werr := conn.Write(payload); werr != nil {
					return
				}
			}
		}()

		time.Sleep(time.Duration(i%4) * time.Millisecond)

		// Concurrent double Close() while Read/Write are actively in flight MUST NOT UAF or deadlock.
		var closeWG sync.WaitGroup
		closeWG.Add(2)
		go func() { defer closeWG.Done(); _ = conn.Close() }()
		go func() { defer closeWG.Done(); _ = conn.Close() }()

		done := make(chan struct{})
		go func() {
			closeWG.Wait()
			ioWG.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatalf("iter %d: deadlock/hang waiting for concurrent Read/Write/Close to finish", i)
		}
	}
}
