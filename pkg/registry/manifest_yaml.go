package registry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var (
	reYAMLInt   = regexp.MustCompile(`^-?(?:0|[1-9][0-9]*)$`)
	reYAMLFloat = regexp.MustCompile(`^-?[0-9]+\.[0-9]+(?:[eE][+-]?[0-9]+)?$`)
)

func decodeStrictManifestJSON(raw []byte) (PackageManifest, error) {
	// Reject forbidden source-manifest top-level keys even when empty (e.g. capabilities: [] / scanFindings: []).
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return PackageManifest{}, err
	}
	for _, banned := range []string{"namespace", "slug", "riskBadges", "capabilities", "scanFindings"} {
		if _, exists := top[banned]; exists {
			return PackageManifest{}, fmt.Errorf("forbidden source manifest field %q (derived or machine-audited at index build time)", banned)
		}
	}
	var pkg PackageManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pkg); err != nil {
		return PackageManifest{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return PackageManifest{}, fmt.Errorf("unexpected trailing JSON data")
	}
	return pkg, nil
}

// LoadPackageManifestFile parses a PackageManifest from either a .json or simple indentation-based .yaml file
// using strict DisallowUnknownFields() decoding (catching typos & deprecated pre-freeze fields) with zero external Go deps.
func LoadPackageManifestFile(filePath string) (PackageManifest, error) {
	raw, err := os.ReadFile(filePath) //nolint:gosec // G304: loads caller-specified package manifest file
	if err != nil {
		return PackageManifest{}, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "{") {
		pkg, derr := decodeStrictManifestJSON([]byte(trimmed))
		if derr != nil {
			return PackageManifest{}, fmt.Errorf("parse JSON manifest %s: %w", filePath, derr)
		}
		return pkg, nil
	}
	val, err := parseSimpleYAML(trimmed)
	if err != nil {
		return PackageManifest{}, fmt.Errorf("parse YAML manifest %s: %w", filePath, err)
	}
	asJSON, err := json.Marshal(val)
	if err != nil {
		return PackageManifest{}, err
	}
	pkg, derr := decodeStrictManifestJSON(asJSON)
	if derr != nil {
		return PackageManifest{}, fmt.Errorf("decode manifest %s: %w", filePath, derr)
	}
	return pkg, nil
}

type yamlLine struct {
	indent int
	text   string
	lineNo int
}

func parseSimpleYAML(src string) (any, error) {
	norm := strings.ReplaceAll(strings.TrimPrefix(src, "\xEF\xBB\xBF"), "\r\n", "\n")
	rawLines := strings.Split(norm, "\n")
	var lines []yamlLine
	for i, rl := range rawLines {
		stripped := stripYAMLComment(rl)
		if strings.TrimSpace(stripped) == "" || strings.TrimSpace(stripped) == "---" {
			continue
		}
		indent := 0
		for indent < len(stripped) && stripped[indent] == ' ' {
			indent++
		}
		lines = append(lines, yamlLine{
			indent: indent,
			text:   strings.TrimSpace(stripped),
			lineNo: i + 1,
		})
	}
	if len(lines) == 0 {
		return map[string]any{}, nil
	}
	v, _, err := parseYAMLNode(lines, 0, lines[0].indent)
	return v, err
}

func stripYAMLComment(line string) string {
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			inDouble = !inDouble
		} else if ch == '#' && !inSingle && !inDouble {
			if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
				return strings.TrimRight(line[:i], " \t")
			}
		}
	}
	return strings.TrimRight(line, " \t")
}

func isYAMLSeqLine(text string) bool {
	return strings.HasPrefix(text, "- ") || text == "-"
}

func parseYAMLNode(lines []yamlLine, idx, baseIndent int) (any, int, error) {
	if idx >= len(lines) {
		return nil, idx, nil
	}
	if isYAMLSeqLine(lines[idx].text) {
		return parseYAMLSeq(lines, idx, baseIndent)
	}
	return parseYAMLMap(lines, idx, baseIndent)
}

func parseYAMLSeqInlineMap(lines []yamlLine, idx, baseIndent, lineNo int, k, vStr string) (map[string]any, int, error) {
	itemMap := make(map[string]any)
	itemIndent := baseIndent + 2
	if vStr == "" {
		if idx < len(lines) && lines[idx].indent > itemIndent {
			child, nextIdx, err := parseYAMLNode(lines, idx, lines[idx].indent)
			if err != nil {
				return nil, idx, err
			}
			itemMap[k] = child
			idx = nextIdx
		} else {
			itemMap[k] = nil
		}
	} else {
		val, err := parseYAMLScalarOrFlow(vStr)
		if err != nil {
			return nil, idx, fmt.Errorf("line %d: %w", lineNo, err)
		}
		itemMap[k] = val
	}
	// Absorb sibling keys belonging to this sequence item
	if idx < len(lines) && lines[idx].indent >= itemIndent && !isYAMLSeqLine(lines[idx].text) {
		extra, nextIdx, err := parseYAMLMap(lines, idx, lines[idx].indent)
		if err != nil {
			return nil, idx, err
		}
		for ek, ev := range extra {
			itemMap[ek] = ev
		}
		idx = nextIdx
	}
	return itemMap, idx, nil
}

