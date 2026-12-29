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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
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

	var ln net.Listener
	var rpcNet, rpcAddr string
	var err error
	if adminOnly || runtime.GOOS == "windows" {
		// In --admin-only mode always bind loopback TCP 127.0.0.1:0 with 64-hex Bearer auth:
		// works identically across Linux/macOS/Windows, avoids 100-byte Unix path limits, and leaves zero socket files.
		rpcNet = "tcp"
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		rpcAddr = ln.Addr().String()
	} else {
		rpcNet = "unix"
		rpcAddr, err = runtimehub.SocketPath(rtDir, "r-"+id+".sock")
		if err != nil {
			return nil, err
		}
		_ = os.Remove(rpcAddr)
		ln, err = net.Listen("unix", rpcAddr)
		if err != nil {
			return nil, err
		}
		if cerr := os.Chmod(rpcAddr, 0o600); cerr != nil {
			_ = ln.Close()
			_ = os.Remove(rpcAddr)
			return nil, cerr
		}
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

	mux := http.NewServeMux()
	// Endgame canonical ext-v1 Admin endpoints
	mux.HandleFunc("/ext/v1/health", s.withAuth(s.handleHealth))
	mux.HandleFunc("/ext/v1/admin/schema", s.withAuth(s.handleAdminSchema))
	mux.HandleFunc("/ext/v1/admin/action", s.withAuth(s.handleAdminAction))
	mux.HandleFunc("/ext/v1/admin/validate", s.withAuth(s.handleAdminValidate))
	mux.HandleFunc("/ext/v1/admin/reload", s.withAuth(s.handleAdminReload))
	if adminOnly {
		mux.HandleFunc("/ext/v1/admin/tune", s.withAuth(func(w http.ResponseWriter, r *http.Request) {
			writeRPCJSON(w, http.StatusBadRequest, map[string]string{
				"code":  "offline_tune_unsupported",
				"error": "live tune is unavailable in offline admin-only mode",
			})
		}))
	} else {
		mux.HandleFunc("/ext/v1/events", s.withAuth(s.handleEvents))
		mux.HandleFunc("/ext/v1/admin/tune", s.withAuth(s.handleAdminTune))
		mux.HandleFunc("/ext/v1/companion/manifest", s.withAuth(s.handleCompanionManifest))
		mux.HandleFunc("/ext/v1/companion/state", s.withAuth(s.handleCompanionState))
		mux.HandleFunc("/ext/v1/companion/tune", s.withAuth(s.handleCompanionTune))
		mux.HandleFunc("/ext/v1/companion/action", s.withAuth(s.handleCompanionAction))
		// Custom exact-matched Companion data routes
		mux.HandleFunc("/ext/v1/companion/comments", s.withAuth(s.handleComments))
		mux.HandleFunc("/ext/v1/companion/reviews", s.withAuth(s.handleReviews))
		mux.HandleFunc("/ext/v1/companion/review-detail", s.withAuth(s.handleReviewDetail))
		mux.HandleFunc("/ext/v1/companion/browse", s.withAuth(s.handleBrowse))
		mux.HandleFunc("/ext/v1/companion/select", s.withAuth(s.handleSelect))
	}

	s.server = &http.Server{
		Handler:           mux,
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
	l10n := map[string]string{
		"en":    DisplayNameEN,
		"zh-CN": DisplayNameZH,
	}
	if s.adminOnly {
		return runtimehub.ExtensionDecl{
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			PluginID:        PluginID,
			DisplayName:     DisplayNameEN,
			DisplayNameL10n: l10n,
			ConfigFile:      "script-opts/uvu_plugin.json",
			ConfigMode:      "0600",
			Capabilities: runtimehub.ExtensionCapabilities{
				AdminSchema: true,
				AdminTune:   false,
				AdminSave:   true,
				AdminAction: true,
			},
		}
	}
	return runtimehub.ExtensionDecl{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        PluginID,
		DisplayName:     DisplayNameEN,
		DisplayNameL10n: l10n,
		ConfigFile:      "script-opts/uvu_plugin.json",
		ConfigMode:      "0600",
		Capabilities: runtimehub.ExtensionCapabilities{
			AdminSchema:       true,
			AdminTune:         true,
			AdminSave:         true,
			AdminAction:       true,
			CompanionManifest: true,
			CompanionState:    true,
			CompanionTune:     true,
			CompanionAction:   true,
			Events:            true,
		},
		AllowedCompanionRoutes: []string{
			"GET /ext/v1/companion/comments",
			"GET /ext/v1/companion/reviews",
			"GET /ext/v1/companion/review-detail",
			"GET /ext/v1/companion/browse",
			"POST /ext/v1/companion/select",
		},
	}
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
				writeRPCJSON(w, http.StatusUnauthorized, map[string]string{"code": "unauthorized", "error": "unauthorized"})
				return
			}
		}
		next(w, r)
	}
}

func writeRPCJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *RPCServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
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
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeRPCJSON(w, http.StatusInternalServerError, map[string]string{"code": "stream_unsupported", "error": "stream_unsupported"})
		return
	}
	ch := make(chan string, 16)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "closing", "error": "closing"})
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

func describeDandanSource(cfg config.Config, zh bool) string {
	if cfg.DandanplayUseProxy {
		if strings.TrimSpace(cfg.DandanplayProxyURL) != "" {
			return pickLoc(zh, "自建弹幕网关", "Self-Hosted Relay")
		}
		if security.HasOfficialDandanplayProxy() {
			return pickLoc(zh, "内置官方网关 (cfdanban)", "Built-in Relay (cfdanban)")
		}
		return pickLoc(zh, "网关地址未填（仅本地 .xml）", "Relay URL Missing (Local .xml)")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.DandanplayBaseURL), "/")
	if base != "" && !strings.EqualFold(base, config.DefaultDandanplayBaseURL) {
		return pickLoc(zh, "自定义弹幕接口", "Custom Danmaku API")
	}
	hasID := strings.TrimSpace(cfg.DandanplayAppID) != ""
	hasSecret := strings.TrimSpace(cfg.DandanplayAppSecret) != "" || strings.TrimSpace(os.Getenv("UVU_DANDANPLAY_APP_SECRET")) != ""
	switch {
	case hasID && hasSecret:
		return pickLoc(zh, "自备弹弹play 凭证", "Own Dandanplay Credentials")
	case hasID || hasSecret:
		return pickLoc(zh, "弹弹play 凭证不完整", "Incomplete Dandanplay Creds")
	default:
		return pickLoc(zh, "本地 .xml 离线模式（未配在线凭证）", "Local .xml Only (No Online Creds)")
	}
}

