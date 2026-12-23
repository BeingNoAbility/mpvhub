package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

// SecretFieldState reports write-only secret status without ever revealing the secret plaintext.
type SecretFieldState struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source,omitempty"` // "file" | "env"
	MaskedHint string `json:"maskedHint,omitempty"`
}

// ScriptOptField represents one merged L1/L2 editable field for script-opts/<id>.conf,
// structurally isomorphic with L3 ExtPanel's FieldSpec.
type ScriptOptField struct {
	Key         string                `json:"key"`
	Label       string                `json:"label"`
	Description string                `json:"description,omitempty"`
	Placeholder string                `json:"placeholder,omitempty"`
	Type        string                `json:"type"` // bool | number | range | string | secret | color | select
	Value       string                `json:"value"`
	Default     string                `json:"default,omitempty"`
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

func scanLuaTableDefaults(luaSource, tableName string) []ScriptOptField {
	norm := strings.ReplaceAll(luaSource, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	var fields []ScriptOptField
	inTable := false
	depth := 0
	var commentBuf []string

	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !inTable {
			if m := reLuaTableStart.FindStringSubmatch(line); m != nil && m[1] == tableName {
				inTable = true
				codeOnly, _ := splitInlineCommentWithMarker(line, "--")
				depth = strings.Count(codeOnly, "{") - strings.Count(codeOnly, "}")
				if depth <= 0 {
					inTable = false
				}
			}
			continue
		}

		if depth == 1 && trim == "}" {
			break
		}
		if depth == 1 && strings.HasPrefix(trim, "--") {
			commentBuf = append(commentBuf, strings.TrimSpace(strings.TrimPrefix(trim, "--")))
			continue
		}
		if depth == 1 && trim == "" {
			commentBuf = nil
			continue
		}

		codeOnly, inlineDesc := splitInlineCommentWithMarker(line, "--")
		openCount := strings.Count(codeOnly, "{")
		closeCount := strings.Count(codeOnly, "}")

		if depth == 1 && codeOnly != "" {
			if m := reLuaKV.FindStringSubmatch(codeOnly); m != nil {
				key := m[1]
				if key == "" {
					key = m[2]
				}
				rawVal := strings.TrimSpace(m[3])
				desc := strings.Join(commentBuf, " ")
				if inlineDesc != "" {
					if desc != "" {
						desc += " "
					}
					desc += inlineDesc
				}
				commentBuf = nil

				val, typ := parseScriptLiteral(rawVal)
				fields = append(fields, ScriptOptField{
					Key:         key,
					Label:       key,
					Description: desc,
					Type:        typ,
					Value:       val,
					Default:     val,
					Source:      "lua-scan",
				})
			}
		}

		depth += openCount - closeCount
		if depth <= 0 {
			break
		}
	}
	return fields
}

func scanJSObjectDefaults(jsSource, objName string) []ScriptOptField {
	norm := strings.ReplaceAll(jsSource, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	var fields []ScriptOptField
	inObj := false
	depth := 0
	var commentBuf []string

	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !inObj {
			if m := reJSObjectStart.FindStringSubmatch(line); m != nil && m[1] == objName {
				inObj = true
				codeOnly, _ := splitInlineCommentWithMarker(line, "//")
				depth = strings.Count(codeOnly, "{") - strings.Count(codeOnly, "}")
				if depth <= 0 {
					inObj = false
				}
			}
			continue
		}
		if depth == 1 && (trim == "}" || trim == "};") {
			break
		}
		if depth == 1 && strings.HasPrefix(trim, "//") {
			commentBuf = append(commentBuf, strings.TrimSpace(strings.TrimPrefix(trim, "//")))
			continue
		}
		if depth == 1 && trim == "" {
			commentBuf = nil
			continue
		}

		codeOnly, inlineDesc := splitInlineCommentWithMarker(line, "//")
		openCount := strings.Count(codeOnly, "{")
		closeCount := strings.Count(codeOnly, "}")
		if depth == 1 && codeOnly != "" {
			if m := reJSKV.FindStringSubmatch(codeOnly); m != nil {
				key := m[1]
				if key == "" {
					key = m[2]
				}
				rawVal := strings.TrimRight(strings.TrimSpace(m[3]), ";")
				desc := strings.Join(commentBuf, " ")
				if inlineDesc != "" {
					if desc != "" {
						desc += " "
					}
					desc += inlineDesc
				}
				commentBuf = nil

				val, typ := parseScriptLiteral(rawVal)
				fields = append(fields, ScriptOptField{
					Key:         key,
					Label:       key,
					Description: desc,
					Type:        typ,
					Value:       val,
					Default:     val,
					Source:      "js-scan",
				})
			}
		}
		depth += openCount - closeCount
		if depth <= 0 {
			break
		}
	}
	return fields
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

// ParseTemplateConf extracts keys, default values, and preceding '#' comments from a packaged .conf template.
func ParseTemplateConf(raw []byte) []ScriptOptField {
	norm, _ := mpvconf.DetectFormat(raw)
	var out []ScriptOptField
	var comments []string
	for _, line := range strings.Split(norm, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			comments = nil
			continue
		}
		if strings.HasPrefix(trim, "#") {
			comments = append(comments, strings.TrimSpace(strings.TrimPrefix(trim, "#")))
			continue
		}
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
			Label:       k,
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

// DiscoverScriptOptsForm builds a unified L1+L2 progressive form following exact 4-tier priority:
// 1. Packaged default script-opts/<id>.conf template (stored under ~~/.mpvhub/templates/<pkg>/)
// 2. Static Lua/JS literal scan of installed .lua/.js/.mjs entrypoints
// 3. Existing disk script-opts/<id>.conf (L0 Raw KV fallback)
// 4. Merged by key with L2 pkg.OptionsSchema (never hiding upstream keys, redacting secret fields!)
func DiscoverScriptOptsForm(mpvConfigDir string, pkg *PackageManifest, locked *LockedPackage) (ScriptOptsForm, error) {
	form := ScriptOptsForm{}
	if pkg != nil {
		form.PackageID = pkg.ID
		form.ScriptOptsName = pkg.ScriptOptsName
	}
	if locked != nil {
		if form.PackageID == "" {
			form.PackageID = locked.ID
		}
		if form.ScriptOptsName == "" {
			form.ScriptOptsName = locked.ScriptOptsName
		}
	}

	fieldsByKey := make(map[string]ScriptOptField)
	var keyOrder []string
	upsert := func(f ScriptOptField) {
		if _, exists := fieldsByKey[f.Key]; !exists {
			keyOrder = append(keyOrder, f.Key)
		}
		fieldsByKey[f.Key] = f
	}

	// Step A: Scan installed .lua and .js/.mjs scripts & submodules (supports cross-file default lookup; never executes scripts)
	if locked != nil {
		type scriptSourceFile struct {
			rel     string
			ext     string
			content string
		}
		var scriptFiles []scriptSourceFile
		for _, f := range locked.Files {
			ext := strings.ToLower(filepath.Ext(f.Path))
			if ext == ".lua" || ext == ".js" || ext == ".mjs" {
				full := filepath.Join(mpvConfigDir, filepath.FromSlash(f.Path))
				if locked.Status == "disabled" && (f.Kind == "script" || f.Kind == "script-module") && locked.DisabledDir != "" {
					full = filepath.Join(mpvConfigDir, filepath.FromSlash(locked.DisabledDir), filepath.FromSlash(f.Path))
				}
				if raw, err := os.ReadFile(full); err == nil {
					scriptFiles = append(scriptFiles, scriptSourceFile{rel: f.Path, ext: ext, content: string(raw)})
				}
			}
		}
		for _, sf := range scriptFiles {
			fallback := strings.TrimSuffix(filepath.Base(sf.rel), filepath.Ext(sf.rel))
			if fallback == "main" {
				fallback = filepath.Base(filepath.Dir(sf.rel))
			}
			id, tableName := findReadOptionsCall(sf.content, fallback)
			if tableName == "" {
				continue
			}
			if form.ScriptOptsName == "" && id != "" {
				form.ScriptOptsName = id
			}
			var scanned []ScriptOptField
			if sf.ext == ".lua" {
				scanned = scanLuaTableDefaults(sf.content, tableName)
				if len(scanned) == 0 {
					for _, other := range scriptFiles {
						if other.rel == sf.rel || other.ext != ".lua" {
							continue
						}
						if alt := scanLuaTableDefaults(other.content, tableName); len(alt) > 0 {
							scanned = alt
							break
						}
					}
				}
			} else {
				scanned = scanJSObjectDefaults(sf.content, tableName)
				if len(scanned) == 0 {
					for _, other := range scriptFiles {
						if other.rel == sf.rel || (other.ext != ".js" && other.ext != ".mjs") {
							continue
						}
						if alt := scanJSObjectDefaults(other.content, tableName); len(alt) > 0 {
							scanned = alt
							break
						}
					}
				}
			}
			for _, field := range scanned {
				upsert(field)
			}
		}
	}
	if form.ScriptOptsName == "" && form.PackageID != "" {
		parts := strings.Split(form.PackageID, "/")
		form.ScriptOptsName = parts[len(parts)-1]
	}

	// Strictly validate ScriptOptsName BEFORE touching disk (prevents GET path traversal e.g. "../mpv")
	cleanOptName := strings.TrimSpace(form.ScriptOptsName)
	if cleanOptName == "" || !reSafeScriptOptName.MatchString(cleanOptName) || strings.Contains(cleanOptName, "..") {
		return ScriptOptsForm{}, fmt.Errorf("invalid scriptOptsName %q", form.ScriptOptsName)
	}
	form.ScriptOptsName = cleanOptName

	// Step B: Overlay persisted packaged template defaults (~~/.mpvhub/templates/<pkg>/script-opts/<id>.conf)
	if locked != nil && locked.TemplateDir != "" {
		tmplPath := filepath.Join(mpvConfigDir, filepath.FromSlash(locked.TemplateDir), "script-opts", form.ScriptOptsName+".conf")
		if tmplRaw, err := os.ReadFile(tmplPath); err == nil && len(tmplRaw) > 0 {
			for _, tf := range ParseTemplateConf(tmplRaw) {
				if cur, exists := fieldsByKey[tf.Key]; exists {
					if cur.Default == "" {
						cur.Default = tf.Default
					}
					if cur.Description == "" && tf.Description != "" {
						cur.Description = tf.Description
					}
					fieldsByKey[tf.Key] = cur
				} else {
					upsert(tf)
				}
			}
		}
	}

	// Step C: Read disk script-opts/<id>.conf (preserving template/Lua/JS defaults while overlaying disk values)
	confPath := filepath.Join(mpvConfigDir, "script-opts", form.ScriptOptsName+".conf")
	form.ConfPath = confPath
	diskRaw, rev, _ := mpvconf.ReadFileWithRevision(confPath)
	form.FileRevision = rev
	diskValues := make(map[string]string)
	if len(diskRaw) > 0 {
		for _, tf := range ParseTemplateConf(diskRaw) {
			diskValues[tf.Key] = tf.Value
			if cur, exists := fieldsByKey[tf.Key]; exists {
				cur.Value = tf.Value
				if cur.Description == "" && tf.Description != "" {
					cur.Description = tf.Description
				}
				fieldsByKey[tf.Key] = cur
			} else {
				tf.Default = ""
				tf.Source = "disk"
				upsert(tf)
			}
		}
	}

	// Step D: Merge L2 OptionsSchema (falling back to locked.OptionsSchema for --local / cross-Tap / offline packages!)
	// onto L1 fields by key (never dropping L1 keys; write-only redaction for secret!).
	l2Schema := EffectiveOptionsSchema(pkg, locked)
	for _, l2 := range l2Schema {
		cur, exists := fieldsByKey[l2.Key]
		if !exists {
			cur = ScriptOptField{
				Key:     l2.Key,
				Value:   l2.Default,
				Default: l2.Default,
				Source:  "l2-schema",
			}
			keyOrder = append(keyOrder, l2.Key)
		}
		if l2.Label != "" {
			cur.Label = l2.Label
		}
		if l2.Description != "" {
			cur.Description = l2.Description
		}
		if l2.Placeholder != "" {
			cur.Placeholder = l2.Placeholder
		}
		if l2.Type != "" {
			cur.Type = l2.Type
		}
		if len(l2.Options) > 0 {
			cur.Options = l2.Options
		}
		if l2.Min != nil {
			cur.Min = l2.Min
		}
		if l2.Max != nil {
			cur.Max = l2.Max
		}
		if l2.Step != nil {
			cur.Step = l2.Step
		}
		if l2.Unit != "" {
			cur.Unit = l2.Unit
		}
		if len(l2.L10n) > 0 {
			cur.L10n = l2.L10n
		}
		if cur.Default == "" && l2.Default != "" {
			cur.Default = l2.Default
		}
		if cur.Type == "secret" {
			form.HasSecrets = true
			diskVal := strings.TrimSpace(diskValues[l2.Key])
			if diskVal != "" {
				cur.SecretState = &SecretFieldState{
					Configured: true,
					Source:     "file",
					MaskedHint: MaskSecretHint(diskVal),
				}
			} else {
				cur.SecretState = &SecretFieldState{Configured: false}
			}
			// NEVER send secret plaintext to the browser!
			cur.Value = ""
			cur.Default = ""
		} else if cur.Value == "" {
			cur.Value = cur.Default
		}
		fieldsByKey[l2.Key] = cur
	}

	sort.Strings(keyOrder)
	for _, k := range keyOrder {
		form.Fields = append(form.Fields, fieldsByKey[k])
	}
	return form, nil
}
