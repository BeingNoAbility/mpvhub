package registry

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

// SecretFieldState reports write-only secret status without ever revealing the secret plaintext.
type SecretFieldState struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source,omitempty"` // "file" | "env"
	MaskedHint string `json:"maskedHint,omitempty"`
}

// ScriptOptField represents one merged L1/L2 editable field for script-opts/<id>.conf,
// 100% isomorphic with L3 ExtPanel's FieldSpec.
type ScriptOptField struct {
	Key         string                `json:"key"`
	Label       string                `json:"label"`
	Group       string                `json:"group,omitempty"`
	Description string                `json:"description,omitempty"`
	Placeholder string                `json:"placeholder,omitempty"`
	Type        string                `json:"type"` // bool | number | range | string | secret | color | select | tags | keybinding
	Value       string                `json:"value"`
	Default     string                `json:"default,omitempty"`
	Readonly    bool                  `json:"readonly,omitempty"`
	Source      string                `json:"source"` // template | lua-scan | js-scan | disk | l2-schema
	Options     []OptionChoice        `json:"options,omitempty"`
	Min         *float64              `json:"min,omitempty"`
	Max         *float64              `json:"max,omitempty"`
	Step        *float64              `json:"step,omitempty"`
	Unit        string                `json:"unit,omitempty"`
	SecretState *SecretFieldState     `json:"secretState,omitempty"`
	L10n        map[string]OptionL10n `json:"l10n,omitempty"`
}

// ScriptOptsForm is the complete L1/L2 progressive UI form for one plugin.
type ScriptOptsForm struct {
	PackageID                  string               `json:"packageId"`
	ScriptOptsName             string               `json:"scriptOptsName"`
	ConfPath                   string               `json:"confPath"`
	FileRevision               mpvconf.FileRevision `json:"fileRevision"`
	HasSecrets                 bool                 `json:"hasSecrets,omitempty"`
	Groups                     []OptionGroup        `json:"groups,omitempty"`
	Fields                     []ScriptOptField     `json:"fields"`
	LiveUpdatedWindows         int                  `json:"liveUpdatedWindows,omitempty"`
	SecretSavedRequiresRestart bool                 `json:"secretSavedRequiresRestart,omitempty"`
}

var (
	reReadOptionsCall   = regexp.MustCompile(`read_options\s*\(\s*([a-zA-Z_][a-zA-Z0-9_]*)(?:\s*,\s*["']([^"']+)["'])?`)
	reLuaTableStart     = regexp.MustCompile(`(?:local\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s*=\s*\{`)
	reLuaKV             = regexp.MustCompile(`^\s*(?:([a-zA-Z_][a-zA-Z0-9_]*)|\[\s*["']([a-zA-Z0-9_-]+)["']\s*\])\s*=\s*(.+?)\s*,?\s*$`)
	reJSObjectStart     = regexp.MustCompile(`(?:(?:var|let|const)\s+)?([a-zA-Z_$][a-zA-Z0-9_$]*)\s*=\s*\{`)
	reJSKV              = regexp.MustCompile(`^\s*(?:([a-zA-Z_$][a-zA-Z0-9_$]*)|["']([a-zA-Z0-9_-]+)["'])\s*:\s*(.+?)\s*,?\s*$`)
	reHexColor          = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)
	reSafeScriptOptName = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
)

// MaskSecretHint returns a short non-sensitive hint for a configured secret (never leaking the full value).
func MaskSecretHint(val string) string {
	s := strings.TrimSpace(val)
	if len(s) == 0 {
		return ""
	}
	if len(s) <= 4 {
		return "****"
	}
	return "****" + s[len(s)-4:]
}

// EffectiveOptionsSchema merges L2 optionsSchema from the live manifest and persisted lockfile
// so offline, cross-Tap, and --local installed packages NEVER lose L2 secret protection!
func EffectiveOptionsSchema(pkg *PackageManifest, locked *LockedPackage) []OptionSchemaField {
	if pkg != nil && len(pkg.OptionsSchema) > 0 {
		return pkg.OptionsSchema
	}
	if locked != nil && len(locked.OptionsSchema) > 0 {
		return locked.OptionsSchema
	}
	return nil
}

