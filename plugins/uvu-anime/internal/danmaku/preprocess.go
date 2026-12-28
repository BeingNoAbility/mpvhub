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

// PreprocessEntries mirrors Kotlin DanmakuPreprocessor.preprocess:
// chronological sort -> filter (type, colored, case-insensitive keywords) ->
// anchored 5-second (mode, normalizedText) duplicate merge emitting "原文 ×N".
func PreprocessEntries(entries []dandan.CommentEntry, opts PreprocessOptions) []dandan.CommentEntry {
	if len(entries) == 0 {
		return nil
	}

	isSorted := true
	for i := 1; i < len(entries); i++ {
		if entries[i-1].TimeSec > entries[i].TimeSec {
			isSorted = false
			break
		}
	}
	ordered := entries
	if !isSorted {
		ordered = make([]dandan.CommentEntry, len(entries))
		copy(ordered, entries)
		sort.SliceStable(ordered, func(i, j int) bool {
			return ordered[i].TimeSec < ordered[j].TimeSec
		})
	}

	var keywords []string
	var regexes []*regexp.Regexp
	if len(opts.BlockedKeywords) > 0 {
		seen := make(map[string]struct{}, len(opts.BlockedKeywords))
		for _, kw := range opts.BlockedKeywords {
			trimmed := strings.TrimSpace(kw)
			if trimmed == "" {
				continue
			}
			if len(trimmed) > 3 && strings.EqualFold(trimmed[:3], "re:") {
				pattern := strings.TrimSpace(trimmed[3:])
				if pattern != "" {
					if compiled, err := regexp.Compile("(?i)" + pattern); err == nil {
						regexes = append(regexes, compiled)
					}
				}
				continue
			}
			clean := strings.ToLower(trimmed)
			if _, ok := seen[clean]; !ok {
				seen[clean] = struct{}{}
				keywords = append(keywords, clean)
			}
			// Mirror active ChConvert mode onto literal blocked keywords so Simplified keywords
			// still block Traditional danmaku (and vice versa) after conversion.
			if opts.ChConvert == ChConvertSimplified || opts.ChConvert == ChConvertTraditional {
				conv := strings.ToLower(ConvertChinese(trimmed, opts.ChConvert))
				if conv != "" {
					if _, ok := seen[conv]; !ok {
						seen[conv] = struct{}{}
						keywords = append(keywords, conv)
					}
				}
			}
		}
	}
	var blockedSources map[string]struct{}
	if len(opts.BlockedSources) > 0 {
		blockedSources = make(map[string]struct{}, len(opts.BlockedSources))
		for _, src := range opts.BlockedSources {
			clean := strings.ToLower(strings.TrimSpace(src))
			if clean != "" {
				blockedSources[clean] = struct{}{}
			}
		}
	}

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
		switch e.Mode {
		case dandan.ModeScroll:
			if opts.HideScroll {
				continue
			}
		case dandan.ModeTop:
			if opts.HideTop {
				continue
			}
		case dandan.ModeBottom:
			if opts.HideBottom {
				continue
			}
		default:
			continue
		}
		if opts.HideColored && (e.Color&0xFFFFFF) != 0xFFFFFF {
			continue
		}
		if opts.ChConvert == ChConvertSimplified || opts.ChConvert == ChConvertTraditional {
			// Value copy e.Text is replaced without mutating caller's entries slice,
			// preserving lossless 0<->1<->2 live switching and improving cross-script dedup merging.
			e.Text = ConvertChinese(e.Text, opts.ChConvert)
		}
		if len(keywords) > 0 || len(regexes) > 0 {
			lower := strings.ToLower(e.Text)
			blocked := false
			for _, kw := range keywords {
				if strings.Contains(lower, kw) {
					blocked = true
					break
				}
			}
			if !blocked {
				for _, re := range regexes {
					if re.MatchString(e.Text) {
						blocked = true
						break
					}
				}
			}
			if blocked {
				continue
			}
		}
		filtered = append(filtered, e)
	}

	if !opts.MergeDuplicates || len(filtered) <= 1 {
		return filtered
	}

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
		} else {
			if existing != nil && existing.count > 1 {
				rep := existing.representative
				rep.Text = fmt.Sprintf("%s ×%d", strings.TrimSpace(rep.Text), existing.count)
				out[existing.outputIndex] = rep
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
	}

	for _, b := range buckets {
		if b.count > 1 {
			rep := b.representative
			rep.Text = fmt.Sprintf("%s ×%d", strings.TrimSpace(rep.Text), b.count)
			out[b.outputIndex] = rep
		}
	}
	return out
}
