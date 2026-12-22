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

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

const PluginID = "uvu/uvu-anime"

// RPCServer exposes a strictly local-only, zero-config-write ext-v1 RPC server for one 1:1 anime engine.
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

	listener  net.Listener
	server    *http.Server
	mu        sync.Mutex
	closed    bool
	lastTitle string
	lastPath  string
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

	id := runtimehub.NewID(4) // 8 hex chars -> keeps unix socket filename tiny (r-xxxxxxxx.sock)
	startedAt := time.Now().UnixMilli()

	var ln net.Listener
	var rpcNet, rpcAddr, rpcSecret string
	var err error
	if runtime.GOOS == "windows" {
		rpcNet = "tcp"
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		rpcAddr = ln.Addr().String()
		rpcSecret = runtimehub.NewID(32)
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
	mux.HandleFunc("/v1/ping", s.withAuth(s.handlePing))
	mux.HandleFunc("/v1/state", s.withAuth(s.handleState))
	mux.HandleFunc("/v1/playback", s.withAuth(s.handlePlayback))
	mux.HandleFunc("/v1/extension/schema", s.withAuth(s.handleAdminSchema))
	mux.HandleFunc("/v1/config/validate", s.withAuth(s.handleConfigValidate))
	mux.HandleFunc("/v1/config/reload", s.withAuth(s.handleConfigReload))
	mux.HandleFunc("/v1/companion/manifest", s.withAuth(s.handleCompanionManifest))
	mux.HandleFunc("/v1/ext/danmaku/tune", s.withAuth(s.handleDanmakuTune))
	mux.HandleFunc("/v1/ext/comments", s.withAuth(s.handleComments))
	mux.HandleFunc("/v1/ext/reviews", s.withAuth(s.handleReviews))
	mux.HandleFunc("/v1/ext/reviews/", s.withAuth(s.handleReviewDetail))
	mux.HandleFunc("/v1/ext/match/search", s.withAuth(s.handleMatchSearch))
	mux.HandleFunc("/v1/ext/match/episodes/", s.withAuth(s.handleMatchEpisodes))
	mux.HandleFunc("/v1/ext/match/select", s.withAuth(s.handleMatchSelect))

	s.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = s.server.Serve(ln)
	}()

	if err := s.registerMetadata("", ""); err != nil {
		s.Close()
		return nil, err
	}

	opts.Engine.SetStateObserver(func(event string) {
		if event != "anime.state" {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			if snap, serr := opts.Engine.SnapshotLiveState(ctx); serr == nil {
				_ = s.registerMetadata(snap.DisplayName, snap.SanitizedPath)
			}
		}()
	})

	return s, nil
}

func (s *RPCServer) InstanceID() string { return s.instanceID }
func (s *RPCServer) RPCNetwork() string { return s.rpcNetwork }
func (s *RPCServer) RPCAddr() string    { return s.rpcAddr }