func describeBangumiSource(cfg config.Config, zh bool) string {
	if !cfg.BangumiCommentsEnabled {
		return pickLoc(zh, "已关闭", "Disabled")
	}
	preset := strings.ToUpper(strings.TrimSpace(cfg.BangumiSourcePreset))
	if preset == "GATEWAY" {
		if strings.TrimSpace(cfg.BangumiGatewayURL) != "" {
			return pickLoc(zh, "自建 Bangumi 网关", "Self-Hosted Relay")
		}
		if security.HasOfficialBangumiGateway() {
			return pickLoc(zh, "内置官方网关 (cfdanban)", "Built-in Relay (cfdanban)")
		}
		return pickLoc(zh, "官方直连（网关未配自动回退）", "Official Direct (Fallback)")
	}
	if preset == "CUSTOM" {
		return pickLoc(zh, "自定义接口", "Custom API")
	}
	return pickLoc(zh, "官方直连", "Official Direct")
}

func describeChConvert(mode int, zh bool) string {
	switch mode {
	case 0:
		return pickLoc(zh, "保持原样", "Off (Original)")
	case 2:
		return pickLoc(zh, "自动转繁体", "To Traditional")
	default:
		return pickLoc(zh, "自动转简体", "To Simplified")
	}
}

func describeCacheStatus(danmakuFiles, matchEntries int, diskEnabled, zh bool) string {
	if !diskEnabled {
		if matchEntries > 0 {
			return fmt.Sprintf(pickLoc(zh, "磁盘缓存已关 · %d 条匹配记录", "Disk Cache Off · %d match records"), matchEntries)
		}
		return pickLoc(zh, "磁盘缓存已关", "Disk Cache Off")
	}
	switch {
	case danmakuFiles > 0 && matchEntries > 0:
		return fmt.Sprintf(pickLoc(zh, "%d 集弹幕 · %d 条匹配记录", "%d cached eps · %d matches"), danmakuFiles, matchEntries)
	case danmakuFiles > 0:
		return fmt.Sprintf(pickLoc(zh, "已缓存 %d 集弹幕", "%d cached episodes"), danmakuFiles)
	case matchEntries > 0:
		return fmt.Sprintf(pickLoc(zh, "%d 条匹配记录", "%d match records"), matchEntries)
	default:
		return pickLoc(zh, "已启用 · 暂无缓存", "Enabled · Empty")
	}
}

