package bangumi

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
)

type AttributionSource string

const (
	AttribManualOverride AttributionSource = "MANUAL_OVERRIDE"
	AttribLocalCache     AttributionSource = "LOCAL_CACHE"
	AttribDandanBridge   AttributionSource = "DANDAN_BRIDGE"
	AttribFilenameSearch AttributionSource = "FILENAME_SEARCH"
	AttribNone           AttributionSource = "NONE"
)

const (
	maxHTTPBudget   = 8
	maxSearchQuery  = 3
	maxSequelHops   = 4
	earlyStopScore  = 130
	earlyStopMargin = 40
)

var reBangumiSubjectURL = regexp.MustCompile(`(?i)(?:bgm\.tv|bangumi\.tv|chii\.in)/subject/(\d+)`)

func ExtractBangumiSubjectIDFromURL(raw string) *int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if m := reBangumiSubjectURL.FindStringSubmatch(trimmed); len(m) >= 2 {
		if id, err := strconv.ParseInt(m[1], 10, 64); err == nil && id > 0 {
			return &id
		}
	}
	return nil
}

type AttributionRequest struct {
	CacheKey         string
	FileName         string
	DandanAnimeTitle string
	DandanAnimeID    int64
	DandanBangumiURL string
	EpisodeHint      *int
	SeasonHint       *int
	ManualSubjectID  *int64
	Signals          *extract.MediaIdentitySignals
	FolderCacheKey   string
}

type AttributionResult struct {
	SubjectID    *int64
	SubjectTitle string
	EpisodeID    *int64
	EpisodeTitle string
	EpisodeSort  *int
	Conflict     bool
	Candidates   []Candidate
	Source       AttributionSource
}

type StandaloneResolver struct {
	catalog  Catalog
	comments CommentProvider
	cache    *LocalCache
}

func NewStandaloneResolver(catalog Catalog, comments CommentProvider, cache *LocalCache) *StandaloneResolver {
	return &StandaloneResolver{catalog: catalog, comments: comments, cache: cache}
}

func canWriteFolderCache(folderKey string, signals *extract.MediaIdentitySignals, mediaForm extract.MediaFormHint, manual bool) bool {
	if strings.TrimSpace(folderKey) == "" || signals == nil {
		return false
	}
	if signals.IsGenericFolder || signals.IsHeterogeneousFolder {
		return false
	}
	if manual {
		return !signals.IsSpecial
	}
	if signals.IsSpecial {
		return false
	}
	if mediaForm == extract.FormMovie || signals.MediaFormHint == extract.FormMovie {
		return false
	}
	return signals.RegularSiblingCount >= 2 && signals.EpisodeHint != nil
}

func computeAutoCacheTTL(airDate *string, conflict bool) time.Duration {
	if conflict {
		return ShortAutoCacheTTL
	}
	if airDate == nil || len(strings.TrimSpace(*airDate)) < 10 {
		return DefaultAutoCacheTTL
	}
	parsed, err := time.Parse("2006-01-02", strings.TrimSpace(*airDate)[:10])
	if err != nil {
		return DefaultAutoCacheTTL
	}
	if time.Since(parsed) < 180*24*time.Hour {
		return ShortAutoCacheTTL
	}
	return DefaultAutoCacheTTL
}

func isNonSeriesForm(form extract.MediaFormHint) bool {
	return form == extract.FormMovie || form == extract.FormOVA || form == extract.FormSP
}

func hasFolderFileTitleConflict(signals *extract.MediaIdentitySignals, cachedTitle, sampleFileTitle string) bool {
	fileOnly := extract.ParseMediaIdentitySignals(signals.FileName, "", nil)
	fileTitle := strings.TrimSpace(fileOnly.SeriesRoot)
	if fileTitle == "" {
		return false
	}
	overlapCached := hasTitleOverlap(fileTitle, cachedTitle)
	overlapRoot := hasTitleOverlap(fileTitle, signals.SeriesRoot)
	overlapSample := strings.TrimSpace(sampleFileTitle) != "" && hasTitleOverlap(fileTitle, sampleFileTitle)
	if overlapCached || overlapRoot || overlapSample {
		return false
	}
	if !isPureLatinTitle(fileTitle) {
		return true
	}
	return (strings.TrimSpace(sampleFileTitle) != "" && isPureLatinTitle(sampleFileTitle)) ||
		(strings.TrimSpace(cachedTitle) != "" && isPureLatinTitle(cachedTitle)) ||
		(strings.TrimSpace(signals.SeriesRoot) != "" && isPureLatinTitle(signals.SeriesRoot))
}

