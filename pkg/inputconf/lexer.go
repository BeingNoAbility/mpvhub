package inputconf

import "strings"

func hexNibble(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func decodeHexByte(s string, pos int) (byte, bool) {
	if pos+2 > len(s) {
		return 0, false
	}
	hi, ok1 := hexNibble(s[pos])
	lo, ok2 := hexNibble(s[pos+1])
	if !ok1 || !ok2 {
		return 0, false
	}
	return (hi << 4) | lo, true
}

func decodeHexRune(s string, pos, width int) (rune, bool) {
	if pos+width > len(s) {
		return 0, false
	}
	var val rune
	for i := 0; i < width; i++ {
		n, ok := hexNibble(s[pos+i])
		if !ok {
			return 0, false
		}
		val = (val << 4) | rune(n)
	}
	if val < 0 || val > 0x10ffff {
		return 0, false
	}
	return val, true
}

func decodeDoubleQuoted(s string) (string, int) {
	var b strings.Builder
	for i := 1; i < len(s); {
		ch := s[i]
		if ch == '"' {
			return b.String(), i + 1
		}
		if ch == '\\' && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case '\\', '"', '\'':
				b.WriteByte(next)
				i += 2
			case 'n':
				b.WriteByte('\n')
				i += 2
			case 'r':
				b.WriteByte('\r')
				i += 2
			case 't':
				b.WriteByte('\t')
				i += 2
			case 'e':
				b.WriteByte(0x1b)
				i += 2
			case 'x':
				if bt, ok := decodeHexByte(s, i+2); ok {
					b.WriteByte(bt)
					i += 4
					continue
				}
				b.WriteByte(next)
				i += 2
			case 'u':
				if r, ok := decodeHexRune(s, i+2, 4); ok {
					b.WriteRune(r)
					i += 6
					continue
				}
				b.WriteByte(next)
				i += 2
			case 'U':
				if r, ok := decodeHexRune(s, i+2, 8); ok {
					b.WriteRune(r)
					i += 10
					continue
				}
				b.WriteByte(next)
				i += 2
			default:
				b.WriteByte(next)
				i += 2
			}
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String(), len(s)
}

func decodeSingleQuoted(s string) (string, int) {
	if idx := strings.IndexByte(s[1:], '\''); idx >= 0 {
		return s[1 : 1+idx], idx + 2
	}
	return s[1:], len(s)
}

func decodeCustomQuoted(s string) (string, int) {
	if len(s) < 2 {
		return s, len(s)
	}
	delim := s[1]
	for i := 2; i < len(s); i++ {
		if s[i] == delim && i+1 < len(s) && s[i+1] == '`' {
			return s[2:i], i + 2
		}
	}
	return s[2:], len(s)
}

func consumeQuotedSpan(s string, i int) (val string, next int, quoted bool) {
	switch s[i] {
	case '"':
		v, n := decodeDoubleQuoted(s[i:])
		return v, i + n, true
	case '\'':
		v, n := decodeSingleQuoted(s[i:])
		return v, i + n, true
	case '`':
		if i+1 < len(s) {
			v, n := decodeCustomQuoted(s[i:])
			return v, i + n, true
		}
	}
	return "", i, false
}

// splitCommandAndCommentFlag splits an input.conf command tail at the first unquoted '#'
// while respecting mpv double-quoted strings (with C/Unicode escapes), single-quoted strings,
// and mpv custom quotes “ `<c>...<c>` “. Preserves uosc '#!' and '#menu:' prefixes intact.
func splitCommandAndCommentFlag(rest string) (cmd, comment string, hasHash bool) {
	atTokenStart := true
	for i := 0; i < len(rest); {
		if atTokenStart {
			if _, next, ok := consumeQuotedSpan(rest, i); ok {
				i = next
				atTokenStart = true
				continue
			}
		}
		ch := rest[i]
		if ch == '#' {
			return strings.TrimSpace(rest[:i]), strings.TrimSpace(rest[i+1:]), true
		}
		atTokenStart = ch == ' ' || ch == '\t' || ch == ';'
		i++
	}
	return strings.TrimSpace(rest), "", false
}

func splitSemicolonQuoteAware(cmd string) []string {
	var parts []string
	start := 0
	atTokenStart := true
	for i := 0; i < len(cmd); {
		if atTokenStart {
			if _, next, ok := consumeQuotedSpan(cmd, i); ok {
				i = next
				atTokenStart = true
				continue
			}
		}
		ch := cmd[i]
		if ch == ';' {
			parts = append(parts, cmd[start:i])
			i++
			start = i
			atTokenStart = true
			continue
		}
		atTokenStart = ch == ' ' || ch == '\t'
		i++
	}
	parts = append(parts, cmd[start:])
	return parts
}

// tokenizeMpvSubcommand lexes a single mpv input subcommand into unquoted, escape-decoded tokens,
// matching real mpv v0.42 tokenization for "...", '...', `<c>...<c>`, and adjacent quoted tokens.
func tokenizeMpvSubcommand(sub string) []string {
	var tokens []string
	for i := 0; i < len(sub); {
		for i < len(sub) && (sub[i] == ' ' || sub[i] == '\t') {
			i++
		}
		if i >= len(sub) {
			break
		}
		if val, next, ok := consumeQuotedSpan(sub, i); ok {
			tokens = append(tokens, val)
			i = next
			continue
		}
		start := i
		for i < len(sub) && sub[i] != ' ' && sub[i] != '\t' {
			i++
		}
		tokens = append(tokens, sub[start:i])
	}
	return tokens
}

func isSectionToken(tok string) bool {
	return len(tok) >= 3 && tok[0] == '{' && tok[len(tok)-1] == '}'
}
