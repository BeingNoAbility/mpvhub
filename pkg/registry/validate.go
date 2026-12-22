package registry

import (
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
)

var (
	ErrIndexValidation = errors.New("registry index validation failed")

	// Frozen system-wide v1 identifier regexes (strictly synced with mpv-pkg.schema.json & runtimehub):
	// - namespace: lowercase alphanumeric + hyphen
	// - slug:      lowercase alphanumeric + hyphen + underscore (NO dots, zero traversal ambiguity)
	reValidNamespace  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	reValidSlug       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	reValidPkgID      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$`)
	reValidRecipeID   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	reValidPatchKey   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	reValidShaderRef  = regexp.MustCompile(`^~~/shaders/[A-Za-z0-9._/-]+$`)
	reValidCustomSlot = regexp.MustCompile(`^slot:[a-z0-9][a-z0-9-]{0,31}\.[a-z0-9][a-z0-9-]{0,31}$`)
	reValidOptKey     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)
	reValidSystemDep  = regexp.MustCompile(`^[a-zA-Z0-9._+-]{1,64}$`)
	reValidSHA256     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

var validArtifactOS = map[string]bool{"any": true, "linux": true, "darwin": true, "windows": true}
var validArtifactArch = map[string]bool{"any": true, "amd64": true, "arm64": true}
var validRiskBadges = map[string]bool{"pure-script": true, "subprocess-network": true, "native-binary": true}

// OfficialReservedSlots is the frozen v1 official virtual slot taxonomy.
// Third-party slots must use namespaced `slot:<ns>.<name>` syntax.
var OfficialReservedSlots = map[string]bool{
	"slot:osc":             true,
	"slot:thumbnailer":     true,
	"slot:subtitle-search": true,
	"slot:danmaku":         true,
	"slot:playlist":        true,
	"slot:media-browser":   true,
	"slot:sponsor-skip":    true,
	"slot:lyrics":          true,
}

var validCategories = map[string]bool{
	"ui":        true,
	"script":    true,
	"shader":    true,
	"font":      true,
	"extension": true,
}

var validShaderStages = map[string]bool{
	"pre-scale":      true,
	"chroma-upscale": true,
	"luma-upscale":   true,
	"post-scale":     true,
	"sharpen":        true,
}

var validL2FieldTypes = map[string]bool{
	"bool":   true,
	"number": true,
	"range":  true,
	"string": true,
	"secret": true,
	"color":  true,
	"select": true,
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// ValidateSlot checks whether a provides slot matches either the frozen official slot taxonomy
// or a third-party namespaced slot (`slot:<ns>.<name>`).
func ValidateSlot(slot string) error {
	if OfficialReservedSlots[slot] || reValidCustomSlot.MatchString(slot) {
		return nil
	}
	return fmt.Errorf("%w: invalid virtual slot %q (must be an official slot:* or namespaced slot:<ns>.<name>)", ErrIndexValidation, slot)
}

// NormalizeArchiveFormat validates and normalizes an artifact archive format strictly against
// the supported allowlist ("tar.gz" / "tgz" -> "tar.gz", "zip" -> "zip", "" -> "tar.gz").
func NormalizeArchiveFormat(raw string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(raw))
	switch f {
	case "", "tar.gz", "tgz":
		return "tar.gz", nil
	case "zip":
		return "zip", nil
	default:
		return "", fmt.Errorf("%w: disallowed artifact archive format %q", ErrIndexValidation, raw)
	}
}

func validateSafeRelFragment(scope, field, p string) error {
	if p == "" {
		return nil
	}
	if hasControlChar(p) || strings.Contains(p, "\\") || strings.HasPrefix(p, "/") {
		return fmt.Errorf("%w: %s has unsafe %s %q", ErrIndexValidation, scope, field, p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return fmt.Errorf("%w: %s %s contains path traversal %q", ErrIndexValidation, scope, field, p)
		}
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return fmt.Errorf("%w: %s has invalid %s %q", ErrIndexValidation, scope, field, p)
	}
	return nil
}

// IsDisallowedPatchKey rejects mpv options that can execute scripts/commands (including yt-dlp --exec),
// include arbitrary files, hijack IPC/input/network TLS configs, attach raw shader paths, or redirect
// core config/state/output files outside the package ledger.
func IsDisallowedPatchKey(rawKey string) bool {
	k := strings.ToLower(strings.TrimSpace(rawKey))
	if k == "" {
		return true
	}
	k = strings.TrimPrefix(k, "--")
	k = strings.TrimPrefix(k, "no-")
	if k == "" {
		return true
	}
	if k == "script" || k == "scripts" || strings.HasPrefix(k, "script-") || strings.HasPrefix(k, "scripts-") {
		return true
	}
	if strings.HasPrefix(k, "input-ipc-") || strings.HasPrefix(k, "glsl-shader") || strings.HasPrefix(k, "tls-") {
		return true
	}
	if k == "ytdl-raw-options" || strings.HasPrefix(k, "ytdl-raw-options-") || k == "ytdl-path" {
		return true
	}
	for _, listBase := range []string{"external-file", "external-files", "audio-file", "audio-files", "sub-file", "sub-files"} {
		if k == listBase || strings.HasPrefix(k, listBase+"-") && k != "audio-file-auto" {
			return true
		}
	}
	switch k {
	case "config", "load-scripts", "include", "profile-cond",
		"input-conf", "input-commands", "input-file",
		"config-dir", "log-file", "watch-later-dir", "watch-later-directory",
		"dump-stats", "stream-dump", "stream-record", "ao-pcm-file",
		"vo-image-outdir", "demuxer-cache-dir", "cache-dir", "gpu-shader-cache-dir", "icc-cache-dir",
		"demuxer-lavf-o", "http-proxy", "http-header-fields",
		"screenshot-dir", "screenshot-directory", "cookies-file", "load-unsafe-playlists",
		"o", "of", "ovc", "oac", "ofopts":
		return true
	}
	return false
}

var mpvCommandPrefixes = map[string]bool{
	"no-osd":            true,
	"osd-bar":           true,
	"osd-msg":           true,
	"osd-msg-bar":       true,
	"osd-auto":          true,
	"raw":               true,
	"expand-properties": true,
	"repeatable":        true,
	"async":             true,
	"sync":              true,
	"scalable":          true,
	"nonscalable":       true,
}

func validateInputBindingCommand(scope, cmd string) error {
	for _, sub := range strings.Split(cmd, ";") {
		tokens := strings.Fields(strings.TrimSpace(sub))
		if len(tokens) == 0 {
			continue
		}
		i := 0
		for i < len(tokens) && mpvCommandPrefixes[strings.ToLower(tokens[i])] {
			i++
		}
		if i >= len(tokens) {
			continue
		}
		verb := strings.ToLower(tokens[i])
		switch verb {
		case "run", "subprocess", "load-script", "load-config-file":
			return fmt.Errorf("%w: %s input binding uses disallowed command %q", ErrIndexValidation, scope, verb)
		case "set", "change-list", "cycle", "cycle-values", "add", "multiply":
			if i+1 < len(tokens) {
				prop := strings.Trim(tokens[i+1], `"'`)
				prop = strings.TrimPrefix(prop, "options/")
				prop = strings.TrimPrefix(prop, "file-local-options/")
				if IsDisallowedPatchKey(prop) {
					return fmt.Errorf("%w: %s input binding mutates disallowed option %q via %s", ErrIndexValidation, scope, prop, verb)
				}
			}
		}
	}
	return nil
}

