package main

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func isZhLang(loc string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(loc)), "zh")
}

func isZhLocale(r *http.Request) bool {
	return isZhLang(r.Header.Get("X-Mpvhub-Locale"))
}

func pickLocale(zh bool, zhText, enText string) string {
	if zh {
		return zhText
	}
	return enText
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type apiHandler struct {
	app       *App
	instID    string
	startedAt int64
	rpcSecret string
	adminOnly bool
	extDecl   runtimehub.ExtensionDecl
}

func newAPIHandler(app *App, instID string, startedAt int64, rpcSecret string, adminOnly bool) *apiHandler {
	extDecl := runtimehub.ExtensionDecl{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        pluginID,
		DisplayName:     displayNameEN,
		DisplayNameL10n: map[string]string{
			"en":    displayNameEN,
			"zh-CN": displayNameZH,
		},
		ConfigFile: configRel,
		ConfigMode: "0600",
		Capabilities: runtimehub.ExtensionCapabilities{
			AdminSchema:       true,
			AdminTune:         !adminOnly,
			AdminSave:         true,
			AdminAction:       true,
			CompanionManifest: !adminOnly,
			CompanionState:    !adminOnly,
			CompanionTune:     !adminOnly,
			CompanionAction:   !adminOnly,
		},
	}
	if !adminOnly {
		extDecl.AllowedCompanionRoutes = []string{
			"GET /ext/v1/companion/browse",
			"POST /ext/v1/companion/select",
		}
	}
	return &apiHandler{
		app:       app,
		instID:    instID,
		startedAt: startedAt,
		rpcSecret: rpcSecret,
		adminOnly: adminOnly,
		extDecl:   extDecl,
	}
}

func buildHTTPHandler(app *App, instID string, startedAt int64, rpcSecret string, adminOnly bool) http.Handler {
	h := newAPIHandler(app, instID, startedAt, rpcSecret, adminOnly)
	mux := http.NewServeMux()
	h.registerAdminRoutes(mux)
	if !adminOnly {
		h.registerCompanionRoutes(mux)
	}
	return mux
}

func (h *apiHandler) authMethod(method string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.rpcSecret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.rpcSecret)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "unauthorized", "error": "unauthorized"})
			return
		}
		if r.Method != method {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
			return
		}
		if method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		next(w, r)
	}
}

func (h *apiHandler) registerCompanionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/ext/v1/companion/manifest", h.authMethod(http.MethodGet, h.handleCompanionManifest))
	mux.HandleFunc("/ext/v1/companion/state", h.authMethod(http.MethodGet, h.handleCompanionState))
	mux.HandleFunc("/ext/v1/companion/tune", h.authMethod(http.MethodPost, h.applyTune))
	mux.HandleFunc("/ext/v1/companion/action", h.authMethod(http.MethodPost, h.handleCompanionAction))
	mux.HandleFunc("/ext/v1/companion/browse", h.authMethod(http.MethodGet, h.handleCompanionBrowse))
	mux.HandleFunc("/ext/v1/companion/select", h.authMethod(http.MethodPost, h.handleCompanionSelect))
}

func (h *apiHandler) handleCompanionManifest(w http.ResponseWriter, r *http.Request) {
	zh := isZhLocale(r)
	writeJSON(w, 200, map[string]any{
		"protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": pluginID,
		"displayName":  pickLocale(zh, displayNameZH, displayNameEN),
		"statusMetric": map[string]any{"key": "bookmarkCount", "label": pickLocale(zh, "书签", "Bookmarks")},
		"quickActions": []map[string]any{{"actionId": "add_bookmark", "onLabel": pickLocale(zh, "+书签", "+Mark")}},
		"tabs": []map[string]any{
			{
				"id": "list", "label": pickLocale(zh, "书签列表", "Bookmarks"), "primitive": "browser",
				"searchable": false, "initialLoad": true,
				"browseEndpoint": "/ext/v1/companion/browse", "selectEndpoint": "/ext/v1/companion/select",
			},
			{
				"id": "ctrl", "label": pickLocale(zh, "A-B 与微调", "A-B & Controls"), "primitive": "controls",
				"title": pickLocale(zh, "书签跳转与 A-B 循环控制", "Bookmark Jump & A-B Loop"),
				"metrics": []map[string]any{
					{"key": "bookmarkCount", "label": pickLocale(zh, "当前书签", "Bookmarks")},
					{"key": "abStatusLabel", "label": pickLocale(zh, "A-B 状态", "A-B Loop")},
				},
				"toggles": []map[string]any{{"key": "autoResume", "onLabel": pickLocale(zh, "跳转后续播：开", "Auto-Resume: On"), "offLabel": pickLocale(zh, "跳转后续播：关", "Auto-Resume: Off")}},
				"sliders": []map[string]any{{"key": "leadInSec", "label": pickLocale(zh, "提前回退", "Lead-In"), "min": -5, "max": 5, "step": 0.5, "unit": "s"}},
				"selects": []map[string]any{{"key": "sortOrder", "label": pickLocale(zh, "排序方式", "Sort"), "options": []map[string]any{
					{"value": "time", "label": pickLocale(zh, "按时间轴", "Timestamp")}, {"value": "recent", "label": pickLocale(zh, "按最近添加", "Recent")},
				}}},
				"steppers": []map[string]any{{"key": "leadInSec", "label": pickLocale(zh, "回退步进", "Lead-In Step"), "actionId": "lead_in_delta", "step": 0.5, "unit": "s"}},
				"actions": []map[string]any{
					{"actionId": "add_bookmark", "label": pickLocale(zh, "标记当前时间点", "Add Bookmark Here"), "variant": "primary"},
					{"actionId": "toggle_ab_loop", "label": pickLocale(zh, "设置/切换 A-B 点", "Cycle A-B Loop")},
				},
			},
		},
	})
}