// handleAdminSchema returns the endgame flat fields[] + groups[] schema respecting X-Mpvhub-Locale.
func (s *RPCServer) handleAdminSchema(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	zh := isZhReq(r)
	snap, err := s.engine.SnapshotLiveState(r.Context())
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	ddSrc := describeDandanSource(snap.Config, zh)
	bgmSrc := describeBangumiSource(snap.Config, zh)

	var statusItems []map[string]any
	if s.adminOnly {
		dmFiles, matchEntries, diskEnabled := s.engine.CacheSummary(r.Context())
		statusItems = []map[string]any{
			{"label": pickLoc(zh, "弹幕数据源", "Danmaku Source"), "value": ddSrc},
			{"label": pickLoc(zh, "Bangumi 评论", "Bangumi Comments"), "value": bgmSrc},
			{"label": pickLoc(zh, "繁简转换", "Chinese Conversion"), "value": describeChConvert(snap.Config.DanmakuChConvert, zh)},
			{"label": pickLoc(zh, "本地缓存", "Local Cache"), "value": describeCacheStatus(dmFiles, matchEntries, diskEnabled, zh)},
		}
	} else {
		matchText := snap.MatchTitle
		if matchText == "" {
			matchText = pickLoc(zh, "未匹配", "Unmatched")
		}
		statusItems = []map[string]any{
			{"label": pickLoc(zh, "数据源", "Data Sources"), "value": ddSrc + " · " + bgmSrc},
			{"label": pickLoc(zh, "渲染模式", "Render Mode"), "value": snap.RenderMode},
			{"label": pickLoc(zh, "已载入弹幕", "Danmaku Loaded"), "value": fmt.Sprintf("%d", snap.DanmakuCount)},
			{"label": pickLoc(zh, "当前匹配", "Matched"), "value": matchText},
			{"label": pickLoc(zh, "当前生效偏移", "Effective Offset"), "value": fmt.Sprintf("%+.1fs", snap.OffsetSec)},
		}
	}

	canLive := !s.adminOnly
	hasBuiltInDandan := security.HasOfficialDandanplayProxy()
	hasBuiltInBangumi := security.HasOfficialBangumiGateway()
	hasBuiltInRelay := hasBuiltInDandan || hasBuiltInBangumi
	networkGroupDesc := pickLoc(zh,
		"本地 .xml 弹幕与 Bangumi 评论免配置即用；如需在线弹幕，可展开填写自有弹弹play 凭证、自建 cfdanban 网关或全局代理",
		"Local .xml danmaku and Bangumi comments work out of the box; expand to configure Dandanplay credentials, a self-hosted cfdanban relay, or a proxy")
	if hasBuiltInRelay {
		networkGroupDesc = pickLoc(zh,
			"默认已配置好内置源，普通用户留空即可；进阶用户可展开改用自有凭证、自建 cfdanban 网关或全局代理",
			"Built-in defaults are ready out of the box — leave blank for normal use; expand to configure custom credentials, a self-hosted relay, or a proxy")
	}

	dandanUseProxyDesc := pickLoc(zh,
		"通过只读 cfdanban 网关代签请求（仅发视频前 16MB 哈希与文件名，零追踪）。当前构建未内置官方网关，开启时必须在下方填写自建 cfdanban 地址；或关闭此开关改填自有弹弹play AppID/AppSecret，也可仅用本地 .xml",
		"Routes Dandanplay through a read-only cfdanban relay (sends only 16 MiB prefix MD5 & filename; zero tracking). This build has no built-in relay — enter a self-hosted cfdanban URL below when enabled, or turn off to use direct API credentials or local .xml")
	dandanProxyURLDesc := pickLoc(zh,
		"开启上方 cfdanban 网关时必填（当前构建未内置官方网关）；关闭网关直连或仅用本地 .xml 时留空",
		"Required when cfdanban relay is enabled (no built-in relay in this build); leave blank when relay is off (direct credentials or local .xml)")
	dandanProxyURLPlaceholder := pickLoc(zh,
		"https://api.example.com/dandan（自建 cfdanban 地址）",
		"https://api.example.com/dandan (self-hosted cfdanban URL)")
	dandanProxyAPIKeyDesc := pickLoc(zh,
		"0600 只写保护；仅当自建 cfdanban 网关需要认证密钥时填写（留空保留磁盘原值）",
		"Saved with 0600 write-only protection; set only if your self-hosted cfdanban relay requires an API key (leave blank to keep disk value)")
	if hasBuiltInDandan {
		dandanUseProxyDesc = pickLoc(zh,
			"通过只读网关代签请求（仅发视频前 16MB 哈希与文件名，零追踪）。发行版开启后留空下方地址即自动用内置网关；关闭后可填自有弹弹play AppID/AppSecret，或仅用本地 .xml",
			"Routes Dandanplay through a read-only cfdanban relay (sends only 16 MiB prefix MD5 & filename; zero tracking). Leave URL blank for built-in relay, or disable to use your own AppID/AppSecret or local .xml")
		dandanProxyURLDesc = pickLoc(zh,
			"一般留空即可（自动使用内置官方网关）；仅自建 cfdanban 时填写",
			"Usually leave blank to use the built-in relay; set only for a self-hosted cfdanban instance")
		dandanProxyURLPlaceholder = pickLoc(zh,
			"留空使用内置网关；自建填 https://api.example.com/dandan",
			"Blank = built-in relay; self-hosted: https://api.example.com/dandan")
		dandanProxyAPIKeyDesc = pickLoc(zh,
			"0600 只写保护；一般留空即可（留空保留磁盘原值，或自动使用内置网关 Key）",
			"Saved with 0600 write-only protection; leave blank to keep existing value or use built-in key")
	}

	bangumiGatewayOptionLabel := pickLoc(zh,
		"网关代理 (GATEWAY · 需自建 cfdanban)",
		"Relay Gateway (GATEWAY · Self-Hosted cfdanban)")
	bangumiGatewayURLDesc := pickLoc(zh,
		"选择 GATEWAY 时必填（当前构建未内置官方网关）；使用官方直连 (OFFICIAL) 时留空",
		"Required when GATEWAY is selected (no built-in relay in this build); leave blank when using Official Direct")
	bangumiGatewayURLPlaceholder := pickLoc(zh,
		"https://api.example.com/bgm（自建 cfdanban 地址）",
		"https://api.example.com/bgm (self-hosted cfdanban URL)")
	bangumiGatewayAPIKeyDesc := pickLoc(zh,
		"0600 只写保护；仅当自建 Bangumi 网关需要认证密钥时填写（留空保留磁盘原值）",
		"Saved with 0600 write-only protection; set only if your self-hosted Bangumi gateway requires an API key (leave blank to keep disk value)")
	if hasBuiltInBangumi {
		bangumiGatewayOptionLabel = pickLoc(zh,
			"网关代理 (GATEWAY · 官方/自建 cfdanban)",
			"Relay Gateway (GATEWAY · Official/Self-Hosted cfdanban)")
		bangumiGatewayURLDesc = pickLoc(zh,
			"一般留空即可（选 GATEWAY 时自动使用内置官方网关）；仅自建时填写",
			"Usually leave blank to use built-in relay when GATEWAY is selected; set only for self-hosting")
		bangumiGatewayURLPlaceholder = pickLoc(zh,
			"留空使用内置网关；自建填 https://api.example.com/bgm",
			"Blank = built-in relay; self-hosted: https://api.example.com/bgm")
		bangumiGatewayAPIKeyDesc = pickLoc(zh,
			"0600 只写保护；一般留空即可（留空保留磁盘原值，或自动使用内置网关 Key）",
			"Saved with 0600 write-only protection; leave blank to keep disk value or use built-in key")
	}
	basicGroupDesc := pickLoc(zh,
		"调节弹幕显示、透明度、字号、速度与繁简转换，拖动即实时预览",
		"Adjust visibility, opacity, size, speed, and Chinese conversion with live preview")
	if s.adminOnly {
		basicGroupDesc = pickLoc(zh,
			"调节弹幕显示、透明度、字号、速度与繁简转换，保存后下次打开 mpv 自动生效",
			"Adjust visibility, opacity, size, speed, and Chinese conversion; saved changes apply next time mpv starts")
	}
	clearCacheDesc := pickLoc(zh,
		"清除本地弹幕与 Bangumi 缓存并重新匹配当前视频",
		"Clear cached danmaku and Bangumi matches, then refresh current video")
	if s.adminOnly {
		clearCacheDesc = pickLoc(zh,
			"清除本地磁盘弹幕缓存与番剧匹配记录（不影响你的插件设置）",
			"Clear cached danmaku files and match records (keeps your settings intact)")
	}
	defaultFontHint := fmt.Sprintf(
		pickLoc(zh, "留空使用系统默认（当前：%s）", "Blank = OS default (%s)"),
		config.DefaultFontNameForOS(),
	)

	writeRPCJSON(w, http.StatusOK, map[string]any{
		"protocolVersion": runtimehub.ProtocolVersionV1,
		"schemaVersion":   1,
		"pluginId":        PluginID,
		"displayName":     pickLoc(zh, DisplayNameZH, DisplayNameEN),
		"configFile":      "script-opts/uvu_plugin.json",
		"configMode":      "0600",
		"statusItems":     statusItems,
		"actions": []map[string]any{
			{
				"id":              "test_connection",
				"label":           pickLoc(zh, "测试接口连通性", "Test Connection"),
				"description":     pickLoc(zh, "使用当前表单草稿（无需先保存）检测弹幕源与 Bangumi 连通性", "Check DanDanPlay and Bangumi reachability using your current unsaved form values"),
				"passDraftValues": true,
			},
			{
				"id":          "clear_cache",
				"label":       pickLoc(zh, "清理本地缓存", "Clear Local Cache"),
				"description": clearCacheDesc,
				"variant":     "danger",
			},
		},
		"values":      app.SanitizedConfigMap(snap.Config),
		"secretState": app.BuildSecretState(snap.Config),
		"groups": []map[string]any{
			{
				"id":          "danmaku-basic",
				"label":       pickLoc(zh, "弹幕外观与基础", "Danmaku Look & Feel"),
				"description": basicGroupDesc,
				"collapsible": false,
			},
			{
				"id":          "danmaku-filter",
				"label":       pickLoc(zh, "过滤防剧透与评论习惯", "Filters & Comments"),
				"description": pickLoc(zh, "合并刷屏、按关键词/来源屏蔽弹幕，以及评论抽屉联动设置", "Reduce spam, block spoiler keywords/sources, and tune comments drawer behavior"),
				"collapsible": false,
			},
			{
				"id":          "network-sources",
				"label":       pickLoc(zh, "数据源、网关与凭证（进阶 · 0600 保护）", "Data Sources, Relay & Credentials (Advanced · 0600)"),
				"description": networkGroupDesc,
				"collapsible": true,
			},
			{
				"id":          "cache-advanced",
				"label":       pickLoc(zh, "本地缓存与离线弹幕（进阶）", "Local Cache & Offline Sidecar (Advanced)"),
				"description": pickLoc(zh, "控制本地 .xml 离线弹幕自动加载与磁盘缓存策略", "Control automatic local .xml loading and disk caching"),
				"collapsible": true,
			},
		},
		"fields": []map[string]any{
			// --- Group 1: Danmaku Look & Feel (highest frequency first) ---
			{
				"key": "danmakuEnabled", "group": "danmaku-basic",
				"label":       pickLoc(zh, "默认开启弹幕", "Enable Danmaku"),
				"description": pickLoc(zh, "播放视频时自动加载并显示弹幕（播放中可按 Shift+D 随时开关）", "Show danmaku automatically during playback (press Shift+D anytime to toggle)"),
				"type": "bool", "default": true, "live": canLive,
			},
			{
				"key": "danmakuOpacity", "group": "danmaku-basic",
				"label":       pickLoc(zh, "不透明度", "Opacity"),
				"description": pickLoc(zh, "1.0 为完全不透明，调低更不挡画面（推荐 0.75–0.90）", "1.0 is fully opaque; lower values keep the video clearer (0.75–0.90 recommended)"),
				"type": "range", "default": 0.88, "min": 0.1, "max": 1.0, "step": 0.05, "live": canLive,
			},
			{
				"key": "danmakuFontSize", "group": "danmaku-basic",
				"label":       pickLoc(zh, "弹幕字号", "Font Size"),
				"description": pickLoc(zh, "基于 1080p 画布缩放，自动适配窗口大小（推荐 34–42 px）", "Scaled relative to a 1080p canvas (34–42 px recommended)"),
				"type": "range", "default": 38, "min": 16, "max": 72, "step": 1, "unit": "px", "live": canLive,
			},
			{
				"key": "danmakuDurationSec", "group": "danmaku-basic",
				"label":       pickLoc(zh, "飘过屏幕时长", "Scroll Duration"),
				"description": pickLoc(zh, "单条滚动弹幕横跨屏幕的秒数：越小越快，越大越慢", "Seconds for a scrolling comment to cross the screen: lower = faster, higher = slower"),
				"type": "range", "default": 8, "min": 3, "max": 16, "step": 0.5, "unit": "s", "live": canLive,
			},
			{
				"key": "danmakuAreaRatio", "group": "danmaku-basic",
				"label":       pickLoc(zh, "显示区域占比", "Screen Area Ratio"),
				"description": pickLoc(zh, "限制弹幕仅出现在画面上方，默认 0.78 自动避开底部字幕区", "Restrict danmaku to the top portion of the screen; 0.78 leaves room for bottom subtitles"),
				"type": "range", "default": 0.78, "min": 0.25, "max": 1.0, "step": 0.05, "live": canLive,
			},
			{
				"key": "danmakuMaxLines", "group": "danmaku-basic",
				"label":       pickLoc(zh, "最大同屏行数", "Max Lines"),
				"description": pickLoc(zh, "控制同屏弹幕密度上限，数值越小画面越清爽", "Caps simultaneous danmaku rows on screen; lower values reduce visual clutter"),
				"type": "range", "default": 12, "min": 2, "max": 24, "step": 1, "live": canLive,
			},
			{
				"key": "danmakuChConvert", "group": "danmaku-basic",
				"label":       pickLoc(zh, "本地繁简转换", "Chinese Conversion"),
				"description": pickLoc(zh, "纯本地离线转换，无损切换且对本地 .xml 与在线弹幕均生效", "Offline local converter; switches losslessly for both online danmaku and local .xml files"),
				"type": "select", "default": 1, "live": canLive,
				"options": []map[string]any{
					{"value": 0, "label": pickLoc(zh, "保持原样（不转换）", "Off (Keep Original)")},
					{"value": 1, "label": pickLoc(zh, "自动转为简体中文（推荐）", "Convert to Simplified Chinese (Recommended)")},
					{"value": 2, "label": pickLoc(zh, "自动转为繁体中文", "Convert to Traditional Chinese")},
				},
			},
			{
				"key": "danmakuStrokeWidth", "group": "danmaku-basic",
				"label":       pickLoc(zh, "描边粗细", "Outline Width"),
				"description": pickLoc(zh, "黑色描边让浅色画面上的弹幕依然清晰易读", "Dark outline keeps text readable over bright scenes"),
				"type": "range", "default": 2.2, "min": 0, "max": 6, "step": 0.2, "unit": "px", "live": canLive,
			},
			{
				"key": "danmakuBold", "group": "danmaku-basic",
				"label":       pickLoc(zh, "粗体显示", "Bold Text"),
				"description": pickLoc(zh, "加粗弹幕字体以提升高速滚动时的辨识度", "Use bold strokes for better readability while scrolling"),
				"type": "bool", "default": true, "live": canLive,
			},
			{
				"key": "danmakuFontName", "group": "danmaku-basic",
				"label":       pickLoc(zh, "弹幕字体", "Danmaku Font"),
				"description": pickLoc(zh, "填写系统已安装的字体族名称，留空自动使用系统默认中文字体", "Installed font family name; leave blank to use the OS default CJK font"),
				"type": "string", "placeholder": defaultFontHint, "live": canLive,
			},
			{
				"key": "hudFontName", "group": "danmaku-basic",
				"label":       pickLoc(zh, "评论与匹配面板字体", "Comments & Matcher HUD Font"),
				"description": pickLoc(zh, "留空自动跟随上方弹幕字体", "Leave blank to follow the danmaku font above"),
				"type": "string", "placeholder": pickLoc(zh, "留空跟随弹幕字体", "Follow danmaku font"), "live": canLive,
			},
			{
				"key": "danmakuOffsetSec", "group": "danmaku-basic",
				"label":       pickLoc(zh, "默认时间偏移", "Default Time Offset"),
				"description": pickLoc(zh, "正数延后弹幕、负数提前弹幕（播放中可按 Alt+[ / Alt+] 临时微调）", "Positive delays danmaku, negative advances (use Alt+[ / Alt+] for temporary per-episode tweaks)"),
				"type": "range", "default": 0, "min": -30, "max": 30, "step": 0.5, "unit": "s", "live": canLive,
			},

			// --- Group 2: Filters & Comments Behavior ---
			{
				"key": "danmakuMergeDuplicates", "group": "danmaku-filter",
				"label":       pickLoc(zh, "合并重复刷屏弹幕", "Merge Duplicate Spam"),
				"description": pickLoc(zh, "5 秒内相同内容自动合并为「原文 ×N」，大幅减少遮挡", "Collapses identical comments within 5 seconds into \"text ×N\""),
				"type": "bool", "default": true, "live": canLive,
			},
			{
				"key": "danmakuShowScroll", "group": "danmaku-filter",
				"label": pickLoc(zh, "显示滚动弹幕", "Show Scrolling Danmaku"),
				"type":  "bool", "default": true, "live": canLive,
			},
			{
				"key": "danmakuShowTop", "group": "danmaku-filter",
				"label": pickLoc(zh, "显示顶部弹幕", "Show Top Danmaku"),
				"type":  "bool", "default": true, "live": canLive,
			},
			{
				"key": "danmakuShowBottom", "group": "danmaku-filter",
				"label":       pickLoc(zh, "显示底部弹幕", "Show Bottom Danmaku"),
				"description": pickLoc(zh, "会自动堆叠在字幕区上方；若仍觉得挡视线可关闭", "Stacked above the subtitle safe zone; turn off if distracting"),
				"type": "bool", "default": true, "live": canLive,
			},
			{
				"key": "danmakuShowColored", "group": "danmaku-filter",
				"label":       pickLoc(zh, "显示彩色弹幕", "Show Colored Danmaku"),
				"description": pickLoc(zh, "关闭后仅保留白色弹幕，观感更统一柔和", "Turn off to hide non-white danmaku for a cleaner look"),
				"type": "bool", "default": true, "live": canLive,
			},
			{
				"key": "danmakuBlockedKeywords", "group": "danmaku-filter",
				"label":       pickLoc(zh, "屏蔽关键词 / 正则", "Blocked Keywords / Regex"),
				"description": pickLoc(zh, "逗号或换行分隔；自动兼容简繁体；以 re: 开头可写正则（如 re:^第一+$）", "Comma or newline separated; matches across Simplified/Traditional; prefix with re: for regex (e.g. re:^first+$)"),
				"placeholder": pickLoc(zh, "剧透, 打卡, re:^第一+$", "spoiler, re:^spam$"),
				"type": "tags", "live": canLive,
			},
			{
				"key": "danmakuBlockedSources", "group": "danmaku-filter",
				"label":       pickLoc(zh, "屏蔽弹幕来源平台", "Blocked Danmaku Sources"),
				"description": pickLoc(zh, "逗号或换行分隔要过滤的弹幕来源，例如 BiliBili、AcFun、Gamer、QQ", "Comma or newline separated source tags to hide, e.g. BiliBili, AcFun, Gamer, QQ"),
				"placeholder": "BiliBili, AcFun, Gamer",
				"type": "tags", "live": canLive,
			},
			{
				"key": "bangumiCommentsEnabled", "group": "danmaku-filter",
				"label":       pickLoc(zh, "启用 Bangumi 单集评论与长评", "Enable Bangumi Comments & Reviews"),
				"description": pickLoc(zh, "默认按需拉取（不打开评论抽屉不联网）；关闭后彻底停用 Bangumi 评论功能", "Fetched lazily on demand; turn off to disable Bangumi comments completely"),
				"type": "bool", "default": true,
			},
			{
				"key": "commentsAutoPause", "group": "danmaku-filter",
				"label":       pickLoc(zh, "看评论时自动暂停视频", "Auto-Pause When Opening Comments"),
				"description": pickLoc(zh, "按 Shift+C 打开评论抽屉时自动暂停，关闭抽屉后自动恢复播放", "Automatically pauses playback when pressing Shift+C and resumes on close"),
				"type": "bool", "default": false, "live": canLive,
			},

			// --- Group 3: Data Sources, Relay & Credentials (Collapsed by default) ---
			{
				"key": "dandanplayUseProxy", "group": "network-sources",
				"label":       pickLoc(zh, "通过 cfdanban 网关获取弹幕", "Use cfdanban Relay for Danmaku"),
				"description": dandanUseProxyDesc,
				"type": "bool", "default": hasBuiltInDandan,
			},
			{
				"key": "dandanplayProxyUrl", "group": "network-sources",
				"label":       pickLoc(zh, "自定义弹弹play 网关地址", "Custom DanDanPlay Relay URL"),
				"description": dandanProxyURLDesc,
				"type":        "string",
				"placeholder": dandanProxyURLPlaceholder,
			},
			{
				"key": "dandanplayProxyApiKey", "group": "network-sources",
				"label":       pickLoc(zh, "弹弹play 网关 API Key", "DanDanPlay Relay API Key"),
				"description": dandanProxyAPIKeyDesc,
				"type": "secret",
			},
			{
				"key": "dandanplayAppId", "group": "network-sources",
				"label":       pickLoc(zh, "自备弹弹play AppID", "Own DanDanPlay AppID"),
				"description": pickLoc(zh, "仅在关闭上方网关开关、直连弹弹play 官方接口时填写；留空时本地 .xml 离线弹幕仍可用", "Only needed when relay is disabled for direct official API access (local .xml works without credentials)"),
				"type":        "string",
				"placeholder": pickLoc(zh, "关闭网关直连时填写（可选）", "Optional: only for direct official API"),
			},
			{
				"key": "dandanplayAppSecret", "group": "network-sources",
				"label":       pickLoc(zh, "自备弹弹play AppSecret", "Own DanDanPlay AppSecret"),
				"description": pickLoc(zh, "0600 只写保护；留空保留磁盘原值，环境变量凭证永不落盘", "Saved with 0600 write-only protection; leave blank to keep disk value (env secrets never written to disk)"),
				"type": "secret",
			},
			{
				"key": "bangumiSourcePreset", "group": "network-sources",
				"label":       pickLoc(zh, "Bangumi 评论数据源", "Bangumi Data Source"),
				"description": pickLoc(zh, "推荐保持「官方直连」无中转；若本地网络访问 bgm.tv 不稳，可一键切换为「网关代理」", "Recommended to keep Official Direct; switch to Relay Gateway if direct access to bgm.tv is unstable"),
				"type": "select", "default": config.DefaultBangumiSourcePreset(),
				"options": []map[string]any{
					{"value": "OFFICIAL", "label": pickLoc(zh, "官方直连 (OFFICIAL · 推荐)", "Official Direct (OFFICIAL · Recommended)")},
					{"value": "GATEWAY", "label": bangumiGatewayOptionLabel},
				},
			},
			{
				"key": "bangumiGatewayUrl", "group": "network-sources",
				"label":       pickLoc(zh, "自定义 Bangumi 网关地址", "Custom Bangumi Gateway URL"),
				"description": bangumiGatewayURLDesc,
				"type":        "string",
				"placeholder": bangumiGatewayURLPlaceholder,
			},
			{
				"key": "bangumiGatewayApiKey", "group": "network-sources",
				"label":       pickLoc(zh, "Bangumi 网关 API Key", "Bangumi Gateway API Key"),
				"description": bangumiGatewayAPIKeyDesc,
				"type": "secret",
			},
			{
				"key": "networkProxyUrl", "group": "network-sources",
				"label":       pickLoc(zh, "全局 HTTP / SOCKS5 代理", "Global HTTP / SOCKS5 Proxy"),
				"description": pickLoc(zh, "可选：仅作用于本插件的网络请求，留空则自动跟随系统代理或直连（不支持含账号密码的代理地址）", "Optional plugin-scoped proxy; leave blank to follow system proxy or connect directly (no embedded user:pass)"),
				"type":        "string",
				"placeholder": "http://127.0.0.1:7890",
			},

			// --- Group 4: Local Cache & Offline Sidecar (Collapsed by default) ---
			{
				"key": "localBiliXmlSidecar", "group": "cache-advanced",
				"label":       pickLoc(zh, "自动加载同目录 .xml 离线弹幕", "Auto-Load Local .xml Danmaku"),
				"description": pickLoc(zh, "优先读取与视频同名的 .xml / .danmaku.xml 文件，完全离线零联网", "Automatically loads <video>.xml or <video>.danmaku.xml next to your video with zero network traffic"),
				"type": "bool", "default": true,
			},
			{
				"key": "danmakuDiskCacheEnabled", "group": "cache-advanced",
				"label":       pickLoc(zh, "启用本地弹幕磁盘缓存", "Enable Danmaku Disk Cache"),
				"description": pickLoc(zh, "将拉取过的弹幕在本地缓存 7 天，重看同集秒开且节省网络请求", "Caches fetched danmaku locally for 7 days for instant replay and fewer requests"),
				"type": "bool", "default": true,
			},
			{
				"key": "danmakuAllowInsecureHttpFallback", "group": "cache-advanced",
				"label":       pickLoc(zh, "允许非本机明文 HTTP 网关", "Allow Non-Loopback Plain HTTP"),
				"description": pickLoc(zh, "默认仅允许 HTTPS 与本机回环地址；仅在局域网内自建无 HTTPS 网关时才需要开启", "Defaults to HTTPS and loopback only; enable only for a plain HTTP relay on your trusted LAN"),
				"type": "bool", "default": false,
			},
		},
	})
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

func (s *RPCServer) applyTuneWithSeq(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	var patch app.DanmakuTunePatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&patch); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}

	// Strictly serialize clientSeq check + ApplyLiveDanmakuTune + lastSeq update so concurrent
	// /tune requests can never apply out of order (and release s.mu before calling into Engine
	// so SetStateObserver callbacks never deadlock).
	select {
	case s.tuneSem <- struct{}{}:
		defer func() { <-s.tuneSem }()
	case <-r.Context().Done():
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "request_canceled", "error": r.Context().Err().Error()})
		return
	}

	s.mu.Lock()
	if patch.ClientSeq > 0 && patch.ClientSeq <= s.lastSeq {
		last := s.lastSeq
		rev := s.revision
		s.mu.Unlock()
		snap, err := s.engine.SnapshotLiveState(r.Context())
		if err != nil {
			writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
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
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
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

func (s *RPCServer) handleAdminAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	var req app.AdminActionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	req.Locale = r.Header.Get("X-Mpvhub-Locale")
	res := s.engine.ExecuteAdminAction(r.Context(), req)
	if !s.adminOnly && req.ActionID == "clear_cache" && res.OK {
		s.bumpRevisionAndNotify(nil, []string{"comments", "reviews"})
	}
	writeRPCJSON(w, http.StatusOK, res)
}

func (s *RPCServer) handleAdminValidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	var req app.AdminValidateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	req.Locale = r.Header.Get("X-Mpvhub-Locale")
	res := app.ValidateAndRenderConfig(req)
	if !res.Valid {
		writeRPCJSON(w, http.StatusBadRequest, res)
		return
	}
	writeRPCJSON(w, http.StatusOK, res)
}

