package studio

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/procguard"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

const (
	offlineExtMaxConcurrent = 3
	offlineExtIdleTTL       = 150 * time.Second
	offlineExtReadyTimeout  = 10 * time.Second
	offlineExtReapInterval  = 30 * time.Second
)

// offlineExtError represents a structured, UI-friendly failure when launching or validating an offline L3 extension.
type offlineExtError struct {
	Status  int
	Code    string
	Message string
	Runtime string
	Detail  string
}

func (e *offlineExtError) Error() string {
	if e.Detail != "" {
		return e.Message + ": " + e.Detail
	}
	return e.Message
}

type offlineReadyPayload struct {
	RPCNetwork string `json:"rpcNetwork"`
	RPCAddr    string `json:"rpcAddr"`
	StartedAt  int64  `json:"startedAt,omitempty"`
}

type boundedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len() < b.max {
		rem := b.max - b.buf.Len()
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

type offlineExtEntry struct {
	srv        *Server
	pkgID      string
	cfgDir     string
	entryHash  string
	decl       runtimehub.ExtensionDecl
	service    runtimehub.InstanceRecord
	client     *http.Client
	cmd        *exec.Cmd
	guard      *procguard.Guard
	stdinW     *os.File
	readyPath  string
	childDone  chan struct{}
	lastUsed   time.Time
	inFlight   int
	closedOnce sync.Once
}

func (e *offlineExtEntry) isAlive() bool {
	if e == nil || e.childDone == nil {
		return false
	}
	select {
	case <-e.childDone:
		return false
	default:
		return true
	}
}

func (e *offlineExtEntry) stop() {
	if e == nil {
		return
	}
	e.closedOnce.Do(func() {
		if e.client != nil {
			e.client.CloseIdleConnections()
		}
		if e.srv != nil && e.service.InstanceID != "" {
			e.srv.clearExtSchemaSecrets(e.service.InstanceID, e.pkgID)
		}
		if e.readyPath != "" {
			//nolint:gosec // G703: readyPath is created inside private mpvhub runtime directory
			_ = os.Remove(e.readyPath)
		}
		if e.stdinW != nil {
			_ = e.stdinW.Close()
		}
		if e.guard != nil {
			e.guard.KillTree(e.childDone)
			e.guard.Close()
		}
		if e.service.RPCNetwork == "unix" && e.service.RPCAddr != "" {
			//nolint:gosec // G703: RPCAddr validated by ValidateRPCTransport inside private runtime directory
			_ = os.Remove(e.service.RPCAddr)
		}
	})
}

type offlineLaunchCall struct {
	done   chan struct{}
	cancel context.CancelFunc
	entry  *offlineExtEntry
	err    error
}

// offlineExtManager manages on-demand, isolated admin-only L3 extension processes when mpv is not running.
// Processes managed here NEVER register in <runtimeDir>/instances/*.json, ensuring zero leakage into
// Companion LAN views, WindowGroup aggregation, or `mpvhub ext-check`.
type offlineExtManager struct {
	srv           *Server
	mu            sync.Mutex
	closed        bool
	globalGen     uint64
	pkgGen        map[string]uint64
	paused        map[string]int
	entries       map[string]*offlineExtEntry
	inflight      map[string]*offlineLaunchCall
	maxConcurrent int
	idleTTL       time.Duration
	readyTimeout  time.Duration
	stopCh        chan struct{}
	stopOnce      sync.Once
}

func newOfflineExtManager(srv *Server) *offlineExtManager {
	m := &offlineExtManager{
		srv:           srv,
		pkgGen:        make(map[string]uint64),
		paused:        make(map[string]int),
		entries:       make(map[string]*offlineExtEntry),
		inflight:      make(map[string]*offlineLaunchCall),
		maxConcurrent: offlineExtMaxConcurrent,
		idleTTL:       offlineExtIdleTTL,
		readyTimeout:  offlineExtReadyTimeout,
		stopCh:        make(chan struct{}),
	}
	go m.reapLoop()
	return m
}

func (m *offlineExtManager) reapLoop() {
	ticker := time.NewTicker(offlineExtReapInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.reapIdle()
		}
	}
}

func (m *offlineExtManager) reapIdle() {
	now := time.Now()
	var toStop []*offlineExtEntry
	m.mu.Lock()
	for id, ent := range m.entries {
		if !ent.isAlive() || (ent.inFlight == 0 && now.Sub(ent.lastUsed) >= m.idleTTL) {
			delete(m.entries, id)
			toStop = append(toStop, ent)
		}
	}
	m.mu.Unlock()
	for _, ent := range toStop {
		ent.stop()
	}
}

