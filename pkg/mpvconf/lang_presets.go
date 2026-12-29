package mpvconf

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	maxLangTags    = 32
	maxLangListLen = 256
)

var (
	// ErrInvalidLangList is returned when slang or alang fails strict language-tag validation.
	ErrInvalidLangList = errors.New("invalid language preference list")
	reValidLangTag     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
)

// LanguagePreset defines one curated bilingual (EN/ZH) alang/slang language priority preset.
type LanguagePreset struct {
	ID      string `json:"id"`
	LabelEN string `json:"labelEn"`
	LabelZH string `json:"labelZh"`
	DescEN  string `json:"descEn"`
	DescZH  string `json:"descZh"`
	Alang   string `json:"alang"`
	Slang   string `json:"slang"`
}

var curatedLanguagePresets = []LanguagePreset{
	{
		ID:      "anime-zh-hans",
		LabelEN: "Anime: JP Audio + Simplified Chinese Subs",
		LabelZH: "追番：日语原声 + 简中字幕",
		DescEN:  "Prefer Japanese audio with Simplified Chinese (BCP-47 + fansub tags) subtitles, falling back to Traditional Chinese and English.",
		DescZH:  "优先选择日语原声音轨与简体中文字幕（优先匹配 BCP-47 与字幕组简中标签），次选繁中与英语。",
		Alang:   "jpn,ja,zh-Hans,zh-CN,zh,chi,zho,en",
		Slang:   "zh-Hans,zh-CN,chs,sc,zh,chi,zho,zh-Hant,cht,tc,en",
	},
	{
		ID:      "anime-zh-hant",
		LabelEN: "Anime: JP Audio + Traditional Chinese Subs",
		LabelZH: "追番：日语原声 + 繁中字幕",
		DescEN:  "Prefer Japanese audio with Traditional Chinese (BCP-47 + fansub tags) subtitles, falling back to Simplified Chinese and English.",
		DescZH:  "优先选择日语原声音轨与繁体中文字幕（优先匹配 BCP-47 与字幕组繁中标签），次选简中与英语。",
		Alang:   "jpn,ja,zh-Hant,zh-TW,zh-HK,zh,chi,zho,en",
		Slang:   "zh-Hant,zh-TW,zh-HK,cht,tc,zh,chi,zho,zh-Hans,chs,sc,en",
	},
	{
		ID:      "anime-en",
		LabelEN: "Anime: JP Audio + English Subs",
		LabelZH: "追番：日语原声 + 英文字幕",
		DescEN:  "Prefer Japanese audio with English subtitles.",
		DescZH:  "优先选择日语原声音轨与英文字幕。",
		Alang:   "jpn,ja,en,eng",
		Slang:   "en,eng,en-US,en-GB",
	},
	{
		ID:      "zh-hans",
		LabelEN: "Simplified Chinese Priority",
		LabelZH: "简体中文优先",
		DescEN:  "Prefer Simplified Chinese for both audio and subtitles, falling back to English.",
		DescZH:  "音轨与字幕均优先选择简体中文，其次回退英语。",
		Alang:   "zh-Hans,zh-CN,zh,chi,zho,cmn,en",
		Slang:   "zh-Hans,zh-CN,chs,sc,zh,chi,zho,en",
	},
	{
		ID:      "zh-hant",
		LabelEN: "Traditional Chinese Priority",
		LabelZH: "繁体中文优先",
		DescEN:  "Prefer Traditional Chinese for both audio and subtitles, falling back to English.",
		DescZH:  "音轨与字幕均优先选择繁体中文，其次回退英语。",
		Alang:   "zh-Hant,zh-TW,zh-HK,zh,chi,zho,en",
		Slang:   "zh-Hant,zh-TW,zh-HK,cht,tc,zh,chi,zho,en",
	},
	{
		ID:      "en-priority",
		LabelEN: "English Priority",
		LabelZH: "英语优先",
		DescEN:  "Prefer English for both audio and subtitles.",
		DescZH:  "音轨与字幕均优先选择英语。",
		Alang:   "en,eng,en-US,en-GB",
		Slang:   "en,eng,en-US,en-GB",
	},
}

// LanguagePresets returns a fresh copy of the 6 curated EN/ZH alang/slang presets.
func LanguagePresets() []LanguagePreset {
	out := make([]LanguagePreset, len(curatedLanguagePresets))
	copy(out, curatedLanguagePresets)
	return out
}

// ValidateLangList validates and normalizes an mpv slang/alang comma-separated language list.
// Empty or whitespace-only input is explicitly valid and returns ("", nil) for Reset to Default.
// Non-empty input rejects ASCII control chars (< 0x20, 0x7f), empty segments (e.g. "en,,ja"),
// > 32 tags, normalized length > 256 bytes, and tags not matching ^[A-Za-z0-9_-]{1,32}$.
func ValidateLangList(raw string) (string, error) {
	if hasControlChar(raw) {
		return "", fmt.Errorf("%w: contains disallowed control characters", ErrInvalidLangList)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parts := strings.Split(trimmed, ",")
	if len(parts) > maxLangTags {
		return "", fmt.Errorf("%w: too many language tags (%d > %d)", ErrInvalidLangList, len(parts), maxLangTags)
	}
	tags := make([]string, 0, len(parts))
	for _, p := range parts {
		tag := strings.TrimSpace(p)
		if tag == "" {
			return "", fmt.Errorf("%w: empty language tag in comma-separated list", ErrInvalidLangList)
		}
		if !reValidLangTag.MatchString(tag) {
			return "", fmt.Errorf("%w: invalid language tag %q (expected [A-Za-z0-9_-]{1,32})", ErrInvalidLangList, tag)
		}
		tags = append(tags, tag)
	}
	norm := strings.Join(tags, ",")
	if len(norm) > maxLangListLen {
		return "", fmt.Errorf("%w: normalized list length %d exceeds limit %d", ErrInvalidLangList, len(norm), maxLangListLen)
	}
	return norm, nil
}
