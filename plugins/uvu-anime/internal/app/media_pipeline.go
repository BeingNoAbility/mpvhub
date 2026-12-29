package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
)

func (e *Engine) syncMediaPropertiesOnLoad(ctx context.Context) {
	e.hasKnownTrackList, e.tracks, e.danmakuSid = false, nil, 0
	e.lastAssPlayResX, e.videoAspect, e.mediaTitle = 0, 0, ""
	e.mediaTitleRetried, e.pausedByCommentsHUD = false, false
	if raw, err := e.ipc.GetPropertyRaw(ctx, "sid"); err == nil {
		e.applySid(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "secondary-sid"); err == nil {
		e.applySecondarySid(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "track-list"); err == nil {
		e.applyTrackList(ctx, raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "video-params/aspect"); err == nil {
		e.applyVideoAspect(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "media-title"); err == nil {
		var mt string
		if json.Unmarshal(raw, &mt) == nil {
			e.mediaTitle = strings.TrimSpace(mt)
		}
	}
	if e.danmakuSid > 0 {
		e.removeDanmakuTrack(ctx)
	} else {
		_ = e.ipc.SetProperty(ctx, "user-data/uvu-danmaku-sid", 0)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "time-pos"); err == nil {
		var tp float64
		if json.Unmarshal(raw, &tp) == nil {
			e.anchorTimeSec, e.anchorWall = tp, time.Now()
		}
	}
}

func (e *Engine) onMediaLoaded(ctx context.Context, path string) {
	e.fileTransitioning = false
	e.offsetRebuildAt = time.Time{}
	e.cancelActiveFile()
	e.fileGen++
	gen := e.fileGen

	e.restoreSubAssOverride(ctx)
	e.restoreSecondaryAssOverride(ctx)
	e.cleanupTempAss()
	_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDDanmaku)
	e.syncMediaPropertiesOnLoad(ctx)

	e.currentPath = path
	e.cacheKey = SanitizeURLForStorage(path)
	e.manualDanmakuEpoch, e.manualAttrEpoch, e.searchEpoch = 0, 0, 0
	e.entries, e.prepared = nil, nil
	e.sessionOffsetSec = config.ClampOffsetSec(e.cfg.DanmakuOffsetSec)
	e.officialShiftSec = 0
	e.matchTitle, e.matchMethod = "", ""
	e.dandanAnimeTitle, e.dandanBangumiURL = "", ""
	e.dandanAnimeID, e.dandanEpisodeID = 0, 0
	e.visibleDmCount, e.lastOsdSentData = 0, ""
	e.rawThreads, e.reviewsLoadingMore = nil, false
	e.commentsState = osd.CommentsState{
		Tab: osd.TabEpisodeComments, SortMode: osd.SortDefault, FontName: e.cfg.HUDFontName,
	}
	mctx := buildMediaPipelineContextFast(path, e.mediaTitle)
	e.searchState = osd.ManualSearchState{
		Target: osd.SearchTargetDanmaku, FontName: e.cfg.HUDFontName, Keyword: preferredSearchKeyword(mctx),
	}
	e.syncSearchKeywordProp(ctx)
	e.setHudMode(ctx, osd.HUDNone)
	_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDHud)

	e.refreshRenderMode(ctx)
	e.syncDebugState(ctx, true)
	e.notifyObserver("anime.file")

	fileCtx, cancel := context.WithCancel(ctx)
	e.fileCtx, e.fileCancel = fileCtx, cancel
	cfgSnap := e.cfg
	go e.loadPluginPipeline(ctx, fileCtx, gen, cfgSnap, path, e.mediaTitle, e.manualDanmakuEpoch, e.manualAttrEpoch)
}

func (e *Engine) retryPipelineWithMediaTitle(ctx context.Context) {
	e.cancelActiveFile()
	fileCtx, cancel := context.WithCancel(ctx)
	e.fileCtx, e.fileCancel = fileCtx, cancel
	mctx := buildMediaPipelineContextFast(e.currentPath, e.mediaTitle)
	if len(mctx.signals.QueryCandidates) > 0 {
		e.searchState.Keyword = mctx.signals.QueryCandidates[0]
		e.syncSearchKeywordProp(ctx)
	}
	cfgSnap := e.cfg
	go e.loadPluginPipeline(ctx, fileCtx, e.fileGen, cfgSnap, e.currentPath, e.mediaTitle, e.manualDanmakuEpoch, e.manualAttrEpoch)
}

func sortCommentThreads(raw []bangumi.EpisodeCommentThread, mode osd.CommentsSortMode) []bangumi.EpisodeCommentThread {
	out := make([]bangumi.EpisodeCommentThread, len(raw))
	copy(out, raw)
	if len(out) <= 1 || mode == osd.SortDefault || mode == "" {
		return out
	}
	switch mode {
	case osd.SortHot:
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].ReactionCount != out[j].ReactionCount {
				return out[i].ReactionCount > out[j].ReactionCount
			}
			if len(out[i].Replies) != len(out[j].Replies) {
				return len(out[i].Replies) > len(out[j].Replies)
			}
			return out[i].CreatedAt > out[j].CreatedAt
		})
	case osd.SortLatest:
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].CreatedAt > out[j].CreatedAt
		})
	}
	return out
}

