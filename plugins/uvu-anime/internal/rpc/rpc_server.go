package rpc

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
)

const (
	PluginID      = "uvu/uvu-anime"
	DisplayNameEN = "UvU Anime"
	DisplayNameZH = "UvU 弹幕与 Bangumi 评论"
)

// RPCServer exposes a strictly local-only, zero-config-write endgame ext-v1 RPC server
// for one 1:1 anime engine attached to an mpv window (or isolated --admin-only offline mode).
type RPCServer struct {
	engine       *app.Engine
	adminOnly    bool
	runtimeDir   string
	configPath   string
	mpvConfigDir string
	mpvSocket    string
	mpvPID       int

	instanceID string
	startedAt  int64
	rpcNetwork string
	rpcAddr    string
	rpcSecret  string

	listener net.Listener
	server   *http.Server

	tuneSem chan struct{}

	mu       sync.Mutex
	closed   bool
	revision int64
	lastSeq  int64
	sseSubs  map[chan string]struct{}
}

type ServerOptions struct {
	Engine       *app.Engine
	AdminOnly    bool
	RuntimeDir   string
	ConfigPath   string
	MpvConfigDir string
	MpvSocket    string
	MpvPID       int
	InstanceID   string
	StartedAt    int64
	RPCSecret    string
	ReadyFile    string
}

