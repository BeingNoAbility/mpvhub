package bangumi

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxInputLength     = 20000
	maxURLLength       = 2048
	maxTagLength       = 96
	maxEmojiLength     = 32
	maxDepth           = 8
	maxNodes           = 1024
	minTextSize        = 8
	maxTextSize        = 48
	maxPhotoPathLength = 512
)

var safeColorNames = map[string]bool{
	"black": true, "white": true, "red": true, "green": true,
	"blue": true, "gray": true, "yellow": true,
}

var classicTextStickers = []string{
	"=A=", "=w=", "-w=", "S_S", "=v=", "@_@", "=W=", "TAT",
	"T_T", "='=", "=3=", "= ='", "=///=", "=.,=", ":P", "LOL",
}

type NodeKind int

const (
	NodeText NodeKind = iota
	NodeStyled
	NodeLink
	NodeImage
	NodeEmoji
)

func (k NodeKind) String() string {
	switch k {
	case NodeText:
		return "text"
	case NodeStyled:
		return "styled"
	case NodeLink:
		return "link"
	case NodeImage:
		return "image"
	case NodeEmoji:
		return "emoji"
	default:
		return "text"
	}
}

func (k NodeKind) MarshalJSON() ([]byte, error) {
	return json.Marshal(k.String())
}

func (k *NodeKind) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		switch s {
		case "text":
			*k = NodeText
		case "styled":
			*k = NodeStyled
		case "link":
			*k = NodeLink
		case "image":
			*k = NodeImage
		case "emoji":
			*k = NodeEmoji
		default:
			return fmt.Errorf("unknown RichText NodeKind %q", s)
		}
		return nil
	}
	var n int
	if err := json.Unmarshal(data, &n); err == nil {
		*k = NodeKind(n)
		return nil
	}
	return fmt.Errorf("invalid RichText NodeKind %s", string(data))
}

type TextStyle string

const (
	StyleBold      TextStyle = "BOLD"
	StyleItalic    TextStyle = "ITALIC"
	StyleUnderline TextStyle = "UNDERLINE"
	StyleStrike    TextStyle = "STRIKE"
	StyleQuote     TextStyle = "QUOTE"
	StyleSpoiler   TextStyle = "SPOILER"
	StyleColor     TextStyle = "COLOR"
	StyleSize      TextStyle = "SIZE"
)

type RichTextNode struct {
	Kind     NodeKind       `json:"kind"`
	Text     string         `json:"text,omitempty"`
	Style    TextStyle      `json:"style,omitempty"`
	Value    string         `json:"value,omitempty"`
	URL      string         `json:"url,omitempty"`
	HasURL   bool           `json:"hasUrl,omitempty"`
	Emoji    string         `json:"emoji,omitempty"`
	Children []RichTextNode `json:"children,omitempty"`
}

type RichText struct {
	Nodes      []RichTextNode `json:"nodes"`
	HasSpoiler bool           `json:"hasSpoiler"`
}

type frame struct {
	tag        string
	opening    string
	value      string
	nodes      []RichTextNode
	totalNodes *int
}

func (f *frame) appendNode(n RichTextNode) {
	if *f.totalNodes >= maxNodes {
		return
	}
	if n.Kind == NodeText {
		f.appendText(n.Text)
		return
	}
	f.nodes = append(f.nodes, n)
	*f.totalNodes++
}

func (f *frame) appendText(txt string) {
	if txt == "" || *f.totalNodes >= maxNodes {
		return
	}
	if n := len(f.nodes); n > 0 && f.nodes[n-1].Kind == NodeText {
		f.nodes[n-1].Text += txt
		return
	}
	f.nodes = append(f.nodes, RichTextNode{Kind: NodeText, Text: txt})
	*f.totalNodes++
}

func tagsMatch(openTag, closeTag string) bool {
	if openTag == closeTag {
		return true
	}
	return (openTag == "mask" && closeTag == "spoiler") || (openTag == "spoiler" && closeTag == "mask")
}

