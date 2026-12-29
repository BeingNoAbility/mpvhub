package studio

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/lua"
	"github.com/BeingNoAbility/mpvhub/pkg/browser"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/qrcode"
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
				fmt.Fprintf(os.Stdout, "mpvhub studio already running: %s\n", url)
				if !opts.NoBrowser {
					if berr := browser.Open(url); berr != nil {
						fmt.Fprintf(os.Stdout, "Browser launch skipped (%v). Open this URL manually:\n  %s\n", berr, url)
					}
				}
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
	fmt.Fprintf(os.Stdout, "mpvhub studio listening: %s\n", url)
	if !opts.NoBrowser {
		if berr := browser.Open(url); berr != nil {
			fmt.Fprintf(os.Stdout, "Browser launch skipped (%v). Open this URL manually:\n  %s\n", berr, url)
		}
	}

	<-srv.runCtx.Done()
	return nil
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

func startOwnedServer(parentCtx context.Context, rtDir string, lock *singleinst.Lock, opts Options) (*Server, error) {
	runCtx, cancel := context.WithCancel(parentCtx)

	adminLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		return nil, err
	}
	adminAddr := adminLn.Addr().String()

	var ctrlLn net.Listener
	var ctrlNet, ctrlAddr, ctrlSecret string
	if runtime.GOOS == "windows" {
		ctrlNet = "tcp"
		ctrlLn, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			_ = adminLn.Close()
			cancel()
			return nil, err
		}
		ctrlAddr = ctrlLn.Addr().String()
		ctrlSecret = runtimehub.NewID(32)
	} else {
		ctrlNet = "unix"
		ctrlAddr, err = runtimehub.SocketPath(rtDir, "c.sock")
		if err != nil {
			_ = adminLn.Close()
			cancel()
			return nil, err
		}
		_ = os.Remove(ctrlAddr)
		ctrlLn, err = net.Listen("unix", ctrlAddr)
		if err != nil {
			_ = adminLn.Close()
			cancel()
			return nil, err
		}
		if cerr := os.Chmod(ctrlAddr, 0o600); cerr != nil {
			_ = ctrlLn.Close()
			_ = os.Remove(ctrlAddr)
			_ = adminLn.Close()
			cancel()
			return nil, cerr
		}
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

	// Best-effort publish ~~/.mpvhub/host.json so Lua bridges can locate `mpvhub ext-serve` on Windows without PATH.
	// Use fast mpvenv.Discover (never blocking startup on synchronous mpv --list-options introspection).
	if exe, eerr := os.Executable(); eerr == nil && exe != "" {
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

	go s.watchInstancesLoop(runCtx)
	return s, nil
}

func (s *Server) AdminAddr() string                { return s.adminAddr }
func (s *Server) AdminGuard() *websec.AdminGuard   { return s.adminGuard }
func (s *Server) CompanionGuard() *websec.CompanionGuard { return s.companionGuard }
func (s *Server) IdleController() *ssehub.IdleController { return s.idleCtrl }

func (s *Server) CompanionPort() int {
	s.companionMu.Lock()
	defer s.companionMu.Unlock()
	return s.companionPort
}

func (s *Server) adminExtraSessionFields() map[string]any {
	st := s.getSettings()
	return map[string]any{
		"uiPrefs": st.UIPrefs(),
	}
}

func (s *Server) companionExtraSessionFields() map[string]any {
	st := s.getSettings()
	return map[string]any{
		"defaultLocale": st.Locale,
		"defaultTheme":  st.Theme,
	}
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
	if s.adminServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		if err := s.adminServer.Shutdown(ctx); err != nil {
			_ = s.adminServer.Close()
		}
		cancel()
	}
	if s.adminListener != nil {
		_ = s.adminListener.Close()
	}
	if s.ctrlServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		if err := s.ctrlServer.Shutdown(ctx); err != nil {
			_ = s.ctrlServer.Close()
		}
		cancel()
	}
	if s.ctrlListener != nil {
		_ = s.ctrlListener.Close()
	}
	if s.lock != nil {
		s.lock.Release()
	} else if s.ctrlNetwork == "unix" && s.ctrlAddr != "" {
		_ = os.Remove(s.ctrlAddr)
	}
}

func (s *Server) handleInternalMintBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.ctrlSecret != "" {
		want := "Bearer " + s.ctrlSecret
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(want)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	tok := s.adminGuard.MintBootstrapToken()
	writeJSONResp(w, http.StatusOK, map[string]string{"token": tok})
}

