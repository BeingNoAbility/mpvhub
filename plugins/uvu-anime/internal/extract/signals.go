package extract

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	reSigBracket     = regexp.MustCompile(`\[([^\[\]]+)\]`)
	reSigFullBracket = regexp.MustCompile(`【([^【】]+)】`)
	reSigExtraFile   = regexp.MustCompile(`(?i)(?:^|[\s.\-_\[【(（])(?:ncop\d*|nced\d*|op\d*|ed\d*|pv\d*|cm\d*|menu\d*|menus|trailer|teaser|preview|creditless|interview|iv\d*|特典|预告|預告|花絮|映像特典|sp\d*|ova\d*|oad\d*|s00e\d+)(?:$|[\s.\-_\]】)）])`)
	reSigMultiSlash  = regexp.MustCompile(`/+`)
)

type parsedFileName struct {
	title         string
	extraTitles   []string
	seasonHint    *int
	partHint      *int
	isFinalSeason bool
	mediaFormHint MediaFormHint
	yearHint      *int
}

func stripFullWidthReleaseTags(stem string, outsideHasMeaningful bool) string {
	fullLocs := reSigFullBracket.FindAllStringSubmatchIndex(stem, -1)
	if len(fullLocs) == 0 {
		return stem
	}
	var sb strings.Builder
	last := 0
	for _, loc := range fullLocs {
		sb.WriteString(stem[last:loc[0]])
		inner := strings.TrimSpace(stem[loc[2]:loc[3]])
		looksLikeGroupOrTag := reSigReleaseGroup.MatchString(FoldCjkVariants(inner)) ||
			classifyBracket(inner, loc[0] == 0, false) == bkReleaseTag
		if outsideHasMeaningful && looksLikeGroupOrTag {
			sb.WriteByte(' ')
		} else {
			sb.WriteString(stem[loc[0]:loc[1]])
		}
		last = loc[1]
	}
	sb.WriteString(stem[last:])
	return sb.String()
}

func applySeasonBracket(inner string, out *parsedFileName) {
	s, fin := extractSeasonFromSegment(inner)
	if out.seasonHint == nil && s != nil {
		out.seasonHint = s
	}
	if out.partHint == nil {
		out.partHint = ExtractPartHint(inner)
	}
	if fin {
		out.isFinalSeason = true
	}
}

func collectBracketHints(working string, hasOutside bool, out *parsedFileName) []string {
	matches := reSigBracket.FindAllStringSubmatch(working, -1)
	var rescuedTitles []string
	for idx, m := range matches {
		inner := strings.TrimSpace(m[1])
		switch classifyBracket(inner, idx == 0, hasOutside) {
		case bkYear:
			if out.yearHint == nil {
				if y, err := strconv.Atoi(inner); err == nil {
					out.yearHint = &y
				}
			}
		case bkSeason:
			applySeasonBracket(inner, out)
		case bkMediaForm:
			if f := detectFormFromText(inner, true); out.mediaFormHint == FormUnknown && f != FormUnknown {
				out.mediaFormHint = f
			}
		case bkTitleCandidate:
			rescuedTitles = append(rescuedTitles, inner)
		}
	}
	return rescuedTitles
}

func pickRescuedTitle(rescuedTitles []string) (string, []string) {
	if len(rescuedTitles) == 0 {
		return "", nil
	}
	filtered := rescuedTitles
	if len(rescuedTitles) > 1 && !hasHanRune(rescuedTitles[0]) && runeLen(rescuedTitles[0]) <= 24 {
		filtered = rescuedTitles[1:]
	}
	var cleaned []string
	for _, item := range filtered {
		if c := cleanOutsideTitleFragment(item); c != "" {
			cleaned = append(cleaned, c)
		}
	}
	if len(cleaned) == 0 {
		return "", nil
	}
	if len(cleaned) > 1 {
		return cleaned[0], cleaned[1:]
	}
	return cleaned[0], nil
}