func (h *apiHandler) handleCompanionState(w http.ResponseWriter, r *http.Request) {
	_ = h.app.refreshABState(r.Context())
	rev, st := h.app.extStateEnvelopeForLocale(isZhLocale(r))
	writeJSON(w, 200, map[string]any{"revision": rev, "state": st})
}

func (h *apiHandler) handleCompanionAction(w http.ResponseWriter, r *http.Request) {
	zh := isZhLocale(r)
	var req struct {
		ActionID string  `json:"actionId"`
		Value    float64 `json:"value"`
		ItemID   string  `json:"itemId"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, 400, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	switch req.ActionID {
	case "add_bookmark":
		_, msg := h.app.addCurrentBookmark(r.Context(), zh)
		rev, st := h.app.extStateEnvelopeForLocale(zh)
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "refreshView": true, "revision": rev, "state": st})
	case "delete_bookmark":
		if strings.TrimSpace(req.ItemID) == "" || !h.app.deleteBookmark(strings.TrimSpace(req.ItemID)) {
			writeJSON(w, 400, map[string]string{"code": "bookmark_not_found", "error": pickLocale(zh, "未找到该书签", "bookmark not found")})
			return
		}
		rev, st := h.app.extStateEnvelopeForLocale(zh)
		writeJSON(w, 200, map[string]any{"ok": true, "message": pickLocale(zh, "已删除书签", "Bookmark deleted"), "refreshView": true, "revision": rev, "state": st})
	case "lead_in_delta":
		h.app.mu.Lock()
		h.app.cfg.LeadInSec = math.Max(-5, math.Min(5, math.Round((h.app.cfg.LeadInSec+req.Value)*10)/10))
		cur := h.app.cfg.LeadInSec
		h.app.revision++
		h.app.mu.Unlock()
		rev, st := h.app.extStateEnvelopeForLocale(zh)
		msg := pickLocale(zh, fmt.Sprintf("提前回退 %.1fs", cur), fmt.Sprintf("Lead-in %.1fs", cur))
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "revision": rev, "state": st})
	case "toggle_ab_loop":
		if h.app.ipc != nil {
			_, _ = h.app.ipc.Command(r.Context(), []any{"ab-loop"})
		}
		_ = h.app.refreshABState(r.Context())
		h.app.mu.Lock()
		h.app.revision++
		lbl := h.app.formatABStatusLabelLocked(zh)
		h.app.mu.Unlock()
		rev, st := h.app.extStateEnvelopeForLocale(zh)
		msg := pickLocale(zh, "A-B 循环："+lbl, "A-B loop: "+lbl)
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "revision": rev, "state": st})
	default:
		writeJSON(w, 400, map[string]string{"code": "unknown_action", "error": "unknown_action"})
	}
}

func (h *apiHandler) handleCompanionBrowse(w http.ResponseWriter, r *http.Request) {
	zh := isZhLocale(r)
	nodes := h.app.listNodes(zh)
	if len(nodes) == 0 {
		writeJSON(w, 200, map[string]any{
			"status": "empty",
			"items":  nodes,
			"emptyState": map[string]any{
				"kind":    "empty",
				"message": pickLocale(zh, "当前视频暂无时间书签", "No bookmarks yet for this video"),
				"action":  map[string]any{"label": pickLocale(zh, "标记当前时间点", "Add Bookmark Here"), "actionId": "add_bookmark"},
			},
		})
		return
	}
	writeJSON(w, 200, map[string]any{"status": "ready", "items": nodes})
}

func (h *apiHandler) handleCompanionSelect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, 400, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	msg, jerr := h.app.jumpBookmark(r.Context(), req.ID, isZhLocale(r))
	if jerr != nil {
		writeJSON(w, 400, map[string]string{"code": "jump_failed", "error": jerr.Error()})
		return
	}
	rev, st := h.app.extStateEnvelopeForLocale(isZhLocale(r))
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "revision": rev, "state": st})
}
