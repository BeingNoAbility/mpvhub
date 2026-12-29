package studio

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/browser"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/settings"
	"github.com/BeingNoAbility/mpvhub/pkg/singleinst"
	"github.com/BeingNoAbility/mpvhub/pkg/ssehub"
	"github.com/BeingNoAbility/mpvhub/pkg/websec"
	"github.com/BeingNoAbility/mpvhub/webui"
)

type Options struct {
	RuntimeDir     string
	MpvConfigDir   string
	MpvBin         string
	AttachSocket   string // optional: register plain mpv instance (kind="mpv")
	AttachMpvPID   int
	AttachTitle    string
	NoBrowser      bool
	NoIdleExit     bool
	InitialTimeout time.Duration
	IdleTimeout    time.Duration
	CompanionAddr  string // optional e.g. ":0" or ":18765"
}

// Server orchestrates the 1:N machine-level Admin Control Plane and the physically separate Opt-in Companion Plane.
type Server struct {
	runtimeDir   string
	mpvConfigDir string
	mpvBin       string
	noIdleExit   bool

	settingsMu  sync.RWMutex
	appSettings settings.Settings

	// writeMu serializes ALL config/extension/store file mutations and snapshot rollbacks across routes.
	writeMu sync.Mutex

	rtIndex    *runtimehub.RuntimeIndex
	extEvents  *extEventMux
	offlineExt *offlineExtManager

	extSecretMu sync.RWMutex
	extSecrets  map[string]bool // keyed by "<serviceId>|<pluginId>"

	sessionShadersMu sync.Mutex
	sessionShaders   map[string]map[string]string // windowId -> packageId -> presetId (session-only Companion hot-switch)

	lock          *singleinst.Lock
	adminListener net.Listener
	adminAddr     string
	adminGuard    *websec.AdminGuard
	adminServer   *http.Server
	adminSSE      *ssehub.Hub
	idleCtrl      *ssehub.IdleController
	previewMgr    *PreviewManager

	ctrlListener net.Listener
	ctrlNetwork  string
	ctrlAddr     string
	ctrlSecret   string
	ctrlServer   *http.Server

	companionMu     sync.Mutex
	companionGuard  *websec.CompanionGuard
	companionSSE    *ssehub.Hub
	companionLn     net.Listener
	companionServer *http.Server
	companionPort   int
	companionBindIP net.IP

	assetsFS  fs.FS
	runCtx    context.Context
	cancelRun context.CancelFunc
}

// Run launches (or connects to an existing) machine-level Studio Control Plane.
func Run(ctx context.Context, opts Options) error {
	rtDir := opts.RuntimeDir
	if rtDir == "" {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			return err
		}
	}
	if opts.AttachSocket != "" && opts.AttachMpvPID > 0 {
		_ = RegisterPlainMpvInstance(rtDir, opts.AttachMpvPID, opts.AttachSocket, opts.MpvConfigDir, opts.AttachTitle)
	}

	// Acquire single-instance lock; if already running, mint a fresh 30s bootstrap token and open browser.
	lock, acquired, err := singleinst.TryAcquire(rtDir)
	if err != nil {
		return err
	}
	if !acquired {
		desc, werr := singleinst.WaitAndReadDescriptor(ctx, rtDir, 2*time.Second)
		if werr == nil {
			if tok, merr := requestBootstrapFromRunning(ctx, desc); merr == nil {
				url := "http://" + desc.AdminAddr + "/#token=" + tok
				_, _ = fmt.Fprintf(os.Stdout, "mpvhub studio already running: %s\n", url)
				openBrowserBestEffort(url, opts.NoBrowser)
				return nil
			}
		}
		// Previous holder may have exited mid-race; try once more to acquire.
		lock, acquired, err = singleinst.TryAcquire(rtDir)
		if err != nil {
			return err
		}
		if !acquired {
			return fmt.Errorf("studio already running but control endpoint unreachable")
		}
	}

	srv, err := startOwnedServer(ctx, rtDir, lock, opts)
	if err != nil {
		lock.Release()
		return err
	}
	defer srv.Close()

	tok := srv.adminGuard.MintBootstrapToken()
	url := srv.adminGuard.BootstrapURL(tok)
	_, _ = fmt.Fprintf(os.Stdout, "mpvhub studio listening: %s\n", url)
	openBrowserBestEffort(url, opts.NoBrowser)

	<-srv.runCtx.Done()
	return nil
}