func (s *RPCServer) handleAdminReload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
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
		writeRPCJSON(w, http.StatusInternalServerError, map[string]string{"code": "reload_failed", "error": err.Error()})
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

func (s *RPCServer) handleCompanionManifest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	zh := isZhReq(r)
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"protocolVersion": runtimehub.ProtocolVersionV1,
		"schemaVersion":   1,
		"pluginId":        PluginID,
		"displayName":     pickLoc(zh, DisplayNameZH, DisplayNameEN),
		"statusMetric":    map[string]any{"key": "danmakuCount", "label": pickLoc(zh, "弹幕", "Danmaku")},
		"quickActions": []map[string]any{
			{"actionId": "toggle_danmaku", "key": "danmakuEnabled", "onLabel": pickLoc(zh, "关弹", "Hide"), "offLabel": pickLoc(zh, "开弹", "Show")},
		},
		"tabs": []map[string]any{
			{
				"id":        "comments",
				"label":     pickLoc(zh, "单集评论", "Comments"),
				"primitive": "feed",
				"endpoint":  "/ext/v1/companion/comments",
				"sortOptions": []map[string]any{
					{"value": "default", "label": pickLoc(zh, "默认", "Default")},
					{"value": "hot", "label": pickLoc(zh, "热门", "Hot")},
					{"value": "latest", "label": pickLoc(zh, "最新", "Latest")},
				},
				"maskedToggle": true,
			},
			{
				"id":             "reviews",
				"label":          pickLoc(zh, "条目长评", "Reviews"),
				"primitive":      "feed",
				"endpoint":       "/ext/v1/companion/reviews",
				"detailEndpoint": "/ext/v1/companion/review-detail",
				"maskedToggle":   true,
			},
			{
				"id":             "match",
				"label":          pickLoc(zh, "搜番改绑", "Match"),
				"primitive":      "browser",
				"browseEndpoint": "/ext/v1/companion/browse",
				"selectEndpoint": "/ext/v1/companion/select",
				"targets": []map[string]any{
					{
						"id":            "bangumi",
						"label":         pickLoc(zh, "Bangumi 评论条目标定", "Bangumi Subject"),
						"searchable":    true,
						"initialLoad":   false,
						"placeholder":   pickLoc(zh, "输入中文番剧名或 Bangumi 条目 ID", "Enter title or Bangumi subject ID"),
						"switchToTabId": "comments",
					},
					{
						"id":          "danmaku",
						"label":       pickLoc(zh, "弹弹play 弹幕源", "Dandanplay Danmaku"),
						"searchable":  true,
						"initialLoad": false,
						"placeholder": pickLoc(zh, "输入动画名搜索弹幕库", "Search anime danmaku source"),
					},
				},
			},
			{
				"id":        "tune",
				"label":     pickLoc(zh, "弹幕微调", "Tune"),
				"primitive": "controls",
				"title":     pickLoc(zh, "实时弹幕微调（仅内存，不改盘）", "Live Danmaku Controls (Session Only)"),
				"metrics": []map[string]any{
					{"key": "renderMode", "label": pickLoc(zh, "渲染模式", "Render Mode")},
					{"key": "danmakuCount", "label": pickLoc(zh, "弹幕数", "Danmaku")},
				},
				"toggles": []map[string]any{
					{"key": "danmakuEnabled", "onLabel": pickLoc(zh, "弹幕：开", "Danmaku: On"), "offLabel": pickLoc(zh, "弹幕：关", "Danmaku: Off")},
				},
				"sliders": []map[string]any{
					{"key": "danmakuOpacity", "label": pickLoc(zh, "透明度", "Opacity"), "min": 0.1, "max": 1.0, "step": 0.05, "format": "percent"},
					{"key": "danmakuFontSize", "label": pickLoc(zh, "字号", "Font Size"), "min": 18, "max": 64, "step": 2, "unit": "px"},
				},
				"steppers": []map[string]any{
					{"key": "offsetSec", "label": pickLoc(zh, "时间偏移", "Offset"), "actionId": "offset_delta", "step": 0.5, "unit": "s"},
				},
			},
		},
	})
}

