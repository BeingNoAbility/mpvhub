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
)

const PluginID = "uvu/uvu-anime"

// RPCServer exposes a strictly local-only, zero-config-write frozen ext-v1 RPC server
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
	}

	mux := http.NewServeMux()
	// Frozen canonical ext-v1 endpoints
	mux.HandleFunc("/ext/v1/ping", s.withAuth(s.handlePing))
	mux.HandleFunc("/ext/v1/admin/schema", s.withAuth(s.handleAdminSchema))
	mux.HandleFunc("/ext/v1/admin/tune", s.withAuth(s.handleAdminTune))
	mux.HandleFunc("/ext/v1/admin/action", s.withAuth(s.handleAdminAction))
	mux.HandleFunc("/ext/v1/admin/validate", s.withAuth(s.handleAdminValidate))
	mux.HandleFunc("/ext/v1/admin/reload", s.withAuth(s.handleAdminReload))
	mux.HandleFunc("/ext/v1/companion/manifest", s.withAuth(s.handleCompanionManifest))
	mux.HandleFunc("/ext/v1/companion/state", s.withAuth(s.handleCompanionState))
	mux.HandleFunc("/ext/v1/companion/tune", s.withAuth(s.handleCompanionTune))
	mux.HandleFunc("/ext/v1/companion/action", s.withAuth(s.handleCompanionAction))
	// Custom exact-matched Companion data routes (all entity IDs as string query/body params, zero path wildcards)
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

	// Write registration ONCE on startup; delete ONCE on Close (zero rewrite churn on episode switch).
	if err := s.registerOnce(); err != nil {
		s.Close()
		return nil, err
	}

	return s, nil
}

func (s *RPCServer) InstanceID() string { return s.instanceID }
func (s *RPCServer) RPCNetwork() string { return s.rpcNetwork }
func (s *RPCServer) RPCAddr() string    { return s.rpcAddr }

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
		Extensions: []runtimehub.ExtensionDecl{
			{
				ProtocolVersion: runtimehub.ProtocolVersionV1,
				PluginID:        PluginID,
				DisplayName:     "UvU 弹幕与评论",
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
				},
				AllowedCompanionRoutes: []string{
					"GET /ext/v1/companion/comments",
					"GET /ext/v1/companion/reviews",
					"GET /ext/v1/companion/review-detail",
					"GET /ext/v1/companion/browse",
					"POST /ext/v1/companion/select",
				},
			},
		},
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
	s.mu.Unlock()

	runtimehub.Unregister(s.runtimeDir, s.instanceID, s.rpcNetwork, s.rpcAddr)
	_ = s.listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = s.server.Shutdown(ctx)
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

func (s *RPCServer) handlePing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"protocolVersion": runtimehub.ProtocolVersionV1,
		"instanceId":      s.instanceID,
		"startedAt":       s.startedAt,
		"pluginId":        PluginID,
	})
}