// EffectiveOptionGroups returns L2 optionGroups from the live manifest or persisted lockfile.
func EffectiveOptionGroups(pkg *PackageManifest, locked *LockedPackage) []OptionGroup {
	if pkg != nil && len(pkg.OptionGroups) > 0 {
		return pkg.OptionGroups
	}
	if locked != nil && len(locked.OptionGroups) > 0 {
		return locked.OptionGroups
	}
	return nil
}

// HasSecretOptions reports whether an L2 package manifest declares any `type: "secret"` option.
func HasSecretOptions(pkg *PackageManifest) bool {
	if pkg == nil {
		return false
	}
	for _, f := range pkg.OptionsSchema {
		if f.Type == "secret" {
			return true
		}
	}
	return false
}

// SecretOptionKeys returns the set of keys declared as `type: "secret"` in either the manifest or lockfile.
func SecretOptionKeys(pkg *PackageManifest, locked ...*LockedPackage) map[string]bool {
	out := make(map[string]bool)
	if pkg != nil {
		for _, f := range pkg.OptionsSchema {
			if f.Type == "secret" {
				out[f.Key] = true
			}
		}
	}
	for _, lp := range locked {
		if lp == nil {
			continue
		}
		for _, f := range lp.OptionsSchema {
			if f.Type == "secret" {
				out[f.Key] = true
			}
		}
	}
	return out
}

func splitInlineCommentWithMarker(line, marker string) (code, comment string) {
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if (inSingle || inDouble) && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble && strings.HasPrefix(line[i:], marker) {
			return strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+len(marker):])
		}
	}
	return strings.TrimSpace(line), ""
}

// ScanLuaReadOptions statically scans a Lua script for `options.read_options(tbl, "id")`
// and parses top-level literal defaults (supporting both `foo = 1` and `["kebab-key"] = 1`; NEVER executing Lua!).
func ScanLuaReadOptions(luaSource, fallbackName string) (scriptOptsID string, fields []ScriptOptField) {
	id, tableName := findReadOptionsCall(luaSource, fallbackName)
	if tableName == "" {
		return id, nil
	}
	return id, scanLuaTableDefaults(luaSource, tableName)
}

// ScanJSReadOptions statically scans a MuJS (.js/.mjs) mpv script for `mp.options.read_options(obj, "id")`
// and parses top-level literal defaults (NEVER executing JavaScript!).
func ScanJSReadOptions(jsSource, fallbackName string) (scriptOptsID string, fields []ScriptOptField) {
	id, objName := findReadOptionsCall(jsSource, fallbackName)
	if objName == "" {
		return id, nil
	}
	return id, scanJSObjectDefaults(jsSource, objName)
}

func findReadOptionsCall(src, fallbackName string) (scriptOptsID, tableName string) {
	scriptOptsID = fallbackName
	norm := strings.ReplaceAll(src, "\r\n", "\n")
	if m := reReadOptionsCall.FindStringSubmatch(norm); m != nil {
		tableName = m[1]
		if strings.TrimSpace(m[2]) != "" {
			scriptOptsID = strings.TrimSpace(m[2])
		}
	}
	return scriptOptsID, tableName
}

type scriptBlockScanSpec struct {
	startRe       *regexp.Regexp
	kvRe          *regexp.Regexp
	commentPrefix string
	sourceTag     string
	allowSemiEnd  bool
}

var (
	luaBlockScanSpec = scriptBlockScanSpec{
		startRe:       reLuaTableStart,
		kvRe:          reLuaKV,
		commentPrefix: "--",
		sourceTag:     "lua-scan",
	}
	jsBlockScanSpec = scriptBlockScanSpec{
		startRe:       reJSObjectStart,
		kvRe:          reJSKV,
		commentPrefix: "//",
		sourceTag:     "js-scan",
		allowSemiEnd:  true,
	}
)

