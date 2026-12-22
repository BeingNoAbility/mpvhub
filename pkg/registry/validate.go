package registry

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

var (
	ErrIndexValidation = errors.New("registry index validation failed")

	reValidPkgID     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*/[a-z0-9][a-z0-9._-]*$`)
	reValidRecipeID  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	reValidPatchKey  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	reValidShaderRef = regexp.MustCompile(`^~~/shaders/[A-Za-z0-9._/-]+$`)
)

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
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
// include arbitrary files, hijack IPC/input configs, or redirect core config/state/output files outside
// the package ledger.
func IsDisallowedPatchKey(rawKey string) bool {
	k := strings.ToLower(strings.TrimSpace(rawKey))
	if k == "" {
		return true
	}
	if k == "script" || k == "scripts" || strings.HasPrefix(k, "script-") || strings.HasPrefix(k, "scripts-") {
		return true
	}
	if strings.HasPrefix(k, "input-ipc-") {
		return true
	}
	if k == "ytdl-raw-options" || strings.HasPrefix(k, "ytdl-raw-options-") {
		return true
	}
	switch k {
	case "load-scripts", "include", "input-conf", "input-commands", "input-file",
		"config-dir", "log-file", "watch-later-dir", "watch-later-directory",
		"dump-stats", "stream-dump", "stream-record", "ao-pcm-file",
		"screenshot-dir", "screenshot-directory", "cookies-file", "load-unsafe-playlists":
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

// ValidatePackageManifest validates a package manifest's ID, artifacts, mpvConfPatches, shaderFiles,
// inputBindings, and scriptOptsName so untrusted/3rd-party indexes cannot inject arbitrary
// mpv config lines, escape staging via artifact.format, or bypass static scanning and single-owner tracking.
func ValidatePackageManifest(pkg PackageManifest) error {
	if !reValidPkgID.MatchString(pkg.ID) || strings.Contains(pkg.ID, "..") || hasControlChar(pkg.ID) {
		return fmt.Errorf("%w: invalid package id %q", ErrIndexValidation, pkg.ID)
	}
	scope := "package " + pkg.ID
	if pkg.ScriptOptsName != "" {
		if !reSafeScriptOptName.MatchString(pkg.ScriptOptsName) || strings.Contains(pkg.ScriptOptsName, "..") {
			return fmt.Errorf("%w: %s has invalid scriptOptsName %q", ErrIndexValidation, scope, pkg.ScriptOptsName)
		}
	}
	for _, art := range pkg.Artifacts {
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
	}
	if err := validateOptionMap(scope, pkg.MpvConfPatches); err != nil {
		return err
	}
	for _, sh := range pkg.ShaderFiles {
		if hasControlChar(sh) || !reValidShaderRef.MatchString(sh) || strings.Contains(sh, "..") || strings.Contains(sh, "//") {
			return fmt.Errorf("%w: %s has invalid shaderFile %q", ErrIndexValidation, scope, sh)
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
	return nil
}

// ValidateRecipe validates a recipe's ID, package references, and options/osOptions maps.
func ValidateRecipe(rec RecipeSpec) error {
	if !reValidRecipeID.MatchString(rec.ID) || strings.Contains(rec.ID, "..") || hasControlChar(rec.ID) {
		return fmt.Errorf("%w: invalid recipe id %q", ErrIndexValidation, rec.ID)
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