func openBrowserBestEffort(url string, noBrowser bool) {
	if noBrowser {
		return
	}
	if berr := browser.Open(url); berr != nil {
		_, _ = fmt.Fprintf(os.Stdout, "Browser launch skipped (%v). Open this URL manually:\n  %s\n", berr, url)
	}
}

// StartForTest starts an isolated Studio server (bypassing global singleinst lock) for unit/integration tests.
func StartForTest(ctx context.Context, opts Options) (*Server, string, error) {
	rtDir := opts.RuntimeDir
	if rtDir == "" {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			return nil, "", err
		}
	}
	srv, err := startOwnedServer(ctx, rtDir, nil, opts)
	if err != nil {
		return nil, "", err
	}
	tok := srv.adminGuard.MintBootstrapToken()
	return srv, tok, nil
}

func listenControlEndpoint(rtDir string) (net.Listener, string, string, string, error) {
	if runtime.GOOS == "windows" {
		ctrlLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, "", "", "", err
		}
		return ctrlLn, "tcp", ctrlLn.Addr().String(), runtimehub.NewID(32), nil
	}
	ctrlAddr, err := runtimehub.SocketPath(rtDir, "c.sock")
	if err != nil {
		return nil, "", "", "", err
	}
	_ = os.Remove(ctrlAddr)
	ctrlLn, err := net.Listen("unix", ctrlAddr)
	if err != nil {
		return nil, "", "", "", err
	}
	if cerr := os.Chmod(ctrlAddr, 0o600); cerr != nil {
		_ = ctrlLn.Close()
		_ = os.Remove(ctrlAddr)
		return nil, "", "", "", cerr
	}
	return ctrlLn, "unix", ctrlAddr, "", nil
}

