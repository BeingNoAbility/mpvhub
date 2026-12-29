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
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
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
		if e.hudMode == osd.HUDComments && e.commentsState.SelectedThread != nil {
			e.commentsState.SelectedThread = nil
			e.commentsState.ThreadDetailScroll = 0
			e.renderHUD(ctx)
			break
		}
		if e.hudMode == osd.HUDComments && e.commentsState.SelectedReview != nil {
			e.commentsState.SelectedReview = nil
			e.commentsState.DetailScroll = 0
			e.renderHUD(ctx)
			break
		}
		if e.hudMode == osd.HUDManualMatch && e.searchState.PickingEpisodes {
			e.manualBackToAnimeList(ctx)
			break
		}
		e.closeHUD(ctx)
	case "bs":
		if e.hudMode == osd.HUDComments && e.commentsState.SelectedThread != nil {
			e.commentsState.SelectedThread = nil
			e.commentsState.ThreadDetailScroll = 0
			e.renderHUD(ctx)
			break
		}
		if e.hudMode == osd.HUDComments && e.commentsState.SelectedReview != nil {
			e.commentsState.SelectedReview = nil
			e.commentsState.DetailScroll = 0
			e.renderHUD(ctx)
			break
		}
		if e.hudMode == osd.HUDManualMatch && e.searchState.PickingEpisodes {
			e.manualBackToAnimeList(ctx)
			break
		}
	case "up", "down", "left", "right", "pgup", "pgdwn", "enter", "tab", "spoiler", "sort", "open_browser", "refresh", "prompt":
		e.routeHUDAction(ctx, cmd, arg)
	case "digit_1", "digit_2", "digit_3", "digit_4", "digit_5", "digit_6", "digit_7", "digit_8":
		idx, _ := strconv.Atoi(strings.TrimPrefix(cmd, "digit_"))
		if e.hudMode == osd.HUDManualMatch && idx >= 1 && idx <= len(e.searchState.Candidates) {
			e.searchState.SelectedIdx = idx - 1
			e.confirmManualSelection(ctx)
		} else if e.hudMode == osd.HUDComments {
			if idx == 1 {
				e.commentsState.Tab = osd.TabEpisodeComments
				e.commentsState.SelectedReview = nil
				e.commentsState.SelectedThread = nil
				e.commentsState.SelectedIdx = 0
				e.renderHUD(ctx)
			} else if idx == 2 {
				e.switchCommentsToReviews(ctx)
			}
		}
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

