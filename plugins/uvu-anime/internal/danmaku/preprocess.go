package danmaku

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
)

const MergeWindowSec = 5.0

type PreprocessOptions struct {
	HideScroll      bool
	HideTop         bool
	HideBottom      bool
	HideColored     bool
	MergeDuplicates bool
	ChConvert       int
	BlockedKeywords []string
	BlockedSources  []string
}

func PreprocessOptionsFromConfig(cfg config.Config) PreprocessOptions {
	return PreprocessOptions{
		HideScroll:      !cfg.DanmakuShowScroll,
		HideTop:         !cfg.DanmakuShowTop,
		HideBottom:      !cfg.DanmakuShowBottom,
		HideColored:     !cfg.DanmakuShowColored,
		MergeDuplicates: cfg.DanmakuMergeDuplicates,
		ChConvert:       cfg.DanmakuChConvert,
		BlockedKeywords: cfg.DanmakuBlockedKeywords,
		BlockedSources:  cfg.DanmakuBlockedSources,
	}
}

// NormalizeForDedup mirrors Kotlin DanmakuPreprocessor.normalizeForDedup:
// trims, lowercases, collapses whitespace runs to single space, and collapses
// >= 3 consecutive identical runes to 2 (preserving "100"!="10", "2022"!="202", "good"!="god").
func NormalizeForDedup(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	lowered := strings.ToLower(trimmed)
	var out strings.Builder
	out.Grow(len(lowered))
	var prev rune = -1
	runLen := 0
	lastWasSpace := false
	for _, r := range lowered {
		if unicode.IsSpace(r) {
			if !lastWasSpace {
				out.WriteByte(' ')
				prev = ' '
				runLen = 1
				lastWasSpace = true
			}
			continue
		}
		lastWasSpace = false
		if r == prev {
			runLen++
			if runLen <= 2 {
				out.WriteRune(r)
			}
		} else {
			prev = r
			runLen = 1
			out.WriteRune(r)
		}
	}
	return out.String()
}

type mergeBucketKey struct {
	mode dandan.Mode
	norm string
}

type mergeBucket struct {
	firstTimeSec   float64
	outputIndex    int
	representative dandan.CommentEntry
	count          int
}

func sortEntriesChronologically(entries []dandan.CommentEntry) []dandan.CommentEntry {
	for i := 1; i < len(entries); i++ {
		if entries[i-1].TimeSec > entries[i].TimeSec {
			ordered := make([]dandan.CommentEntry, len(entries))
			copy(ordered, entries)
			sort.SliceStable(ordered, func(a, b int) bool {
				return ordered[a].TimeSec < ordered[b].TimeSec
			})
			return ordered
		}
	}
	return entries
}

type keywordFilter struct {
	literals []string
	regexes  []*regexp.Regexp
}

func compileKeywordFilter(rawKeywords []string, chConvert int) keywordFilter {
	var kf keywordFilter
	if len(rawKeywords) == 0 {
		return kf
	}
	seen := make(map[string]struct{}, len(rawKeywords))
	addLiteral := func(v string) {
		if v == "" {
			return
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			kf.literals = append(kf.literals, v)
		}
	}
	convertActive := chConvert == ChConvertSimplified || chConvert == ChConvertTraditional
	for _, kw := range rawKeywords {
		trimmed := strings.TrimSpace(kw)
		if trimmed == "" {
			continue
		}
		if len(trimmed) > 3 && strings.EqualFold(trimmed[:3], "re:") {
			if pattern := strings.TrimSpace(trimmed[3:]); pattern != "" {
				if compiled, err := regexp.Compile("(?i)" + pattern); err == nil {
					kf.regexes = append(kf.regexes, compiled)
				}
			}
			continue
		}
		addLiteral(strings.ToLower(trimmed))
		// Mirror active ChConvert mode onto literal blocked keywords so Simplified keywords
		// still block Traditional danmaku (and vice versa) after conversion.
		if convertActive {
			addLiteral(strings.ToLower(ConvertChinese(trimmed, chConvert)))
		}
	}
	return kf
}