func (s *RPCServer) registerMetadata(mediaTitle, sanitizedPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if s.lastTitle == mediaTitle && s.lastPath == sanitizedPath && s.lastTitle != "" {
		return nil
	}
	s.lastTitle = mediaTitle
	s.lastPath = sanitizedPath

	rec := runtimehub.InstanceRecord{
		InstanceID:    s.instanceID,
		Kind:          "anime",
		PID:           os.Getpid(),
		MpvPID:        s.mpvPID,
		MpvSocket:     s.mpvSocket,
		MpvConfigDir:  s.mpvConfigDir,
		RPCNetwork:    s.rpcNetwork,
		RPCAddr:       s.rpcAddr,
		RPCSecret:     s.rpcSecret,
		MediaTitle:    mediaTitle,
		SanitizedPath: sanitizedPath,
		StartedAt:     s.startedAt,
		Extensions: []runtimehub.ExtensionDecl{
			{
				PluginID:                  PluginID,
				DisplayName:               "UvU 弹幕与评论",
				ConfigFile:                "script-opts/uvu_plugin.json",
				AdminSchemaEndpoint:       "/v1/extension/schema",
				AdminValidateEndpoint:     "/v1/config/validate",
				AdminReloadEndpoint:       "/v1/config/reload",
				CompanionManifestEndpoint: "/v1/companion/manifest",
				AllowedCompanionRoutes: []string{
					"GET /v1/companion/manifest",
					"GET /v1/ext/comments",
					"GET /v1/ext/reviews",
					"GET /v1/ext/reviews/*",
					"POST /v1/ext/danmaku/tune",
					"POST /v1/ext/match/search",
					"GET /v1/ext/match/episodes/*",
					"POST /v1/ext/match/select",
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

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_ = s.server.Shutdown(ctx)
	_ = s.listener.Close()
	runtimehub.Unregister(s.runtimeDir, s.instanceID, s.rpcNetwork, s.rpcAddr)
}

func (s *RPCServer) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.rpcSecret != "" {
			want := "Bearer " + s.rpcSecret
			got := r.Header.Get("Authorization")
			if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
				writeRPCJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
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
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"instanceId": s.instanceID,
		"startedAt":  s.startedAt,
		"pluginId":   PluginID,
	})
}

func (s *RPCServer) handleState(w http.ResponseWriter, r *http.Request) {
	snap, err := s.engine.SnapshotLiveState(r.Context())
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	if r.URL.Query().Get("scope") == "companion" {
		writeRPCJSON(w, http.StatusOK, snap.ToCompanion())
		return
	}
	writeRPCJSON(w, http.StatusOK, snap)
}

func (s *RPCServer) handlePlayback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var act app.PlaybackAction
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&act); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	snap, err := s.engine.ExecutePlaybackAction(r.Context(), act)
	if err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, snap.ToCompanion())
}

// handleAdminSchema returns a self-describing Studio extension form schema + current live values
// so pure mpvhub renders the Danmaku tuner dynamically with zero hardcoded anime UI logic.
func (s *RPCServer) handleAdminSchema(w http.ResponseWriter, r *http.Request) {
	snap, err := s.engine.SnapshotLiveState(r.Context())
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"pluginId":     PluginID,
		"displayName":  "UvU 弹幕与评论",
		"configFile":   "script-opts/uvu_plugin.json",
		"tuneEndpoint": "/v1/ext/danmaku/tune",
		"liveState":    snap,
		"values":       snap.Config,
		"groups": []map[string]any{
			{
				"id":    "danmaku-appearance",
				"title": "弹幕外观与排版",
				"fields": []map[string]any{
					{"key": "danmakuEnabled", "label": "启用弹幕", "type": "bool", "live": true},
					{"key": "danmakuOpacity", "label": "不透明度", "type": "range", "min": 0.1, "max": 1.0, "step": 0.02, "live": true},
					{"key": "danmakuFontSize", "label": "字号 (px)", "type": "range", "min": 16, "max": 72, "step": 1, "live": true},
					{"key": "danmakuStrokeWidth", "label": "描边宽度", "type": "range", "min": 0, "max": 6, "step": 0.2, "live": true},
					{"key": "danmakuBold", "label": "粗体字", "type": "bool", "live": true},
					{"key": "danmakuDurationSec", "label": "滚动时长 (秒)", "type": "range", "min": 3, "max": 16, "step": 0.5, "live": true},
					{"key": "danmakuMaxLines", "label": "最大同屏行数", "type": "range", "min": 2, "max": 24, "step": 1, "live": true},
					{"key": "danmakuAreaRatio", "label": "显示区域占比", "type": "range", "min": 0.25, "max": 1.0, "step": 0.05, "live": true},
					{"key": "danmakuOffsetSec", "label": "时间偏移 (秒)", "type": "range", "min": -30, "max": 30, "step": 0.5, "live": true},
					{"key": "danmakuFontName", "label": "弹幕字体", "type": "string", "live": true},
					{"key": "hudFontName", "label": "HUD 字体", "type": "string", "live": true},
				},
			},
			{
				"id":    "danmaku-filter",
				"title": "过滤与显示开关",
				"fields": []map[string]any{
					{"key": "danmakuShowScroll", "label": "滚动弹幕", "type": "bool", "live": true},
					{"key": "danmakuShowTop", "label": "顶部弹幕", "type": "bool", "live": true},
					{"key": "danmakuShowBottom", "label": "底部弹幕", "type": "bool", "live": true},
					{"key": "danmakuShowColored", "label": "彩色弹幕", "type": "bool", "live": true},
					{"key": "danmakuMergeDuplicates", "label": "合并重复弹幕", "type": "bool", "live": true},
					{"key": "danmakuChConvert", "label": "简繁转换", "type": "select", "live": true, "options": []map[string]any{
						{"value": 0, "label": "不转换"},
						{"value": 1, "label": "转为简体"},
						{"value": 2, "label": "转为繁体"},
					}},
					{"key": "danmakuBlockedKeywords", "label": "屏蔽关键词（逗号或换行分隔，支持 re: 正则）", "type": "tags", "live": true},
					{"key": "danmakuBlockedSources", "label": "屏蔽弹幕来源（如 Bilibili, AcFun）", "type": "tags", "live": true},
					{"key": "commentsAutoPause", "label": "打开评论 HUD 时自动暂停", "type": "bool", "live": true},
				},
			},
		},
	})
}

