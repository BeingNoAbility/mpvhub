package rpc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
)

func buildCompanionTabs(zh bool) []map[string]any {
	return []map[string]any{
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
	}
}

func (s *RPCServer) handleCompanionManifest(w http.ResponseWriter, r *http.Request) {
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
		"tabs": buildCompanionTabs(zh),
	})
}

func (s *RPCServer) handleCompanionState(w http.ResponseWriter, r *http.Request) {
	snap, err := s.engine.SnapshotLiveState(r.Context())
	if err != nil {
		writeRPCError(w, http.StatusServiceUnavailable, "engine_unavailable", err.Error())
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
	var act app.ExtensionActionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&act); err != nil {
		writeRPCError(w, http.StatusBadRequest, "invalid_json", "invalid_json")
		return
	}
	act.Locale = r.Header.Get("X-Mpvhub-Locale")
	revBefore := s.currentRevision()
	snap, msg, err := s.engine.ExecuteExtensionAction(r.Context(), act)
	if err != nil {
		writeRPCError(w, http.StatusBadRequest, "action_failed", err.Error())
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

func convertStyledRichTextNode(n bangumi.RichTextNode) []map[string]any {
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
		if px, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			style = "size"
			val = strconv.Itoa(max(10, min(32, px)))
		}
	}
	children := convertRichTextNodes(n.Children)
	if style == "" {
		return children
	}
	nodeMap := map[string]any{
		"kind":     "styled",
		"style":    style,
		"children": children,
	}
	if val != "" && (style == "color" || style == "size") {
		nodeMap["value"] = val
	}
	return []map[string]any{nodeMap}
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
			out = append(out, convertStyledRichTextNode(n)...)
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
	zh := isZhReq(r)
	sortMode := r.URL.Query().Get("sort")
	refresh := r.URL.Query().Get("refresh") == "1"
	snap, err := s.engine.GetCommentsOrTriggerLazyLoad(r.Context(), sortMode, refresh)
	if err != nil {
		writeRPCError(w, http.StatusServiceUnavailable, "engine_unavailable", err.Error())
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
	zh := isZhReq(r)
	cursor := r.URL.Query().Get("cursor")
	snap, err := s.engine.GetReviewsPage(r.Context(), cursor)
	if err != nil {
		writeRPCError(w, http.StatusServiceUnavailable, "engine_unavailable", err.Error())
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
	rawID := strings.TrimSpace(r.URL.Query().Get("id"))
	blogID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || blogID <= 0 {
		writeRPCError(w, http.StatusBadRequest, "invalid_id", "invalid_item_id")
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

func writeDandanUnavailableEmpty(w http.ResponseWriter, friendly string, zh bool) {
	writeRPCJSON(w, http.StatusOK, map[string]any{
		"status": "empty",
		"emptyState": map[string]any{
			"kind":    "empty",
			"title":   pickLoc(zh, "需要配置弹幕源", "Danmaku Source Unavailable"),
			"message": friendly,
		},
		"items": []any{},
	})
}

func (s *RPCServer) handleBrowseEpisodes(w http.ResponseWriter, r *http.Request, parentID string, zh bool) {
	animeID, err := strconv.ParseInt(parentID, 10, 64)
	if err != nil || animeID <= 0 {
		writeRPCError(w, http.StatusBadRequest, "invalid_parent_id", "invalid_parent_id")
		return
	}
	title, eps, err := s.engine.ListMatchEpisodes(r.Context(), animeID)
	if err != nil {
		if friendly, ok := dandan.FormatUserError(err, zh); ok {
			writeDandanUnavailableEmpty(w, friendly, zh)
			return
		}
		writeRPCError(w, http.StatusBadGateway, "upstream_error", err.Error())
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
}

func (s *RPCServer) handleBrowse(w http.ResponseWriter, r *http.Request) {
	zh := isZhReq(r)
	target := strings.TrimSpace(r.URL.Query().Get("target"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	parentID := strings.TrimSpace(r.URL.Query().Get("parentId"))

	if target == "danmaku" && parentID != "" {
		s.handleBrowseEpisodes(w, r, parentID, zh)
		return
	}

	items, err := s.engine.SearchMatch(r.Context(), target, q)
	if err != nil {
		if friendly, ok := dandan.FormatUserError(err, zh); ok {
			writeDandanUnavailableEmpty(w, friendly, zh)
			return
		}
		writeRPCError(w, http.StatusBadGateway, "search_failed", err.Error())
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

type selectWireRequest struct {
	Target      string `json:"target"`
	ID          string `json:"id"`
	ParentID    string `json:"parentId,omitempty"`
	ParentTitle string `json:"parentTitle,omitempty"`
	Title       string `json:"title,omitempty"`
	Badge       string `json:"badge,omitempty"`
}

func parseSelectMatchRequest(wire selectWireRequest) (app.MatchSelectRequest, string) {
	itemID, err := strconv.ParseInt(strings.TrimSpace(wire.ID), 10, 64)
	if err != nil || itemID <= 0 {
		return app.MatchSelectRequest{}, "invalid_id"
	}
	var parentID int64
	if strings.TrimSpace(wire.ParentID) != "" {
		parsedParent, perr := strconv.ParseInt(strings.TrimSpace(wire.ParentID), 10, 64)
		if perr != nil || parsedParent <= 0 {
			return app.MatchSelectRequest{}, "invalid_parent_id"
		}
		parentID = parsedParent
	}
	req := app.MatchSelectRequest{Target: wire.Target}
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
	return req, ""
}

func (s *RPCServer) handleSelect(w http.ResponseWriter, r *http.Request) {
	zh := isZhReq(r)
	var wire selectWireRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&wire); err != nil {
		writeRPCError(w, http.StatusBadRequest, "invalid_json", "invalid_json")
		return
	}
	req, errCode := parseSelectMatchRequest(wire)
	if errCode != "" {
		writeRPCError(w, http.StatusBadRequest, errCode, errCode)
		return
	}
	revBefore := s.currentRevision()
	snap, err := s.engine.SelectMatch(r.Context(), req)
	if err != nil {
		if err.Error() == "episode_pick_required" {
			writeRPCError(w, http.StatusConflict, "episode_pick_required", "episode_pick_required")
			return
		}
		writeRPCError(w, http.StatusBadGateway, "select_failed", err.Error())
		return
	}
	msg := pickLoc(zh, "已完成切换", "Selection applied")
	var inv []string
	switch wire.Target {
	case "bangumi":
		msg = fmt.Sprintf(pickLoc(zh, "已绑定 Bangumi 条目：%s", "Linked Bangumi: %s"), wire.Title)
		inv = []string{"comments", "reviews"}
	case "danmaku":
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
