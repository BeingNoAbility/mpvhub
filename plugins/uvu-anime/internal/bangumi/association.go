package bangumi

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
)

type Candidate struct {
	SubjectID     int64
	Title         string
	OriginalTitle *string
	Date          *string
	Type          *int
	EpisodeCount  *int
	Platform      *string
	RatingTotal   *int
	Score         int
}

type RelatedSubject struct {
	ID       int64  `json:"id"`
	Type     int    `json:"type"`
	Name     string `json:"name"`
	NameCN   string `json:"name_cn"`
	Relation string `json:"relation"`
	Date     string `json:"date,omitempty"`
}

func (r RelatedSubject) DisplayTitle() string {
	if strings.TrimSpace(r.NameCN) != "" {
		return strings.TrimSpace(r.NameCN)
	}
	return strings.TrimSpace(r.Name)
}

type DisambiguationResult struct {
	Chosen       *Candidate
	Conflict     bool
	TopScore     int
	Margin       int
	RankedTopTwo []Candidate
}

const decisiveScoreMargin = 35

// DisambiguateCandidates preserves the 4-argument parity entry point (default anime type=2).
func DisambiguateCandidates(candidates []Candidate, query string, seasonHint *int, episodeHint *int) DisambiguationResult {
	return DisambiguateCandidatesWithOptions(candidates, query, seasonHint, episodeHint, nil, []int{2})
}

func singleCandidateResult(
	chosen Candidate,
	query string,
	seasonHint *int,
	episodeHint *int,
	signals *extract.MediaIdentitySignals,
) DisambiguationResult {
	s := scoreCandidate(chosen, query, seasonHint, episodeHint, signals)
	return DisambiguationResult{Chosen: &chosen, Conflict: false, TopScore: s, Margin: s, RankedTopTwo: []Candidate{chosen}}
}

func filterAllowedCandidates(candidates []Candidate, allowedTypes []int) []Candidate {
	if len(allowedTypes) == 0 {
		allowedTypes = []int{2}
	}
	allowedSet := make(map[int]struct{}, len(allowedTypes))
	for _, t := range allowedTypes {
		allowedSet[t] = struct{}{}
	}
	var valid []Candidate
	for _, c := range candidates {
		if c.SubjectID <= 0 {
			continue
		}
		if c.Type != nil {
			if _, ok := allowedSet[*c.Type]; !ok {
				continue
			}
		}
		valid = append(valid, c)
	}
	return valid
}

func filterPlausibleCandidates(
	valid []Candidate,
	query string,
	seasonHint *int,
	signals *extract.MediaIdentitySignals,
) ([]Candidate, bool) {
	var refs []string
	trimmedQuery := strings.TrimSpace(query)
	if trimmedQuery != "" {
		refs = append(refs, trimmedQuery)
	}
	if signals != nil {
		root := strings.TrimSpace(signals.SeriesRoot)
		if root != "" && root != trimmedQuery {
			refs = append(refs, root)
		}
	}
	if len(refs) == 0 {
		return valid, true
	}
	var filtered []Candidate
	for _, c := range valid {
		if isTitlePlausibleForReferences(c, refs) {
			filtered = append(filtered, c)
		}
	}
	if len(filtered) == 0 {
		return nil, false
	}
	if signals != nil || (seasonHint != nil && *seasonHint > 0) {
		return filtered, true
	}
	return valid, true
}

func narrowCandidatesBySeason(pool []Candidate, seasonHint *int) ([]Candidate, *Candidate) {
	if seasonHint == nil || *seasonHint <= 0 {
		return pool, nil
	}
	targetSeason := *seasonHint
	if targetSeason == 1 {
		var s1Pool []Candidate
		for _, c := range pool {
			s := explicitSeasonForCandidate(c)
			if s == nil || *s == 1 {
				s1Pool = append(s1Pool, c)
			}
		}
		if len(s1Pool) == 1 {
			return s1Pool, &s1Pool[0]
		}
		if len(s1Pool) > 0 {
			return s1Pool, nil
		}
		return pool, nil
	}
	var exact []Candidate
	for _, c := range pool {
		if matchSeasonTitle(c, targetSeason) {
			exact = append(exact, c)
		}
	}
	if len(exact) == 1 {
		return exact, &exact[0]
	}
	if len(exact) > 1 {
		return exact, nil
	}
	return pool, nil
}

