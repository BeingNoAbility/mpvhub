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

// ConvertChinese converts text according to DanmakuChConvert mode:
// 0 = keep original, 1 = Traditional -> Simplified, 2 = Simplified -> Traditional.
// Zero external dependencies; uses OpenCC-derived static phrase & BMP CJK tables.
func ConvertChinese(text string, mode int) string {
	if text == "" || (mode != ChConvertSimplified && mode != ChConvertTraditional) {
		return text
	}
	hasNonASCII := false
	for i := 0; i < len(text); i++ {
		if text[i] >= utf8.RuneSelf {
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII {
		return text
	}

	var charMap map[rune]rune
	var phraseMap map[string]string
	var maxPhrase int
	if mode == ChConvertSimplified {
		charMap = zhT2SChar
		phraseMap = zhT2SPhrases
		maxPhrase = maxT2SPhraseRunes
	} else {
		charMap = zhS2TChar
		phraseMap = zhS2TPhrases
		maxPhrase = maxS2TPhraseRunes
	}

	runes := []rune(text)
	n := len(runes)
	var b strings.Builder
	b.Grow(len(text))

	changed := false
	for i := 0; i < n; {
		if maxPhrase >= 2 && runes[i] >= utf8.RuneSelf {
			limit := maxPhrase
			if i+limit > n {
				limit = n - i
			}
			matched := false
			for l := limit; l >= 2; l-- {
				cand := string(runes[i : i+l])
				if repl, ok := phraseMap[cand]; ok {
					b.WriteString(repl)
					if repl != cand {
						changed = true
					}
					i += l
					matched = true
					break
				}
			}
			if matched {
				continue
			}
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
