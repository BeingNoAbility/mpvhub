package bangumi

import (
	"context"
	"math"
	"strings"
	"sync"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
)

type episodeResolveOpts struct {
	allowZero          bool
	isSpecial          bool
	specialIndex       *int
	episodeDecimalHint *float64
}

type resolveParams struct {
	req          AttributionRequest
	signals      *extract.MediaIdentitySignals
	siblingMinEp *int
	epQuery      *int
	epHint       *int
	epOpts       episodeResolveOpts
	seasonHint   *int
	allowedTypes []int
	formHint     extract.MediaFormHint
}

func resolveSpecialInputs(req AttributionRequest) (bool, *int) {
	if req.Signals != nil {
		return req.Signals.IsSpecial, req.Signals.SpecialIndex
	}
	if sp := extract.ExtractSpecialInfo(req.FileName); sp != nil {
		idx := sp.Index
		return true, &idx
	}
	return false, nil
}

func resolveEpisodeInputs(req AttributionRequest, isSpecial bool) (*float64, *int) {
	if isSpecial {
		return nil, nil
	}
	var epDecimal *float64
	if req.Signals != nil && req.Signals.EpisodeDecimalHint != nil {
		epDecimal = req.Signals.EpisodeDecimalHint
	} else {
		epDecimal = extract.ExtractFractionalEpisode(req.FileName)
	}
	if epDecimal != nil {
		return epDecimal, nil
	}
	epQuery := req.EpisodeHint
	if epQuery == nil && req.Signals != nil {
		epQuery = req.Signals.EpisodeHint
	}
	if epQuery == nil {
		epQuery = extract.ExtractEpisode(req.FileName)
	}
	return nil, epQuery
}

func resolveSeasonInput(req AttributionRequest) *int {
	if req.SeasonHint != nil {
		return req.SeasonHint
	}
	if req.Signals != nil && req.Signals.SeasonHint != nil {
		return req.Signals.SeasonHint
	}
	if strings.TrimSpace(req.DandanAnimeTitle) != "" {
		if s := match.ExtractExplicitSeason(req.DandanAnimeTitle); s != nil {
			return s
		}
	}
	return extract.ExtractSeason(req.FileName)
}

func buildResolveParams(req AttributionRequest) resolveParams {
	isSpecial, specialIndex := resolveSpecialInputs(req)
	epDecimal, epQuery := resolveEpisodeInputs(req, isSpecial)
	var epHint *int
	if epQuery != nil && *epQuery > 0 {
		epHint = epQuery
	}
	var siblingMinEp *int
	allowedTypes := []int{2}
	formHint := extract.FormUnknown
	if req.Signals != nil {
		siblingMinEp = req.Signals.SiblingMinEpisode
		allowedTypes = req.Signals.CategoryHint.PrimaryBangumiTypes()
		formHint = req.Signals.MediaFormHint
	}
	return resolveParams{
		req:          req,
		signals:      req.Signals,
		siblingMinEp: siblingMinEp,
		epQuery:      epQuery,
		epHint:       epHint,
		epOpts: episodeResolveOpts{
			allowZero:          epQuery != nil && *epQuery == 0,
			isSpecial:          isSpecial,
			specialIndex:       specialIndex,
			episodeDecimalHint: epDecimal,
		},
		seasonHint:   resolveSeasonInput(req),
		allowedTypes: allowedTypes,
		formHint:     formHint,
	}
}

func (r *StandaloneResolver) disambiguateTopTwoByEpisodes(
	ctx context.Context,
	dis DisambiguationResult,
	p resolveParams,
	budget *httpBudget,
) (*Candidate, bool, int64, []EpisodeRef) {
	chosen := dis.Chosen
	conflict := dis.Conflict
	if chosen == nil || r.comments == nil || p.epHint == nil || *p.epHint < 15 || len(dis.RankedTopTwo) != 2 || dis.Margin >= 60 {
		return chosen, conflict, 0, nil
	}
	if !budget.spendN(2) {
		return chosen, conflict, 0, nil
	}
	c1, c2 := dis.RankedTopTwo[0], dis.RankedTopTwo[1]
	var eps1, eps2 []EpisodeRef
	var err1, err2 error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		eps1, err1 = r.comments.ResolveEpisodes(ctx, c1.SubjectID)
	}()
	go func() {
		defer wg.Done()
		eps2, err2 = r.comments.ResolveEpisodes(ctx, c2.SubjectID)
	}()
	wg.Wait()
	budget.markErr(err1)
	budget.markErr(err2)
	m1, _, _, _ := ResolveEpisodeFromListWithOptions(eps1, p.epHint, true, p.siblingMinEp)
	m2, _, _, _ := ResolveEpisodeFromListWithOptions(eps2, p.epHint, true, p.siblingMinEp)
	if m1 != nil && m2 == nil {
		cc := c1
		return &cc, false, c1.SubjectID, eps1
	}
	if m2 != nil && m1 == nil {
		cc := c2
		return &cc, false, c2.SubjectID, eps2
	}
	return chosen, conflict, 0, nil
}

