package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/procguard"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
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

		if call, waiting := m.inflight[pkgID]; waiting {
			m.mu.Unlock()
			select {
			case <-call.done:
				if call.err != nil {
					return nil, nil, call.err
				}
				continue
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}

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
		m.mu.Unlock()

		go func() {
			defer cancel()
			defer close(call.done)

			ent, launchErr := m.launchEntry(launchCtx, pkgID, canonDir, resolved)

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
					if len(m.entries) >= m.maxConcurrent {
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
						if oldestID != "" {
							evicted = m.entries[oldestID]
							delete(m.entries, oldestID)
						}
					}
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
		}()

		select {
		case <-call.done:
			if call.err != nil {
				return nil, nil, call.err
			}
			// Loop back to re-check under lock and increment inFlight cleanly.
			continue
		case <-ctx.Done():
			return nil, nil, ctx.Err()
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

type verifiedAdminTarget struct {
	kind               string
	absPath            string
	sha256             string
	expectedConfigFile string
	expectedConfigMode string
}

func normExtConfigRel(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean(p)), "./")
}

// verifyOfflineAdminEntry enforces the 4 pre-exec security gates:
// 1. Package exists in lockfile, status == "enabled", and declares extension.adminEntry.
// 2. Entry path strictly matches an owned file in lp.Files (binary requires Executable==true; python requires .py).
// 3. EvalSymlinks proves the target is a regular file strictly inside <mpvConfigDir>/scripts/.
// 4. For non-local-dev packages, current disk SHA-256 strictly matches the recorded lockfile SHA-256.
func verifyOfflineAdminEntry(pkgID, canonCfgDir string) (verifiedAdminTarget, error) {
	lf := registry.LoadLockfile(canonCfgDir)
	lp, ok := lf.Packages[pkgID]
	if !ok {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusNotFound,
			Code:    "package_not_installed",
			Message: "plugin is not installed",
		}
	}
	if lp.Status != "enabled" {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusConflict,
			Code:    "package_disabled",
			Message: "plugin is currently disabled; enable it before editing settings",
		}
	}
	if lp.Extension == nil || lp.Extension.AdminEntry == nil {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusNotFound,
			Code:    "offline_unsupported",
			Message: "this extension does not declare offline admin settings support",
		}
	}
	ae := lp.Extension.AdminEntry
	if ae.Kind != "binary" && ae.Kind != "python" {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusBadRequest,
			Code:    "invalid_admin_entry",
			Message: "unsupported offline admin entry kind",
		}
	}
	if !strings.HasPrefix(ae.Path, "scripts/") || strings.Contains(ae.Path, "..") || strings.ContainsAny(ae.Path, "\\\r\n\t ") {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusForbidden,
			Code:    "invalid_admin_entry",
			Message: "invalid offline admin entry path",
		}
	}

	var matched *registry.OwnedFile
	for i := range lp.Files {
		f := &lp.Files[i]
		if ae.Kind == "binary" {
			if (f.Path == ae.Path || (runtime.GOOS == "windows" && f.Path == ae.Path+".exe")) && f.Executable {
				matched = f
				break
			}
		} else if ae.Kind == "python" {
			if f.Path == ae.Path && strings.HasSuffix(f.Path, ".py") {
				matched = f
				break
			}
		}
	}
	if matched == nil {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusForbidden,
			Code:    "entry_not_owned",
			Message: "offline admin entry does not match an installed package file",
		}
	}

	rawPath := filepath.Join(canonCfgDir, filepath.FromSlash(matched.Path))
	resolvedPath, err := filepath.EvalSymlinks(rawPath)
	if err != nil {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusNotFound,
			Code:    "entry_missing",
			Message: "offline admin entry file is missing on disk",
			Detail:  err.Error(),
		}
	}
	st, err := os.Stat(resolvedPath)
	if err != nil || st.IsDir() || !st.Mode().IsRegular() {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusForbidden,
			Code:    "entry_not_regular",
			Message: "offline admin entry is not a regular file",
		}
	}

	scriptsRoot := filepath.Join(canonCfgDir, "scripts")
	resolvedScriptsRoot, err := filepath.EvalSymlinks(scriptsRoot)
	if err != nil {
		resolvedScriptsRoot = filepath.Clean(scriptsRoot)
	}
	rel, err := filepath.Rel(resolvedScriptsRoot, resolvedPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusForbidden,
			Code:    "symlink_escape",
			Message: "offline admin entry escapes mpv scripts directory",
		}
	}

	diskHash, err := registry.HashFileSHA256(resolvedPath)
	if err != nil {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusInternalServerError,
			Code:    "hash_read_failed",
			Message: "failed to verify offline admin entry integrity",
			Detail:  err.Error(),
		}
	}
	if lp.SourceID != "local-dev" && (matched.SHA256 == "" || !strings.EqualFold(diskHash, matched.SHA256)) {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusForbidden,
			Code:    "hash_mismatch",
			Message: "extension file was modified outside mpvhub and failed SHA-256 verification",
		}
	}

	return verifiedAdminTarget{
		kind:               ae.Kind,
		absPath:            resolvedPath,
		sha256:             diskHash,
		expectedConfigFile: lp.Extension.ConfigFile,
		expectedConfigMode: lp.Extension.ConfigMode,
	}, nil
}