func parseFileNameCore(rawFileName string) parsedFileName {
	stem := strings.TrimSpace(stripKnownMediaExtension(rawFileName))
	if stem == "" {
		return parsedFileName{mediaFormHint: FormUnknown}
	}
	res := parsedFileName{
		seasonHint:    ExtractSeason(rawFileName),
		partHint:      ExtractPartHint(stem),
		mediaFormHint: FormUnknown,
		yearHint:      extractYearFromText(stem),
	}

	withoutSquare := reSigBracket.ReplaceAllString(stem, " ")
	withoutBoth := reSigFullBracket.ReplaceAllString(withoutSquare, " ")
	outsideHasMeaningful := hasMeaningfulTitleChars(
		reSigCutEpisodeTail.ReplaceAllString(reSigCutTechTail.ReplaceAllString(withoutBoth, ""), ""),
	)

	working := stripFullWidthReleaseTags(stem, outsideHasMeaningful)
	cleanedOutside := cleanOutsideTitleFragment(reSigBracket.ReplaceAllString(working, " "))
	hasOutside := hasMeaningfulTitleChars(cleanedOutside)
	rescuedTitles := collectBracketHints(working, hasOutside, &res)

	if hasOutside {
		res.title = cleanedOutside
	} else {
		res.title, res.extraTitles = pickRescuedTitle(rescuedTitles)
	}

	if res.title != "" {
		applySeasonBracket(res.title, &res)
		if res.mediaFormHint == FormUnknown {
			res.mediaFormHint = detectFormFromText(res.title, true)
		}
	}
	return res
}

func isSeasonOrFormSubfolder(cleanSeg string) bool {
	folded := FoldCjkVariants(cleanSeg)
	lower := strings.ToLower(folded)
	switch lower {
	case "ova", "oad", "sp", "special", "specials", "特典", "剧场版", "新剧场版", "tv", "tv版", "旧tv+剧场版", "正片":
		return true
	}
	if strings.Contains(folded, "剧场版") && runeLen(folded) <= 12 {
		return true
	}
	sNum, isFin := extractSeasonFromSegment(folded)
	if sNum != nil || isFin {
		if loc := reSigSeasonSub.FindStringIndex(folded); loc != nil && runeLen(folded[:loc[0]]) <= 2 {
			return true
		}
	}
	if ExtractPartHint(folded) != nil {
		if loc := reSigPartSub.FindStringIndex(folded); loc != nil && runeLen(folded[:loc[0]]) <= 2 {
			return true
		}
	}
	return false
}

type pathContextInfo struct {
	cleanPath           string
	normalizedParentDir string
	categoryHint        MediaCategoryHint
	meaningfulParents   []string
	isGenericFolder     bool
}

func resolveEffectiveFileName(fileName, logicalPath string) string {
	if trimmed := strings.TrimSpace(fileName); trimmed != "" {
		return trimmed
	}
	slashed := strings.ReplaceAll(logicalPath, "\\", "/")
	if idx := strings.LastIndexByte(slashed, '/'); idx >= 0 {
		return strings.TrimSpace(slashed[idx+1:])
	}
	return strings.TrimSpace(slashed)
}