// handleAdminSchema returns a frozen ext-v1 Admin form schema with write-only secretState,
// top-level statusItems, and executable actions (zero plaintext secrets ever transmitted).
func (s *RPCServer) handleAdminSchema(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	snap, err := s.engine.SnapshotLiveState(r.Context())
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	matchText := snap.MatchTitle
	if matchText == "" {
		matchText = "未匹配"
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"protocolVersion": runtimehub.ProtocolVersionV1,
		"schemaVersion":   1,
		"pluginId":        PluginID,
		"displayName":     "UvU 弹幕与评论",
		"configFile":      "script-opts/uvu_plugin.json",
		"configMode":      "0600",
		"statusItems": []map[string]any{
			{"label": "渲染模式", "value": snap.RenderMode},
			{"label": "已载入弹幕", "value": fmt.Sprintf("%d 条", snap.DanmakuCount)},
			{"label": "当前匹配", "value": matchText},
			{"label": "当前生效偏移", "value": fmt.Sprintf("%+.1fs", snap.OffsetSec)},
		},
		"actions": []map[string]any{
			{"id": "test_connection", "label": "测试接口连通性", "description": "校验当前表单代理与数据源连通性", "passDraftValues": true},
			{"id": "clear_cache", "label": "清理本地匹配缓存", "description": "清除弹幕与 Bangumi 缓存并重新归属", "variant": "danger"},
		},
		"values":      app.SanitizedConfigMap(snap.Config),
		"secretState": app.BuildSecretState(snap.Config),
		"groups": []map[string]any{
			{
				"id":    "danmaku-appearance",
				"title": "弹幕外观与排版",
				"fields": []map[string]any{
					{"key": "danmakuEnabled", "label": "启用弹幕", "type": "bool", "default": true, "live": true},
					{"key": "danmakuOpacity", "label": "不透明度", "type": "range", "default": 0.88, "min": 0.1, "max": 1.0, "step": 0.02, "live": true},
					{"key": "danmakuFontSize", "label": "字号", "type": "range", "default": 38, "min": 16, "max": 72, "step": 1, "unit": "px", "live": true},
					{"key": "danmakuStrokeWidth", "label": "描边宽度", "type": "range", "default": 2.2, "min": 0, "max": 6, "step": 0.2, "unit": "px", "live": true},
					{"key": "danmakuBold", "label": "粗体字", "type": "bool", "default": true, "live": true},
					{"key": "danmakuDurationSec", "label": "滚动时长", "type": "range", "default": 8, "min": 3, "max": 16, "step": 0.5, "unit": "s", "live": true},
					{"key": "danmakuMaxLines", "label": "最大同屏行数", "type": "range", "default": 12, "min": 2, "max": 24, "step": 1, "live": true},
					{"key": "danmakuAreaRatio", "label": "显示区域占比", "type": "range", "default": 0.78, "min": 0.25, "max": 1.0, "step": 0.05, "live": true},
					{"key": "danmakuOffsetSec", "label": "时间偏移", "type": "range", "default": 0, "min": -30, "max": 30, "step": 0.5, "unit": "s", "live": true},
					{"key": "danmakuFontName", "label": "弹幕字体", "type": "string", "placeholder": "系统默认无衬线字体", "live": true},
					{"key": "hudFontName", "label": "HUD 字体", "type": "string", "placeholder": "留空跟随弹幕字体", "live": true},
				},
			},
			{
				"id":    "danmaku-filter",
				"title": "过滤与显示开关",
				"fields": []map[string]any{
					{"key": "danmakuShowScroll", "label": "滚动弹幕", "type": "bool", "default": true, "live": true},
					{"key": "danmakuShowTop", "label": "顶部弹幕", "type": "bool", "default": true, "live": true},
					{"key": "danmakuShowBottom", "label": "底部弹幕", "type": "bool", "default": true, "live": true},
					{"key": "danmakuShowColored", "label": "彩色弹幕", "type": "bool", "default": true, "live": true},
					{"key": "danmakuMergeDuplicates", "label": "合并重复弹幕", "type": "bool", "default": true, "live": true},
					{"key": "danmakuChConvert", "label": "简繁转换", "type": "select", "default": 1, "live": true, "options": []map[string]any{
						{"value": 0, "label": "不转换"},
						{"value": 1, "label": "转为简体"},
						{"value": 2, "label": "转为繁体"},
					}},
					{"key": "danmakuBlockedKeywords", "label": "屏蔽关键词", "description": "逗号或换行分隔，支持 re: 前缀正则", "placeholder": "剧透, re:^刷屏", "type": "tags", "live": true},
					{"key": "danmakuBlockedSources", "label": "屏蔽弹幕来源", "description": "逗号或换行分隔，如 BiliBili, AcFun", "placeholder": "BiliBili, AcFun", "type": "tags", "live": true},
					{"key": "commentsAutoPause", "label": "打开评论 HUD 时自动暂停", "type": "bool", "default": false, "live": true},
				},
			},
			{
				"id":    "network-sources",
				"title": "数据源与凭证（写只保护）",
				"fields": []map[string]any{
					{"key": "dandanplayUseProxy", "label": "使用弹弹play 代理", "type": "bool", "default": true},
					{"key": "dandanplayProxyUrl", "label": "弹弹play 代理地址", "type": "string", "placeholder": "https://..."},
					{"key": "dandanplayProxyApiKey", "label": "弹弹play 代理 API Key", "type": "secret", "description": "0600 落盘保护；留空保留磁盘原值"},
					{"key": "dandanplayAppId", "label": "弹弹play AppID", "type": "string", "placeholder": "直连官方接口时填写"},
					{"key": "dandanplayAppSecret", "label": "弹弹play AppSecret", "type": "secret", "description": "0600 落盘保护；环境变量注入时绝不落盘"},
					{"key": "bangumiSourcePreset", "label": "Bangumi 数据源预设", "type": "select", "default": "GATEWAY", "options": []map[string]any{
						{"value": "GATEWAY", "label": "网关加速 (GATEWAY)"},
						{"value": "OFFICIAL", "label": "官方接口 (OFFICIAL)"},
						{"value": "CUSTOM", "label": "自定义 (CUSTOM)"},
					}},
					{"key": "bangumiGatewayUrl", "label": "Bangumi 网关地址", "type": "string", "placeholder": "https://..."},
					{"key": "bangumiGatewayApiKey", "label": "Bangumi 网关 API Key", "type": "secret", "description": "0600 落盘保护；留空保留磁盘原值"},
					{"key": "networkProxyUrl", "label": "全局 HTTP/SOCKS5 代理", "type": "string", "placeholder": "http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"},
				},
			},
		},
	})
}

