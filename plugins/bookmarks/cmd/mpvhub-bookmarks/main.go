package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

const (
	pluginID      = "mpvhub/bookmarks"
	displayNameEN = "Bookmarks & A-B Loop"
	displayNameZH = "时间书签与片段循环"
	configRel     = "script-opts/mpvhub_bookmarks.json"
	envSyncTok    = "MPVHUB_BOOKMARKS_SYNC_TOKEN"
)

type Config struct {
	LeadInSec    float64 `json:"leadInSec"`
	AutoResume   bool    `json:"autoResume"`
	SortOrder    string  `json:"sortOrder"` // time | recent
	SyncEndpoint string  `json:"syncEndpoint,omitempty"`
	SyncToken    string  `json:"syncToken,omitempty"` // write-only secret (0600)
}

func defaultConfig() Config {
	return Config{LeadInSec: 0.5, AutoResume: true, SortOrder: "time"}
}

func loadConfig(path string) Config {
	cfg := defaultConfig()
	if raw, err := os.ReadFile(path); err == nil { //nolint:gosec // G304: reads local bookmarks config file
		_ = json.Unmarshal(raw, &cfg)
	}
	if env := strings.TrimSpace(os.Getenv(envSyncTok)); env != "" {
		cfg.SyncToken = env
	}
	if cfg.SortOrder != "recent" {
		cfg.SortOrder = "time"
	}
	cfg.LeadInSec = math.Max(-5, math.Min(5, cfg.LeadInSec))
	return cfg
}

func maskSecret(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= 4 {
		return "••••"
	}
	return "••••" + string(r[len(r)-4:])
}

type Bookmark struct {
	ID        string  `json:"id"`
	TimeSec   float64 `json:"timeSec"`
	Label     string  `json:"label"`
	CreatedAt int64   `json:"createdAt"`
}

type ipcClient interface {
	Command(ctx context.Context, cmd any) (mpvipc.Response, error)
	GetPropertyFloat(ctx context.Context, name string) (float64, error)
	GetPropertyString(ctx context.Context, name string) (string, error)
	SetProperty(ctx context.Context, name string, val any) error
	ObserveProperty(ctx context.Context, id int64, name string) error
	Events() <-chan mpvipc.Event
	Done() <-chan struct{}
}

type App struct {
	mu           sync.Mutex
	ipc          ipcClient
	cfg          Config
	configPath   string
	storePath    string
	currentFile  string
	currentTitle string
	timePos      float64
	abState      string // off | a-set | active
	abA          float64
	abB          float64
	hasABA       bool
	hasABB       bool
	locale       string // synced from mpv user-data/mpvhub-locale
	byFile       map[string][]Bookmark
	revision     int64
	lastSeq      int64
}

func newApp(ipc ipcClient, cfgPath, cacheDir string, readOnlyCache bool) *App {
	if cacheDir == "" {
		base, _ := os.UserCacheDir()
		if base == "" {
			base = os.TempDir()
		}
		cacheDir = filepath.Join(base, "mpvhub-bookmarks")
	}
	if !readOnlyCache {
		_ = os.MkdirAll(cacheDir, 0o700)
	}
	sp := filepath.Join(cacheDir, "bookmarks.json")
	byFile := map[string][]Bookmark{}
	if raw, err := os.ReadFile(sp); err == nil { //nolint:gosec // G304: reads local bookmarks cache store in app cache dir
		_ = json.Unmarshal(raw, &byFile)
	}
	return &App{
		ipc:        ipc,
		cfg:        loadConfig(cfgPath),
		configPath: cfgPath,
		storePath:  sp,
		abState:    "off",
		byFile:     byFile,
		revision:   1,
	}
}

type readyFilePayload struct {
	RPCNetwork string `json:"rpcNetwork"`
	RPCAddr    string `json:"rpcAddr"`
	StartedAt  int64  `json:"startedAt"`
}