func validateOptionMap(scope string, opts map[string]string) error {
	for k, v := range opts {
		if hasControlChar(k) || !reValidPatchKey.MatchString(k) {
			return fmt.Errorf("%w: %s has invalid mpv option key %q", ErrIndexValidation, scope, k)
		}
		if IsDisallowedPatchKey(k) {
			return fmt.Errorf("%w: %s uses disallowed execution/config mpv option %q", ErrIndexValidation, scope, k)
		}
		if hasControlChar(v) {
			return fmt.Errorf("%w: %s option %q value contains disallowed control characters", ErrIndexValidation, scope, k)
		}
	}
	return nil
}

// ValidatePackageManifest validates a package manifest 100% consistently with mpv-pkg.schema.json,
// enforcing ID/namespace/slug identity, SemVer 2.0.0, category, slot taxonomy, dependency syntax,
// extension metadata, shader pipeline stages, L2 optionsSchema, artifacts, and injection defenses.
func ValidatePackageManifest(pkg PackageManifest) error {
	if pkg.SchemaVersion != 0 && pkg.SchemaVersion != 1 {
		return fmt.Errorf("%w: unsupported manifest schemaVersion %d", ErrIndexValidation, pkg.SchemaVersion)
	}
	if !reValidPkgID.MatchString(pkg.ID) || hasControlChar(pkg.ID) {
		return fmt.Errorf("%w: invalid package id %q", ErrIndexValidation, pkg.ID)
	}
	scope := "package " + pkg.ID
	if pkg.Namespace != "" || pkg.Slug != "" {
		if !reValidNamespace.MatchString(pkg.Namespace) || !reValidSlug.MatchString(pkg.Slug) {
			return fmt.Errorf("%w: %s has invalid namespace=%q or slug=%q", ErrIndexValidation, scope, pkg.Namespace, pkg.Slug)
		}
		if pkg.ID != pkg.Namespace+"/"+pkg.Slug {
			return fmt.Errorf("%w: %s id mismatches namespace/slug (%s/%s)", ErrIndexValidation, scope, pkg.Namespace, pkg.Slug)
		}
	}
	if pkg.Category != "" && !validCategories[pkg.Category] {
		return fmt.Errorf("%w: %s has invalid category %q", ErrIndexValidation, scope, pkg.Category)
	}
	if strings.TrimSpace(pkg.Version) == "" {
		return fmt.Errorf("%w: %s missing required SemVer version", ErrIndexValidation, scope)
	}
	if _, err := ParseSemVer(pkg.Version); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrIndexValidation, scope, err)
	}
	if pkg.Homepage != "" && !strings.HasPrefix(pkg.Homepage, "https://") {
		return fmt.Errorf("%w: %s homepage %q must start with https://", ErrIndexValidation, scope, pkg.Homepage)
	}
	for _, badge := range pkg.RiskBadges {
		if !validRiskBadges[badge] {
			return fmt.Errorf("%w: %s has invalid riskBadge %q", ErrIndexValidation, scope, badge)
		}
	}
	if pkg.MinMpvVersion != "" {
		if _, err := ParseSemVer(pkg.MinMpvVersion); err != nil {
			return fmt.Errorf("%w: %s invalid minMpvVersion: %v", ErrIndexValidation, scope, err)
		}
	}
	if pkg.MinMpvhubVersion != "" {
		if _, err := ParseSemVer(pkg.MinMpvhubVersion); err != nil {
			return fmt.Errorf("%w: %s invalid minMpvhubVersion: %v", ErrIndexValidation, scope, err)
		}
	}
	for _, slot := range pkg.Provides {
		if err := ValidateSlot(slot); err != nil {
			return fmt.Errorf("%s: %w", scope, err)
		}
	}
	for _, dep := range pkg.Requires {
		if _, _, err := ParseDepSpec(dep); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrIndexValidation, scope, err)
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
	if pkg.Extension != nil {
		if pkg.Extension.Protocol != "ext-v1" {
			return fmt.Errorf("%w: %s has unsupported extension.protocol %q (expected ext-v1)", ErrIndexValidation, scope, pkg.Extension.Protocol)
		}
		if pkg.Extension.ConfigFile != "" {
			if err := validateSafeRelFragment(scope, "extension.configFile", pkg.Extension.ConfigFile); err != nil {
				return err
			}
			if !strings.HasPrefix(pkg.Extension.ConfigFile, "script-opts/") {
				return fmt.Errorf("%w: %s extension.configFile %q must be inside script-opts/", ErrIndexValidation, scope, pkg.Extension.ConfigFile)
			}
		}
		if pkg.Extension.ConfigMode != "" && pkg.Extension.ConfigMode != "0600" && pkg.Extension.ConfigMode != "0644" {
			return fmt.Errorf("%w: %s has invalid extension.configMode %q", ErrIndexValidation, scope, pkg.Extension.ConfigMode)
		}
	}
	allowLoopback := os.Getenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK") == "1"
	for _, art := range pkg.Artifacts {
		if art.OS != "" && !validArtifactOS[art.OS] {
			return fmt.Errorf("%w: %s has invalid artifact os %q", ErrIndexValidation, scope, art.OS)
		}
		if art.Arch != "" && !validArtifactArch[art.Arch] {
			return fmt.Errorf("%w: %s has invalid artifact arch %q", ErrIndexValidation, scope, art.Arch)
		}
		if art.URL != "" {
			if !strings.HasPrefix(art.URL, "https://") && !(allowLoopback && (strings.HasPrefix(art.URL, "http://127.0.0.1:") || strings.HasPrefix(art.URL, "http://[::1]:"))) {
				return fmt.Errorf("%w: %s artifact url %q must start with https://", ErrIndexValidation, scope, art.URL)
			}
		}
		if art.SHA256 != "" && !reValidSHA256.MatchString(strings.ToLower(art.SHA256)) {
			return fmt.Errorf("%w: %s artifact sha256 %q must be 64 hex chars", ErrIndexValidation, scope, art.SHA256)
		}
		if _, err := NormalizeArchiveFormat(art.Format); err != nil {
			return fmt.Errorf("%s: %w", scope, err)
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
	}
	if err := validateOptionMap(scope, pkg.MpvConfPatches); err != nil {
		return err
	}
	for _, sh := range pkg.Shaders {
		if hasControlChar(sh.Path) || !reValidShaderRef.MatchString(sh.Path) || strings.Contains(sh.Path, "..") || strings.Contains(sh.Path, "//") {
			return fmt.Errorf("%w: %s has invalid shader path %q", ErrIndexValidation, scope, sh.Path)
		}
		if !validShaderStages[sh.Stage] {
			return fmt.Errorf("%w: %s shader %q has invalid stage %q", ErrIndexValidation, scope, sh.Path, sh.Stage)
		}
	}
	for _, b := range pkg.InputBindings {
		if hasControlChar(b.Key) || hasControlChar(b.Command) || hasControlChar(b.Comment) {
			return fmt.Errorf("%w: %s input binding contains control characters", ErrIndexValidation, scope)
		}
		k := strings.TrimSpace(b.Key)
		cmd := strings.TrimSpace(b.Command)
		if k == "" || cmd == "" || strings.ContainsAny(k, " \t") {
			return fmt.Errorf("%w: %s has invalid input binding key=%q", ErrIndexValidation, scope, b.Key)
		}
		if err := validateInputBindingCommand(scope, cmd); err != nil {
			return err
		}
	}
	for _, f := range pkg.OptionsSchema {
		if !reValidOptKey.MatchString(f.Key) || hasControlChar(f.Key) {
			return fmt.Errorf("%w: %s has invalid optionsSchema key %q", ErrIndexValidation, scope, f.Key)
		}
		if strings.TrimSpace(f.Label) == "" {
			return fmt.Errorf("%w: %s option %q missing required label", ErrIndexValidation, scope, f.Key)
		}
		if !validL2FieldTypes[f.Type] {
			return fmt.Errorf("%w: %s option %q has invalid type %q", ErrIndexValidation, scope, f.Key, f.Type)
		}
		if hasControlChar(f.Label) || hasControlChar(f.Description) || hasControlChar(f.Default) {
			return fmt.Errorf("%w: %s option %q contains disallowed control characters", ErrIndexValidation, scope, f.Key)
		}
	}
	return nil
}