func (s *RPCServer) handleCompanionState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	snap, err := s.engine.SnapshotLiveState(r.Context())
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"revision": s.currentRevision(),
		"state":    snap.ToExtensionState(),
	})
}

func (s *RPCServer) handleCompanionTune(w http.ResponseWriter, r *http.Request) {
	s.applyTuneWithSeq(w, r)
}

func (s *RPCServer) handleCompanionAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	var act app.ExtensionActionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&act); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	act.Locale = r.Header.Get("X-Mpvhub-Locale")
	revBefore := s.currentRevision()
	snap, msg, err := s.engine.ExecuteExtensionAction(r.Context(), act)
	if err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "action_failed", "error": err.Error()})
		return
	}
	extSt := snap.ToExtensionState()
	rev := s.currentRevision()
	if rev == revBefore {
		rev = s.bumpRevisionAndNotify(extensionStatePatch(extSt), nil)
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"message":  msg,
		"revision": rev,
		"state":    extSt,
	})
}

func toExtV1RichText(rt bangumi.RichText) map[string]any {
	return map[string]any{
		"nodes": convertRichTextNodes(rt.Nodes),
	}
}

func convertRichTextNodes(nodes []bangumi.RichTextNode) []map[string]any {
	out := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		switch n.Kind {
		case bangumi.NodeText:
			out = append(out, map[string]any{"kind": "text", "text": n.Text})
		case bangumi.NodeEmoji:
			out = append(out, map[string]any{
				"kind":     "styled",
				"style":    "muted",
				"children": []map[string]any{{"kind": "text", "text": "(" + n.Emoji + ")"}},
			})
		case bangumi.NodeLink:
			children := convertRichTextNodes(n.Children)
			if n.HasURL && (strings.HasPrefix(n.URL, "http://") || strings.HasPrefix(n.URL, "https://")) {
				out = append(out, map[string]any{"kind": "link", "url": n.URL, "children": children})
			} else if len(children) > 0 {
				out = append(out, children...)
			}
		case bangumi.NodeImage:
			if n.HasURL && (strings.HasPrefix(n.URL, "http://") || strings.HasPrefix(n.URL, "https://")) {
				out = append(out, map[string]any{"kind": "image", "url": n.URL})
			} else {
				out = append(out, map[string]any{
					"kind":     "styled",
					"style":    "muted",
					"children": []map[string]any{{"kind": "text", "text": "[image]"}},
				})
			}
		case bangumi.NodeStyled:
			style := ""
			val := n.Value
			switch n.Style {
			case bangumi.StyleBold:
				style = "bold"
			case bangumi.StyleItalic:
				style = "italic"
			case bangumi.StyleUnderline:
				style = "underline"
			case bangumi.StyleStrike:
				style = "strike"
			case bangumi.StyleQuote:
				style = "quote"
			case bangumi.StyleSpoiler:
				style = "masked"
			case bangumi.StyleColor:
				style = "color"
			case bangumi.StyleSize:
				style = "size"
				if px, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
					if px < 10 {
						px = 10
					} else if px > 32 {
						px = 32
					}
					val = strconv.Itoa(px)
				} else {
					style = ""
				}
			}
			children := convertRichTextNodes(n.Children)
			if style != "" {
				nodeMap := map[string]any{
					"kind":     "styled",
					"style":    style,
					"children": children,
				}
				if val != "" && (style == "color" || style == "size") {
					nodeMap["value"] = val
				}
				out = append(out, nodeMap)
			} else {
				out = append(out, children...)
			}
		}
	}
	return out
}

