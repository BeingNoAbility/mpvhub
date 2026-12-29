package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func (h *apiHandler) registerAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/ext/v1/health", h.authMethod(http.MethodGet, h.handleHealth))
	mux.HandleFunc("/ext/v1/admin/schema", h.authMethod(http.MethodGet, h.handleAdminSchema))
	mux.HandleFunc("/ext/v1/admin/tune", h.authMethod(http.MethodPost, h.applyTune))
	mux.HandleFunc("/ext/v1/admin/validate", h.authMethod(http.MethodPost, h.handleAdminValidate))
	mux.HandleFunc("/ext/v1/admin/reload", h.authMethod(http.MethodPost, h.handleAdminReload))
	mux.HandleFunc("/ext/v1/admin/action", h.authMethod(http.MethodPost, h.handleAdminAction))
}

func (h *apiHandler) applyTune(w http.ResponseWriter, r *http.Request) {
	if h.adminOnly {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"code":  "offline_tune_unsupported",
			"error": "live tuning is disabled in offline admin-only mode",
		})
		return
	}
	var patch struct {
		ClientSeq  int64    `json:"clientSeq"`
		LeadInSec  *float64 `json:"leadInSec"`
		AutoResume *bool    `json:"autoResume"`
		SortOrder  *string  `json:"sortOrder"`
	}
	if json.NewDecoder(r.Body).Decode(&patch) != nil {
		writeJSON(w, 400, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	h.app.mu.Lock()
	if patch.ClientSeq > 0 && patch.ClientSeq <= h.app.lastSeq {
		last := h.app.lastSeq
		h.app.mu.Unlock()
		rev, st := h.app.extStateEnvelopeForLocale(isZhLocale(r))
		writeJSON(w, 200, map[string]any{"ok": true, "stale": true, "clientSeq": last, "revision": rev, "state": st})
		return
	}
	if patch.ClientSeq > h.app.lastSeq {
		h.app.lastSeq = patch.ClientSeq
	}
	if patch.LeadInSec != nil {
		h.app.cfg.LeadInSec = math.Max(-5, math.Min(5, *patch.LeadInSec))
	}
	if patch.AutoResume != nil {
		h.app.cfg.AutoResume = *patch.AutoResume
	}
	if patch.SortOrder != nil && (*patch.SortOrder == "time" || *patch.SortOrder == "recent") {
		h.app.cfg.SortOrder = *patch.SortOrder
	}
	h.app.revision++
	last := h.app.lastSeq
	h.app.mu.Unlock()
	rev, st := h.app.extStateEnvelopeForLocale(isZhLocale(r))
	writeJSON(w, 200, map[string]any{"ok": true, "stale": false, "clientSeq": last, "revision": rev, "state": st})
}

func (h *apiHandler) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, runtimehub.HealthResponse{
		OK:              true,
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		InstanceID:      h.instID,
		StartedAt:       h.startedAt,
		Extensions:      []runtimehub.ExtensionDecl{h.extDecl},
	})
}

func (h *apiHandler) buildSchemaStatusAndActions(zh bool, cnt int, abLabel, cfgPath string) ([]map[string]any, []map[string]any) {
	if !h.adminOnly {
		statusItems := []map[string]any{
			{"label": pickLocale(zh, "当前文件书签数", "Bookmarks"), "value": fmt.Sprintf("%d", cnt)},
			{"label": pickLocale(zh, "A-B 循环状态", "A-B Loop"), "value": abLabel},
		}
		actions := []map[string]any{
			{"id": "validate_sync", "label": pickLocale(zh, "校验同步地址格式", "Validate Sync URL"), "passDraftValues": true},
			{"id": "clear_bookmarks", "label": pickLocale(zh, "清空当前文件书签", "Clear Current File Bookmarks"), "variant": "danger"},
		}
		return statusItems, actions
	}

	totalBM, fileCnt := h.app.savedBookmarkSummary()
	savedVal := "0"
	if totalBM > 0 {
		if zh {
			savedVal = fmt.Sprintf("%d 条（%d 个视频）", totalBM, fileCnt)
		} else {
			unit := "videos"
			if fileCnt == 1 {
				unit = "video"
			}
			savedVal = fmt.Sprintf("%d (%d %s)", totalBM, fileCnt, unit)
		}
	}
	cfgDisplay := cfgPath
	if cfgDisplay == "" {
		cfgDisplay = configRel
	}
	statusItems := []map[string]any{
		{"label": pickLocale(zh, "已保存书签", "Saved Bookmarks"), "value": savedVal},
		{"label": pickLocale(zh, "配置文件", "Config File"), "value": cfgDisplay},
	}
	actions := []map[string]any{
		{"id": "validate_sync", "label": pickLocale(zh, "校验同步地址格式", "Validate Sync URL"), "passDraftValues": true},
	}
	return statusItems, actions
}

