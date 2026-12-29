package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
)

type ReplyPayload struct {
	ID        string           `json:"id"`
	Author    string           `json:"author"`
	CreatedAt int64            `json:"createdAt"`
	Content   bangumi.RichText `json:"content"`
}

type ThreadPayload struct {
	ID            string           `json:"id"`
	Author        string           `json:"author"`
	CreatedAt     int64            `json:"createdAt"`
	Content       bangumi.RichText `json:"content"`
	Replies       []ReplyPayload   `json:"replies"`
	ReactionCount int              `json:"reactionCount"`
}

type CommentsSnapshot struct {
	Status       string          `json:"status"` // loading | ready | unmatched | conflict | error
	Error        string          `json:"error,omitempty"`
	SubjectID    int64           `json:"subjectId,omitempty"`
	SubjectTitle string          `json:"subjectTitle,omitempty"`
	EpisodeID    int64           `json:"episodeId,omitempty"`
	EpisodeTitle string          `json:"episodeTitle,omitempty"`
	EpisodeSort  *int            `json:"episodeSort,omitempty"`
	SortMode     string          `json:"sortMode"`
	Total        int             `json:"total"`
	Threads      []ThreadPayload `json:"threads"`
}

type ReviewSummaryPayload struct {
	ID        string `json:"id"`
	Author    string `json:"author"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Replies   int    `json:"replies"`
	UpdatedAt int64  `json:"updatedAt"`
}

type ReviewsSnapshot struct {
	Status       string                 `json:"status"` // loading | ready | unmatched | conflict | error
	Error        string                 `json:"error,omitempty"`
	SubjectTitle string                 `json:"subjectTitle,omitempty"`
	Total        int                    `json:"total"`
	NextCursor   string                 `json:"nextCursor,omitempty"`
	Reviews      []ReviewSummaryPayload `json:"reviews"`
}

type ReviewDetailPayload struct {
	ID       string           `json:"id"`
	Title    string           `json:"title"`
	Author   string           `json:"author"`
	Content  bangumi.RichText `json:"content"`
	Comments []ReplyPayload   `json:"comments"`
}

type MatchSearchItem struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
}

type MatchEpisodeItem struct {
	EpisodeID     int64  `json:"episodeId"`
	EpisodeNumber string `json:"episodeNumber"`
	EpisodeTitle  string `json:"episodeTitle"`
}

type MatchSelectRequest struct {
	Target       string `json:"target"` // "bangumi" | "danmaku"
	SubjectID    int64  `json:"subjectId,omitempty"`
	AnimeID      int64  `json:"animeId,omitempty"`
	AnimeTitle   string `json:"animeTitle,omitempty"`
	EpisodeID    int64  `json:"episodeId,omitempty"`
	EpisodeNum   string `json:"episodeNumber,omitempty"`
	EpisodeTitle string `json:"episodeTitle,omitempty"`
}

func toRepliesPayload(in []bangumi.EpisodeReply) []ReplyPayload {
	out := make([]ReplyPayload, 0, len(in))
	for _, r := range in {
		out = append(out, ReplyPayload{
			ID:        strconv.FormatInt(r.ID, 10),
			Author:    r.Author,
			CreatedAt: r.CreatedAt,
			Content:   r.Content,
		})
	}
	return out
}

func sortThreadsCopy(in []bangumi.EpisodeCommentThread, mode string) []bangumi.EpisodeCommentThread {
	out := append([]bangumi.EpisodeCommentThread(nil), in...)
	switch mode {
	case "hot":
		sort.SliceStable(out, func(i, j int) bool {
			si := out[i].ReactionCount + len(out[i].Replies)*2
			sj := out[j].ReactionCount + len(out[j].Replies)*2
			if si != sj {
				return si > sj
			}
			return out[i].CreatedAt > out[j].CreatedAt
		})
	case "latest":
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].CreatedAt > out[j].CreatedAt
		})
	}
	return out
}

func (e *Engine) buildCommentsSnapshotLocked(ctx context.Context, sortMode string, forceRefresh bool) CommentsSnapshot {
	runCtx := e.runCtx
	if runCtx == nil {
		runCtx = ctx
	}
	if e.currentPath != "" && !e.commentsState.Loading && (forceRefresh || (e.commentsState.SubjectID == nil && !e.commentsState.Conflict && e.commentsState.ErrorText == "")) {
		e.reloadCommentsAttribution(runCtx)
	}

	var status string
	switch {
	case e.commentsState.Loading:
		status = "loading"
	case e.commentsState.ErrorText != "":
		status = "error"
	case e.commentsState.Conflict:
		status = "conflict"
	case e.commentsState.SubjectID != nil && *e.commentsState.SubjectID > 0:
		status = "ready"
	default:
		status = "unmatched"
	}

	srcThreads := e.rawThreads
	if len(srcThreads) == 0 {
		srcThreads = e.commentsState.Threads
	}
	sorted := sortThreadsCopy(srcThreads, sortMode)
	threads := make([]ThreadPayload, 0, len(sorted))
	for _, th := range sorted {
		threads = append(threads, ThreadPayload{
			ID:            strconv.FormatInt(th.ID, 10),
			Author:        th.Author,
			CreatedAt:     th.CreatedAt,
			Content:       th.Content,
			Replies:       toRepliesPayload(th.Replies),
			ReactionCount: th.ReactionCount,
		})
	}

	var subjID, epID int64
	if e.commentsState.SubjectID != nil {
		subjID = *e.commentsState.SubjectID
	}
	if e.commentsState.EpisodeID != nil {
		epID = *e.commentsState.EpisodeID
	}
	return CommentsSnapshot{
		Status:       status,
		Error:        e.commentsState.ErrorText,
		SubjectID:    subjID,
		SubjectTitle: e.commentsState.SubjectTitle,
		EpisodeID:    epID,
		EpisodeTitle: e.commentsState.EpisodeTitle,
		EpisodeSort:  e.commentsState.EpisodeSort,
		SortMode:     sortMode,
		Total:        len(threads),
		Threads:      threads,
	}
}

// GetCommentsOrTriggerLazyLoad explicitly triggers Bangumi lazy attribution if needed
// and returns a 5-state snapshot with typed RichText ASTs and string IDs.
func (e *Engine) GetCommentsOrTriggerLazyLoad(ctx context.Context, sortMode string, forceRefresh bool) (CommentsSnapshot, error) {
	if e.offline {
		return CommentsSnapshot{}, ErrOfflineAdminOnly
	}
	if sortMode != "hot" && sortMode != "latest" {
		sortMode = "default"
	}
	var out CommentsSnapshot
	err := e.runSync(ctx, func() {
		out = e.buildCommentsSnapshotLocked(ctx, sortMode, forceRefresh)
	})
	return out, err
}

type reviewsQueryState struct {
	sid          int64
	subjectTitle string
	status       string
	errText      string
	cachedPage   []bangumi.SubjectReviewSummary
	cachedTotal  int
}

func (e *Engine) snapshotReviewsQueryStateLocked(ctx context.Context, offset, pageSize int) reviewsQueryState {
	runCtx := e.runCtx
	if runCtx == nil {
		runCtx = ctx
	}
	if e.currentPath != "" && e.commentsState.SubjectID == nil && !e.commentsState.Loading && !e.commentsState.Conflict {
		e.reloadCommentsAttribution(runCtx)
	}
	qs := reviewsQueryState{
		subjectTitle: e.commentsState.SubjectTitle,
		errText:      e.commentsState.ErrorText,
	}
	if e.commentsState.SubjectID != nil && *e.commentsState.SubjectID > 0 {
		qs.sid = *e.commentsState.SubjectID
		qs.status = "ready"
		if offset == 0 && len(e.commentsState.Reviews) > 0 {
			end := min(pageSize, len(e.commentsState.Reviews))
			qs.cachedPage = append([]bangumi.SubjectReviewSummary(nil), e.commentsState.Reviews[:end]...)
			qs.cachedTotal = e.commentsState.ReviewTotal
		}
		return qs
	}
	switch {
	case e.commentsState.Loading:
		qs.status = "loading"
	case e.commentsState.ErrorText != "":
		qs.status = "error"
	case e.commentsState.Conflict:
		qs.status = "conflict"
	default:
		qs.status = "unmatched"
	}
	return qs
}

// GetReviewsPage implements stateless cursor-based pagination safe for multiple concurrent Companion devices.
func (e *Engine) GetReviewsPage(ctx context.Context, cursor string) (ReviewsSnapshot, error) {
	if e.offline {
		return ReviewsSnapshot{}, ErrOfflineAdminOnly
	}
	const pageSize = 20
	offset := 0
	if c := strings.TrimSpace(cursor); c != "" {
		if n, perr := strconv.Atoi(c); perr == nil && n >= 0 {
			offset = n
		}
	}

	var qs reviewsQueryState
	if err := e.runSync(ctx, func() {
		qs = e.snapshotReviewsQueryStateLocked(ctx, offset, pageSize)
	}); err != nil {
		return ReviewsSnapshot{}, err
	}
	if qs.status != "ready" || qs.sid <= 0 {
		return ReviewsSnapshot{
			Status:       qs.status,
			Error:        qs.errText,
			SubjectTitle: qs.subjectTitle,
		}, nil
	}

	pageItems := qs.cachedPage
	total := qs.cachedTotal
	if len(pageItems) == 0 {
		svc := e.svc()
		fetched, fetchedTotal, ferr := svc.comments.GetSubjectReviews(ctx, qs.sid, pageSize, offset)
		if ferr != nil {
			//nolint:nilerr // upstream fetch error is returned inside ReviewsSnapshot.Status/Error
			return ReviewsSnapshot{
				Status:       "error",
				Error:        ferr.Error(),
				SubjectTitle: qs.subjectTitle,
			}, nil
		}
		pageItems = fetched
		total = fetchedTotal
		if offset == 0 {
			_ = e.runSync(ctx, func() {
				if e.commentsState.SubjectID != nil && *e.commentsState.SubjectID == qs.sid && len(e.commentsState.Reviews) == 0 {
					e.commentsState.Reviews = append([]bangumi.SubjectReviewSummary(nil), fetched...)
					e.commentsState.ReviewTotal = fetchedTotal
				}
			})
		}
	}

	revs := make([]ReviewSummaryPayload, 0, len(pageItems))
	for _, r := range pageItems {
		revs = append(revs, ReviewSummaryPayload{
			ID:        strconv.FormatInt(r.BlogID, 10),
			Author:    r.Author,
			Title:     r.Title,
			Summary:   r.Summary,
			Replies:   r.Replies,
			UpdatedAt: r.UpdatedAt,
		})
	}
	nextCursor := ""
	if len(revs) > 0 && offset+len(revs) < total {
		nextCursor = strconv.Itoa(offset + len(revs))
	}
	return ReviewsSnapshot{
		Status:       "ready",
		SubjectTitle: qs.subjectTitle,
		Total:        total,
		NextCursor:   nextCursor,
		Reviews:      revs,
	}, nil
}

func (e *Engine) GetReviewDetailByID(ctx context.Context, blogID int64) (*ReviewDetailPayload, error) {
	if e.offline {
		return nil, ErrOfflineAdminOnly
	}
	if blogID <= 0 {
		return nil, errors.New("invalid blogId")
	}
	svc := e.svc()
	detail, err := svc.comments.GetReviewDetail(ctx, blogID)
	if err != nil {
		return nil, err
	}
	if detail == nil {
		return nil, errors.New("review not found")
	}
	return &ReviewDetailPayload{
		ID:       strconv.FormatInt(detail.BlogID, 10),
		Title:    detail.Title,
		Author:   detail.Author,
		Content:  detail.Content,
		Comments: toRepliesPayload(detail.Comments),
	}, nil
}

func searchBangumiSubjects(ctx context.Context, catalog bangumi.Catalog, kw string) ([]MatchSearchItem, error) {
	var res []bangumi.Candidate
	var err error
	if sid, perr := strconv.ParseInt(kw, 10, 64); perr == nil && sid > 0 {
		var subj *bangumi.Candidate
		subj, err = catalog.GetSubject(ctx, sid)
		if err == nil && subj != nil {
			res = []bangumi.Candidate{*subj}
		}
	} else if extCat, ok := catalog.(bangumi.ExtendedCatalog); ok {
		res, err = extCat.SearchWithTypes(ctx, kw, 20, []int{2, 6})
	} else {
		res, err = catalog.Search(ctx, kw, 20)
	}
	if err != nil {
		return nil, err
	}
	out := make([]MatchSearchItem, 0, len(res))
	for _, r := range res {
		sub := fmt.Sprintf("bgm#%d", r.SubjectID)
		if r.Date != nil && *r.Date != "" {
			sub += " · " + *r.Date
		}
		out = append(out, MatchSearchItem{ID: r.SubjectID, Title: r.Title, Subtitle: sub})
	}
	return out, nil
}

// SearchMatch searches Bangumi subjects or Dandanplay anime entries for Companion browser drill-down.
func (e *Engine) SearchMatch(ctx context.Context, target, keyword string) ([]MatchSearchItem, error) {
	if e.offline {
		return nil, ErrOfflineAdminOnly
	}
	kw := strings.TrimSpace(keyword)
	if kw == "" {
		return nil, errors.New("empty search keyword")
	}
	svc := e.svc()
	if target == "bangumi" {
		return searchBangumiSubjects(ctx, svc.catalog, kw)
	}
	res, err := svc.dandan.SearchAnime(ctx, kw)
	if err != nil {
		return nil, err
	}
	out := make([]MatchSearchItem, 0, len(res))
	for _, a := range res {
		out = append(out, MatchSearchItem{ID: a.AnimeID, Title: a.AnimeTitle, Subtitle: a.Type})
	}
	return out, nil
}

// ListMatchEpisodes returns episodes for a Dandanplay anime entry (level 2 of browser drill-down).
func (e *Engine) ListMatchEpisodes(ctx context.Context, animeID int64) (string, []MatchEpisodeItem, error) {
	if e.offline {
		return "", nil, ErrOfflineAdminOnly
	}
	if animeID <= 0 {
		return "", nil, errors.New("invalid animeId")
	}
	svc := e.svc()
	bgmAnime, err := svc.dandan.Bangumi(ctx, animeID)
	if err != nil {
		return "", nil, err
	}
	if bgmAnime == nil {
		return "", nil, errors.New("anime not found")
	}
	eps := make([]MatchEpisodeItem, 0, len(bgmAnime.Episodes))
	for _, ep := range bgmAnime.Episodes {
		eps = append(eps, MatchEpisodeItem{
			EpisodeID:     ep.EpisodeID,
			EpisodeNumber: ep.EpisodeNumber,
			EpisodeTitle:  ep.EpisodeTitle,
		})
	}
	return bgmAnime.AnimeTitle, eps, nil
}

func (e *Engine) selectBangumiMatch(ctx context.Context, svc *serviceBundle, req MatchSelectRequest, safeMediaPath, ck string, gen int64, mctx mediaPipelineContext) (LiveStateSnapshot, error) {
	if req.SubjectID <= 0 {
		return LiveStateSnapshot{}, errors.New("invalid subjectId")
	}
	subjID := req.SubjectID
	sigCopy := mctx.signals
	attrib := svc.resolver.Resolve(ctx, bangumi.AttributionRequest{
		CacheKey:        ck,
		FileName:        mctx.fileName,
		EpisodeHint:     mctx.epHint,
		SeasonHint:      mctx.seasonHint,
		ManualSubjectID: &subjID,
		Signals:         &sigCopy,
		FolderCacheKey:  mctx.folderCacheKey,
	})
	var th []bangumi.EpisodeCommentThread
	var lerr string
	if attrib.EpisodeID != nil && *attrib.EpisodeID > 0 {
		loaded, err := svc.comments.GetEpisodeComments(ctx, *attrib.EpisodeID)
		if err != nil {
			lerr = err.Error()
		} else {
			th = loaded
		}
	}
	var snap LiveStateSnapshot
	err := e.runSync(ctx, func() {
		if e.fileGen != gen {
			snap = e.buildLiveStateLocked()
			return
		}
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		e.manualAttrEpoch++
		if e.cacheKey == safeMediaPath && ck != "" {
			e.cacheKey = ck
		}
		noConflict := false
		e.applyAttributionState(attrib, th, lerr, true, &noConflict)
		// Bidirectional linkage (Bangumi -> Dandanplay): rescue danmaku identically to OSD
		rescueTitle := strings.TrimSpace(attrib.SubjectTitle)
		if rescueTitle == "" {
			rescueTitle = strings.TrimSpace(req.EpisodeTitle)
		}
		e.rescueDanmakuFromBangumiAsync(runCtx, e.activeFileCtx(runCtx), gen, mctx, subjID, rescueTitle)
		e.notifyObserver("anime.comments")
		e.notifyObserver("anime.schema")
		snap = e.buildLiveStateLocked()
	})
	return snap, err
}

func (e *Engine) selectDanmakuMatch(ctx context.Context, svc *serviceBundle, req MatchSelectRequest, safeMediaPath, ck string, gen int64, mctx mediaPipelineContext) (LiveStateSnapshot, error) {
	epID := req.EpisodeID
	epNum := req.EpisodeNum
	epTitle := req.EpisodeTitle
	animeTitle := req.AnimeTitle
	animeID := req.AnimeID
	var linkedURL string
	if epID <= 0 {
		if animeID <= 0 {
			return LiveStateSnapshot{}, errors.New("missing animeId or episodeId")
		}
		bgmAnime, err := svc.dandan.Bangumi(ctx, animeID)
		if err != nil || bgmAnime == nil {
			return LiveStateSnapshot{}, fmt.Errorf("failed to resolve anime episodes: %w", err)
		}
		animeTitle = bgmAnime.AnimeTitle
		linkedURL = bgmAnime.BangumiURL
		eps := make([]match.Episode, len(bgmAnime.Episodes))
		for i, ep := range bgmAnime.Episodes {
			num := ep.EpisodeNumber
			eps[i] = match.Episode{EpisodeID: ep.EpisodeID, EpisodeNumber: &num, EpisodeTitle: ep.EpisodeTitle}
		}
		loc := match.LocateEpisodeWithHints(eps, mctx.fileName, mctx.epHint, nil, 0, false, true, mctx.signals.SiblingMinEpisode, mctx.signals.IsSpecial, mctx.signals.SpecialIndex, mctx.signals.EpisodeDecimalHint)
		if loc == nil {
			return LiveStateSnapshot{}, errors.New("episode_pick_required")
		}
		epID = loc.EpisodeID
		if loc.EpisodeNumber != nil {
			epNum = *loc.EpisodeNumber
		}
		epTitle = loc.EpisodeTitle
	}
	bindRes, err := e.bindManualDanmakuEpisode(ctx, svc, ck, mctx, animeID, animeTitle, epID, epNum, epTitle, linkedURL)
	if err != nil {
		return LiveStateSnapshot{}, err
	}
	var snap LiveStateSnapshot
	rerr := e.runSync(ctx, func() {
		if e.fileGen != gen {
			snap = e.buildLiveStateLocked()
			return
		}
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		e.manualDanmakuEpoch++
		e.applyManualDanmakuBindLocked(runCtx, bindRes, safeMediaPath, ck)
		if bindRes.autoBangumiCleared {
			e.notifyObserver("anime.comments")
		} else {
			e.notifyObserver("anime.state")
		}
		e.notifyObserver("anime.schema")
		snap = e.buildLiveStateLocked()
	})
	return snap, rerr
}

// SelectMatch binds either a Bangumi subject or a Dandanplay anime/episode (updates match cache only; zero config writes).
func (e *Engine) SelectMatch(ctx context.Context, req MatchSelectRequest) (LiveStateSnapshot, error) {
	if e.offline {
		return LiveStateSnapshot{}, ErrOfflineAdminOnly
	}
	var mediaPath, mediaTitle, ck string
	var hashTimeout int
	var gen int64
	if err := e.runSync(ctx, func() {
		mediaPath = e.currentPath
		mediaTitle = e.mediaTitle
		ck = e.cacheKey
		hashTimeout = e.cfg.HashTimeoutMillis
		gen = e.fileGen
	}); err != nil {
		return LiveStateSnapshot{}, err
	}

	svc := e.svc()
	safeMediaPath := SanitizeURLForStorage(mediaPath)
	if ck == safeMediaPath && mediaPath != "" {
		ck, _, _ = stableCacheKeyForPath(ctx, mediaPath, hashTimeout)
	}
	mctx := buildMediaPipelineContext(mediaPath, mediaTitle)

	switch req.Target {
	case "bangumi":
		return e.selectBangumiMatch(ctx, svc, req, safeMediaPath, ck, gen, mctx)
	case "danmaku":
		return e.selectDanmakuMatch(ctx, svc, req, safeMediaPath, ck, gen, mctx)
	default:
		return LiveStateSnapshot{}, fmt.Errorf("unsupported match target %q", req.Target)
	}
}