func narrowCandidatesByExactTitle(pool []Candidate, query string) ([]Candidate, *Candidate) {
	normQuery := normalizeTitle(query)
	if normQuery == "" {
		return pool, nil
	}
	var exactTitles []Candidate
	for _, c := range pool {
		if normalizeTitle(c.Title) == normQuery || (c.OriginalTitle != nil && normalizeTitle(*c.OriginalTitle) == normQuery) {
			exactTitles = append(exactTitles, c)
		}
	}
	if len(exactTitles) == 1 {
		return exactTitles, &exactTitles[0]
	}
	if len(exactTitles) > 1 {
		return exactTitles, nil
	}
	return pool, nil
}

func narrowCandidatesByEpisodeCount(
	pool []Candidate,
	episodeHint *int,
	signals *extract.MediaIdentitySignals,
) ([]Candidate, *Candidate) {
	isMovieForm := signals != nil && signals.MediaFormHint == extract.FormMovie
	if episodeHint == nil || *episodeHint <= 1 || isMovieForm {
		return pool, nil
	}
	var epFit []Candidate
	for _, c := range pool {
		if c.EpisodeCount == nil || *c.EpisodeCount == 0 || *c.EpisodeCount >= *episodeHint {
			epFit = append(epFit, c)
		}
	}
	if len(epFit) == 1 {
		return epFit, &epFit[0]
	}
	if len(epFit) > 0 {
		return epFit, nil
	}
	return pool, nil
}

// DisambiguateCandidatesWithOptions mirrors Kotlin StandaloneBangumiAttributionResolver.disambiguateCandidates.
func DisambiguateCandidatesWithOptions(
	candidates []Candidate,
	query string,
	seasonHint *int,
	episodeHint *int,
	signals *extract.MediaIdentitySignals,
	allowedTypes []int,
) DisambiguationResult {
	valid := filterAllowedCandidates(candidates, allowedTypes)
	if len(valid) == 0 {
		return DisambiguationResult{}
	}
	pool, ok := filterPlausibleCandidates(valid, query, seasonHint, signals)
	if !ok {
		return DisambiguationResult{}
	}
	if len(pool) == 1 {
		return singleCandidateResult(pool[0], query, seasonHint, episodeHint, signals)
	}

	var unique *Candidate
	if pool, unique = narrowCandidatesBySeason(pool, seasonHint); unique != nil {
		return singleCandidateResult(*unique, query, seasonHint, episodeHint, signals)
	}
	if pool, unique = narrowCandidatesByExactTitle(pool, query); unique != nil {
		return singleCandidateResult(*unique, query, seasonHint, episodeHint, signals)
	}
	if pool, unique = narrowCandidatesByEpisodeCount(pool, episodeHint, signals); unique != nil {
		return singleCandidateResult(*unique, query, seasonHint, episodeHint, signals)
	}
	if len(pool) == 1 {
		return singleCandidateResult(pool[0], query, seasonHint, episodeHint, signals)
	}

	type scoredItem struct {
		cand  Candidate
		score int
	}
	scored := make([]scoredItem, len(pool))
	for i, c := range pool {
		scored[i] = scoredItem{cand: c, score: scoreCandidate(c, query, seasonHint, episodeHint, signals)}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})
	top := scored[0]
	second := scored[1]
	margin := top.score - second.score
	hasRichMetadata := signals != nil ||
		top.cand.Platform != nil || top.cand.RatingTotal != nil ||
		second.cand.Platform != nil || second.cand.RatingTotal != nil
	chosen := top.cand
	return DisambiguationResult{
		Chosen:       &chosen,
		Conflict:     !hasRichMetadata || margin < decisiveScoreMargin,
		TopScore:     top.score,
		Margin:       margin,
		RankedTopTwo: []Candidate{top.cand, second.cand},
	}
}

func scoreTitleMatch(normQuery, titleNorm, origNorm string) int {
	if normQuery != "" && (titleNorm == normQuery || (origNorm != "" && origNorm == normQuery)) {
		return 100
	}
	if normQuery != "" && (strings.Contains(titleNorm, normQuery) || (origNorm != "" && strings.Contains(origNorm, normQuery))) {
		return 50
	}
	if normQuery != "" && len([]rune(titleNorm)) >= 2 && strings.Contains(normQuery, titleNorm) {
		return 35
	}
	return int(math.Round(charOverlapRatio(normQuery, titleNorm) * 35.0))
}

func scoreArcAndFinalSeason(c Candidate, titleNorm, origNorm string, signals *extract.MediaIdentitySignals) int {
	if signals == nil {
		return 0
	}
	score := 0
	if signals.ArcSubtitle != nil {
		arc := normalizeTitle(*signals.ArcSubtitle)
		if arc != "" && (strings.Contains(titleNorm, arc) || strings.Contains(origNorm, arc)) {
			score += 65
		}
	}
	if signals.IsFinalSeason {
		origText := ""
		if c.OriginalTitle != nil {
			origText = *c.OriginalTitle
		}
		folded := strings.ToLower(extract.FoldCjkVariants(c.Title + " " + origText))
		if strings.Contains(folded, "最终季") || strings.Contains(folded, "完结篇") || strings.Contains(folded, "final") {
			score += 75
		}
	}
	return score
}

