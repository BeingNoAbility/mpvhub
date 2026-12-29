package registry

import "strings"

func matchLuaLongBracket(src string, pos int) (eqs int, openLen int, ok bool) {
	n := len(src)
	if pos >= n || src[pos] != '[' {
		return 0, 0, false
	}
	j := pos + 1
	for j < n && src[j] == '=' {
		j++
	}
	if j < n && src[j] == '[' {
		return j - (pos + 1), j - pos + 1, true
	}
	return 0, 0, false
}

func consumeQuotedString(out *strings.Builder, src string, i int, esc byte, stopOnNewline bool) int {
	n := len(src)
	quote := src[i]
	out.WriteByte(quote)
	i++
	for i < n {
		ch := src[i]
		out.WriteByte(ch)
		i++
		if esc != 0 && ch == esc && i < n {
			out.WriteByte(src[i])
			i++
			continue
		}
		if ch == quote || (stopOnNewline && ch == '\n') {
			break
		}
	}
	return i
}

func skipToNewline(src string, i int) int {
	n := len(src)
	for i < n && src[i] != '\n' {
		i++
	}
	return i
}

func writeNewlinesInRange(out *strings.Builder, src string, start, end int) {
	for k := start; k < end; k++ {
		if src[k] == '\n' {
			out.WriteByte('\n')
		}
	}
}

func consumeLuaLongComment(out *strings.Builder, src string, i int) (int, bool) {
	eqs, openLen, ok := matchLuaLongBracket(src, i+2)
	if !ok {
		return i, false
	}
	closeTok := "]" + strings.Repeat("=", eqs) + "]"
	end := strings.Index(src[i+2+openLen:], closeTok)
	if end >= 0 {
		endIdx := i + 2 + openLen + end + len(closeTok)
		writeNewlinesInRange(out, src, i, endIdx)
		return endIdx, true
	}
	// Unclosed block comment: fail-closed (do not erase remainder of file).
	out.WriteByte(src[i])
	return i + 1, true
}

func stripLuaComments(src string) string {
	var out strings.Builder
	out.Grow(len(src))
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		// Short quoted strings: '...' or "..." with backslash escapes
		if c == '\'' || c == '"' {
			i = consumeQuotedString(&out, src, i, '\\', true)
			continue
		}
		// Lua long strings: [=[...]=] (NOT comments — preserve verbatim so "--[[" inside never starts a comment!)
		if c == '[' {
			if eqs, openLen, ok := matchLuaLongBracket(src, i); ok {
				closeTok := "]" + strings.Repeat("=", eqs) + "]"
				end := strings.Index(src[i+openLen:], closeTok)
				if end < 0 {
					out.WriteString(src[i:])
					return out.String()
				}
				endIdx := i + openLen + end + len(closeTok)
				out.WriteString(src[i:endIdx])
				i = endIdx
				continue
			}
		}
		// Lua comments: --[[...]] / --[=[...]=] or single-line --...
		if c == '-' && i+1 < n && src[i+1] == '-' {
			if nextIdx, handled := consumeLuaLongComment(&out, src, i); handled {
				i = nextIdx
				continue
			}
			i = skipToNewline(src, i+2)
			continue
		}
		out.WriteByte(c)
		i++
	}
	return out.String()
}

func isJSIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func canPrecedeJSRegex(prevNonSpace byte, prevIdent string) bool {
	if prevNonSpace == 0 {
		return true
	}
	switch prevNonSpace {
	case '(', ',', '=', ':', ';', '!', '&', '|', '?', '{', '}', '[', '+', '-', '*', '~', '%', '^', '<', '>':
		return true
	}
	switch prevIdent {
	case "return", "case", "typeof", "void", "delete", "in", "of", "throw", "new", "else", "do", "yield", "await":
		return true
	}
	return false
}

type jsCommentStripper struct {
	src            string
	out            strings.Builder
	i              int
	tmplBraceDepth []int
	prevNonSpace   byte
	prevIdent      string
}

func (s *jsCommentStripper) scanTemplateChunk() {
	n := len(s.src)
	for s.i < n {
		ch := s.src[s.i]
		if ch == '\\' && s.i+1 < n {
			s.out.WriteByte(ch)
			s.out.WriteByte(s.src[s.i+1])
			s.i += 2
			continue
		}
		if ch == '`' {
			s.out.WriteByte(ch)
			s.i++
			s.prevNonSpace = '`'
			s.prevIdent = ""
			return
		}
		if ch == '$' && s.i+1 < n && s.src[s.i+1] == '{' {
			s.out.WriteString("${")
			s.i += 2
			s.tmplBraceDepth = append(s.tmplBraceDepth, 0)
			s.prevNonSpace = '{'
			s.prevIdent = ""
			return
		}
		s.out.WriteByte(ch)
		s.i++
	}
}

func (s *jsCommentStripper) handleTemplateBrace(c byte) bool {
	if len(s.tmplBraceDepth) == 0 {
		return false
	}
	if c == '{' {
		s.tmplBraceDepth[len(s.tmplBraceDepth)-1]++
		s.out.WriteByte(c)
		s.i++
		s.prevNonSpace = '{'
		s.prevIdent = ""
		return true
	}
	if c != '}' {
		return false
	}
	s.out.WriteByte(c)
	s.i++
	top := len(s.tmplBraceDepth) - 1
	if s.tmplBraceDepth[top] == 0 {
		s.tmplBraceDepth = s.tmplBraceDepth[:top]
		s.scanTemplateChunk()
	} else {
		s.tmplBraceDepth[top]--
		s.prevNonSpace = '}'
		s.prevIdent = ""
	}
	return true
}