func analyzePathContext(logicalPath string) pathContextInfo {
	cleanPath := strings.Trim(reSigMultiSlash.ReplaceAllString(strings.ReplaceAll(logicalPath, "\\", "/"), "/"), "/")
	var allSegments []string
	if cleanPath != "" {
		for _, seg := range strings.Split(cleanPath, "/") {
			if strings.TrimSpace(seg) != "" {
				allSegments = append(allSegments, seg)
			}
		}
	}
	var parentSegments []string
	if len(allSegments) >= 2 {
		parentSegments = allSegments[:len(allSegments)-1]
	}

	categoryHint := CategoryAuto
	lastBoundaryIdx := -1
	for i, seg := range parentSegments {
		lower := strings.ToLower(FoldCjkVariants(StripSafeOrdinalPrefix(seg)))
		_, isInfra := infraSegments[lower]
		_, isAnime := animeCategoryFolders[lower]
		_, isReal := realCategoryFolders[lower]
		_, isMovie := movieCategoryFolders[lower]
		if isAnime {
			categoryHint = CategoryAnime
		} else if isReal {
			categoryHint = CategoryReal
		} else if isMovie {
			categoryHint = CategoryMovie
		}
		if isInfra || isAnime || isReal || isMovie {
			lastBoundaryIdx = i
		}
	}

	meaningfulParents := parentSegments
	if lastBoundaryIdx >= 0 {
		meaningfulParents = parentSegments[lastBoundaryIdx+1:]
	}
	leafParentClean := ""
	if len(parentSegments) > 0 {
		leafParentClean = strings.ToLower(FoldCjkVariants(StripSafeOrdinalPrefix(parentSegments[len(parentSegments)-1])))
	}
	_, leafIsGeneric := genericFolderNames[leafParentClean]
	return pathContextInfo{
		cleanPath:           cleanPath,
		normalizedParentDir: strings.Join(parentSegments, "/"),
		categoryHint:        categoryHint,
		meaningfulParents:   meaningfulParents,
		isGenericFolder:     len(parentSegments) == 0 || len(meaningfulParents) == 0 || leafIsGeneric,
	}
}

type resolvedIdentityHints struct {
	seriesRoot    string
	arcSubtitle   *string
	seasonHint    *int
	partHint      *int
	isFinalSeason bool
	mediaFormHint MediaFormHint
	yearHint      *int
}

func applyNearestSegmentHints(nearest string, hints *resolvedIdentityHints) {
	if hints.yearHint == nil {
		hints.yearHint = extractYearFromText(nearest)
	}
	sNum, isFin := extractSeasonFromSegment(nearest)
	if hints.seasonHint == nil && sNum != nil {
		hints.seasonHint = sNum
	}
	if hints.partHint == nil {
		hints.partHint = ExtractPartHint(nearest)
	}
	if isFin {
		hints.isFinalSeason = true
	}
	if hints.mediaFormHint == FormUnknown {
		hints.mediaFormHint = detectFormFromText(nearest, false)
	}
}

func applyGrandparentHints(gp string, hints *resolvedIdentityHints) {
	if hints.yearHint == nil {
		hints.yearHint = extractYearFromText(gp)
	}
	gpSeason, gpFin := extractSeasonFromSegment(gp)
	if hints.seasonHint == nil && gpSeason != nil {
		hints.seasonHint = gpSeason
	}
	if gpFin {
		hints.isFinalSeason = true
	}
	hints.seriesRoot = cleanOutsideTitleFragment(gp)
}

func mergeParentDirectoryHints(
	meaningfulParents []string,
	parsedFile parsedFileName,
	specialInfo *SpecialEpisodeInfo,
	categoryHint MediaCategoryHint,
	episodeHint *int,
) resolvedIdentityHints {
	hints := resolvedIdentityHints{
		seasonHint:    parsedFile.seasonHint,
		partHint:      parsedFile.partHint,
		isFinalSeason: parsedFile.isFinalSeason,
		mediaFormHint: parsedFile.mediaFormHint,
		yearHint:      parsedFile.yearHint,
	}
	if specialInfo != nil {
		if specialInfo.Kind == "OVA" || specialInfo.Kind == "OAD" {
			hints.mediaFormHint = FormOVA
		} else {
			hints.mediaFormHint = FormSP
		}
	}

	if len(meaningfulParents) > 0 {
		nearest := StripSafeOrdinalPrefix(meaningfulParents[len(meaningfulParents)-1])
		applyNearestSegmentHints(nearest, &hints)
		if isSeasonOrFormSubfolder(nearest) {
			hints.arcSubtitle = extractArcSubtitleFromSubfolder(nearest)
			if len(meaningfulParents) >= 2 {
				applyGrandparentHints(StripSafeOrdinalPrefix(meaningfulParents[len(meaningfulParents)-2]), &hints)
			}
		} else {
			hints.seriesRoot = cleanOutsideTitleFragment(nearest)
		}
	}

	if hints.seriesRoot == "" {
		hints.seriesRoot = parsedFile.title
	}
	if hints.mediaFormHint == FormUnknown && categoryHint == CategoryMovie && episodeHint == nil {
		hints.mediaFormHint = FormMovie
	}
	return hints
}