func scoreSeasonAndPart(c Candidate, targetSeason *int, signals *extract.MediaIdentitySignals) int {
	score := 0
	if targetSeason != nil {
		explicit := explicitSeasonForCandidate(c)
		switch {
		case explicit != nil && *explicit == *targetSeason:
			score += 80
		case *targetSeason == 1 && explicit == nil:
			score += 30
		case explicit != nil && *explicit != *targetSeason:
			score -= 45
		}
	}
	if signals != nil && signals.PartHint != nil {
		candPart := extractCandidatePart(c)
		switch {
		case candPart != nil && *candPart == *signals.PartHint:
			score += 65
		case *signals.PartHint == 1 && candPart == nil:
			score += 20
		case candPart != nil && *candPart != *signals.PartHint:
			score -= 40
		}
	}
	return score
}

func scoreMediaFormAndPlatform(c Candidate, episodeNumber *int, signals *extract.MediaIdentitySignals) int {
	platform := ""
	if c.Platform != nil {
		platform = strings.TrimSpace(*c.Platform)
	}
	wantMovie := signals != nil && signals.MediaFormHint == extract.FormMovie
	wantOva := signals != nil && signals.MediaFormHint == extract.FormOVA
	epVal := 0
	if episodeNumber != nil {
		epVal = *episodeNumber
	}
	wantTv := (signals != nil && signals.MediaFormHint == extract.FormTV) ||
		(signals != nil && signals.RegularSiblingCount >= 3 && !wantMovie && !wantOva) ||
		(epVal >= 2 && !wantMovie && !wantOva) ||
		(signals != nil && signals.CategoryHint == extract.CategoryReal && !wantMovie && !wantOva && (signals.SeasonHint != nil || episodeNumber != nil))

	if platform != "" {
		switch {
		case wantMovie && isMoviePlatform(platform):
			return 50
		case wantMovie && isTVSeriesPlatform(platform):
			return -25
		case wantOva && platform == "OVA":
			return 45
		case wantTv && isTVSeriesPlatform(platform):
			return 25
		case wantTv && isMoviePlatform(platform):
			return -45
		}
		return 0
	}
	if wantMovie {
		foldedTitle := extract.FoldCjkVariants(c.Title)
		if strings.Contains(foldedTitle, "剧场版") || strings.Contains(strings.ToLower(foldedTitle), "movie") {
			return 35
		}
	}
	return 0
}

func scoreEpisodeCount(c Candidate, episodeNumber *int, wantMovie bool) int {
	epCount := 0
	if c.EpisodeCount != nil {
		epCount = *c.EpisodeCount
	}
	epVal := 0
	if episodeNumber != nil {
		epVal = *episodeNumber
	}
	if epCount > 1 {
		score := 10
		if epVal > 1 && epCount >= epVal {
			score += 10
		}
		return score
	}
	if wantMovie && epCount == 1 {
		return 10
	}
	return 0
}

func scoreYearHint(c Candidate, signals *extract.MediaIdentitySignals) int {
	if signals == nil || signals.YearHint == nil || c.Date == nil || len(*c.Date) < 4 {
		return 0
	}
	candYear, err := strconv.Atoi((*c.Date)[:4])
	if err != nil {
		return 0
	}
	diff := *signals.YearHint - candYear
	if diff < 0 {
		diff = -diff
	}
	switch {
	case diff == 0:
		return 25
	case diff == 1:
		return 12
	case diff > 3:
		return -15
	default:
		return 0
	}
}

func scoreRatingBonus(ratingTotal *int) int {
	if ratingTotal == nil || *ratingTotal <= 0 {
		return 0
	}
	bonus := int(math.Round(math.Log10(float64(*ratingTotal)+1.0) * 3.0))
	if bonus < 0 {
		return 0
	}
	if bonus > 12 {
		return 12
	}
	return bonus
}

func scoreCandidate(
	c Candidate,
	queryTitle string,
	targetSeason *int,
	episodeNumber *int,
	signals *extract.MediaIdentitySignals,
) int {
	normQuery := normalizeTitle(queryTitle)
	titleNorm := normalizeTitle(c.Title)
	origNorm := ""
	if c.OriginalTitle != nil {
		origNorm = normalizeTitle(*c.OriginalTitle)
	}
	wantMovie := signals != nil && signals.MediaFormHint == extract.FormMovie

	return scoreTitleMatch(normQuery, titleNorm, origNorm) +
		scoreArcAndFinalSeason(c, titleNorm, origNorm, signals) +
		scoreSeasonAndPart(c, targetSeason, signals) +
		scoreMediaFormAndPlatform(c, episodeNumber, signals) +
		scoreEpisodeCount(c, episodeNumber, wantMovie) +
		scoreYearHint(c, signals) +
		scoreRatingBonus(c.RatingTotal)
}

