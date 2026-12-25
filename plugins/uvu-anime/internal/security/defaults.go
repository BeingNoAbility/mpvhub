package security

import "strings"

// Build-time injectable official API slots (all empty by default in source builds).
//
// Once official API credentials or an official gateway are approved, populate the
// corresponding variables via `-ldflags "-X github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security.<Var>=..."`
// (pre-wired in .github/workflows/release.yml) so release binaries work out of the box
// with zero source modifications.
//
// Security recommendation: for public release binaries, prefer routing traffic through
// an official server-side proxy (OfficialDandanplayProxyURL) rather than embedding a
// long-lived OfficialDandanplayAppSecret directly into public client binaries where it
// could be extracted with `strings`.
var (
	// Direct official Dandanplay API credential slots (optional).
	OfficialDandanplayAppID     = ""
	OfficialDandanplayAppSecret = ""

	// Optional official server-side proxy / gateway slots.
	OfficialDandanplayProxyURL  = ""
	OfficialBangumiGatewayURL   = ""
	OfficialBangumiImageBaseURL = ""
	OfficialGatewayAPIKey       = ""

	// Honest client User-Agent (may be overridden at release time with version).
	OfficialUserAgent = "mpvhub-uvu-anime/0.2.2 (+https://github.com/BeingNoAbility/mpvhub)"
)

func trimURL(s string) string {
	return strings.TrimRight(strings.TrimSpace(s), "/")
}

func HasOfficialDandanplayApp() bool {
	return strings.TrimSpace(OfficialDandanplayAppID) != "" && strings.TrimSpace(OfficialDandanplayAppSecret) != ""
}

func HasOfficialDandanplayProxy() bool {
	return trimURL(OfficialDandanplayProxyURL) != ""
}

func HasOfficialBangumiGateway() bool {
	return trimURL(OfficialBangumiGatewayURL) != ""
}

func DandanplayAppID() string {
	return strings.TrimSpace(OfficialDandanplayAppID)
}

func DandanplayAppSecret() string {
	return strings.TrimSpace(OfficialDandanplayAppSecret)
}

func DandanplayProxyURL() string {
	return trimURL(OfficialDandanplayProxyURL)
}

func BangumiGatewayAPIBaseURL() string {
	return trimURL(OfficialBangumiGatewayURL)
}

func BangumiGatewayImageBaseURL() string {
	if u := trimURL(OfficialBangumiImageBaseURL); u != "" {
		return u
	}
	if gw := trimURL(OfficialBangumiGatewayURL); gw != "" {
		return gw + "/i"
	}
	return ""
}

func GatewayAPIKey() string {
	return strings.TrimSpace(OfficialGatewayAPIKey)
}

func UserAgent() string {
	if ua := strings.TrimSpace(OfficialUserAgent); ua != "" {
		return ua
	}
	return "mpvhub-uvu-anime/0.2.2 (+https://github.com/BeingNoAbility/mpvhub)"
}
