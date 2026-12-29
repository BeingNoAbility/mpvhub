package inputconf

import (
	"bytes"
	"strings"
)

const utf8BOM = "\xEF\xBB\xBF"

func findPairedAnchorInfo(lines []string) (mask []bool, hasAnchor bool, beginLine, endLine int) {
	mask = make([]bool, len(lines))
	beginIdx := -1
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		switch trim {
		case ManagedAnchorBegin:
			beginIdx = i
		case ManagedAnchorEnd:
			if beginIdx >= 0 {
				for j := beginIdx; j <= i; j++ {
					mask[j] = true
				}
				hasAnchor = true
				beginLine = beginIdx + 1
				endLine = i + 1
				beginIdx = -1
			}
		}
	}
	return mask, hasAnchor, beginLine, endLine
}

func splitCommandAndComment(rest string) (cmd, comment string) {
	cmd, comment, _ = splitCommandAndCommentFlag(rest)
	return cmd, comment
}

func nextToken(s string) (tok, rest string) {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return "", ""
	}
	idx := strings.IndexAny(s, " \t")
	if idx < 0 {
		return s, ""
	}
	return s[:idx], strings.TrimLeft(s[idx+1:], " \t")
}

func isIgnoreCommand(cmd string) bool {
	if len(splitSemicolonQuoteAware(cmd)) > 1 {
		return false
	}
	tokens := tokenizeMpvSubcommand(strings.TrimSpace(cmd))
	i := 0
	for i < len(tokens) && mpvCommandPrefixes[strings.ToLower(tokens[i])] {
		i++
	}
	return i < len(tokens) && i == len(tokens)-1 && strings.EqualFold(tokens[i], "ignore")
}

// parseBindingLine parses a non-blank, non-comment input.conf line using mpv's native
// `<key> [{section}] <command> [# comment]` syntax (verified against real mpv 0.42).
func parseBindingLine(rawLine string) Line {
	key, rest := nextToken(rawLine)
	section := ""
	if strings.HasPrefix(rest, "{") {
		cand, after := nextToken(rest)
		if isSectionToken(cand) {
			sec := strings.TrimSpace(cand[1 : len(cand)-1])
			if sec != "" && !strings.EqualFold(sec, "default") {
				section = sec
			}
			rest = after
		}
	}
	cmd, comment := splitCommandAndComment(rest)
	return Line{
		Kind:        LineBinding,
		Raw:         rawLine,
		Section:     section,
		Key:         key,
		NormKey:     NormalizeKeyToken(key),
		Command:     cmd,
		Comment:     comment,
		IsIgnore:    isIgnoreCommand(cmd),
		Risk:        ClassifyCommandRisk(cmd),
		KeyWarnings: CheckKeyWarnings(key),
	}
}

// ParseDocument parses raw input.conf bytes into a lossless Document preserving BOM, CRLF/LF,
// paired mpvhub-managed anchor masking, `{section}` bindings, quote-aware inline comments
// (including uosc `#!` and `#menu:` metadata), `ignore`, `;`/`Ctrl+;` keys, and per-line risk.
func ParseDocument(raw []byte) Document {
	doc := Document{}
	data := raw
	if bytes.HasPrefix(data, []byte(utf8BOM)) {
		doc.HasBOM = true
		data = data[len(utf8BOM):]
	}
	if bytes.Contains(data, []byte("\r\n")) {
		doc.UseCRLF = true
	}
	norm := strings.ReplaceAll(string(data), "\r\n", "\n")
	if norm == "" {
		return doc
	}
	if strings.HasSuffix(norm, "\n") {
		doc.HasTrailingLF = true
		norm = norm[:len(norm)-1]
	}
	rawLines := strings.Split(norm, "\n")
	mask, hasAnchor, beginLine, endLine := findPairedAnchorInfo(rawLines)
	doc.HasManagedAnchor = hasAnchor
	doc.AnchorBeginLine = beginLine
	doc.AnchorEndLine = endLine
	doc.Lines = make([]Line, len(rawLines))

	for idx, rawLine := range rawLines {
		lineNo := idx + 1
		trim := strings.TrimSpace(rawLine)
		inAnchor := mask[idx]
		switch {
		case trim == "":
			doc.Lines[idx] = Line{
				LineNo:       lineNo,
				Kind:         LineBlank,
				Raw:          rawLine,
				InsideAnchor: inAnchor,
				Risk:         RiskAssessment{Level: RiskSafe},
			}
		case trim == ManagedAnchorBegin && inAnchor:
			doc.Lines[idx] = Line{
				LineNo:       lineNo,
				Kind:         LineAnchorBegin,
				Raw:          rawLine,
				InsideAnchor: true,
				Risk:         RiskAssessment{Level: RiskSafe},
			}
		case trim == ManagedAnchorEnd && inAnchor:
			doc.Lines[idx] = Line{
				LineNo:       lineNo,
				Kind:         LineAnchorEnd,
				Raw:          rawLine,
				InsideAnchor: true,
				Risk:         RiskAssessment{Level: RiskSafe},
			}
		case strings.HasPrefix(trim, "#"):
			doc.Lines[idx] = Line{
				LineNo:       lineNo,
				Kind:         LineComment,
				Raw:          rawLine,
				InsideAnchor: inAnchor,
				Comment:      strings.TrimSpace(trim[1:]),
				Risk:         RiskAssessment{Level: RiskSafe},
			}
		default:
			parsed := parseBindingLine(rawLine)
			parsed.LineNo = lineNo
			parsed.InsideAnchor = inAnchor
			doc.Lines[idx] = parsed
		}
	}
	return doc
}

// RenderLF renders the document back to normalized LF text using each line's exact Raw content.
func (d Document) RenderLF() string {
	if len(d.Lines) == 0 {
		return ""
	}
	raws := make([]string, len(d.Lines))
	for i, l := range d.Lines {
		raws[i] = l.Raw
	}
	out := strings.Join(raws, "\n")
	if d.HasTrailingLF {
		out += "\n"
	}
	return out
}

// RenderBytes renders the document back to bytes, preserving original UTF-8 BOM and CRLF/LF endings.
func (d Document) RenderBytes() []byte {
	out := d.RenderLF()
	if d.UseCRLF {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if d.HasBOM {
		out = utf8BOM + out
	}
	return []byte(out)
}

// UserBindings returns all binding lines outside paired mpvhub-managed anchor blocks.
func (d Document) UserBindings() []Line {
	var out []Line
	for _, l := range d.Lines {
		if l.Kind == LineBinding && !l.InsideAnchor {
			out = append(out, l)
		}
	}
	return out
}

// ManagedBindings returns all binding lines inside paired mpvhub-managed anchor blocks.
func (d Document) ManagedBindings() []Line {
	var out []Line
	for _, l := range d.Lines {
		if l.Kind == LineBinding && l.InsideAnchor {
			out = append(out, l)
		}
	}
	return out
}
