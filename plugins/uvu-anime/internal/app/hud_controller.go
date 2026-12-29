package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
)

func (e *Engine) handleUserCmd(ctx context.Context, raw json.RawMessage) {
	var rawStr string
	if json.Unmarshal(raw, &rawStr) != nil || strings.TrimSpace(rawStr) == "" {
		return
	}
	var payload struct {
		Seq int64  `json:"seq"`
		Cmd string `json:"cmd"`
		Arg string `json:"arg"`
	}
	if json.Unmarshal([]byte(rawStr), &payload) == nil && payload.Cmd != "" {
		if payload.Seq > 0 && payload.Seq <= e.lastCmdSeq {
			return
		}
		if payload.Seq > 0 {
			e.lastCmdSeq = payload.Seq
		}
		e.dispatchCommand(ctx, payload.Cmd, payload.Arg)
		return
	}
	e.dispatchCommand(ctx, strings.TrimSpace(rawStr), "")
}

func formatBangumiUserError(err error, zh bool) string {
	if err == nil {
		return ""
	}
	var rl *bangumi.RateLimitError
	if errors.As(err, &rl) {
		if rl.RemainingSec > 0 {
			return fmt.Sprintf(pickLocaleText(zh,
				"Bangumi 请求过于频繁，请约 %d 秒后重试",
				"Bangumi rate-limited; retry in ~%ds"), rl.RemainingSec)
		}
		return pickLocaleText(zh, "Bangumi 请求过于频繁，请稍后重试", "Bangumi rate-limited; retry shortly")
	}
	return formatNetworkErrorText(err, false, zh)
}

func (e *Engine) applyOffsetDelta(ctx context.Context, delta float64) {
	e.sessionOffsetSec = config.ClampOffsetSec(e.sessionOffsetSec + delta)
	e.showToast(ctx, fmt.Sprintf(pickLocaleText(e.isZh(), "弹幕时间偏移: %+.1fs", "Danmaku offset: %+.1fs"), e.sessionOffsetSec))
	e.notifyObserver("anime.state")
	e.notifyObserver("anime.schema")
	if e.renderMode == RenderModeOSDPos {
		e.renderDanmakuOSDFrame(ctx)
		return
	}
	if len(e.entries) > 0 && (e.renderMode == RenderModeSubAdd || e.renderMode == RenderModeSecondarySub) {
		e.assDirty = true
		e.offsetRebuildAt = time.Now().Add(offsetDebounceWindow)
	}
}

func (e *Engine) handleCloseOrBackHUD(ctx context.Context, closeOnRoot bool) {
	if e.hudMode == osd.HUDComments && e.commentsState.SelectedThread != nil {
		e.commentsState.SelectedThread = nil
		e.commentsState.ThreadDetailScroll = 0
		e.renderHUD(ctx)
		return
	}
	if e.hudMode == osd.HUDComments && e.commentsState.SelectedReview != nil {
		e.commentsState.SelectedReview = nil
		e.commentsState.DetailScroll = 0
		e.renderHUD(ctx)
		return
	}
	if e.hudMode == osd.HUDManualMatch && e.searchState.PickingEpisodes {
		e.manualBackToAnimeList(ctx)
		return
	}
	if closeOnRoot {
		e.closeHUD(ctx)
	}
}

func (e *Engine) handleDigitHUDCommand(ctx context.Context, cmd string) {
	idx, _ := strconv.Atoi(strings.TrimPrefix(cmd, "digit_"))
	if e.hudMode == osd.HUDManualMatch && idx >= 1 && idx <= len(e.searchState.Candidates) {
		e.searchState.SelectedIdx = idx - 1
		e.confirmManualSelection(ctx)
		return
	}
	if e.hudMode == osd.HUDComments {
		switch idx {
		case 1:
			e.commentsState.Tab = osd.TabEpisodeComments
			e.commentsState.SelectedReview = nil
			e.commentsState.SelectedThread = nil
			e.commentsState.SelectedIdx = 0
			e.renderHUD(ctx)
		case 2:
			e.switchCommentsToReviews(ctx)
		}
	}
}