// CanWriteFolderDanmakuBinding enforces strict anti-poisoning rules for folder-level danmaku propagation.
func CanWriteFolderDanmakuBinding(folderKey string, signals *extract.MediaIdentitySignals, pickedNum, localNum int) bool {
	if strings.TrimSpace(folderKey) == "" || signals == nil {
		return false
	}
	if signals.IsGenericFolder || signals.IsHeterogeneousFolder || signals.IsSpecial {
		return false
	}
	if isNonSeriesForm(signals.MediaFormHint) {
		return false
	}
	return pickedNum > 0 && localNum > 0
}

// ShouldUseFolderDanmakuBinding checks whether a cached folder danmaku binding is safe to apply to signals.
func ShouldUseFolderDanmakuBinding(binding FolderDanmakuBinding, signals *extract.MediaIdentitySignals) bool {
	if signals == nil || signals.IsGenericFolder || signals.IsHeterogeneousFolder || signals.IsSpecial {
		return false
	}
	if isNonSeriesForm(signals.MediaFormHint) {
		return false
	}
	if isNonSeriesForm(extract.MediaFormHint(binding.MediaForm)) && signals.MediaFormHint == extract.FormTV {
		return false
	}
	return !hasFolderFileTitleConflict(signals, binding.AnimeTitle, binding.SampleFileTitle)
}

func shouldUseFolderEntry(entry FolderConsensusEntry, signals *extract.MediaIdentitySignals) bool {
	if signals == nil || signals.IsGenericFolder || signals.IsHeterogeneousFolder {
		return false
	}
	cachedForm := extract.MediaFormHint(entry.MediaForm)
	curForm := signals.MediaFormHint
	if cachedForm == extract.FormTV && isNonSeriesForm(curForm) {
		return false
	}
	if isNonSeriesForm(cachedForm) && curForm == extract.FormTV {
		return false
	}
	if cachedForm == extract.FormMovie && signals.EpisodeHint != nil && signals.RegularSiblingCount >= 3 {
		return false
	}
	return !hasFolderFileTitleConflict(signals, entry.Title, entry.SampleFileTitle)
}

func extractSampleFileTitle(signals *extract.MediaIdentitySignals) string {
	if signals == nil || strings.TrimSpace(signals.FileName) == "" {
		return ""
	}
	return extract.ParseMediaIdentitySignals(signals.FileName, "", nil).SeriesRoot
}

func isPureLatinTitle(raw string) bool {
	return isPureASCIILatinOrDigit(normalizeTitle(raw))
}

func (r *StandaloneResolver) isAutoCacheTypeCompatible(
	ctx context.Context,
	cachedSubjectType int,
	subjectID int64,
	allowedTypes []int,
	budget *httpBudget,
	onBackfill func(int),
	onEvict func(),
) bool {
	if cachedSubjectType > 0 {
		if containsInt(allowedTypes, cachedSubjectType) {
			return true
		}
		if onEvict != nil {
			onEvict()
		}
		return false
	}
	if containsInt(allowedTypes, 2) {
		return true
	}
	if r.catalog == nil || !budget.spend() {
		return false
	}
	subj, err := r.catalog.GetSubject(ctx, subjectID)
	budget.markErr(err)
	if err != nil {
		return false
	}
	if subj != nil && subj.Type != nil && containsInt(allowedTypes, *subj.Type) {
		if onBackfill != nil {
			onBackfill(*subj.Type)
		}
		return true
	}
	if onEvict != nil {
		onEvict()
	}
	return false
}