func (e *Engine) applySortedThreads() {
	e.commentsState.Threads = sortCommentThreads(e.rawThreads, e.commentsState.SortMode)
	if e.commentsState.SelectedIdx >= len(e.commentsState.Threads) {
		e.commentsState.SelectedIdx = 0
	}
}

func (e *Engine) applyAttributionState(
	attrib bangumi.AttributionResult,
	threads []bangumi.EpisodeCommentThread,
	loadErr string,
	clearReviews bool,
	overrideConflict *bool,
) {
	e.commentsState.Loading = false
	e.commentsState.SubjectID = attrib.SubjectID
	e.commentsState.SubjectTitle = attrib.SubjectTitle
	e.commentsState.EpisodeID = attrib.EpisodeID
	e.commentsState.EpisodeTitle = attrib.EpisodeTitle
	e.commentsState.EpisodeSort = attrib.EpisodeSort
	e.commentsState.AttributionSrc = attrib.Source
	if overrideConflict != nil {
		e.commentsState.Conflict = *overrideConflict
	} else {
		e.commentsState.Conflict = attrib.Conflict
	}
	e.rawThreads = threads
	e.applySortedThreads()
	e.commentsState.SelectedThread = nil
	e.commentsState.ThreadDetailScroll = 0
	if clearReviews {
		e.commentsState.Reviews = nil
		e.commentsState.ReviewTotal = 0
		e.reviewsLoadingMore = false
	}
	e.commentsState.ErrorText = loadErr
}

type mediaPipelineRunner struct {
	eng               *Engine
	svc               *serviceBundle
	runCtx            context.Context
	ctx               context.Context
	gen               int64
	cfg               config.Config
	mediaPath         string
	safeMediaPath     string
	mctx              mediaPipelineContext
	startDmEpoch      int64
	startAttrEpoch    int64
	cacheKey          string
	fileSize          int64
	fileHash          string
	hashComputed      bool
	pushedDanmaku     bool
	dandanTerminalErr error
	dm                danmakuMatchResult
}

func (p *mediaPipelineRunner) ensureCacheKey() {
	if !p.hashComputed {
		p.cacheKey, p.fileSize, p.fileHash = stableCacheKeyForPath(p.ctx, p.mediaPath, p.cfg.HashTimeoutMillis)
		p.hashComputed = true
	}
}

func (p *mediaPipelineRunner) recordDandanErr(err error) bool {
	if dandan.IsTerminalAvailabilityError(err) {
		if p.dandanTerminalErr == nil {
			p.dandanTerminalErr = err
		}
		return true
	}
	return false
}

func (p *mediaPipelineRunner) syncRefinedKeyword(fastCtx mediaPipelineContext) {
	fastKw := preferredSearchKeyword(fastCtx)
	refinedKw := preferredSearchKeyword(p.mctx)
	if refinedKw == "" || refinedKw == fastKw || p.ctx.Err() != nil {
		return
	}
	p.eng.sendAsync(p.ctx, asyncMsg{
		gen: p.gen,
		fn: func() {
			if p.eng.searchEpoch == 0 && p.eng.hudMode != osd.HUDManualMatch && !p.eng.searchState.PromptActive {
				p.eng.searchState.Keyword = refinedKw
				p.eng.syncSearchKeywordProp(p.runCtx)
			}
		},
	})
}