func (f *frame) toNode(explicitClose bool) RichTextNode {
	switch f.tag {
	case "b":
		return RichTextNode{Kind: NodeStyled, Style: StyleBold, Children: f.nodes}
	case "i":
		return RichTextNode{Kind: NodeStyled, Style: StyleItalic, Children: f.nodes}
	case "u":
		return RichTextNode{Kind: NodeStyled, Style: StyleUnderline, Children: f.nodes}
	case "s":
		return RichTextNode{Kind: NodeStyled, Style: StyleStrike, Children: f.nodes}
	case "quote":
		return RichTextNode{Kind: NodeStyled, Style: StyleQuote, Children: f.nodes}
	case "mask", "spoiler":
		return RichTextNode{Kind: NodeStyled, Style: StyleSpoiler, Children: f.nodes}
	case "color":
		return RichTextNode{Kind: NodeStyled, Style: StyleColor, Value: f.value, Children: f.nodes}
	case "size":
		return RichTextNode{Kind: NodeStyled, Style: StyleSize, Value: f.value, Children: f.nodes}
	case "url":
		dest := SafeRemoteURL(f.value)
		if dest == "" {
			dest = PlainText(f.nodes)
			dest = SafeRemoteURL(dest)
		}
		if dest != "" {
			return RichTextNode{Kind: NodeLink, URL: dest, HasURL: true, Children: f.nodes}
		}
		if explicitClose {
			return RichTextNode{Kind: NodeText, Text: f.opening + PlainText(f.nodes) + "[/url]"}
		}
		return RichTextNode{Kind: NodeText, Text: f.opening + PlainText(f.nodes)}
	default:
		return RichTextNode{Kind: NodeText, Text: f.opening + PlainText(f.nodes)}
	}
}

func nextPlainTextEnd(truncated string, idx int) int {
	nextTag := strings.IndexByte(truncated[idx:], '[')
	nextEmoji := strings.IndexByte(truncated[idx:], '(')
	end := len(truncated)
	if nextTag >= 0 {
		end = idx + nextTag
	}
	if nextEmoji >= 0 && idx+nextEmoji < end {
		end = idx + nextEmoji
	}
	if end < idx+1 {
		return idx + 1
	}
	return end
}

func closeTagFrame(stack []*frame, tagName, literal string) []*frame {
	matchIdx := -1
	for i := len(stack) - 1; i >= 1; i-- {
		if tagsMatch(stack[i].tag, tagName) {
			matchIdx = i
			break
		}
	}
	if matchIdx < 0 {
		stack[len(stack)-1].appendText(literal)
		return stack
	}
	for len(stack)-1 > matchIdx {
		inner := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		stack[len(stack)-1].appendNode(inner.toNode(false))
	}
	matched := stack[matchIdx]
	stack = stack[:matchIdx]
	stack[len(stack)-1].appendNode(matched.toNode(true))
	return stack
}

func parseImgTag(truncated string, closeIdx int, literal string, top *frame) int {
	closingRel := indexFold(truncated[closeIdx+1:], "[/img]")
	if closingRel < 0 {
		top.appendText(literal)
		return closeIdx + 1
	}
	closing := closeIdx + 1 + closingRel
	safe := SafeRemoteURL(strings.TrimSpace(truncated[closeIdx+1 : closing]))
	top.appendNode(RichTextNode{Kind: NodeImage, URL: safe, HasURL: safe != ""})
	return closing + len("[/img]")
}

func parsePhotoTag(truncated string, closeIdx int, literal, imageBaseURL string, top *frame) int {
	closingRel := indexFold(truncated[closeIdx+1:], "[/photo]")
	if closingRel < 0 {
		top.appendText(literal)
		return closeIdx + 1
	}
	closing := closeIdx + 1 + closingRel
	safePath := SafePhotoPath(strings.TrimSpace(truncated[closeIdx+1 : closing]))
	imgURL := ""
	if safePath != "" {
		imgURL = strings.TrimRight(imageBaseURL, "/") + "/pic/photo/l/" + safePath
	}
	top.appendNode(RichTextNode{Kind: NodeImage, URL: imgURL, HasURL: imgURL != ""})
	return closing + len("[/photo]")
}

func flushUnfinishedFrames(stack []*frame) {
	for len(stack) > 1 {
		unfinished := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		stack[len(stack)-1].appendText(unfinished.opening)
		for _, n := range unfinished.nodes {
			stack[len(stack)-1].appendNode(n)
		}
	}
}