func (s *Server) handleInternalShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.ctrlSecret != "" {
		want := "Bearer " + s.ctrlSecret
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(want)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	s.triggerGracefulShutdown("cli_stop")
	writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "pid": os.Getpid()})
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
	client := &http.Client{Timeout: 2 * time.Second, Transport: tr}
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
	defer resp.Body.Close()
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
	client := &http.Client{Timeout: 2 * time.Second, Transport: tr}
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
	defer resp.Body.Close()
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
	mux.HandleFunc("/api/admin/status", s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
			return
		}
		writeJSONResp(w, http.StatusOK, s.adminSnapshot())
	}, false))

	mux.HandleFunc("/api/admin/init", s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
			return
		}
		var req struct {
			BindKey *string `json:"bindKey,omitempty"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
		bindKey := "Ctrl+,"
		if req.BindKey != nil {
			bindKey = strings.TrimSpace(*req.BindKey)
		}
		env, _ := s.resolveEnvAndCaps(r.Context())
		exe, _ := os.Executable()
		s.writeMu.Lock()
		st, err := mpvconf.InitBridge(env.ConfigDir, exe, bindKey, luabridge.MpvhubLua)
		if err == nil {
			if loc := strings.TrimSpace(s.getSettings().Locale); loc != "" {
				_ = mpvconf.SetBridgeLocale(env.ConfigDir, loc)
				st = mpvconf.InspectBridge(env.ConfigDir, luabridge.MpvhubLua)
			} else if st.Locale == "" {
				if osLoc := settings.DetectSystemLocale(); osLoc != "" {
					_ = mpvconf.SetBridgeLocale(env.ConfigDir, osLoc)
					st = mpvconf.InspectBridge(env.ConfigDir, luabridge.MpvhubLua)
				}
			}
		}
		s.writeMu.Unlock()
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, mpvconf.ErrInvalidBridgeOption) {
				status = http.StatusBadRequest
			}
			writeJSONResp(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "bridge": st})
	}, true))

	mux.HandleFunc("/api/admin/instances", s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
			return
		}
		wins, err := s.rtIndex.ListWindows(r.Context())
		if err != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		pub := make([]runtimehub.PublicInstance, 0, len(wins))
		for _, win := range wins {
			pub = append(pub, win.ToAdminPublic())
		}
		writeJSONResp(w, http.StatusOK, map[string]any{"instances": pub})
	}, false))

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

func (s *Server) adminSnapshot() map[string]any {
	winCtx, winCancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	wins, _ := s.rtIndex.ListWindows(winCtx)
	winCancel()

	pub := make([]runtimehub.PublicInstance, 0, len(wins))
	for _, win := range wins {
		pub = append(pub, win.ToAdminPublic())
	}
	envCtx, envCancel := context.WithTimeout(context.Background(), 3*time.Second)
	env, caps := s.resolveEnvAndCaps(envCtx)
	envCancel()
	st := s.getSettings()
	return map[string]any{
		"mpvConfigDir":  env.ConfigDir,
		"appVersion":    registry.AppVersion,
		"locale":        st.Locale,
		"uiPrefs":       st.UIPrefs(),
		"embeddedWebUI": webui.IsEmbedded(),
		"env":           env,
		"capabilities":  caps,
		"bridge":        mpvconf.InspectBridge(env.ConfigDir, luabridge.MpvhubLua),
		"instances":     pub,
		"companion":     s.buildCompanionStatusPayload(""),
	}
}

func (s *Server) companionSnapshot() map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	wins, _ := s.rtIndex.ListWindows(ctx)
	pub := make([]runtimehub.CompanionPublicInstance, 0, len(wins))
	for _, win := range wins {
		pub = append(pub, win.ToCompanionPublic())
	}
	return map[string]any{
		"instances": pub,
	}
}

func (s *Server) reconcileExtEventsAsync() {
	if s.extEvents == nil || s.rtIndex == nil {
		return
	}
	adminActive := s.adminSSE != nil && s.adminSSE.ActiveCount() > 0
	compActive := s.companionSSE != nil && s.companionSSE.ActiveCount() > 0
	if !adminActive && !compActive {
		s.extEvents.Reconcile(nil, false, false)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		defer cancel()
		wins, err := s.rtIndex.ListWindows(ctx)
		if err != nil {
			return
		}
		a := s.adminSSE != nil && s.adminSSE.ActiveCount() > 0
		c := s.companionSSE != nil && s.companionSSE.ActiveCount() > 0
		s.extEvents.Reconcile(wins, a, c)
	}()
}

func (s *Server) watchInstancesStep(ctx context.Context, prevAdminHash, prevCompHash *string) {
	adminActive := s.adminSSE != nil && s.adminSSE.ActiveCount() > 0
	compActive := s.companionSSE != nil && s.companionSSE.ActiveCount() > 0
	if !adminActive && prevAdminHash != nil {
		*prevAdminHash = ""
	}
	if !compActive && prevCompHash != nil {
		*prevCompHash = ""
	}
	if !adminActive && !compActive {
		if s.extEvents != nil {
			s.extEvents.Reconcile(nil, false, false)
		}
		return
	}
	lctx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	wins, err := s.rtIndex.Refresh(lctx)
	cancel()
	if err != nil {
		return
	}
	s.pruneSessionShaders(wins)
	if s.extEvents != nil {
		s.extEvents.Reconcile(wins, adminActive, compActive)
	}
	if s.offlineExt != nil {
		for _, win := range wins {
			for _, ext := range win.Extensions {
				s.offlineExt.StopIfIdle(ext.Decl.PluginID)
			}
		}
	}
	if adminActive {
		pub := make([]runtimehub.PublicInstance, 0, len(wins))
		for _, win := range wins {
			pub = append(pub, win.ToAdminPublic())
		}
		raw, _ := json.Marshal(pub)
		if cur := string(raw); prevAdminHash != nil && cur != *prevAdminHash {
			*prevAdminHash = cur
			s.adminSSE.Publish("instances.changed", map[string]any{"instances": pub})
		}
	}
	if compActive {
		cpub := make([]runtimehub.CompanionPublicInstance, 0, len(wins))
		for _, win := range wins {
			cpub = append(cpub, win.ToCompanionPublic())
		}
		raw, _ := json.Marshal(cpub)
		if cur := string(raw); prevCompHash != nil && cur != *prevCompHash {
			*prevCompHash = cur
			s.companionSSE.Publish("instances.changed", map[string]any{"instances": cpub})
		}
	}
}

func (s *Server) watchInstancesLoop(ctx context.Context) {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	var prevAdminHash, prevCompHash string
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.watchInstancesStep(ctx, &prevAdminHash, &prevCompHash)
		}
	}
}

// StartCompanion spins up the physically isolated LAN Companion HTTP server on bindAddr (e.g. ":0").
func (s *Server) StartCompanion(bindAddr string) (int, error) {
	s.companionMu.Lock()
	defer s.companionMu.Unlock()
	if s.companionServer != nil {
		return s.companionPort, nil
	}
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "0.0.0.0:0"
	}
	ln, err := net.Listen("tcp", bindAddr)
	if err != nil {
		return 0, err
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return 0, errors.New("unexpected non-TCP companion listener")
	}
	srv := &http.Server{
		Handler:           s.buildCompanionMux(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	s.companionLn = ln
	s.companionServer = srv
	s.companionPort = tcpAddr.Port
	s.companionGuard.GeneratePairing()
	s.idleCtrl.SetCompanionRunning(true)

	go func() { _ = srv.Serve(ln) }()
	return tcpAddr.Port, nil
}

func (s *Server) stopCompanion() {
	s.companionMu.Lock()
	srv := s.companionServer
	ln := s.companionLn
	s.companionServer = nil
	s.companionLn = nil
	s.companionPort = 0
	s.companionMu.Unlock()

	if s.companionSSE != nil {
		s.companionSSE.DisconnectAll()
	}
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	if s.idleCtrl != nil {
		s.idleCtrl.SetCompanionRunning(false)
	}
}

func (s *Server) buildCompanionStatusPayload(preferredIP string) map[string]any {
	s.companionMu.Lock()
	running := s.companionServer != nil
	port := s.companionPort
	s.companionMu.Unlock()

	ips := websec.DetectLANIPs()
	selectedIP := ""
	if preferredIP != "" {
		for _, item := range ips {
			if item.IP == preferredIP {
				selectedIP = preferredIP
				break
			}
		}
	}
	if selectedIP == "" && len(ips) > 0 {
		selectedIP = ips[0].IP
	}
	if selectedIP == "" {
		selectedIP = "127.0.0.1"
	}

	payload := map[string]any{
		"running":       running,
		"port":          port,
		"selectedIp":    selectedIP,
		"lanInterfaces": ips,
		"activeDevices": s.companionGuard.ActiveDeviceCount(),
	}
	if running {
		baseURL := fmt.Sprintf("http://%s:%d/companion/", selectedIP, port)
		payload["baseUrl"] = baseURL
		if p, ok := s.companionGuard.CurrentPairing(); ok {
			pairURL := baseURL + "#pair=" + p.QRToken
			svg, _ := qrcode.RenderSVG(pairURL, 4)
			payload["pairing"] = map[string]any{
				"shortCode": p.ShortCode,
				"expiresAt": p.ExpiresAt,
				"pairUrl":   pairURL,
				"qrSvg":     svg,
			}
		}
	}
	return payload
}

func (s *Server) handleCompanionStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	preferredIP := strings.TrimSpace(r.URL.Query().Get("ip"))
	writeJSONResp(w, http.StatusOK, s.buildCompanionStatusPayload(preferredIP))
}

func (s *Server) handleCompanionStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		Port int    `json:"port"`
		IP   string `json:"ip"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
	bindAddr := "0.0.0.0:0"
	if req.Port > 0 && req.Port <= 65535 {
		bindAddr = "0.0.0.0:" + strconv.Itoa(req.Port)
	}
	if _, err := s.StartCompanion(bindAddr); err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	status := s.buildCompanionStatusPayload(req.IP)
	s.adminSSE.Publish("companion.status", status)
	writeJSONResp(w, http.StatusOK, status)
}

