package osd

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/danmaku"
)

const (
	OverlayIDDanmaku = 10
	OverlayIDHud     = 20
	OverlayIDToast   = 21
)

type HUDMode string

const (
	HUDNone        HUDMode = "none"
	HUDComments    HUDMode = "comments"
	HUDManualMatch HUDMode = "manual_match"
)

type CommentsTab string

const (
	TabEpisodeComments CommentsTab = "episode"
	TabSubjectReviews  CommentsTab = "reviews"
)

type CommentsSortMode string

const (
	SortDefault CommentsSortMode = "default"
	SortHot     CommentsSortMode = "hot"
	SortLatest  CommentsSortMode = "latest"
)

func (m CommentsSortMode) Label() string {
	return m.LabelForLocale(true)
}

func (m CommentsSortMode) LabelForLocale(zh bool) string {
	if !zh {
		switch m {
		case SortHot:
			return "Hot"
		case SortLatest:
			return "Latest"
		default:
			return "Default"
		}
	}
	switch m {
	case SortHot:
		return "热门"
	case SortLatest:
		return "最新"
	default:
		return "默认"
	}
}

func isZhHUD(locale string) bool {
	loc := strings.ToLower(strings.TrimSpace(locale))
	return loc == "" || strings.HasPrefix(loc, "zh")
}

func pickHUDLoc(zh bool, zhText, enText string) string {
	if zh {
		return zhText
	}
	return enText
}

func (m CommentsSortMode) Next() CommentsSortMode {
	switch m {
	case SortDefault:
		return SortHot
	case SortHot:
		return SortLatest
	default:
		return SortDefault
	}
}

type SearchTarget string

const (
	SearchTargetDanmaku SearchTarget = "danmaku"
	SearchTargetBangumi SearchTarget = "bangumi"
)

type SearchCandidate struct {
	ID       int64
	Title    string
	Subtitle string
	Episode  *dandan.Episode
}

type CommentsState struct {
	Tab                CommentsTab
	SortMode           CommentsSortMode
	FontName           string
	Locale             string
	Loading            bool
	ErrorText          string
	SubjectID          *int64
	SubjectTitle       string
	EpisodeID          *int64
	EpisodeTitle       string
	EpisodeSort        *int
	AttributionSrc     bangumi.AttributionSource
	Conflict           bool
	Threads            []bangumi.EpisodeCommentThread
	Reviews            []bangumi.SubjectReviewSummary
	ReviewTotal        int
	SelectedIdx        int
	PageOffset         int
	ExpandedThreadID   int64
	SelectedThread     *bangumi.EpisodeCommentThread
	ThreadDetailScroll int
	SelectedReview     *bangumi.ReviewDetail
	DetailScroll       int
	SpoilerRevealed    bool
}

type ManualSearchState struct {
	Target          SearchTarget
	FontName        string
	Locale          string
	Keyword         string
	Loading         bool
	ErrorText       string
	Candidates      []SearchCandidate // current page slice (max 8 visible per page)
	AllCandidates   []SearchCandidate // full Step-1 anime/subject list
	AllEpisodes     []SearchCandidate // full Step-2 episode list
	Page            int
	SavedAnimePage  int
	SavedAnimeIdx   int
	SelectedIdx     int
	PickingEpisodes bool
	PickedAnime     *SearchCandidate
	PromptActive    bool
}

type HUDRender struct {
	Data         string
	VisibleLines []string
	ResX         int
	ResY         int
}

// HUDCanvasForOSD computes an aspect-aware virtual canvas (fixed ResY=1080)
// so HUD drawers never clip or stretch on 4:3, split-screen, or ultrawide windows.
func HUDCanvasForOSD(osdW, osdH int) (int, int) {
	if osdW <= 0 || osdH <= 0 {
		return danmaku.CanonicalPlayResX, danmaku.CanonicalPlayResY
	}
	resX := int(math.Round(float64(danmaku.CanonicalPlayResY) * float64(osdW) / float64(osdH)))
	if resX < 1080 {
		resX = 1080
	}
	if resX > 2560 {
		resX = 2560
	}
	return resX, danmaku.CanonicalPlayResY
}