func ParseBBCode(source string, imageBaseURL string) RichText {
	if imageBaseURL == "" {
		imageBaseURL = "https://lain.bgm.tv"
	}
	runes := []rune(source)
	truncated := source
	overLimit := len(runes) > maxInputLength
	if overLimit {
		truncated = string(runes[:maxInputLength])
	}

	totalNodes := 0
	root := &frame{tag: "", opening: "", totalNodes: &totalNodes}
	stack := []*frame{root}
	idx := 0
	for idx < len(truncated) && totalNodes < maxNodes {
		if code, nextIdx, ok := parseEmojiAt(truncated, idx); ok {
			stack[len(stack)-1].appendNode(RichTextNode{Kind: NodeEmoji, Emoji: code})
			idx = nextIdx
			continue
		}
		if truncated[idx] != '[' {
			end := nextPlainTextEnd(truncated, idx)
			stack[len(stack)-1].appendText(truncated[idx:end])
			idx = end
			continue
		}
		relClose := strings.IndexByte(truncated[idx+1:], ']')
		if relClose < 0 || relClose+1 > maxTagLength {
			stack[len(stack)-1].appendText("[")
			idx++
			continue
		}
		closeIdx := idx + 1 + relClose
		literal := truncated[idx : closeIdx+1]
		tok, ok := parseTag(literal)
		if !ok {
			stack[len(stack)-1].appendText(literal)
			idx = closeIdx + 1
			continue
		}
		switch {
		case tok.closing:
			stack = closeTagFrame(stack, tok.name, literal)
			idx = closeIdx + 1
		case tok.name == "img":
			idx = parseImgTag(truncated, closeIdx, literal, stack[len(stack)-1])
		case tok.name == "photo":
			idx = parsePhotoTag(truncated, closeIdx, literal, imageBaseURL, stack[len(stack)-1])
		case len(stack) >= maxDepth || !isSupportedOpening(tok):
			stack[len(stack)-1].appendText(literal)
			idx = closeIdx + 1
		default:
			stack = append(stack, &frame{tag: tok.name, opening: literal, value: tok.value, totalNodes: &totalNodes})
			idx = closeIdx + 1
		}
	}
	if idx < len(truncated) {
		rem := []rune(truncated[idx:])
		if len(rem) > 64 {
			rem = rem[:64]
		}
		root.appendText(string(rem) + "...")
	}
	flushUnfinishedFrames(stack)
	if overLimit {
		root.appendText("...")
	}
	return RichText{
		Nodes:      root.nodes,
		HasSpoiler: containsSpoiler(root.nodes),
	}
}

func isSafePhotoRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
		r == '.' || r == '/' || r == '_' || r == '-'
}

func isASCIILetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isLowerHexByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
}

func isEmojiCodeRune(r rune) bool {
	return isASCIILetter(r) || (r >= '0' && r <= '9') || r == '_'
}

func SafePhotoPath(value string) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) < 1 || len(trimmed) > maxPhotoPathLength {
		return ""
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) {
		return ""
	}
	if strings.HasPrefix(trimmed, "//") || strings.Contains(trimmed, "://") {
		return ""
	}
	if strings.ContainsAny(trimmed, "?#") {
		return ""
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return ""
		}
	}
	for _, r := range trimmed {
		if !isSafePhotoRune(r) {
			return ""
		}
	}
	return trimmed
}

func SafeRemoteURL(value string) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) < 1 || len(trimmed) > maxURLLength {
		return ""
	}
	colon := strings.IndexByte(trimmed, ':')
	if colon <= 0 {
		return ""
	}
	scheme := strings.ToLower(trimmed[:colon])
	if scheme != "http" && scheme != "https" {
		return ""
	}
	if !strings.HasPrefix(trimmed[colon+1:], "//") {
		return ""
	}
	return trimmed
}

type tagToken struct {
	name    string
	value   string
	closing bool
}

func parseTag(literal string) (tagToken, bool) {
	body := strings.TrimSpace(literal[1 : len(literal)-1])
	if body == "" {
		return tagToken{}, false
	}
	closing := strings.HasPrefix(body, "/")
	content := body
	if closing {
		content = strings.TrimSpace(body[1:])
	}
	eq := strings.IndexByte(content, '=')
	namePart := content
	valPart := ""
	if eq >= 0 {
		namePart = content[:eq]
		valPart = strings.TrimSpace(content[eq+1:])
	}
	name := strings.ToLower(strings.TrimSpace(namePart))
	if name == "" {
		return tagToken{}, false
	}
	for _, r := range name {
		if !isASCIILetter(r) {
			return tagToken{}, false
		}
	}
	if closing && valPart != "" {
		return tagToken{}, false
	}
	return tagToken{name: name, value: valPart, closing: closing}, true
}