func (e *Engine) dispatchCommand(ctx context.Context, cmd, arg string) {
	switch cmd {
	case "toggle_danmaku":
		e.cfg.DanmakuEnabled = !e.cfg.DanmakuEnabled
		e.refreshRenderMode(ctx)
		if e.cfg.DanmakuEnabled {
			e.showToast(ctx, pickLocaleText(e.isZh(), "弹幕已开启", "Danmaku enabled"))
		} else {
			e.showToast(ctx, pickLocaleText(e.isZh(), "弹幕已关闭", "Danmaku disabled"))
		}
		e.notifyObserver("anime.state")
		e.notifyObserver("anime.schema")
	case "offset_minus":
		e.applyOffsetDelta(ctx, -0.5)
	case "offset_plus":
		e.applyOffsetDelta(ctx, 0.5)
	case "toggle_comments":
		if e.hudMode == osd.HUDComments {
			e.closeHUD(ctx)
		} else {
			e.openCommentsHUD(ctx)
		}
	case "toggle_manual":
		if e.hudMode == osd.HUDManualMatch {
			e.closeHUD(ctx)
		} else {
			// If invoked from Comments HUD while Bangumi is unmatched or conflicted,
			// jump directly to Bangumi target so the user doesn't have to press Tab!
			if e.hudMode == osd.HUDComments && (e.commentsState.SubjectID == nil || e.commentsState.Conflict) {
				e.searchState.Target = osd.SearchTargetBangumi
			}
			e.openManualHUD(ctx)
		}
	case "manual_bangumi":
		if e.hudMode == osd.HUDComments {
			e.searchState.Target = osd.SearchTargetBangumi
			e.openManualHUD(ctx)
		}
	case "close_hud", "esc":
		e.handleCloseOrBackHUD(ctx, true)
	case "bs":
		e.handleCloseOrBackHUD(ctx, false)
	case "up", "down", "left", "right", "pgup", "pgdwn", "enter", "tab", "spoiler", "sort", "open_browser", "refresh", "prompt":
		e.routeHUDAction(ctx, cmd, arg)
	case "digit_1", "digit_2", "digit_3", "digit_4", "digit_5", "digit_6", "digit_7", "digit_8":
		e.handleDigitHUDCommand(ctx, cmd)
	}
	e.syncDebugState(ctx, true)
}

func (e *Engine) setHudMode(ctx context.Context, mode osd.HUDMode) {
	prev := e.hudMode
	e.hudMode = mode
	if string(mode) != e.lastHudModeStr {
		e.lastHudModeStr = string(mode)
		_ = e.ipc.SetProperty(ctx, "user-data/uvu-hud-mode", string(mode))
	}
	if prev == osd.HUDComments && mode != osd.HUDComments && e.pausedByCommentsHUD {
		e.pausedByCommentsHUD = false
		_ = e.ipc.SetProperty(ctx, "pause", false)
	}
}

func (e *Engine) closeHUD(ctx context.Context) {
	e.setHudMode(ctx, osd.HUDNone)
	_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDHud)
}

func (e *Engine) renderHUD(ctx context.Context) {
	resX, resY := osd.HUDCanvasForOSD(e.osdW, e.osdH)
	switch e.hudMode {
	case osd.HUDComments:
		e.commentsState.FontName = e.cfg.HUDFontName
		e.commentsState.Locale = e.locale
		r := osd.RenderCommentsHUDWithCanvas(e.commentsState, resX, resY)
		_ = e.ipc.ShowOSDOverlay(ctx, osd.OverlayIDHud, r.Data, r.ResX, r.ResY)
	case osd.HUDManualMatch:
		e.searchState.FontName = e.cfg.HUDFontName
		e.searchState.Locale = e.locale
		r := osd.RenderManualSearchHUDWithCanvas(e.searchState, resX, resY)
		_ = e.ipc.ShowOSDOverlay(ctx, osd.OverlayIDHud, r.Data, r.ResX, r.ResY)
	default:
		_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDHud)
	}
}

func (e *Engine) openCommentsHUD(ctx context.Context) {
	if e.cfg.CommentsAutoPause && !e.paused && e.hudMode != osd.HUDComments {
		if err := e.ipc.SetProperty(ctx, "pause", true); err == nil {
			e.pausedByCommentsHUD = true
		}
	}
	e.setHudMode(ctx, osd.HUDComments)
	e.renderHUD(ctx)
	if e.commentsState.SubjectID == nil && !e.commentsState.Loading && strings.TrimSpace(e.currentPath) != "" {
		e.reloadCommentsAttribution(ctx)
	} else if e.commentsState.Tab == osd.TabSubjectReviews && len(e.commentsState.Reviews) == 0 {
		e.loadReviewsAsync(ctx)
	}
}

func (e *Engine) switchCommentsToReviews(ctx context.Context) {
	e.commentsState.Tab = osd.TabSubjectReviews
	e.commentsState.SelectedThread = nil
	e.commentsState.SelectedReview = nil
	e.commentsState.SelectedIdx = 0
	if len(e.commentsState.Reviews) == 0 && e.commentsState.SubjectID != nil && *e.commentsState.SubjectID > 0 {
		e.loadReviewsAsync(ctx)
	}
	e.renderHUD(ctx)
}