func (s *Server) handleCompanionStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	s.stopCompanion()
	status := s.buildCompanionStatusPayload("")
	s.adminSSE.Publish("companion.status", status)
	writeJSONResp(w, http.StatusOK, status)
}

func (s *Server) handleCompanionRefreshPairing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		IP string `json:"ip"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
	s.companionGuard.GeneratePairing()
	status := s.buildCompanionStatusPayload(req.IP)
	s.adminSSE.Publish("companion.status", status)
	writeJSONResp(w, http.StatusOK, status)
}

func (s *Server) handleCompanionRevokeAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	revoked := s.companionGuard.RevokeAll()
	if s.companionSSE != nil {
		s.companionSSE.DisconnectAll()
	}
	status := s.buildCompanionStatusPayload("")
	status["revokedCount"] = revoked
	s.adminSSE.Publish("companion.status", status)
	writeJSONResp(w, http.StatusOK, status)
}

func (s *Server) serveStaticAsset(w http.ResponseWriter, r *http.Request, fallbackFile string) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if clean == "" || clean == "companion" {
		clean = fallbackFile
	}
	if data, err := fs.ReadFile(s.assetsFS, clean); err == nil {
		serveBytesWithMime(w, clean, data)
		return
	}
	if data, err := fs.ReadFile(s.assetsFS, fallbackFile); err == nil {
		serveBytesWithMime(w, fallbackFile, data)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) serveAdminStatic(w http.ResponseWriter, r *http.Request) {
	s.serveStaticAsset(w, r, "index.html")
}

func (s *Server) serveCompanionStatic(w http.ResponseWriter, r *http.Request) {
	s.serveStaticAsset(w, r, "companion.html")
}

func serveBytesWithMime(w http.ResponseWriter, name string, data []byte) {
	switch {
	case strings.HasSuffix(name, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(name, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
	default:
		w.Header().Set("Content-Type", http.DetectContentType(data))
	}
	_, _ = bytes.NewReader(data).WriteTo(w)
}

// RunCompanionStandalone runs ONLY the physically isolated Companion Plane (e.g. `mpvhub companion --lan`).
func RunCompanionStandalone(ctx context.Context, opts Options) error {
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
	loadedSettings := settings.Load()
	runCtx, cancelRun := context.WithCancel(ctx)
	s := &Server{
		runtimeDir:     rtDir,
		mpvConfigDir:   opts.MpvConfigDir,
		appSettings:    loadedSettings,
		rtIndex:        runtimehub.NewRuntimeIndex(rtDir),
		extSecrets:     make(map[string]bool),
		sessionShaders: make(map[string]map[string]string),
		companionGuard: websec.NewCompanionGuard(),
		assetsFS:       webui.FS(),
		runCtx:         runCtx,
		cancelRun:      cancelRun,
	}
	s.companionGuard.ExtraSessionFields = s.companionExtraSessionFields
	s.extEvents = newExtEventMux(s)
	s.companionSSE = ssehub.NewHub(func() any { return s.companionSnapshot() }, func(_ int) {
		s.reconcileExtEventsAsync()
	})
	s.idleCtrl = ssehub.NewIdleController(0, 0, true, nil)

	bind := opts.CompanionAddr
	if bind == "" {
		bind = "0.0.0.0:0"
	}
	port, err := s.StartCompanion(bind)
	if err != nil {
		cancelRun()
		s.extEvents.Close()
		s.rtIndex.Close()
		return err
	}
	defer func() {
		cancelRun()
		s.extEvents.Close()
		s.rtIndex.Close()
		s.stopCompanion()
	}()

	go s.watchInstancesLoop(runCtx)

	status := s.buildCompanionStatusPayload("")
	fmt.Fprintf(os.Stdout, "mpvhub companion listening on port %d (%s)\n", port, status["baseUrl"])
	if p, ok := status["pairing"].(map[string]any); ok {
		fmt.Fprintf(os.Stdout, "Pair URL (60s): %s\n6-digit code: %s\n", p["pairUrl"], p["shortCode"])
	}
	<-ctx.Done()
	return nil
}