// Pause blocks new offline launches for pkgIDs while an install/upgrade/disable/remove plan mutates disk.
// Call the returned resume callback via defer to lift the barrier.
func (m *offlineExtManager) Pause(pkgIDs []string) func() {
	if m == nil || len(pkgIDs) == 0 {
		return func() {}
	}
	uniq := make([]string, 0, len(pkgIDs))
	seen := make(map[string]bool, len(pkgIDs))
	for _, raw := range pkgIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return func() {}
	}
	m.mu.Lock()
	for _, id := range uniq {
		m.paused[id]++
	}
	m.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			for _, id := range uniq {
				if m.paused[id] <= 1 {
					delete(m.paused, id)
				} else {
					m.paused[id]--
				}
			}
			m.mu.Unlock()
		})
	}
}

// Stop immediately cancels any inflight launch and terminates/waits for any cached offline admin process
// belonging to pkgID. Must be called before upgrading, disabling, or removing a package to prevent Windows file locks.
func (m *offlineExtManager) Stop(pkgID string) {
	pkgID = strings.TrimSpace(pkgID)
	if m == nil || pkgID == "" {
		return
	}
	m.mu.Lock()
	m.pkgGen[pkgID]++
	ent := m.entries[pkgID]
	delete(m.entries, pkgID)
	call := m.inflight[pkgID]
	if call != nil && call.cancel != nil {
		call.cancel()
	}
	m.mu.Unlock()
	if call != nil {
		<-call.done
	}
	if ent != nil {
		ent.stop()
	}
}

// StopEntry terminates target only if it is still the active cached entry for pkgID,
// avoiding evicting a freshly relaunched healthy instance on a stale RPC error.
func (m *offlineExtManager) StopEntry(pkgID string, target *offlineExtEntry) {
	pkgID = strings.TrimSpace(pkgID)
	if m == nil || target == nil || pkgID == "" {
		return
	}
	m.mu.Lock()
	if m.entries[pkgID] != target {
		m.mu.Unlock()
		return
	}
	delete(m.entries, pkgID)
	m.mu.Unlock()
	target.stop()
}

// StopIfIdle terminates pkgID's offline process only if it has no in-flight HTTP requests
// (used when a live mpv window brings the same plugin online).
func (m *offlineExtManager) StopIfIdle(pkgID string) {
	pkgID = strings.TrimSpace(pkgID)
	if m == nil || pkgID == "" {
		return
	}
	m.mu.Lock()
	ent := m.entries[pkgID]
	if ent == nil || ent.inFlight > 0 {
		m.mu.Unlock()
		return
	}
	delete(m.entries, pkgID)
	m.mu.Unlock()
	ent.stop()
}

func (m *offlineExtManager) stopAll(markClosed bool) {
	if m == nil {
		return
	}
	var all []*offlineExtEntry
	var calls []*offlineLaunchCall
	m.mu.Lock()
	if markClosed {
		m.closed = true
	}
	m.globalGen++
	for id, ent := range m.entries {
		delete(m.entries, id)
		all = append(all, ent)
	}
	for _, call := range m.inflight {
		if call.cancel != nil {
			call.cancel()
		}
		calls = append(calls, call)
	}
	m.mu.Unlock()
	for _, call := range calls {
		<-call.done
	}
	for _, ent := range all {
		ent.stop()
	}
}

// StopAll cancels all inflight launches and terminates all cached offline admin processes.
func (m *offlineExtManager) StopAll() {
	m.stopAll(false)
}

// Close shuts down the reaper loop, rejects future launches, and waits for all offline admin processes to exit.
func (m *offlineExtManager) Close() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() { close(m.stopCh) })
	m.stopAll(true)
}

func (m *offlineExtManager) evictOldestIdleEntryLocked() *offlineExtEntry {
	if len(m.entries) < m.maxConcurrent {
		return nil
	}
	var oldestID string
	var oldestTime time.Time
	for id, cand := range m.entries {
		if cand.inFlight > 0 {
			continue
		}
		if oldestID == "" || cand.lastUsed.Before(oldestTime) {
			oldestID = id
			oldestTime = cand.lastUsed
		}
	}
	if oldestID == "" {
		return nil
	}
	evicted := m.entries[oldestID]
	delete(m.entries, oldestID)
	return evicted
}

