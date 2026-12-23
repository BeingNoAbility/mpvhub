package ssehub

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type sseFrame struct {
	id    int64
	event string
	data  []byte
}

// Hub multiplexes read-only Server-Sent Events with monotonic IDs, boot ID,
// initial snapshot delivery on every connect/reconnect, and 20s heartbeats.
type Hub struct {
	bootID        string
	seq           atomic.Int64
	heartbeat     time.Duration
	snapshotFn    func() any
	onCountChange func(int)

	mu   sync.Mutex
	subs map[chan sseFrame]struct{}
}

func NewHub(snapshotFn func() any, onCountChange func(int)) *Hub {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return &Hub{
		bootID:        hex.EncodeToString(b),
		heartbeat:     20 * time.Second,
		snapshotFn:    snapshotFn,
		onCountChange: onCountChange,
		subs:          make(map[chan sseFrame]struct{}),
	}
}

func (h *Hub) BootID() string {
	return h.bootID
}

func (h *Hub) ActiveCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

func (h *Hub) Publish(event string, payload any) {
	id := h.seq.Add(1)
	raw, err := json.Marshal(map[string]any{
		"bootId":  h.bootID,
		"payload": payload,
	})
	if err != nil {
		return
	}
	frame := sseFrame{id: id, event: event, data: raw}
	h.mu.Lock()
	for ch := range h.subs {
		select {
		case ch <- frame:
		default:
			// Shed oldest frame for slow consumer rather than stalling broadcaster.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- frame:
			default:
			}
		}
	}
	h.mu.Unlock()
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := make(chan sseFrame, 32)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	count := len(h.subs)
	h.mu.Unlock()
	if h.onCountChange != nil {
		h.onCountChange(count)
	}
	defer func() {
		h.mu.Lock()
		delete(h.subs, ch)
		rem := len(h.subs)
		h.mu.Unlock()
		if h.onCountChange != nil {
			h.onCountChange(rem)
		}
	}()

	// Always emit initial full snapshot on connect/reconnect to prevent state drift.
	var snap any
	if h.snapshotFn != nil {
		snap = h.snapshotFn()
	}
	initID := h.seq.Add(1)
	if raw, err := json.Marshal(map[string]any{
		"bootId":  h.bootID,
		"payload": snap,
	}); err == nil {
		_, _ = fmt.Fprintf(w, "id: %d\nevent: snapshot\ndata: %s\n\n", initID, raw)
		flusher.Flush()
	}

	ticker := time.NewTicker(h.heartbeat)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-ch:
			_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", f.id, f.event, f.data)
			flusher.Flush()
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

// IdleController implements dual-threshold graceful auto-exit:
// 1) InitialTimeout (default 2m) if no Admin SSE client ever connects;
// 2) IdleTimeout (default 30s) once activeAdminSSE == 0 && !companionRunning &&
//    activeInFlightJobs == 0 && !sandboxPreviewActive.
type IdleController struct {
	mu                   sync.Mutex
	disabled             bool
	initialTimeout       time.Duration
	idleTimeout          time.Duration
	onShutdown           func(reason string)
	hasEverConnected     bool
	activeAdminSSE       int
	companionRunning     bool
	activeInFlightJobs   int
	sandboxPreviewActive bool
	timer                *time.Timer
	stopped              bool
}

func NewIdleController(initialTimeout, idleTimeout time.Duration, disabled bool, onShutdown func(reason string)) *IdleController {
	if initialTimeout <= 0 {
		initialTimeout = 2 * time.Minute
	}
	if idleTimeout <= 0 {
		idleTimeout = 30 * time.Second
	}
	c := &IdleController{
		disabled:       disabled,
		initialTimeout: initialTimeout,
		idleTimeout:    idleTimeout,
		onShutdown:     onShutdown,
	}
	c.mu.Lock()
	c.reconcileLocked()
	c.mu.Unlock()
	return c
}

func (c *IdleController) SetAdminSSECount(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.activeAdminSSE = n
	if n > 0 {
		c.hasEverConnected = true
	}
	c.reconcileLocked()
}

func (c *IdleController) SetCompanionRunning(running bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.companionRunning = running
	c.reconcileLocked()
}

func (c *IdleController) AddInFlightJob(delta int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.activeInFlightJobs += delta
	if c.activeInFlightJobs < 0 {
		c.activeInFlightJobs = 0
	}
	c.reconcileLocked()
}

func (c *IdleController) SetSandboxPreviewActive(active bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sandboxPreviewActive = active
	c.reconcileLocked()
}

// UpdateConfig updates the idle shutdown duration and disabled flag dynamically at runtime.
func (c *IdleController) UpdateConfig(idleTimeout time.Duration, disabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if idleTimeout > 0 {
		c.idleTimeout = idleTimeout
	}
	c.disabled = disabled
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.reconcileLocked()
}

func (c *IdleController) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

func (c *IdleController) isIdleLocked() bool {
	return c.activeAdminSSE == 0 && !c.companionRunning && c.activeInFlightJobs == 0 && !c.sandboxPreviewActive
}

func (c *IdleController) reconcileLocked() {
	if c.disabled || c.stopped {
		return
	}
	if !c.isIdleLocked() {
		if c.timer != nil {
			c.timer.Stop()
			c.timer = nil
		}
		return
	}
	if c.timer != nil {
		return
	}
	dur := c.idleTimeout
	reason := "idle_timeout"
	if !c.hasEverConnected {
		dur = c.initialTimeout
		reason = "initial_connect_timeout"
	}
	c.timer = time.AfterFunc(dur, func() {
		c.mu.Lock()
		if c.stopped || !c.isIdleLocked() {
			c.timer = nil
			c.mu.Unlock()
			return
		}
		cb := c.onShutdown
		c.stopped = true
		c.timer = nil
		c.mu.Unlock()
		if cb != nil {
			cb(reason)
		}
	})
}