func (p *mediaPipelineRunner) applyPushedDanmakuLocked(ck string, snap danmakuMatchResult) {
	if ck != "" {
		p.eng.cacheKey = ck
	}
	if p.eng.manualDanmakuEpoch != p.startDmEpoch {
		return
	}
	p.eng.entries = snap.entries
	p.eng.prepared = nil
	p.eng.assDirty = true
	if snap.officialShift != 0 {
		p.eng.officialShiftSec = float64(snap.officialShift)
		p.eng.sessionOffsetSec = config.ClampOffsetSec(p.eng.cfg.DanmakuOffsetSec + float64(snap.officialShift))
	}
	p.eng.matchTitle = snap.matchTitle
	p.eng.matchMethod = snap.matchMethod
	p.eng.dandanAnimeTitle = snap.dandanTitle
	p.eng.dandanAnimeID = snap.dandanAnimeID
	p.eng.dandanEpisodeID = snap.dandanEpisodeID
	if snap.dandanBangumiURL != "" {
		p.eng.dandanBangumiURL = snap.dandanBangumiURL
	}
	p.eng.refreshRenderMode(p.runCtx)
	p.eng.showToast(p.runCtx, fmt.Sprintf(pickLocaleText(p.eng.isZh(), "已加载弹幕 %d 条 (%s)", "Loaded %d danmaku (%s)"), len(snap.entries), snap.matchMethod))
	p.eng.notifyObserver("anime.state")
	p.eng.notifyObserver("anime.schema")
	if p.eng.hudMode == osd.HUDComments && p.eng.commentsState.SubjectID == nil && !p.eng.commentsState.Loading {
		p.eng.reloadCommentsAttribution(p.runCtx)
	}
}

func (p *mediaPipelineRunner) pushDanmakuNow(ck string) {
	if len(p.dm.entries) == 0 || p.ctx.Err() != nil {
		return
	}
	p.pushedDanmaku = true
	snap := p.dm
	p.eng.sendAsync(p.ctx, asyncMsg{
		gen: p.gen,
		fn: func() {
			p.applyPushedDanmakuLocked(ck, snap)
		},
	})
}

func (p *mediaPipelineRunner) tryLoadCachedManualDanmaku() {
	if len(p.dm.entries) > 0 || p.svc.cache == nil {
		return
	}
	manual, ok := p.svc.cache.LoadManualDanmaku(p.cacheKey)
	if !ok && p.cacheKey != p.safeMediaPath {
		manual, ok = p.svc.cache.LoadManualDanmaku(p.safeMediaPath)
	}
	if !ok {
		return
	}
	c, err := p.svc.dandan.Comments(p.ctx, manual.EpisodeID, true)
	if err != nil {
		p.recordDandanErr(err)
		return
	}
	method := manual.MatchMethod
	if method == "" {
		method = "MANUAL"
	}
	p.dm = danmakuMatchResult{
		entries: c, matchTitle: manual.AnimeTitle + " - " + manual.EpisodeTitle,
		matchMethod: method, dandanTitle: manual.AnimeTitle,
		dandanAnimeID: manual.AnimeID, dandanEpisodeID: manual.EpisodeID,
	}
}

func (p *mediaPipelineRunner) tryLoadFolderDanmaku() {
	if len(p.dm.entries) > 0 || p.dandanTerminalErr != nil || p.svc.cache == nil || p.mctx.folderCacheKey == "" {
		return
	}
	fb, ok := p.svc.cache.LoadFolderDanmaku(p.mctx.folderCacheKey)
	if !ok || !bangumi.ShouldUseFolderDanmakuBinding(fb, &p.mctx.signals) {
		return
	}
	method := "DANDANPLAY_DATABASE"
	if fb.Manual {
		method = "MANUAL"
	}
	p.fetchDandanAnimeComments(fb.AnimeID, method, func(eps []match.Episode) *match.Episode {
		return match.LocateEpisodeForFolderBinding(eps, p.mctx.fileName, p.mctx.epHint, int64(fb.EpisodeOffset), p.mctx.signals.SiblingMinEpisode, p.mctx.signals.IsSpecial, p.mctx.signals.SpecialIndex, p.mctx.signals.EpisodeDecimalHint)
	})
}