func (m *offlineExtManager) completeInflightLaunch(pkgID string, call *offlineLaunchCall, gGen, pGen uint64, ent *offlineExtEntry, launchErr error) {
	var staleEnt *offlineExtEntry
	var evicted *offlineExtEntry
	m.mu.Lock()
	if m.inflight[pkgID] == call {
		delete(m.inflight, pkgID)
	}
	aborted := m.closed || m.globalGen != gGen || m.pkgGen[pkgID] != pGen || m.paused[pkgID] > 0
	if launchErr == nil && ent != nil {
		if aborted {
			staleEnt = ent
			ent = nil
			launchErr = context.Canceled
		} else {
			evicted = m.evictOldestIdleEntryLocked()
			ent.lastUsed = time.Now()
			m.entries[pkgID] = ent
		}
	} else if aborted && launchErr == nil {
		launchErr = context.Canceled
	}
	call.entry = ent
	call.err = launchErr
	m.mu.Unlock()

	// Stop stale or evicted entries BEFORE close(call.done) so Stop()/Close() return only
	// after every child process has fully exited and released OS file handles.
	if staleEnt != nil {
		staleEnt.stop()
	}
	if evicted != nil {
		evicted.stop()
	}
}

func (m *offlineExtManager) startInflightLaunchLocked(pkgID, canonDir string, resolved verifiedAdminTarget) *offlineLaunchCall {
	// Launch in a manager-scoped goroutine so cancelling one caller's HTTP context does not
	// abort a shared cold start for other waiters, while Stop/StopAll/Close cancel deterministically.
	baseCtx := m.srv.runCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	launchCtx, cancel := context.WithCancel(baseCtx)
	gGen := m.globalGen
	pGen := m.pkgGen[pkgID]
	call := &offlineLaunchCall{
		done:   make(chan struct{}),
		cancel: cancel,
	}
	m.inflight[pkgID] = call
	go func() {
		defer cancel()
		defer close(call.done)
		ent, launchErr := m.launchEntry(launchCtx, pkgID, canonDir, resolved)
		m.completeInflightLaunch(pkgID, call, gGen, pGen, ent, launchErr)
	}()
	return call
}

func waitForLaunchCall(ctx context.Context, call *offlineLaunchCall) error {
	select {
	case <-call.done:
		return call.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Acquire returns a verified, running offline admin-only extension entry for pkgID along with a release callback.
func (m *offlineExtManager) Acquire(ctx context.Context, pkgID, cfgDir string) (*offlineExtEntry, func(), error) {
	if m == nil {
		return nil, nil, &offlineExtError{Status: http.StatusServiceUnavailable, Code: "offline_unavailable", Message: "offline extension manager is unavailable"}
	}
	canonDir := canonicalConfigDir(cfgDir)
	if canonDir == "" {
		return nil, nil, &offlineExtError{Status: http.StatusBadRequest, Code: "missing_config_dir", Message: "mpv config directory is not configured"}
	}

	// Verify lockfile & 4-gate pre-exec security invariants BEFORE returning cached or launching new process.
	resolved, verr := verifyOfflineAdminEntry(pkgID, canonDir)
	if verr != nil {
		return nil, nil, verr
	}

	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, nil, context.Canceled
		}
		if m.paused[pkgID] > 0 {
			m.mu.Unlock()
			return nil, nil, &offlineExtError{
				Status:  http.StatusConflict,
				Code:    "package_busy",
				Message: "plugin is currently being updated, toggled, or removed; retry in a moment",
			}
		}
		if ent, ok := m.entries[pkgID]; ok {
			if ent.isAlive() && ent.cfgDir == canonDir && ent.entryHash == resolved.sha256 {
				ent.inFlight++
				ent.lastUsed = time.Now()
				m.mu.Unlock()
				return ent, m.releaseFunc(ent), nil
			}
			// Stale, dead, config-dir changed, or binary updated: evict and relaunch.
			delete(m.entries, pkgID)
			m.mu.Unlock()
			ent.stop()
			continue
		}

		call, waiting := m.inflight[pkgID]
		if !waiting {
			call = m.startInflightLaunchLocked(pkgID, canonDir, resolved)
		}
		m.mu.Unlock()

		if err := waitForLaunchCall(ctx, call); err != nil {
			return nil, nil, err
		}
	}
}

func (m *offlineExtManager) releaseFunc(ent *offlineExtEntry) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			if ent.inFlight > 0 {
				ent.inFlight--
			}
			ent.lastUsed = time.Now()
			m.mu.Unlock()
		})
	}
}