func (s *RPCServer) handleAdminTune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	var patch app.DanmakuTunePatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&patch); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	snap, err := s.engine.ApplyLiveDanmakuTune(r.Context(), patch)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"clientSeq": patch.ClientSeq,
		"state":     snap.ToExtensionState(),
	})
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
	res := s.engine.ExecuteAdminAction(r.Context(), req)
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
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"state": snap.ToExtensionState(),
	})
}

func (s *RPCServer) handleCompanionManifest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"protocolVersion": runtimehub.ProtocolVersionV1,
		"schemaVersion":   1,
		"pluginId":        PluginID,
		"displayName":     "Bangumi 评论 & 弹幕",
		"statusMetric":    map[string]any{"label": "弹幕", "stateKey": "danmakuCount"},
		"quickActions": []map[string]any{
			{"actionId": "toggle_danmaku", "stateKey": "danmakuEnabled", "onLabel": "关弹", "offLabel": "开弹"},
		},
		"tabs": []map[string]any{
			{
				"id":        "comments",
				"label":     "单集评论",
				"primitive": "thread-list",
				"endpoint":  "/ext/v1/companion/comments",
				"sortOptions": []map[string]any{
					{"value": "default", "label": "默认"},
					{"value": "hot", "label": "热门"},
					{"value": "latest", "label": "最新"},
				},
				"spoilerToggle":     true,
				"emptyMessage":      "当前集尚未匹配 Bangumi 条目",
				"conflictMessage":   "检测到条目归属冲突，请手动确认：",
				"emptyActionLabel":  "中文搜番绑定",
				"emptyActionTabId":  "match",
				"emptyActionTarget": "bangumi",
			},
			{
				"id":                "reviews",
				"label":             "条目长评",
				"primitive":         "article-list",
				"endpoint":          "/ext/v1/companion/reviews",
				"detailEndpoint":    "/ext/v1/companion/review-detail",
				"emptyMessage":      "尚未绑定 Bangumi 条目",
				"emptyActionLabel":  "中文搜番绑定",
				"emptyActionTabId":  "match",
				"emptyActionTarget": "bangumi",
			},
			{
				"id":             "match",
				"label":          "搜番改绑",
				"primitive":      "browser",
				"browseEndpoint": "/ext/v1/companion/browse",
				"selectEndpoint": "/ext/v1/companion/select",
				"targets": []map[string]any{
					{
						"id":            "bangumi",
						"label":         "Bangumi 评论条目标定",
						"searchable":    true,
						"initialLoad":   false,
						"placeholder":   "输入中文番剧名或 Bangumi 条目 ID",
						"switchToTabId": "comments",
					},
					{
						"id":          "danmaku",
						"label":       "弹弹play 弹幕源",
						"searchable":  true,
						"initialLoad": false,
						"placeholder": "输入动画名搜索弹幕库",
					},
				},
			},
			{
				"id":        "tune",
				"label":     "弹幕微调",
				"primitive": "controls",
				"title":     "实时弹幕微调（仅内存，不改盘）",
				"metrics": []map[string]any{
					{"label": "渲染模式", "stateKey": "renderMode"},
					{"label": "弹幕数", "stateKey": "danmakuCount", "unit": "条"},
				},
				"toggles": []map[string]any{
					{"key": "danmakuEnabled", "onLabel": "弹幕：开", "offLabel": "弹幕：关"},
				},
				"sliders": []map[string]any{
					{"key": "danmakuOpacity", "label": "透明度", "min": 0.1, "max": 1.0, "step": 0.05, "format": "percent"},
					{"key": "danmakuFontSize", "label": "字号", "min": 18, "max": 64, "step": 2, "unit": "px"},
				},
				"steppers": []map[string]any{
					{"label": "时间偏移", "stateKey": "offsetSec", "actionId": "offset_delta", "step": 0.5, "unit": "s"},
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
	writeRPCJSON(w, http.StatusOK, snap.ToExtensionState())
}

func (s *RPCServer) handleCompanionTune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	var patch app.DanmakuTunePatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&patch); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	snap, err := s.engine.ApplyLiveDanmakuTune(r.Context(), patch)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"clientSeq": patch.ClientSeq,
		"state":     snap.ToExtensionState(),
	})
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
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": msg,
		"state":   snap.ToExtensionState(),
	})
}

