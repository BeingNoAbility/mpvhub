package match

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
)

type Anime struct {
	AnimeID    int64
	AnimeTitle string
	Type       string
}

type Episode struct {
	EpisodeID     int64
	EpisodeNumber *string
	EpisodeTitle  string
}

type DandanMatchCandidate struct {
	EpisodeID    int64
	AnimeID      int64
	AnimeTitle   string
	EpisodeTitle string
	Type         string
	Shift        int
}

type AnimeSearchSelection struct {
	Anime     Anime
	Ambiguous bool
}

var (
	reSeasonNamed     = regexp.MustCompile(`(?i)\bseason\s*[-_. ]*(\d{1,2})\b`)
	reSeasonOrdinal   = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)\s+season\b`)
	reSeasonDelimS    = regexp.MustCompile(`(?i)(?:^|[\s._-])s(\d{1,2})(?:$|[\s._-])`)
	reSeasonCjkDigit  = regexp.MustCompile(`第\s*(\d{1,2})\s*[季期]`)
	reSeasonBareQi    = regexp.MustCompile(`(?:^|[\s\p{Han}\p{Hiragana}\p{Katakana}._-])(\d{1,2})\s*期`)
	reSeasonCjkWord   = regexp.MustCompile(`第\s*([一二三四五六七八九十两]{1,3})\s*[季期]`)
	reSeasonWordS     = regexp.MustCompile(`(?i)\bs\s*(\d{1,2})\b`)
	reSeasonRoman     = regexp.MustCompile(`(?:^|[\s._\-:：/])(II|III|IV)(?:$|[\s._\-:：/\[【(（])`)
	rePartBeforeRoman = regexp.MustCompile(`(?i)(?:part|cour)[\s._\-:：/]*$`)
)

func ExtractExplicitSeason(title string) *int {
	for _, re := range []*regexp.Regexp{reSeasonNamed, reSeasonOrdinal, reSeasonDelimS, reSeasonCjkDigit, reSeasonBareQi} {
		if m := re.FindStringSubmatch(title); len(m) >= 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				return &n
			}
		}
	}
	if m := reSeasonCjkWord.FindStringSubmatch(title); len(m) >= 2 {
		if n := parseChineseSeason(m[1]); n != nil {
			return n
		}
	}
	if m := reSeasonWordS.FindStringSubmatch(title); len(m) >= 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			return &n
		}
	}
	for _, r := range title {
		switch r {
		case '\u2161':
			v := 2
			return &v
		case '\u2162':
			v := 3
			return &v
		case '\u2163':
			v := 4
			return &v
		}
	}
	if loc := reSeasonRoman.FindStringSubmatchIndex(title); loc != nil {
		before := title[:loc[0]]
		if !rePartBeforeRoman.MatchString(before) {
			switch title[loc[2]:loc[3]] {
			case "II":
				v := 2
				return &v
			case "III":
				v := 3
				return &v
			case "IV":
				v := 4
				return &v
			}
		}
	}
	return nil
}

func parseChineseSeason(value string) *int {
	digit := func(r rune) (int, bool) {
		switch r {
		case '一':
			return 1, true
		case '二', '两':
			return 2, true
		case '三':
			return 3, true
		case '四':
			return 4, true
		case '五':
			return 5, true
		case '六':
			return 6, true
		case '七':
			return 7, true
		case '八':
			return 8, true
		case '九':
			return 9, true
		default:
			return 0, false
		}
	}
	runes := []rune(value)
	tenIdx := -1
	for i, r := range runes {
		if r == '十' {
			tenIdx = i
			break
		}
	}
	if tenIdx >= 0 {
		tens := 1
		if tenIdx > 0 {
			d, ok := digit(runes[tenIdx-1])
			if !ok {
				return nil
			}
			tens = d
		}
		ones := 0
		if tenIdx+1 < len(runes) {
			d, ok := digit(runes[tenIdx+1])
			if !ok {
				return nil
			}
			ones = d
		}
		val := tens*10 + ones
		if val >= 1 && val <= 99 {
			return &val
		}
		return nil
	}
	if len(runes) == 1 {
		if d, ok := digit(runes[0]); ok {
			return &d
		}
	}
	return nil
}

func isMovieAnimeTitle(title, typ string) bool {
	t := strings.ToLower(extract.FoldCjkVariants(title))
	return strings.EqualFold(typ, "movie") || strings.Contains(t, "剧场版") || strings.Contains(t, "movie")
}

func scoreDandanTitleOverlap(normQuery, normTitle string) int {
	if normQuery == "" || normTitle == "" {
		return 0
	}
	switch {
	case normTitle == normQuery:
		return 100
	case strings.Contains(normTitle, normQuery):
		return 55
	case len([]rune(normTitle)) >= 2 && strings.Contains(normQuery, normTitle):
		return 35
	}
	setA := make(map[rune]struct{})
	for _, r := range normQuery {
		setA[r] = struct{}{}
	}
	setB := make(map[rune]struct{})
	for _, r := range normTitle {
		setB[r] = struct{}{}
	}
	common := 0
	for r := range setA {
		if _, ok := setB[r]; ok {
			common++
		}
	}
	denom := max(min(len(setA), len(setB)), 1)
	return int(math.Round((float64(common) / float64(denom)) * 35.0))
}

func scoreDandanSeason(title string, seasonHint *int) int {
	candSeason := ExtractExplicitSeason(title)
	if seasonHint == nil {
		if candSeason == nil {
			return 15
		}
		return 0
	}
	switch {
	case candSeason != nil && *candSeason == *seasonHint:
		return 80
	case *seasonHint == 1 && candSeason == nil:
		return 30
	case candSeason != nil && *candSeason != *seasonHint:
		return -45
	default:
		return 0
	}
}

func scoreDandanPart(title string, partHint *int) int {
	if partHint == nil {
		return 0
	}
	candPart := extract.ExtractPartHint(title)
	if candPart == nil {
		return 0
	}
	if *candPart == *partHint {
		return 45
	}
	return -30
}

func scoreDandanMediaForm(title, typ string, mediaFormHint extract.MediaFormHint) int {
	isMovie := isMovieAnimeTitle(title, typ)
	isTv := strings.EqualFold(typ, "tvseries") || strings.EqualFold(typ, "web")
	if mediaFormHint == extract.FormMovie {
		if isMovie {
			return 50
		}
		if isTv {
			return -25
		}
		return 0
	}
	score := 0
	if isTv {
		score += 20
	}
	if isMovie {
		score -= 30
	}
	return score
}

func scoreDandanAnime(
	title, typ, normQuery string,
	seasonHint, partHint *int,
	normArc string,
	mediaFormHint extract.MediaFormHint,
) int {
	normTitle := extract.NormalizeForMatch(title)
	score := scoreDandanTitleOverlap(normQuery, normTitle)
	if normArc != "" && strings.Contains(normTitle, normArc) {
		score += 65
	}
	score += scoreDandanSeason(title, seasonHint)
	score += scoreDandanPart(title, partHint)
	score += scoreDandanMediaForm(title, typ, mediaFormHint)
	return score
}

// SelectAnimeForFileNameSearch mirrors Kotlin DanmakuMatcher.selectAnimeForFileNameSearch.
func SelectAnimeForFileNameSearch(animes []Anime, season *int) *Anime {
	return SelectAnimeForFileNameSearchWithHints(animes, season, nil, extract.FormUnknown)
}

func SelectAnimeForFileNameSearchWithHints(
	animes []Anime,
	season *int,
	arcSubtitle *string,
	mediaFormHint extract.MediaFormHint,
) *Anime {
	sel := SelectAnimeForFileNameSearchDetailed(animes, season, arcSubtitle, mediaFormHint, "", nil)
	if sel == nil {
		return nil
	}
	a := sel.Anime
	return &a
}

func SelectAnimeForFileNameSearchDetailed(
	animes []Anime,
	season *int,
	arcSubtitle *string,
	mediaFormHint extract.MediaFormHint,
	queryTitle string,
	partHint *int,
) *AnimeSearchSelection {
	valid := make([]Anime, 0, len(animes))
	for _, a := range animes {
		if a.AnimeID > 0 {
			valid = append(valid, a)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	if len(valid) == 1 {
		return &AnimeSearchSelection{Anime: valid[0], Ambiguous: false}
	}
	normArc := ""
	if arcSubtitle != nil {
		normArc = extract.NormalizeForMatch(*arcSubtitle)
		if normArc != "" {
			var arcMatches []Anime
			for _, a := range valid {
				if strings.Contains(extract.NormalizeForMatch(a.AnimeTitle), normArc) {
					arcMatches = append(arcMatches, a)
				}
			}
			if len(arcMatches) == 1 {
				return &AnimeSearchSelection{Anime: arcMatches[0], Ambiguous: false}
			}
		}
	}
	if mediaFormHint == extract.FormMovie {
		var movieMatches []Anime
		for _, a := range valid {
			if isMovieAnimeTitle(a.AnimeTitle, a.Type) {
				movieMatches = append(movieMatches, a)
			}
		}
		if len(movieMatches) == 1 {
			return &AnimeSearchSelection{Anime: movieMatches[0], Ambiguous: false}
		}
	}
	if selected := SelectAnimeForSeason(valid, season); selected != nil {
		return &AnimeSearchSelection{Anime: *selected, Ambiguous: false}
	}

	normQuery := extract.NormalizeForMatch(queryTitle)
	type scoredAnime struct {
		anime Anime
		score int
	}
	scored := make([]scoredAnime, len(valid))
	for i, cand := range valid {
		scored[i] = scoredAnime{
			anime: cand,
			score: scoreDandanAnime(cand.AnimeTitle, cand.Type, normQuery, season, partHint, normArc, mediaFormHint),
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})
	ambiguous := (scored[0].score - scored[1].score) < 25
	return &AnimeSearchSelection{Anime: scored[0].anime, Ambiguous: ambiguous}
}

func resolveDisambigRefTitle(fileName string, signals *extract.MediaIdentitySignals) string {
	if signals != nil && strings.TrimSpace(signals.SeriesRoot) != "" {
		return signals.SeriesRoot
	}
	if signals != nil && len(signals.QueryCandidates) > 0 && strings.TrimSpace(signals.QueryCandidates[0]) != "" {
		return signals.QueryCandidates[0]
	}
	return extract.CleanSearchKeyword(fileName)
}

func scoreDandanEpisodeTitle(epTitle string, effEp *int, isSpecial bool, specialIdx *int, epDec *float64) int {
	switch {
	case isSpecial && specialIdx != nil:
		if sp := extract.ExtractSpecialInfo(epTitle); sp != nil && sp.Index == *specialIdx {
			return 55
		}
		return -40
	case epDec != nil:
		if cd := extract.ExtractFractionalEpisode(epTitle); cd != nil && math.Abs(*cd-*epDec) < 1e-6 {
			return 55
		}
		return -40
	case effEp != nil:
		ce := extract.ExtractEpisode(epTitle)
		if ce == nil {
			return 0
		}
		if *ce == *effEp {
			return 55
		}
		return -45
	default:
		return 0
	}
}

// DisambiguateDandanMatches mirrors Kotlin DanmakuMatcher.disambiguateDandanMatches.
func DisambiguateDandanMatches(
	matches []DandanMatchCandidate,
	fileName string,
	signals *extract.MediaIdentitySignals,
	seasonHint, episodeHint *int,
) *DandanMatchCandidate {
	var valid []DandanMatchCandidate
	for _, m := range matches {
		if m.EpisodeID > 0 && m.AnimeID > 0 {
			valid = append(valid, m)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	normRef := extract.NormalizeForMatch(resolveDisambigRefTitle(fileName, signals))
	if normRef == "" {
		return nil
	}
	effSeason := seasonHint
	if effSeason == nil && signals != nil {
		effSeason = signals.SeasonHint
	}
	if effSeason == nil {
		effSeason = extract.ExtractSeason(fileName)
	}
	effEp := episodeHint
	if effEp == nil && signals != nil {
		effEp = signals.EpisodeHint
	}
	normArc := ""
	mediaForm := extract.FormUnknown
	var partHint, specialIdx *int
	var isSpecial bool
	var epDec *float64
	if signals != nil {
		if signals.ArcSubtitle != nil {
			normArc = extract.NormalizeForMatch(*signals.ArcSubtitle)
		}
		mediaForm = signals.MediaFormHint
		partHint = signals.PartHint
		isSpecial = signals.IsSpecial
		specialIdx = signals.SpecialIndex
		epDec = signals.EpisodeDecimalHint
	}

	type scoredMatch struct {
		cand  DandanMatchCandidate
		score int
	}
	scored := make([]scoredMatch, len(valid))
	for i, cand := range valid {
		s := scoreDandanAnime(cand.AnimeTitle, cand.Type, normRef, effSeason, partHint, normArc, mediaForm) +
			scoreDandanEpisodeTitle(cand.EpisodeTitle, effEp, isSpecial, specialIdx, epDec)
		scored[i] = scoredMatch{cand: cand, score: s}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})
	if scored[0].score < 100 {
		return nil
	}
	if len(scored) >= 2 && (scored[0].score-scored[1].score) < 40 {
		return nil
	}
	res := scored[0].cand
	return &res
}

// SelectAnimeForSeason mirrors Kotlin DanmakuMatcher.selectAnimeForSeason.
func SelectAnimeForSeason(animes []Anime, season *int) *Anime {
	valid := make([]Anime, 0, len(animes))
	for _, a := range animes {
		if a.AnimeID > 0 {
			valid = append(valid, a)
		}
	}
	if len(valid) == 1 {
		only := valid[0]
		if season == nil || *season <= 0 {
			return &only
		}
		exp := ExtractExplicitSeason(only.AnimeTitle)
		if exp != nil {
			if *exp == *season {
				return &only
			}
			return nil
		}
		if *season == 1 {
			return &only
		}
		return nil
	}
	if season == nil || *season <= 0 {
		return nil
	}
	targetSeason := *season
	var exact []Anime
	for _, a := range valid {
		if exp := ExtractExplicitSeason(a.AnimeTitle); exp != nil && *exp == targetSeason {
			exact = append(exact, a)
		}
	}
	if len(exact) == 1 {
		return &exact[0]
	}
	if len(exact) > 0 || targetSeason != 1 {
		return nil
	}
	var unmarked []Anime
	for i := range valid {
		if ExtractExplicitSeason(valid[i].AnimeTitle) == nil {
			unmarked = append(unmarked, valid[i])
		}
	}
	if len(unmarked) != 1 {
		return nil
	}
	firstSeason := unmarked[0]
	for _, cand := range valid {
		if cand.AnimeID == firstSeason.AnimeID && cand.AnimeTitle == firstSeason.AnimeTitle {
			continue
		}
		if exp := ExtractExplicitSeason(cand.AnimeTitle); exp != nil && *exp <= 1 {
			return nil
		}
	}
	return &firstSeason
}
