package registry

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

var (
	ErrIndexValidation = errors.New("registry index validation failed")

	// Frozen system-wide v1 identifier regexes (strictly synced with mpv-pkg.schema.json & runtimehub;
	// namespace: ^[a-z0-9][a-z0-9-]{0,31}$, slug: ^[a-z0-9][a-z0-9_-]{0,63}$):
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

func validateInputBindingMutation(scope, verb string, tokens []string, propStart int) error {
	propIdx := propStart
	if verb == "cycle-values" {
		for propIdx < len(tokens) && strings.HasPrefix(strings.Trim(tokens[propIdx], `"'`), "!") {
			propIdx++
		}
	}
	if propIdx >= len(tokens) {
		return nil
	}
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
	return nil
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
			if err := validateInputBindingMutation(scope, verb, tokens, i+1); err != nil {
				return err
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

func validateShaderPreset(scope string, pr mpvconf.ShaderPreset, seenPreset map[string]bool) error {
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
	return nil
}