type siblingStats struct {
	regularCount          int
	minEp                 *int
	maxEp                 *int
	isHeterogeneousFolder bool
}

func updateEpisodeRange(ep int, stats *siblingStats) {
	if stats.minEp == nil || ep < *stats.minEp {
		v := ep
		stats.minEp = &v
	}
	if stats.maxEp == nil || ep > *stats.maxEp {
		v := ep
		stats.maxEp = &v
	}
}

func hasLowOverlapSiblingPair(siblingCoreTitles []string, distinctCount int) bool {
	if distinctCount < 2 || len(siblingCoreTitles) < 2 {
		return false
	}
	first := siblingCoreTitles[0]
	firstNorm := NormalizeForMatch(first)
	for _, other := range siblingCoreTitles[1:] {
		if NormalizeForMatch(other) == firstNorm {
			continue
		}
		if titleOverlapRatio(first, other) < 0.55 {
			return true
		}
	}
	return false
}

func analyzeSiblingFiles(siblingFileNames []string) siblingStats {
	var stats siblingStats
	var siblingCoreTitles []string
	siblingEpSet := make(map[int]struct{})

	for _, sib := range siblingFileNames {
		trimmed := strings.TrimSpace(sib)
		if trimmed == "" || reSigExtraFile.MatchString(trimmed) {
			continue
		}
		stats.regularCount++
		if ep := ExtractEpisode(trimmed); ep != nil {
			siblingEpSet[*ep] = struct{}{}
			updateEpisodeRange(*ep, &stats)
		}
		if sibCore := parseFileNameCore(trimmed).title; sibCore != "" {
			siblingCoreTitles = append(siblingCoreTitles, sibCore)
		}
	}

	distinctSet := make(map[string]struct{})
	for _, t := range siblingCoreTitles {
		if norm := NormalizeForMatch(t); norm != "" {
			distinctSet[norm] = struct{}{}
		}
	}
	lowOverlapPairFound := hasLowOverlapSiblingPair(siblingCoreTitles, len(distinctSet))
	stats.isHeterogeneousFolder = (lowOverlapPairFound && len(siblingEpSet) < 3) ||
		(len(distinctSet) >= 2 && len(siblingEpSet) == 0)
	return stats
}

func addAllQueries(addQuery func(string), items []string) {
	for _, item := range items {
		addQuery(item)
	}
}

func buildSeasonedQueries(addQuery func(string), rootPrimary string, hints resolvedIdentityHints) {
	if hints.isFinalSeason {
		addQuery(rootPrimary + " 最终季")
	}
	hasSeason := hints.seasonHint != nil && *hints.seasonHint > 1
	hasPart := hints.partHint != nil && *hints.partHint > 1
	if hasSeason && hasPart {
		addQuery(fmt.Sprintf("%s 第%d季 Part %d", rootPrimary, *hints.seasonHint, *hints.partHint))
	}
	if hasSeason {
		addQuery(fmt.Sprintf("%s 第%d季", rootPrimary, *hints.seasonHint))
	}
	if hasPart && !hasSeason {
		addQuery(fmt.Sprintf("%s Part %d", rootPrimary, *hints.partHint))
	}
}

