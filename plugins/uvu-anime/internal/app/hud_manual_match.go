package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
)

func (e *Engine) syncManualSearchPage() {
	backing := e.activeManualBacking()
	totalPages := e.manualTotalPages()
	if e.searchState.Page < 0 {
		e.searchState.Page = 0
	}
	if e.searchState.Page >= totalPages {
		e.searchState.Page = totalPages - 1
	}
	start := min(e.searchState.Page*osd.ManualCandidatesPerPage, len(backing))
	end := min(start+osd.ManualCandidatesPerPage, len(backing))
	e.searchState.Candidates = backing[start:end]
	if len(e.searchState.Candidates) == 0 || e.searchState.SelectedIdx < 0 {
		e.searchState.SelectedIdx = 0
	} else if e.searchState.SelectedIdx >= len(e.searchState.Candidates) {
		e.searchState.SelectedIdx = len(e.searchState.Candidates) - 1
	}
}

func fetchManualSearchCandidates(ctx context.Context, svc *serviceBundle, target osd.SearchTarget, kw string, zh bool) ([]osd.SearchCandidate, string) {
	if target == osd.SearchTargetBangumi {
		var res []bangumi.Candidate
		var err error
		if sid, parseErr := strconv.ParseInt(kw, 10, 64); parseErr == nil && sid > 0 {
			var subj *bangumi.Candidate
			subj, err = svc.catalog.GetSubject(ctx, sid)
			if err == nil && subj != nil {
				res = []bangumi.Candidate{*subj}
			}
		} else if extCat, ok := svc.catalog.(bangumi.ExtendedCatalog); ok {
			res, err = extCat.SearchWithTypes(ctx, kw, 20, []int{2, 6})
		} else {
			res, err = svc.catalog.Search(ctx, kw, 20)
		}
		if err != nil {
			return nil, formatBangumiUserError(err, zh)
		}
		cands := make([]osd.SearchCandidate, 0, len(res))
		for _, r := range res {
			sub := fmt.Sprintf("bgm#%d", r.SubjectID)
			if r.Date != nil {
				sub += " · " + *r.Date
			}
			cands = append(cands, osd.SearchCandidate{ID: r.SubjectID, Title: r.Title, Subtitle: sub})
		}
		return cands, ""
	}
	res, err := svc.dandan.SearchAnime(ctx, kw)
	if err != nil {
		if friendly, ok := dandan.FormatUserError(err, zh); ok {
			return nil, friendly
		}
		return nil, formatNetworkErrorText(err, false, zh)
	}
	cands := make([]osd.SearchCandidate, 0, len(res))
	for _, a := range res {
		cands = append(cands, osd.SearchCandidate{ID: a.AnimeID, Title: a.AnimeTitle, Subtitle: a.Type})
	}
	return cands, ""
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
		cands, serr := fetchManualSearchCandidates(fctx, svc, target, kw, zh)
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

type manualDanmakuBindResult struct {
	entries            []dandan.CommentEntry
	episodeID          int64
	animeID            int64
	animeTitle         string
	episodeTitle       string
	linkedURL          string
	autoBangumiCleared bool
}

func enrichManualDanmakuMetadata(ctx context.Context, svc *serviceBundle, animeID, epID int64, animeTitle, cleanEpNum, epTitle, linkedURL string) (string, string, string, string) {
	if animeID <= 0 || (linkedURL != "" && cleanEpNum != "" && strings.TrimSpace(animeTitle) != "") {
		return animeTitle, cleanEpNum, epTitle, linkedURL
	}
	bgm, berr := svc.dandan.Bangumi(ctx, animeID)
	if berr != nil || bgm == nil {
		return animeTitle, cleanEpNum, epTitle, linkedURL
	}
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
	return animeTitle, cleanEpNum, epTitle, linkedURL
}

func persistManualDanmakuCache(cache *bangumi.LocalCache, ck string, mctx mediaPipelineContext, animeID, epID int64, animeTitle, cleanEpNum, epTitle string) bool {
	if cache == nil {
		return false
	}
	if ck != "" {
		cache.SaveManualDanmaku(ck, bangumi.ManualDanmakuEntry{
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
		cache.SaveFolderDanmaku(mctx.folderCacheKey, bangumi.FolderDanmakuBinding{
			AnimeID:         animeID,
			AnimeTitle:      animeTitle,
			EpisodeOffset:   localNum - pickedNum,
			MediaForm:       string(mctx.signals.MediaFormHint),
			SampleFileTitle: extract.ParseMediaIdentitySignals(mctx.signals.FileName, "", nil).SeriesRoot,
			Manual:          true,
		}, 0)
	}
	epAuto := cache.ClearAttributionIfAuto(ck)
	folderAuto := cache.ClearFolderConsensusIfAuto(mctx.folderCacheKey)
	return epAuto && folderAuto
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
	animeTitle, cleanEpNum, epTitle, linkedURL = enrichManualDanmakuMetadata(ctx, svc, animeID, epID, animeTitle, cleanEpNum, epTitle, linkedURL)
	autoBangumiCleared := persistManualDanmakuCache(svc.cache, ck, mctx, animeID, epID, animeTitle, cleanEpNum, epTitle)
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

func findRescueDanmakuAnimeID(animes []dandan.AnimeSummary, mctx mediaPipelineContext, targetSubjID int64, targetTitle string) int64 {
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
	if pickedAnimeID > 0 {
		return pickedAnimeID
	}
	conv := make([]match.Anime, len(animes))
	for i, a := range animes {
		conv[i] = match.Anime{AnimeID: a.AnimeID, AnimeTitle: a.AnimeTitle, Type: a.Type}
	}
	if sel := match.SelectAnimeForFileNameSearchDetailed(conv, mctx.seasonHint, mctx.signals.ArcSubtitle, mctx.signals.MediaFormHint, targetTitle, mctx.signals.PartHint); sel != nil {
		return sel.Anime.AnimeID
	}
	return 0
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
		pickedAnimeID := findRescueDanmakuAnimeID(animes, mctx, targetSubjID, targetTitle)
		if pickedAnimeID <= 0 {
			return
		}
		bgmAnime, berr := svc.dandan.Bangumi(fctx, pickedAnimeID)
		if berr != nil || bgmAnime == nil || fctx.Err() != nil {
			return
		}
		eps := toMatchEpisodes(bgmAnime.Episodes)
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

type manualSelectContext struct {
	picked        osd.SearchCandidate
	gen           int64
	mediaPath     string
	mediaTitle    string
	safeMediaPath string
	ck            string
	hashTimeout   int
	zh            bool
	fctx          context.Context
	svc           *serviceBundle
}

func formatDandanErrorMessage(err error, zh bool) string {
	if friendly, ok := dandan.FormatUserError(err, zh); ok {
		return friendly
	}
	return err.Error()
}

func (e *Engine) confirmManualBangumiSelection(ctx context.Context, sc manualSelectContext) {
	subjectID := sc.picked.ID
	e.manualAttrEpoch++
	attrEpoch := e.manualAttrEpoch
	e.closeHUD(ctx)
	e.commentsState.Loading = true
	go func() {
		ck := sc.ck
		if ck == sc.safeMediaPath && sc.mediaPath != "" {
			ck, _, _ = stableCacheKeyForPath(sc.fctx, sc.mediaPath, sc.hashTimeout)
		}
		mctx := buildMediaPipelineContext(sc.mediaPath, sc.mediaTitle)
		sigCopy := mctx.signals
		attrib := sc.svc.resolver.Resolve(sc.fctx, bangumi.AttributionRequest{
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
			th, err = sc.svc.comments.GetEpisodeComments(sc.fctx, *attrib.EpisodeID)
			if err != nil {
				lerr = formatBangumiUserError(err, sc.zh)
			}
		}
		if sc.fctx.Err() != nil {
			return
		}
		e.sendAsync(sc.fctx, asyncMsg{
			gen: sc.gen,
			fn: func() {
				if e.cacheKey == sc.safeMediaPath {
					e.cacheKey = ck
				}
				if e.manualAttrEpoch != attrEpoch {
					return
				}
				noConflict := false
				e.applyAttributionState(attrib, th, lerr, true, &noConflict)
				e.openCommentsHUD(ctx)
				e.showToast(ctx, pickLocaleText(e.isZh(), "已绑定 Bangumi: ", "Linked Bangumi: ")+sc.picked.Title)
				e.notifyObserver("anime.comments")
				// Bidirectional linkage (Bangumi -> Dandanplay)
				e.rescueDanmakuFromBangumiAsync(ctx, sc.fctx, sc.gen, mctx, subjectID, sc.picked.Title)
			},
		})
	}()
}

func (e *Engine) confirmManualEpisodeSelection(ctx context.Context, sc manualSelectContext) {
	ep := *sc.picked.Episode
	animeTitle := e.searchState.PickedAnime.Title
	animeID := e.searchState.PickedAnime.ID
	e.manualDanmakuEpoch++
	dmEpoch := e.manualDanmakuEpoch
	e.closeHUD(ctx)
	go func() {
		ck := sc.ck
		if ck == sc.safeMediaPath && sc.mediaPath != "" {
			ck, _, _ = stableCacheKeyForPath(sc.fctx, sc.mediaPath, sc.hashTimeout)
		}
		mctx := buildMediaPipelineContext(sc.mediaPath, sc.mediaTitle)
		bindRes, err := e.bindManualDanmakuEpisode(sc.fctx, sc.svc, ck, mctx, animeID, animeTitle, ep.EpisodeID, ep.EpisodeNumber, ep.EpisodeTitle, "")
		if sc.fctx.Err() != nil {
			return
		}
		e.sendAsync(sc.fctx, asyncMsg{
			gen: sc.gen,
			fn: func() {
				if e.manualDanmakuEpoch != dmEpoch {
					return
				}
				if err != nil {
					e.showToast(ctx, pickLocaleText(e.isZh(), "弹幕拉取失败: ", "Failed to fetch danmaku: ")+formatDandanErrorMessage(err, e.isZh()))
					return
				}
				e.applyManualDanmakuBindLocked(ctx, bindRes, sc.safeMediaPath, ck)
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
}

func buildEpisodeSearchCandidates(episodes []dandan.Episode, zh bool) []osd.SearchCandidate {
	epCands := make([]osd.SearchCandidate, 0, len(episodes))
	for i := range episodes {
		ep := episodes[i]
		epCopy := ep
		epCands = append(epCands, osd.SearchCandidate{
			ID:      ep.EpisodeID,
			Title:   fmt.Sprintf(pickLocaleText(zh, "第%s话 %s", "EP %s %s"), ep.EpisodeNumber, ep.EpisodeTitle),
			Episode: &epCopy,
		})
	}
	return epCands
}

func (e *Engine) applyManualAnimeAutoBindAsync(ctx context.Context, sc manualSelectContext, ck string, mctx mediaPipelineContext, bgmAnime *dandan.BangumiAnime, located *match.Episode, dmEpoch int64) {
	epNum := ""
	if located.EpisodeNumber != nil {
		epNum = *located.EpisodeNumber
	}
	bindRes, cerr := e.bindManualDanmakuEpisode(sc.fctx, sc.svc, ck, mctx, bgmAnime.AnimeID, bgmAnime.AnimeTitle, located.EpisodeID, epNum, located.EpisodeTitle, bgmAnime.BangumiURL)
	if sc.fctx.Err() != nil {
		return
	}
	e.sendAsync(sc.fctx, asyncMsg{
		gen: sc.gen,
		fn: func() {
			if e.manualDanmakuEpoch != dmEpoch {
				return
			}
			e.searchState.Loading = false
			if cerr != nil {
				e.showToast(ctx, pickLocaleText(e.isZh(), "弹幕拉取失败: ", "Failed to fetch danmaku: ")+formatDandanErrorMessage(cerr, e.isZh()))
				return
			}
			e.closeHUD(ctx)
			e.applyManualDanmakuBindLocked(ctx, bindRes, sc.safeMediaPath, ck)
			e.showToast(ctx, fmt.Sprintf(pickLocaleText(e.isZh(), "手动匹配成功 (%d 条弹幕)", "Matched danmaku (%d items)"), len(bindRes.entries)))
			if bindRes.autoBangumiCleared {
				e.notifyObserver("anime.comments")
			} else {
				e.notifyObserver("anime.state")
			}
			e.notifyObserver("anime.schema")
		},
	})
}

func formatManualEpisodesLoadError(err error, zh bool) string {
	if err == nil {
		return pickLocaleText(zh, "获取分集失败", "Failed to load episodes")
	}
	if friendly, ok := dandan.FormatUserError(err, zh); ok {
		return friendly
	}
	return fmt.Sprintf(pickLocaleText(zh, "获取分集失败: %s", "Failed to load episodes: %s"), formatNetworkErrorText(err, false, zh))
}

func (e *Engine) applyManualEpisodesPickStateLocked(ctx context.Context, picked osd.SearchCandidate, epCands []osd.SearchCandidate, dmEpoch, searchEpoch int64) {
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
}

func (e *Engine) confirmManualAnimeSelection(ctx context.Context, sc manualSelectContext) {
	e.searchState.Loading = true
	e.renderHUD(ctx)
	e.manualDanmakuEpoch++
	dmEpoch := e.manualDanmakuEpoch
	searchEpoch := e.searchEpoch
	go func() {
		ck := sc.ck
		if ck == sc.safeMediaPath && sc.mediaPath != "" {
			ck, _, _ = stableCacheKeyForPath(sc.fctx, sc.mediaPath, sc.hashTimeout)
		}
		bgmAnime, err := sc.svc.dandan.Bangumi(sc.fctx, sc.picked.ID)
		if sc.fctx.Err() != nil {
			return
		}
		if err != nil || bgmAnime == nil {
			errMsg := formatManualEpisodesLoadError(err, sc.zh)
			e.sendAsync(sc.fctx, asyncMsg{
				gen: sc.gen,
				fn: func() {
					if e.manualDanmakuEpoch == dmEpoch && e.searchEpoch == searchEpoch && e.hudMode == osd.HUDManualMatch {
						e.searchState.Loading = false
						e.searchState.ErrorText = errMsg
						e.renderHUD(ctx)
					}
				},
			})
			return
		}
		mctx := buildMediaPipelineContext(sc.mediaPath, sc.mediaTitle)
		located := match.LocateEpisodeWithHints(toMatchEpisodes(bgmAnime.Episodes), mctx.fileName, mctx.epHint, nil, 0, false, true, mctx.signals.SiblingMinEpisode, mctx.signals.IsSpecial, mctx.signals.SpecialIndex, mctx.signals.EpisodeDecimalHint)
		if located != nil {
			e.applyManualAnimeAutoBindAsync(ctx, sc, ck, mctx, bgmAnime, located, dmEpoch)
			return
		}
		// Present ALL episodes with full pagination (eliminating 8-episode truncation)
		epCands := buildEpisodeSearchCandidates(bgmAnime.Episodes, sc.zh)
		if sc.fctx.Err() != nil {
			return
		}
		e.sendAsync(sc.fctx, asyncMsg{
			gen: sc.gen,
			fn: func() {
				e.applyManualEpisodesPickStateLocked(ctx, sc.picked, epCands, dmEpoch, searchEpoch)
			},
		})
	}()
}

func (e *Engine) confirmManualSelection(ctx context.Context) {
	if e.searchState.SelectedIdx < 0 || e.searchState.SelectedIdx >= len(e.searchState.Candidates) {
		return
	}
	e.searchEpoch++
	sc := manualSelectContext{
		picked:        e.searchState.Candidates[e.searchState.SelectedIdx],
		gen:           e.fileGen,
		mediaPath:     e.currentPath,
		mediaTitle:    e.mediaTitle,
		safeMediaPath: SanitizeURLForStorage(e.currentPath),
		ck:            e.cacheKey,
		hashTimeout:   e.cfg.HashTimeoutMillis,
		zh:            e.isZh(),
		fctx:          e.activeFileCtx(ctx),
		svc:           e.svc(),
	}
	if e.searchState.Target == osd.SearchTargetBangumi {
		e.confirmManualBangumiSelection(ctx, sc)
		return
	}
	if e.searchState.PickingEpisodes && sc.picked.Episode != nil && e.searchState.PickedAnime != nil {
		e.confirmManualEpisodeSelection(ctx, sc)
		return
	}
	e.confirmManualAnimeSelection(ctx, sc)
}