func (e *Engine) openActiveBangumiInBrowser(ctx context.Context) {
	var targetURL string
	if e.commentsState.SelectedReview != nil && e.commentsState.SelectedReview.BlogID > 0 {
		targetURL = fmt.Sprintf("https://bgm.tv/blog/%d", e.commentsState.SelectedReview.BlogID)
	} else if e.commentsState.Tab == osd.TabEpisodeComments && e.commentsState.EpisodeID != nil && *e.commentsState.EpisodeID > 0 {
		targetURL = fmt.Sprintf("https://bgm.tv/ep/%d", *e.commentsState.EpisodeID)
	} else if e.commentsState.SubjectID != nil && *e.commentsState.SubjectID > 0 {
		targetURL = fmt.Sprintf("https://bgm.tv/subject/%d", *e.commentsState.SubjectID)
	}
	if targetURL == "" {
		e.showToast(ctx, pickLocaleText(e.isZh(), "当前尚未匹配 Bangumi 条目", "No Bangumi entry matched yet"))
		return
	}
	if err := osd.OpenExternalURL(targetURL); err != nil {
		e.showToast(ctx, pickLocaleText(e.isZh(), "打开浏览器失败: ", "Failed to open browser: ")+err.Error())
		return
	}
	e.showToast(ctx, pickLocaleText(e.isZh(), "已在浏览器打开: ", "Opened in browser: ")+targetURL)
}

func (e *Engine) scrollCommentsVertical(ctx context.Context, deltaDetail, deltaList, resX int) {
	if e.commentsState.SelectedThread != nil {
		next := e.commentsState.ThreadDetailScroll + deltaDetail
		if next < 0 {
			next = 0
		} else if deltaDetail > 0 {
			maxScroll := osd.MaxThreadDetailScrollForCanvas(e.commentsState, resX)
			if next > maxScroll {
				next = maxScroll
			}
		}
		e.commentsState.ThreadDetailScroll = next
		return
	}
	if e.commentsState.SelectedReview != nil {
		next := e.commentsState.DetailScroll + deltaDetail
		if next < 0 {
			next = 0
		} else if deltaDetail > 0 {
			maxScroll := osd.MaxReviewDetailScrollForCanvas(e.commentsState, resX)
			if next > maxScroll {
				next = maxScroll
			}
		}
		e.commentsState.DetailScroll = next
		return
	}
	if deltaList < 0 {
		e.commentsState.SelectedIdx = max(0, e.commentsState.SelectedIdx+deltaList)
		return
	}
	maxLen := len(e.commentsState.Threads)
	if e.commentsState.Tab == osd.TabSubjectReviews {
		maxLen = len(e.commentsState.Reviews)
	}
	if maxLen > 0 {
		e.commentsState.SelectedIdx = min(maxLen-1, e.commentsState.SelectedIdx+deltaList)
	}
	if e.commentsState.Tab == osd.TabSubjectReviews &&
		len(e.commentsState.Reviews) < e.commentsState.ReviewTotal &&
		e.commentsState.SelectedIdx+2 >= len(e.commentsState.Reviews) {
		e.loadReviewsPageAsync(ctx, true)
	}
}

func (e *Engine) loadReviewDetailAsync(ctx context.Context, blogID int64) {
	e.commentsState.Loading = true
	gen := e.fileGen
	zh := e.isZh()
	fctx := e.activeFileCtx(ctx)
	svc := e.svc()
	go func() {
		detail, err := svc.comments.GetReviewDetail(fctx, blogID)
		if fctx.Err() != nil {
			return
		}
		e.sendAsync(fctx, asyncMsg{
			gen: gen,
			fn: func() {
				e.commentsState.Loading = false
				if err != nil {
					msg := formatBangumiUserError(err, zh)
					e.commentsState.ErrorText = msg
					e.showToast(ctx, pickLocaleText(e.isZh(), "打开长评失败: ", "Failed to load review: ")+msg)
				} else {
					e.commentsState.ErrorText = ""
					e.commentsState.SelectedReview = detail
					e.commentsState.DetailScroll = 0
				}
				if e.hudMode == osd.HUDComments {
					e.renderHUD(ctx)
				}
			},
		})
	}()
}