func (r *StandaloneResolver) saveFolderConsensusEntry(req AttributionRequest, subj *Candidate, sid int64, title string, manual bool, ttl time.Duration) {
	form := inferMediaForm(subj, req.Signals)
	if !canWriteFolderCache(req.FolderCacheKey, req.Signals, form, manual) {
		return
	}
	entry := FolderConsensusEntry{
		SubjectID:       sid,
		Title:           title,
		MediaForm:       string(form),
		DandanAnimeID:   req.DandanAnimeID,
		SampleFileTitle: extractSampleFileTitle(req.Signals),
		SubjectType:     subjectTypeValue(subj),
		Manual:          manual,
	}
	if manual {
		r.cache.SaveFolderConsensus(req.FolderCacheKey, entry)
		return
	}
	r.cache.SaveFolderConsensusWithTTL(req.FolderCacheKey, entry, ttl)
}

func (r *StandaloneResolver) saveAutoAttribution(req AttributionRequest, subj *Candidate, sid int64, title string, conflict bool) {
	if r.cache == nil {
		return
	}
	var airDate *string
	if subj != nil {
		airDate = subj.Date
	}
	ttl := computeAutoCacheTTL(airDate, conflict)
	if req.CacheKey != "" {
		r.cache.SaveAttributionWithTTL(req.CacheKey, sid, title, subjectTypeValue(subj), false, ttl)
	}
	r.saveFolderConsensusEntry(req, subj, sid, title, false, ttl)
}

func (r *StandaloneResolver) resolveManualOverride(ctx context.Context, p resolveParams, budget *httpBudget) AttributionResult {
	sid := *p.req.ManualSubjectID
	var subj *Candidate
	var chosenTitle string
	if r.catalog != nil && budget.spend() {
		s, err := r.catalog.GetSubject(ctx, sid)
		budget.markErr(err)
		if err == nil && s != nil {
			subj = s
			chosenTitle = s.Title
		}
	}
	if r.cache != nil {
		r.cache.SaveAttributionWithType(p.req.CacheKey, sid, chosenTitle, subjectTypeValue(subj), true)
		r.saveFolderConsensusEntry(p.req, subj, sid, chosenTitle, true, 0)
	}
	epID, epTitle, epSort, epConflict := r.resolveEpisode(ctx, sid, p.epQuery, p.siblingMinEp, p.epOpts, budget)
	return AttributionResult{
		SubjectID:    &sid,
		SubjectTitle: chosenTitle,
		EpisodeID:    epID,
		EpisodeTitle: epTitle,
		EpisodeSort:  epSort,
		Conflict:     epConflict,
		Source:       AttribManualOverride,
	}
}

func (r *StandaloneResolver) resolveFromLocalCache(ctx context.Context, p resolveParams, budget *httpBudget) (AttributionResult, bool) {
	if r.cache == nil || p.req.CacheKey == "" {
		return AttributionResult{}, false
	}
	cached, ok := r.cache.LoadAttribution(p.req.CacheKey)
	if !ok || cached.SubjectID <= 0 {
		return AttributionResult{}, false
	}
	compatible := cached.Manual || r.isAutoCacheTypeCompatible(
		ctx,
		cached.SubjectType,
		cached.SubjectID,
		p.allowedTypes,
		budget,
		func(verifiedType int) {
			r.cache.SaveAttributionWithType(p.req.CacheKey, cached.SubjectID, cached.Title, verifiedType, false)
		},
		func() {
			r.cache.ClearAttribution(p.req.CacheKey)
		},
	)
	if !compatible {
		return AttributionResult{}, false
	}
	sid := cached.SubjectID
	epID, epTitle, epSort, epConflict := r.resolveEpisode(ctx, sid, p.epQuery, p.siblingMinEp, p.epOpts, budget)
	return AttributionResult{
		SubjectID:    &sid,
		SubjectTitle: cached.Title,
		EpisodeID:    epID,
		EpisodeTitle: epTitle,
		EpisodeSort:  epSort,
		Conflict:     epConflict,
		Source:       AttribLocalCache,
	}, true
}

