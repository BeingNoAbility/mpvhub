package security

import "strings"

// Build-time injectable official cfdanban gateway slots (all empty by default in source builds).
//
// Once deployed, configure repository variable `UVU_GATEWAY_BASE_URL` (e.g. `https://api.example.com`)
// and secret `UVU_GATEWAY_API_KEY` in `.github/workflows/release.yml` so release binaries route
// DanDanPlay through cfdanban out of the box with zero source edits, while keeping DanDanPlay's
// upstream `AppID`/`AppSecret` strictly inside Cloudflare Workers Secrets (never embedded in
// client binaries).
//
// Optional explicit per-service overrides (`OfficialDandanplayProxyURL` / `OfficialBangumiGatewayURL`)
// take precedence over `OfficialGatewayBaseURL` for multi-subdomain cfdanban deployments.
var (
	// Primary single-domain cfdanban base URL (derives `<base>/dandan` and `<base>/bgm`).
	OfficialGatewayBaseURL = ""

	// Optional explicit per-service overrides (multi-subdomain deployments).
	OfficialDandanplayProxyURL = ""
	OfficialBangumiGatewayURL  = ""

	// Shared client gateway key for the built-in official cfdanban deployment (rotatable).
	OfficialGatewayAPIKey = ""

	// Space-free plugin version injected at build time to avoid -ldflags quoting issues.
	OfficialPluginVersion = "0.2.2"
)

func trimURL(s string) string {
	return strings.TrimRight(strings.TrimSpace(s), "/")
}

func DandanplayProxyURL() string {
	if u := trimURL(OfficialDandanplayProxyURL); u != "" {
		return u
	}
	if base := trimURL(OfficialGatewayBaseURL); base != "" {
		return base + "/dandan"
	}
	return ""
}

func BangumiGatewayAPIBaseURL() string {
	if u := trimURL(OfficialBangumiGatewayURL); u != "" {
		return u
	}
	if base := trimURL(OfficialGatewayBaseURL); base != "" {
		return base + "/bgm"
	}
	return ""
}

func HasOfficialDandanplayProxy() bool {
	return DandanplayProxyURL() != ""
}

func HasOfficialBangumiGateway() bool {
	return BangumiGatewayAPIBaseURL() != ""
}

func GatewayAPIKey() string {
	return strings.TrimSpace(OfficialGatewayAPIKey)
}

func UserAgent() string {
	ver := strings.TrimSpace(OfficialPluginVersion)
	if ver == "" {
		ver = "0.2.2"
	}
	return "mpvhub-uvu-anime/" + ver + " (+https://github.com/BeingNoAbility/mpvhub)"
}