func (e *Engine) handleCommentsEnterAction(ctx context.Context) {
	if e.commentsState.Tab == osd.TabEpisodeComments {
		if e.commentsState.SelectedThread != nil {
			e.commentsState.SelectedThread = nil
			e.commentsState.ThreadDetailScroll = 0
		} else if e.commentsState.SelectedIdx >= 0 && e.commentsState.SelectedIdx < len(e.commentsState.Threads) {
			thCopy := e.commentsState.Threads[e.commentsState.SelectedIdx]
			e.commentsState.SelectedThread = &thCopy
			e.commentsState.ThreadDetailScroll = 0
		}
		return
	}
	if e.commentsState.SelectedReview == nil && e.commentsState.SelectedIdx < len(e.commentsState.Reviews) {
		e.loadReviewDetailAsync(ctx, e.commentsState.Reviews[e.commentsState.SelectedIdx].BlogID)
	}
}

func (e *Engine) routeCommentsHUDAction(ctx context.Context, cmd string, resX int) {
	switch cmd {
	case "up":
		e.scrollCommentsVertical(ctx, -1, -1, resX)
	case "down":
		e.scrollCommentsVertical(ctx, 1, 1, resX)
	case "pgup":
		e.scrollCommentsVertical(ctx, -12, -6, resX)
	case "pgdwn":
		e.scrollCommentsVertical(ctx, 12, 6, resX)
	case "left":
		if e.commentsState.SelectedThread != nil {
			e.commentsState.SelectedThread = nil
			e.commentsState.ThreadDetailScroll = 0
		} else if e.commentsState.SelectedReview != nil {
			e.commentsState.SelectedReview = nil
			e.commentsState.DetailScroll = 0
		} else if e.commentsState.Tab == osd.TabSubjectReviews {
			e.commentsState.Tab = osd.TabEpisodeComments
			e.commentsState.SelectedIdx = 0
		}
	case "right":
		if e.commentsState.Tab == osd.TabEpisodeComments && e.commentsState.SelectedThread == nil {
			e.switchCommentsToReviews(ctx)
			return
		}
	case "tab":
		if e.commentsState.Tab == osd.TabEpisodeComments {
			e.switchCommentsToReviews(ctx)
			return
		}
		e.commentsState.SelectedReview = nil
		e.commentsState.DetailScroll = 0
		e.commentsState.Tab = osd.TabEpisodeComments
		e.commentsState.SelectedIdx = 0
	case "enter":
		e.handleCommentsEnterAction(ctx)
	case "spoiler":
		e.commentsState.SpoilerRevealed = !e.commentsState.SpoilerRevealed
	case "sort":
		if e.commentsState.Tab == osd.TabEpisodeComments && e.commentsState.SelectedThread == nil {
			e.commentsState.SortMode = e.commentsState.SortMode.Next()
			e.applySortedThreads()
			e.commentsState.SelectedIdx = 0
			zh := e.isZh()
			e.showToast(ctx, pickLocaleText(zh, "评论排序: ", "Comment sort: ")+e.commentsState.SortMode.LabelForLocale(zh))
		}
	case "open_browser":
		e.openActiveBangumiInBrowser(ctx)
		return
	case "refresh":
		e.reloadCommentsAttribution(ctx)
		return
	}
	e.renderHUD(ctx)
}

func (e *Engine) routeManualHUDAction(ctx context.Context, cmd, arg string) {
	switch cmd {
	case "up":
		if e.searchState.SelectedIdx > 0 {
			e.searchState.SelectedIdx--
		} else if e.searchState.Page > 0 {
			e.searchState.Page--
			e.syncManualSearchPage()
			if len(e.searchState.Candidates) > 0 {
				e.searchState.SelectedIdx = len(e.searchState.Candidates) - 1
			}
		}
	case "down":
		if e.searchState.SelectedIdx+1 < len(e.searchState.Candidates) {
			e.searchState.SelectedIdx++
		} else if e.searchState.Page+1 < e.manualTotalPages() {
			e.searchState.Page++
			e.searchState.SelectedIdx = 0
			e.syncManualSearchPage()
		}
	case "left", "pgup":
		if e.searchState.Page > 0 {
			e.searchState.Page--
			e.searchState.SelectedIdx = 0
			e.syncManualSearchPage()
		}
	case "right", "pgdwn":
		if e.searchState.Page+1 < e.manualTotalPages() {
			e.searchState.Page++
			e.searchState.SelectedIdx = 0
			e.syncManualSearchPage()
		}
	case "tab":
		if !e.searchState.PickingEpisodes {
			e.toggleSearchTarget(ctx)
			return
		}
	case "enter":
		e.confirmManualSelection(ctx)
		return
	case "refresh":
		if !e.searchState.PickingEpisodes {
			e.runManualSearch(ctx)
			return
		}
	case "prompt":
		if strings.TrimSpace(arg) != "" {
			e.searchState.Keyword = strings.TrimSpace(arg)
			e.syncSearchKeywordProp(ctx)
			e.runManualSearch(ctx)
			return
		}
		e.launchCustomPrompt(ctx)
		return
	}
	e.renderHUD(ctx)
}