func parseScriptBlockKVField(codeOnly, inlineDesc string, commentBuf []string, spec scriptBlockScanSpec) (ScriptOptField, bool) {
	m := spec.kvRe.FindStringSubmatch(codeOnly)
	if m == nil {
		return ScriptOptField{}, false
	}
	key := m[1]
	if key == "" {
		key = m[2]
	}
	rawVal := strings.TrimSpace(m[3])
	if spec.allowSemiEnd {
		rawVal = strings.TrimRight(rawVal, ";")
	}
	desc := strings.Join(commentBuf, " ")
	if inlineDesc != "" {
		if desc != "" {
			desc += " "
		}
		desc += inlineDesc
	}
	val, typ := parseScriptLiteral(rawVal)
	return ScriptOptField{
		Key:         key,
		Label:       humanizeScriptOptKey(key),
		Description: desc,
		Type:        typ,
		Value:       val,
		Default:     val,
		Source:      spec.sourceTag,
	}, true
}

func isScriptBlockCloseLine(trim string, allowSemiEnd bool) bool {
	return trim == "}" || (allowSemiEnd && trim == "};")
}

func scanScriptBlockDefaults(src, targetName string, spec scriptBlockScanSpec) []ScriptOptField {
	norm := strings.ReplaceAll(src, "\r\n", "\n")
	var fields []ScriptOptField
	inBlock := false
	depth := 0
	var commentBuf []string

	for _, line := range strings.Split(norm, "\n") {
		if !inBlock {
			if m := spec.startRe.FindStringSubmatch(line); m != nil && m[1] == targetName {
				codeOnly, _ := splitInlineCommentWithMarker(line, spec.commentPrefix)
				depth = strings.Count(codeOnly, "{") - strings.Count(codeOnly, "}")
				inBlock = depth > 0
			}
			continue
		}

		trim := strings.TrimSpace(line)
		if depth == 1 && isScriptBlockCloseLine(trim, spec.allowSemiEnd) {
			break
		}
		if depth == 1 && strings.HasPrefix(trim, spec.commentPrefix) {
			commentBuf = append(commentBuf, strings.TrimSpace(strings.TrimPrefix(trim, spec.commentPrefix)))
			continue
		}
		if depth == 1 && trim == "" {
			commentBuf = nil
			continue
		}

		codeOnly, inlineDesc := splitInlineCommentWithMarker(line, spec.commentPrefix)
		if depth == 1 && codeOnly != "" {
			if field, ok := parseScriptBlockKVField(codeOnly, inlineDesc, commentBuf, spec); ok {
				commentBuf = nil
				fields = append(fields, field)
			}
		}

		depth += strings.Count(codeOnly, "{") - strings.Count(codeOnly, "}")
		if depth <= 0 {
			break
		}
	}
	return fields
}

func scanLuaTableDefaults(luaSource, tableName string) []ScriptOptField {
	return scanScriptBlockDefaults(luaSource, tableName, luaBlockScanSpec)
}

func scanJSObjectDefaults(jsSource, objName string) []ScriptOptField {
	return scanScriptBlockDefaults(jsSource, objName, jsBlockScanSpec)
}

func parseScriptLiteral(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "true" {
		return "yes", "bool"
	}
	if s == "false" {
		return "no", "bool"
	}
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		unq := s[1 : len(s)-1]
		if reHexColor.MatchString(unq) {
			return unq, "color"
		}
		return unq, "string"
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return s, "number"
	}
	return s, "string"
}

var scriptOptAcronyms = map[string]string{
	"api":   "API",
	"ass":   "ASS",
	"cpu":   "CPU",
	"eof":   "EOF",
	"fps":   "FPS",
	"gpu":   "GPU",
	"hdr":   "HDR",
	"http":  "HTTP",
	"https": "HTTPS",
	"id":    "ID",
	"ipc":   "IPC",
	"json":  "JSON",
	"lan":   "LAN",
	"osc":   "OSC",
	"osd":   "OSD",
	"pid":   "PID",
	"rpc":   "RPC",
	"srt":   "SRT",
	"ui":    "UI",
	"url":   "URL",
	"xml":   "XML",
}

