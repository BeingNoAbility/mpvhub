package registry

import (
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

func validatePackageMetadata(scope string, pkg PackageManifest) error {
	if pkg.Category != "" && !validCategories[pkg.Category] {
		return fmt.Errorf("%w: %s has invalid category %q", ErrIndexValidation, scope, pkg.Category)
	}
	if strings.TrimSpace(pkg.Version) == "" {
		return fmt.Errorf("%w: %s missing required SemVer version", ErrIndexValidation, scope)
	}
	if IsDisallowedSnapshotVersion(pkg.Version) {
		return fmt.Errorf("%w: %s version %q is forbidden (SemVer ignores +build in ordering; use 0.0.YYYYMMDD[+<shortsha>])", ErrIndexValidation, scope, pkg.Version)
	}
	if _, err := ParseSemVer(pkg.Version); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrIndexValidation, scope, err)
	}
	if pkg.Homepage != "" && !strings.HasPrefix(pkg.Homepage, "https://") {
		return fmt.Errorf("%w: %s homepage %q must start with https://", ErrIndexValidation, scope, pkg.Homepage)
	}
	for _, capName := range pkg.Capabilities {
		if !ObjectiveCapabilities[capName] {
			return fmt.Errorf("%w: %s has invalid capability %q", ErrIndexValidation, scope, capName)
		}
	}
	if pkg.Provenance != nil {
		if err := validatePackageProvenance(scope, pkg.Provenance); err != nil {
			return err
		}
	}
	if pkg.MinMpvVersion != "" {
		if _, err := ParseSemVer(pkg.MinMpvVersion); err != nil {
			return fmt.Errorf("%w: %s invalid minMpvVersion: %w", ErrIndexValidation, scope, err)
		}
	}
	if pkg.MinMpvhubVersion != "" {
		if _, err := ParseSemVer(pkg.MinMpvhubVersion); err != nil {
			return fmt.Errorf("%w: %s invalid minMpvhubVersion: %w", ErrIndexValidation, scope, err)
		}
	}
	return nil
}

func validatePackageProvenance(scope string, prov *ProvenanceSpec) error {
	if !strings.HasPrefix(prov.SourceRepo, "https://") {
		return fmt.Errorf("%w: %s provenance.sourceRepo must start with https://", ErrIndexValidation, scope)
	}
	if !reValidCommitSHA.MatchString(prov.SourceCommit) {
		return fmt.Errorf("%w: %s provenance.sourceCommit must be a 40-char lowercase hex SHA", ErrIndexValidation, scope)
	}
	if !validProvenanceBuiltBy[prov.BuiltBy] {
		return fmt.Errorf("%w: %s provenance.builtBy %q is invalid", ErrIndexValidation, scope, prov.BuiltBy)
	}
	if prov.AttestationURL != "" && !strings.HasPrefix(prov.AttestationURL, "https://") {
		return fmt.Errorf("%w: %s provenance.attestationUrl must start with https://", ErrIndexValidation, scope)
	}
	return nil
}

func validatePackageRelations(scope string, pkg PackageManifest) error {
	for _, slot := range pkg.Provides {
		if err := ValidateSlot(slot); err != nil {
			return fmt.Errorf("%s: %w", scope, err)
		}
	}
	for _, dep := range pkg.Requires {
		if _, err := ParseDepConstraint(dep, true); err != nil {
			return fmt.Errorf("%w: %s requires: %w", ErrIndexValidation, scope, err)
		}
	}
	for _, conf := range pkg.Conflicts {
		if _, err := ParseDepConstraint(conf, false); err != nil {
			return fmt.Errorf("%w: %s conflicts: %w", ErrIndexValidation, scope, err)
		}
	}
	for _, rec := range pkg.Recommends {
		if !reValidPkgID.MatchString(rec) {
			return fmt.Errorf("%w: %s has invalid recommends package id %q", ErrIndexValidation, scope, rec)
		}
	}
	for _, dep := range pkg.SystemDeps {
		if !reValidSystemDep.MatchString(dep) || strings.Contains(dep, "..") {
			return fmt.Errorf("%w: %s has invalid systemDeps entry %q", ErrIndexValidation, scope, dep)
		}
	}
	if pkg.ScriptOptsName != "" {
		if !reSafeScriptOptName.MatchString(pkg.ScriptOptsName) || strings.Contains(pkg.ScriptOptsName, "..") {
			return fmt.Errorf("%w: %s has invalid scriptOptsName %q", ErrIndexValidation, scope, pkg.ScriptOptsName)
		}
	}
	return nil
}