func (e *Engine) routeHUDAction(ctx context.Context, cmd, arg string) {
	resX, _ := osd.HUDCanvasForOSD(e.osdW, e.osdH)
	switch e.hudMode {
	case osd.HUDComments:
		e.routeCommentsHUDAction(ctx, cmd, resX)
	case osd.HUDManualMatch:
		e.routeManualHUDAction(ctx, cmd, arg)
	}
}

func (e *Engine) toggleSearchTarget(ctx context.Context) {
	if e.searchState.Target == osd.SearchTargetDanmaku {
		e.searchState.Target = osd.SearchTargetBangumi
	} else {
		e.searchState.Target = osd.SearchTargetDanmaku
	}
	e.runManualSearch(ctx)
}

func (e *Engine) launchCustomPrompt(ctx context.Context) {
	if e.searchState.PromptActive {
		return
	}
	e.searchState.PromptActive = true
	gen := e.fileGen
	initial := e.searchState.Keyword
	cmdOverride := e.cfg.CustomPromptCommand
	zh := e.isZh()
	fctx := e.activeFileCtx(ctx)
	go func() {
		kw, err := osd.PromptCustomKeywordLocalized(fctx, initial, cmdOverride, zh)
		if fctx.Err() != nil {
			return
		}
		e.sendAsync(fctx, asyncMsg{
			gen: gen,
			fn: func() {
				e.searchState.PromptActive = false
				if err != nil {
					e.showToast(ctx, pickLocaleText(e.isZh(), "关键词输入框已取消或不可用", "Keyword prompt cancelled or unavailable"))
					return
				}
				if kw != "" {
					e.searchState.Keyword = kw
					e.runManualSearch(ctx)
				}
			},
		})
	}()
}

func (e *Engine) activeManualBacking() []osd.SearchCandidate {
	if e.searchState.PickingEpisodes {
		return e.searchState.AllEpisodes
	}
	return e.searchState.AllCandidates
}

func (e *Engine) manualTotalPages() int {
	n := len(e.activeManualBacking())
	if n == 0 {
		return 1
	}
	return (n + osd.ManualCandidatesPerPage - 1) / osd.ManualCandidatesPerPage
}

func (e *Engine) manualBackToAnimeList(ctx context.Context) {
	e.searchState.PickingEpisodes = false
	e.searchState.Page = e.searchState.SavedAnimePage
	e.searchState.SelectedIdx = e.searchState.SavedAnimeIdx
	e.syncManualSearchPage()
	e.renderHUD(ctx)
}

func (e *Engine) syncSearchKeywordProp(ctx context.Context) {
	_ = e.ipc.SetProperty(ctx, "user-data/uvu-search-kw", e.searchState.Keyword)
}

func (e *Engine) openManualHUD(ctx context.Context) {
	e.setHudMode(ctx, osd.HUDManualMatch)
	if strings.TrimSpace(e.searchState.Keyword) == "" {
		mctx := buildMediaPipelineContextFast(e.currentPath, e.mediaTitle)
		if len(mctx.signals.QueryCandidates) > 0 {
			e.searchState.Keyword = mctx.signals.QueryCandidates[0]
		} else {
			e.searchState.Keyword = extract.CleanSearchKeyword(mctx.fileName)
		}
	}
	e.syncSearchKeywordProp(ctx)
	e.searchState.PickingEpisodes = false
	e.searchState.Page = 0
	e.searchState.SelectedIdx = 0
	e.renderHUD(ctx)
	e.runManualSearch(ctx)
}

func (e *Engine) resetCommentsStateForAutoClearLocked() {
	e.commentsState.SubjectID = nil
	e.commentsState.SubjectTitle = ""
	e.commentsState.EpisodeID = nil
	e.commentsState.EpisodeTitle = ""
	e.commentsState.EpisodeSort = nil
	e.commentsState.Conflict = false
	e.commentsState.ErrorText = ""
	e.rawThreads = nil
	e.commentsState.Threads = nil
	e.commentsState.SelectedThread = nil
	e.commentsState.Reviews = nil
	e.commentsState.ReviewTotal = 0
}