func (s *RPCServer) handleConfigValidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var raw json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&raw); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	normalized, errs, err := app.ValidateConfigJSON(raw)
	if err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]any{
			"valid":  false,
			"error":  err.Error(),
			"errors": errs,
		})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"valid":      true,
		"normalized": json.RawMessage(normalized),
	})
}

func (s *RPCServer) handleConfigReload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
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
		writeRPCJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, snap)
}

func (s *RPCServer) handleCompanionManifest(w http.ResponseWriter, r *http.Request) {
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"pluginId":     PluginID,
		"displayName":  "Bangumi 评论 & 弹幕",
		"statusMetric": map[string]any{"label": "弹幕", "stateKey": "danmakuCount"},
		"quickActions": []map[string]any{
			{"action": "toggle_danmaku", "stateKey": "danmakuEnabled", "onLabel": "关弹", "offLabel": "开弹"},
		},
		"tabs": []map[string]any{
			{
				"id":                "comments",
				"label":             "单集评论",
				"primitive":         "thread-list",
				"endpoint":          "/v1/ext/comments",
				"emptyMessage":      "当前集尚未匹配 Bangumi 条目",
				"conflictMessage":   "检测到条目归属冲突，请手动确认：",
				"searchActionLabel": "中文搜番绑定",
				"searchTarget":      "bangumi",
			},
			{
				"id":                "reviews",
				"label":             "条目长评",
				"primitive":         "article-list",
				"endpoint":          "/v1/ext/reviews",
				"detailEndpoint":    "/v1/ext/reviews/",
				"emptyMessage":      "尚未绑定 Bangumi 条目",
				"searchActionLabel": "中文搜番绑定",
				"searchTarget":      "bangumi",
			},
			{
				"id":               "match",
				"label":            "搜番改绑",
				"primitive":        "search-picker",
				"searchEndpoint":   "/v1/ext/match/search",
				"childrenEndpoint": "/v1/ext/match/episodes/",
				"selectEndpoint":   "/v1/ext/match/select",
				"targets": []map[string]any{
					{
						"id":            "bangumi",
						"label":         "Bangumi 评论条目标定",
						"placeholder":   "输入中文番剧名或 Bangumi 条目 ID",
						"twoLevel":      false,
						"selectField":   "itemId",
						"switchToTabId": "comments",
					},
					{
						"id":          "danmaku",
						"label":       "弹弹play 弹幕源",
						"placeholder": "输入动画名搜索弹幕库",
						"twoLevel":    true,
						"backLabel":   "返回条目列表",
					},
				},
			},
			{
				"id":        "tune",
				"label":     "弹幕微调",
				"primitive": "quick-sliders",
				"endpoint":  "/v1/ext/danmaku/tune",
				"title":     "实时弹幕微调（仅内存，不改盘）",
				"toggles": []map[string]any{
					{"key": "danmakuEnabled", "onLabel": "弹幕：开", "offLabel": "弹幕：关"},
				},
				"sliders": []map[string]any{
					{"key": "danmakuOpacity", "label": "透明度", "min": 0.1, "max": 1.0, "step": 0.05, "format": "percent"},
					{"key": "danmakuFontSize", "label": "字号", "min": 18, "max": 64, "step": 2, "unit": "px"},
				},
				"steppers": []map[string]any{
					{"label": "时间偏移", "stateKey": "offsetSec", "action": "offset_delta", "step": 0.5, "unit": "s"},
				},
			},
		},
	})
}