func validateAdminEntrySpec(scope string, ae *AdminEntrySpec) error {
	if ae.Kind != "binary" && ae.Kind != "python" {
		return fmt.Errorf("%w: %s has invalid extension.adminEntry.kind %q (expected binary or python)", ErrIndexValidation, scope, ae.Kind)
	}
	if strings.TrimSpace(ae.Path) == "" {
		return fmt.Errorf("%w: %s extension.adminEntry.path is required", ErrIndexValidation, scope)
	}
	if err := validateSafeRelFragment(scope, "extension.adminEntry.path", ae.Path); err != nil {
		return err
	}
	if !strings.HasPrefix(ae.Path, "scripts/") {
		return fmt.Errorf("%w: %s extension.adminEntry.path %q must be inside scripts/", ErrIndexValidation, scope, ae.Path)
	}
	if strings.ContainsAny(ae.Path, " \t") {
		return fmt.Errorf("%w: %s extension.adminEntry.path %q must not contain whitespace", ErrIndexValidation, scope, ae.Path)
	}
	if ae.Kind == "python" {
		if !strings.HasSuffix(ae.Path, ".py") {
			return fmt.Errorf("%w: %s extension.adminEntry.path %q must end with .py for kind=python", ErrIndexValidation, scope, ae.Path)
		}
		return nil
	}
	lowPath := strings.ToLower(ae.Path)
	for _, badExt := range []string{".sh", ".bat", ".cmd", ".ps1", ".vbs", ".js", ".mjs", ".lua", ".py", ".exe"} {
		if strings.HasSuffix(lowPath, badExt) {
			return fmt.Errorf("%w: %s extension.adminEntry.path %q must be an extensionless portable binary path (got %s)", ErrIndexValidation, scope, ae.Path, badExt)
		}
	}
	return nil
}

func validatePackageExtension(scope string, ext *ExtensionSpec) error {
	if ext == nil {
		return nil
	}
	if ext.Protocol != "ext-v1" {
		return fmt.Errorf("%w: %s has unsupported extension.protocol %q (expected ext-v1)", ErrIndexValidation, scope, ext.Protocol)
	}
	if ext.ConfigFile != "" {
		if err := validateSafeRelFragment(scope, "extension.configFile", ext.ConfigFile); err != nil {
			return err
		}
		if !strings.HasPrefix(ext.ConfigFile, "script-opts/") {
			return fmt.Errorf("%w: %s extension.configFile %q must be inside script-opts/", ErrIndexValidation, scope, ext.ConfigFile)
		}
	}
	if ext.ConfigMode != "" && ext.ConfigMode != "0600" && ext.ConfigMode != "0644" {
		return fmt.Errorf("%w: %s has invalid extension.configMode %q", ErrIndexValidation, scope, ext.ConfigMode)
	}
	if ext.AdminEntry != nil {
		return validateAdminEntrySpec(scope, ext.AdminEntry)
	}
	return nil
}