func (p *mediaPipelineRunner) tryMatchByHash() {
	if len(p.dm.entries) > 0 || p.dandanTerminalErr != nil || p.fileHash == "" {
		return
	}
	mr, err := p.svc.dandan.Match(p.ctx, p.mctx.fileName, p.fileHash, p.fileSize)
	if err != nil {
		p.recordDandanErr(err)
		return
	}
	best := pickBestDandanHashMatch(mr, p.mctx)
	if best == nil {
		return
	}
	c, cerr := p.svc.dandan.Comments(p.ctx, best.EpisodeID, true)
	if cerr != nil {
		p.recordDandanErr(cerr)
		return
	}
	p.dm = danmakuMatchResult{
		entries: c, matchTitle: best.AnimeTitle + " - " + best.EpisodeTitle,
		matchMethod: "HASH", dandanTitle: best.AnimeTitle,
		dandanAnimeID: best.AnimeID, dandanEpisodeID: best.EpisodeID,
		officialShift: best.Shift,
	}
	if p.svc.cache != nil && p.mctx.epHint != nil && *p.mctx.epHint > 0 && bangumi.CanWriteFolderDanmakuBinding(p.mctx.folderCacheKey, &p.mctx.signals, *p.mctx.epHint, *p.mctx.epHint) {
		p.svc.cache.SaveFolderDanmaku(p.mctx.folderCacheKey, bangumi.FolderDanmakuBinding{
			AnimeID: best.AnimeID, AnimeTitle: best.AnimeTitle, EpisodeOffset: 0,
			MediaForm:       string(p.mctx.signals.MediaFormHint),
			SampleFileTitle: extract.ParseMediaIdentitySignals(p.mctx.signals.FileName, "", nil).SeriesRoot,
			Manual:          false,
		}, bangumi.DefaultAutoCacheTTL)
	}
}

func (p *mediaPipelineRunner) runOnlineDanmakuCascade() {
	p.tryLoadCachedManualDanmaku()
	p.tryLoadFolderDanmaku()
	p.tryMatchByHash()
	if len(p.dm.entries) == 0 && p.dandanTerminalErr == nil {
		kws := append([]string{}, p.mctx.signals.QueryCandidates...)
		if fallback := extract.CleanSearchKeyword(p.mctx.fileName); fallback != "" {
			kws = append(kws, fallback)
		}
		p.searchDandanByKeywords(kws, 0)
	}
}

func (p *mediaPipelineRunner) syncDandanBangumiURLAsync() {
	if p.dm.dandanAnimeID <= 0 || p.dm.dandanBangumiURL != "" {
		return
	}
	bgmAnime, err := p.svc.dandan.Bangumi(p.ctx, p.dm.dandanAnimeID)
	if err != nil || bgmAnime == nil || bgmAnime.BangumiURL == "" {
		return
	}
	urlCopy := bgmAnime.BangumiURL
	p.dm.dandanBangumiURL = urlCopy
	p.eng.sendAsync(p.ctx, asyncMsg{
		gen: p.gen,
		fn:  func() { p.eng.dandanBangumiURL = urlCopy },
	})
}

func (p *mediaPipelineRunner) runLazyBangumiAttribution() {
	if !p.cfg.BangumiCommentsEnabled || len(p.dm.entries) > 0 {
		return
	}
	p.ensureCacheKey()
	sigCopy := p.mctx.signals
	attrib := p.svc.resolver.Resolve(p.ctx, bangumi.AttributionRequest{
		CacheKey: p.cacheKey, FileName: p.mctx.fileName,
		DandanAnimeTitle: p.dm.dandanTitle, DandanAnimeID: p.dm.dandanAnimeID,
		DandanBangumiURL: p.dm.dandanBangumiURL, EpisodeHint: p.mctx.epHint,
		SeasonHint: p.mctx.seasonHint, Signals: &sigCopy, FolderCacheKey: p.mctx.folderCacheKey,
	})
	// Reverse rescue: Bangumi subjectId exact bridge first, then official title fallback
	if len(p.dm.entries) == 0 && p.dandanTerminalErr == nil && attrib.SubjectID != nil && !attrib.Conflict && strings.TrimSpace(attrib.SubjectTitle) != "" {
		p.searchDandanByKeywords([]string{attrib.SubjectTitle}, *attrib.SubjectID)
		if len(p.dm.entries) > 0 {
			p.pushDanmakuNow(p.cacheKey)
		}
	}
	var threads []bangumi.EpisodeCommentThread
	var loadErr string
	if attrib.EpisodeID != nil && *attrib.EpisodeID > 0 {
		if th, err := p.svc.comments.GetEpisodeComments(p.ctx, *attrib.EpisodeID); err != nil {
			loadErr = err.Error()
		} else {
			threads = th
		}
	}
	if p.ctx.Err() != nil {
		return
	}
	ck := p.cacheKey
	p.eng.sendAsync(p.ctx, asyncMsg{
		gen: p.gen,
		fn: func() {
			if p.eng.cacheKey == p.safeMediaPath && ck != "" {
				p.eng.cacheKey = ck
			}
			if p.eng.manualAttrEpoch != p.startAttrEpoch {
				return
			}
			p.eng.applyAttributionState(attrib, threads, loadErr, false, nil)
			p.eng.notifyObserver("anime.comments")
			if p.eng.hudMode == osd.HUDComments {
				p.eng.renderHUD(p.runCtx)
			}
		},
	})
}

