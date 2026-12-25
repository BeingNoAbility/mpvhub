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

const PluginID = "uvu/uvu-anime"

// RPCServer exposes a strictly local-only, zero-config-write endgame ext-v1 RPC server
// for one 1:1 anime engine attached to an mpv window.
type RPCServer struct {
	engine       *app.Engine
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

	mu       sync.Mutex
	closed   bool
	revision int64
	lastSeq  int64
	sseSubs  map[chan string]struct{}
}

type ServerOptions struct {
	Engine       *app.Engine
	RuntimeDir   string
	ConfigPath   string
	MpvConfigDir string
	MpvSocket    string
	MpvPID       int
}

func StartRPCServer(opts ServerOptions) (*RPCServer, error) {
	if opts.Engine == nil {
		return nil, fmt.Errorf("anime rpc: nil engine")
	}
	rtDir := opts.RuntimeDir
	if rtDir == "" {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			return nil, err
		}
	}

	id := runtimehub.NewID(4) // 8 hex chars -> keeps unix socket filename short (r-xxxxxxxx.sock)
	startedAt := time.Now().UnixMilli()
	rpcSecret := runtimehub.NewID(32) // 64 hex chars (32 bytes)

	var ln net.Listener
	var rpcNet, rpcAddr string
	var err error
	if runtime.GOOS == "windows" {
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
		revision:     1,
		sseSubs:      make(map[chan string]struct{}),
	}

	mux := http.NewServeMux()
	// Endgame canonical ext-v1 endpoints
	mux.HandleFunc("/ext/v1/health", s.withAuth(s.handleHealth))
	mux.HandleFunc("/ext/v1/events", s.withAuth(s.handleEvents))
	mux.HandleFunc("/ext/v1/admin/schema", s.withAuth(s.handleAdminSchema))
	mux.HandleFunc("/ext/v1/admin/tune", s.withAuth(s.handleAdminTune))
	mux.HandleFunc("/ext/v1/admin/action", s.withAuth(s.handleAdminAction))
	mux.HandleFunc("/ext/v1/admin/validate", s.withAuth(s.handleAdminValidate))
	mux.HandleFunc("/ext/v1/admin/reload", s.withAuth(s.handleAdminReload))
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

	s.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = s.server.Serve(ln)
	}()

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
	return runtimehub.ExtensionDecl{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        PluginID,
		DisplayName:     "UvU Anime",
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

	runtimehub.Unregister(s.runtimeDir, s.instanceID, s.rpcNetwork, s.rpcAddr)
	_ = s.listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = s.server.Shutdown(ctx)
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
	matchText := snap.MatchTitle
	if matchText == "" {
		matchText = pickLoc(zh, "未匹配", "Unmatched")
	}
	ddSrc := pickLoc(zh, "直连/本地 .xml", "Direct / Local .xml")
	if snap.Config.DandanplayUseProxy {
		if strings.TrimSpace(snap.Config.DandanplayProxyURL) != "" {
			ddSrc = pickLoc(zh, "自定义弹幕网关", "Custom Danmaku Relay")
		} else if security.HasOfficialDandanplayProxy() {
			ddSrc = pickLoc(zh, "官方弹幕网关 (cfdanban)", "Official Relay (cfdanban)")
		}
	} else if strings.TrimSpace(snap.Config.DandanplayAppID) != "" {
		ddSrc = pickLoc(zh, "自备弹弹play 凭证", "Own Dandanplay AppID")
	}
	bgmSrc := pickLoc(zh, "Bangumi 官方直连", "Bangumi Direct")
	if strings.EqualFold(snap.Config.BangumiSourcePreset, "GATEWAY") &&
		(strings.TrimSpace(snap.Config.BangumiGatewayURL) != "" || security.HasOfficialBangumiGateway()) {
		bgmSrc = pickLoc(zh, "Bangumi 网关 (cfdanban)", "Bangumi Relay (cfdanban)")
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"protocolVersion": runtimehub.ProtocolVersionV1,
		"schemaVersion":   1,
		"pluginId":        PluginID,
		"displayName":     pickLoc(zh, "UvU 弹幕与评论", "UvU Danmaku & Comments"),
		"configFile":      "script-opts/uvu_plugin.json",
		"configMode":      "0600",
		"statusItems": []map[string]any{
			{"label": pickLoc(zh, "数据源", "Data Sources"), "value": ddSrc + " · " + bgmSrc},
			{"label": pickLoc(zh, "渲染模式", "Render Mode"), "value": snap.RenderMode},
			{"label": pickLoc(zh, "已载入弹幕", "Danmaku Loaded"), "value": fmt.Sprintf("%d", snap.DanmakuCount)},
			{"label": pickLoc(zh, "当前匹配", "Matched"), "value": matchText},
			{"label": pickLoc(zh, "当前生效偏移", "Effective Offset"), "value": fmt.Sprintf("%+.1fs", snap.OffsetSec)},
		},
		"actions": []map[string]any{
			{"id": "test_connection", "label": pickLoc(zh, "测试接口连通性", "Test Connection"), "description": pickLoc(zh, "校验当前表单代理与数据源连通性", "Check proxy and data source reachability"), "passDraftValues": true},
			{"id": "clear_cache", "label": pickLoc(zh, "清理本地匹配缓存", "Clear Local Cache"), "description": pickLoc(zh, "清除弹幕与 Bangumi 缓存并重新归属", "Clear cached danmaku and Bangumi matches"), "variant": "danger"},
		},
		"values":      app.SanitizedConfigMap(snap.Config),
		"secretState": app.BuildSecretState(snap.Config),
		"groups": []map[string]any{
			{"id": "danmaku-appearance", "label": pickLoc(zh, "弹幕外观与排版", "Danmaku Appearance")},
			{"id": "danmaku-filter", "label": pickLoc(zh, "过滤与显示开关", "Filters & Toggles")},
			{"id": "network-sources", "label": pickLoc(zh, "数据源与凭证（写只保护）", "Data Sources & Credentials (0600)"), "collapsible": false},
		},
		"fields": []map[string]any{
			{"key": "danmakuEnabled", "group": "danmaku-appearance", "label": pickLoc(zh, "启用弹幕", "Enable Danmaku"), "type": "bool", "default": true, "live": true},
			{"key": "danmakuOpacity", "group": "danmaku-appearance", "label": pickLoc(zh, "不透明度", "Opacity"), "type": "range", "default": 0.88, "min": 0.1, "max": 1.0, "step": 0.02, "live": true},
			{"key": "danmakuFontSize", "group": "danmaku-appearance", "label": pickLoc(zh, "字号", "Font Size"), "type": "range", "default": 38, "min": 16, "max": 72, "step": 1, "unit": "px", "live": true},
			{"key": "danmakuStrokeWidth", "group": "danmaku-appearance", "label": pickLoc(zh, "描边宽度", "Stroke Width"), "type": "range", "default": 2.2, "min": 0, "max": 6, "step": 0.2, "unit": "px", "live": true},
			{"key": "danmakuBold", "group": "danmaku-appearance", "label": pickLoc(zh, "粗体字", "Bold"), "type": "bool", "default": true, "live": true},
			{"key": "danmakuDurationSec", "group": "danmaku-appearance", "label": pickLoc(zh, "滚动时长", "Scroll Duration"), "type": "range", "default": 8, "min": 3, "max": 16, "step": 0.5, "unit": "s", "live": true},
			{"key": "danmakuMaxLines", "group": "danmaku-appearance", "label": pickLoc(zh, "最大同屏行数", "Max Lines"), "type": "range", "default": 12, "min": 2, "max": 24, "step": 1, "live": true},
			{"key": "danmakuAreaRatio", "group": "danmaku-appearance", "label": pickLoc(zh, "显示区域占比", "Screen Area Ratio"), "type": "range", "default": 0.78, "min": 0.25, "max": 1.0, "step": 0.05, "live": true},
			{"key": "danmakuOffsetSec", "group": "danmaku-appearance", "label": pickLoc(zh, "时间偏移", "Time Offset"), "type": "range", "default": 0, "min": -30, "max": 30, "step": 0.5, "unit": "s", "live": true},
			{"key": "danmakuFontName", "group": "danmaku-appearance", "label": pickLoc(zh, "弹幕字体", "Danmaku Font"), "type": "string", "placeholder": pickLoc(zh, "系统默认无衬线字体", "System default sans-serif"), "live": true},
			{"key": "hudFontName", "group": "danmaku-appearance", "label": pickLoc(zh, "HUD 字体", "HUD Font"), "type": "string", "placeholder": pickLoc(zh, "留空跟随弹幕字体", "Follow danmaku font"), "live": true},

			{"key": "danmakuShowScroll", "group": "danmaku-filter", "label": pickLoc(zh, "滚动弹幕", "Scrolling Danmaku"), "type": "bool", "default": true, "live": true},
			{"key": "danmakuShowTop", "group": "danmaku-filter", "label": pickLoc(zh, "顶部弹幕", "Top Danmaku"), "type": "bool", "default": true, "live": true},
			{"key": "danmakuShowBottom", "group": "danmaku-filter", "label": pickLoc(zh, "底部弹幕", "Bottom Danmaku"), "type": "bool", "default": true, "live": true},
			{"key": "danmakuShowColored", "group": "danmaku-filter", "label": pickLoc(zh, "彩色弹幕", "Colored Danmaku"), "type": "bool", "default": true, "live": true},
			{"key": "danmakuMergeDuplicates", "group": "danmaku-filter", "label": pickLoc(zh, "合并重复弹幕", "Merge Duplicates"), "type": "bool", "default": true, "live": true},
			{"key": "danmakuChConvert", "group": "danmaku-filter", "label": pickLoc(zh, "简繁转换", "Chinese Conversion"), "type": "select", "default": 1, "live": true, "options": []map[string]any{
				{"value": 0, "label": pickLoc(zh, "不转换", "Off")},
				{"value": 1, "label": pickLoc(zh, "转为简体", "To Simplified")},
				{"value": 2, "label": pickLoc(zh, "转为繁体", "To Traditional")},
			}},
			{"key": "danmakuBlockedKeywords", "group": "danmaku-filter", "label": pickLoc(zh, "屏蔽关键词", "Blocked Keywords"), "description": pickLoc(zh, "逗号或换行分隔，支持 re: 前缀正则", "Comma/newline separated; supports re: regex"), "placeholder": pickLoc(zh, "剧透, re:^刷屏", "spoiler, re:^spam"), "type": "tags", "live": true},
			{"key": "danmakuBlockedSources", "group": "danmaku-filter", "label": pickLoc(zh, "屏蔽弹幕来源", "Blocked Sources"), "description": pickLoc(zh, "逗号或换行分隔，如 BiliBili, AcFun", "Comma/newline separated, e.g. BiliBili, AcFun"), "placeholder": "BiliBili, AcFun", "type": "tags", "live": true},
			{"key": "commentsAutoPause", "group": "danmaku-filter", "label": pickLoc(zh, "打开评论 HUD 时自动暂停", "Auto-Pause on Comments HUD"), "type": "bool", "default": false, "live": true},

			{"key": "dandanplayUseProxy", "group": "network-sources", "label": pickLoc(zh, "使用弹弹play 网关代理", "Use DanDanPlay Relay Proxy"), "type": "bool", "default": security.HasOfficialDandanplayProxy(), "description": pickLoc(zh, "通过只读 cfdanban 网关代签以保护 AppSecret（仅发送视频前 16MB 哈希与文件名，不记录观影历史）；留空下方地址即用内置官方网关，关闭后可改填自有 AppID 或仅用本地 .xml", "Routes DanDanPlay through a read-only cfdanban relay to protect AppSecret (sends only 16 MiB prefix MD5 & filename; zero tracking). Leave URL blank for built-in relay, or disable to use your own AppID / local .xml")},
			{"key": "dandanplayProxyUrl", "group": "network-sources", "label": pickLoc(zh, "弹弹play 网关地址", "DanDanPlay Relay URL"), "type": "string", "placeholder": pickLoc(zh, "留空使用内置官方网关；自建填 https://api.example.com/dandan", "Blank = built-in relay; self-hosted: https://api.example.com/dandan")},
			{"key": "dandanplayProxyApiKey", "group": "network-sources", "label": pickLoc(zh, "弹弹play 网关 API Key", "DanDanPlay Relay API Key"), "type": "secret", "description": pickLoc(zh, "0600 落盘保护；留空保留磁盘原值或使用内置官方网关 Key", "Protected with 0600; leave blank to keep disk value or use built-in key")},
			{"key": "dandanplayAppId", "group": "network-sources", "label": pickLoc(zh, "弹弹play AppID", "DanDanPlay AppID"), "type": "string", "placeholder": pickLoc(zh, "关闭网关代理直连官方接口时填写（本地 .xml 离线可用）", "Used only when relay is disabled (local .xml works offline)")},
			{"key": "dandanplayAppSecret", "group": "network-sources", "label": pickLoc(zh, "弹弹play AppSecret", "DanDanPlay AppSecret"), "type": "secret", "description": pickLoc(zh, "0600 落盘保护；环境变量注入凭证绝不落盘", "Protected with 0600; env secrets are never written to disk")},
			{"key": "bangumiSourcePreset", "group": "network-sources", "label": pickLoc(zh, "Bangumi 数据源", "Bangumi Data Source"), "type": "select", "default": config.DefaultBangumiSourcePreset(), "description": pickLoc(zh, "默认直连官方接口（OFFICIAL，省配额且无中转）；若直连 bgm.tv 不稳可切为 GATEWAY 走官方或自建 cfdanban 网关", "Defaults to direct official Bangumi API (OFFICIAL); switch to GATEWAY to relay through official or self-hosted cfdanban"), "options": []map[string]any{
				{"value": "OFFICIAL", "label": pickLoc(zh, "官方直连 (OFFICIAL · 推荐)", "Official Direct (OFFICIAL · Recommended)")},
				{"value": "GATEWAY", "label": pickLoc(zh, "网关代理 (GATEWAY · 官方/自建 cfdanban)", "Relay Gateway (GATEWAY · Official/Self-Hosted cfdanban)")},
			}},
			{"key": "bangumiGatewayUrl", "group": "network-sources", "label": pickLoc(zh, "Bangumi 网关地址", "Bangumi Gateway URL"), "type": "string", "placeholder": pickLoc(zh, "留空使用内置官方网关；自建填 https://api.example.com/bgm", "Blank = built-in relay; self-hosted: https://api.example.com/bgm")},
			{"key": "bangumiGatewayApiKey", "group": "network-sources", "label": pickLoc(zh, "Bangumi 网关 API Key", "Bangumi Gateway API Key"), "type": "secret", "description": pickLoc(zh, "0600 落盘保护；留空保留磁盘原值或使用内置官方网关 Key", "Protected with 0600; leave blank to keep disk value or use built-in key")},
			{"key": "networkProxyUrl", "group": "network-sources", "label": pickLoc(zh, "全局 HTTP/SOCKS5 代理", "Global HTTP/SOCKS5 Proxy"), "type": "string", "placeholder": "http://127.0.0.1:7890"},
		},
	})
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
	if patch.ClientSeq > s.lastSeq {
		s.lastSeq = patch.ClientSeq
	}
	last := s.lastSeq
	s.mu.Unlock()

	snap, err := s.engine.ApplyLiveDanmakuTune(r.Context(), patch)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	extSt := snap.ToExtensionState()
	rev := s.bumpRevisionAndNotify(map[string]any{
		"danmakuEnabled":  extSt.DanmakuEnabled,
		"danmakuOpacity":  extSt.DanmakuOpacity,
		"danmakuFontSize": extSt.DanmakuFontSize,
		"offsetSec":       extSt.OffsetSec,
	}, nil)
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
	if req.ActionID == "clear_cache" && res.OK {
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
	snap, err := s.engine.ReloadConfigFromFile(r.Context(), cfgPath)
	if err != nil {
		writeRPCJSON(w, http.StatusInternalServerError, map[string]string{"code": "reload_failed", "error": err.Error()})
		return
	}
	extSt := snap.ToExtensionState()
	rev := s.bumpRevisionAndNotify(map[string]any{
		"danmakuEnabled":  extSt.DanmakuEnabled,
		"danmakuOpacity":  extSt.DanmakuOpacity,
		"danmakuFontSize": extSt.DanmakuFontSize,
		"offsetSec":       extSt.OffsetSec,
	}, nil)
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
		"displayName":     pickLoc(zh, "Bangumi 评论 & 弹幕", "Bangumi Comments & Danmaku"),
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
	snap, msg, err := s.engine.ExecuteExtensionAction(r.Context(), act)
	if err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "action_failed", "error": err.Error()})
		return
	}
	extSt := snap.ToExtensionState()
	rev := s.bumpRevisionAndNotify(map[string]any{
		"danmakuEnabled": extSt.DanmakuEnabled,
		"offsetSec":      extSt.OffsetSec,
	}, nil)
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
						"kind":    "unconfigured",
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
					"kind":    "unconfigured",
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
		parentID, _ = strconv.ParseInt(strings.TrimSpace(wire.ParentID), 10, 64)
	}
	req := app.MatchSelectRequest{
		Target:       wire.Target,
		SubjectID:    itemID,
		AnimeID:      parentID,
		AnimeTitle:   wire.ParentTitle,
		EpisodeID:    itemID,
		EpisodeNum:   wire.Badge,
		EpisodeTitle: wire.Title,
	}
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
	rev := s.bumpRevisionAndNotify(map[string]any{
		"danmakuCount": extSt.DanmakuCount,
		"matchTitle":   extSt.MatchTitle,
	}, inv)
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"message":  msg,
		"revision": rev,
		"state":    extSt,
	})
}
