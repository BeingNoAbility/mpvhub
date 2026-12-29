package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

type scriptSourceFile struct {
	rel     string
	ext     string
	content string
}

func collectInstalledScriptSources(mpvConfigDir string, locked *LockedPackage) []scriptSourceFile {
	if locked == nil {
		return nil
	}
	var scriptFiles []scriptSourceFile
	for _, f := range locked.Files {
		ext := strings.ToLower(filepath.Ext(f.Path))
		if ext != ".lua" && ext != ".js" && ext != ".mjs" {
			continue
		}
		full := filepath.Join(mpvConfigDir, filepath.FromSlash(f.Path))
		if locked.Status == "disabled" && (f.Kind == "script" || f.Kind == "script-module") && locked.DisabledDir != "" {
			full = filepath.Join(mpvConfigDir, filepath.FromSlash(locked.DisabledDir), filepath.FromSlash(f.Path))
		}
		if raw, err := os.ReadFile(full); err == nil { //nolint:gosec // G304: reads owned package script path under MpvConfigDir
			scriptFiles = append(scriptFiles, scriptSourceFile{rel: f.Path, ext: ext, content: string(raw)})
		}
	}
	return scriptFiles
}

func scanScriptTableWithFallback(sf scriptSourceFile, all []scriptSourceFile, tableName string) []ScriptOptField {
	isLua := sf.ext == ".lua"
	scanFn := scanJSObjectDefaults
	if isLua {
		scanFn = scanLuaTableDefaults
	}
	if scanned := scanFn(sf.content, tableName); len(scanned) > 0 {
		return scanned
	}
	for _, other := range all {
		if other.rel == sf.rel {
			continue
		}
		if isLua && other.ext != ".lua" {
			continue
		}
		if !isLua && other.ext != ".js" && other.ext != ".mjs" {
			continue
		}
		if alt := scanFn(other.content, tableName); len(alt) > 0 {
			return alt
		}
	}
	return nil
}

func scanInstalledScriptsForOptions(mpvConfigDir string, locked *LockedPackage, currentOptName string) (string, []ScriptOptField) {
	optName := currentOptName
	scriptFiles := collectInstalledScriptSources(mpvConfigDir, locked)
	var scannedFields []ScriptOptField
	for _, sf := range scriptFiles {
		fallback := strings.TrimSuffix(filepath.Base(sf.rel), filepath.Ext(sf.rel))
		if fallback == "main" {
			fallback = filepath.Base(filepath.Dir(sf.rel))
		}
		id, tableName := findReadOptionsCall(sf.content, fallback)
		if tableName == "" {
			continue
		}
		if optName == "" && id != "" {
			optName = id
		}
		scannedFields = append(scannedFields, scanScriptTableWithFallback(sf, scriptFiles, tableName)...)
	}
	return optName, scannedFields
}

func applyTemplateConfLayer(mpvConfigDir string, locked *LockedPackage, optName string, fieldsByKey map[string]ScriptOptField, recordExtra func(string)) []string {
	if locked == nil || locked.TemplateDir == "" {
		return nil
	}
	tmplPath := filepath.Join(mpvConfigDir, filepath.FromSlash(locked.TemplateDir), "script-opts", optName+".conf")
	tmplRaw, err := os.ReadFile(tmplPath) //nolint:gosec // G304: reads packaged template using validated TemplateDir and optName
	if err != nil || len(tmplRaw) == 0 {
		return nil
	}
	var tmplOrder []string
	for _, tf := range ParseTemplateConf(tmplRaw) {
		tmplOrder = append(tmplOrder, tf.Key)
		cur, exists := fieldsByKey[tf.Key]
		if !exists {
			fieldsByKey[tf.Key] = tf
			recordExtra(tf.Key)
			continue
		}
		// Packaged template overrides static-scan default & comment while preserving richer inferred type if needed
		if tf.Default != "" {
			cur.Default = tf.Default
			cur.Value = tf.Value
		}
		if tf.Description != "" {
			cur.Description = tf.Description
		}
		if tf.Type != "" && tf.Type != "string" {
			cur.Type = tf.Type
		}
		cur.Source = "template"
		fieldsByKey[tf.Key] = cur
	}
	return tmplOrder
}

func applyDiskConfLayer(confPath string, fieldsByKey map[string]ScriptOptField, recordExtra func(string)) (mpvconf.FileRevision, map[string]string) {
	diskRaw, rev, _ := mpvconf.ReadFileWithRevision(confPath)
	diskValues := make(map[string]string)
	if len(diskRaw) == 0 {
		return rev, diskValues
	}
	for _, tf := range ParseTemplateConf(diskRaw) {
		diskValues[tf.Key] = tf.Value
		if cur, exists := fieldsByKey[tf.Key]; exists {
			cur.Value = tf.Value
			if cur.Description == "" && tf.Description != "" {
				cur.Description = tf.Description
			}
			fieldsByKey[tf.Key] = cur
			continue
		}
		tf.Default = ""
		tf.Source = "disk"
		fieldsByKey[tf.Key] = tf
		recordExtra(tf.Key)
	}
	return rev, diskValues
}

