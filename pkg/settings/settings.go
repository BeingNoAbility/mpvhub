package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

const (
	DefaultProxyMode       = "system"
	DefaultIdleExitSec     = 30
	MinIdleExitSec         = 10
	MaxIdleExitSec         = 3600
	redactedPasswordMarker = "********"
)

var reValidLocale = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$`)

// Settings holds persistent machine-level mpvhub preferences stored at
// os.UserConfigDir()/mpvhub/settings.json (0600 permissions).
type Settings struct {
	SchemaVersion  int    `json:"schemaVersion"`
	Locale         string `json:"locale,omitempty"`
	UIMode         string `json:"uiMode,omitempty"`
	Theme          string `json:"theme,omitempty"`
	OnboardingDone bool   `json:"onboardingDone,omitempty"`
	MpvBin         string `json:"mpvBin,omitempty"`
	MpvConfigDir   string `json:"mpvConfigDir,omitempty"`
	ProxyMode      string `json:"proxyMode"` // system | custom | direct
	ProxyURL       string `json:"proxyUrl,omitempty"`
	GithubMirror   string `json:"githubMirror,omitempty"`
	AutoExitOnIdle *bool  `json:"autoExitOnIdle,omitempty"`
	IdleExitSec    int    `json:"idleExitSec"`
}

// UIPrefs represents the persisted Admin UI preference subset returned on session bootstrap
// and updated via POST /api/admin/ui-prefs so preferences survive random :0 port restarts.
type UIPrefs struct {
	UIMode         string `json:"uiMode"`
	Theme          string `json:"theme"`
	OnboardingDone bool   `json:"onboardingDone"`
}

// UIPrefs extracts the Admin UI preference subset from Settings.
func (s Settings) UIPrefs() UIPrefs {
	return UIPrefs{
		UIMode:         s.UIMode,
		Theme:          s.Theme,
		OnboardingDone: s.OnboardingDone,
	}
}

// ValidateOptions controls optional filesystem existence checks during validation.
// Security invariants (control chars, absolute paths, allowed mpv executable names, URL schemes)
// are ALWAYS enforced regardless of options.
type ValidateOptions struct {
	CheckMpvBinExists bool
}

// ValidateUIMode validates and normalizes an optional UI mode ("", "simple", "pro").
func ValidateUIMode(raw string) (string, error) {
	if hasControlChar(raw) {
		return "", fmt.Errorf("invalid uiMode %q (must not contain control characters)", raw)
	}
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", "simple", "pro":
		return v, nil
	default:
		return "", fmt.Errorf("invalid uiMode %q (expected simple, pro, or empty)", raw)
	}
}

// ValidateTheme validates and normalizes an optional theme preference ("", "auto", "light", "dark").
func ValidateTheme(raw string) (string, error) {
	if hasControlChar(raw) {
		return "", fmt.Errorf("invalid theme %q (must not contain control characters)", raw)
	}
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", "auto", "light", "dark":
		return v, nil
	default:
		return "", fmt.Errorf("invalid theme %q (expected auto, light, dark, or empty)", raw)
	}
}

// ValidateLocale validates and normalizes an optional BCP-47 locale tag (e.g. "zh-CN", "en").
func ValidateLocale(raw string) (string, error) {
	loc := strings.TrimSpace(raw)
	if loc == "" {
		return "", nil
	}
	if hasControlChar(loc) || !reValidLocale.MatchString(loc) {
		return "", fmt.Errorf("invalid locale %q (expected BCP-47 tag such as zh-CN or en)", raw)
	}
	low := strings.ToLower(loc)
	switch low {
	case "zh", "zh-cn", "zh-hans", "zh-hans-cn":
		return "zh-CN", nil
	case "en", "en-us", "en-gb":
		return "en", nil
	}
	return loc, nil
}

func boolPtr(v bool) *bool { return &v }

// Default returns safe machine-level defaults (system proxy, 30s idle auto-exit).
func Default() Settings {
	return Settings{
		SchemaVersion:  1,
		ProxyMode:      DefaultProxyMode,
		AutoExitOnIdle: boolPtr(true),
		IdleExitSec:    DefaultIdleExitSec,
	}
}

// AutoExitEnabled reports whether Studio should auto-exit after idle timeout.
func (s Settings) AutoExitEnabled() bool {
	if s.AutoExitOnIdle == nil {
		return true
	}
	return *s.AutoExitOnIdle
}

// EffectiveIdleTimeout returns the configured idle shutdown duration and disabled flag.
func (s Settings) EffectiveIdleTimeout() (time.Duration, bool) {
	if !s.AutoExitEnabled() {
		return 0, true
	}
	sec := s.IdleExitSec
	if sec < MinIdleExitSec {
		sec = DefaultIdleExitSec
	}
	if sec > MaxIdleExitSec {
		sec = MaxIdleExitSec
	}
	return time.Duration(sec) * time.Second, false
}

// Path resolves the canonical machine-level settings.json path.
// Overridable via MPVHUB_SETTINGS_PATH for isolated tests.
func Path() (string, error) {
	if override := strings.TrimSpace(os.Getenv("MPVHUB_SETTINGS_PATH")); override != "" {
		return filepath.Clean(override), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		home, herr := os.UserHomeDir()
		if herr != nil || strings.TrimSpace(home) == "" {
			return "", errors.New("unable to locate user config directory")
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "mpvhub", "settings.json"), nil
}

// SanitizeForClient returns a copy of s with any proxyUrl password masked (write-only credential
// protection) along with proxyHasAuth=true when proxyUrl carries stored credentials.
func SanitizeForClient(s Settings) (Settings, bool) {
	out := s
	raw := strings.TrimSpace(s.ProxyURL)
	if raw == "" {
		return out, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return out, false
	}
	user := u.User.Username()
	_, hasPass := u.User.Password()
	if user == "" && !hasPass {
		return out, false
	}
	cp := *u
	if hasPass {
		cp.User = url.UserPassword(user, redactedPasswordMarker)
	} else {
		cp.User = url.User(user)
	}
	out.ProxyURL = cp.String()
	return out, true
}

// MergePreservingProxySecret restores the stored disk ProxyURL when the UI submits the unchanged
// redacted placeholder string, while allowing new credentials or explicit clearing.
func MergePreservingProxySecret(incoming, existing Settings) Settings {
	out := incoming
	sanitized, hasAuth := SanitizeForClient(existing)
	if hasAuth && strings.TrimSpace(incoming.ProxyURL) == strings.TrimSpace(sanitized.ProxyURL) {
		out.ProxyURL = existing.ProxyURL
	}
	return out
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func isPrivateOrLocalHost(host string) bool {
	h := strings.ToLower(strings.TrimRight(strings.TrimSpace(host), "."))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		a := addr.Unmap()
		return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsUnspecified() || a.IsMulticast()
	}
	return false
}

func isAllowedMpvName(p string) bool {
	base := strings.ToLower(filepath.Base(filepath.Clean(p)))
	return base == "mpv" || base == "mpv.exe" || base == "mpv.com" ||
		strings.HasPrefix(base, "mpv-") || strings.HasPrefix(base, "mpv_")
}

// Validate normalizes and validates settings before persisting or applying,
// including verifying that any configured MpvBin exists on disk.
func Validate(in Settings) (Settings, error) {
	return ValidateWithOptions(in, ValidateOptions{CheckMpvBinExists: true})
}

func validateMpvBin(raw string, checkExists bool) (string, error) {
	if raw == "" {
		return "", nil
	}
	if strings.HasPrefix(raw, "flatpak:") {
		if raw != "flatpak:io.mpv.Mpv" {
			return raw, fmt.Errorf("invalid mpvBin %q: only flatpak:io.mpv.Mpv is allowed", raw)
		}
		if runtime.GOOS != "linux" {
			return raw, errors.New("flatpak:io.mpv.Mpv is only supported on Linux")
		}
		return raw, nil
	}
	cleaned := filepath.Clean(raw)
	if !filepath.IsAbs(cleaned) {
		return cleaned, fmt.Errorf("mpvBin must be an absolute path: %s", cleaned)
	}
	if !isAllowedMpvName(cleaned) {
		return cleaned, fmt.Errorf("mpvBin filename must be mpv / mpv.exe / mpv.com (got %q)", filepath.Base(cleaned))
	}
	if checkExists {
		st, err := os.Stat(cleaned)
		if err != nil {
			return cleaned, fmt.Errorf("mpvBin does not exist: %s", cleaned)
		}
		if st.IsDir() {
			return cleaned, fmt.Errorf("mpvBin must point to an executable file, not a directory: %s", cleaned)
		}
	}
	return cleaned, nil
}

func validateMpvConfigDir(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	cleaned := filepath.Clean(raw)
	if !filepath.IsAbs(cleaned) {
		return cleaned, fmt.Errorf("mpvConfigDir must be an absolute path: %s", cleaned)
	}
	if filepath.Dir(cleaned) == cleaned {
		return cleaned, fmt.Errorf("mpvConfigDir refuses filesystem root directory: %s", cleaned)
	}
	if st, err := os.Stat(cleaned); err == nil && !st.IsDir() {
		return cleaned, fmt.Errorf("mpvConfigDir points to a file instead of a directory: %s", cleaned)
	}
	return cleaned, nil
}

func validateProxySettings(mode, proxyURL string) error {
	if proxyURL == "" {
		if mode == "custom" {
			return errors.New("proxyUrl is required when proxyMode is custom")
		}
		return nil
	}
	u, err := url.Parse(proxyURL)
	if err != nil {
		return fmt.Errorf("invalid proxyUrl: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return fmt.Errorf("unsupported proxyUrl scheme %q (expected http, https, socks5, or socks5h)", u.Scheme)
	}
	if u.Hostname() == "" {
		return errors.New("proxyUrl missing host")
	}
	if port := u.Port(); port != "" {
		if _, err := net.LookupPort("tcp", port); err != nil {
			return fmt.Errorf("invalid proxyUrl port %q", port)
		}
	}
	return nil
}

func validateGithubMirror(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw, fmt.Errorf("invalid githubMirror: %w", err)
	}
	allowLoopback := strings.TrimSpace(os.Getenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK")) == "1"
	scheme := strings.ToLower(u.Scheme)
	host := u.Hostname()
	if host == "" {
		return raw, errors.New("githubMirror missing host")
	}
	if scheme == "https" {
		if isPrivateOrLocalHost(host) && !allowLoopback {
			return raw, fmt.Errorf("githubMirror refuses private/local host %q", host)
		}
	} else if scheme != "http" || !allowLoopback || !isPrivateOrLocalHost(host) {
		return raw, fmt.Errorf("githubMirror must use https:// (got %q)", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ValidateWithOptions normalizes and validates settings with configurable MpvBin disk existence checking.
// Security invariants (control chars, absolute path, allowed mpv executable basename, URL schemes)
// are ALWAYS enforced even when CheckMpvBinExists is false.
func ValidateWithOptions(in Settings, opts ValidateOptions) (Settings, error) {
	out := in
	out.SchemaVersion = 1
	normLoc, lerr := ValidateLocale(out.Locale)
	if lerr != nil {
		return out, lerr
	}
	out.Locale = normLoc
	normMode, merr := ValidateUIMode(out.UIMode)
	if merr != nil {
		return out, merr
	}
	out.UIMode = normMode
	normTheme, terr := ValidateTheme(out.Theme)
	if terr != nil {
		return out, terr
	}
	out.Theme = normTheme
	out.MpvBin = strings.TrimSpace(out.MpvBin)
	out.MpvConfigDir = strings.TrimSpace(out.MpvConfigDir)
	out.ProxyMode = strings.ToLower(strings.TrimSpace(out.ProxyMode))
	out.ProxyURL = strings.TrimSpace(out.ProxyURL)
	out.GithubMirror = strings.TrimSpace(out.GithubMirror)

	if out.ProxyMode == "" {
		out.ProxyMode = DefaultProxyMode
	}
	switch out.ProxyMode {
	case "system", "custom", "direct":
	default:
		return out, fmt.Errorf("invalid proxyMode %q (expected system, custom, or direct)", out.ProxyMode)
	}

	if hasControlChar(out.MpvBin) || hasControlChar(out.MpvConfigDir) || hasControlChar(out.ProxyURL) || hasControlChar(out.GithubMirror) {
		return out, errors.New("settings fields must not contain control characters")
	}

	var err error
	if out.MpvBin, err = validateMpvBin(out.MpvBin, opts.CheckMpvBinExists); err != nil {
		return out, err
	}
	if out.MpvConfigDir, err = validateMpvConfigDir(out.MpvConfigDir); err != nil {
		return out, err
	}
	if err = validateProxySettings(out.ProxyMode, out.ProxyURL); err != nil {
		return out, err
	}
	if out.GithubMirror, err = validateGithubMirror(out.GithubMirror); err != nil {
		return out, err
	}

	if out.AutoExitOnIdle == nil {
		out.AutoExitOnIdle = boolPtr(true)
	}
	if out.IdleExitSec == 0 {
		out.IdleExitSec = DefaultIdleExitSec
	}
	if out.IdleExitSec < MinIdleExitSec || out.IdleExitSec > MaxIdleExitSec {
		return out, fmt.Errorf("idleExitSec must be between %d and %d", MinIdleExitSec, MaxIdleExitSec)
	}

	return out, nil
}

// Load reads machine-level settings.json, returning safe defaults if missing or unreadable.
func Load() Settings {
	def := Default()
	p, err := Path()
	if err != nil {
		return def
	}
	raw, err := os.ReadFile(p) //nolint:gosec // G304: settings path is resolved from user config dir or MPVHUB_SETTINGS_PATH
	if err != nil {
		return def
	}
	var s Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return def
	}
	if s.SchemaVersion == 0 {
		s.SchemaVersion = 1
	}
	if s.ProxyMode == "" {
		s.ProxyMode = DefaultProxyMode
	}
	if s.AutoExitOnIdle == nil {
		s.AutoExitOnIdle = boolPtr(true)
	}
	if s.IdleExitSec < MinIdleExitSec || s.IdleExitSec > MaxIdleExitSec {
		s.IdleExitSec = DefaultIdleExitSec
	}
	if normMode, err := ValidateUIMode(s.UIMode); err == nil {
		s.UIMode = normMode
	} else {
		s.UIMode = ""
	}
	if normTheme, err := ValidateTheme(s.Theme); err == nil {
		s.Theme = normTheme
	} else {
		s.Theme = ""
	}
	return s
}

// Save validates (including MpvBin existence) and atomically writes settings.json with 0600 permissions.
func Save(in Settings) (Settings, error) {
	return SaveWithOptions(in, ValidateOptions{CheckMpvBinExists: true})
}

// SaveWithOptions validates using opts and atomically writes settings.json with 0600 permissions.
func SaveWithOptions(in Settings, opts ValidateOptions) (Settings, error) {
	norm, err := ValidateWithOptions(in, opts)
	if err != nil {
		return norm, err
	}
	p, err := Path()
	if err != nil {
		return norm, err
	}
	if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return norm, err
	}
	raw, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return norm, err
	}
	raw = append(raw, '\n')
	tmp := p + ".tmp." + runtimehub.NewID(4)
	if err = os.WriteFile(tmp, raw, 0o600); err != nil {
		return norm, err
	}
	if err = runtimehub.AtomicReplaceFile(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return norm, err
	}
	return norm, nil
}