// humanizeScriptOptKey converts a raw script-opt key (e.g. "auto-pause", "osd-color", "min_duration")
// into a readable Title-Case UI label while leaving the underlying config key untouched.
func humanizeScriptOptKey(key string) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return key
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || unicode.IsSpace(r)
	})
	var words []string
	for _, p := range parts {
		for _, sub := range splitCamelCaseToken(p) {
			low := strings.ToLower(sub)
			if acr, ok := scriptOptAcronyms[low]; ok {
				words = append(words, acr)
				continue
			}
			rs := []rune(low)
			if len(rs) > 0 {
				rs[0] = unicode.ToUpper(rs[0])
				words = append(words, string(rs))
			}
		}
	}
	if len(words) == 0 {
		return key
	}
	return strings.Join(words, " ")
}

func splitCamelCaseToken(tok string) []string {
	rs := []rune(tok)
	if len(rs) == 0 {
		return nil
	}
	var out []string
	start := 0
	for i := 1; i < len(rs); i++ {
		if unicode.IsUpper(rs[i]) &&
			(unicode.IsLower(rs[i-1]) || (i+1 < len(rs) && unicode.IsUpper(rs[i-1]) && unicode.IsLower(rs[i+1]))) {
			out = append(out, string(rs[start:i]))
			start = i
		}
	}
	out = append(out, string(rs[start:]))
	return out
}

// isTemplateFileBannerComment reports whether a leading '#' comment at the top of a .conf file
// is a generic file-level template banner rather than a per-option description.
func isTemplateFileBannerComment(text string) bool {
	low := strings.ToLower(strings.TrimSpace(text))
	if low == "" {
		return false
	}
	if strings.Trim(low, "=-_*#~ ") == "" {
		return true
	}
	for _, marker := range []string{
		"default options",
		"default configuration",
		"default config",
		"options template",
		"configuration template",
		"config template",
		"generated by",
		"auto-generated",
		"autogenerated",
		"do not edit",
	} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	fields := strings.Fields(low)
	if len(fields) >= 2 && strings.Contains(fields[0], "/") &&
		!strings.HasPrefix(fields[0], "http://") && !strings.HasPrefix(fields[0], "https://") {
		rest := strings.Join(fields[1:], " ")
		if strings.Contains(rest, "option") || strings.Contains(rest, "config") || strings.Contains(rest, "template") {
			return true
		}
	}
	return false
}

// ParseTemplateConf extracts keys, default values, and preceding '#' comments from a packaged .conf template.
func ParseTemplateConf(raw []byte) []ScriptOptField {
	norm, _ := mpvconf.DetectFormat(raw)
	var out []ScriptOptField
	var comments []string
	atTop := true
	inLeadingBanner := false
	for _, line := range strings.Split(norm, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			if inLeadingBanner || len(comments) > 0 {
				atTop = false
			}
			comments = nil
			inLeadingBanner = false
			continue
		}
		if strings.HasPrefix(trim, "#") {
			text := strings.TrimSpace(strings.TrimPrefix(trim, "#"))
			if atTop {
				if inLeadingBanner {
					continue
				}
				if len(comments) == 0 && isTemplateFileBannerComment(text) {
					inLeadingBanner = true
					continue
				}
			}
			if text != "" {
				comments = append(comments, text)
			}
			continue
		}
		atTop = false
		inLeadingBanner = false
		eq := strings.IndexByte(trim, '=')
		if eq <= 0 {
			comments = nil
			continue
		}
		k := strings.TrimSpace(trim[:eq])
		v := strings.TrimSpace(trim[eq+1:])
		typ := inferValueType(v)
		out = append(out, ScriptOptField{
			Key:         k,
			Label:       humanizeScriptOptKey(k),
			Description: strings.Join(comments, " "),
			Type:        typ,
			Value:       v,
			Default:     v,
			Source:      "template",
		})
		comments = nil
	}
	return out
}

func inferValueType(v string) string {
	low := strings.ToLower(strings.TrimSpace(v))
	if low == "yes" || low == "no" || low == "true" || low == "false" {
		return "bool"
	}
	if reHexColor.MatchString(strings.TrimSpace(v)) {
		return "color"
	}
	if _, err := strconv.ParseFloat(low, 64); err == nil && low != "" {
		return "number"
	}
	return "string"
}