func (h *apiHandler) handleAdminSchema(w http.ResponseWriter, r *http.Request) {
	zh := isZhLocale(r)
	if !h.adminOnly && h.app.ipc != nil {
		_ = h.app.refreshABState(r.Context())
	}
	h.app.mu.Lock()
	vals := map[string]any{
		"leadInSec":    h.app.cfg.LeadInSec,
		"autoResume":   h.app.cfg.AutoResume,
		"sortOrder":    h.app.cfg.SortOrder,
		"syncEndpoint": h.app.cfg.SyncEndpoint,
		"syncToken":    "", // NEVER leak plaintext secret!
	}
	cnt := len(h.app.byFile[h.app.currentFileKeyLocked()])
	abLabel := h.app.formatABStatusLabelLocked(zh)
	cfgPath := h.app.configPath
	h.app.mu.Unlock()

	statusItems, actions := h.buildSchemaStatusAndActions(zh, cnt, abLabel, cfgPath)
	liveFlag := !h.adminOnly
	writeJSON(w, 200, map[string]any{
		"protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": pluginID,
		"displayName": pickLocale(zh, displayNameZH, displayNameEN),
		"configFile":  configRel, "configMode": "0600",
		"statusItems": statusItems,
		"actions":     actions,
		"values":      vals,
		"secretState": h.app.secretState(),
		"groups": []map[string]any{
			{"id": "bm-main", "label": pickLocale(zh, "书签跳转与同步凭证（0600 只写保护）", "Bookmarks & Sync Credentials (0600)")},
		},
		"fields": []map[string]any{
			{"key": "leadInSec", "group": "bm-main", "label": pickLocale(zh, "跳转提前回退", "Jump Lead-In"), "type": "range", "min": -5, "max": 5, "step": 0.5, "unit": "s", "live": liveFlag},
			{"key": "autoResume", "group": "bm-main", "label": pickLocale(zh, "跳转后自动续播", "Auto-Resume on Jump"), "type": "bool", "live": liveFlag},
			{"key": "sortOrder", "group": "bm-main", "label": pickLocale(zh, "书签排序", "Sort Order"), "type": "select", "live": liveFlag, "options": []map[string]any{
				{"value": "time", "label": pickLocale(zh, "按时间轴升序", "By Timestamp")},
				{"value": "recent", "label": pickLocale(zh, "按最近添加倒序", "Newest First")},
			}},
			{"key": "syncEndpoint", "group": "bm-main", "label": pickLocale(zh, "可选 WebDAV 同步地址", "Optional WebDAV Sync URL"), "type": "string", "placeholder": "https://dav.example.com/bookmarks"},
			{"key": "syncToken", "group": "bm-main", "label": pickLocale(zh, "同步密钥 (Token)", "Sync Token"), "type": "secret", "description": pickLocale(zh, "0600 落盘保护；留空保留磁盘原值，环境变量注入绝不落盘", "Protected with 0600; leave blank to keep existing")},
		},
	})
}

type adminValidateRequest struct {
	Values          map[string]any `json:"values"`
	CurrentDiskText string         `json:"currentDiskText"`
	ClearSecrets    []string       `json:"clearSecrets"`
}

func applyValidatedValues(base *Config, req adminValidateRequest) {
	diskToken := base.SyncToken // strictly from currentDiskText, NEVER from env!
	if v, ok := req.Values["leadInSec"].(float64); ok {
		base.LeadInSec = v
	}
	if v, ok := req.Values["autoResume"].(bool); ok {
		base.AutoResume = v
	}
	if v, ok := req.Values["sortOrder"].(string); ok {
		base.SortOrder = v
	}
	if v, ok := req.Values["syncEndpoint"].(string); ok {
		base.SyncEndpoint = strings.TrimSpace(v)
	}
	clearTok := false
	for _, k := range req.ClearSecrets {
		if k == "syncToken" {
			clearTok = true
		}
	}
	if clearTok {
		base.SyncToken = ""
	} else if v, ok := req.Values["syncToken"].(string); ok && strings.TrimSpace(v) != "" {
		base.SyncToken = strings.TrimSpace(v)
	} else {
		base.SyncToken = diskToken
	}
}

func validateConfigFields(base Config, zh bool) map[string]string {
	fieldErrs := map[string]string{}
	if base.LeadInSec < -5 || base.LeadInSec > 5 {
		fieldErrs["leadInSec"] = pickLocale(zh, "跳转提前回退必须在 -5 到 5 秒之间", "leadInSec must be between -5 and 5")
	}
	if base.SortOrder != "time" && base.SortOrder != "recent" {
		fieldErrs["sortOrder"] = pickLocale(zh, "排序方式仅支持 time 或 recent", "sortOrder must be time or recent")
	}
	if base.SyncEndpoint != "" && !strings.HasPrefix(base.SyncEndpoint, "https://") {
		fieldErrs["syncEndpoint"] = pickLocale(zh, "同步地址必须以 https:// 开头", "syncEndpoint must use https://")
	}
	return fieldErrs
}