func writeReadyFileAtomic(readyPath string, payload readyFilePayload) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	tmp := readyPath + "." + runtimehub.NewID(4) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := runtimehub.AtomicReplaceFile(tmp, readyPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

type adminOnlyOptions struct {
	ConfigPath   string
	MpvConfigDir string
	CacheDir     string
	RPCSecret    string
	ReadyFile    string
	InstanceID   string
	StartedAt    int64
}

func runAdminOnly(ctx context.Context, opts adminOnlyOptions, stdin io.Reader) error {
	if strings.TrimSpace(opts.RPCSecret) == "" {
		return fmt.Errorf("MPVHUB_EXT_SECRET is required in --admin-only mode")
	}
	if strings.TrimSpace(opts.ReadyFile) == "" {
		return fmt.Errorf("MPVHUB_EXT_READY_FILE is required in --admin-only mode")
	}
	cfgPath := strings.TrimSpace(opts.ConfigPath)
	if cfgPath == "" && strings.TrimSpace(opts.MpvConfigDir) != "" {
		cfgPath = filepath.Join(strings.TrimSpace(opts.MpvConfigDir), filepath.FromSlash(configRel))
	}
	instID := strings.TrimSpace(opts.InstanceID)
	if instID == "" {
		instID = "offline-" + runtimehub.NewID(6)
	}
	startedAt := opts.StartedAt
	if startedAt <= 0 {
		startedAt = time.Now().UnixMilli()
	}

	app := newApp(nil, cfgPath, opts.CacheDir, true)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen loopback tcp failed: %w", err)
	}
	rpcAddr := ln.Addr().String()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	mux := buildHTTPHandler(app, instID, startedAt, opts.RPCSecret, true)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	serveErr := make(chan error, 1)
	go func() {
		if serr := srv.Serve(ln); serr != nil && serr != http.ErrServerClosed {
			serveErr <- serr
		}
		close(serveErr)
	}()

	if err := writeReadyFileAtomic(opts.ReadyFile, readyFilePayload{
		RPCNetwork: "tcp",
		RPCAddr:    rpcAddr,
		StartedAt:  startedAt,
	}); err != nil {
		_ = ln.Close()
		sctx, scancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_ = srv.Shutdown(sctx)
		scancel()
		return fmt.Errorf("write ready file failed: %w", err)
	}

	if stdin != nil {
		go func() {
			_, _ = io.Copy(io.Discard, stdin)
			cancel()
		}()
	}

	var retErr error
	select {
	case <-runCtx.Done():
	case serr := <-serveErr:
		if serr != nil {
			retErr = serr
		}
	}

	sctx, scancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	_ = srv.Shutdown(sctx)
	scancel()
	_ = ln.Close()
	return retErr
}

func connectMPVIPCWithRetry(ctx context.Context, sockPath string) (*mpvipc.Client, error) {
	// Cold-start mpv IPC retry (up to 5s exponential backoff) so startup races never abort cleanly.
	var ipc *mpvipc.Client
	var err error
	ipcDeadline := time.Now().Add(5 * time.Second)
	backoff := 100 * time.Millisecond
	for {
		cctx, ccancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		ipc, err = mpvipc.Connect(cctx, sockPath)
		ccancel()
		if err == nil || time.Now().After(ipcDeadline) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}
	return ipc, err
}

func listenExtensionRPC(rtDir, instID string) (net.Listener, string, string, error) {
	if runtime.GOOS == "windows" {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, "", "", err
		}
		return ln, "tcp", ln.Addr().String(), nil
	}
	rpcAddr, err := runtimehub.SocketPath(rtDir, "b-"+instID+".sock")
	if err != nil {
		return nil, "", "", err
	}
	_ = os.Remove(rpcAddr)
	ln, err := net.Listen("unix", rpcAddr)
	if err != nil {
		return nil, "", "", err
	}
	if err := os.Chmod(rpcAddr, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(rpcAddr)
		return nil, "", "", fmt.Errorf("chmod rpc socket failed: %w", err)
	}
	return ln, "unix", rpcAddr, nil
}