func startOwnedServer(parentCtx context.Context, rtDir string, lock *singleinst.Lock, opts Options) (*Server, error) {
	runCtx, cancel := context.WithCancel(parentCtx)

	adminLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		return nil, err
	}
	adminAddr := adminLn.Addr().String()

	ctrlLn, ctrlNet, ctrlAddr, ctrlSecret, err := listenControlEndpoint(rtDir)
	if err != nil {
		_ = adminLn.Close()
		cancel()
		return nil, err
	}

	loadedSettings := settings.Load()
	s := &Server{
		runtimeDir:     rtDir,
		mpvConfigDir:   opts.MpvConfigDir,
		mpvBin:         opts.MpvBin,
		noIdleExit:     opts.NoIdleExit,
		appSettings:    loadedSettings,
		rtIndex:        runtimehub.NewRuntimeIndex(rtDir),
		extSecrets:     make(map[string]bool),
		sessionShaders: make(map[string]map[string]string),
		lock:           lock,
		adminListener:  adminLn,
		adminAddr:      adminAddr,
		adminGuard:     websec.NewAdminGuard(adminAddr),
		ctrlListener:   ctrlLn,
		ctrlNetwork:    ctrlNet,
		ctrlAddr:       ctrlAddr,
		ctrlSecret:     ctrlSecret,
		companionGuard: websec.NewCompanionGuard(),
		assetsFS:       webui.FS(),
		runCtx:         runCtx,
		cancelRun:      cancel,
	}
	s.adminGuard.ExtraSessionFields = s.adminExtraSessionFields
	s.companionGuard.ExtraSessionFields = s.companionExtraSessionFields
	registry.SetNetworkConfig(registry.NetworkConfig{
		ProxyMode:    loadedSettings.ProxyMode,
		ProxyURL:     loadedSettings.ProxyURL,
		GithubMirror: loadedSettings.GithubMirror,
	})

	effIdleTimeout := opts.IdleTimeout
	effDisabled := opts.NoIdleExit
	if effIdleTimeout <= 0 && !effDisabled {
		effIdleTimeout, effDisabled = loadedSettings.EffectiveIdleTimeout()
	}
	s.idleCtrl = ssehub.NewIdleController(opts.InitialTimeout, effIdleTimeout, effDisabled, func(reason string) {
		fmt.Fprintf(os.Stderr, "mpvhub studio auto-exit (%s)\n", reason)
		cancel()
	})
	s.extEvents = newExtEventMux(s)
	s.offlineExt = newOfflineExtManager(s)
	s.adminSSE = ssehub.NewHub(func() any { return s.adminSnapshot() }, func(n int) {
		s.idleCtrl.SetAdminSSECount(n)
		s.reconcileExtEventsAsync()
	})
	s.companionGuard.OnStatusChange = func() {
		if s.adminSSE != nil {
			s.adminSSE.Publish("companion.status", s.buildCompanionStatusPayload(""))
		}
	}
	s.companionSSE = ssehub.NewHub(func() any { return s.companionSnapshot() }, func(_ int) {
		s.reconcileExtEventsAsync()
	})
	s.previewMgr = NewPreviewManager(rtDir, func(st PreviewStatus) {
		s.adminSSE.Publish("telemetry", st)
	}, func(active bool) {
		s.idleCtrl.SetSandboxPreviewActive(active)
	})

	// Internal control server (mint-bootstrap & graceful stop)
	ctrlMux := http.NewServeMux()
	ctrlMux.HandleFunc("/_internal/mint-bootstrap", s.handleInternalMintBootstrap)
	ctrlMux.HandleFunc("/_internal/shutdown", s.handleInternalShutdown)
	s.ctrlServer = &http.Server{Handler: ctrlMux, ReadHeaderTimeout: 3 * time.Second}
	go func() { _ = s.ctrlServer.Serve(ctrlLn) }()

	// Admin HTTP server (strictly 127.0.0.1:<port>)
	s.adminServer = &http.Server{
		Handler:           s.buildAdminMux(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = s.adminServer.Serve(adminLn) }()

	if lock != nil {
		if err := lock.WriteDescriptor(singleinst.StudioDescriptor{
			PID:            os.Getpid(),
			AdminAddr:      adminAddr,
			ControlNetwork: ctrlNet,
			ControlAddr:    ctrlAddr,
			ControlSecret:  ctrlSecret,
			StartedAt:      time.Now().UnixMilli(),
		}); err != nil {
			s.Close()
			return nil, err
		}
	}

	s.publishHostInfoBestEffort(loadedSettings)
	go s.watchInstancesLoop(runCtx)
	return s, nil
}

// resolveHostBinaryPath returns the current mpvhub executable path, preferring a sibling
// mpvhub.exe when invoked via the Windows CUI shim (mpvhub.com) so script-opts/mpvhub.conf
// and host.json never record the console wrapper.
func resolveHostBinaryPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return preferSiblingGUIExe(exe, runtime.GOOS)
}

func preferSiblingGUIExe(exe, goos string) string {
	exe = strings.TrimSpace(exe)
	if exe == "" || goos != "windows" {
		return exe
	}
	if !strings.EqualFold(filepath.Ext(exe), ".com") {
		return exe
	}
	cand := filepath.Join(filepath.Dir(exe), "mpvhub.exe")
	if st, err := os.Stat(cand); err == nil && !st.IsDir() {
		return cand
	}
	return exe
}

// publishHostInfoBestEffort writes ~~/.mpvhub/host.json so Lua bridges can locate `mpvhub ext-serve` on Windows without PATH.
// Uses fast mpvenv.Discover (never blocking startup on synchronous mpv --list-options introspection).
func (s *Server) publishHostInfoBestEffort(loadedSettings settings.Settings) {
	exe := resolveHostBinaryPath()
	if exe == "" {
		return
	}
	cfgDir := strings.TrimSpace(s.mpvConfigDir)
	if cfgDir == "" {
		cfgDir = strings.TrimSpace(loadedSettings.MpvConfigDir)
	}
	mpvBin := strings.TrimSpace(s.mpvBin)
	if mpvBin == "" {
		mpvBin = strings.TrimSpace(loadedSettings.MpvBin)
	}
	env := mpvenv.Discover(cfgDir, mpvBin)
	if env.ConfigDir != "" {
		_ = mpvconf.WriteHostInfo(env.ConfigDir, exe)
	}
}