func makeUnmatchedEmptyState(zh bool, conflict bool) map[string]any {
	kind := "unlinked"
	msg := pickLoc(zh, "当前集尚未匹配 Bangumi 条目", "No Bangumi entry linked for this episode yet")
	if conflict {
		kind = "ambiguous"
		msg = pickLoc(zh, "检测到多个候选条目，请手动确认绑定", "Multiple candidate entries found; please confirm manually")
	}
	return map[string]any{
		"kind":    kind,
		"message": msg,
		"action": map[string]any{
			"label":         pickLoc(zh, "搜番绑定", "Match Entry"),
			"switchToTabId": "match",
			"targetId":      "bangumi",
		},
	}
}

func (s *RPCServer) handleComments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	zh := isZhReq(r)
	sortMode := r.URL.Query().Get("sort")
	refresh := r.URL.Query().Get("refresh") == "1"
	snap, err := s.engine.GetCommentsOrTriggerLazyLoad(r.Context(), sortMode, refresh)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	if snap.Status == "unmatched" || snap.Status == "conflict" {
		writeRPCJSON(w, http.StatusOK, map[string]any{
			"status":     "empty",
			"emptyState": makeUnmatchedEmptyState(zh, snap.Status == "conflict"),
			"items":      []any{},
		})
		return
	}
	metaParts := []string{}
	if snap.SubjectTitle != "" {
		metaParts = append(metaParts, snap.SubjectTitle)
	}
	if snap.EpisodeSort != nil {
		metaParts = append(metaParts, fmt.Sprintf("EP %d", *snap.EpisodeSort))
	}
	if snap.EpisodeTitle != "" {
		metaParts = append(metaParts, snap.EpisodeTitle)
	}
	items := make([]map[string]any, 0, len(snap.Threads))
	for _, th := range snap.Threads {
		children := make([]map[string]any, 0, len(th.Replies))
		for _, rep := range th.Replies {
			children = append(children, map[string]any{
				"id":        rep.ID,
				"subtitle":  rep.Author,
				"timestamp": rep.CreatedAt,
				"body":      toExtV1RichText(rep.Content),
			})
		}
		entry := map[string]any{
			"id":        th.ID,
			"subtitle":  th.Author,
			"timestamp": th.CreatedAt,
			"body":      toExtV1RichText(th.Content),
			"hasDetail": false,
		}
		if th.ReactionCount > 0 {
			entry["metrics"] = []string{fmt.Sprintf("♥ %d", th.ReactionCount)}
		}
		if len(children) > 0 {
			entry["children"] = children
		}
		items = append(items, entry)
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"status":   snap.Status,
		"error":    snap.Error,
		"header":   strings.Join(metaParts, " · "),
		"sortMode": snap.SortMode,
		"total":    snap.Total,
		"items":    items,
	})
}