func (e *Engine) syncManualSearchPage() {
	backing := e.activeManualBacking()
	totalPages := e.manualTotalPages()
	if e.searchState.Page < 0 {
		e.searchState.Page = 0
	}
	if e.searchState.Page >= totalPages {
		e.searchState.Page = totalPages - 1
	}
	start := e.searchState.Page * osd.ManualCandidatesPerPage
	if start > len(backing) {
		start = len(backing)
	}
	end := start + osd.ManualCandidatesPerPage
	if end > len(backing) {
		end = len(backing)
	}
	e.searchState.Candidates = backing[start:end]
	if len(e.searchState.Candidates) == 0 {
		e.searchState.SelectedIdx = 0
	} else if e.searchState.SelectedIdx < 0 {
		e.searchState.SelectedIdx = 0
	} else if e.searchState.SelectedIdx >= len(e.searchState.Candidates) {
		e.searchState.SelectedIdx = len(e.searchState.Candidates) - 1
	}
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

func (e *Engine) runManualSearch(ctx context.Context) {
	kw := strings.TrimSpace(e.searchState.Keyword)
	if kw == "" {
		return
	}
	e.syncSearchKeywordProp(ctx)
	e.searchState.Loading = true
	e.searchState.ErrorText = ""
	e.searchState.PickingEpisodes = false
	e.searchState.AllEpisodes = nil
	e.searchState.Page = 0
	e.searchState.SelectedIdx = 0
	e.renderHUD(ctx)

	gen := e.fileGen
	e.searchEpoch++
	epoch := e.searchEpoch
	target := e.searchState.Target
	zh := e.isZh()
	fctx := e.activeFileCtx(ctx)
	svc := e.svc()
	go func() {
		var cands []osd.SearchCandidate
		var serr string
		if target == osd.SearchTargetBangumi {
			var res []bangumi.Candidate
			var err error
			if sid, parseErr := strconv.ParseInt(kw, 10, 64); parseErr == nil && sid > 0 {
				var subj *bangumi.Candidate
				subj, err = svc.catalog.GetSubject(fctx, sid)
				if err == nil && subj != nil {
					res = []bangumi.Candidate{*subj}
				}
			} else if extCat, ok := svc.catalog.(bangumi.ExtendedCatalog); ok {
				res, err = extCat.SearchWithTypes(fctx, kw, 20, []int{2, 6})
			} else {
				res, err = svc.catalog.Search(fctx, kw, 20)
			}
			if err != nil {
				serr = formatBangumiUserError(err, zh)
			} else {
				for _, r := range res {
					sub := fmt.Sprintf("bgm#%d", r.SubjectID)
					if r.Date != nil {
						sub += " · " + *r.Date
					}
					cands = append(cands, osd.SearchCandidate{ID: r.SubjectID, Title: r.Title, Subtitle: sub})
				}
			}
		} else {
			res, err := svc.dandan.SearchAnime(fctx, kw)
			if err != nil {
				if friendly, ok := dandan.FormatUserError(err, zh); ok {
					serr = friendly
				} else {
					serr = formatNetworkErrorText(err, false, zh)
				}
			} else {
				for _, a := range res {
					cands = append(cands, osd.SearchCandidate{ID: a.AnimeID, Title: a.AnimeTitle, Subtitle: a.Type})
				}
			}
		}
		if fctx.Err() != nil {
			return
		}
		e.sendAsync(fctx, asyncMsg{
			gen: gen,
			fn: func() {
				if e.searchEpoch != epoch {
					return
				}
				e.searchState.Loading = false
				e.searchState.ErrorText = serr
				e.searchState.AllCandidates = cands
				e.searchState.Page = 0
				e.searchState.SelectedIdx = 0
				e.syncManualSearchPage()
				if e.hudMode == osd.HUDManualMatch {
					e.renderHUD(ctx)
				}
			},
		})
	}()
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

func (e *Engine) routeHUDAction(ctx context.Context, cmd, arg string) {
	resX, _ := osd.HUDCanvasForOSD(e.osdW, e.osdH)
	switch e.hudMode {
	case osd.HUDComments:
		switch cmd {
		case "up":
			if e.commentsState.SelectedThread != nil {
				if e.commentsState.ThreadDetailScroll > 0 {
					e.commentsState.ThreadDetailScroll--
				}
			} else if e.commentsState.SelectedReview != nil {
				if e.commentsState.DetailScroll > 0 {
					e.commentsState.DetailScroll--
				}
			} else if e.commentsState.SelectedIdx > 0 {
				e.commentsState.SelectedIdx--
			}
		case "down":
			if e.commentsState.SelectedThread != nil {
				maxScroll := osd.MaxThreadDetailScrollForCanvas(e.commentsState, resX)
				if e.commentsState.ThreadDetailScroll < maxScroll {
					e.commentsState.ThreadDetailScroll++
				}
			} else if e.commentsState.SelectedReview != nil {
				maxScroll := osd.MaxReviewDetailScrollForCanvas(e.commentsState, resX)
				if e.commentsState.DetailScroll < maxScroll {
					e.commentsState.DetailScroll++
				}
			} else {
				maxLen := len(e.commentsState.Threads)
				if e.commentsState.Tab == osd.TabSubjectReviews {
					maxLen = len(e.commentsState.Reviews)
				}
				if e.commentsState.SelectedIdx+1 < maxLen {
					e.commentsState.SelectedIdx++
				}
				if e.commentsState.Tab == osd.TabSubjectReviews &&
					len(e.commentsState.Reviews) < e.commentsState.ReviewTotal &&
					e.commentsState.SelectedIdx+2 >= len(e.commentsState.Reviews) {
					e.loadReviewsPageAsync(ctx, true)
				}
			}
		case "pgup":
			if e.commentsState.SelectedThread != nil {
				e.commentsState.ThreadDetailScroll -= 12
				if e.commentsState.ThreadDetailScroll < 0 {
					e.commentsState.ThreadDetailScroll = 0
				}
			} else if e.commentsState.SelectedReview != nil {
				e.commentsState.DetailScroll -= 12
				if e.commentsState.DetailScroll < 0 {
					e.commentsState.DetailScroll = 0
				}
			} else {
				e.commentsState.SelectedIdx -= 6
				if e.commentsState.SelectedIdx < 0 {
					e.commentsState.SelectedIdx = 0
				}
			}
		case "pgdwn":
			if e.commentsState.SelectedThread != nil {
				maxScroll := osd.MaxThreadDetailScrollForCanvas(e.commentsState, resX)
				e.commentsState.ThreadDetailScroll += 12
				if e.commentsState.ThreadDetailScroll > maxScroll {
					e.commentsState.ThreadDetailScroll = maxScroll
				}
			} else if e.commentsState.SelectedReview != nil {
				maxScroll := osd.MaxReviewDetailScrollForCanvas(e.commentsState, resX)
				e.commentsState.DetailScroll += 12
				if e.commentsState.DetailScroll > maxScroll {
					e.commentsState.DetailScroll = maxScroll
				}
			} else {
				maxLen := len(e.commentsState.Threads)
				if e.commentsState.Tab == osd.TabSubjectReviews {
					maxLen = len(e.commentsState.Reviews)
				}
				if maxLen > 0 {
					e.commentsState.SelectedIdx += 6
					if e.commentsState.SelectedIdx >= maxLen {
						e.commentsState.SelectedIdx = maxLen - 1
					}
				}
				if e.commentsState.Tab == osd.TabSubjectReviews &&
					len(e.commentsState.Reviews) < e.commentsState.ReviewTotal &&
					e.commentsState.SelectedIdx+2 >= len(e.commentsState.Reviews) {
					e.loadReviewsPageAsync(ctx, true)
				}
			}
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
			} else {
				e.commentsState.SelectedReview = nil
				e.commentsState.DetailScroll = 0
				e.commentsState.Tab = osd.TabEpisodeComments
				e.commentsState.SelectedIdx = 0
			}
		case "enter":
			if e.commentsState.Tab == osd.TabEpisodeComments {
				if e.commentsState.SelectedThread != nil {
					e.commentsState.SelectedThread = nil
					e.commentsState.ThreadDetailScroll = 0
				} else if e.commentsState.SelectedIdx >= 0 && e.commentsState.SelectedIdx < len(e.commentsState.Threads) {
					thCopy := e.commentsState.Threads[e.commentsState.SelectedIdx]
					e.commentsState.SelectedThread = &thCopy
					e.commentsState.ThreadDetailScroll = 0
				}
			} else if e.commentsState.SelectedReview == nil && e.commentsState.SelectedIdx < len(e.commentsState.Reviews) {
				blogID := e.commentsState.Reviews[e.commentsState.SelectedIdx].BlogID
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

	case osd.HUDManualMatch:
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

type manualDanmakuBindResult struct {
	entries            []dandan.CommentEntry
	episodeID          int64
	animeID            int64
	animeTitle         string
	episodeTitle       string
	linkedURL          string
	autoBangumiCleared bool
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

// bindManualDanmakuEpisode is the shared manual danmaku binding pipeline used by both
// OSD manual selection and Companion SelectMatch: fetches comments, persists per-episode
// and folder-level danmaku bindings, resolves BangumiURL metadata, and clears stale auto Bangumi attribution.
func (e *Engine) bindManualDanmakuEpisode(
	ctx context.Context,
	svc *serviceBundle,
	ck string,
	mctx mediaPipelineContext,
	animeID int64,
	animeTitle string,
	epID int64,
	epNum string,
	epTitle string,
	knownBangumiURL string,
) (manualDanmakuBindResult, error) {
	comments, err := svc.dandan.Comments(ctx, epID, true)
	if err != nil {
		return manualDanmakuBindResult{}, err
	}

	linkedURL := strings.TrimSpace(knownBangumiURL)
	cleanEpNum := strings.TrimPrefix(strings.TrimSpace(epNum), "#")
	if animeID > 0 && (linkedURL == "" || cleanEpNum == "" || strings.TrimSpace(animeTitle) == "") {
		if bgm, berr := svc.dandan.Bangumi(ctx, animeID); berr == nil && bgm != nil {
			if linkedURL == "" {
				linkedURL = strings.TrimSpace(bgm.BangumiURL)
			}
			if strings.TrimSpace(animeTitle) == "" {
				animeTitle = bgm.AnimeTitle
			}
			if cleanEpNum == "" {
				for _, candidateEp := range bgm.Episodes {
					if candidateEp.EpisodeID == epID {
						cleanEpNum = strings.TrimSpace(candidateEp.EpisodeNumber)
						if strings.TrimSpace(epTitle) == "" {
							epTitle = candidateEp.EpisodeTitle
						}
						break
					}
				}
			}
		}
	}

	autoBangumiCleared := false
	if svc.cache != nil {
		if ck != "" {
			svc.cache.SaveManualDanmaku(ck, bangumi.ManualDanmakuEntry{
				EpisodeID:    epID,
				AnimeID:      animeID,
				AnimeTitle:   animeTitle,
				EpisodeTitle: epTitle,
				MatchMethod:  "MANUAL",
				Manual:       true,
			})
		}
		pickedNum, _ := strconv.Atoi(cleanEpNum)
		localNum := 0
		if mctx.epHint != nil {
			localNum = *mctx.epHint
		}
		if bangumi.CanWriteFolderDanmakuBinding(mctx.folderCacheKey, &mctx.signals, pickedNum, localNum) {
			svc.cache.SaveFolderDanmaku(mctx.folderCacheKey, bangumi.FolderDanmakuBinding{
				AnimeID:         animeID,
				AnimeTitle:      animeTitle,
				EpisodeOffset:   localNum - pickedNum,
				MediaForm:       string(mctx.signals.MediaFormHint),
				SampleFileTitle: extract.ParseMediaIdentitySignals(mctx.signals.FileName, "", nil).SeriesRoot,
				Manual:          true,
			}, 0)
		}
		epAuto := svc.cache.ClearAttributionIfAuto(ck)
		folderAuto := svc.cache.ClearFolderConsensusIfAuto(mctx.folderCacheKey)
		autoBangumiCleared = epAuto && folderAuto
	}

	return manualDanmakuBindResult{
		entries:            comments,
		episodeID:          epID,
		animeID:            animeID,
		animeTitle:         animeTitle,
		episodeTitle:       epTitle,
		linkedURL:          linkedURL,
		autoBangumiCleared: autoBangumiCleared,
	}, nil
}

func (e *Engine) applyManualDanmakuBindLocked(runCtx context.Context, res manualDanmakuBindResult, safeMediaPath, ck string) {
	if e.cacheKey == safeMediaPath && ck != "" {
		e.cacheKey = ck
	}
	e.entries = res.entries
	e.prepared = nil
	e.assDirty = true
	e.officialShiftSec = 0
	e.sessionOffsetSec = config.ClampOffsetSec(e.cfg.DanmakuOffsetSec)
	e.matchTitle = strings.TrimSpace(res.animeTitle + " - " + res.episodeTitle)
	e.matchMethod = "MANUAL"
	e.dandanAnimeTitle = res.animeTitle
	e.dandanAnimeID = res.animeID
	e.dandanEpisodeID = res.episodeID
	if res.linkedURL != "" {
		e.dandanBangumiURL = res.linkedURL
	}
	if res.autoBangumiCleared {
		e.resetCommentsStateForAutoClearLocked()
		if e.hudMode == osd.HUDComments {
			e.reloadCommentsAttribution(runCtx)
		}
	}
	e.refreshRenderMode(runCtx)
}

// rescueDanmakuFromBangumiAsync performs bidirectional Bangumi -> Dandanplay danmaku rescue
// whenever danmaku is not locked by MANUAL, BILI_XML, or HASH. Shared by OSD and Companion.
func (e *Engine) rescueDanmakuFromBangumiAsync(runCtx, fctx context.Context, gen int64, mctx mediaPipelineContext, targetSubjID int64, targetTitle string) {
	if e.matchMethod == "MANUAL" || e.matchMethod == "BILI_XML" || e.matchMethod == "HASH" {
		return
	}
	if targetSubjID <= 0 || strings.TrimSpace(targetTitle) == "" {
		return
	}
	e.manualDanmakuEpoch++
	dmEpoch := e.manualDanmakuEpoch
	svc := e.svc()
	go func() {
		animes, aerr := svc.dandan.SearchAnime(fctx, targetTitle)
		if aerr != nil || len(animes) == 0 || fctx.Err() != nil {
			return
		}
		var pickedAnimeID int64
		for _, a := range animes {
			if bid, perr := strconv.ParseInt(strings.TrimSpace(a.BangumiID), 10, 64); perr == nil && bid == targetSubjID {
				if pickedAnimeID == 0 {
					pickedAnimeID = a.AnimeID
				} else {
					pickedAnimeID = -1
					break
				}
			}
		}
		if pickedAnimeID <= 0 {
			conv := make([]match.Anime, len(animes))
			for i, a := range animes {
				conv[i] = match.Anime{AnimeID: a.AnimeID, AnimeTitle: a.AnimeTitle, Type: a.Type}
			}
			if sel := match.SelectAnimeForFileNameSearchDetailed(conv, mctx.seasonHint, mctx.signals.ArcSubtitle, mctx.signals.MediaFormHint, targetTitle, mctx.signals.PartHint); sel != nil {
				pickedAnimeID = sel.Anime.AnimeID
			}
		}
		if pickedAnimeID <= 0 {
			return
		}
		bgmAnime, berr := svc.dandan.Bangumi(fctx, pickedAnimeID)
		if berr != nil || bgmAnime == nil || fctx.Err() != nil {
			return
		}
		eps := make([]match.Episode, len(bgmAnime.Episodes))
		for i, ep := range bgmAnime.Episodes {
			num := ep.EpisodeNumber
			eps[i] = match.Episode{EpisodeID: ep.EpisodeID, EpisodeNumber: &num, EpisodeTitle: ep.EpisodeTitle}
		}
		loc := match.LocateEpisodeWithHints(eps, mctx.fileName, mctx.epHint, nil, 0, false, true, mctx.signals.SiblingMinEpisode, mctx.signals.IsSpecial, mctx.signals.SpecialIndex, mctx.signals.EpisodeDecimalHint)
		if loc == nil {
			return
		}
		dmEntries, cerr := svc.dandan.Comments(fctx, loc.EpisodeID, true)
		if cerr != nil || len(dmEntries) == 0 || fctx.Err() != nil {
			return
		}
		e.sendAsync(fctx, asyncMsg{
			gen: gen,
			fn: func() {
				if e.manualDanmakuEpoch != dmEpoch {
					return
				}
				e.entries = dmEntries
				e.prepared = nil
				e.assDirty = true
				e.officialShiftSec = 0
				e.sessionOffsetSec = config.ClampOffsetSec(e.cfg.DanmakuOffsetSec)
				e.matchTitle = bgmAnime.AnimeTitle + " - " + loc.EpisodeTitle
				e.matchMethod = "BANGUMI_DATABASE"
				e.dandanAnimeTitle = bgmAnime.AnimeTitle
				e.dandanAnimeID = bgmAnime.AnimeID
				e.dandanEpisodeID = loc.EpisodeID
				if bgmAnime.BangumiURL != "" {
					e.dandanBangumiURL = bgmAnime.BangumiURL
				}
				e.refreshRenderMode(runCtx)
				e.showToast(runCtx, fmt.Sprintf(pickLocaleText(e.isZh(), "已联动更新弹幕 (%d 条)", "Synced danmaku (%d items)"), len(dmEntries)))
				e.notifyObserver("anime.state")
				e.notifyObserver("anime.schema")
			},
		})
	}()
}

func (e *Engine) confirmManualSelection(ctx context.Context) {
	if e.searchState.SelectedIdx < 0 || e.searchState.SelectedIdx >= len(e.searchState.Candidates) {
		return
	}
	picked := e.searchState.Candidates[e.searchState.SelectedIdx]
	gen := e.fileGen
	mediaPath := e.currentPath
	mediaTitle := e.mediaTitle
	safeMediaPath := SanitizeURLForStorage(mediaPath)
	ck := e.cacheKey
	hashTimeout := e.cfg.HashTimeoutMillis
	zh := e.isZh()
	fctx := e.activeFileCtx(ctx)
	svc := e.svc()
	e.searchEpoch++

	if e.searchState.Target == osd.SearchTargetBangumi {
		subjectID := picked.ID
		e.manualAttrEpoch++
		attrEpoch := e.manualAttrEpoch
		e.closeHUD(ctx)
		e.commentsState.Loading = true
		go func() {
			if ck == safeMediaPath && mediaPath != "" {
				ck, _, _ = stableCacheKeyForPath(fctx, mediaPath, hashTimeout)
			}
			mctx := buildMediaPipelineContext(mediaPath, mediaTitle)
			sigCopy := mctx.signals
			attrib := svc.resolver.Resolve(fctx, bangumi.AttributionRequest{
				CacheKey:        ck,
				FileName:        mctx.fileName,
				EpisodeHint:     mctx.epHint,
				SeasonHint:      mctx.seasonHint,
				ManualSubjectID: &subjectID,
				Signals:         &sigCopy,
				FolderCacheKey:  mctx.folderCacheKey,
			})
			var th []bangumi.EpisodeCommentThread
			var lerr string
			if attrib.EpisodeID != nil && *attrib.EpisodeID > 0 {
				var err error
				th, err = svc.comments.GetEpisodeComments(fctx, *attrib.EpisodeID)
				if err != nil {
					lerr = formatBangumiUserError(err, zh)
				}
			}
			if fctx.Err() != nil {
				return
			}
			e.sendAsync(fctx, asyncMsg{
				gen: gen,
				fn: func() {
					if e.cacheKey == safeMediaPath {
						e.cacheKey = ck
					}
					if e.manualAttrEpoch != attrEpoch {
						return
					}
					noConflict := false
					e.applyAttributionState(attrib, th, lerr, true, &noConflict)
					e.openCommentsHUD(ctx)
					e.showToast(ctx, pickLocaleText(e.isZh(), "已绑定 Bangumi: ", "Linked Bangumi: ")+picked.Title)
					e.notifyObserver("anime.comments")

					// Bidirectional linkage (Bangumi -> Dandanplay)
					e.rescueDanmakuFromBangumiAsync(ctx, fctx, gen, mctx, subjectID, picked.Title)
				},
			})
		}()
		return
	}

	// Danmaku episode picked directly
	if e.searchState.PickingEpisodes && picked.Episode != nil && e.searchState.PickedAnime != nil {
		ep := *picked.Episode
		animeTitle := e.searchState.PickedAnime.Title
		animeID := e.searchState.PickedAnime.ID
		e.manualDanmakuEpoch++
		dmEpoch := e.manualDanmakuEpoch
		e.closeHUD(ctx)
		go func() {
			if ck == safeMediaPath && mediaPath != "" {
				ck, _, _ = stableCacheKeyForPath(fctx, mediaPath, hashTimeout)
			}
			mctx := buildMediaPipelineContext(mediaPath, mediaTitle)
			bindRes, err := e.bindManualDanmakuEpisode(fctx, svc, ck, mctx, animeID, animeTitle, ep.EpisodeID, ep.EpisodeNumber, ep.EpisodeTitle, "")
			if fctx.Err() != nil {
				return
			}
			e.sendAsync(fctx, asyncMsg{
				gen: gen,
				fn: func() {
					if e.manualDanmakuEpoch != dmEpoch {
						return
					}
					if err != nil {
						errMsg := err.Error()
						if friendly, ok := dandan.FormatUserError(err, e.isZh()); ok {
							errMsg = friendly
						}
						e.showToast(ctx, pickLocaleText(e.isZh(), "弹幕拉取失败: ", "Failed to fetch danmaku: ")+errMsg)
						return
					}
					e.applyManualDanmakuBindLocked(ctx, bindRes, safeMediaPath, ck)
					e.showToast(ctx, fmt.Sprintf(pickLocaleText(e.isZh(), "手动切换弹幕成功 (%d 条)", "Switched danmaku (%d items)"), len(bindRes.entries)))
					if bindRes.autoBangumiCleared {
						e.notifyObserver("anime.comments")
					} else {
						e.notifyObserver("anime.state")
					}
					e.notifyObserver("anime.schema")
				},
			})
		}()
		return
	}

	// Danmaku anime picked -> try auto locate episode; if missing, present ALL episodes with pagination
	e.searchState.Loading = true
	e.renderHUD(ctx)
	e.manualDanmakuEpoch++
	dmEpoch := e.manualDanmakuEpoch
	searchEpoch := e.searchEpoch
	go func() {
		if ck == safeMediaPath && mediaPath != "" {
			ck, _, _ = stableCacheKeyForPath(fctx, mediaPath, hashTimeout)
		}
		bgmAnime, err := svc.dandan.Bangumi(fctx, picked.ID)
		if fctx.Err() != nil {
			return
		}
		if err != nil || bgmAnime == nil {
			errMsg := pickLocaleText(zh, "获取分集失败", "Failed to load episodes")
			if err != nil {
				if friendly, ok := dandan.FormatUserError(err, zh); ok {
					errMsg = friendly
				} else {
					errMsg = fmt.Sprintf(pickLocaleText(zh, "获取分集失败: %s", "Failed to load episodes: %s"), formatNetworkErrorText(err, false, zh))
				}
			}
			e.sendAsync(fctx, asyncMsg{
				gen: gen,
				fn: func() {
					if e.manualDanmakuEpoch != dmEpoch || e.searchEpoch != searchEpoch || e.hudMode != osd.HUDManualMatch {
						return
					}
					e.searchState.Loading = false
					e.searchState.ErrorText = errMsg
					e.renderHUD(ctx)
				},
			})
			return
		}
		eps := make([]match.Episode, len(bgmAnime.Episodes))
		for i, ep := range bgmAnime.Episodes {
			num := ep.EpisodeNumber
			eps[i] = match.Episode{EpisodeID: ep.EpisodeID, EpisodeNumber: &num, EpisodeTitle: ep.EpisodeTitle}
		}
		mctx := buildMediaPipelineContext(mediaPath, mediaTitle)
		located := match.LocateEpisodeWithHints(eps, mctx.fileName, mctx.epHint, nil, 0, false, true, mctx.signals.SiblingMinEpisode, mctx.signals.IsSpecial, mctx.signals.SpecialIndex, mctx.signals.EpisodeDecimalHint)
		if located != nil {
			epNum := ""
			if located.EpisodeNumber != nil {
				epNum = *located.EpisodeNumber
			}
			bindRes, cerr := e.bindManualDanmakuEpisode(fctx, svc, ck, mctx, bgmAnime.AnimeID, bgmAnime.AnimeTitle, located.EpisodeID, epNum, located.EpisodeTitle, bgmAnime.BangumiURL)
			if fctx.Err() != nil {
				return
			}
			e.sendAsync(fctx, asyncMsg{
				gen: gen,
				fn: func() {
					if e.manualDanmakuEpoch != dmEpoch {
						return
					}
					e.searchState.Loading = false
					if cerr != nil {
						errMsg := cerr.Error()
						if friendly, ok := dandan.FormatUserError(cerr, e.isZh()); ok {
							errMsg = friendly
						}
						e.showToast(ctx, pickLocaleText(e.isZh(), "弹幕拉取失败: ", "Failed to fetch danmaku: ")+errMsg)
						return
					}
					e.closeHUD(ctx)
					e.applyManualDanmakuBindLocked(ctx, bindRes, safeMediaPath, ck)
					e.showToast(ctx, fmt.Sprintf(pickLocaleText(e.isZh(), "手动匹配成功 (%d 条弹幕)", "Matched danmaku (%d items)"), len(bindRes.entries)))
					if bindRes.autoBangumiCleared {
						e.notifyObserver("anime.comments")
					} else {
						e.notifyObserver("anime.state")
					}
					e.notifyObserver("anime.schema")
				},
			})
			return
		}

		// Present ALL episodes with full pagination (eliminating 8-episode truncation)
		epCands := make([]osd.SearchCandidate, 0, len(bgmAnime.Episodes))
		for i := range bgmAnime.Episodes {
			ep := bgmAnime.Episodes[i]
			epCopy := ep
			epCands = append(epCands, osd.SearchCandidate{
				ID:      ep.EpisodeID,
				Title:   fmt.Sprintf(pickLocaleText(zh, "第%s话 %s", "EP %s %s"), ep.EpisodeNumber, ep.EpisodeTitle),
				Episode: &epCopy,
			})
		}
		if fctx.Err() != nil {
			return
		}
		e.sendAsync(fctx, asyncMsg{
			gen: gen,
			fn: func() {
				if e.manualDanmakuEpoch != dmEpoch || e.searchEpoch != searchEpoch || e.hudMode != osd.HUDManualMatch {
					return
				}
				e.searchState.Loading = false
				e.searchState.SavedAnimePage = e.searchState.Page
				e.searchState.SavedAnimeIdx = e.searchState.SelectedIdx
				e.searchState.PickingEpisodes = true
				pickedCopy := picked
				e.searchState.PickedAnime = &pickedCopy
				e.searchState.AllEpisodes = epCands
				e.searchState.Page = 0
				e.searchState.SelectedIdx = 0
				e.syncManualSearchPage()
				e.renderHUD(ctx)
			},
		})
	}()
}