func (s *Server) AdminAddr() string                      { return s.adminAddr }
func (s *Server) AdminGuard() *websec.AdminGuard         { return s.adminGuard }
func (s *Server) IdleController() *ssehub.IdleController { return s.idleCtrl }

func (s *Server) adminExtraSessionFields() map[string]any {
	st := s.getSettings()
	return map[string]any{
		"uiPrefs": st.UIPrefs(),
	}
}

func shutdownHTTPServer(srv *http.Server) {
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
	}
	cancel()
}

func (s *Server) Close() {
	if s.cancelRun != nil {
		s.cancelRun()
	}
	if s.adminSSE != nil {
		s.adminSSE.DisconnectAll()
	}
	if s.companionSSE != nil {
		s.companionSSE.DisconnectAll()
	}
	if s.offlineExt != nil {
		s.offlineExt.Close()
	}
	if s.extEvents != nil {
		s.extEvents.Close()
	}
	if s.rtIndex != nil {
		s.rtIndex.Close()
	}
	if s.previewMgr != nil {
		_ = s.previewMgr.Stop(context.Background(), false)
	}
	if s.idleCtrl != nil {
		s.idleCtrl.Stop()
	}
	s.stopCompanion()
	shutdownHTTPServer(s.adminServer)
	if s.adminListener != nil {
		_ = s.adminListener.Close()
	}
	shutdownHTTPServer(s.ctrlServer)
	if s.ctrlListener != nil {
		_ = s.ctrlListener.Close()
	}
	if s.lock != nil {
		s.lock.Release()
	} else if s.ctrlNetwork == "unix" && s.ctrlAddr != "" {
		_ = os.Remove(s.ctrlAddr)
	}
}

func (s *Server) authorizeInternalControl(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return false
	}
	if s.ctrlSecret != "" {
		want := "Bearer " + s.ctrlSecret
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(want)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
	}
	return true
}

func (s *Server) handleInternalMintBootstrap(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeInternalControl(w, r) {
		return
	}
	tok := s.adminGuard.MintBootstrapToken()
	writeJSONResp(w, http.StatusOK, map[string]string{"token": tok})
}

func (s *Server) handleInternalShutdown(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeInternalControl(w, r) {
		return
	}
	s.triggerGracefulShutdown("cli_stop")
	writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "pid": os.Getpid()})
}

func newInternalControlClient(desc singleinst.StudioDescriptor) (*http.Client, string) {
	tr := &http.Transport{DisableKeepAlives: true}
	baseURL := "http://" + desc.ControlAddr
	if desc.ControlNetwork == "unix" {
		baseURL = "http://unix"
		sock := desc.ControlAddr
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}
	}
	return &http.Client{Timeout: 2 * time.Second, Transport: tr}, baseURL
}

// StopRunning requests graceful shutdown of a running Studio instance in runtimeDir.
// Returns (pid, nil) if stopped, (0, nil) if no Studio instance is running.
func StopRunning(ctx context.Context, runtimeDir string) (int, error) {
	rtDir := runtimeDir
	if rtDir == "" {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			return 0, err
		}
	}
	desc, err := singleinst.ReadDescriptor(rtDir)
	if err != nil {
		return 0, nil
	}
	client, baseURL := newInternalControlClient(desc)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/_internal/shutdown", nil)
	if err != nil {
		return 0, err
	}
	if desc.ControlSecret != "" {
		req.Header.Set("Authorization", "Bearer "+desc.ControlSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("shutdown endpoint returned status %d", resp.StatusCode)
	}
	return desc.PID, nil
}