func (s *RPCServer) handleReviews(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	zh := isZhReq(r)
	cursor := r.URL.Query().Get("cursor")
	snap, err := s.engine.GetReviewsPage(r.Context(), cursor)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	if snap.Status == "unmatched" || snap.Status == "conflict" {
		writeRPCJSON(w, http.StatusOK, map[string]any{
			"status":     "empty",
			"emptyState": makeUnmatchedEmptyState(zh, snap.Status == "conflict"),
			"items":      []any{},
		})
		return
	}
	items := make([]map[string]any, 0, len(snap.Reviews))
	for _, rv := range snap.Reviews {
		entry := map[string]any{
			"id":        rv.ID,
			"title":     rv.Title,
			"subtitle":  rv.Author,
			"timestamp": rv.UpdatedAt,
			"summary":   rv.Summary,
			"hasDetail": true,
		}
		if rv.Replies > 0 {
			entry["metrics"] = []string{fmt.Sprintf("%d %s", rv.Replies, pickLoc(zh, "回复", "replies"))}
		}
		items = append(items, entry)
	}
	resp := map[string]any{
		"status": snap.Status,
		"error":  snap.Error,
		"header": snap.SubjectTitle,
		"total":  snap.Total,
		"items":  items,
	}
	if snap.NextCursor != "" {
		resp["nextCursor"] = snap.NextCursor
	}
	writeRPCJSON(w, http.StatusOK, resp)
}