func (kf keywordFilter) empty() bool {
	return len(kf.literals) == 0 && len(kf.regexes) == 0
}

func (kf keywordFilter) matches(text string) bool {
	if kf.empty() {
		return false
	}
	lower := strings.ToLower(text)
	for _, kw := range kf.literals {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	for _, re := range kf.regexes {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

func buildBlockedSourceSet(sources []string) map[string]struct{} {
	if len(sources) == 0 {
		return nil
	}
	blocked := make(map[string]struct{}, len(sources))
	for _, src := range sources {
		if clean := strings.ToLower(strings.TrimSpace(src)); clean != "" {
			blocked[clean] = struct{}{}
		}
	}
	return blocked
}

func isEntryModeAllowed(mode dandan.Mode, opts PreprocessOptions) bool {
	switch mode {
	case dandan.ModeScroll:
		return !opts.HideScroll
	case dandan.ModeTop:
		return !opts.HideTop
	case dandan.ModeBottom:
		return !opts.HideBottom
	default:
		return false
	}
}

func flushMergedBucket(out []dandan.CommentEntry, b *mergeBucket) {
	if b != nil && b.count > 1 {
		rep := b.representative
		rep.Text = fmt.Sprintf("%s ×%d", strings.TrimSpace(rep.Text), b.count)
		out[b.outputIndex] = rep
	}
}

func mergeDuplicateEntries(filtered []dandan.CommentEntry) []dandan.CommentEntry {
	out := make([]dandan.CommentEntry, 0, len(filtered))
	buckets := make(map[mergeBucketKey]*mergeBucket, len(filtered))
	for _, e := range filtered {
		norm := NormalizeForDedup(e.Text)
		if norm == "" {
			out = append(out, e)
			continue
		}
		key := mergeBucketKey{mode: e.Mode, norm: norm}
		if existing, ok := buckets[key]; ok && e.TimeSec-existing.firstTimeSec <= MergeWindowSec {
			existing.count++
			continue
		} else {
			flushMergedBucket(out, existing)
		}
		idx := len(out)
		out = append(out, e)
		buckets[key] = &mergeBucket{
			firstTimeSec:   e.TimeSec,
			outputIndex:    idx,
			representative: e,
			count:          1,
		}
	}
	for _, b := range buckets {
		flushMergedBucket(out, b)
	}
	return out
}

// PreprocessEntries mirrors Kotlin DanmakuPreprocessor.preprocess:
// chronological sort -> filter (type, colored, case-insensitive keywords) ->
// anchored 5-second (mode, normalizedText) duplicate merge emitting "原文 ×N".
func PreprocessEntries(entries []dandan.CommentEntry, opts PreprocessOptions) []dandan.CommentEntry {
	if len(entries) == 0 {
		return nil
	}
	ordered := sortEntriesChronologically(entries)
	kwFilter := compileKeywordFilter(opts.BlockedKeywords, opts.ChConvert)
	blockedSources := buildBlockedSourceSet(opts.BlockedSources)
	convertActive := opts.ChConvert == ChConvertSimplified || opts.ChConvert == ChConvertTraditional

	filtered := make([]dandan.CommentEntry, 0, len(ordered))
	for _, e := range ordered {
		if strings.TrimSpace(e.Text) == "" {
			continue
		}
		if len(blockedSources) > 0 && e.Source != "" {
			if _, blocked := blockedSources[strings.ToLower(strings.TrimSpace(e.Source))]; blocked {
				continue
			}
		}
		if !isEntryModeAllowed(e.Mode, opts) {
			continue
		}
		if opts.HideColored && (e.Color&0xFFFFFF) != 0xFFFFFF {
			continue
		}
		if convertActive {
			// Value copy e.Text is replaced without mutating caller's entries slice,
			// preserving lossless 0<->1<->2 live switching and improving cross-script dedup merging.
			e.Text = ConvertChinese(e.Text, opts.ChConvert)
		}
		if kwFilter.matches(e.Text) {
			continue
		}
		filtered = append(filtered, e)
	}

	if !opts.MergeDuplicates || len(filtered) <= 1 {
		return filtered
	}
	return mergeDuplicateEntries(filtered)
}