// RegisterPlainMpvInstance registers a lightweight role:"mpv" window record (no HTTP RPC needed)
// so vanilla mpvhub users can attach live hot-preview, control playback from Companion, and co-host
// any number of independent L3 extension processes sharing the same MpvPID.
func RegisterPlainMpvInstance(runtimeDir string, mpvPID int, mpvSocket, mpvConfigDir, title string) error {
	sock := strings.TrimSpace(mpvSocket)
	if runtimeDir == "" || mpvPID <= 0 || sock == "" {
		return errors.New("missing runtimeDir, mpvPID, or mpvSocket")
	}
	if runtime.GOOS == "windows" {
		sock = mpvipc.NormalizeWindowsPipeName(sock)
	}
	rec := runtimehub.InstanceRecord{
		InstanceID:   fmt.Sprintf("mpv-%d", mpvPID),
		Role:         "mpv",
		PID:          mpvPID,
		MpvPID:       mpvPID,
		MpvSocket:    sock,
		MpvConfigDir: strings.TrimSpace(mpvConfigDir),
		MediaTitle:   strings.TrimSpace(title),
		StartedAt:    time.Now().UnixMilli(),
	}
	_, err := runtimehub.Register(runtimeDir, rec)
	return err
}

// UnregisterPlainMpvInstance removes a lightweight role:"mpv" registration cleanly on mpv shutdown.
func UnregisterPlainMpvInstance(runtimeDir string, mpvPID int) {
	if runtimeDir == "" || mpvPID <= 0 {
		return
	}
	runtimehub.Unregister(runtimeDir, fmt.Sprintf("mpv-%d", mpvPID), "", "")
}

func requestBootstrapFromRunning(ctx context.Context, desc singleinst.StudioDescriptor) (string, error) {
	client, baseURL := newInternalControlClient(desc)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/_internal/mint-bootstrap", nil)
	if err != nil {
		return "", err
	}
	if desc.ControlSecret != "" {
		req.Header.Set("Authorization", "Bearer "+desc.ControlSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("mint-bootstrap failed: status %d", resp.StatusCode)
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.Token == "" {
		return "", errors.New("empty bootstrap token")
	}
	return body.Token, nil
}

func (s *Server) buildAdminMux() http.Handler {
	mux := http.NewServeMux()

	// Auth routes
	mux.HandleFunc("/api/auth/exchange", s.adminGuard.HandleExchange)
	mux.HandleFunc("/api/auth/session", s.adminGuard.HandleSession)

	// Read-only multiplexed SSE (auth-gated)
	mux.HandleFunc("/api/events", s.adminGuard.RequireAuth(s.adminSSE.ServeHTTP, false))

	// Admin status, one-click mpv bridge init & neutral instance listing
	mux.HandleFunc("/api/admin/status", s.adminGuard.RequireAuth(s.handleAdminStatus, false))
	mux.HandleFunc("/api/admin/init", s.adminGuard.RequireAuth(s.handleAdminInit, true))
	mux.HandleFunc("/api/admin/instances", s.adminGuard.RequireAuth(s.handleAdminInstances, false))

	// Plugin-neutral L3 extension proxy
	mux.HandleFunc("/api/admin/ext/", s.handleAdminExt)

	// M1B: Env introspection, Config Doctor, lossless mpv.conf & live preview
	s.registerConfigRoutes(mux)

	// M2: Signed Marketplace, Recipes, L1/L2 script-opts & Taps
	s.registerStoreRoutes(mux)

	// Persistent Settings, Native Path Pickers, Network Diagnostics, Guided mpv Install & Shutdown
	s.registerSettingsRoutes(mux)

	// Opt-in LAN Companion Plane controls
	mux.HandleFunc("/api/admin/companion/status", s.adminGuard.RequireAuth(s.handleCompanionStatus, false))
	mux.HandleFunc("/api/admin/companion/start", s.adminGuard.RequireAuth(s.handleCompanionStart, true))
	mux.HandleFunc("/api/admin/companion/stop", s.adminGuard.RequireAuth(s.handleCompanionStop, true))
	mux.HandleFunc("/api/admin/companion/refresh-pairing", s.adminGuard.RequireAuth(s.handleCompanionRefreshPairing, true))
	mux.HandleFunc("/api/admin/companion/revoke-all", s.adminGuard.RequireAuth(s.handleCompanionRevokeAll, true))

	// Static SPA routes for Admin UI
	mux.HandleFunc("/", s.serveAdminStatic)

	return s.adminGuard.Middleware(mux)
}