func validateArtifactEntry(scope string, art ArtifactSpec, allowLoopback bool) error {
	if art.OS != "" && !validArtifactOS[art.OS] {
		return fmt.Errorf("%w: %s has invalid artifact os %q", ErrIndexValidation, scope, art.OS)
	}
	if art.Arch != "" && !validArtifactArch[art.Arch] {
		return fmt.Errorf("%w: %s has invalid artifact arch %q", ErrIndexValidation, scope, art.Arch)
	}
	if art.URL != "" {
		isLoopbackHTTP := allowLoopback && (strings.HasPrefix(art.URL, "http://127.0.0.1:") || strings.HasPrefix(art.URL, "http://[::1]:"))
		if !strings.HasPrefix(art.URL, "https://") && !isLoopbackHTTP {
			return fmt.Errorf("%w: %s artifact url %q must start with https://", ErrIndexValidation, scope, art.URL)
		}
	}
	if art.SHA256 != "" && !reValidSHA256.MatchString(strings.ToLower(art.SHA256)) {
		return fmt.Errorf("%w: %s artifact sha256 %q must be 64 hex chars", ErrIndexValidation, scope, art.SHA256)
	}
	if art.Format != "" {
		if _, err := NormalizeArchiveFormat(art.Format); err != nil {
			return fmt.Errorf("%s: %w", scope, err)
		}
	}
	if err := validateSafeRelFragment(scope, "mirrorPath", art.MirrorPath); err != nil {
		return err
	}
	for _, ex := range art.Executables {
		if strings.TrimSpace(ex) == "" {
			return fmt.Errorf("%w: %s has empty executable entry", ErrIndexValidation, scope)
		}
		if err := validateSafeRelFragment(scope, "executable", ex); err != nil {
			return err
		}
	}
	for _, lib := range art.NativeLibs {
		if strings.TrimSpace(lib) == "" {
			return fmt.Errorf("%w: %s has empty nativeLibs entry", ErrIndexValidation, scope)
		}
		if err := validateSafeRelFragment(scope, "nativeLib", lib); err != nil {
			return err
		}
	}
	return nil
}

func validatePackageShaders(scope string, shaders []mpvconf.ShaderEntry, presets []mpvconf.ShaderPreset) error {
	if len(shaders) > 0 && len(presets) > 0 {
		return fmt.Errorf("%w: %s cannot declare both shaders and shaderPresets (strictly mutually exclusive)", ErrIndexValidation, scope)
	}
	for _, sh := range shaders {
		if err := validateShaderEntry(scope, sh); err != nil {
			return err
		}
	}
	if len(presets) == 0 {
		return nil
	}
	seenPreset := make(map[string]bool, len(presets))
	defaultCount := 0
	for _, pr := range presets {
		if err := validateShaderPreset(scope, pr, seenPreset); err != nil {
			return err
		}
		if pr.Default {
			defaultCount++
		}
	}
	if defaultCount != 1 {
		return fmt.Errorf("%w: %s shaderPresets must mark exactly one preset with default: true (got %d)", ErrIndexValidation, scope, defaultCount)
	}
	return nil
}