func (s *RPCServer) handleDanmakuTune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var patch app.DanmakuTunePatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&patch); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	snap, err := s.engine.ApplyLiveDanmakuTune(r.Context(), patch)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"clientSeq": patch.ClientSeq,
		"state":     snap.ToCompanion(),
	})
}

func (s *RPCServer) handleComments(w http.ResponseWriter, r *http.Request) {
	sortMode := r.URL.Query().Get("sort")
	refresh := r.URL.Query().Get("refresh") == "1"
	snap, err := s.engine.GetCommentsOrTriggerLazyLoad(r.Context(), sortMode, refresh)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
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
	loadMore := r.URL.Query().Get("more") == "1"
	snap, err := s.engine.GetReviewsOrTriggerLazyLoad(r.Context(), loadMore)
	if err != nil {
		writeRPCJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	items := make([]map[string]any, 0, len(snap.Reviews))
	for _, rv := range snap.Reviews {
		items = append(items, map[string]any{
			"itemId":    rv.BlogID,
			"author":    rv.Author,
			"title":     rv.Title,
			"summary":   rv.Summary,
			"replies":   rv.Replies,
			"updatedAt": rv.UpdatedAt,
		})
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"status":    snap.Status,
		"error":     snap.Error,
		"metaLabel": snap.SubjectTitle,
		"total":     snap.Total,
		"hasMore":   snap.HasMore,
		"items":     items,
	})
}

func (s *RPCServer) handleReviewDetail(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimPrefix(r.URL.Path, "/v1/ext/reviews/")
	blogID, err := strconv.ParseInt(strings.TrimSpace(rawID), 10, 64)
	if err != nil || blogID <= 0 {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_item_id"})
		return
	}
	detail, err := s.engine.GetReviewDetailByID(r.Context(), blogID)
	if err != nil {
		writeRPCJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"itemId":   detail.BlogID,
		"title":    detail.Title,
		"author":   detail.Author,
		"content":  detail.Content,
		"comments": detail.Comments,
	})
}

func (s *RPCServer) handleMatchSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		Target  string `json:"target"`
		Keyword string `json:"keyword"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	items, err := s.engine.SearchMatch(r.Context(), req.Target, req.Keyword)
	if err != nil {
		writeRPCJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *RPCServer) handleMatchEpisodes(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimPrefix(r.URL.Path, "/v1/ext/match/episodes/")
	groupID, err := strconv.ParseInt(strings.TrimSpace(rawID), 10, 64)
	if err != nil || groupID <= 0 {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_group_id"})
		return
	}
	title, eps, err := s.engine.ListMatchEpisodes(r.Context(), groupID)
	if err != nil {
		writeRPCJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	children := make([]map[string]any, 0, len(eps))
	for _, ep := range eps {
		children = append(children, map[string]any{
			"itemId":    ep.EpisodeID,
			"itemCode":  ep.EpisodeNumber,
			"itemTitle": ep.EpisodeTitle,
		})
	}
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"groupId":    groupID,
		"groupTitle": title,
		"children":   children,
	})
}

func (s *RPCServer) handleMatchSelect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var wire struct {
		Target     string `json:"target"`
		GroupID    int64  `json:"groupId"`
		GroupTitle string `json:"groupTitle"`
		ItemID     int64  `json:"itemId"`
		ItemCode   string `json:"itemCode"`
		ItemTitle  string `json:"itemTitle"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&wire); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	req := app.MatchSelectRequest{
		Target:       wire.Target,
		SubjectID:    wire.ItemID,
		AnimeID:      wire.GroupID,
		AnimeTitle:   wire.GroupTitle,
		EpisodeID:    wire.ItemID,
		EpisodeNum:   wire.ItemCode,
		EpisodeTitle: wire.ItemTitle,
	}
	snap, err := s.engine.SelectMatch(r.Context(), req)
	if err != nil {
		if err.Error() == "episode_pick_required" {
			writeRPCJSON(w, http.StatusConflict, map[string]string{"error": "episode_pick_required"})
			return
		}
		writeRPCJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeRPCJSON(w, http.StatusOK, snap.ToCompanion())
}