func (r *StandaloneResolver) resolveChosenEpisode(
	ctx context.Context,
	subjectID int64,
	preloadedID int64,
	preloadedEps []EpisodeRef,
	p resolveParams,
	budget *httpBudget,
) (*int64, string, *int, bool) {
	if preloadedID == subjectID && len(preloadedEps) > 0 {
		return ResolveEpisodeFromListFull(preloadedEps, p.epQuery, true, p.siblingMinEp, p.epOpts.allowZero, p.epOpts.isSpecial, p.epOpts.specialIndex, p.epOpts.episodeDecimalHint)
	}
	return r.resolveEpisode(ctx, subjectID, p.epQuery, p.siblingMinEp, p.epOpts, budget)
}

func (r *StandaloneResolver) resolveEpisode(
	ctx context.Context,
	subjectID int64,
	epHint *int,
	siblingMinEp *int,
	opts episodeResolveOpts,
	budget *httpBudget,
) (*int64, string, *int, bool) {
	if r.comments == nil || subjectID <= 0 || !budget.spend() {
		return nil, "", nil, false
	}
	eps, err := r.comments.ResolveEpisodes(ctx, subjectID)
	budget.markErr(err)
	if err != nil || len(eps) == 0 {
		return nil, "", nil, false
	}
	return ResolveEpisodeFromListFull(eps, epHint, true, siblingMinEp, opts.allowZero, opts.isSpecial, opts.specialIndex, opts.episodeDecimalHint)
}

func matchesExactFloat(v float64, target float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v-target) < 1e-6
}

func matchesExactFloatPtr(v *float64, target float64) bool {
	return v != nil && matchesExactFloat(*v, target)
}

func exactPositiveInt(v float64) (int, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v >= float64(math.MaxInt32) {
		return 0, false
	}
	if math.Trunc(v) != v {
		return 0, false
	}
	return int(v), true
}

func episodeTitleOrName(ep EpisodeRef) string {
	if ep.NameCN != "" {
		return ep.NameCN
	}
	return ep.Name
}

func extractSortPtr(ep EpisodeRef) *int {
	if ep.Ep != nil {
		if v, ok := exactPositiveInt(*ep.Ep); ok {
			return &v
		}
	}
	if v, ok := exactPositiveInt(ep.Sort); ok {
		return &v
	}
	return nil
}

// ResolveEpisodeFromList preserves the strict 2-arg parity entry point (allowCumulativeSortFallback=false).
func ResolveEpisodeFromList(eps []EpisodeRef, epHint *int) (*int64, string, *int, bool) {
	return ResolveEpisodeFromListWithOptions(eps, epHint, false, nil)
}

// ResolveEpisodeFromListWithOptions implements 3-stage coordinate mapping:
// 1. Exact ep match -> 2. Exact cumulative sort match -> 3. Relative sibling offset (ep - siblingMin + 1)
// plus single-episode movie fallback when epHint == nil.
func ResolveEpisodeFromListWithOptions(
	eps []EpisodeRef,
	epHint *int,
	allowCumulativeSortFallback bool,
	siblingMinEpisode *int,
) (*int64, string, *int, bool) {
	return ResolveEpisodeFromListFull(eps, epHint, allowCumulativeSortFallback, siblingMinEpisode, false, false, nil, nil)
}

func partitionEpisodes(eps []EpisodeRef) (regular []EpisodeRef, specials []EpisodeRef) {
	for _, ep := range eps {
		if ep.ID <= 0 {
			continue
		}
		switch ep.Type {
		case 0:
			regular = append(regular, ep)
		case 1:
			specials = append(specials, ep)
		}
	}
	return regular, specials
}

func matchEpisodesByEpInt(list []EpisodeRef, coord int) []EpisodeRef {
	var out []EpisodeRef
	for _, ep := range list {
		if ep.Ep != nil {
			if v, ok := exactPositiveInt(*ep.Ep); ok && v == coord {
				out = append(out, ep)
			}
		}
	}
	return out
}