func validatePackageOSOverrides(scope string, overrides map[string]OSOverrideBlock) error {
	for osName, ov := range overrides {
		if !validTargetOS[osName] {
			return fmt.Errorf("%w: %s osOverrides key %q must be linux, darwin, or windows", ErrIndexValidation, scope, osName)
		}
		if ov.SystemDeps == nil && len(ov.MpvConfPatches) == 0 && len(ov.InputBindings) == 0 {
			return fmt.Errorf("%w: %s osOverrides.%s must specify at least one override", ErrIndexValidation, scope, osName)
		}
		if ov.SystemDeps != nil {
			for _, dep := range *ov.SystemDeps {
				if !reValidSystemDep.MatchString(dep) || strings.Contains(dep, "..") {
					return fmt.Errorf("%w: %s osOverrides.%s has invalid systemDeps entry %q", ErrIndexValidation, scope, osName, dep)
				}
			}
		}
		if err := validateOptionMap(scope+" osOverrides."+osName, ov.MpvConfPatches); err != nil {
			return err
		}
		for _, b := range ov.InputBindings {
			if err := validateInputBinding(scope+" osOverrides."+osName, b, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateOptionSchemaField(scope string, f OptionSchemaField, groupIDs map[string]bool) error {
	if !reValidOptKey.MatchString(f.Key) || hasControlChar(f.Key) {
		return fmt.Errorf("%w: %s has invalid optionsSchema key %q", ErrIndexValidation, scope, f.Key)
	}
	if strings.TrimSpace(f.Label) == "" {
		return fmt.Errorf("%w: %s option %q missing required label", ErrIndexValidation, scope, f.Key)
	}
	if f.Group != "" && !groupIDs[f.Group] {
		return fmt.Errorf("%w: %s option %q references undeclared optionGroups id %q", ErrIndexValidation, scope, f.Key, f.Group)
	}
	if !validFieldTypes[f.Type] {
		return fmt.Errorf("%w: %s option %q has invalid type %q", ErrIndexValidation, scope, f.Key, f.Type)
	}
	if hasControlChar(f.Label) || hasControlChar(f.Description) || hasControlChar(f.Placeholder) || hasControlChar(f.Default) {
		return fmt.Errorf("%w: %s option %q contains disallowed control characters", ErrIndexValidation, scope, f.Key)
	}
	for lang, loc := range f.L10n {
		if hasControlChar(lang) || hasControlChar(loc.Label) || hasControlChar(loc.Description) || hasControlChar(loc.Placeholder) {
			return fmt.Errorf("%w: %s option %q l10n[%q] contains disallowed control characters", ErrIndexValidation, scope, f.Key, lang)
		}
	}
	for _, ch := range f.Options {
		if hasControlChar(ch.Value) || hasControlChar(ch.Label) {
			return fmt.Errorf("%w: %s option %q choice contains disallowed control characters", ErrIndexValidation, scope, f.Key)
		}
		for lang, loc := range ch.L10n {
			if hasControlChar(lang) || hasControlChar(loc.Label) || strings.TrimSpace(loc.Label) == "" {
				return fmt.Errorf("%w: %s option %q choice %q has invalid l10n[%q]", ErrIndexValidation, scope, f.Key, ch.Value, lang)
			}
		}
	}
	return nil
}

func validatePackageOptions(scope string, groups []OptionGroup, fields []OptionSchemaField) error {
	groupIDs := make(map[string]bool, len(groups))
	for _, grp := range groups {
		if !reValidGroupID.MatchString(grp.ID) || hasControlChar(grp.ID) {
			return fmt.Errorf("%w: %s has invalid optionGroups id %q", ErrIndexValidation, scope, grp.ID)
		}
		if groupIDs[grp.ID] {
			return fmt.Errorf("%w: %s has duplicate optionGroups id %q", ErrIndexValidation, scope, grp.ID)
		}
		if strings.TrimSpace(grp.Label) == "" || hasControlChar(grp.Label) || hasControlChar(grp.Description) {
			return fmt.Errorf("%w: %s optionGroups %q has invalid label or description", ErrIndexValidation, scope, grp.ID)
		}
		for lang, loc := range grp.L10n {
			if hasControlChar(lang) || hasControlChar(loc.Label) || hasControlChar(loc.Description) {
				return fmt.Errorf("%w: %s optionGroups %q has invalid l10n[%q]", ErrIndexValidation, scope, grp.ID, lang)
			}
		}
		groupIDs[grp.ID] = true
	}
	for _, f := range fields {
		if err := validateOptionSchemaField(scope, f, groupIDs); err != nil {
			return err
		}
	}
	return nil
}

// ValidatePackageManifest validates a package manifest 100% consistently with mpv-pkg.schema.json.
func ValidatePackageManifest(pkg PackageManifest) error {
	if pkg.SchemaVersion != 0 && pkg.SchemaVersion != 1 {
		return fmt.Errorf("%w: unsupported manifest schemaVersion %d", ErrIndexValidation, pkg.SchemaVersion)
	}
	if !reValidPkgID.MatchString(pkg.ID) || hasControlChar(pkg.ID) {
		return fmt.Errorf("%w: invalid package id %q", ErrIndexValidation, pkg.ID)
	}
	scope := "package " + pkg.ID
	if err := validatePackageMetadata(scope, pkg); err != nil {
		return err
	}
	if err := validatePackageRelations(scope, pkg); err != nil {
		return err
	}
	if err := validatePackageExtension(scope, pkg.Extension); err != nil {
		return err
	}
	allowLoopback := os.Getenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK") == "1"
	for _, art := range pkg.Artifacts {
		if err := validateArtifactEntry(scope, art, allowLoopback); err != nil {
			return err
		}
	}
	if err := validateOptionMap(scope, pkg.MpvConfPatches); err != nil {
		return err
	}
	if err := validatePackageShaders(scope, pkg.Shaders, pkg.ShaderPresets); err != nil {
		return err
	}
	for _, b := range pkg.InputBindings {
		if err := validateInputBinding(scope, b, false); err != nil {
			return err
		}
	}
	if err := validatePackageOSOverrides(scope, pkg.OSOverrides); err != nil {
		return err
	}
	return validatePackageOptions(scope, pkg.OptionGroups, pkg.OptionsSchema)
}

// ValidateManifestStrict enforces full authoring-time required fields for source manifest.yaml
// (used by regtool lint & CI checks). Source manifests MUST NOT self-report capabilities.
func ValidateManifestStrict(pkg PackageManifest, allowEmptyArtifacts bool) error {
	if pkg.SchemaVersion != 1 {
		return fmt.Errorf("%w: schemaVersion must be 1", ErrIndexValidation)
	}
	if pkg.ID == "" || pkg.Name == "" || pkg.Summary == "" || pkg.Category == "" || pkg.Version == "" {
		return fmt.Errorf("%w: package %q missing required fields (id/name/summary/category/version)", ErrIndexValidation, pkg.ID)
	}
	if len(pkg.Capabilities) > 0 || len(pkg.ScanFindings) > 0 {
		return fmt.Errorf("%w: source manifest %q must not declare capabilities or scanFindings (computed automatically by mpvhub-regtool scan)", ErrIndexValidation, pkg.ID)
	}
	if !allowEmptyArtifacts {
		if len(pkg.Artifacts) == 0 {
			return fmt.Errorf("%w: package %q must declare at least one artifact", ErrIndexValidation, pkg.ID)
		}
		for i, art := range pkg.Artifacts {
			if art.OS == "" || art.Arch == "" || art.URL == "" || art.SHA256 == "" || art.Format == "" {
				return fmt.Errorf("%w: package %q artifact[%d] missing required os/arch/url/sha256/format", ErrIndexValidation, pkg.ID, i)
			}
			if _, err := NormalizeArchiveFormat(art.Format); err != nil {
				return fmt.Errorf("package %q artifact[%d]: %w", pkg.ID, i, err)
			}
		}
	}
	return ValidatePackageManifest(pkg)
}

func validateRecipeMaps(rec RecipeSpec, pkgSet map[string]bool) error {
	for pid, presetID := range rec.ShaderPresets {
		if !reValidPkgID.MatchString(pid) {
			return fmt.Errorf("%w: recipe %s shaderPresets has invalid package id %q", ErrIndexValidation, rec.ID, pid)
		}
		if !pkgSet[pid] {
			return fmt.Errorf("%w: recipe %s shaderPresets targets %q which is not in recipe.packages", ErrIndexValidation, rec.ID, pid)
		}
		if presetID != "off" && !reValidPresetID.MatchString(presetID) {
			return fmt.Errorf("%w: recipe %s shaderPresets.%s has invalid preset id %q", ErrIndexValidation, rec.ID, pid, presetID)
		}
	}
	for pid, kv := range rec.ScriptOptsDefaults {
		if !reValidPkgID.MatchString(pid) {
			return fmt.Errorf("%w: recipe %s scriptOptsDefaults has invalid package id %q", ErrIndexValidation, rec.ID, pid)
		}
		if !pkgSet[pid] {
			return fmt.Errorf("%w: recipe %s scriptOptsDefaults targets %q which is not in recipe.packages", ErrIndexValidation, rec.ID, pid)
		}
		for optK, optV := range kv {
			if !reValidOptKey.MatchString(optK) || hasControlChar(optK) || hasControlChar(optV) {
				return fmt.Errorf("%w: recipe %s scriptOptsDefaults.%s has invalid option %q", ErrIndexValidation, rec.ID, pid, optK)
			}
			if IsSensitiveScriptOptKeyName(optK) {
				return fmt.Errorf("%w: recipe %s scriptOptsDefaults refuses secret-like key %s.%s", ErrIndexValidation, rec.ID, pid, optK)
			}
		}
	}
	return nil
}

// ValidateRecipe validates a recipe's ID, package references, options/osOptions, shaderPresets, and scriptOptsDefaults.
func ValidateRecipe(rec RecipeSpec) error {
	if rec.SchemaVersion != 0 && rec.SchemaVersion != 1 {
		return fmt.Errorf("%w: unsupported recipe schemaVersion %d", ErrIndexValidation, rec.SchemaVersion)
	}
	if !reValidRecipeID.MatchString(rec.ID) || hasControlChar(rec.ID) {
		return fmt.Errorf("%w: invalid recipe id %q", ErrIndexValidation, rec.ID)
	}
	pkgSet := make(map[string]bool, len(rec.Packages))
	for _, pkgID := range rec.Packages {
		if !reValidPkgID.MatchString(pkgID) {
			return fmt.Errorf("%w: recipe %s references invalid package id %q", ErrIndexValidation, rec.ID, pkgID)
		}
		pkgSet[pkgID] = true
	}
	if err := validateOptionMap("recipe "+rec.ID, rec.Options); err != nil {
		return err
	}
	for osName, osOpts := range rec.OSOptions {
		if !validTargetOS[osName] {
			return fmt.Errorf("%w: recipe %s has invalid osOptions key %q (expected linux, darwin, or windows)", ErrIndexValidation, rec.ID, osName)
		}
		if err := validateOptionMap("recipe "+rec.ID+" ("+osName+")", osOpts); err != nil {
			return err
		}
	}
	return validateRecipeMaps(rec, pkgSet)
}

func validateRecipeShaderPresets(rec RecipeSpec, byID map[string]PackageManifest) error {
	for pid, presetID := range rec.ShaderPresets {
		pkg, ok := byID[pid]
		if !ok {
			return fmt.Errorf("%w: recipe %s shaderPresets targets unknown package %q", ErrIndexValidation, rec.ID, pid)
		}
		if len(pkg.Shaders) == 0 && len(pkg.ShaderPresets) == 0 {
			return fmt.Errorf("%w: recipe %s shaderPresets targets %s which declares no shaders or shaderPresets", ErrIndexValidation, rec.ID, pid)
		}
		if presetID == "off" {
			continue
		}
		if len(pkg.ShaderPresets) == 0 {
			if presetID != "default" {
				return fmt.Errorf("%w: recipe %s shaderPresets.%s must be 'default' or 'off' for single-chain shader package (got %q)", ErrIndexValidation, rec.ID, pid, presetID)
			}
			continue
		}
		found := false
		for _, pr := range pkg.ShaderPresets {
			if pr.ID == presetID {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%w: recipe %s shaderPresets.%s references unknown preset %q", ErrIndexValidation, rec.ID, pid, presetID)
		}
	}
	return nil
}

func validateRecipeScriptOptsDefaults(rec RecipeSpec, byID map[string]PackageManifest) error {
	for pid, kv := range rec.ScriptOptsDefaults {
		pkg, ok := byID[pid]
		if !ok {
			return fmt.Errorf("%w: recipe %s scriptOptsDefaults targets unknown package %q", ErrIndexValidation, rec.ID, pid)
		}
		if strings.TrimSpace(pkg.ScriptOptsName) == "" {
			return fmt.Errorf("%w: recipe %s scriptOptsDefaults targets %s which has no scriptOptsName", ErrIndexValidation, rec.ID, pid)
		}
		schemaByKey := make(map[string]OptionSchemaField, len(pkg.OptionsSchema))
		for _, f := range pkg.OptionsSchema {
			schemaByKey[f.Key] = f
		}
		for optK := range kv {
			if IsSensitiveScriptOptKeyName(optK) {
				return fmt.Errorf("%w: recipe %s scriptOptsDefaults refuses secret-like key %s.%s", ErrIndexValidation, rec.ID, pid, optK)
			}
			if len(schemaByKey) > 0 {
				field, exists := schemaByKey[optK]
				if !exists {
					return fmt.Errorf("%w: recipe %s scriptOptsDefaults.%s references unknown option %q", ErrIndexValidation, rec.ID, pid, optK)
				}
				if field.Type == "secret" {
					return fmt.Errorf("%w: recipe %s scriptOptsDefaults refuses secret field %s.%s", ErrIndexValidation, rec.ID, pid, optK)
				}
			}
		}
	}
	return nil
}

// ValidateRecipeAgainstPackages validates cross-package constraints of recipe.shaderPresets and recipe.scriptOptsDefaults.
func ValidateRecipeAgainstPackages(rec RecipeSpec, byID map[string]PackageManifest) error {
	if err := validateRecipeShaderPresets(rec, byID); err != nil {
		return err
	}
	return validateRecipeScriptOptsDefaults(rec, byID)
}

// ValidateIndex validates every package manifest and recipe in a decoded RegistryIndex.
func ValidateIndex(idx RegistryIndex) error {
	if idx.FormatVersion != 0 && idx.FormatVersion != 1 {
		return fmt.Errorf("%w: unsupported registry index formatVersion %d (please upgrade mpvhub)", ErrIndexValidation, idx.FormatVersion)
	}
	byID := make(map[string]PackageManifest, len(idx.Packages))
	for _, pkg := range idx.Packages {
		if err := ValidatePackageManifest(pkg); err != nil {
			return err
		}
		byID[pkg.ID] = pkg
	}
	for _, rec := range idx.Recipes {
		if err := ValidateRecipe(rec); err != nil {
			return err
		}
		if err := ValidateRecipeAgainstPackages(rec, byID); err != nil {
			return err
		}
	}
	return nil
}

func findInstalledAdminEntry(ae *AdminEntrySpec, owned []OwnedFile, goos string) *OwnedFile {
	for i := range owned {
		f := &owned[i]
		if ae.Kind == "binary" && (f.Path == ae.Path || (goos == "windows" && f.Path == ae.Path+".exe")) {
			return f
		}
		if ae.Kind == "python" && f.Path == ae.Path {
			return f
		}
	}
	return nil
}

// ValidateInstalledAdminEntry verifies at install time that an optional extension.adminEntry
// matches an actually packaged owned file and aligns with static capability scan results.
func ValidateInstalledAdminEntry(pkgID string, ext *ExtensionSpec, owned []OwnedFile, caps []string, findings []RiskFinding, goos string) error {
	if ext == nil || ext.AdminEntry == nil {
		return nil
	}
	ae := ext.AdminEntry
	matched := findInstalledAdminEntry(ae, owned, goos)
	if matched == nil {
		return fmt.Errorf("%w: %s extension.adminEntry.path %q was not found in installed package files", ErrIndexValidation, pkgID, ae.Path)
	}
	switch ae.Kind {
	case "binary":
		if !matched.Executable {
			return fmt.Errorf("%w: %s extension.adminEntry.path %q is not a scanned compiled executable", ErrIndexValidation, pkgID, matched.Path)
		}
		if !containsStr(caps, "native-binary") {
			return fmt.Errorf("%w: %s extension.adminEntry.kind=binary requires native-binary capability", ErrIndexValidation, pkgID)
		}
		for _, rf := range findings {
			if rf.Rule == "compiled-binary" && path.Clean(strings.ReplaceAll(rf.File, "\\", "/")) == matched.Path {
				return nil
			}
		}
		return fmt.Errorf("%w: %s extension.adminEntry.path %q did not match a compiled-binary scan finding", ErrIndexValidation, pkgID, matched.Path)
	case "python":
		if !strings.HasSuffix(matched.Path, ".py") {
			return fmt.Errorf("%w: %s extension.adminEntry.path %q must end with .py", ErrIndexValidation, pkgID, matched.Path)
		}
		if !containsStr(caps, "subprocess") {
			return fmt.Errorf("%w: %s extension.adminEntry.kind=python requires subprocess capability", ErrIndexValidation, pkgID)
		}
		return nil
	default:
		return fmt.Errorf("%w: %s has invalid extension.adminEntry.kind %q", ErrIndexValidation, pkgID, ae.Kind)
	}
}