func renderMergedConfig(rawDisk map[string]any, base Config) string {
	// Preserve unknown keys from currentDiskText while writing normalized known fields
	merged := make(map[string]any, len(rawDisk)+6)
	for k, v := range rawDisk {
		merged[k] = v
	}
	normBytes, _ := json.Marshal(base)
	var normMap map[string]any
	_ = json.Unmarshal(normBytes, &normMap)
	for k, v := range normMap {
		merged[k] = v
	}
	if base.SyncToken == "" {
		delete(merged, "syncToken")
	}
	if base.SyncEndpoint == "" {
		delete(merged, "syncEndpoint")
	}
	out, _ := json.MarshalIndent(merged, "", "  ")
	return string(append(out, '\n'))
}

func (h *apiHandler) handleAdminValidate(w http.ResponseWriter, r *http.Request) {
	zh := isZhLocale(r)
	var req adminValidateRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, 400, map[string]any{"valid": false, "code": "invalid_json", "error": "invalid_json"})
		return
	}
	rawDisk := map[string]any{}
	base := defaultConfig()
	if strings.TrimSpace(req.CurrentDiskText) != "" {
		if err := json.Unmarshal([]byte(req.CurrentDiskText), &rawDisk); err != nil {
			writeJSON(w, 400, map[string]any{
				"valid": false,
				"code":  "invalid_disk_json",
				"error": "invalid existing disk JSON: " + err.Error(),
			})
			return
		}
		if err := json.Unmarshal([]byte(req.CurrentDiskText), &base); err != nil {
			writeJSON(w, 400, map[string]any{
				"valid": false,
				"code":  "invalid_disk_json",
				"error": "invalid existing disk JSON: " + err.Error(),
			})
			return
		}
	}
	applyValidatedValues(&base, req)
	if fieldErrs := validateConfigFields(base, zh); len(fieldErrs) > 0 {
		writeJSON(w, 400, map[string]any{"valid": false, "code": "validation_failed", "error": "validation_failed", "fieldErrors": fieldErrs})
		return
	}
	writeJSON(w, 200, map[string]any{"valid": true, "renderedText": renderMergedConfig(rawDisk, base), "hasSecrets": true})
}

func (h *apiHandler) handleAdminReload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ConfigPath string `json:"configPath"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	p := strings.TrimSpace(req.ConfigPath)
	h.app.mu.Lock()
	if p == "" {
		p = h.app.configPath
	} else if h.app.configPath == "" {
		h.app.configPath = p
	}
	h.app.cfg = loadConfig(p)
	h.app.revision++
	h.app.mu.Unlock()
	rev, st := h.app.extStateEnvelopeForLocale(isZhLocale(r))
	writeJSON(w, 200, map[string]any{"ok": true, "revision": rev, "state": st})
}

func (h *apiHandler) handleAdminAction(w http.ResponseWriter, r *http.Request) {
	zh := isZhLocale(r)
	var req struct {
		ActionID    string         `json:"actionId"`
		DraftValues map[string]any `json:"draftValues"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, 400, map[string]string{"code": "invalid_json", "error": "invalid_json"})
		return
	}
	switch req.ActionID {
	case "validate_sync":
		ep, _ := req.DraftValues["syncEndpoint"].(string)
		ep = strings.TrimSpace(ep)
		if ep != "" && !strings.HasPrefix(ep, "https://") {
			writeJSON(w, 200, map[string]any{
				"ok":          false,
				"message":     pickLocale(zh, "同步地址格式无效", "Invalid sync URL"),
				"fieldErrors": map[string]string{"syncEndpoint": pickLocale(zh, "必须以 https:// 开头", "Must start with https://")},
			})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": pickLocale(zh, "同步地址格式有效", "Sync endpoint format valid")})
	case "clear_bookmarks":
		if h.adminOnly {
			writeJSON(w, 200, map[string]any{
				"ok":      false,
				"message": pickLocale(zh, "当前为离线设置模式，未连接正在播放的 mpv 窗口；请启动 mpv 后再清空当前视频书签。", "Offline settings mode is not connected to a running mpv window; launch mpv to clear bookmarks for the active video."),
			})
			return
		}
		h.app.mu.Lock()
		delete(h.app.byFile, h.app.currentFileKeyLocked())
		h.app.persistLocked()
		h.app.revision++
		h.app.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "message": pickLocale(zh, "已清空当前文件书签", "Cleared bookmarks for current file"), "refreshSchema": true})
	default:
		writeJSON(w, 400, map[string]string{"code": "unknown_action", "error": "unknown_action"})
	}
}
