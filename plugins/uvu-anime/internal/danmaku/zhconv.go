package danmaku

import (
	"strings"
	"unicode/utf8"
)

const (
	ChConvertOriginal    = 0
	ChConvertSimplified  = 1
	ChConvertTraditional = 2
)

var (
	maxT2SPhraseRunes = computeMaxPhraseRunes(zhT2SPhrases)
	maxS2TPhraseRunes = computeMaxPhraseRunes(zhS2TPhrases)
)

func computeMaxPhraseRunes(phrases map[string]string) int {
	maxLen := 0
	for k := range phrases {
		if n := utf8.RuneCountInString(k); n > maxLen {
			maxLen = n
		}
	}
	return maxLen
}

func hasNonASCIIByte(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

func zhConvTables(mode int) (map[rune]rune, map[string]string, int) {
	if mode == ChConvertSimplified {
		return zhT2SChar, zhT2SPhrases, maxT2SPhraseRunes
	}
	return zhS2TChar, zhS2TPhrases, maxS2TPhraseRunes
}

func matchLongestPhrase(runes []rune, start, maxPhrase int, phraseMap map[string]string) (string, int, bool, bool) {
	if maxPhrase < 2 || runes[start] < utf8.RuneSelf {
		return "", 0, false, false
	}
	limit := min(maxPhrase, len(runes)-start)
	for l := limit; l >= 2; l-- {
		cand := string(runes[start : start+l])
		if repl, ok := phraseMap[cand]; ok {
			return repl, l, repl != cand, true
		}
	}
	return "", 0, false, false
}

// ConvertChinese converts text according to DanmakuChConvert mode:
// 0 = keep original, 1 = Traditional -> Simplified, 2 = Simplified -> Traditional.
// Zero external dependencies; uses OpenCC-derived static phrase & BMP CJK tables.
func ConvertChinese(text string, mode int) string {
	if text == "" || (mode != ChConvertSimplified && mode != ChConvertTraditional) || !hasNonASCIIByte(text) {
		return text
	}
	charMap, phraseMap, maxPhrase := zhConvTables(mode)

	runes := []rune(text)
	var b strings.Builder
	b.Grow(len(text))

	changed := false
	for i := 0; i < len(runes); {
		if repl, length, diff, ok := matchLongestPhrase(runes, i, maxPhrase, phraseMap); ok {
			b.WriteString(repl)
			if diff {
				changed = true
			}
			i += length
			continue
		}
		r := runes[i]
		if mapped, ok := charMap[r]; ok {
			b.WriteRune(mapped)
			if mapped != r {
				changed = true
			}
		} else {
			b.WriteRune(r)
		}
		i++
	}
	if !changed {
		return text
	}
	return b.String()
}