func parseYAMLSeq(lines []yamlLine, idx, baseIndent int) ([]any, int, error) {
	var out []any
	for idx < len(lines) {
		ln := lines[idx]
		if ln.indent != baseIndent || !isYAMLSeqLine(ln.text) {
			break
		}
		rest := ""
		if len(ln.text) > 1 {
			rest = strings.TrimSpace(ln.text[2:])
		}
		idx++
		if rest == "" {
			if idx < len(lines) && lines[idx].indent > baseIndent {
				child, nextIdx, err := parseYAMLNode(lines, idx, lines[idx].indent)
				if err != nil {
					return nil, idx, err
				}
				out = append(out, child)
				idx = nextIdx
			} else {
				out = append(out, nil)
			}
			continue
		}
		// Inline mapping item starting on the same line as "- key: val"
		if k, vStr, ok := splitYAMLKeyVal(rest); ok {
			itemMap, nextIdx, err := parseYAMLSeqInlineMap(lines, idx, baseIndent, ln.lineNo, k, vStr)
			if err != nil {
				return nil, idx, err
			}
			out = append(out, itemMap)
			idx = nextIdx
			continue
		}
		val, err := parseYAMLScalarOrFlow(rest)
		if err != nil {
			return nil, idx, fmt.Errorf("line %d: %w", ln.lineNo, err)
		}
		out = append(out, val)
	}
	return out, idx, nil
}

func parseYAMLMap(lines []yamlLine, idx, baseIndent int) (map[string]any, int, error) {
	out := make(map[string]any)
	for idx < len(lines) {
		ln := lines[idx]
		if ln.indent < baseIndent {
			break
		}
		if ln.indent > baseIndent {
			return nil, idx, fmt.Errorf("line %d: unexpected indentation", ln.lineNo)
		}
		if strings.HasPrefix(ln.text, "- ") || ln.text == "-" {
			break
		}
		k, vStr, ok := splitYAMLKeyVal(ln.text)
		if !ok {
			return nil, idx, fmt.Errorf("line %d: expected key: value, got %q", ln.lineNo, ln.text)
		}
		idx++
		if vStr == "" {
			if idx < len(lines) && (lines[idx].indent > baseIndent || (lines[idx].indent == baseIndent && (strings.HasPrefix(lines[idx].text, "- ") || lines[idx].text == "-"))) {
				child, nextIdx, err := parseYAMLNode(lines, idx, lines[idx].indent)
				if err != nil {
					return nil, idx, err
				}
				out[k] = child
				idx = nextIdx
			} else {
				out[k] = nil
			}
			continue
		}
		val, err := parseYAMLScalarOrFlow(vStr)
		if err != nil {
			return nil, idx, fmt.Errorf("line %d: %w", ln.lineNo, err)
		}
		out[k] = val
	}
	return out, idx, nil
}

func splitYAMLKeyVal(s string) (key, val string, ok bool) {
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			inDouble = !inDouble
		} else if ch == ':' && !inSingle && !inDouble {
			if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' {
				k := strings.TrimSpace(s[:i])
				if len(k) >= 2 && ((k[0] == '"' && k[len(k)-1] == '"') || (k[0] == '\'' && k[len(k)-1] == '\'')) {
					k = k[1 : len(k)-1]
				}
				return k, strings.TrimSpace(s[i+1:]), true
			}
		}
	}
	return "", "", false
}

func parseYAMLFlowSeq(t string) (any, error) {
	var arr []any
	if err := json.Unmarshal([]byte(t), &arr); err == nil {
		return arr, nil
	}
	inner := strings.TrimSpace(t[1 : len(t)-1])
	if inner == "" {
		return []any{}, nil
	}
	parts := splitFlowCSV(inner)
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		v, err := parseYAMLScalarOrFlow(p)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func parseYAMLFlowMap(t string) (any, error) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(t), &obj); err == nil {
		return obj, nil
	}
	inner := strings.TrimSpace(t[1 : len(t)-1])
	out := make(map[string]any)
	for _, p := range splitFlowCSV(inner) {
		k, vStr, ok := splitYAMLKeyVal(strings.TrimSpace(p))
		if !ok {
			return nil, fmt.Errorf("invalid flow map entry %q", p)
		}
		v, err := parseYAMLScalarOrFlow(vStr)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

func parseYAMLScalar(t string) any {
	if len(t) >= 2 && t[0] == '"' && t[len(t)-1] == '"' {
		var unq string
		if err := json.Unmarshal([]byte(t), &unq); err == nil {
			return unq
		}
		return t[1 : len(t)-1]
	}
	if len(t) >= 2 && t[0] == '\'' && t[len(t)-1] == '\'' {
		return strings.ReplaceAll(t[1:len(t)-1], "''", "'")
	}
	switch strings.ToLower(t) {
	case "true":
		return true
	case "false":
		return false
	case "null", "~":
		return nil
	}
	if reYAMLInt.MatchString(t) {
		if iv, err := strconv.ParseInt(t, 10, 64); err == nil {
			return iv
		}
	}
	if reYAMLFloat.MatchString(t) {
		if fv, err := strconv.ParseFloat(t, 64); err == nil {
			return fv
		}
	}
	return t
}

func parseYAMLScalarOrFlow(s string) (any, error) {
	t := strings.TrimSpace(s)
	if t == "[]" {
		return []any{}, nil
	}
	if t == "{}" {
		return map[string]any{}, nil
	}
	if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
		return parseYAMLFlowSeq(t)
	}
	if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
		return parseYAMLFlowMap(t)
	}
	return parseYAMLScalar(t), nil
}

func splitFlowCSV(s string) []string {
	var out []string
	inSingle, inDouble, escaped := false, false, false
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			inDouble = !inDouble
		} else if !inSingle && !inDouble {
			switch ch {
			case '{', '[':
				depth++
			case '}', ']':
				if depth > 0 {
					depth--
				}
			case ',':
				if depth == 0 {
					out = append(out, strings.TrimSpace(s[start:i]))
					start = i + 1
				}
			}
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}
