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

func inspectPythonArgs(args []string) (hasI, hasB, isPyScript bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if i+1 < len(args) {
				isPyScript = strings.HasSuffix(strings.ToLower(args[i+1]), ".py")
			}
			return
		}
		if a == "-c" || a == "-m" {
			return hasI, hasB, false
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			if a == "-W" || a == "-X" || a == "--check-hash-based-pycs" {
				i++
				continue
			}
			if !strings.HasPrefix(a, "--") {
				for j := 1; j < len(a); j++ {
					ch := a[j]
					if ch == 'c' || ch == 'm' {
						return hasI, hasB, false
					}
					if ch == 'W' || ch == 'X' {
						break
					}
					if ch == 'I' {
						hasI = true
					}
					if ch == 'B' {
						hasB = true
					}
				}
			}
			continue
		}
		isPyScript = strings.HasSuffix(strings.ToLower(a), ".py")
		return
	}
	return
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
	return os.ReadFile(path)
}

func executeExtServe(parentCtx context.Context, opts extServeOptions) error {
	if len(opts.Command) == 0 {
		return errors.New("missing child command")
	}
	rtDir := opts.RuntimeDir
	if rtDir == "" {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			return err
		}
	} else {
		if err := os.MkdirAll(rtDir, 0o700); err != nil {
			return err
		}
		if runtime.GOOS != "windows" {
			_ = os.Chmod(rtDir, 0o700)
		}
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
	defer os.Remove(readyPath)

	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	cmdBin, cmdArgs, err := resolveExtServeCommand(ctx, opts.Command)
	if err != nil {
		return err
	}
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
		return fmt.Errorf("start extension command %q: %w", opts.Command[0], err)
	}
	if stdinR != nil {
		_ = stdinR.Close()
	}
	if stdinW != nil {
		defer stdinW.Close()
	}
	if stderrErr == nil && stderrPipe != nil {
		go func() {
			_, _ = io.Copy(os.Stderr, stderrPipe)
		}()
	}
	guard, _ := procguard.Attach(cmd)
	defer guard.Close()

	childDone := make(chan error, 1)
	go func() {
		childDone <- cmd.Wait()
		close(childDone)
	}()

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
				<-childDone
				close(ch)
			}()
			return ch
		}())
	}

	// Start mpv IPC cold-start retry (up to 5s) + EOF + parent PID watchdog in background!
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
		deadline := time.Now().Add(ipcConnectTimeout)
		backoff := 100 * time.Millisecond
		for time.Now().Before(deadline) && ctx.Err() == nil {
			rem := time.Until(deadline)
			attemptTimeout := 1 * time.Second
			if rem < attemptTimeout {
				attemptTimeout = rem
			}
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
	}()
	if opts.MpvPID > 0 || opts.MpvSocket != "" {
		go watchdog.Monitor(ctx, cancel, ipcDone, opts.MpvPID, 250*time.Millisecond)
	}
	defer func() {
		if cl := ipcClient.Swap(nil); cl != nil {
			cl.Close()
		}
	}()

	// Poll ready file until child atomically publishes {"rpcNetwork","rpcAddr"}
	readyDeadline := time.Now().Add(readyTimeout)
	var ready readyFilePayload
	for {
		if raw, rerr := readExtReadyFileSafe(readyPath); rerr == nil && len(strings.TrimSpace(string(raw))) > 0 {
			var parsed readyFilePayload
			if jerr := json.Unmarshal(raw, &parsed); jerr == nil && parsed.RPCNetwork != "" && parsed.RPCAddr != "" {
				ready = parsed
				break
			}
		}
		select {
		case err := <-childDone:
			return fmt.Errorf("extension exited before writing ready file: %v", err)
		case <-ctx.Done():
			cleanup()
			return nil
		case <-time.After(40 * time.Millisecond):
		}
		if time.Now().After(readyDeadline) {
			cleanup()
			return fmt.Errorf("timed out after %v waiting for ready file %s", readyTimeout, readyPath)
		}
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

	// Verify child's GET /ext/v1/health before registering (short retry loop for accept-loop readiness)
	healthDeadline := time.Now().Add(3 * time.Second)
	var lastHealthErr error
	for {
		_, herr := runtimehub.ProbeHealth(ctx, nil, rtDir, rec)
		if herr == nil {
			lastHealthErr = nil
			break
		}
		lastHealthErr = herr
		if time.Now().After(healthDeadline) {
			break
		}
		select {
		case err := <-childDone:
			return fmt.Errorf("extension exited before /ext/v1/health became ready: %v", err)
		case <-ctx.Done():
			cleanup()
			return nil
		case <-time.After(60 * time.Millisecond):
		}
	}
	if lastHealthErr != nil {
		cleanup()
		return fmt.Errorf("extension failed /ext/v1/health check: %w", lastHealthErr)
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
