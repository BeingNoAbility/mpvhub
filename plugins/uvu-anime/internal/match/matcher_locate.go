package match

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
)

func episodeNumValue(ep Episode) (int, bool) {
	if ep.EpisodeNumber == nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(*ep.EpisodeNumber))
	if err != nil {
		return 0, false
	}
	return n, true
}

func findByNumber(episodes []Episode, num int) *Episode {
	for i := range episodes {
		if n, ok := episodeNumValue(episodes[i]); ok && n == num {
			return &episodes[i]
		}
	}
	return nil
}

func findSpecialEpisode(episodes []Episode, idx int) *Episode {
	pat := regexp.MustCompile(fmt.Sprintf(`(?i)^(?:S|SP|OVA|OAD)0*%d$`, idx))
	for i := range episodes {
		if episodes[i].EpisodeNumber == nil {
			continue
		}
		raw := strings.TrimSpace(*episodes[i].EpisodeNumber)
		if raw != "" && pat.MatchString(raw) {
			return &episodes[i]
		}
	}
	return nil
}

func findDecimalEpisode(episodes []Episode, target float64) *Episode {
	for i := range episodes {
		if episodes[i].EpisodeNumber == nil {
			continue
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(*episodes[i].EpisodeNumber), 64); err == nil && math.Abs(v-target) < 1e-6 {
			return &episodes[i]
		}
	}
	return nil
}

func locateEpisodeByOrdinal(episodes []Episode, ordinal int) *Episode {
	if ordinal <= 0 {
		return nil
	}
	type pair struct {
		num int
		ep  Episode
	}
	var numbered []pair
	for _, ep := range episodes {
		if n, ok := episodeNumValue(ep); ok && n > 0 {
			numbered = append(numbered, pair{num: n, ep: ep})
		}
	}
	sort.Slice(numbered, func(i, j int) bool {
		return numbered[i].num < numbered[j].num
	})
	for i := 1; i < len(numbered); i++ {
		if numbered[i].num != numbered[i-1].num+1 {
			return nil
		}
	}
	if ordinal-1 >= 0 && ordinal-1 < len(numbered) {
		found := numbered[ordinal-1].ep
		return &found
	}
	return nil
}

// LocateEpisode mirrors Kotlin DanmakuMatcher.locateEpisode.
func LocateEpisode(
	episodes []Episode,
	fileName string,
	episodeHint *int,
	episodeOrdinalHint *int,
	bangumiEpisodeOffset int64,
	allowReverseOffset bool,
	allowFileNameFallback bool,
) *Episode {
	return LocateEpisodeWithHints(episodes, fileName, episodeHint, episodeOrdinalHint, bangumiEpisodeOffset, allowReverseOffset, allowFileNameFallback, nil, false, nil, nil)
}

func LocateEpisodeWithSibling(
	episodes []Episode,
	fileName string,
	episodeHint *int,
	episodeOrdinalHint *int,
	bangumiEpisodeOffset int64,
	allowReverseOffset bool,
	allowFileNameFallback bool,
	siblingMinEpisode *int,
) *Episode {
	return LocateEpisodeWithHints(episodes, fileName, episodeHint, episodeOrdinalHint, bangumiEpisodeOffset, allowReverseOffset, allowFileNameFallback, siblingMinEpisode, false, nil, nil)
}

func LocateEpisodeWithHints(
	episodes []Episode,
	fileName string,
	episodeHint *int,
	episodeOrdinalHint *int,
	bangumiEpisodeOffset int64,
	allowReverseOffset bool,
	allowFileNameFallback bool,
	siblingMinEpisode *int,
	isSpecial bool,
	specialIndex *int,
	episodeDecimalHint *float64,
) *Episode {
	return locateEpisodeCore(
		episodes,
		fileName,
		episodeHint,
		episodeOrdinalHint,
		bangumiEpisodeOffset,
		allowReverseOffset,
		allowFileNameFallback,
		siblingMinEpisode,
		isSpecial,
		specialIndex,
		episodeDecimalHint,
		false,
	)
}

// LocateEpisodeForFolderBinding enforces strictOffset when bangumiEpisodeOffset != 0 so out-of-range
// episodes never silently snap back to an unshifted episodeHint or filename fallback.
func LocateEpisodeForFolderBinding(
	episodes []Episode,
	fileName string,
	episodeHint *int,
	bangumiEpisodeOffset int64,
	siblingMinEpisode *int,
	isSpecial bool,
	specialIndex *int,
	episodeDecimalHint *float64,
) *Episode {
	return locateEpisodeCore(
		episodes,
		fileName,
		episodeHint,
		nil,
		bangumiEpisodeOffset,
		false,
		bangumiEpisodeOffset == 0,
		siblingMinEpisode,
		isSpecial,
		specialIndex,
		episodeDecimalHint,
		bangumiEpisodeOffset != 0,
	)
}