func writeReadyFileAtomic(readyPath, rpcNet, rpcAddr string, startedAt int64) error {
	payload := map[string]any{
		"rpcNetwork": rpcNet,
		"rpcAddr":    rpcAddr,
		"startedAt":  startedAt,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	tmp := readyPath + ".tmp." + runtimehub.NewID(4)
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := runtimehub.AtomicReplaceFile(tmp, readyPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func openRPCListener(adminOnly bool, rtDir, id string) (net.Listener, string, string, error) {
	if adminOnly || runtime.GOOS == "windows" {
		// In --admin-only mode always bind loopback TCP 127.0.0.1:0 with 64-hex Bearer auth:
		// works identically across Linux/macOS/Windows, avoids 100-byte Unix path limits, and leaves zero socket files.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, "", "", err
		}
		return ln, "tcp", ln.Addr().String(), nil
	}
	rpcAddr, err := runtimehub.SocketPath(rtDir, "r-"+id+".sock")
	if err != nil {
		return nil, "", "", err
	}
	_ = os.Remove(rpcAddr)
	ln, err := net.Listen("unix", rpcAddr)
	if err != nil {
		return nil, "", "", err
	}
	if cerr := os.Chmod(rpcAddr, 0o600); cerr != nil {
		_ = ln.Close()
		_ = os.Remove(rpcAddr)
		return nil, "", "", cerr
	}
	return ln, "unix", rpcAddr, nil
}

func (s *RPCServer) buildMux() *http.ServeMux {
	mux := http.NewServeMux()
	// Endgame canonical ext-v1 Admin endpoints
	mux.HandleFunc("/ext/v1/health", s.withAuth(s.handleHealth))
	mux.HandleFunc("/ext/v1/admin/schema", s.withAuthMethod(http.MethodGet, s.handleAdminSchema))
	mux.HandleFunc("/ext/v1/admin/action", s.withAuthMethod(http.MethodPost, s.handleAdminAction))
	mux.HandleFunc("/ext/v1/admin/validate", s.withAuthMethod(http.MethodPost, s.handleAdminValidate))
	mux.HandleFunc("/ext/v1/admin/reload", s.withAuthMethod(http.MethodPost, s.handleAdminReload))
	if s.adminOnly {
		mux.HandleFunc("/ext/v1/admin/tune", s.withAuth(func(w http.ResponseWriter, _ *http.Request) {
			writeRPCError(w, http.StatusBadRequest, "offline_tune_unsupported", "live tune is unavailable in offline admin-only mode")
		}))
		return mux
	}
	mux.HandleFunc("/ext/v1/events", s.withAuthMethod(http.MethodGet, s.handleEvents))
	mux.HandleFunc("/ext/v1/admin/tune", s.withAuthMethod(http.MethodPost, s.handleAdminTune))
	mux.HandleFunc("/ext/v1/companion/manifest", s.withAuthMethod(http.MethodGet, s.handleCompanionManifest))
	mux.HandleFunc("/ext/v1/companion/state", s.withAuthMethod(http.MethodGet, s.handleCompanionState))
	mux.HandleFunc("/ext/v1/companion/tune", s.withAuthMethod(http.MethodPost, s.handleCompanionTune))
	mux.HandleFunc("/ext/v1/companion/action", s.withAuthMethod(http.MethodPost, s.handleCompanionAction))
	// Custom exact-matched Companion data routes
	mux.HandleFunc("/ext/v1/companion/comments", s.withAuthMethod(http.MethodGet, s.handleComments))
	mux.HandleFunc("/ext/v1/companion/reviews", s.withAuthMethod(http.MethodGet, s.handleReviews))
	mux.HandleFunc("/ext/v1/companion/review-detail", s.withAuthMethod(http.MethodGet, s.handleReviewDetail))
	mux.HandleFunc("/ext/v1/companion/browse", s.withAuthMethod(http.MethodGet, s.handleBrowse))
	mux.HandleFunc("/ext/v1/companion/select", s.withAuthMethod(http.MethodPost, s.handleSelect))
	return mux
}

func StartRPCServer(opts ServerOptions) (*RPCServer, error) {
	if opts.Engine == nil {
		return nil, fmt.Errorf("anime rpc: nil engine")
	}
	adminOnly := opts.AdminOnly || opts.Engine.IsOffline()
	rtDir := strings.TrimSpace(opts.RuntimeDir)
	if rtDir == "" && !adminOnly {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			return nil, err
		}
	}

	id := strings.TrimSpace(opts.InstanceID)
	if id == "" {
		if adminOnly {
			id = "offline-" + runtimehub.NewID(6)
		} else {
			id = runtimehub.NewID(4) // 8 hex chars -> keeps unix socket filename short (r-xxxxxxxx.sock)
		}
	}
	startedAt := opts.StartedAt
	if startedAt <= 0 {
		startedAt = time.Now().UnixMilli()
	}
	rpcSecret := strings.TrimSpace(opts.RPCSecret)
	if rpcSecret == "" {
		rpcSecret = runtimehub.NewID(32) // 64 hex chars (32 bytes)
	}

	ln, rpcNet, rpcAddr, err := openRPCListener(adminOnly, rtDir, id)
	if err != nil {
		return nil, err
	}

	s := &RPCServer{
		engine:       opts.Engine,
		adminOnly:    adminOnly,
		runtimeDir:   rtDir,
		configPath:   opts.ConfigPath,
		mpvConfigDir: opts.MpvConfigDir,
		mpvSocket:    opts.MpvSocket,
		mpvPID:       opts.MpvPID,
		instanceID:   id,
		startedAt:    startedAt,
		rpcNetwork:   rpcNet,
		rpcAddr:      rpcAddr,
		rpcSecret:    rpcSecret,
		listener:     ln,
		tuneSem:      make(chan struct{}, 1),
		revision:     1,
		sseSubs:      make(map[chan string]struct{}),
	}

	s.server = &http.Server{
		Handler:           s.buildMux(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = s.server.Serve(ln)
	}()

	if adminOnly {
		// NEVER write <runtimeDir>/instances/*.json in offline admin-only mode!
		if readyPath := strings.TrimSpace(opts.ReadyFile); readyPath != "" {
			if err := writeReadyFileAtomic(readyPath, s.rpcNetwork, s.rpcAddr, s.startedAt); err != nil {
				s.Close()
				return nil, fmt.Errorf("anime rpc: write ready file failed: %w", err)
			}
		}
		return s, nil
	}

	// Hook lightweight non-blocking SSE notifications when hotkeys/matching/file-switches mutate plugin state.
	opts.Engine.SetStateObserver(func(event string) {
		switch event {
		case "anime.state":
			s.bumpRevisionAndNotify(extensionStatePatch(opts.Engine.LatestExtensionState()), nil)
		case "anime.file":
			s.bumpRevisionAndNotify(extensionStatePatch(opts.Engine.LatestExtensionState()), []string{"comments", "reviews"})
			s.emitSchemaInvalidated()
		case "anime.comments":
			s.bumpRevisionAndNotify(extensionStatePatch(opts.Engine.LatestExtensionState()), []string{"comments", "reviews"})
		case "anime.schema":
			s.emitSchemaInvalidated()
		}
	})

	// Write transport-only registration ONCE on startup; delete ONCE on Close.
	if err := s.registerOnce(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *RPCServer) InstanceID() string { return s.instanceID }
func (s *RPCServer) RPCNetwork() string { return s.rpcNetwork }
func (s *RPCServer) RPCAddr() string    { return s.rpcAddr }

func (s *RPCServer) extensionDecl() runtimehub.ExtensionDecl {
	decl := runtimehub.ExtensionDecl{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        PluginID,
		DisplayName:     DisplayNameEN,
		DisplayNameL10n: map[string]string{
			"en":    DisplayNameEN,
			"zh-CN": DisplayNameZH,
		},
		ConfigFile: "script-opts/uvu_plugin.json",
		ConfigMode: "0600",
		Capabilities: runtimehub.ExtensionCapabilities{
			AdminSchema: true,
			AdminSave:   true,
			AdminAction: true,
		},
	}
	if s.adminOnly {
		return decl
	}
	decl.Capabilities.AdminTune = true
	decl.Capabilities.CompanionManifest = true
	decl.Capabilities.CompanionState = true
	decl.Capabilities.CompanionTune = true
	decl.Capabilities.CompanionAction = true
	decl.Capabilities.Events = true
	decl.AllowedCompanionRoutes = []string{
		"GET /ext/v1/companion/comments",
		"GET /ext/v1/companion/reviews",
		"GET /ext/v1/companion/review-detail",
		"GET /ext/v1/companion/browse",
		"POST /ext/v1/companion/select",
	}
	return decl
}

func (s *RPCServer) registerOnce() error {
	rec := runtimehub.InstanceRecord{
		InstanceID:   s.instanceID,
		Role:         "extension",
		PID:          os.Getpid(),
		MpvPID:       s.mpvPID,
		MpvSocket:    s.mpvSocket,
		MpvConfigDir: s.mpvConfigDir,
		RPCNetwork:   s.rpcNetwork,
		RPCAddr:      s.rpcAddr,
		RPCSecret:    s.rpcSecret,
		StartedAt:    s.startedAt,
	}
	_, err := runtimehub.Register(s.runtimeDir, rec)
	return err
}

func (s *RPCServer) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	for ch := range s.sseSubs {
		close(ch)
		delete(s.sseSubs, ch)
	}
	s.mu.Unlock()

	if !s.adminOnly {
		if s.engine != nil {
			s.engine.SetStateObserver(nil)
		}
		runtimehub.Unregister(s.runtimeDir, s.instanceID, s.rpcNetwork, s.rpcAddr)
	}
	_ = s.listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = s.server.Shutdown(ctx)
}

func (s *RPCServer) emitSchemaInvalidated() {
	raw, err := json.Marshal(map[string]any{"pluginId": PluginID})
	if err != nil {
		return
	}
	frame := "event: schema.invalidated\ndata: " + string(raw) + "\n\n"
	s.mu.Lock()
	for ch := range s.sseSubs {
		select {
		case ch <- frame:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *RPCServer) bumpRevisionAndNotify(patch map[string]any, invalidateViews []string) int64 {
	s.mu.Lock()
	s.revision++
	rev := s.revision
	var frames []string
	if len(patch) > 0 {
		raw, err := json.Marshal(map[string]any{
			"pluginId": PluginID,
			"revision": rev,
			"patch":    patch,
		})
		if err == nil && len(raw) < 15000 {
			frames = append(frames, "event: state.changed\ndata: "+string(raw)+"\n\n")
		}
	}
	if len(invalidateViews) > 0 {
		raw, err := json.Marshal(map[string]any{
			"pluginId": PluginID,
			"viewIds":  invalidateViews,
		})
		if err == nil {
			frames = append(frames, "event: view.invalidated\ndata: "+string(raw)+"\n\n")
		}
	}
	for ch := range s.sseSubs {
		for _, f := range frames {
			select {
			case ch <- f:
			default:
			}
		}
	}
	s.mu.Unlock()
	return rev
}

func (s *RPCServer) currentRevision() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

func isZhReq(r *http.Request) bool {
	loc := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Mpvhub-Locale")))
	return loc == "" || strings.HasPrefix(loc, "zh")
}

func pickLoc(zh bool, zhText, enText string) string {
	if zh {
		return zhText
	}
	return enText
}

func (s *RPCServer) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.rpcSecret != "" {
			want := "Bearer " + s.rpcSecret
			got := r.Header.Get("Authorization")
			if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
				writeRPCError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
				return
			}
		}
		next(w, r)
	}
}

func (s *RPCServer) withAuthMethod(method string, next http.HandlerFunc) http.HandlerFunc {
	return s.withAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			writeRPCError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method_not_allowed")
			return
		}
		next(w, r)
	})
}

func writeRPCJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeRPCError(w http.ResponseWriter, status int, code, msg string) {
	writeRPCJSON(w, status, map[string]string{"code": code, "error": msg})
}

func extensionStatePatch(extSt app.ExtensionStateSnapshot) map[string]any {
	patch := map[string]any{
		"renderMode":          extSt.RenderMode,
		"danmakuEnabled":      extSt.DanmakuEnabled,
		"danmakuCount":        extSt.DanmakuCount,
		"danmakuOpacity":      extSt.DanmakuOpacity,
		"danmakuFontSize":     extSt.DanmakuFontSize,
		"offsetSec":           extSt.OffsetSec,
		"matchTitle":          extSt.MatchTitle,
		"matchMethod":         extSt.MatchMethod,
		"bangumiSubjectId":    extSt.BangumiSubjectID,
		"bangumiSubjectTitle": extSt.BangumiSubjectTitle,
		"bangumiEpisodeId":    extSt.BangumiEpisodeID,
		"bangumiEpisodeTitle": extSt.BangumiEpisodeTitle,
		"bangumiConflict":     extSt.BangumiConflict,
		"bangumiLoading":      extSt.BangumiLoading,
	}
	if extSt.BangumiEpisodeSort != nil {
		patch["bangumiEpisodeSort"] = *extSt.BangumiEpisodeSort
	} else {
		patch["bangumiEpisodeSort"] = nil
	}
	return patch
}

