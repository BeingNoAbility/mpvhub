package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/procguard"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

type extServeOptions struct {
	RuntimeDir        string
	MpvPID            int
	MpvSocket         string
	MpvConfigDir      string
	ReadyTimeout      time.Duration
	IPCConnectTimeout time.Duration
	Command           []string
}

type readyFilePayload struct {
	RPCNetwork string `json:"rpcNetwork"`
	RPCAddr    string `json:"rpcAddr"`
	StartedAt  int64  `json:"startedAt,omitempty"`
}

func normalizeMpvSocketForPlatform(sock string) string {
	s := strings.TrimSpace(sock)
	if s == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		return mpvipc.NormalizeWindowsPipeName(s)
	}
	return s
}

func runExtServe(args []string) {
	// Split at "--" so child command flags are never consumed by Go's flag parser.
	flagArgs := args
	var childCmd []string
	for i, a := range args {
		if a == "--" {
			flagArgs = args[:i]
			childCmd = args[i+1:]
			break
		}
	}

	fs := flag.NewFlagSet("ext-serve", flag.ExitOnError)
	runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
	mpvPID := fs.Int("mpv-pid", 0, "parent mpv process PID")
	mpvSocket := fs.String("mpv-socket", "", "parent mpv IPC socket or named pipe path")
	mpvConfigDir := fs.String("mpv-config-dir", "", "optional mpv config root (expanded ~~/)")
	readyTimeout := fs.Duration("ready-timeout", 10*time.Second, "max time to wait for child ready file and /ext/v1/health")
	_ = fs.Parse(flagArgs)

	if len(childCmd) == 0 {
		childCmd = fs.Args()
	}
	if len(childCmd) == 0 {
		fmt.Fprintf(os.Stderr, "usage: mpvhub ext-serve [--runtime-dir=...] --mpv-pid <pid> --mpv-socket <sock> [--mpv-config-dir <dir>] -- <cmd> [args...]\n")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := executeExtServe(ctx, extServeOptions{
		RuntimeDir:   strings.TrimSpace(*runtimeDir),
		MpvPID:       *mpvPID,
		MpvSocket:    normalizeMpvSocketForPlatform(*mpvSocket),
		MpvConfigDir: strings.TrimSpace(*mpvConfigDir),
		ReadyTimeout: *readyTimeout,
		Command:      childCmd,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub ext-serve: %v\n", err)
		os.Exit(1)
	}
}

func isBarePythonCommand(bin string) (string, bool) {
	b := strings.TrimSpace(bin)
	if b == "" || strings.ContainsAny(b, `/\`) {
		return "", false
	}
	low := strings.ToLower(strings.TrimSuffix(b, ".exe"))
	switch low {
	case "python", "python3", "py":
		return low, true
	default:
		return "", false
	}
}

func parseShortPythonFlags(arg string) (hasI, hasB, nonScript bool) {
	for j := 1; j < len(arg); j++ {
		switch arg[j] {
		case 'c', 'm':
			return hasI, hasB, true
		case 'W', 'X':
			return hasI, hasB, false
		case 'I':
			hasI = true
		case 'B':
			hasB = true
		}
	}
	return hasI, hasB, false
}

func inspectPythonArgs(args []string) (hasI, hasB, isPyScript bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if i+1 < len(args) {
				isPyScript = strings.HasSuffix(strings.ToLower(args[i+1]), ".py")
			}
			return hasI, hasB, isPyScript
		}
		if a == "-c" || a == "-m" {
			return hasI, hasB, false
		}
		if !strings.HasPrefix(a, "-") || len(a) == 1 {
			return hasI, hasB, strings.HasSuffix(strings.ToLower(a), ".py")
		}
		if a == "-W" || a == "-X" || a == "--check-hash-based-pycs" {
			i++
			continue
		}
		if !strings.HasPrefix(a, "--") {
			fi, fb, nonScript := parseShortPythonFlags(a)
			hasI = hasI || fi
			hasB = hasB || fb
			if nonScript {
				return hasI, hasB, false
			}
		}
	}
	return hasI, hasB, false
}

// resolveExtServeCommand resolves bare python/python3/py commands through mpvenv.DiscoverPython3Context
// (skipping WindowsApps stubs) and injects -I -B ONLY when launching a .py script and not already passed.
func resolveExtServeCommand(ctx context.Context, command []string) (string, []string, error) {
	if len(command) == 0 {
		return "", nil, errors.New("missing child command")
	}
	lowPy, isPy := isBarePythonCommand(command[0])
	if !isPy {
		return command[0], append([]string(nil), command[1:]...), nil
	}
	pyBin, pyPrefix, ok := mpvenv.DiscoverPython3Context(ctx)
	if !ok {
		return "", nil, fmt.Errorf("python 3 interpreter not found for %q", command[0])
	}
	rest := append([]string(nil), command[1:]...)
	if lowPy == "py" && len(rest) > 0 && rest[0] == "-3" {
		rest = rest[1:]
	}
	hasI, hasB, isPyScript := inspectPythonArgs(rest)
	finalArgs := make([]string, 0, len(pyPrefix)+2+len(rest))
	finalArgs = append(finalArgs, pyPrefix...)
	if isPyScript {
		if !hasI {
			finalArgs = append(finalArgs, "-I")
		}
		if !hasB {
			finalArgs = append(finalArgs, "-B")
		}
	}
	finalArgs = append(finalArgs, rest...)
	return pyBin, finalArgs, nil
}

func readExtReadyFileSafe(path string) ([]byte, error) {
	if runtime.GOOS != "windows" {
		st, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return nil, fmt.Errorf("ready file %q is not a regular non-symlink file", path)
		}
	}
	//nolint:gosec // G304: ready file path is created inside private mpvhub runtime directory
	return os.ReadFile(path)
}

func prepareExtServeRuntimeDir(rtDir string) (string, error) {
	if rtDir == "" {
		return runtimehub.EnsureRuntimeDir()
	}
	if err := os.MkdirAll(rtDir, 0o700); err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" {
		//nolint:gosec // G302: runtime directory intentionally uses 0700 owner-only mode
		_ = os.Chmod(rtDir, 0o700)
	}
	return rtDir, nil
}

func startExtServeChild(
	ctx context.Context,
	opts extServeOptions,
	rtDir, instanceID, rpcSecret, readyPath string,
	startedAt int64,
) (*os.File, *procguard.Guard, <-chan error, error) {
	cmdBin, cmdArgs, err := resolveExtServeCommand(ctx, opts.Command)
	if err != nil {
		return nil, nil, nil, err
	}
	//nolint:gosec // G204: ext-serve explicitly supervises the configured extension command
	cmd := exec.Command(cmdBin, cmdArgs...)
	// Never let the grandchild inherit mpv's raw stdout/stderr pipe FDs directly (which could block mpv quit if
	// a plugin launches ext-serve with detach=false on POSIX); forward stderr via a lightweight Go pipe instead,
	// and hold a dedicated stdin pipe open so children on any OS can detect supervisor death via stdin EOF.
	stdinR, stdinW, pipeErr := os.Pipe()
	if pipeErr == nil {
		cmd.Stdin = stdinR
	}
	stderrPipe, stderrErr := cmd.StderrPipe()
	cmd.Env = append(os.Environ(),
		"MPVHUB_EXT_PROTOCOL="+runtimehub.ProtocolVersionV1,
		"MPVHUB_EXT_SECRET="+rpcSecret,
		"MPVHUB_EXT_READY_FILE="+readyPath,
		"MPVHUB_INSTANCE_ID="+instanceID,
		"MPVHUB_STARTED_AT="+strconv.FormatInt(startedAt, 10),
		"MPVHUB_RUNTIME_DIR="+rtDir,
		"MPVHUB_MPV_PID="+strconv.Itoa(opts.MpvPID),
		"MPVHUB_MPV_SOCKET="+opts.MpvSocket,
		"MPVHUB_MPV_CONFIG_DIR="+opts.MpvConfigDir,
		"PYTHONDONTWRITEBYTECODE=1",
	)
	procguard.Prepare(cmd)

	if err := cmd.Start(); err != nil {
		if stdinR != nil {
			_ = stdinR.Close()
		}
		if stdinW != nil {
			_ = stdinW.Close()
		}
		return nil, nil, nil, fmt.Errorf("start extension command %q: %w", opts.Command[0], err)
	}
	if stdinR != nil {
		_ = stdinR.Close()
	}
	if stderrErr == nil && stderrPipe != nil {
		go func() {
			_, _ = io.Copy(os.Stderr, stderrPipe)
		}()
	}
	guard, _ := procguard.Attach(cmd)
	childDone := make(chan error, 1)
	go func() {
		childDone <- cmd.Wait()
		close(childDone)
	}()
	return stdinW, guard, childDone, nil
}

func startExtServeIPCWatchdog(
	ctx context.Context,
	cancel context.CancelFunc,
	opts extServeOptions,
	ipcConnectTimeout time.Duration,
) func() {
	var ipcClient atomic.Pointer[mpvipc.Client]
	ipcDone := make(chan struct{})
	var closeIPCOnce sync.Once
	closeIPCDone := func() {
		closeIPCOnce.Do(func() { close(ipcDone) })
	}
	go func() {
		if opts.MpvSocket == "" {
			return
		}
		connectExtServeIPC(ctx, opts, ipcConnectTimeout, &ipcClient, closeIPCDone)
	}()
	if opts.MpvPID > 0 || opts.MpvSocket != "" {
		go watchdog.Monitor(ctx, cancel, ipcDone, opts.MpvPID, 250*time.Millisecond)
	}
	return func() {
		if cl := ipcClient.Swap(nil); cl != nil {
			cl.Close()
		}
	}
}

func connectExtServeIPC(
	ctx context.Context,
	opts extServeOptions,
	ipcConnectTimeout time.Duration,
	ipcClient *atomic.Pointer[mpvipc.Client],
	closeIPCDone func(),
) {
	deadline := time.Now().Add(ipcConnectTimeout)
	backoff := 100 * time.Millisecond
	for time.Now().Before(deadline) && ctx.Err() == nil {
		attemptTimeout := min(time.Until(deadline), 1*time.Second)
		if attemptTimeout <= 0 {
			break
		}
		cctx, ccancel := context.WithTimeout(ctx, attemptTimeout)
		cl, cerr := mpvipc.Connect(cctx, opts.MpvSocket)
		ccancel()
		if cerr == nil {
			if ctx.Err() != nil {
				cl.Close()
				return
			}
			ipcClient.Store(cl)
			if ctx.Err() != nil {
				if prev := ipcClient.Swap(nil); prev != nil {
					prev.Close()
				}
				return
			}
			<-cl.Done()
			closeIPCDone()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}
	// If MpvPID == 0 and IPC never connected within ipcConnectTimeout, signal ipcDone
	// so watchdog.Monitor cancels ctx instead of hanging forever without a parent PID.
	if opts.MpvPID <= 0 && ctx.Err() == nil {
		closeIPCDone()
	}
}

func waitForExtReadyFile(
	ctx context.Context,
	readyPath string,
	readyTimeout time.Duration,
	childDone <-chan error,
) (readyFilePayload, bool, error) {
	readyDeadline := time.Now().Add(readyTimeout)
	for {
		if raw, rerr := readExtReadyFileSafe(readyPath); rerr == nil && len(strings.TrimSpace(string(raw))) > 0 {
			var parsed readyFilePayload
			if jerr := json.Unmarshal(raw, &parsed); jerr == nil && parsed.RPCNetwork != "" && parsed.RPCAddr != "" {
				return parsed, false, nil
			}
		}
		select {
		case cerr := <-childDone:
			if cerr != nil {
				return readyFilePayload{}, false, fmt.Errorf("extension exited before writing ready file: %w", cerr)
			}
			return readyFilePayload{}, false, errors.New("extension exited before writing ready file")
		case <-ctx.Done():
			return readyFilePayload{}, true, nil
		case <-time.After(40 * time.Millisecond):
		}
		if time.Now().After(readyDeadline) {
			return readyFilePayload{}, false, fmt.Errorf("timed out after %v waiting for ready file %s", readyTimeout, readyPath)
		}
	}
}

func waitForExtHealth(
	ctx context.Context,
	rtDir string,
	rec runtimehub.InstanceRecord,
	childDone <-chan error,
) (bool, error) {
	healthDeadline := time.Now().Add(3 * time.Second)
	var lastHealthErr error
	for {
		_, herr := runtimehub.ProbeHealth(ctx, nil, rtDir, rec)
		if herr == nil {
			return false, nil
		}
		lastHealthErr = herr
		if time.Now().After(healthDeadline) {
			break
		}
		select {
		case cerr := <-childDone:
			if cerr != nil {
				return false, fmt.Errorf("extension exited before /ext/v1/health became ready: %w", cerr)
			}
			return false, errors.New("extension exited before /ext/v1/health became ready")
		case <-ctx.Done():
			return true, nil
		case <-time.After(60 * time.Millisecond):
		}
	}
	return false, fmt.Errorf("extension failed /ext/v1/health check: %w", lastHealthErr)
}

func executeExtServe(parentCtx context.Context, opts extServeOptions) error {
	if len(opts.Command) == 0 {
		return errors.New("missing child command")
	}
	rtDir, err := prepareExtServeRuntimeDir(opts.RuntimeDir)
	if err != nil {
		return err
	}
	readyTimeout := opts.ReadyTimeout
	if readyTimeout <= 0 {
		readyTimeout = 10 * time.Second
	}
	ipcConnectTimeout := opts.IPCConnectTimeout
	if ipcConnectTimeout <= 0 {
		ipcConnectTimeout = 5 * time.Second
	}

	instanceID := runtimehub.NewID(8)
	rpcSecret := runtimehub.NewID(32)
	startedAt := time.Now().UnixMilli()

	// Do NOT pre-create empty readyPath: on Windows, polling os.ReadFile against an existing
	// empty file opens it without FILE_SHARE_DELETE and causes ERROR_ACCESS_DENIED during
	// the child's atomic rename/os.replace(tmp, readyPath).
	readyPath := filepath.Join(rtDir, "ready-"+instanceID+".json")
	defer func() { _ = os.Remove(readyPath) }()

	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	stdinW, guard, childDone, err := startExtServeChild(ctx, opts, rtDir, instanceID, rpcSecret, readyPath, startedAt)
	if err != nil {
		return err
	}
	if stdinW != nil {
		defer func() { _ = stdinW.Close() }()
	}
	defer guard.Close()

	var registeredRec *runtimehub.InstanceRecord
	cleanup := func() {
		// Ordered teardown: unregister FIRST so Studio stops routing immediately, then close stdin & kill child tree.
		if registeredRec != nil {
			runtimehub.Unregister(rtDir, registeredRec.InstanceID, registeredRec.RPCNetwork, registeredRec.RPCAddr)
			registeredRec = nil
		}
		_ = os.Remove(readyPath)
		if stdinW != nil {
			_ = stdinW.Close()
		}
		guard.KillTree(func() <-chan struct{} {
			ch := make(chan struct{})
			go func() {
				for range childDone {
				}
				close(ch)
			}()
			return ch
		}())
	}

	closeIPC := startExtServeIPCWatchdog(ctx, cancel, opts, ipcConnectTimeout)
	defer closeIPC()

	ready, canceled, err := waitForExtReadyFile(ctx, readyPath, readyTimeout, childDone)
	if canceled {
		cleanup()
		return nil
	}
	if err != nil {
		cleanup()
		return err
	}

	if ready.StartedAt > 0 {
		startedAt = ready.StartedAt
	}
	rec := runtimehub.InstanceRecord{
		InstanceID:   instanceID,
		Role:         "extension",
		PID:          os.Getpid(), // host supervisor PID (alive for the entire lifetime of the wrapped extension)
		MpvPID:       opts.MpvPID,
		MpvSocket:    opts.MpvSocket,
		MpvConfigDir: opts.MpvConfigDir,
		RPCNetwork:   strings.TrimSpace(ready.RPCNetwork),
		RPCAddr:      strings.TrimSpace(ready.RPCAddr),
		RPCSecret:    rpcSecret,
		StartedAt:    startedAt,
	}

	canceled, err = waitForExtHealth(ctx, rtDir, rec, childDone)
	if canceled {
		cleanup()
		return nil
	}
	if err != nil {
		cleanup()
		return err
	}

	if _, err := runtimehub.Register(rtDir, rec); err != nil {
		cleanup()
		return fmt.Errorf("register extension instance: %w", err)
	}
	registeredRec = &rec
	_ = os.Remove(readyPath)

	// Wait until parent mpv dies / IPC EOF / SIGTERM OR child process exits
	select {
	case <-ctx.Done():
		cleanup()
		return nil
	case err := <-childDone:
		if registeredRec != nil {
			runtimehub.Unregister(rtDir, registeredRec.InstanceID, registeredRec.RPCNetwork, registeredRec.RPCAddr)
			registeredRec = nil
		}
		return err
	}
}