func (s *jsCommentStripper) tryScanRegexLiteral() bool {
	if !canPrecedeJSRegex(s.prevNonSpace, s.prevIdent) {
		return false
	}
	n := len(s.src)
	j := s.i + 1
	inClass := false
	for j < n && s.src[j] != '\n' {
		ch := s.src[j]
		if ch == '\\' && j+1 < n && s.src[j+1] != '\n' {
			j += 2
			continue
		}
		if ch == '[' {
			inClass = true
		} else if ch == ']' {
			inClass = false
		} else if ch == '/' && !inClass {
			j++
			s.out.WriteString(s.src[s.i:j])
			s.i = j
			s.prevNonSpace = '/'
			s.prevIdent = ""
			return true
		}
		j++
	}
	return false
}

func (s *jsCommentStripper) handleSlash() bool {
	if s.src[s.i] != '/' || s.i+1 >= len(s.src) {
		return false
	}
	switch s.src[s.i+1] {
	case '/':
		s.i = skipToNewline(s.src, s.i+2)
		return true
	case '*':
		end := strings.Index(s.src[s.i+2:], "*/")
		if end >= 0 {
			endIdx := s.i + 2 + end + 2
			writeNewlinesInRange(&s.out, s.src, s.i, endIdx)
			s.i = endIdx
			return true
		}
		// Unclosed block comment: fail-closed (do not erase remainder of file).
		s.out.WriteByte('/')
		s.i++
		return true
	default:
		return s.tryScanRegexLiteral()
	}
}

func stripJSComments(src string) string {
	s := jsCommentStripper{src: src}
	s.out.Grow(len(src))
	n := len(src)

	for s.i < n {
		c := src[s.i]
		if c == '\'' || c == '"' {
			s.i = consumeQuotedString(&s.out, src, s.i, '\\', true)
			s.prevNonSpace = c
			s.prevIdent = ""
			continue
		}
		if c == '`' {
			s.out.WriteByte(c)
			s.i++
			s.scanTemplateChunk()
			continue
		}
		if s.handleTemplateBrace(c) || s.handleSlash() {
			continue
		}
		if isJSIdentChar(c) {
			start := s.i
			for s.i < n && isJSIdentChar(src[s.i]) {
				s.out.WriteByte(src[s.i])
				s.i++
			}
			s.prevIdent = src[start:s.i]
			s.prevNonSpace = src[s.i-1]
			continue
		}
		s.out.WriteByte(c)
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			s.prevNonSpace = c
			s.prevIdent = ""
		}
		s.i++
	}
	return s.out.String()
}

func consumePythonTripleQuoted(out *strings.Builder, src string, i int) int {
	n := len(src)
	quote := src[i]
	out.WriteString(src[i : i+3])
	i += 3
	for i < n {
		ch := src[i]
		if ch == '\\' && i+1 < n {
			out.WriteByte(ch)
			out.WriteByte(src[i+1])
			i += 2
			continue
		}
		if ch == quote && i+2 < n && src[i+1] == quote && src[i+2] == quote {
			out.WriteString(src[i : i+3])
			return i + 3
		}
		out.WriteByte(ch)
		i++
	}
	return i
}

func stripPythonComments(src string) string {
	var out strings.Builder
	out.Grow(len(src))
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		if c == '\'' || c == '"' {
			if i+2 < n && src[i+1] == c && src[i+2] == c {
				i = consumePythonTripleQuoted(&out, src, i)
				continue
			}
			i = consumeQuotedString(&out, src, i, '\\', true)
			continue
		}
		if c == '#' {
			i = skipToNewline(src, i)
			continue
		}
		out.WriteByte(c)
		i++
	}
	return out.String()
}

func isShellCommentBoundary(prev byte) bool {
	return prev == ' ' || prev == '\t' || prev == '\n' || prev == '\r' || prev == ';' || prev == '(' || prev == '|' || prev == '&'
}

func stripShellComments(src, ext string) string {
	var out strings.Builder
	out.Grow(len(src))
	n := len(src)
	doubleEsc := byte('\\')
	if ext == ".ps1" {
		doubleEsc = '`'
	}
	for i := 0; i < n; {
		c := src[i]
		if c == '\'' {
			i = consumeQuotedString(&out, src, i, 0, false)
			continue
		}
		if c == '"' {
			i = consumeQuotedString(&out, src, i, doubleEsc, false)
			continue
		}
		// PowerShell <# ... #> block comments
		if ext == ".ps1" && c == '<' && i+1 < n && src[i+1] == '#' {
			if end := strings.Index(src[i+2:], "#>"); end >= 0 {
				endIdx := i + 2 + end + 2
				writeNewlinesInRange(&out, src, i, endIdx)
				i = endIdx
				continue
			}
		}
		if c == '#' && (ext == ".ps1" || i == 0 || isShellCommentBoundary(src[i-1])) {
			i = skipToNewline(src, i)
			continue
		}
		out.WriteByte(c)
		i++
	}
	return out.String()
}

// stripBlockComments removes comments (block and single-line) using a string-literal and
// escape-aware lexer while preserving exact newline counts so line numbers remain 100% accurate.
func stripBlockComments(src, ext string) string {
	switch ext {
	case ".lua":
		return stripLuaComments(src)
	case ".js", ".mjs":
		return stripJSComments(src)
	case ".py":
		return stripPythonComments(src)
	case ".sh", ".ps1":
		return stripShellComments(src, ext)
	default:
		return src
	}
}
