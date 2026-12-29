package registry

import (
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

var (
	ErrIndexValidation = errors.New("registry index validation failed")

	// Frozen system-wide v1 identifier regexes (strictly synced with mpv-pkg.schema.json & runtimehub):
	reValidNamespace  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	reValidSlug       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	reValidPkgID      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$`)
	reValidRecipeID   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	reValidPatchKey   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	reValidShaderRef  = regexp.MustCompile(`^~~/shaders/[A-Za-z0-9._/-]+$`)
	reValidCustomSlot = regexp.MustCompile(`^slot:[a-z0-9][a-z0-9-]{0,31}\.[a-z0-9][a-z0-9-]{0,31}$`)
	reValidOptKey     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)
	reValidGroupID    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	reValidSystemDep  = regexp.MustCompile(`^[a-zA-Z0-9._+-]{1,64}$`)
	reValidSHA256     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reValidCommitSHA  = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

var validArtifactOS = map[string]bool{"any": true, "linux": true, "darwin": true, "windows": true}
var validTargetOS = map[string]bool{"linux": true, "darwin": true, "windows": true}
var validArtifactArch = map[string]bool{"any": true, "amd64": true, "arm64": true}
var validProvenanceBuiltBy = map[string]bool{"github-actions": true, "upstream-release": true, "local": true}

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

// Unified L2/L3 FieldSpec types (100% shared across mpv-pkg optionsSchema and ext-v1 Admin fields).
var validFieldTypes = map[string]bool{
	"bool":       true,
	"number":     true,
	"range":      true,
	"string":     true,
	"secret":     true,
	"color":      true,
	"select":     true,
	"tags":       true,
	"keybinding": true,
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// ValidateSlot checks whether a provides/requires slot matches either the official slot taxonomy
// or a third-party namespaced slot (`slot:<ns>.<name>`).
func ValidateSlot(slot string) error {
	if OfficialReservedSlots[slot] || reValidCustomSlot.MatchString(slot) {
		return nil
	}
	return fmt.Errorf("%w: invalid virtual slot %q (must be an official slot:* or namespaced slot:<ns>.<name>)", ErrIndexValidation, slot)
}

// NormalizeArchiveFormat validates and normalizes an artifact archive format strictly against
// the supported allowlist ("tar.gz" / "tgz" -> "tar.gz", "zip" -> "zip").
func NormalizeArchiveFormat(raw string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(raw))
	switch f {
	case "tar.gz", "tgz":
		return "tar.gz", nil
	case "zip":
		return "zip", nil
	default:
		return "", fmt.Errorf("%w: disallowed or empty artifact archive format %q (expected tar.gz, tgz, or zip)", ErrIndexValidation, raw)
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

var mpvListOptionSuffixes = []string{
	"-set",
	"-append",
	"-add",
	"-pre",
	"-clr",
	"-del",
	"-remove",
	"-toggle",
}

func stripMpvListOptionSuffix(k string) string {
	for _, suf := range mpvListOptionSuffixes {
		if strings.HasSuffix(k, suf) {
			return strings.TrimSuffix(k, suf)
		}
	}
	return k
}

func isDisallowedPatchBaseKey(k string) bool {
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
	for _, pref := range []string{"stream-lavf-o", "demuxer-lavf-o", "ovcopts", "oacopts", "ofopts"} {
		if k == pref || strings.HasPrefix(k, pref+"-") {
			return true
		}
	}
	for _, listBase := range []string{"external-file", "external-files", "audio-file", "audio-files", "sub-file", "sub-files"} {
		if k == listBase || (strings.HasPrefix(k, listBase+"-") && k != "audio-file-auto") {
			return true
		}
	}
	switch k {
	case "config", "load-scripts", "include", "profile-cond",
		"input-conf", "input-commands", "input-file",
		"config-dir", "log-file", "watch-later-dir", "watch-later-directory",
		"dump-stats", "stream-dump", "stream-record", "record-file", "ao-pcm-file",
		"vo-image-outdir", "demuxer-cache-dir", "cache-dir", "gpu-shader-cache-dir", "icc-cache-dir",
		"demuxer-lavf-o", "stream-lavf-o", "http-proxy", "http-header-fields",
		"screenshot-dir", "screenshot-directory", "cookies-file", "load-unsafe-playlists",
		"o", "of", "ovc", "oac", "ofopts", "ovcopts", "oacopts":
		return true
	}
	return false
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
	k = strings.ReplaceAll(k, "_", "-")
	k = strings.TrimPrefix(k, "no-")
	if k == "" {
		return true
	}
	if isDisallowedPatchBaseKey(k) {
		return true
	}
	if base := stripMpvListOptionSuffix(k); base != k && isDisallowedPatchBaseKey(base) {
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

func validateHoldBindingCommand(scope, key, cmd string) error {
	if strings.Contains(cmd, ";") {
		return fmt.Errorf("%w: %s hold input binding %q cannot chain multiple commands", ErrIndexValidation, scope, key)
	}
	tokens := strings.Fields(strings.TrimSpace(cmd))
	i := 0
	for i < len(tokens) && mpvCommandPrefixes[strings.ToLower(tokens[i])] {
		i++
	}
	if i+1 >= len(tokens) || strings.ToLower(tokens[i]) != "script-binding" || !strings.Contains(tokens[i+1], "/") {
		return fmt.Errorf("%w: %s hold input binding %q must use 'script-binding <script>/<name>' (got %q)", ErrIndexValidation, scope, key, cmd)
	}
	return nil
}

// IsSensitiveScriptOptKeyName detects obvious credential/secret key names for defense-in-depth.
func IsSensitiveScriptOptKeyName(key string) bool {
	low := strings.ToLower(strings.TrimSpace(key))
	for _, hint := range []string{"secret", "token", "password", "passwd", "apikey", "api_key", "cookie", "auth_key", "private_key"} {
		if strings.Contains(low, hint) {
			return true
		}
	}
	return false
}

func hasVapourSynthFilter(args string) bool {
	return strings.Contains(strings.ToLower(args), "vapoursynth")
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
		verb := strings.ReplaceAll(strings.ToLower(strings.Trim(tokens[i], `"'`)), "_", "-")
		switch verb {
		case "run", "subprocess", "load-script", "load-config-file", "load-input-conf",
			"keybind", "define-section", "dump-cache", "ab-loop-dump-cache", "screenshot-to-file":
			return fmt.Errorf("%w: %s input binding uses disallowed command %q", ErrIndexValidation, scope, verb)
		case "vf", "vf-append", "vf-add", "vf-pre", "vf-set", "vf-toggle":
			if hasVapourSynthFilter(strings.Join(tokens[i+1:], " ")) {
				return fmt.Errorf("%w: %s input binding uses disallowed vapoursynth filter via %s", ErrIndexValidation, scope, verb)
			}
		case "set", "change-list", "cycle", "cycle-values", "add", "multiply":
			propIdx := i + 1
			if verb == "cycle-values" {
				for propIdx < len(tokens) && strings.HasPrefix(strings.Trim(tokens[propIdx], `"'`), "!") {
					propIdx++
				}
			}
			if propIdx < len(tokens) {
				prop := strings.Trim(tokens[propIdx], `"'`)
				prop = strings.ReplaceAll(strings.ToLower(prop), "_", "-")
				prop = strings.TrimPrefix(prop, "options/")
				prop = strings.TrimPrefix(prop, "file-local-options/")
				if IsDisallowedPatchKey(prop) {
					return fmt.Errorf("%w: %s input binding mutates disallowed option %q via %s", ErrIndexValidation, scope, prop, verb)
				}
				propBase := stripMpvListOptionSuffix(strings.TrimPrefix(strings.TrimPrefix(prop, "--"), "no-"))
				if (prop == "vf" || propBase == "vf") && hasVapourSynthFilter(strings.Join(tokens[propIdx+1:], " ")) {
					return fmt.Errorf("%w: %s input binding sets disallowed vapoursynth filter via %s", ErrIndexValidation, scope, verb)
				}
			}
		}
	}
	return nil
}