func (s *RPCServer) handleComments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	sortMode := r.URL.Query().Get("sort")
	refresh := r.URL.Query().Get("refresh") == "1"
	snap, err := s.engine.GetCommentsOrTriggerLazyLoad(r.Context(), sortMode, refresh)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	metaParts := []string{}
	if snap.SubjectTitle != "" {
		metaParts = append(metaParts, snap.SubjectTitle)
	}
	if snap.EpisodeSort != nil {
		metaParts = append(metaParts, fmt.Sprintf("第%d话", *snap.EpisodeSort))
	}
	if snap.EpisodeTitle != "" {
		metaParts = append(metaParts, snap.EpisodeTitle)
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"status":    snap.Status,
		"error":     snap.Error,
		"metaLabel": strings.Join(metaParts, " · "),
		"sortMode":  snap.SortMode,
		"total":     snap.Total,
		"items":     snap.Threads,
	})
}

func (s *RPCServer) handleReviews(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
	cursor := r.URL.Query().Get("cursor")
	snap, err := s.engine.GetReviewsPage(r.Context(), cursor)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "engine_unavailable", "error": err.Error()})
		return
	}
	resp := map[string]any{
		"status":    snap.Status,
		"error":     snap.Error,
		"metaLabel": snap.SubjectTitle,
		"total":     snap.Total,
		"items":     snap.Reviews,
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
		writeRPCJSON(w, http.StatusBadGateway, map[string]string{"code": "upstream_error", "error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"id":       detail.ID,
		"title":    detail.Title,
		"author":   detail.Author,
		"content":  detail.Content,
		"comments": detail.Comments,
	})
}

// handleBrowse serves the frozen `browser` Companion primitive for both search and N-level drill-down.
// Query: ?target=bangumi|danmaku&q=<keyword>&parentId=<id>
func (s *RPCServer) handleBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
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
		writeRPCJSON(w, http.StatusOK, map[string]any{
			"parentTitle": title,
			"items":       nodes,
		})
		return
	}

	items, err := s.engine.SearchMatch(r.Context(), target, q)
	if err != nil {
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
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"items": nodes,
	})
}

// handleSelect serves leaf selection for the frozen `browser` Companion primitive.
func (s *RPCServer) handleSelect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
		return
	}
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
	msg := "已完成切换"
	if wire.Target == "bangumi" {
		msg = fmt.Sprintf("已绑定 Bangumi 条目：%s", wire.Title)
	} else if wire.Target == "danmaku" {
		msg = fmt.Sprintf("已切换弹幕源：%s", snap.MatchTitle)
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": msg,
		"state":   snap.ToExtensionState(),
	})
}