func effectiveHUDFont(fontName string) string {
	clean := strings.NewReplacer("{", "", "}", "", "\\", "", "\r", "", "\n", "", ",", "").Replace(strings.TrimSpace(fontName))
	if clean != "" {
		return clean
	}
	return config.DefaultFontNameForOS()
}

func wrapRunes(s string, maxUnits int) []string {
	if maxUnits < 8 {
		maxUnits = 8
	}
	var out []string
	var cur []rune
	units := 0
	flush := func() {
		if len(cur) > 0 {
			out = append(out, string(cur))
			cur = nil
			units = 0
		}
	}
	for _, r := range s {
		if r == '\r' {
			continue
		}
		if r == '\n' {
			flush()
			continue
		}
		w := 1
		if r > 0x7f {
			w = 2
		}
		if units+w > maxUnits && len(cur) > 0 {
			flush()
		}
		cur = append(cur, r)
		units += w
	}
	flush()
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}

// wrapASSText wraps ASS-formatted rich text (containing {\b1}, {\1c&H...&}, etc.)
// without splitting inside {...} override blocks, carrying active inline styles across line breaks.
func wrapASSText(s string, maxUnits int) []string {
	if maxUnits < 8 {
		maxUnits = 8
	}
	var out []string
	var cur strings.Builder
	units := 0
	var activeBold, activeItalic, activeUnder, activeStrike bool
	var activeColor string

	buildPrefix := func() string {
		var p strings.Builder
		if activeBold {
			p.WriteString(`\b1`)
		}
		if activeItalic {
			p.WriteString(`\i1`)
		}
		if activeUnder {
			p.WriteString(`\u1`)
		}
		if activeStrike {
			p.WriteString(`\s1`)
		}
		if activeColor != "" {
			p.WriteString(`\1c&H` + activeColor + `&`)
		}
		if p.Len() == 0 {
			return ""
		}
		return "{" + p.String() + "}"
	}

	updateStyleState := func(tagBody string) {
		if strings.Contains(tagBody, `\b1`) {
			activeBold = true
		} else if strings.Contains(tagBody, `\b0`) {
			activeBold = false
		}
		if strings.Contains(tagBody, `\i1`) {
			activeItalic = true
		} else if strings.Contains(tagBody, `\i0`) {
			activeItalic = false
		}
		if strings.Contains(tagBody, `\u1`) {
			activeUnder = true
		} else if strings.Contains(tagBody, `\u0`) {
			activeUnder = false
		}
		if strings.Contains(tagBody, `\s1`) {
			activeStrike = true
		} else if strings.Contains(tagBody, `\s0`) {
			activeStrike = false
		}
		if idx := strings.LastIndex(tagBody, `\1c&H`); idx >= 0 {
			rest := tagBody[idx+5:]
			if end := strings.IndexByte(rest, '&'); end > 0 {
				activeColor = rest[:end]
			}
		}
	}

	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
			units = 0
		}
	}

	for i := 0; i < len(s); {
		if s[i] == '{' {
			// Escaped brace \{ is handled when i points to '\'; bare '{' starts an ASS override block.
			closeIdx := strings.IndexByte(s[i+1:], '}')
			if closeIdx >= 0 {
				block := s[i : i+2+closeIdx]
				cur.WriteString(block)
				updateStyleState(s[i+1 : i+1+closeIdx])
				i += 2 + closeIdx
				continue
			}
		}
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '{' || s[i+1] == '}') {
			if units+1 > maxUnits && units > 0 {
				flush()
				cur.WriteString(buildPrefix())
			}
			cur.WriteString(s[i : i+2])
			units++
			i += 2
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == '\r' {
			continue
		}
		if r == '\n' {
			flush()
			cur.WriteString(buildPrefix())
			continue
		}
		w := 1
		if r > 0x7f {
			w = 2
		}
		if units+w > maxUnits && units > 0 {
			flush()
			cur.WriteString(buildPrefix())
		}
		cur.WriteRune(r)
		units += w
	}
	if units > 0 || len(out) == 0 {
		out = append(out, cur.String())
	}
	return out
}