func isSupportedOpening(tok tagToken) bool {
	switch tok.name {
	case "b", "i", "u", "s", "quote", "mask", "spoiler":
		return tok.value == ""
	case "url":
		return tok.value == "" || SafeRemoteURL(tok.value) != ""
	case "color":
		return isSafeColor(tok.value)
	case "size":
		n, err := strconv.Atoi(tok.value)
		return err == nil && n >= minTextSize && n <= maxTextSize
	default:
		return false
	}
}

func isSafeColor(v string) bool {
	if v == "" {
		return false
	}
	lower := strings.ToLower(v)
	if safeColorNames[lower] {
		return true
	}
	if len(lower) < 4 || len(lower) > 9 || lower[0] != '#' {
		return false
	}
	for i := 1; i < len(lower); i++ {
		if !isLowerHexByte(lower[i]) {
			return false
		}
	}
	return true
}

func parseEmojiAt(source string, idx int) (string, int, bool) {
	if source[idx] != '(' {
		return "", 0, false
	}
	for _, code := range classicTextStickers {
		lit := "(" + code + ")"
		if strings.HasPrefix(source[idx:], lit) {
			return code, idx + len(lit), true
		}
	}
	relClose := strings.IndexByte(source[idx+1:], ')')
	if relClose < 0 || relClose+1 > maxEmojiLength {
		return "", 0, false
	}
	code := source[idx+1 : idx+1+relClose]
	if !strings.HasPrefix(code, "bgm") && !strings.HasPrefix(code, "musume_") && !strings.HasPrefix(code, "blake_") {
		return "", 0, false
	}
	for _, r := range code {
		if !isEmojiCodeRune(r) {
			return "", 0, false
		}
	}
	return code, idx + 2 + relClose, true
}

func indexFold(haystack, needle string) int {
	n := len(needle)
	for i := 0; i+n <= len(haystack); i++ {
		if strings.EqualFold(haystack[i:i+n], needle) {
			return i
		}
	}
	return -1
}

func containsSpoiler(nodes []RichTextNode) bool {
	for _, n := range nodes {
		if n.Kind == NodeStyled && n.Style == StyleSpoiler {
			return true
		}
		if containsSpoiler(n.Children) {
			return true
		}
	}
	return false
}

func PlainText(nodes []RichTextNode) string {
	var b strings.Builder
	var walk func(list []RichTextNode)
	walk = func(list []RichTextNode) {
		for _, n := range list {
			switch n.Kind {
			case NodeText:
				b.WriteString(n.Text)
			case NodeStyled, NodeLink:
				walk(n.Children)
			case NodeImage:
				b.WriteString(n.URL)
			case NodeEmoji:
				b.WriteByte('(')
				b.WriteString(n.Emoji)
				b.WriteByte(')')
			}
		}
	}
	walk(nodes)
	return b.String()
}

// RenderDisplayText renders BBCode nodes for OSD display, masking [mask]/[spoiler] unless revealed.
func (r RichText) RenderDisplayText(revealSpoiler bool) string {
	var b strings.Builder
	var walk func(list []RichTextNode, masked bool)
	walk = func(list []RichTextNode, masked bool) {
		for _, n := range list {
			switch n.Kind {
			case NodeText:
				if masked {
					b.WriteString("[剧透已隐藏 · 按P展开]")
				} else {
					b.WriteString(n.Text)
				}
			case NodeStyled:
				if n.Style == StyleSpoiler && !revealSpoiler {
					b.WriteString("[剧透已隐藏 · 按P展开]")
				} else if n.Style == StyleQuote {
					b.WriteString("「")
					walk(n.Children, masked)
					b.WriteString("」")
				} else {
					walk(n.Children, masked)
				}
			case NodeLink:
				walk(n.Children, masked)
			case NodeImage:
				if n.HasURL {
					b.WriteString("[图片]")
				} else {
					b.WriteString("[图片]")
				}
			case NodeEmoji:
				b.WriteByte('(')
				b.WriteString(n.Emoji)
				b.WriteByte(')')
			}
		}
	}
	walk(r.Nodes, false)
	return b.String()
}