func explicitSeasonForCandidate(c Candidate) *int {
	if s := match.ExtractExplicitSeason(c.Title); s != nil {
		return s
	}
	if c.OriginalTitle != nil {
		return match.ExtractExplicitSeason(*c.OriginalTitle)
	}
	return nil
}

var (
	reCandPart      = regexp.MustCompile(`(?i)(?:\b(?:part|cour)\s*[.\-_]?\s*(0?[1-9]|II|III|IV)\b|第\s*([1-4一二三四])\s*(?:部分|クール))`)
	reCandPart2Text = regexp.MustCompile(`(?i)(下半|後編|后编|後篇|后篇|第2クール|2nd\s+cour|(?:^|[\s._\-(\[【])(?:后|後)半(?:$|[\s._\-)\]】季篇]))`)
	reCandPart1Text = regexp.MustCompile(`(?i)(上半|前編|前编|前篇|第1クール|1st\s+cour|(?:^|[\s._\-(\[【])前半(?:$|[\s._\-)\]】季篇]))`)
)

func extractCandidatePart(c Candidate) *int {
	parseRaw := func(raw string) *int {
		s := strings.TrimSpace(raw)
		if s == "" {
			return nil
		}
		if m := reCandPart.FindStringSubmatch(s); len(m) >= 3 {
			tok := strings.ToUpper(m[1])
			if tok == "" {
				tok = strings.ToUpper(m[2])
			}
			var v int
			switch tok {
			case "I", "1", "01", "一":
				v = 1
			case "II", "2", "02", "二":
				v = 2
			case "III", "3", "03", "三":
				v = 3
			case "IV", "4", "04", "四":
				v = 4
			default:
				if n, err := strconv.Atoi(tok); err == nil && n >= 1 && n <= 9 {
					v = n
				}
			}
			if v > 0 {
				return &v
			}
		}
		if reCandPart2Text.MatchString(s) {
			v := 2
			return &v
		}
		if reCandPart1Text.MatchString(s) {
			v := 1
			return &v
		}
		return nil
	}
	if p := parseRaw(c.Title); p != nil {
		return p
	}
	if c.OriginalTitle != nil {
		return parseRaw(*c.OriginalTitle)
	}
	return nil
}

func matchSeasonTitle(c Candidate, targetSeason int) bool {
	if s := explicitSeasonForCandidate(c); s != nil {
		return *s == targetSeason
	}
	return false
}

func isTitlePlausibleForReferences(c Candidate, refs []string) bool {
	for _, ref := range refs {
		if hasTitleOverlap(ref, c.Title) {
			return true
		}
		if c.OriginalTitle != nil && strings.TrimSpace(*c.OriginalTitle) != "" && hasTitleOverlap(ref, *c.OriginalTitle) {
			return true
		}
		normRef := normalizeTitle(ref)
		if normRef != "" && isPureASCIILatinOrDigit(normRef) {
			return true
		}
	}
	hasKana := false
	for _, r := range c.Title {
		if r >= 0x3040 && r <= 0x30FF {
			hasKana = true
			break
		}
	}
	return hasKana && (c.OriginalTitle == nil || c.Title == *c.OriginalTitle)
}

func isPureASCIILatinOrDigit(s string) bool {
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func hasTitleOverlap(a, b string) bool {
	na := normalizeTitle(a)
	nb := normalizeTitle(b)
	if na == "" || nb == "" {
		return false
	}
	if na == nb || strings.Contains(na, nb) || strings.Contains(nb, na) {
		return true
	}
	return charOverlapRatio(na, nb) >= 0.34
}

func charOverlapRatio(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	setA := make(map[rune]struct{})
	for _, r := range a {
		setA[r] = struct{}{}
	}
	setB := make(map[rune]struct{})
	for _, r := range b {
		setB[r] = struct{}{}
	}
	common := 0
	for r := range setA {
		if _, ok := setB[r]; ok {
			common++
		}
	}
	minLen := len(setA)
	if len(setB) < minLen {
		minLen = len(setB)
	}
	if minLen == 0 {
		return 0
	}
	return float64(common) / float64(minLen)
}

func normalizeTitle(s string) string {
	return extract.NormalizeForMatch(s)
}