func buildSignalQueryCandidates(parsedFile parsedFileName, hints resolvedIdentityHints) []string {
	queries := make([]string, 0, 5)
	querySeen := make(map[string]struct{}, 5)
	addQuery := func(q string) {
		t := strings.TrimSpace(q)
		if t == "" || len(queries) >= 5 {
			return
		}
		if _, ok := querySeen[t]; ok {
			return
		}
		querySeen[t] = struct{}{}
		queries = append(queries, t)
	}

	fileAliases := append([]string{}, generateTitleAliases(parsedFile.title)...)
	fileAliases = append(fileAliases, parsedFile.extraTitles...)
	rootAliases := generateTitleAliases(hints.seriesRoot)
	rootPrimary := ""
	if len(rootAliases) > 0 {
		rootPrimary = rootAliases[0]
	}

	hasArc := hints.arcSubtitle != nil && strings.TrimSpace(*hints.arcSubtitle) != ""
	hasMultiSeasonOrPart := hints.isFinalSeason ||
		(hints.seasonHint != nil && *hints.seasonHint > 1) ||
		(hints.partHint != nil && *hints.partHint > 1)

	switch {
	case hints.mediaFormHint == FormMovie && len(fileAliases) > 0:
		addAllQueries(addQuery, fileAliases)
		if rootPrimary != "" && NormalizeForMatch(rootPrimary) != NormalizeForMatch(fileAliases[0]) {
			if hasArc {
				addQuery(rootPrimary + " " + *hints.arcSubtitle)
			}
			addQuery(rootPrimary + " 剧场版")
			addQuery(rootPrimary)
		}
	case rootPrimary != "" && hasArc:
		addQuery(rootPrimary + " " + *hints.arcSubtitle)
		if hints.isFinalSeason {
			addQuery(rootPrimary + " 最终季")
		} else if hints.seasonHint != nil && *hints.seasonHint > 1 {
			addQuery(fmt.Sprintf("%s 第%d季", rootPrimary, *hints.seasonHint))
		}
		addAllQueries(addQuery, rootAliases)
		addAllQueries(addQuery, fileAliases)
	case rootPrimary != "" && hasMultiSeasonOrPart:
		buildSeasonedQueries(addQuery, rootPrimary, hints)
		addAllQueries(addQuery, rootAliases)
		addAllQueries(addQuery, fileAliases)
	default:
		addAllQueries(addQuery, rootAliases)
		addAllQueries(addQuery, fileAliases)
	}
	return queries
}

func ParseMediaIdentitySignals(fileName, logicalPath string, siblingFileNames []string) MediaIdentitySignals {
	effectiveFileName := resolveEffectiveFileName(fileName, logicalPath)
	pathCtx := analyzePathContext(logicalPath)
	parsedFile := parseFileNameCore(effectiveFileName)
	specialInfo := ExtractSpecialInfo(effectiveFileName)
	episodeDecimalHint := ExtractFractionalEpisode(effectiveFileName)
	var episodeHint *int
	if specialInfo == nil && episodeDecimalHint == nil {
		episodeHint = ExtractEpisode(effectiveFileName)
	}

	hints := mergeParentDirectoryHints(pathCtx.meaningfulParents, parsedFile, specialInfo, pathCtx.categoryHint, episodeHint)
	sibStats := analyzeSiblingFiles(siblingFileNames)
	queries := buildSignalQueryCandidates(parsedFile, hints)

	var specialIdx *int
	if specialInfo != nil {
		v := specialInfo.Index
		specialIdx = &v
	}
	return MediaIdentitySignals{
		FileName:              effectiveFileName,
		LogicalPath:           pathCtx.cleanPath,
		CategoryHint:          pathCtx.categoryHint,
		MediaFormHint:         hints.mediaFormHint,
		SeriesRoot:            hints.seriesRoot,
		ArcSubtitle:           hints.arcSubtitle,
		SeasonHint:            hints.seasonHint,
		IsFinalSeason:         hints.isFinalSeason,
		EpisodeHint:           episodeHint,
		YearHint:              hints.yearHint,
		QueryCandidates:       queries,
		RegularSiblingCount:   sibStats.regularCount,
		SiblingMinEpisode:     sibStats.minEp,
		SiblingMaxEpisode:     sibStats.maxEp,
		IsHeterogeneousFolder: sibStats.isHeterogeneousFolder,
		NormalizedParentDir:   pathCtx.normalizedParentDir,
		IsGenericFolder:       pathCtx.isGenericFolder,
		PartHint:              hints.partHint,
		IsSpecial:             specialInfo != nil,
		SpecialIndex:          specialIdx,
		EpisodeDecimalHint:    episodeDecimalHint,
	}
}