func bbColorToASSBGR(v string) string {
	lower := strings.ToLower(strings.TrimSpace(v))
	switch lower {
	case "red":
		return "6E6EFF"
	case "green":
		return "8AE08A"
	case "blue":
		return "FFB878"
	case "yellow":
		return "70E8FF"
	case "gray":
		return "A8A4A0"
	case "white":
		return "FFFFFF"
	case "black":
		return "B8B2AC" // dark OSD drawer background: keep readable
	}
	if strings.HasPrefix(lower, "#") {
		hex := lower[1:]
		if len(hex) == 3 {
			hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
		}
		if len(hex) == 6 {
			return strings.ToUpper(hex[4:6] + hex[2:4] + hex[0:2])
		}
		if len(hex) == 8 {
			return strings.ToUpper(hex[6:8] + hex[4:6] + hex[2:4])
		}
	}
	return ""
}

func escapeBBASSText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '\r':
		case '{':
			b.WriteString(`\{`)
		case '}':
			b.WriteString(`\}`)
		case '\\':
			b.WriteByte('\\')
			nextIdx := i + size
			if nextIdx >= len(s) {
				b.WriteString("\u2060")
			} else {
				nextRune, _ := utf8.DecodeRuneInString(s[nextIdx:])
				if nextRune == 'N' || nextRune == 'n' || nextRune == 'h' || nextRune == '{' || nextRune == '}' {
					b.WriteString("\u2060")
				}
			}
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

// RenderASSText renders BBCode AST nodes with native libass styling tags (\b, \i, \u, \s, \1c)
// for rich OSD rendering while keeping newlines intact for tag-aware wrapping.
func (r RichText) RenderASSText(revealSpoiler bool, baseColorBGR string) string {
	if baseColorBGR == "" {
		baseColorBGR = "F4F0EA"
	}
	var b strings.Builder
	var walk func(list []RichTextNode, colorBGR string)
	walk = func(list []RichTextNode, colorBGR string) {
		for _, n := range list {
			switch n.Kind {
			case NodeText:
				b.WriteString(escapeBBASSText(n.Text))
			case NodeStyled:
				switch n.Style {
				case StyleSpoiler:
					if !revealSpoiler {
						b.WriteString(`{\1c&H8CC4FF&}[剧透已隐藏 · 按P展开]{\1c&H` + colorBGR + `&}`)
					} else {
						b.WriteString(`{\1c&HFFE0A8&}`)
						walk(n.Children, "FFE0A8")
						b.WriteString(`{\1c&H` + colorBGR + `&}`)
					}
				case StyleBold:
					b.WriteString(`{\b1}`)
					walk(n.Children, colorBGR)
					b.WriteString(`{\b0}`)
				case StyleItalic:
					b.WriteString(`{\i1}`)
					walk(n.Children, colorBGR)
					b.WriteString(`{\i0}`)
				case StyleUnderline:
					b.WriteString(`{\u1}`)
					walk(n.Children, colorBGR)
					b.WriteString(`{\u0}`)
				case StyleStrike:
					b.WriteString(`{\s1}`)
					walk(n.Children, colorBGR)
					b.WriteString(`{\s0}`)
				case StyleQuote:
					b.WriteString(`{\1c&HA8B8C8&}「`)
					walk(n.Children, "A8B8C8")
					b.WriteString(`」{\1c&H` + colorBGR + `&}`)
				case StyleColor:
					if bgr := bbColorToASSBGR(n.Value); bgr != "" {
						b.WriteString(`{\1c&H` + bgr + `&}`)
						walk(n.Children, bgr)
						b.WriteString(`{\1c&H` + colorBGR + `&}`)
					} else {
						walk(n.Children, colorBGR)
					}
				default:
					walk(n.Children, colorBGR)
				}
			case NodeLink:
				b.WriteString(`{\u1\1c&HFFA870&}`)
				walk(n.Children, "FFA870")
				b.WriteString(`{\u0\1c&H` + colorBGR + `&}`)
			case NodeImage:
				b.WriteString(`{\1c&H98C8FF&}[图片]{\1c&H` + colorBGR + `&}`)
			case NodeEmoji:
				b.WriteString(`{\1c&HFFD888&}(` + escapeBBASSText(n.Emoji) + `){\1c&H` + colorBGR + `&}`)
			}
		}
	}
	walk(r.Nodes, baseColorBGR)
	return b.String()
}
