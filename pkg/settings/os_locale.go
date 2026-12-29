package settings

import (
	"os"
	"strings"
)

// NormalizeSystemLocale converts OS locale identifiers (such as "zh_CN.UTF-8", "zh-Hans-CN",
// "en-US", or "en_GB@euro") into canonical mpvhub locale tags ("zh-CN", "en", or BCP-47).
// Returns "" for empty, "C", "POSIX", or malformed values.
func NormalizeSystemLocale(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.IndexByte(s, '.'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '@'); idx >= 0 {
		s = s[:idx]
	}
	s = strings.ReplaceAll(strings.TrimSpace(s), "_", "-")
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if low == "c" || low == "posix" {
		return ""
	}
	if hasControlChar(s) || !reValidLocale.MatchString(s) {
		return ""
	}
	if low == "zh" || strings.HasPrefix(low, "zh-") {
		return "zh-CN"
	}
	if low == "en" || strings.HasPrefix(low, "en-") {
		return "en"
	}
	norm, err := ValidateLocale(s)
	if err != nil {
		return ""
	}
	return norm
}

// DetectSystemLocale detects the user's preferred OS locale without external dependencies.
// Environment overrides (MPVHUB_LOCALE, LC_ALL, LC_MESSAGES, LANG) take precedence over
// platform-native queries (e.g. GetUserDefaultLocaleName on Windows).
func DetectSystemLocale() string {
	for _, key := range []string{"MPVHUB_LOCALE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if norm := NormalizeSystemLocale(os.Getenv(key)); norm != "" {
			return norm
		}
	}
	return NormalizeSystemLocale(detectPlatformLocale())
}

// EffectiveLocale resolves the locale to persist into mpvhub's mpv Lua bridge:
// explicit settings.Locale wins; otherwise falls back to the detected OS locale.
func EffectiveLocale(configured string) string {
	if norm, err := ValidateLocale(configured); err == nil && norm != "" {
		return norm
	}
	return DetectSystemLocale()
}