func (s *RPCServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeRPCError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method_not_allowed")
		return
	}
	writeRPCJSON(w, http.StatusOK, runtimehub.HealthResponse{
		OK:              true,
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		InstanceID:      s.instanceID,
		StartedAt:       s.startedAt,
		Extensions:      []runtimehub.ExtensionDecl{s.extensionDecl()},
	})
}

func (s *RPCServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeRPCError(w, http.StatusInternalServerError, "stream_unsupported", "stream_unsupported")
		return
	}
	ch := make(chan string, 16)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		writeRPCError(w, http.StatusServiceUnavailable, "closing", "closing")
		return
	}
	s.sseSubs[ch] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.sseSubs, ch)
		s.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	_, _ = w.Write([]byte(": connected\n\n"))
	fl.Flush()

	hb := time.NewTicker(25 * time.Second)
	defer hb.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case frame, open := <-ch:
			if !open {
				return
			}
			if _, err := w.Write([]byte(frame)); err != nil {
				return
			}
			fl.Flush()
		case <-hb.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

func (s *RPCServer) applyTuneWithSeq(w http.ResponseWriter, r *http.Request) {
	var patch app.DanmakuTunePatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&patch); err != nil {
		writeRPCError(w, http.StatusBadRequest, "invalid_json", "invalid_json")
		return
	}

	// Strictly serialize clientSeq check + ApplyLiveDanmakuTune + lastSeq update so concurrent
	// /tune requests can never apply out of order (and release s.mu before calling into Engine
	// so SetStateObserver callbacks never deadlock).
	select {
	case s.tuneSem <- struct{}{}:
		defer func() { <-s.tuneSem }()
	case <-r.Context().Done():
		writeRPCError(w, http.StatusServiceUnavailable, "request_canceled", r.Context().Err().Error())
		return
	}

	s.mu.Lock()
	if patch.ClientSeq > 0 && patch.ClientSeq <= s.lastSeq {
		last := s.lastSeq
		rev := s.revision
		s.mu.Unlock()
		snap, err := s.engine.SnapshotLiveState(r.Context())
		if err != nil {
			writeRPCError(w, http.StatusServiceUnavailable, "engine_unavailable", err.Error())
			return
		}
		writeRPCJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"stale":     true,
			"clientSeq": last,
			"revision":  rev,
			"state":     snap.ToExtensionState(),
		})
		return
	}
	revBefore := s.revision
	s.mu.Unlock()

	snap, err := s.engine.ApplyLiveDanmakuTune(r.Context(), patch)
	if err != nil {
		writeRPCError(w, http.StatusServiceUnavailable, "engine_unavailable", err.Error())
		return
	}

	s.mu.Lock()
	if patch.ClientSeq > s.lastSeq {
		s.lastSeq = patch.ClientSeq
	}
	last := s.lastSeq
	rev := s.revision
	s.mu.Unlock()

	extSt := snap.ToExtensionState()
	if rev == revBefore {
		rev = s.bumpRevisionAndNotify(extensionStatePatch(extSt), nil)
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"stale":     false,
		"clientSeq": last,
		"revision":  rev,
		"state":     extSt,
	})
}

func (s *RPCServer) handleAdminTune(w http.ResponseWriter, r *http.Request) {
	s.applyTuneWithSeq(w, r)
}

func (s *RPCServer) handleAdminReload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ConfigPath string `json:"configPath"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req)
	cfgPath := strings.TrimSpace(req.ConfigPath)
	if cfgPath == "" {
		cfgPath = s.configPath
	}
	revBefore := s.currentRevision()
	snap, err := s.engine.ReloadConfigFromFile(r.Context(), cfgPath)
	if err != nil {
		writeRPCError(w, http.StatusInternalServerError, "reload_failed", err.Error())
		return
	}
	if s.adminOnly {
		writeRPCJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	extSt := snap.ToExtensionState()
	rev := s.currentRevision()
	if rev == revBefore {
		rev = s.bumpRevisionAndNotify(extensionStatePatch(extSt), nil)
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"revision": rev,
		"state":    extSt,
	})
}
