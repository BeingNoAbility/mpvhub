package bangumi

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
)

type httpBudget struct {
	used        int
	maxCalls    int
	rateLimited bool
}

func (b *httpBudget) canSpend() bool {
	return !b.rateLimited && b.used < b.maxCalls
}

func (b *httpBudget) spend() bool {
	if !b.canSpend() {
		return false
	}
	b.used++
	return true
}

func (b *httpBudget) spendN(n int) bool {
	if b.rateLimited || n < 0 || b.used+n > b.maxCalls {
		return false
	}
	b.used += n
	return true
}

func (b *httpBudget) markErr(err error) {
	if errors.Is(err, ErrRateLimited) {
		b.rateLimited = true
	}
}

func (r *StandaloneResolver) supportsRelated() bool {
	_, ok := r.catalog.(ExtendedCatalog)
	return ok
}

func (r *StandaloneResolver) searchCatalog(ctx context.Context, keyword string, limit int, types []int) ([]Candidate, error) {
	if ext, ok := r.catalog.(ExtendedCatalog); ok {
		return ext.SearchWithTypes(ctx, keyword, limit, types)
	}
	return r.catalog.Search(ctx, keyword, limit)
}

func (r *StandaloneResolver) relatedSubjects(ctx context.Context, subjectID int64) ([]RelatedSubject, error) {
	if ext, ok := r.catalog.(ExtendedCatalog); ok {
		return ext.GetRelatedSubjects(ctx, subjectID)
	}
	return nil, nil
}

func containsInt(slice []int, target int) bool {
	for _, v := range slice {
		if v == target {
			return true
		}
	}
	return false
}

func isMoviePlatform(platform string) bool {
	return platform == "剧场版" || platform == "电影"
}

func isTVSeriesPlatform(platform string) bool {
	switch platform {
	case "TV", "WEB", "日剧", "美剧", "华语剧", "欧美剧", "韩剧", "英剧", "港剧", "台剧", "电视剧", "网剧":
		return true
	default:
		return false
	}
}

func inferMediaForm(subj *Candidate, signals *extract.MediaIdentitySignals) extract.MediaFormHint {
	if subj != nil && subj.Platform != nil {
		p := strings.TrimSpace(*subj.Platform)
		switch {
		case isMoviePlatform(p):
			return extract.FormMovie
		case p == "OVA":
			return extract.FormOVA
		case isTVSeriesPlatform(p):
			return extract.FormTV
		}
	}
	if signals != nil && signals.MediaFormHint != extract.FormUnknown {
		return signals.MediaFormHint
	}
	return extract.FormUnknown
}

func subjectTypeValue(cand *Candidate) int {
	if cand == nil || cand.Type == nil || *cand.Type <= 0 {
		return 0
	}
	return *cand.Type
}

func appendUniqueCandidates(found []Candidate, allowedTypes []int, requireExplicitType bool, mergedMap map[int64]Candidate, mergedOrder *[]int64) {
	for _, c := range found {
		if c.SubjectID <= 0 {
			continue
		}
		if requireExplicitType && (c.Type == nil || !containsInt(allowedTypes, *c.Type)) {
			continue
		}
		if !requireExplicitType && c.Type != nil && !containsInt(allowedTypes, *c.Type) {
			continue
		}
		if _, exists := mergedMap[c.SubjectID]; !exists {
			mergedMap[c.SubjectID] = c
			*mergedOrder = append(*mergedOrder, c.SubjectID)
		}
	}
}

func collectOrderedCandidates(mergedMap map[int64]Candidate, mergedOrder []int64) []Candidate {
	pool := make([]Candidate, 0, len(mergedOrder))
	for _, id := range mergedOrder {
		pool = append(pool, mergedMap[id])
	}
	return pool
}