func (r *StandaloneResolver) resolveFromFolderCache(ctx context.Context, p resolveParams, budget *httpBudget) (AttributionResult, bool) {
	if r.cache == nil || p.req.FolderCacheKey == "" || p.signals == nil {
		return AttributionResult{}, false
	}
	fc, ok := r.cache.LoadFolderConsensus(p.req.FolderCacheKey)
	if !ok || fc.SubjectID <= 0 || !shouldUseFolderEntry(fc, p.signals) {
		return AttributionResult{}, false
	}
	folderCompatible := fc.Manual || r.isAutoCacheTypeCompatible(
		ctx,
		fc.SubjectType,
		fc.SubjectID,
		p.allowedTypes,
		budget,
		func(verifiedType int) {
			updated := fc
			updated.SubjectType = verifiedType
			updated.Manual = false
			r.cache.SaveFolderConsensus(p.req.FolderCacheKey, updated)
		},
		func() {
			r.cache.ClearFolderConsensus(p.req.FolderCacheKey)
		},
	)
	if !folderCompatible {
		return AttributionResult{}, false
	}
	sid := fc.SubjectID
	epID, epTitle, epSort, epConflict := r.resolveEpisode(ctx, sid, p.epQuery, p.siblingMinEp, p.epOpts, budget)
	if epID != nil || p.epHint == nil || r.comments == nil {
		return AttributionResult{
			SubjectID:    &sid,
			SubjectTitle: fc.Title,
			EpisodeID:    epID,
			EpisodeTitle: epTitle,
			EpisodeSort:  epSort,
			Conflict:     epConflict,
			Source:       AttribLocalCache,
		}, true
	}
	return r.resolveFolderSequelFallback(ctx, sid, p, budget)
}

func (r *StandaloneResolver) resolveFromDandanBridge(
	ctx context.Context,
	p resolveParams,
	dandanTitle string,
	budget *httpBudget,
) (AttributionResult, bool, bool) {
	bridgedID := ExtractBangumiSubjectIDFromURL(p.req.DandanBangumiURL)
	if bridgedID == nil {
		return AttributionResult{}, false, false
	}
	sid := *bridgedID
	var subj *Candidate
	resolvedTitle := dandanTitle
	if budget.spend() {
		s, err := r.catalog.GetSubject(ctx, sid)
		budget.markErr(err)
		if err == nil && s != nil {
			subj = s
			resolvedTitle = s.Title
		}
	}
	var bridgeTypeMismatch bool
	if !containsInt(p.allowedTypes, 2) {
		bridgeTypeMismatch = subj == nil || subj.Type == nil || !containsInt(p.allowedTypes, *subj.Type)
	} else {
		bridgeTypeMismatch = subj != nil && subj.Type != nil && !containsInt(p.allowedTypes, *subj.Type)
	}
	if bridgeTypeMismatch {
		return AttributionResult{}, false, true
	}
	epID, epTitle, epSort, epConflict := r.resolveEpisode(ctx, sid, p.epQuery, p.siblingMinEp, p.epOpts, budget)
	r.saveAutoAttribution(p.req, subj, sid, resolvedTitle, epConflict)
	var cands []Candidate
	if subj != nil {
		cands = []Candidate{*subj}
	}
	return AttributionResult{
		SubjectID:    &sid,
		SubjectTitle: resolvedTitle,
		EpisodeID:    epID,
		EpisodeTitle: epTitle,
		EpisodeSort:  epSort,
		Conflict:     epConflict,
		Candidates:   cands,
		Source:       AttribDandanBridge,
	}, true, false
}

func buildSearchQueries(req AttributionRequest, dandanTitle string) ([]string, AttributionSource) {
	var queries []string
	seenQ := make(map[string]struct{})
	addQ := func(q string) {
		t := strings.TrimSpace(q)
		if t == "" || len(queries) >= maxSearchQuery {
			return
		}
		if _, ok := seenQ[t]; ok {
			return
		}
		seenQ[t] = struct{}{}
		queries = append(queries, t)
	}
	attribSource := AttribFilenameSearch
	if dandanTitle != "" {
		addQ(dandanTitle)
		attribSource = AttribDandanBridge
	}
	if req.Signals != nil {
		for _, q := range req.Signals.QueryCandidates {
			addQ(q)
		}
	}
	if len(queries) == 0 {
		addQ(extract.CleanSearchKeyword(req.FileName))
	}
	return queries, attribSource
}