func (p *mediaPipelineRunner) notifyUnmatchedDanmakuToast() {
	if len(p.dm.entries) > 0 || p.ctx.Err() != nil {
		return
	}
	termErr := p.dandanTerminalErr
	p.eng.sendAsync(p.ctx, asyncMsg{
		gen: p.gen,
		fn: func() {
			if p.eng.manualDanmakuEpoch != p.startDmEpoch || len(p.eng.entries) > 0 {
				return
			}
			zh := p.eng.isZh()
			toastMsg := pickLocaleText(zh,
				"未自动匹配到弹幕 · 按 Shift+M 手动匹配 / Shift+C 评论 / Shift+D 开关",
				"No auto-matched danmaku · Shift+M Match / Shift+C Comments / Shift+D Toggle")
			if termErr != nil {
				if friendly, ok := dandan.FormatUserError(termErr, zh); ok {
					toastMsg = friendly
				}
			}
			p.eng.showToast(p.runCtx, toastMsg)
		},
	})
}

func (e *Engine) loadPluginPipeline(runCtx, ctx context.Context, gen int64, cfg config.Config, mediaPath, mediaTitle string, startDmEpoch, startAttrEpoch int64) {
	fastCtx := buildMediaPipelineContextFast(mediaPath, mediaTitle)
	p := &mediaPipelineRunner{
		eng: e, svc: e.svc(), runCtx: runCtx, ctx: ctx, gen: gen, cfg: cfg,
		mediaPath: mediaPath, safeMediaPath: SanitizeURLForStorage(mediaPath),
		mctx:         buildMediaPipelineContext(mediaPath, mediaTitle),
		startDmEpoch: startDmEpoch, startAttrEpoch: startAttrEpoch,
	}
	p.syncRefinedKeyword(fastCtx)

	// 1) Local Bili XML sidecar check BEFORE computing 16MB file hash (zero wasted disk I/O)
	if sidecarRes, ok := loadLocalSidecarDanmaku(cfg, mediaPath); ok {
		p.dm = sidecarRes
	}
	if len(p.dm.entries) > 0 {
		p.pushDanmakuNow("")
	} else {
		p.ensureCacheKey()
	}
	// 2) Online & cached danmaku cascade
	p.runOnlineDanmakuCascade()
	if ctx.Err() != nil {
		return
	}
	if len(p.dm.entries) > 0 && !p.pushedDanmaku {
		p.pushDanmakuNow(p.cacheKey)
	}
	// Fetch bangumiUrl AFTER danmaku is already displayed (uses 10-min in-memory cache)
	p.syncDandanBangumiURLAsync()
	// 3) Lazy Bangumi attribution + reverse rescue + unmatched hint
	p.runLazyBangumiAttribution()
	p.notifyUnmatchedDanmakuToast()
}

func (e *Engine) applyReloadedCommentsLocked(ctx context.Context, safePath, ck string, attrEpoch int64, attrib bangumi.AttributionResult, th []bangumi.EpisodeCommentThread, lerr string) {
	if e.cacheKey == safePath {
		e.cacheKey = ck
	}
	if e.manualAttrEpoch != attrEpoch {
		return
	}
	e.applyAttributionState(attrib, th, lerr, false, nil)
	e.commentsState.SelectedIdx = 0
	e.notifyObserver("anime.comments")
	if e.hudMode == osd.HUDComments {
		e.renderHUD(ctx)
		if lerr != "" && len(e.commentsState.Threads) > 0 {
			e.showToast(ctx, pickLocaleText(e.isZh(), "评论刷新失败: ", "Refresh failed: ")+lerr)
		}
	}
}