func (r *StandaloneResolver) searchRealDramaFallback(
	ctx context.Context,
	primaryQuery string,
	p resolveParams,
	budget *httpBudget,
	mergedMap map[int64]Candidate,
	mergedOrder *[]int64,
) DisambiguationResult {
	if p.signals == nil || p.signals.CategoryHint != extract.CategoryAuto || !r.supportsRelated() || !budget.spend() {
		return DisambiguationResult{}
	}
	found, err := r.searchCatalog(ctx, primaryQuery, 10, []int{6})
	budget.markErr(err)
	if err != nil {
		return DisambiguationResult{}
	}
	appendUniqueCandidates(found, []int{6}, true, mergedMap, mergedOrder)
	if len(*mergedOrder) == 0 {
		return DisambiguationResult{}
	}
	pool := collectOrderedCandidates(mergedMap, *mergedOrder)
	return DisambiguateCandidatesWithOptions(pool, primaryQuery, p.seasonHint, p.epHint, p.signals, []int{6})
}

func (r *StandaloneResolver) resolveFolderSequelFallback(
	ctx context.Context,
	sid int64,
	p resolveParams,
	budget *httpBudget,
) (AttributionResult, bool) {
	if p.epHint == nil || *p.epHint <= 1 {
		return AttributionResult{}, false
	}
	walkedCand, walkedEp := r.walkSequelsForEpisode(ctx, sid, *p.epHint, p.siblingMinEp, p.signals.MediaFormHint, budget)
	if walkedCand == nil || walkedEp == nil {
		return AttributionResult{}, false
	}
	wsid := walkedCand.SubjectID
	if p.req.CacheKey != "" {
		r.cache.SaveAttributionWithTTL(p.req.CacheKey, wsid, walkedCand.Title, subjectTypeValue(walkedCand), false, computeAutoCacheTTL(walkedCand.Date, false))
	}
	wid := walkedEp.ID
	return AttributionResult{
		SubjectID:    &wsid,
		SubjectTitle: walkedCand.Title,
		EpisodeID:    &wid,
		EpisodeTitle: episodeTitleOrName(*walkedEp),
		EpisodeSort:  extractSortPtr(*walkedEp),
		Conflict:     false,
		Candidates:   []Candidate{*walkedCand},
		Source:       AttribLocalCache,
	}, true
}

func (r *StandaloneResolver) applySeasonSequelWalk(
	ctx context.Context,
	chosen *Candidate,
	conflict bool,
	preloadedID int64,
	preloadedEps []EpisodeRef,
	p resolveParams,
	budget *httpBudget,
) (*Candidate, bool, int64, []EpisodeRef) {
	if chosen == nil || !r.supportsRelated() || p.seasonHint == nil || *p.seasonHint <= 1 {
		return chosen, conflict, preloadedID, preloadedEps
	}
	chosenSeason := 1
	if s := explicitSeasonForCandidate(*chosen); s != nil {
		chosenSeason = *s
	}
	if chosenSeason >= *p.seasonHint {
		return chosen, conflict, preloadedID, preloadedEps
	}
	hops := *p.seasonHint - chosenSeason
	if hops > maxSequelHops {
		hops = maxSequelHops
	}
	if walked := r.walkSequelsByHops(ctx, chosen.SubjectID, hops, p.formHint, budget); walked != nil {
		return walked, false, 0, nil
	}
	return chosen, conflict, preloadedID, preloadedEps
}

func (r *StandaloneResolver) applyEpisodeSequelWalk(
	ctx context.Context,
	chosen *Candidate,
	epID *int64,
	epTitle string,
	epSort *int,
	conflict bool,
	epConflict bool,
	p resolveParams,
	budget *httpBudget,
) (*Candidate, *int64, string, *int, bool, bool) {
	if epID != nil || p.epHint == nil || *p.epHint <= 1 || p.epOpts.isSpecial || p.epOpts.episodeDecimalHint != nil || !r.supportsRelated() {
		return chosen, epID, epTitle, epSort, conflict, epConflict
	}
	walkedCand, walkedEp := r.walkSequelsForEpisode(ctx, chosen.SubjectID, *p.epHint, p.siblingMinEp, p.formHint, budget)
	if walkedCand == nil || walkedEp == nil {
		return chosen, epID, epTitle, epSort, conflict, epConflict
	}
	wid := walkedEp.ID
	return walkedCand, &wid, episodeTitleOrName(*walkedEp), extractSortPtr(*walkedEp), false, false
}

