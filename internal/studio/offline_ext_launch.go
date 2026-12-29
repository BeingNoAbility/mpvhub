package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/procguard"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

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

func matchOwnedAdminFile(lp registry.LockedPackage, ae *registry.AdminEntrySpec) *registry.OwnedFile {
	for i := range lp.Files {
		f := &lp.Files[i]
		switch ae.Kind {
		case "binary":
			if (f.Path == ae.Path || (runtime.GOOS == "windows" && f.Path == ae.Path+".exe")) && f.Executable {
				return f
			}
		case "python":
			if f.Path == ae.Path && strings.HasSuffix(f.Path, ".py") {
				return f
			}
		}
	}
	return nil
}

func resolveVerifiedScriptPath(canonCfgDir, relPath string) (string, error) {
	rawPath := filepath.Join(canonCfgDir, filepath.FromSlash(relPath))
	resolvedPath, err := filepath.EvalSymlinks(rawPath)
	if err != nil {
		return "", &offlineExtError{
			Status:  http.StatusNotFound,
			Code:    "entry_missing",
			Message: "offline admin entry file is missing on disk",
			Detail:  err.Error(),
		}
	}
	st, err := os.Stat(resolvedPath)
	if err != nil || st.IsDir() || !st.Mode().IsRegular() {
		return "", &offlineExtError{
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
		return "", &offlineExtError{
			Status:  http.StatusForbidden,
			Code:    "symlink_escape",
			Message: "offline admin entry escapes mpv scripts directory",
		}
	}
	return resolvedPath, nil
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

	matched := matchOwnedAdminFile(lp, ae)
	if matched == nil {
		return verifiedAdminTarget{}, &offlineExtError{
			Status:  http.StatusForbidden,
			Code:    "entry_not_owned",
			Message: "offline admin entry does not match an installed package file",
		}
	}

	resolvedPath, err := resolveVerifiedScriptPath(canonCfgDir, matched.Path)
	if err != nil {
		return verifiedAdminTarget{}, err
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

func readReadyFileSafe(path string) ([]byte, error) {
	if runtime.GOOS != "windows" {
		st, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return nil, fmt.Errorf("ready file %q is not a regular non-symlink file", path)
		}
	}
	//nolint:gosec // G304: ready file path is created inside private runtimeDir
	return os.ReadFile(path)
}

func buildOfflineLaunchCmd(ctx context.Context, target verifiedAdminTarget) (string, []string, error) {
	if target.kind == "python" {
		pyBin, pyPrefix, ok := mpvenv.DiscoverPython3Context(ctx)
		if !ok {
			return "", nil, &offlineExtError{
				Status:  http.StatusServiceUnavailable,
				Code:    "missing_runtime",
				Runtime: "python3",
				Message: "Python 3 runtime is required for offline settings of this extension",
			}
		}
		// Strict -I (isolated mode: ignores PYTHONPATH/cwd) + -B (prevents __pycache__/*.pyc orphan pollution on uninstall).
		args := append(append([]string(nil), pyPrefix...), "-I", "-B", target.absPath, "--admin-only")
		return pyBin, args, nil
	}
	return target.absPath, []string{"--admin-only"}, nil
}

func waitForOfflineReadyFile(ctx context.Context, readyPath string, childDone <-chan struct{}, waitErr *error, stderrBuf *boundedBuffer, readyTimeout time.Duration) (offlineReadyPayload, error) {
	if readyTimeout <= 0 {
		readyTimeout = offlineExtReadyTimeout
	}
	deadline := time.Now().Add(readyTimeout)
	for {
		if raw, rerr := readReadyFileSafe(readyPath); rerr == nil && len(strings.TrimSpace(string(raw))) > 0 {
			var parsed offlineReadyPayload
			if jerr := json.Unmarshal(raw, &parsed); jerr == nil && parsed.RPCNetwork != "" && parsed.RPCAddr != "" {
				return parsed, nil
			}
		}
		select {
		case <-childDone:
			detail := stderrBuf.String()
			if detail == "" && waitErr != nil && *waitErr != nil {
				detail = (*waitErr).Error()
			}
			code := "start_failed"
			if runtime.GOOS == "darwin" && strings.Contains(strings.ToLower(detail), "killed") {
				code = "quarantine_blocked"
			}
			return offlineReadyPayload{}, &offlineExtError{
				Status:  http.StatusBadGateway,
				Code:    code,
				Message: "extension exited before becoming ready for offline settings",
				Detail:  detail,
			}
		case <-ctx.Done():
			return offlineReadyPayload{}, ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return offlineReadyPayload{}, &offlineExtError{
				Status:  http.StatusGatewayTimeout,
				Code:    "start_timeout",
				Message: "timed out waiting for extension offline settings helper to start",
				Detail:  stderrBuf.String(),
			}
		}
	}
}

func probeOfflineHealth(ctx context.Context, client *http.Client, rtDir string, rec runtimehub.InstanceRecord, childDone <-chan struct{}, stderrBuf *boundedBuffer) (*runtimehub.HealthResponse, error) {
	healthDeadline := time.Now().Add(3 * time.Second)
	var lastHealthErr error
	for {
		h, herr := runtimehub.ProbeHealth(ctx, client, rtDir, rec)
		if herr == nil {
			cp := h
			return &cp, nil
		}
		lastHealthErr = herr
		if time.Now().After(healthDeadline) {
			break
		}
		select {
		case <-childDone:
			return nil, &offlineExtError{
				Status:  http.StatusBadGateway,
				Code:    "start_failed",
				Message: "extension exited before /ext/v1/health became ready",
				Detail:  stderrBuf.String(),
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}
	return nil, &offlineExtError{
		Status:  http.StatusBadGateway,
		Code:    "health_failed",
		Message: "extension offline helper failed /ext/v1/health check",
		Detail:  fmt.Sprintf("%v", lastHealthErr),
	}
}

func selectVerifiedOfflineDecl(health *runtimehub.HealthResponse, pkgID string, target verifiedAdminTarget) (*runtimehub.ExtensionDecl, error) {
	var matchedDecl *runtimehub.ExtensionDecl
	for i := range health.Extensions {
		if health.Extensions[i].PluginID == pkgID {
			cp := health.Extensions[i]
			matchedDecl = &cp
			break
		}
	}
	if matchedDecl == nil || !matchedDecl.Capabilities.AdminSchema {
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
		return nil, &offlineExtError{
			Status:  http.StatusForbidden,
			Code:    "config_file_mismatch",
			Message: "extension reported a configFile that does not match its signed manifest",
		}
	}
	if target.expectedConfigMode == "0600" {
		matchedDecl.ConfigMode = "0600"
	}
	return matchedDecl, nil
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

	bin, args, err := buildOfflineLaunchCmd(ctx, target)
	if err != nil {
		return nil, err
	}

	instanceID := "offline-" + runtimehub.NewID(6)
	rpcSecret := runtimehub.NewID(32)
	startedAt := time.Now().UnixMilli()

	// Do NOT pre-create empty readyPath: on Windows, polling os.ReadFile against an existing
	// empty file opens it without FILE_SHARE_DELETE and triggers ERROR_ACCESS_DENIED during
	// the child's atomic os.replace(tmp, readyPath).
	readyPath := filepath.Join(rtDir, "offline-ready-"+instanceID+".json")

	//nolint:gosec // G204: bin and args verified by verifyOfflineAdminEntry (SHA-256 + scripts root)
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

	if startErr := cmd.Start(); startErr != nil {
		_ = os.Remove(readyPath)
		if stdinR != nil {
			_ = stdinR.Close()
		}
		if stdinW != nil {
			_ = stdinW.Close()
		}
		code := "start_failed"
		if runtime.GOOS == "darwin" && (strings.Contains(strings.ToLower(startErr.Error()), "permission") || strings.Contains(strings.ToLower(startErr.Error()), "killed")) {
			code = "quarantine_blocked"
		}
		return nil, &offlineExtError{
			Status:  http.StatusServiceUnavailable,
			Code:    code,
			Message: "failed to start extension offline settings helper",
			Detail:  startErr.Error(),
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
	ready, err := waitForOfflineReadyFile(ctx, readyPath, childDone, &waitErr, stderrBuf, m.readyTimeout)
	if err != nil {
		ent.stop()
		return nil, err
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
	if trErr := runtimehub.ValidateRPCTransport(rtDir, rec.RPCNetwork, rec.RPCAddr, rec.RPCSecret); trErr != nil {
		ent.stop()
		return nil, &offlineExtError{
			Status:  http.StatusBadGateway,
			Code:    "invalid_transport",
			Message: "extension reported an unsafe local RPC endpoint",
			Detail:  trErr.Error(),
		}
	}
	// Assign service & pooled RPC client immediately so ent.stop() cleans up unix sockets and idle connections on failure.
	ent.service = rec
	ent.client = runtimehub.NewRPCClient(rec, 12*time.Second)

	// Probe GET /ext/v1/health to obtain the extension's authoritative ExtensionDecl.
	health, err := probeOfflineHealth(ctx, ent.client, rtDir, rec, childDone, stderrBuf)
	if err != nil {
		ent.stop()
		return nil, err
	}
	matchedDecl, err := selectVerifiedOfflineDecl(health, pkgID, target)
	if err != nil {
		ent.stop()
		return nil, err
	}

	ent.decl = *matchedDecl
	return ent, nil
}