// ValidateManifestStrict enforces full authoring-time required fields (for regtool lint & CI checks).
func ValidateManifestStrict(pkg PackageManifest, allowEmptyArtifacts bool) error {
	if pkg.SchemaVersion != 1 {
		return fmt.Errorf("%w: schemaVersion must be 1", ErrIndexValidation)
	}
	if pkg.Namespace == "" || pkg.Slug == "" || pkg.Name == "" || pkg.Summary == "" || pkg.Category == "" || pkg.Version == "" {
		return fmt.Errorf("%w: package %q missing required fields (namespace/slug/name/summary/category/version)", ErrIndexValidation, pkg.ID)
	}
	if !allowEmptyArtifacts {
		if len(pkg.Artifacts) == 0 {
			return fmt.Errorf("%w: package %q must declare at least one artifact", ErrIndexValidation, pkg.ID)
		}
		for i, art := range pkg.Artifacts {
			if art.OS == "" || art.Arch == "" || art.URL == "" || art.SHA256 == "" || art.Format == "" {
				return fmt.Errorf("%w: package %q artifact[%d] missing required os/arch/url/sha256/format", ErrIndexValidation, pkg.ID, i)
			}
		}
	}
	return ValidatePackageManifest(pkg)
}

// ValidateRecipe validates a recipe's ID, package references, and options/osOptions maps.
func ValidateRecipe(rec RecipeSpec) error {
	if rec.SchemaVersion != 0 && rec.SchemaVersion != 1 {
		return fmt.Errorf("%w: unsupported recipe schemaVersion %d", ErrIndexValidation, rec.SchemaVersion)
	}
	if !reValidRecipeID.MatchString(rec.ID) || hasControlChar(rec.ID) {
		return fmt.Errorf("%w: invalid recipe id %q", ErrIndexValidation, rec.ID)
	}
	for _, pkgID := range rec.Packages {
		if !reValidPkgID.MatchString(pkgID) {
			return fmt.Errorf("%w: recipe %s references invalid package id %q", ErrIndexValidation, rec.ID, pkgID)
		}
	}
	if err := validateOptionMap("recipe "+rec.ID, rec.Options); err != nil {
		return err
	}
	for osName, osOpts := range rec.OSOptions {
		if hasControlChar(osName) || strings.TrimSpace(osName) == "" {
			return fmt.Errorf("%w: recipe %s has invalid osOptions key %q", ErrIndexValidation, rec.ID, osName)
		}
		if err := validateOptionMap("recipe "+rec.ID+" ("+osName+")", osOpts); err != nil {
			return err
		}
	}
	return nil
}

// ValidateIndex validates every package manifest and recipe in a decoded RegistryIndex.
func ValidateIndex(idx RegistryIndex) error {
	for _, pkg := range idx.Packages {
		if err := ValidatePackageManifest(pkg); err != nil {
			return err
		}
	}
	for _, rec := range idx.Recipes {
		if err := ValidateRecipe(rec); err != nil {
			return err
		}
	}
	return nil
}