func (r *StandaloneResolver) walkSequelsByHops(
	ctx context.Context,
	startID int64,
	hops int,
	formHint extract.MediaFormHint,
	budget *httpBudget,
) *Candidate {
	currentID := startID
	visited := map[int64]bool{startID: true}
	var last *Candidate
	for step := 0; step < hops && step < maxSequelHops; step++ {
		if !budget.spend() {
			return last
		}
		rel, err := r.relatedSubjects(ctx, currentID)
		budget.markErr(err)
		if err != nil {
			return last
		}
		next := pickBestSequel(rel, visited, formHint)
		if next == nil {
			return last
		}
		visited[next.ID] = true
		currentID = next.ID
		var cand *Candidate
		if budget.spend() {
			s, serr := r.catalog.GetSubject(ctx, next.ID)
			budget.markErr(serr)
			if serr == nil && s != nil {
				cand = s
			}
		}
		if cand == nil {
			t := next.Type
			cand = &Candidate{SubjectID: next.ID, Title: next.DisplayTitle(), Type: &t}
		}
		last = cand
	}
	return last
}

func findEpisodeByID(eps []EpisodeRef, id int64) *EpisodeRef {
	for i := range eps {
		if eps[i].ID == id {
			epCopy := eps[i]
			return &epCopy
		}
	}
	return nil
}

func (r *StandaloneResolver) walkSequelsForEpisode(
	ctx context.Context,
	startID int64,
	episodeNumber int,
	siblingMinEp *int,
	formHint extract.MediaFormHint,
	budget *httpBudget,
) (*Candidate, *EpisodeRef) {
	if !r.supportsRelated() || r.comments == nil {
		return nil, nil
	}
	currentID := startID
	visited := map[int64]bool{startID: true}
	for step := 0; step < maxSequelHops; step++ {
		if !budget.spend() {
			return nil, nil
		}
		rel, err := r.relatedSubjects(ctx, currentID)
		budget.markErr(err)
		if err != nil {
			return nil, nil
		}
		next := pickBestSequel(rel, visited, formHint)
		if next == nil {
			return nil, nil
		}
		visited[next.ID] = true
		currentID = next.ID
		if !budget.spend() {
			return nil, nil
		}
		eps, eerr := r.comments.ResolveEpisodes(ctx, next.ID)
		budget.markErr(eerr)
		if eerr != nil {
			continue
		}
		epHint := episodeNumber
		epID, _, _, _ := ResolveEpisodeFromListWithOptions(eps, &epHint, true, siblingMinEp)
		if epID != nil {
			if ep := findEpisodeByID(eps, *epID); ep != nil {
				t := next.Type
				cand := &Candidate{SubjectID: next.ID, Title: next.DisplayTitle(), Type: &t}
				return cand, ep
			}
		}
	}
	return nil, nil
}

func pickBestSequel(rel []RelatedSubject, visited map[int64]bool, formHint extract.MediaFormHint) *RelatedSubject {
	var sequels []RelatedSubject
	for _, item := range rel {
		if item.Relation == "续集" && item.ID > 0 && !visited[item.ID] {
			sequels = append(sequels, item)
		}
	}
	if len(sequels) == 0 {
		return nil
	}
	sort.Slice(sequels, func(i, j int) bool {
		di := strings.TrimSpace(sequels[i].Date)
		dj := strings.TrimSpace(sequels[j].Date)
		if (di == "") != (dj == "") {
			return di != ""
		}
		if di != dj {
			return di < dj
		}
		return sequels[i].ID < sequels[j].ID
	})
	if len(sequels) == 1 {
		return &sequels[0]
	}
	wantMovie := formHint == extract.FormMovie
	for i := range sequels {
		t := sequels[i].DisplayTitle() + " " + sequels[i].Name
		isMovie := strings.Contains(t, "剧场版") || strings.Contains(t, "劇場版") || strings.Contains(strings.ToLower(t), "movie")
		if isMovie == wantMovie {
			return &sequels[i]
		}
	}
	return &sequels[0]
}