func locateSpecialOrDecimalEpisode(
	episodes []Episode,
	fileName string,
	episodeHint *int,
	isSpecial bool,
	specialIndex *int,
	episodeDecimalHint *float64,
) (*Episode, bool) {
	var fileSpecial *extract.SpecialEpisodeInfo
	if !isSpecial {
		fileSpecial = extract.ExtractSpecialInfo(fileName)
	}
	effSpecial := isSpecial || (episodeHint == nil && episodeDecimalHint == nil && fileSpecial != nil)
	effSpecialIdx := specialIndex
	if effSpecialIdx == nil && fileSpecial != nil {
		idx := fileSpecial.Index
		effSpecialIdx = &idx
	}
	if effSpecial {
		if effSpecialIdx == nil || *effSpecialIdx <= 0 {
			return nil, true
		}
		return findSpecialEpisode(episodes, *effSpecialIdx), true
	}

	effDecimal := episodeDecimalHint
	if effDecimal == nil && episodeHint == nil {
		effDecimal = extract.ExtractFractionalEpisode(fileName)
	}
	if effDecimal != nil {
		return findDecimalEpisode(episodes, *effDecimal), true
	}
	return nil, false
}

func locateByEpisodeHints(
	episodes []Episode,
	episodeHint *int,
	episodeOrdinalHint *int,
	bangumiEpisodeOffset int64,
	allowReverseOffset bool,
	siblingMinEpisode *int,
	strictOffset bool,
) (*Episode, bool) {
	if episodeHint != nil && *episodeHint == 0 {
		return findByNumber(episodes, 0), true
	}

	offset := int(bangumiEpisodeOffset)
	hasValidOffset := int64(offset) == bangumiEpisodeOffset && offset != 0
	if hasValidOffset {
		if episodeHint != nil && *episodeHint-offset > 0 {
			if ep := findByNumber(episodes, *episodeHint-offset); ep != nil {
				return ep, true
			}
		}
		if strictOffset {
			return nil, true
		}
	}
	if episodeHint != nil {
		if ep := findByNumber(episodes, *episodeHint); ep != nil {
			return ep, true
		}
	}
	if episodeOrdinalHint != nil {
		if ep := locateEpisodeByOrdinal(episodes, *episodeOrdinalHint); ep != nil {
			return ep, true
		}
	}
	if hasValidOffset && episodeHint != nil && allowReverseOffset && *episodeHint+offset > 0 {
		if ep := findByNumber(episodes, *episodeHint+offset); ep != nil {
			return ep, true
		}
	}
	if episodeHint != nil && siblingMinEpisode != nil && *siblingMinEpisode > 1 {
		if rel := *episodeHint - *siblingMinEpisode + 1; rel > 0 {
			if ep := findByNumber(episodes, rel); ep != nil {
				return ep, true
			}
		}
	}
	return nil, false
}

func locateByFileNameFallback(episodes []Episode, fileName string, episodeHint, siblingMinEpisode *int) *Episode {
	if epNum := extract.ExtractEpisode(fileName); epNum != nil {
		if *epNum == 0 {
			return findByNumber(episodes, 0)
		}
		if ep := findByNumber(episodes, *epNum); ep != nil {
			return ep
		}
		if siblingMinEpisode != nil && *siblingMinEpisode > 1 {
			if rel := *epNum - *siblingMinEpisode + 1; rel > 0 {
				if ep := findByNumber(episodes, rel); ep != nil {
					return ep
				}
			}
		}
		return nil
	}
	if episodeHint != nil {
		return nil
	}
	if len(episodes) == 1 {
		ep := episodes[0]
		return &ep
	}
	var numbered []Episode
	for _, ep := range episodes {
		if n, ok := episodeNumValue(ep); ok && n > 0 {
			numbered = append(numbered, ep)
		}
	}
	if len(numbered) == 1 {
		ep := numbered[0]
		return &ep
	}
	return nil
}

func locateEpisodeCore(
	episodes []Episode,
	fileName string,
	episodeHint *int,
	episodeOrdinalHint *int,
	bangumiEpisodeOffset int64,
	allowReverseOffset bool,
	allowFileNameFallback bool,
	siblingMinEpisode *int,
	isSpecial bool,
	specialIndex *int,
	episodeDecimalHint *float64,
	strictOffset bool,
) *Episode {
	if ep, done := locateSpecialOrDecimalEpisode(episodes, fileName, episodeHint, isSpecial, specialIndex, episodeDecimalHint); done {
		return ep
	}
	if ep, done := locateByEpisodeHints(episodes, episodeHint, episodeOrdinalHint, bangumiEpisodeOffset, allowReverseOffset, siblingMinEpisode, strictOffset); done {
		return ep
	}
	if !allowFileNameFallback {
		return nil
	}
	return locateByFileNameFallback(episodes, fileName, episodeHint, siblingMinEpisode)
}
