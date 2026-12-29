package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	luabridge "github.com/BeingNoAbility/mpvhub/lua"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/qrcode"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/settings"
	"github.com/BeingNoAbility/mpvhub/pkg/ssehub"
	"github.com/BeingNoAbility/mpvhub/pkg/websec"
	"github.com/BeingNoAbility/mpvhub/webui"
)

func (s *Server) CompanionGuard() *websec.CompanionGuard { return s.companionGuard }

func (s *Server) CompanionPort() int {
	s.companionMu.Lock()
	defer s.companionMu.Unlock()
	return s.companionPort
}

func (s *Server) companionExtraSessionFields() map[string]any {
	st := s.getSettings()
	return map[string]any{
		"defaultLocale": st.Locale,
		"defaultTheme":  st.Theme,
	}
}

func (s *Server) handleAdminStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	writeJSONResp(w, http.StatusOK, s.adminSnapshot())
}

func (s *Server) handleAdminInit(w http.ResponseWriter, r *http.Request) {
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
	exe := resolveHostBinaryPath()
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
}

func (s *Server) handleAdminInstances(w http.ResponseWriter, r *http.Request) {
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

func publishInstancesIfChanged(hub *ssehub.Hub, prevHash *string, payload any) {
	raw, _ := json.Marshal(payload)
	if cur := string(raw); prevHash != nil && cur != *prevHash {
		*prevHash = cur
		hub.Publish("instances.changed", map[string]any{"instances": payload})
	}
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
		publishInstancesIfChanged(s.adminSSE, prevAdminHash, pub)
	}
	if compActive {
		cpub := make([]runtimehub.CompanionPublicInstance, 0, len(wins))
		for _, win := range wins {
			cpub = append(cpub, win.ToCompanionPublic())
		}
		publishInstancesIfChanged(s.companionSSE, prevCompHash, cpub)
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
	s.companionBindIP = tcpAddr.IP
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
	s.companionBindIP = nil
	s.companionMu.Unlock()

	if s.companionSSE != nil {
		s.companionSSE.DisconnectAll()
	}
	shutdownHTTPServer(srv)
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
	bindIP := s.companionBindIP
	s.companionMu.Unlock()

	ips := websec.DetectLANIPs()
	selectedIP := ""
	if running && bindIP != nil && !bindIP.IsUnspecified() {
		selectedIP = bindIP.String()
	} else {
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
	}

	payload := map[string]any{
		"running":       running,
		"port":          port,
		"selectedIp":    selectedIP,
		"lanInterfaces": ips,
		"activeDevices": s.companionGuard.ActiveDeviceCount(),
	}
	if running {
		baseURL := "http://" + net.JoinHostPort(selectedIP, strconv.Itoa(port)) + "/companion/"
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
	_, _ = fmt.Fprintf(os.Stdout, "mpvhub companion listening on port %d (%s)\n", port, status["baseUrl"])
	if p, ok := status["pairing"].(map[string]any); ok {
		_, _ = fmt.Fprintf(os.Stdout, "Pair URL (60s): %s\n6-digit code: %s\n", p["pairUrl"], p["shortCode"])
	}
	<-ctx.Done()
	return nil
}