func validateInputBinding(scope string, b mpvconf.InputBinding, allowDisabled bool) error {
	if hasControlChar(b.Key) || hasControlChar(b.Command) || hasControlChar(b.Comment) {
		return fmt.Errorf("%w: %s input binding contains control characters", ErrIndexValidation, scope)
	}
	k := strings.TrimSpace(b.Key)
	cmd := strings.TrimSpace(b.Command)
	if cmd == "" {
		return fmt.Errorf("%w: %s input binding missing required command", ErrIndexValidation, scope)
	}
	if b.Disabled {
		if !allowDisabled {
			return fmt.Errorf("%w: %s top-level input binding cannot set disabled=true (only allowed in osOverrides)", ErrIndexValidation, scope)
		}
		if k != "" && !mpvconf.IsValidManagedKey(k) {
			return fmt.Errorf("%w: %s has invalid input binding key=%q", ErrIndexValidation, scope, b.Key)
		}
		return validateInputBindingCommand(scope, cmd)
	}
	if !mpvconf.IsValidManagedKey(k) {
		return fmt.Errorf("%w: %s has invalid input binding key=%q", ErrIndexValidation, scope, b.Key)
	}
	if err := validateInputBindingCommand(scope, cmd); err != nil {
		return err
	}
	switch b.Mode {
	case "", "press":
	case "hold":
		if err := validateHoldBindingCommand(scope, k, cmd); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: %s input binding %q has invalid mode %q (expected press or hold)", ErrIndexValidation, scope, k, b.Mode)
	}
	for lang, loc := range b.L10n {
		if hasControlChar(lang) || hasControlChar(loc.Comment) || strings.TrimSpace(loc.Comment) == "" {
			return fmt.Errorf("%w: %s input binding %q has invalid l10n[%q]", ErrIndexValidation, scope, k, lang)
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
		kNorm := stripMpvListOptionSuffix(strings.TrimPrefix(strings.TrimPrefix(strings.ReplaceAll(strings.ToLower(k), "_", "-"), "--"), "no-"))
		if kNorm == "vf" && hasVapourSynthFilter(v) {
			return fmt.Errorf("%w: %s option %q sets disallowed vapoursynth video filter", ErrIndexValidation, scope, k)
		}
	}
	return nil
}

func validateShaderWhen(scope string, w *mpvconf.ShaderWhen) error {
	if w == nil {
		return nil
	}
	if w.MinHeight == 0 && w.MaxHeight == 0 {
		return fmt.Errorf("%w: %s shader when must specify at least one of minHeight or maxHeight", ErrIndexValidation, scope)
	}
	if w.MinHeight < 0 || w.MaxHeight < 0 {
		return fmt.Errorf("%w: %s shader when bounds must be positive integers", ErrIndexValidation, scope)
	}
	if w.MinHeight > 0 && w.MaxHeight > 0 && w.MinHeight > w.MaxHeight {
		return fmt.Errorf("%w: %s shader when minHeight (%d) must be <= maxHeight (%d)", ErrIndexValidation, scope, w.MinHeight, w.MaxHeight)
	}
	return nil
}

func validateShaderEntry(scope string, sh mpvconf.ShaderEntry) error {
	if hasControlChar(sh.Path) || !reValidShaderRef.MatchString(sh.Path) || strings.Contains(sh.Path, "..") || strings.Contains(sh.Path, "//") {
		return fmt.Errorf("%w: %s has invalid shader path %q", ErrIndexValidation, scope, sh.Path)
	}
	if !validShaderStages[sh.Stage] {
		return fmt.Errorf("%w: %s shader %q has invalid stage %q", ErrIndexValidation, scope, sh.Path, sh.Stage)
	}
	return validateShaderWhen(scope+" shader "+sh.Path, sh.When)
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
		return fmt.Errorf("%w: %s: %v", ErrIndexValidation, scope, err)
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
		if !strings.HasPrefix(pkg.Provenance.SourceRepo, "https://") {
			return fmt.Errorf("%w: %s provenance.sourceRepo must start with https://", ErrIndexValidation, scope)
		}
		if !reValidCommitSHA.MatchString(pkg.Provenance.SourceCommit) {
			return fmt.Errorf("%w: %s provenance.sourceCommit must be a 40-char lowercase hex SHA", ErrIndexValidation, scope)
		}
		if !validProvenanceBuiltBy[pkg.Provenance.BuiltBy] {
			return fmt.Errorf("%w: %s provenance.builtBy %q is invalid", ErrIndexValidation, scope, pkg.Provenance.BuiltBy)
		}
		if pkg.Provenance.AttestationURL != "" && !strings.HasPrefix(pkg.Provenance.AttestationURL, "https://") {
			return fmt.Errorf("%w: %s provenance.attestationUrl must start with https://", ErrIndexValidation, scope)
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
		if _, err := ParseDepConstraint(dep, true); err != nil {
			return fmt.Errorf("%w: %s requires: %v", ErrIndexValidation, scope, err)
		}
	}
	for _, conf := range pkg.Conflicts {
		if _, err := ParseDepConstraint(conf, false); err != nil {
			return fmt.Errorf("%w: %s conflicts: %v", ErrIndexValidation, scope, err)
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
		if pkg.Extension.AdminEntry != nil {
			ae := pkg.Extension.AdminEntry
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
			lowPath := strings.ToLower(ae.Path)
			if ae.Kind == "python" {
				if !strings.HasSuffix(ae.Path, ".py") {
					return fmt.Errorf("%w: %s extension.adminEntry.path %q must end with .py for kind=python", ErrIndexValidation, scope, ae.Path)
				}
			} else {
				for _, badExt := range []string{".sh", ".bat", ".cmd", ".ps1", ".vbs", ".js", ".mjs", ".lua", ".py", ".exe"} {
					if strings.HasSuffix(lowPath, badExt) {
						return fmt.Errorf("%w: %s extension.adminEntry.path %q must be an extensionless portable binary path (got %s)", ErrIndexValidation, scope, ae.Path, badExt)
					}
				}
			}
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
	}
	if err := validateOptionMap(scope, pkg.MpvConfPatches); err != nil {
		return err
	}
	if len(pkg.Shaders) > 0 && len(pkg.ShaderPresets) > 0 {
		return fmt.Errorf("%w: %s cannot declare both shaders and shaderPresets (strictly mutually exclusive)", ErrIndexValidation, scope)
	}
	for _, sh := range pkg.Shaders {
		if err := validateShaderEntry(scope, sh); err != nil {
			return err
		}
	}
	if len(pkg.ShaderPresets) > 0 {
		seenPreset := make(map[string]bool, len(pkg.ShaderPresets))
		defaultCount := 0
		for _, pr := range pkg.ShaderPresets {
			if pr.ID == "off" || !reValidPresetID.MatchString(pr.ID) {
				return fmt.Errorf("%w: %s has invalid shaderPreset id %q (reserved 'off' or invalid syntax)", ErrIndexValidation, scope, pr.ID)
			}
			if seenPreset[pr.ID] {
				return fmt.Errorf("%w: %s has duplicate shaderPreset id %q", ErrIndexValidation, scope, pr.ID)
			}
			seenPreset[pr.ID] = true
			if strings.TrimSpace(pr.Label) == "" || hasControlChar(pr.Label) {
				return fmt.Errorf("%w: %s shaderPreset %q has invalid label", ErrIndexValidation, scope, pr.ID)
			}
			for lang, loc := range pr.L10n {
				if hasControlChar(lang) || hasControlChar(loc.Label) || strings.TrimSpace(loc.Label) == "" {
					return fmt.Errorf("%w: %s shaderPreset %q has invalid l10n[%q]", ErrIndexValidation, scope, pr.ID, lang)
				}
			}
			if pr.Default {
				defaultCount++
			}
			if err := validateShaderWhen(scope+" preset "+pr.ID, pr.When); err != nil {
				return err
			}
			if len(pr.Shaders) == 0 {
				return fmt.Errorf("%w: %s shaderPreset %q must include at least one shader", ErrIndexValidation, scope, pr.ID)
			}
			for _, sh := range pr.Shaders {
				if err := validateShaderEntry(scope+" preset "+pr.ID, sh); err != nil {
					return err
				}
				if _, ok := IntersectShaderWhen(pr.When, sh.When); !ok {
					return fmt.Errorf("%w: %s shaderPreset %q shader %q has empty height range intersection", ErrIndexValidation, scope, pr.ID, sh.Path)
				}
			}
		}
		if defaultCount != 1 {
			return fmt.Errorf("%w: %s shaderPresets must mark exactly one preset with default: true (got %d)", ErrIndexValidation, scope, defaultCount)
		}
	}
	for _, b := range pkg.InputBindings {
		if err := validateInputBinding(scope, b, false); err != nil {
			return err
		}
	}
	for osName, ov := range pkg.OSOverrides {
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
	groupIDs := make(map[string]bool, len(pkg.OptionGroups))
	for _, grp := range pkg.OptionGroups {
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
	for _, f := range pkg.OptionsSchema {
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
	}
	return nil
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

// ValidateRecipeAgainstPackages validates cross-package constraints of recipe.shaderPresets and recipe.scriptOptsDefaults.
func ValidateRecipeAgainstPackages(rec RecipeSpec, byID map[string]PackageManifest) error {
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
		if len(pkg.ShaderPresets) > 0 {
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
		} else if presetID != "default" {
			return fmt.Errorf("%w: recipe %s shaderPresets.%s must be 'default' or 'off' for single-chain shader package (got %q)", ErrIndexValidation, rec.ID, pid, presetID)
		}
	}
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

// ValidateInstalledAdminEntry verifies at install time that an optional extension.adminEntry
// matches an actually packaged owned file and aligns with static capability scan results.
func ValidateInstalledAdminEntry(pkgID string, ext *ExtensionSpec, owned []OwnedFile, caps []string, findings []RiskFinding, goos string) error {
	if ext == nil || ext.AdminEntry == nil {
		return nil
	}
	ae := ext.AdminEntry
	hasCap := func(want string) bool {
		for _, c := range caps {
			if c == want {
				return true
			}
		}
		return false
	}
	var matched *OwnedFile
	for i := range owned {
		f := &owned[i]
		if ae.Kind == "binary" {
			if f.Path == ae.Path || (goos == "windows" && f.Path == ae.Path+".exe") {
				matched = f
				break
			}
		} else if ae.Kind == "python" {
			if f.Path == ae.Path {
				matched = f
				break
			}
		}
	}
	if matched == nil {
		return fmt.Errorf("%w: %s extension.adminEntry.path %q was not found in installed package files", ErrIndexValidation, pkgID, ae.Path)
	}
	switch ae.Kind {
	case "binary":
		if !matched.Executable {
			return fmt.Errorf("%w: %s extension.adminEntry.path %q is not a scanned compiled executable", ErrIndexValidation, pkgID, matched.Path)
		}
		if !hasCap("native-binary") {
			return fmt.Errorf("%w: %s extension.adminEntry.kind=binary requires native-binary capability", ErrIndexValidation, pkgID)
		}
		hasCompiledFinding := false
		for _, rf := range findings {
			if rf.Rule == "compiled-binary" && path.Clean(strings.ReplaceAll(rf.File, "\\", "/")) == matched.Path {
				hasCompiledFinding = true
				break
			}
		}
		if !hasCompiledFinding {
			return fmt.Errorf("%w: %s extension.adminEntry.path %q did not match a compiled-binary scan finding", ErrIndexValidation, pkgID, matched.Path)
		}
	case "python":
		if !strings.HasSuffix(matched.Path, ".py") {
			return fmt.Errorf("%w: %s extension.adminEntry.path %q must end with .py", ErrIndexValidation, pkgID, matched.Path)
		}
		if !hasCap("subprocess") {
			return fmt.Errorf("%w: %s extension.adminEntry.kind=python requires subprocess capability", ErrIndexValidation, pkgID)
		}
	default:
		return fmt.Errorf("%w: %s has invalid extension.adminEntry.kind %q", ErrIndexValidation, pkgID, ae.Kind)
	}
	return nil
}