func runAdminOnlyFromEnv(ctx context.Context, configPath, mpvConfigDir, cacheDir string) error {
	cfgDir := strings.TrimSpace(mpvConfigDir)
	if cfgDir == "" {
		cfgDir = strings.TrimSpace(os.Getenv("MPVHUB_MPV_CONFIG_DIR"))
	}
	var startedAt int64
	if raw := strings.TrimSpace(os.Getenv("MPVHUB_STARTED_AT")); raw != "" {
		if parsed, perr := strconv.ParseInt(raw, 10, 64); perr == nil && parsed > 0 {
			startedAt = parsed
		}
	}
	return runAdminOnly(ctx, adminOnlyOptions{
		ConfigPath:   configPath,
		MpvConfigDir: cfgDir,
		CacheDir:     cacheDir,
		RPCSecret:    strings.TrimSpace(os.Getenv("MPVHUB_EXT_SECRET")),
		ReadyFile:    strings.TrimSpace(os.Getenv("MPVHUB_EXT_READY_FILE")),
		InstanceID:   strings.TrimSpace(os.Getenv("MPVHUB_INSTANCE_ID")),
		StartedAt:    startedAt,
	}, os.Stdin)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "print-runtime-dir" {
		dir, err := runtimehub.EnsureRuntimeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(dir)
		return
	}

	socketPath := flag.String("socket", "", "mpv IPC socket/pipe")
	parentPID := flag.Int("parent-pid", 0, "mpv parent PID")
	configPath := flag.String("config", "", "JSON config path")
	mpvConfigDir := flag.String("mpv-config-dir", "", "mpv config dir")
	cacheDir := flag.String("cache-dir", "", "cache dir")
	runtimeDir := flag.String("runtime-dir", "", "optional runtime dir")
	adminOnlyFlag := flag.Bool("admin-only", false, "run offline admin-only settings RPC server without connecting to mpv")
	flag.Parse()

	adminOnly := *adminOnlyFlag || strings.EqualFold(strings.TrimSpace(os.Getenv("MPVHUB_EXT_MODE")), "admin-only")

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if adminOnly {
		if err := runAdminOnlyFromEnv(ctx, *configPath, *mpvConfigDir, *cacheDir); err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: %v\n", err)
			os.Exit(1)
		}
		return
	}

	sockPath := strings.TrimSpace(*socketPath)
	if sockPath == "" {
		fmt.Fprintln(os.Stderr, "mpvhub-bookmarks: --socket is required")
		os.Exit(2)
	}
	if runtime.GOOS == "windows" {
		sockPath = mpvipc.NormalizeWindowsPipeName(sockPath)
	}
	rtDir := *runtimeDir
	if rtDir == "" {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: %v\n", err)
			os.Exit(1)
		}
	}

	ipc, err := connectMPVIPCWithRetry(ctx, sockPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: ipc connect failed after retry: %v\n", err)
		os.Exit(1)
	}
	defer ipc.Close()
	go watchdog.Monitor(ctx, cancel, ipc.Done(), *parentPID, 250*time.Millisecond)

	app := newApp(ipc, *configPath, *cacheDir, false)
	go app.runIPCWatcher(ctx)

	instID := runtimehub.NewID(4)
	startedAt := time.Now().UnixMilli()
	rpcSecret := runtimehub.NewID(32)
	ln, rpcNet, rpcAddr, err := listenExtensionRPC(rtDir, instID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: %v\n", err)
		os.Exit(1)
	}

	mux := buildHTTPHandler(app, instID, startedAt, rpcSecret, false)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	cleanupRPC := func() {
		sctx, scancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_ = srv.Shutdown(sctx)
		scancel()
		_ = ln.Close()
		if rpcNet == "unix" && rpcAddr != "" {
			_ = os.Remove(rpcAddr)
		}
	}

	// Write transport-only registration ONCE on startup; unregister ONCE on exit.
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID:   instID,
		Role:         "extension",
		PID:          os.Getpid(),
		MpvPID:       *parentPID,
		MpvSocket:    sockPath,
		MpvConfigDir: *mpvConfigDir,
		RPCNetwork:   rpcNet,
		RPCAddr:      rpcAddr,
		RPCSecret:    rpcSecret,
		StartedAt:    startedAt,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: register failed: %v\n", err)
		cleanupRPC()
		os.Exit(1)
	}
	defer func() {
		runtimehub.Unregister(rtDir, instID, rpcNet, rpcAddr)
		cleanupRPC()
	}()

	<-ctx.Done()
}
