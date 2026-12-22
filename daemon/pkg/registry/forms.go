package registry

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvconf"
)

// ScriptOptField represents one merged L1/L2 editable field for script-opts/<id>.conf.
type ScriptOptField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type"` // bool | number | color | select | string
	Value       string   `json:"value"`
	Default     string   `json:"default,omitempty"`
	Source      string   `json:"source"` // template | lua-scan | disk | l2-schema
	Choices     []string `json:"choices,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
}

// ScriptOptsForm is the complete L1/L2 progressive UI form for one plugin.
type ScriptOptsForm struct {
	PackageID      string               `json:"packageId"`
	ScriptOptsName string               `json:"scriptOptsName"`
	ConfPath       string               `json:"confPath"`
	FileRevision   mpvconf.FileRevision `json:"fileRevision"`
	Fields         []ScriptOptField     `json:"fields"`
}

var (
	reReadOptionsCall = regexp.MustCompile(`read_options\s*\(\s*([a-zA-Z_][a-zA-Z0-9_]*)(?:\s*,\s*["']([^"']+)["'])?`)
	reLuaTableStart   = regexp.MustCompile(`(?:local\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s*=\s*\{`)
	reLuaKV           = regexp.MustCompile(`^\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*=\s*(.+?)\s*,?\s*(?:--(.*))?$`)
	reHexColor        = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)
)

// ScanLuaReadOptions statically scans a Lua script for `options.read_options(tbl, "id")`
// and parses top-level literal defaults (NEVER executing Lua!). Expressions fall back to raw string.
func ScanLuaReadOptions(luaSource, fallbackName string) (scriptOptsID string, fields []ScriptOptField) {
	scriptOptsID = fallbackName
	norm := strings.ReplaceAll(luaSource, "\r\n", "\n")

	tableName := ""
	if m := reReadOptionsCall.FindStringSubmatch(norm); m != nil {
		tableName = m[1]
		if strings.TrimSpace(m[2]) != "" {
			scriptOptsID = strings.TrimSpace(m[2])
		}
	}
	if tableName == "" {
		return scriptOptsID, nil
	}

	lines := strings.Split(norm, "\n")
	inTable := false
	depth := 0
	var commentBuf []string

	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !inTable {
			if m := reLuaTableStart.FindStringSubmatch(line); m != nil && m[1] == tableName {
				inTable = true
				depth = strings.Count(line, "{") - strings.Count(line, "}")
				if depth <= 0 {
					inTable = false
				}
			}
			continue
		}

		// Track nested braces so nested sub-tables don't pollute top-level keys
		openCount := strings.Count(line, "{")
		closeCount := strings.Count(line, "}")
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

		if depth == 1 {
			if m := reLuaKV.FindStringSubmatch(line); m != nil {
				key := m[1]
				rawVal := strings.TrimSpace(m[2])
				inlineDesc := strings.TrimSpace(m[3])
				desc := strings.Join(commentBuf, " ")
				if inlineDesc != "" {
					if desc != "" {
						desc += " "
					}
					desc += inlineDesc
				}
				commentBuf = nil

				val, typ := parseLuaLiteral(rawVal)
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
	return scriptOptsID, fields
}

func parseLuaLiteral(raw string) (string, string) {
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
	// Complex expression or nested table -> safe raw string fallback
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

// DiscoverScriptOptsForm builds a unified L1+L2 progressive form following exact priority:
// 1. Packaged default script-opts/<id>.conf template
// 2. Static Lua literal scan of installed .lua entrypoints
// 3. Existing disk script-opts/<id>.conf (L0 Raw KV fallback)
// 4. Merged by key with L2 pkg.OptionsSchema (never hiding upstream keys!)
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

	// Step A: Scan installed .lua scripts & script-modules (L1 static literal scan; never executes Lua)
	if locked != nil {
		for _, f := range locked.Files {
			if strings.HasSuffix(strings.ToLower(f.Path), ".lua") {
				full := filepath.Join(mpvConfigDir, filepath.FromSlash(f.Path))
				if locked.Status == "disabled" && f.Kind == "script" && locked.DisabledDir != "" {
					full = filepath.Join(mpvConfigDir, filepath.FromSlash(locked.DisabledDir), filepath.FromSlash(f.Path))
				}
				if raw, err := os.ReadFile(full); err == nil {
					fallback := strings.TrimSuffix(filepath.Base(f.Path), ".lua")
					if fallback == "main" {
						fallback = filepath.Base(filepath.Dir(f.Path))
					}
					id, scanned := ScanLuaReadOptions(string(raw), fallback)
					if form.ScriptOptsName == "" && id != "" {
						form.ScriptOptsName = id
					}
					for _, sf := range scanned {
						upsert(sf)
					}
				}
			}
		}
	}
	if form.ScriptOptsName == "" && form.PackageID != "" {
		parts := strings.Split(form.PackageID, "/")
		form.ScriptOptsName = parts[len(parts)-1]
	}

	// Step B: Read disk script-opts/<id>.conf (both template comments and current disk overrides!)
	confPath := filepath.Join(mpvConfigDir, "script-opts", form.ScriptOptsName+".conf")
	form.ConfPath = confPath
	diskRaw, rev, _ := mpvconf.ReadFileWithRevision(confPath)
	form.FileRevision = rev
	if len(diskRaw) > 0 {
		for _, tf := range ParseTemplateConf(diskRaw) {
			if cur, exists := fieldsByKey[tf.Key]; exists {
				cur.Value = tf.Value
				if cur.Description == "" && tf.Description != "" {
					cur.Description = tf.Description
				}
				fieldsByKey[tf.Key] = cur
			} else {
				tf.Source = "disk"
				upsert(tf)
			}
		}
	}

	// Step C: Merge L2 OptionsSchema onto L1 fields by key (enriching labels/ranges without dropping L1 keys!)
	if pkg != nil {
		for _, l2 := range pkg.OptionsSchema {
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
			if l2.LabelZH != "" {
				cur.Label = l2.LabelZH
			} else if l2.Label != "" {
				cur.Label = l2.Label
			}
			if l2.Description != "" {
				cur.Description = l2.Description
			}
			if l2.Type != "" {
				cur.Type = l2.Type
			}
			if len(l2.Choices) > 0 {
				cur.Choices = l2.Choices
			}
			if l2.Min != nil {
				cur.Min = l2.Min
			}
			if l2.Max != nil {
				cur.Max = l2.Max
			}
			if cur.Default == "" && l2.Default != "" {
				cur.Default = l2.Default
			}
			if cur.Value == "" {
				cur.Value = cur.Default
			}
			fieldsByKey[l2.Key] = cur
		}
	}

	sort.Strings(keyOrder)
	for _, k := range keyOrder {
		form.Fields = append(form.Fields, fieldsByKey[k])
	}
	return form, nil
}