func mergeL2FieldMetadata(cur ScriptOptField, l2 OptionSchemaField) ScriptOptField {
	if l2.Label != "" {
		cur.Label = l2.Label
	}
	if l2.Group != "" {
		cur.Group = l2.Group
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
	if l2.Readonly {
		cur.Readonly = true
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
	if cur.Type != "secret" && !IsSensitiveScriptOptKeyName(l2.Key) && cur.Value == "" {
		cur.Value = cur.Default
	}
	return cur
}

func applyL2SchemaLayer(l2Schema []OptionSchemaField, fieldsByKey map[string]ScriptOptField) []string {
	l2KeySet := make(map[string]bool, len(l2Schema))
	l2Order := make([]string, 0, len(l2Schema))
	for _, l2 := range l2Schema {
		if !l2KeySet[l2.Key] {
			l2KeySet[l2.Key] = true
			l2Order = append(l2Order, l2.Key)
		}
		cur, exists := fieldsByKey[l2.Key]
		if !exists {
			cur = ScriptOptField{
				Key:     l2.Key,
				Label:   humanizeScriptOptKey(l2.Key),
				Value:   l2.Default,
				Default: l2.Default,
				Source:  "l2-schema",
			}
		}
		fieldsByKey[l2.Key] = mergeL2FieldMetadata(cur, l2)
	}
	return l2Order
}

func redactSensitiveFormFields(fieldsByKey map[string]ScriptOptField, diskValues map[string]string) bool {
	hasSecrets := false
	for k, cur := range fieldsByKey {
		if cur.Type != "secret" && !IsSensitiveScriptOptKeyName(k) {
			continue
		}
		cur.Type = "secret"
		hasSecrets = true
		diskVal := strings.TrimSpace(diskValues[k])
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
		fieldsByKey[k] = cur
	}
	return hasSecrets
}

func orderFormFields(fieldsByKey map[string]ScriptOptField, l2Order, tmplOrder, extraKeys []string) []ScriptOptField {
	var fields []ScriptOptField
	emitted := make(map[string]bool, len(fieldsByKey))
	emitKeys := func(keys []string) {
		for _, k := range keys {
			if f, ok := fieldsByKey[k]; ok && !emitted[k] {
				emitted[k] = true
				fields = append(fields, f)
			}
		}
	}
	emitKeys(l2Order)
	if len(l2Order) == 0 {
		emitKeys(tmplOrder)
	}
	var remaining []string
	for _, k := range extraKeys {
		if !emitted[k] {
			remaining = append(remaining, k)
		}
	}
	sort.Strings(remaining)
	emitKeys(remaining)
	return fields
}

// DiscoverScriptOptsForm builds a unified L1+L2 progressive form following exact §5.2 priority:
//
//	L2 optionsSchema > packaged default template .conf > static Lua/JS read_options scan > disk current values.
//
// Field ordering strictly preserves L2 optionsSchema declaration order; extra L1/disk keys follow alphabetically.
func DiscoverScriptOptsForm(mpvConfigDir string, pkg *PackageManifest, locked *LockedPackage) (ScriptOptsForm, error) {
	form := ScriptOptsForm{
		Groups: EffectiveOptionGroups(pkg, locked),
	}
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

	optName, scannedFields := scanInstalledScriptsForOptions(mpvConfigDir, locked, form.ScriptOptsName)
	form.ScriptOptsName = optName
	if form.ScriptOptsName == "" && form.PackageID != "" {
		parts := strings.Split(form.PackageID, "/")
		form.ScriptOptsName = parts[len(parts)-1]
	}

	// Strictly validate ScriptOptsName BEFORE touching disk (prevents path traversal e.g. "../mpv")
	cleanOptName := strings.TrimSpace(form.ScriptOptsName)
	if cleanOptName == "" || !reSafeScriptOptName.MatchString(cleanOptName) || strings.Contains(cleanOptName, "..") {
		return ScriptOptsForm{}, fmt.Errorf("invalid scriptOptsName %q", form.ScriptOptsName)
	}
	form.ScriptOptsName = cleanOptName

	fieldsByKey := make(map[string]ScriptOptField)
	var extraKeys []string
	seenExtra := make(map[string]bool)
	recordExtra := func(k string) {
		if !seenExtra[k] {
			seenExtra[k] = true
			extraKeys = append(extraKeys, k)
		}
	}

	// Layer 1 (lowest metadata priority): static Lua/JS scan
	for _, field := range scannedFields {
		if _, exists := fieldsByKey[field.Key]; !exists {
			fieldsByKey[field.Key] = field
			recordExtra(field.Key)
		}
	}

	// Layer 2 (higher metadata priority than static scan per §5.2): packaged template .conf
	tmplOrder := applyTemplateConfLayer(mpvConfigDir, locked, form.ScriptOptsName, fieldsByKey, recordExtra)

	// Layer 3 (authoritative user current value): disk script-opts/<id>.conf
	form.ConfPath = filepath.Join(mpvConfigDir, "script-opts", form.ScriptOptsName+".conf")
	var diskValues map[string]string
	form.FileRevision, diskValues = applyDiskConfLayer(form.ConfPath, fieldsByKey, recordExtra)

	// Layer 4 (highest metadata priority): L2 OptionsSchema, preserving exact author declaration order!
	l2Order := applyL2SchemaLayer(EffectiveOptionsSchema(pkg, locked), fieldsByKey)

	// Defense-in-depth: redact BOTH L2 type="secret" fields AND any L1/disk/template field
	// whose key matches IsSensitiveScriptOptKeyName so credentials never leak to browsers.
	form.HasSecrets = redactSensitiveFormFields(fieldsByKey, diskValues)
	form.Fields = orderFormFields(fieldsByKey, l2Order, tmplOrder, extraKeys)
	return form, nil
}