func matchEpisodesBySortInt(list []EpisodeRef, coord int) []EpisodeRef {
	var out []EpisodeRef
	for _, ep := range list {
		if v, ok := exactPositiveInt(ep.Sort); ok && v == coord {
			out = append(out, ep)
		}
	}
	return out
}

func matchEpisodesByFloat(list []EpisodeRef, target float64) []EpisodeRef {
	var out []EpisodeRef
	for _, ep := range list {
		if matchesExactFloatPtr(ep.Ep, target) || matchesExactFloat(ep.Sort, target) {
			out = append(out, ep)
		}
	}
	return out
}

func resolveSpecialEpisode(specials []EpisodeRef, specialIndex *int) (*int64, string, *int, bool) {
	if specialIndex == nil || *specialIndex <= 0 {
		return nil, "", nil, false
	}
	idx := *specialIndex
	matches := matchEpisodesByEpInt(specials, idx)
	if len(matches) == 0 {
		matches = matchEpisodesBySortInt(specials, idx)
	}
	if len(matches) == 1 {
		m := matches[0]
		id := m.ID
		return &id, episodeTitleOrName(m), extractSortPtr(m), false
	}
	return nil, "", nil, len(matches) > 1
}

func resolveDecimalEpisode(regular, specials []EpisodeRef, target float64) (*int64, string, *int, bool) {
	matches := matchEpisodesByFloat(regular, target)
	if len(matches) == 0 {
		matches = matchEpisodesByFloat(specials, target)
	}
	if len(matches) == 1 {
		m := matches[0]
		id := m.ID
		return &id, episodeTitleOrName(m), extractSortPtr(m), false
	}
	return nil, "", nil, len(matches) > 1
}

func resolveZeroEpisode(regular, specials []EpisodeRef) (*int64, string, *int, bool) {
	matches := matchEpisodesByFloat(regular, 0)
	if len(matches) == 0 {
		matches = matchEpisodesByFloat(specials, 0)
	}
	if len(matches) == 1 {
		m := matches[0]
		id := m.ID
		zero := 0
		return &id, episodeTitleOrName(m), &zero, false
	}
	return nil, "", nil, len(matches) > 1
}

func maxRegularEp(regular []EpisodeRef) int {
	maxEp := 0
	for _, ep := range regular {
		if ep.Ep != nil {
			if v, ok := exactPositiveInt(*ep.Ep); ok && v > maxEp {
				maxEp = v
			}
		}
	}
	return maxEp
}

func resolveRegularEpisode(
	regular []EpisodeRef,
	target int,
	allowCumulativeSortFallback bool,
	siblingMinEpisode *int,
) (*int64, string, *int, bool) {
	matches := matchEpisodesByEpInt(regular, target)
	if len(matches) == 0 && allowCumulativeSortFallback {
		matches = matchEpisodesBySortInt(regular, target)
	}
	if len(matches) == 0 && allowCumulativeSortFallback && siblingMinEpisode != nil && *siblingMinEpisode > 1 {
		rel := target - *siblingMinEpisode + 1
		if rel >= 1 && rel <= maxRegularEp(regular) {
			matches = matchEpisodesByEpInt(regular, rel)
		}
	}
	if len(matches) == 1 {
		m := matches[0]
		id := m.ID
		s := extractSortPtr(m)
		if s == nil {
			v := target
			s = &v
		}
		return &id, episodeTitleOrName(m), s, false
	}
	return nil, "", nil, len(matches) > 1
}

func ResolveEpisodeFromListFull(
	eps []EpisodeRef,
	epHint *int,
	allowCumulativeSortFallback bool,
	siblingMinEpisode *int,
	allowZero bool,
	isSpecial bool,
	specialIndex *int,
	episodeDecimalHint *float64,
) (*int64, string, *int, bool) {
	regular, specials := partitionEpisodes(eps)

	if isSpecial {
		return resolveSpecialEpisode(specials, specialIndex)
	}
	if episodeDecimalHint != nil && !math.IsNaN(*episodeDecimalHint) && !math.IsInf(*episodeDecimalHint, 0) && *episodeDecimalHint > 0 {
		return resolveDecimalEpisode(regular, specials, *episodeDecimalHint)
	}
	if epHint != nil {
		if *epHint == 0 && allowZero {
			return resolveZeroEpisode(regular, specials)
		}
		if *epHint <= 0 {
			return nil, "", nil, false
		}
		return resolveRegularEpisode(regular, *epHint, allowCumulativeSortFallback, siblingMinEpisode)
	}
	if len(regular) > 0 {
		ep := regular[0]
		id := ep.ID
		return &id, episodeTitleOrName(ep), extractSortPtr(ep), false
	}
	return nil, "", nil, false
}