func (e *Engine) reloadCommentsAttribution(ctx context.Context) {
	e.commentsState.Loading = true
	e.commentsState.ErrorText = ""
	e.renderHUD(ctx)
	gen, attrEpoch := e.fileGen, e.manualAttrEpoch
	path, mediaTitle := e.currentPath, e.mediaTitle
	safePath, ck := SanitizeURLForStorage(path), e.cacheKey
	dTitle := e.dandanAnimeTitle
	if dTitle == "" {
		dTitle = strings.Split(e.matchTitle, " - ")[0]
	}
	dAnimeID, dBangumiURL := e.dandanAnimeID, e.dandanBangumiURL
	hashTimeout, zh := e.cfg.HashTimeoutMillis, e.isZh()
	fctx, svc := e.activeFileCtx(ctx), e.svc()
	go func() {
		if ck == safePath && path != "" {
			ck, _, _ = stableCacheKeyForPath(fctx, path, hashTimeout)
		}
		mctx := buildMediaPipelineContext(path, mediaTitle)
		sigCopy := mctx.signals
		if dBangumiURL == "" && dAnimeID > 0 {
			if bgm, err := svc.dandan.Bangumi(fctx, dAnimeID); err == nil && bgm != nil {
				dBangumiURL = bgm.BangumiURL
			}
		}
		attrib, th, lerr := resolveAttributionAndEpisodeComments(fctx, svc, bangumi.AttributionRequest{
			CacheKey: ck, FileName: mctx.fileName,
			DandanAnimeTitle: dTitle, DandanAnimeID: dAnimeID, DandanBangumiURL: dBangumiURL,
			EpisodeHint: mctx.epHint, SeasonHint: mctx.seasonHint,
			Signals: &sigCopy, FolderCacheKey: mctx.folderCacheKey,
		}, func(err error) string { return formatBangumiUserError(err, zh) })
		if fctx.Err() != nil {
			return
		}
		e.sendAsync(fctx, asyncMsg{
			gen: gen,
			fn:  func() { e.applyReloadedCommentsLocked(ctx, safePath, ck, attrEpoch, attrib, th, lerr) },
		})
	}()
}

func (e *Engine) loadReviewsAsync(ctx context.Context) {
	e.loadReviewsPageAsync(ctx, false)
}

func (e *Engine) applyReviewsPageResultLocked(ctx context.Context, revs []bangumi.SubjectReviewSummary, total int, err error, appendMore bool) {
	e.commentsState.Loading = false
	e.reviewsLoadingMore = false
	if err != nil {
		if !appendMore {
			e.commentsState.ErrorText = err.Error()
		}
	} else {
		if appendMore {
			seen := make(map[int64]struct{}, len(e.commentsState.Reviews))
			for _, existing := range e.commentsState.Reviews {
				seen[existing.BlogID] = struct{}{}
			}
			for _, item := range revs {
				if _, dup := seen[item.BlogID]; !dup {
					seen[item.BlogID] = struct{}{}
					e.commentsState.Reviews = append(e.commentsState.Reviews, item)
				}
			}
		} else {
			e.commentsState.Reviews = revs
			e.commentsState.SelectedIdx = 0
		}
		if total > e.commentsState.ReviewTotal || !appendMore {
			e.commentsState.ReviewTotal = total
		}
	}
	e.notifyObserver("anime.comments")
	if e.hudMode == osd.HUDComments {
		e.renderHUD(ctx)
	}
}

func (e *Engine) loadReviewsPageAsync(ctx context.Context, appendMore bool) {
	if e.commentsState.SubjectID == nil || *e.commentsState.SubjectID <= 0 || (appendMore && e.reviewsLoadingMore) {
		return
	}
	sid, offset := *e.commentsState.SubjectID, 0
	if appendMore {
		offset = len(e.commentsState.Reviews)
		e.reviewsLoadingMore = true
	} else {
		e.commentsState.Loading = true
		e.renderHUD(ctx)
	}
	gen, fctx, svc := e.fileGen, e.activeFileCtx(ctx), e.svc()
	go func() {
		revs, total, err := svc.comments.GetSubjectReviews(fctx, sid, 20, offset)
		if fctx.Err() != nil {
			return
		}
		e.sendAsync(fctx, asyncMsg{
			gen: gen,
			fn:  func() { e.applyReviewsPageResultLocked(ctx, revs, total, err, appendMore) },
		})
	}()
}