func (s *RPCServer) handleReviewDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	rawID := strings.TrimSpace(r.URL.Query().Get("id"))
	blogID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || blogID <= 0 {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_id", "error": "invalid_item_id"})
		return
	}
	detail, err := s.engine.GetReviewDetailByID(r.Context(), blogID)
	if err != nil {
		writeRPCJSON(w, http.StatusBadGateway, map[string]any{"status": "error", "code": "upstream_error", "error": err.Error()})
		return
	}
	children := make([]map[string]any, 0, len(detail.Comments))
	for _, c := range detail.Comments {
		children = append(children, map[string]any{
			"id":        c.ID,
			"subtitle":  c.Author,
			"timestamp": c.CreatedAt,
			"body":      toExtV1RichText(c.Content),
		})
	}
	entry := map[string]any{
		"id":       detail.ID,
		"title":    detail.Title,
		"subtitle": detail.Author,
		"body":     toExtV1RichText(detail.Content),
	}
	if len(children) > 0 {
		entry["children"] = children
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"status": "ready",
		"entry":  entry,
	})
}

func (s *RPCServer) handleBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	zh := isZhReq(r)
	target := strings.TrimSpace(r.URL.Query().Get("target"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	parentID := strings.TrimSpace(r.URL.Query().Get("parentId"))

	if target == "danmaku" && parentID != "" {
		animeID, err := strconv.ParseInt(parentID, 10, 64)
		if err != nil || animeID <= 0 {
			writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_parent_id", "error": "invalid_parent_id"})
			return
		}
		title, eps, err := s.engine.ListMatchEpisodes(r.Context(), animeID)
		if err != nil {
			if friendly, ok := dandan.FormatUserError(err, zh); ok {
				writeRPCJSON(w, http.StatusOK, map[string]any{
					"status": "empty",
					"emptyState": map[string]any{
						"kind":    "empty",
						"title":   pickLoc(zh, "需要配置弹幕源", "Danmaku Source Unavailable"),
						"message": friendly,
					},
					"items": []any{},
				})
				return
			}
			writeRPCJSON(w, http.StatusBadGateway, map[string]string{"code": "upstream_error", "error": err.Error()})
			return
		}
		nodes := make([]map[string]any, 0, len(eps))
		for _, ep := range eps {
			nodes = append(nodes, map[string]any{
				"id":         strconv.FormatInt(ep.EpisodeID, 10),
				"title":      ep.EpisodeTitle,
				"badge":      "#" + ep.EpisodeNumber,
				"expandable": false,
			})
		}
		st := "ready"
		if len(nodes) == 0 {
			st = "empty"
		}
		writeRPCJSON(w, http.StatusOK, map[string]any{
			"status": st,
			"header": title,
			"items":  nodes,
		})
		return
	}

	items, err := s.engine.SearchMatch(r.Context(), target, q)
	if err != nil {
		if friendly, ok := dandan.FormatUserError(err, zh); ok {
			writeRPCJSON(w, http.StatusOK, map[string]any{
				"status": "empty",
				"emptyState": map[string]any{
					"kind":    "empty",
					"title":   pickLoc(zh, "需要配置弹幕源", "Danmaku Source Unavailable"),
					"message": friendly,
				},
				"items": []any{},
			})
			return
		}
		writeRPCJSON(w, http.StatusBadGateway, map[string]string{"code": "search_failed", "error": err.Error()})
		return
	}
	nodes := make([]map[string]any, 0, len(items))
	for _, it := range items {
		nodes = append(nodes, map[string]any{
			"id":         strconv.FormatInt(it.ID, 10),
			"title":      it.Title,
			"subtitle":   it.Subtitle,
			"expandable": target == "danmaku",
		})
	}
	st := "ready"
	if len(nodes) == 0 {
		st = "empty"
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"status": st,
		"items":  nodes,
	})
}

func (s *RPCServer) handleSelect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	zh := isZhReq(r)
	var wire struct {
		Target      string `json:"target"`
		ID          string `json:"id"`
		ParentID    string `json:"parentId,omitempty"`
		ParentTitle string `json:"parentTitle,omitempty"`
		Title       string `json:"title,omitempty"`
		Badge       string `json:"badge,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&wire); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	itemID, err := strconv.ParseInt(strings.TrimSpace(wire.ID), 10, 64)
	if err != nil || itemID <= 0 {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_id", "error": "invalid_id"})
		return
	}
	var parentID int64
	if strings.TrimSpace(wire.ParentID) != "" {
		parsedParent, perr := strconv.ParseInt(strings.TrimSpace(wire.ParentID), 10, 64)
		if perr != nil || parsedParent <= 0 {
			writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_parent_id", "error": "invalid_parent_id"})
			return
		}
		parentID = parsedParent
	}
	req := app.MatchSelectRequest{
		Target: wire.Target,
	}
	switch wire.Target {
	case "bangumi":
		req.SubjectID = itemID
		req.EpisodeTitle = wire.Title
	case "danmaku":
		if parentID > 0 {
			// Level-2 episode node
			req.AnimeID = parentID
			req.AnimeTitle = wire.ParentTitle
			req.EpisodeID = itemID
			req.EpisodeNum = wire.Badge
			req.EpisodeTitle = wire.Title
		} else {
			// Level-1 anime node: leave EpisodeID == 0 so SelectMatch auto-locates episode
			// or returns HTTP 409 episode_pick_required.
			req.AnimeID = itemID
			req.AnimeTitle = wire.Title
			req.EpisodeID = 0
		}
	default:
		req.SubjectID = itemID
		req.AnimeID = parentID
		req.AnimeTitle = wire.ParentTitle
		req.EpisodeID = itemID
		req.EpisodeNum = wire.Badge
		req.EpisodeTitle = wire.Title
	}
	revBefore := s.currentRevision()
	snap, err := s.engine.SelectMatch(r.Context(), req)
	if err != nil {
		if err.Error() == "episode_pick_required" {
			writeRPCJSON(w, http.StatusConflict, map[string]string{"code": "episode_pick_required", "error": "episode_pick_required"})
			return
		}
		writeRPCJSON(w, http.StatusBadGateway, map[string]string{"code": "select_failed", "error": err.Error()})
		return
	}
	msg := pickLoc(zh, "已完成切换", "Selection applied")
	var inv []string
	if wire.Target == "bangumi" {
		msg = fmt.Sprintf(pickLoc(zh, "已绑定 Bangumi 条目：%s", "Linked Bangumi: %s"), wire.Title)
		inv = []string{"comments", "reviews"}
	} else if wire.Target == "danmaku" {
		msg = fmt.Sprintf(pickLoc(zh, "已切换弹幕源：%s", "Switched danmaku: %s"), snap.MatchTitle)
	}
	extSt := snap.ToExtensionState()
	rev := s.currentRevision()
	if rev == revBefore {
		rev = s.bumpRevisionAndNotify(extensionStatePatch(extSt), inv)
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"message":  msg,
		"revision": rev,
		"state":    extSt,
	})
}