func (r *StandaloneResolver) runBoundedCatalogSearch(
	ctx context.Context,
	queries []string,
	p resolveParams,
	budget *httpBudget,
) ([]Candidate, DisambiguationResult) {
	mergedMap := make(map[int64]Candidate)
	var mergedOrder []int64
	primaryQuery := queries[0]
	var dis DisambiguationResult

	for _, q := range queries {
		if !budget.spend() {
			break
		}
		found, err := r.searchCatalog(ctx, q, 20, p.allowedTypes)
		budget.markErr(err)
		if err != nil {
			continue
		}
		appendUniqueCandidates(found, p.allowedTypes, false, mergedMap, &mergedOrder)
		if len(mergedOrder) == 0 {
			continue
		}
		pool := collectOrderedCandidates(mergedMap, mergedOrder)
		dis = DisambiguateCandidatesWithOptions(pool, primaryQuery, p.seasonHint, p.epHint, p.signals, p.allowedTypes)
		if dis.Chosen != nil && !dis.Conflict && dis.TopScore >= earlyStopScore && dis.Margin >= earlyStopMargin {
			break
		}
	}

	if len(mergedOrder) == 0 {
		dis = r.searchRealDramaFallback(ctx, primaryQuery, p, budget, mergedMap, &mergedOrder)
	}
	return collectOrderedCandidates(mergedMap, mergedOrder), dis
}

func (r *StandaloneResolver) Resolve(ctx context.Context, req AttributionRequest) AttributionResult {
	budget := &httpBudget{maxCalls: maxHTTPBudget}
	p := buildResolveParams(req)

	// 1. Manual override
	if req.ManualSubjectID != nil && *req.ManualSubjectID > 0 {
		return r.resolveManualOverride(ctx, p, budget)
	}
	// 2. Per-episode local cache
	if res, ok := r.resolveFromLocalCache(ctx, p, budget); ok {
		return res
	}
	// 3. Guarded scoped FolderConsensusCache
	if res, ok := r.resolveFromFolderCache(ctx, p, budget); ok {
		return res
	}
	if r.catalog == nil {
		return AttributionResult{Source: AttribNone}
	}

	// 4. Dandanplay bangumiUrl direct bridge
	dandanTitle := strings.TrimSpace(req.DandanAnimeTitle)
	if res, ok, clearTitle := r.resolveFromDandanBridge(ctx, p, dandanTitle, budget); ok {
		return res
	} else if clearTitle {
		dandanTitle = ""
	}

	// 5. Bounded multi-query search (<=3 queries, early-stop)
	queries, attribSource := buildSearchQueries(req, dandanTitle)
	if len(queries) == 0 {
		return AttributionResult{Source: AttribNone}
	}
	allCands, dis := r.runBoundedCatalogSearch(ctx, queries, p, budget)
	chosen, conflict, preloadedID, preloadedEps := r.disambiguateTopTwoByEpisodes(ctx, dis, p, budget)

	// Sequel walk Case A: seasonHint > 1 landed on S1
	chosen, conflict, preloadedID, preloadedEps = r.applySeasonSequelWalk(ctx, chosen, conflict, preloadedID, preloadedEps, p, budget)
	if chosen == nil {
		return AttributionResult{Candidates: allCands, Source: AttribNone}
	}

	epID, epTitle, epSort, epConflict := r.resolveChosenEpisode(ctx, chosen.SubjectID, preloadedID, preloadedEps, p, budget)
	// Sequel walk Case B: episode overflow
	chosen, epID, epTitle, epSort, conflict, epConflict = r.applyEpisodeSequelWalk(ctx, chosen, epID, epTitle, epSort, conflict, epConflict, p, budget)

	sid := chosen.SubjectID
	if !conflict {
		r.saveAutoAttribution(req, chosen, sid, chosen.Title, conflict || epConflict)
	}
	return AttributionResult{
		SubjectID:    &sid,
		SubjectTitle: chosen.Title,
		EpisodeID:    epID,
		EpisodeTitle: epTitle,
		EpisodeSort:  epSort,
		Conflict:     conflict || epConflict,
		Candidates:   allCands,
		Source:       attribSource,
	}
}