// discoverPythonCommand locates a genuine Python 3 interpreter, skipping Windows Microsoft Store
// App Execution Alias stubs under \Microsoft\WindowsApps\.
func discoverPythonCommand(ctx context.Context) (string, []string, error) {
	type cand struct {
		bin  string
		args []string
	}
	var cands []cand
	if envBin := strings.TrimSpace(os.Getenv("MPVHUB_PYTHON_BIN")); envBin != "" {
		cands = append(cands, cand{bin: envBin})
	}
	if runtime.GOOS == "windows" {
		cands = append(cands,
			cand{bin: "py", args: []string{"-3"}},
			cand{bin: "python"},
			cand{bin: "python3"},
		)
	} else {
		cands = append(cands,
			cand{bin: "python3"},
			cand{bin: "python"},
		)
	}
	for _, c := range cands {
		resolved, err := exec.LookPath(c.bin)
		if err != nil {
			continue
		}
		if runtime.GOOS == "windows" {
			low := strings.ToLower(filepath.Clean(resolved))
			if strings.Contains(low, `\microsoft\windowsapps\`) {
				continue
			}
		}
		pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		checkArgs := append(append([]string(nil), c.args...), "--version")
		cmd := exec.CommandContext(pctx, resolved, checkArgs...)
		procguard.Prepare(cmd)
		out, cerr := cmd.CombinedOutput()
		cancel()
		if cerr == nil && strings.Contains(strings.ToLower(string(out)), "python 3.") {
			return resolved, c.args, nil
		}
	}
	return "", nil, errors.New("python3 not found")
}

func (m *offlineExtManager) launchEntry(ctx context.Context, pkgID, canonCfgDir string, target verifiedAdminTarget) (*offlineExtEntry, error) {
	rtDir := m.srv.runtimeDir
	if rtDir == "" {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			return nil, &offlineExtError{Status: http.StatusInternalServerError, Code: "runtime_dir_failed", Message: "failed to prepare runtime directory", Detail: err.Error()}
		}
	}

	var bin string
	var args []string
	if target.kind == "python" {
		pyBin, pyPrefix, perr := discoverPythonCommand(ctx)
		if perr != nil {
			return nil, &offlineExtError{
				Status:  http.StatusServiceUnavailable,
				Code:    "missing_runtime",
				Runtime: "python3",
				Message: "Python 3 runtime is required for offline settings of this extension",
			}
		}
		bin = pyBin
		// Strict -I (isolated mode: ignores PYTHONPATH/cwd) + -B (prevents __pycache__/*.pyc orphan pollution on uninstall).
		args = append(append([]string(nil), pyPrefix...), "-I", "-B", target.absPath, "--admin-only")
	} else {
		bin = target.absPath
		args = []string{"--admin-only"}
	}

	instanceID := "offline-" + runtimehub.NewID(6)
	rpcSecret := runtimehub.NewID(32)
	startedAt := time.Now().UnixMilli()

	readyPath := filepath.Join(rtDir, "offline-ready-"+instanceID+".json")
	rf, err := os.OpenFile(readyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, &offlineExtError{Status: http.StatusInternalServerError, Code: "ready_file_failed", Message: "failed to create ready handshake file", Detail: err.Error()}
	}
	_ = rf.Close()

	cmd := exec.Command(bin, args...)
	stdinR, stdinW, pipeErr := os.Pipe()
	if pipeErr == nil {
		cmd.Stdin = stdinR
	}
	stderrBuf := &boundedBuffer{max: 4096}
	cmd.Stderr = stderrBuf
	cmd.Env = append(os.Environ(),
		"MPVHUB_EXT_PROTOCOL="+runtimehub.ProtocolVersionV1,
		"MPVHUB_EXT_MODE=admin-only",
		"MPVHUB_EXT_SECRET="+rpcSecret,
		"MPVHUB_EXT_READY_FILE="+readyPath,
		"MPVHUB_INSTANCE_ID="+instanceID,
		"MPVHUB_STARTED_AT="+strconv.FormatInt(startedAt, 10),
		"MPVHUB_RUNTIME_DIR="+rtDir,
		"MPVHUB_MPV_PID=0",
		"MPVHUB_MPV_SOCKET=",
		"MPVHUB_MPV_CONFIG_DIR="+canonCfgDir,
		"PYTHONDONTWRITEBYTECODE=1",
	)
	procguard.Prepare(cmd)

	if err := cmd.Start(); err != nil {
		_ = os.Remove(readyPath)
		if stdinR != nil {
			_ = stdinR.Close()
		}
		if stdinW != nil {
			_ = stdinW.Close()
		}
		code := "start_failed"
		if runtime.GOOS == "darwin" && (strings.Contains(strings.ToLower(err.Error()), "permission") || strings.Contains(strings.ToLower(err.Error()), "killed")) {
			code = "quarantine_blocked"
		}
		return nil, &offlineExtError{
			Status:  http.StatusServiceUnavailable,
			Code:    code,
			Message: "failed to start extension offline settings helper",
			Detail:  err.Error(),
		}
	}
	if stdinR != nil {
		_ = stdinR.Close()
	}

	guard, _ := procguard.Attach(cmd)
	childDone := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(childDone)
	}()

	ent := &offlineExtEntry{
		srv:       m.srv,
		pkgID:     pkgID,
		cfgDir:    canonCfgDir,
		entryHash: target.sha256,
		cmd:       cmd,
		guard:     guard,
		stdinW:    stdinW,
		readyPath: readyPath,
		childDone: childDone,
		lastUsed:  time.Now(),
	}

	// Poll ready file up to m.readyTimeout (10s default to accommodate Windows AV cold scan).
	readyTimeout := m.readyTimeout
	if readyTimeout <= 0 {
		readyTimeout = offlineExtReadyTimeout
	}
	deadline := time.Now().Add(readyTimeout)
	var ready offlineReadyPayload
	for {
		if raw, rerr := os.ReadFile(readyPath); rerr == nil && len(strings.TrimSpace(string(raw))) > 0 {
			var parsed offlineReadyPayload
			if jerr := json.Unmarshal(raw, &parsed); jerr == nil && parsed.RPCNetwork != "" && parsed.RPCAddr != "" {
				ready = parsed
				break
			}
		}
		select {
		case <-childDone:
			ent.stop()
			detail := stderrBuf.String()
			if detail == "" && waitErr != nil {
				detail = waitErr.Error()
			}
			code := "start_failed"
			if runtime.GOOS == "darwin" && strings.Contains(strings.ToLower(detail), "killed") {
				code = "quarantine_blocked"
			}
			return nil, &offlineExtError{
				Status:  http.StatusBadGateway,
				Code:    code,
				Message: "extension exited before becoming ready for offline settings",
				Detail:  detail,
			}
		case <-ctx.Done():
			ent.stop()
			return nil, ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			ent.stop()
			return nil, &offlineExtError{
				Status:  http.StatusGatewayTimeout,
				Code:    "start_timeout",
				Message: "timed out waiting for extension offline settings helper to start",
				Detail:  stderrBuf.String(),
			}
		}
	}
	_ = os.Remove(readyPath)
	ent.readyPath = ""

	if ready.StartedAt > 0 {
		startedAt = ready.StartedAt
	}
	rec := runtimehub.InstanceRecord{
		InstanceID:   instanceID,
		Role:         "extension-offline",
		PID:          cmd.Process.Pid,
		MpvPID:       0,
		MpvSocket:    "",
		MpvConfigDir: canonCfgDir,
		RPCNetwork:   strings.TrimSpace(ready.RPCNetwork),
		RPCAddr:      strings.TrimSpace(ready.RPCAddr),
		RPCSecret:    rpcSecret,
		StartedAt:    startedAt,
	}
	if err := runtimehub.ValidateRPCTransport(rtDir, rec.RPCNetwork, rec.RPCAddr, rec.RPCSecret); err != nil {
		ent.stop()
		return nil, &offlineExtError{
			Status:  http.StatusBadGateway,
			Code:    "invalid_transport",
			Message: "extension reported an unsafe local RPC endpoint",
			Detail:  err.Error(),
		}
	}
	// Assign service & pooled RPC client immediately so ent.stop() cleans up unix sockets and idle connections on failure.
	ent.service = rec
	ent.client = runtimehub.NewRPCClient(rec, 12*time.Second)

	// Probe GET /ext/v1/health to obtain the extension's authoritative ExtensionDecl.
	healthDeadline := time.Now().Add(3 * time.Second)
	var health *runtimehub.HealthResponse
	var lastHealthErr error
	for {
		h, herr := runtimehub.ProbeHealth(ctx, ent.client, rtDir, rec)
		if herr == nil {
			cp := h
			health = &cp
			lastHealthErr = nil
			break
		}
		lastHealthErr = herr
		if time.Now().After(healthDeadline) {
			break
		}
		select {
		case <-childDone:
			ent.stop()
			return nil, &offlineExtError{
				Status:  http.StatusBadGateway,
				Code:    "start_failed",
				Message: "extension exited before /ext/v1/health became ready",
				Detail:  stderrBuf.String(),
			}
		case <-ctx.Done():
			ent.stop()
			return nil, ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}
	if lastHealthErr != nil || health == nil {
		ent.stop()
		return nil, &offlineExtError{
			Status:  http.StatusBadGateway,
			Code:    "health_failed",
			Message: "extension offline helper failed /ext/v1/health check",
			Detail:  fmt.Sprintf("%v", lastHealthErr),
		}
	}

	var matchedDecl *runtimehub.ExtensionDecl
	for i := range health.Extensions {
		if health.Extensions[i].PluginID == pkgID {
			cp := health.Extensions[i]
			matchedDecl = &cp
			break
		}
	}
	if matchedDecl == nil || !matchedDecl.Capabilities.AdminSchema {
		ent.stop()
		return nil, &offlineExtError{
			Status:  http.StatusBadGateway,
			Code:    "schema_unsupported",
			Message: "extension offline helper did not advertise adminSchema for " + pkgID,
		}
	}

	// Cross-check runtime configFile & configMode against signed lockfile manifest to prevent cross-plugin write or 0600 downgrade.
	expectedCfg := normExtConfigRel(target.expectedConfigFile)
	declCfg := normExtConfigRel(matchedDecl.ConfigFile)
	if declCfg != "" && (expectedCfg == "" || declCfg != expectedCfg) {
		ent.stop()
		return nil, &offlineExtError{
			Status:  http.StatusForbidden,
			Code:    "config_file_mismatch",
			Message: "extension reported a configFile that does not match its signed manifest",
		}
	}
	if target.expectedConfigMode == "0600" {
		matchedDecl.ConfigMode = "0600"
	}

	ent.decl = *matchedDecl
	return ent, nil
}
