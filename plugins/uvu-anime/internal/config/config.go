package config

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
)

const (
	DefaultUserAgent           = "mpvhub-uvu-anime/0.2.4 (+https://github.com/BeingNoAbility/mpvhub)"
	DefaultDandanplayBaseURL   = "https://api.dandanplay.net"
	DefaultBangumiOfficialBase = "https://api.bgm.tv"
	DefaultBangumiNextBase     = "https://next.bgm.tv/p1"
	DefaultBangumiImageBase    = "https://lain.bgm.tv"
	DefaultPrefixHashMaxBytes  = 16 * 1024 * 1024
)

// Config holds plugin settings aligned with spec/schemas/settings.schema.json.
type Config struct {
	DanmakuEnabled           bool     `json:"danmakuEnabled"`
	DanmakuOpacity           float64  `json:"danmakuOpacity"`
	DanmakuFontName          string   `json:"danmakuFontName"`
	HUDFontName              string   `json:"hudFontName"`
	DanmakuFontSize          float64  `json:"danmakuFontSize"`
	DanmakuStrokeWidth       float64  `json:"danmakuStrokeWidth"`
	DanmakuBold              bool     `json:"danmakuBold"`
	DanmakuDurationSec       float64  `json:"danmakuDurationSec"`
	DanmakuMaxLines          int      `json:"danmakuMaxLines"`
	DanmakuAreaRatio         float64  `json:"danmakuAreaRatio"`
	DanmakuShowScroll        bool     `json:"danmakuShowScroll"`
	DanmakuShowTop           bool     `json:"danmakuShowTop"`
	DanmakuShowBottom        bool     `json:"danmakuShowBottom"`
	DanmakuShowColored       bool     `json:"danmakuShowColored"`
	DanmakuMergeDuplicates   bool     `json:"danmakuMergeDuplicates"`
	DanmakuBlockedKeywords   []string `json:"danmakuBlockedKeywords"`
	DanmakuBlockedSources    []string `json:"danmakuBlockedSources"`
	DanmakuChConvert         int      `json:"danmakuChConvert"`
	DanmakuDiskCacheEnabled  bool     `json:"danmakuDiskCacheEnabled"`
	DanmakuOffsetSec         float64  `json:"danmakuOffsetSec"`
	HashTimeoutMillis        int      `json:"hashTimeoutMillis"`
	DandanplayBaseURL        string   `json:"dandanplayBaseUrl"`
	DandanplayAppID          string   `json:"dandanplayAppId"`
	DandanplayAppSecret      string   `json:"dandanplayAppSecret"`
	DandanplayUseProxy       bool     `json:"dandanplayUseProxy"`
	DandanplayProxyURL       string   `json:"dandanplayProxyUrl"`
	DandanplayProxyAPIKey    string   `json:"dandanplayProxyApiKey"`
	BangumiSourcePreset      string   `json:"bangumiSourcePreset"`
	BangumiGatewayURL        string   `json:"bangumiGatewayUrl,omitempty"`
	BangumiGatewayAPIKey     string   `json:"bangumiGatewayApiKey,omitempty"`
	BangumiOfficialBaseURL   string   `json:"bangumiOfficialBaseUrl"`
	BangumiNextBaseURL       string   `json:"bangumiNextBaseUrl"`
	BangumiImageBaseURL      string   `json:"bangumiImageBaseUrl"`
	NetworkProxyURL          string   `json:"networkProxyUrl"`
	DanmakuAllowInsecureHTTP bool     `json:"danmakuAllowInsecureHttpFallback"`
	BangumiCommentsEnabled   bool     `json:"bangumiCommentsEnabled"`
	CommentsAutoPause        bool     `json:"commentsAutoPause"`
	LocalBiliXmlSidecar      bool     `json:"localBiliXmlSidecar"`
	// CustomPromptCommand is strictly populated from UVU_PROMPT_CMD (never loaded from or persisted to uvu_plugin.json).
	CustomPromptCommand  string `json:"-"`
	CacheDir             string `json:"cacheDir"`
	CacheDirOverride     string `json:"-"`
	RequestTimeoutMillis int    `json:"requestTimeoutMillis"`
	DebugState           bool   `json:"-"`
}

// DefaultFontNameForOS returns a CJK-friendly default sans-serif font family
// per operating system so Windows DirectWrite/GDI doesn't fall back to SimSun/Arial.
func DefaultFontNameForOS() string {
	switch runtime.GOOS {
	case "windows":
		return "Microsoft YaHei UI"
	case "darwin":
		return "PingFang SC"
	default:
		return "sans-serif"
	}
}

// DefaultBangumiSourcePreset unconditionally returns "OFFICIAL" so public Bangumi
// traffic goes directly to official endpoints by default (saving 65%+ Cloudflare
// Workers free-tier quota and avoiding unnecessary relay hops). Users whose network
// cannot reach bgm.tv directly can opt into "GATEWAY" in Studio in one click.
func DefaultBangumiSourcePreset() string {
	return "OFFICIAL"
}

func DefaultConfig() Config {
	cacheRoot, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(cacheRoot) == "" {
		cacheRoot = os.TempDir()
	}
	defaultFont := DefaultFontNameForOS()
	return Config{
		DanmakuEnabled:           true,
		DanmakuOpacity:           0.88,
		DanmakuFontName:          defaultFont,
		HUDFontName:              defaultFont,
		DanmakuFontSize:          38.0,
		DanmakuStrokeWidth:       2.2,
		DanmakuBold:              true,
		DanmakuDurationSec:       8.0,
		DanmakuMaxLines:          12,
		DanmakuAreaRatio:         0.78,
		DanmakuShowScroll:        true,
		DanmakuShowTop:           true,
		DanmakuShowBottom:        true,
		DanmakuShowColored:       true,
		DanmakuMergeDuplicates:   true,
		DanmakuChConvert:         1,
		DanmakuDiskCacheEnabled:  true,
		DanmakuOffsetSec:         0.0,
		HashTimeoutMillis:        4000,
		DandanplayBaseURL:        DefaultDandanplayBaseURL,
		DandanplayUseProxy:       security.HasOfficialDandanplayProxy(),
		BangumiSourcePreset:      DefaultBangumiSourcePreset(),
		BangumiOfficialBaseURL:   DefaultBangumiOfficialBase,
		BangumiNextBaseURL:       DefaultBangumiNextBase,
		BangumiImageBaseURL:      DefaultBangumiImageBase,
		NetworkProxyURL:          "",
		DanmakuAllowInsecureHTTP: false,
		BangumiCommentsEnabled:   true,
		CommentsAutoPause:        false,
		LocalBiliXmlSidecar:      true,
		CacheDir:                 filepath.Join(cacheRoot, "uvu-mpv-plugin"),
		RequestTimeoutMillis:     12000,
	}
}

// ValidateNetworkProxyURL strictly validates plugin proxy URLs matching Android:
// empty -> ("", true); valid http://host:port or socks5://host:port without userinfo -> (canonical, true);
// otherwise ("", false).
func ValidateNetworkProxyURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", true
	}
	if len(trimmed) > 256 {
		return "", false
	}
	schemeEnd := strings.Index(trimmed, "://")
	if schemeEnd <= 0 {
		return "", false
	}
	scheme := strings.ToLower(trimmed[:schemeEnd])
	if scheme != "http" && scheme != "socks5" {
		return "", false
	}
	authority := strings.TrimSuffix(trimmed[schemeEnd+3:], "/")
	if authority == "" || strings.ContainsAny(authority, "@/?# \t\r\n") {
		return "", false
	}
	var host, portStr string
	if strings.HasPrefix(authority, "[") {
		closeIdx := strings.IndexByte(authority, ']')
		if closeIdx <= 1 || closeIdx+2 > len(authority) || authority[closeIdx+1] != ':' {
			return "", false
		}
		host = authority[1:closeIdx]
		portStr = authority[closeIdx+2:]
	} else {
		colonIdx := strings.LastIndexByte(authority, ':')
		if colonIdx <= 0 || colonIdx == len(authority)-1 {
			return "", false
		}
		host = authority[:colonIdx]
		portStr = authority[colonIdx+1:]
		if strings.Contains(host, ":") {
			return "", false
		}
	}
	if strings.TrimSpace(host) == "" {
		return "", false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", false
	}
	if strings.Contains(host, ":") {
		return fmt.Sprintf("%s://[%s]:%d", scheme, host, port), true
	}
	return fmt.Sprintf("%s://%s:%d", scheme, host, port), true
}

// BuildHTTPClient returns a stdlib http.Client honoring optional plugin proxy URL
// (supporting both http:// and socks5:// with zero third-party deps) or environment proxies.
func BuildHTTPClient(timeout time.Duration, rawProxyURL string) *http.Client {
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if canonical, ok := ValidateNetworkProxyURL(rawProxyURL); ok && canonical != "" {
		if parsed, err := url.Parse(canonical); err == nil {
			transport.Proxy = http.ProxyURL(parsed)
		}
	} else {
		transport.Proxy = http.ProxyFromEnvironment
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		// Match Android followRedirects=false so custom headers (e.g. X-API-Key) never leak across redirects.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func resolveConfigPath(explicitPath string) string {
	if configPath := strings.TrimSpace(explicitPath); configPath != "" {
		return configPath
	}
	if envPath := strings.TrimSpace(os.Getenv("UVU_PLUGIN_CONFIG")); envPath != "" {
		return envPath
	}
	var candidates []string
	// On macOS, mpv reads ~/.config/mpv/ (and ~/.mpv/), NOT ~/Library/Application Support/mpv/.
	if runtime.GOOS == "darwin" {
		if home, herr := os.UserHomeDir(); herr == nil && home != "" {
			candidates = append(candidates,
				filepath.Join(home, ".config", "mpv", "script-opts", "uvu_plugin.json"),
				filepath.Join(home, ".mpv", "script-opts", "uvu_plugin.json"),
			)
		}
	}
	if homeCfg, err := os.UserConfigDir(); err == nil && homeCfg != "" {
		candidates = append(candidates, filepath.Join(homeCfg, "mpv", "script-opts", "uvu_plugin.json"))
	}
	for _, candidate := range candidates {
		if _, statErr := os.Stat(candidate); statErr == nil {
			return candidate
		}
	}
	return ""
}

func applyEnvOverrides(cfg *Config) {
	overrideStr(&cfg.DanmakuFontName, "UVU_DANMAKU_FONT")
	overrideStr(&cfg.HUDFontName, "UVU_HUD_FONT")
	overrideInt(&cfg.DanmakuChConvert, "UVU_DANMAKU_CH_CONVERT")
	overrideBool(&cfg.DanmakuDiskCacheEnabled, "UVU_DANMAKU_DISK_CACHE")
	overrideBool(&cfg.CommentsAutoPause, "UVU_COMMENTS_AUTO_PAUSE")
	overrideStr(&cfg.DandanplayBaseURL, "UVU_DANDANPLAY_BASE_URL")
	overrideStr(&cfg.DandanplayAppID, "UVU_DANDANPLAY_APP_ID")
	overrideStr(&cfg.DandanplayAppSecret, "UVU_DANDANPLAY_APP_SECRET")
	overrideBool(&cfg.DandanplayUseProxy, "UVU_DANDANPLAY_USE_PROXY")
	overrideStr(&cfg.DandanplayProxyURL, "UVU_DANDANPLAY_PROXY_URL")
	overrideStr(&cfg.DandanplayProxyAPIKey, "UVU_DANDANPLAY_PROXY_API_KEY")
	overrideStr(&cfg.BangumiSourcePreset, "UVU_BANGUMI_SOURCE_PRESET")
	overrideStr(&cfg.BangumiGatewayURL, "UVU_BANGUMI_GATEWAY_URL")
	overrideStr(&cfg.BangumiGatewayAPIKey, "UVU_BANGUMI_GATEWAY_API_KEY")
	overrideStr(&cfg.BangumiOfficialBaseURL, "UVU_BANGUMI_BASE_URL")
	overrideStr(&cfg.BangumiNextBaseURL, "UVU_BANGUMI_NEXT_URL")
	overrideStr(&cfg.BangumiImageBaseURL, "UVU_BANGUMI_IMAGE_URL")
	overrideStr(&cfg.NetworkProxyURL, "UVU_NETWORK_PROXY")
	overrideStr(&cfg.CustomPromptCommand, "UVU_PROMPT_CMD")
	overrideStr(&cfg.CacheDir, "UVU_CACHE_DIR")
}

func normalizeLoadedConfig(cfg *Config) {
	if strings.TrimSpace(cfg.DanmakuFontName) == "" {
		cfg.DanmakuFontName = DefaultFontNameForOS()
	}
	if strings.TrimSpace(cfg.HUDFontName) == "" {
		cfg.HUDFontName = cfg.DanmakuFontName
	}
	if cfg.DanmakuOpacity <= 0 || cfg.DanmakuOpacity > 1 {
		cfg.DanmakuOpacity = 0.88
	}
	if cfg.DanmakuFontSize < 12 || cfg.DanmakuFontSize > 96 {
		cfg.DanmakuFontSize = 38
	}
	if cfg.DanmakuDurationSec < 2 || cfg.DanmakuDurationSec > 20 {
		cfg.DanmakuDurationSec = 8.0
	}
	if cfg.DanmakuMaxLines < 1 || cfg.DanmakuMaxLines > 30 {
		cfg.DanmakuMaxLines = 12
	}
	if cfg.DanmakuAreaRatio < 0.25 || cfg.DanmakuAreaRatio > 1.0 {
		cfg.DanmakuAreaRatio = 0.78
	}
	if cfg.DanmakuChConvert < 0 || cfg.DanmakuChConvert > 2 {
		cfg.DanmakuChConvert = 1
	}
	if cfg.HashTimeoutMillis < 0 {
		cfg.HashTimeoutMillis = 4000
	}
	cfg.DanmakuOffsetSec = ClampOffsetSec(cfg.DanmakuOffsetSec)
	switch strings.ToUpper(strings.TrimSpace(cfg.BangumiSourcePreset)) {
	case "GATEWAY", "OFFICIAL", "CUSTOM":
		cfg.BangumiSourcePreset = strings.ToUpper(strings.TrimSpace(cfg.BangumiSourcePreset))
	default:
		cfg.BangumiSourcePreset = DefaultBangumiSourcePreset()
	}
	if canonicalProxy, ok := ValidateNetworkProxyURL(cfg.NetworkProxyURL); ok {
		cfg.NetworkProxyURL = canonicalProxy
	} else {
		cfg.NetworkProxyURL = ""
	}
	if cfg.DandanplayBaseURL == "" {
		cfg.DandanplayBaseURL = DefaultDandanplayBaseURL
	}
	if cfg.BangumiOfficialBaseURL == "" {
		cfg.BangumiOfficialBaseURL = DefaultBangumiOfficialBase
	}
	if cfg.BangumiNextBaseURL == "" {
		cfg.BangumiNextBaseURL = DefaultBangumiNextBase
	}
	if cfg.BangumiImageBaseURL == "" {
		cfg.BangumiImageBaseURL = DefaultBangumiImageBase
	}
	if cfg.RequestTimeoutMillis <= 0 {
		cfg.RequestTimeoutMillis = 12000
	}
}

func Load(explicitPath string) Config {
	cfg := DefaultConfig()
	if configPath := resolveConfigPath(explicitPath); configPath != "" {
		if data, err := os.ReadFile(configPath); err == nil { //nolint:gosec // G304: reads user-configured uvu_plugin.json
			_ = json.Unmarshal(data, &cfg)
		}
	}
	applyEnvOverrides(&cfg)
	normalizeLoadedConfig(&cfg)
	return cfg
}

func ClampOffsetSec(v float64) float64 {
	if v < -60.0 {
		return -60.0
	}
	if v > 60.0 {
		return 60.0
	}
	return v
}

type CanonicalBangumiDataSource struct {
	Preset         string `json:"preset"`
	ApiBaseURL     string `json:"apiBaseUrl"`
	NextApiBaseURL string `json:"nextApiBaseUrl"`
	ImageBaseURL   string `json:"imageBaseUrl"`
}

type CanonicalDandanplay struct {
	UseProxy     bool   `json:"useProxy"`
	BaseURL      string `json:"baseUrl"`
	AppID        string `json:"appId"`
	AppSecret    string `json:"appSecret"`
	HashMaxBytes int64  `json:"hashMaxBytes"`
}

type CanonicalDanmaku struct {
	Enabled         bool    `json:"enabled"`
	Opacity         float64 `json:"opacity"`
	SpeedMultiplier float64 `json:"speedMultiplier"`
	TimeOffsetSec   float64 `json:"timeOffsetSec"`
}

type CanonicalSettingsProjection struct {
	BangumiDataSource CanonicalBangumiDataSource `json:"bangumiDataSource"`
	Dandanplay        CanonicalDandanplay        `json:"dandanplay"`
	NetworkProxyURL   string                     `json:"networkProxyUrl"`
	Danmaku           CanonicalDanmaku           `json:"danmaku"`
}

// CanonicalProjection exports the genuine shared subset of Go daemon settings validated by settings.schema.json.
func (c Config) CanonicalProjection() CanonicalSettingsProjection {
	speedMult := 1.0
	if c.DanmakuDurationSec > 0 {
		speedMult = 8.0 / c.DanmakuDurationSec
	}
	proxyNorm, ok := ValidateNetworkProxyURL(c.NetworkProxyURL)
	if !ok {
		proxyNorm = ""
	}
	return CanonicalSettingsProjection{
		BangumiDataSource: CanonicalBangumiDataSource{
			Preset:         c.BangumiSourcePreset,
			ApiBaseURL:     c.BangumiOfficialBaseURL,
			NextApiBaseURL: c.BangumiNextBaseURL,
			ImageBaseURL:   c.BangumiImageBaseURL,
		},
		Dandanplay: CanonicalDandanplay{
			UseProxy:     c.DandanplayUseProxy,
			BaseURL:      c.DandanplayBaseURL,
			AppID:        c.DandanplayAppID,
			AppSecret:    c.DandanplayAppSecret,
			HashMaxBytes: DefaultPrefixHashMaxBytes,
		},
		NetworkProxyURL: proxyNorm,
		Danmaku: CanonicalDanmaku{
			Enabled:         c.DanmakuEnabled,
			Opacity:         c.DanmakuOpacity,
			SpeedMultiplier: speedMult,
			TimeOffsetSec:   ClampOffsetSec(c.DanmakuOffsetSec),
		},
	}
}

func overrideStr(dst *string, envKey string) {
	if val := strings.TrimSpace(os.Getenv(envKey)); val != "" {
		*dst = val
	}
}

func overrideBool(dst *bool, envKey string) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(envKey)))
	switch raw {
	case "1", "true", "yes", "on":
		*dst = true
	case "0", "false", "no", "off":
		*dst = false
	}
}

func overrideInt(dst *int, envKey string) {
	raw := strings.TrimSpace(os.Getenv(envKey))
	if raw == "" {
		return
	}
	if v, err := strconv.Atoi(raw); err == nil {
		*dst = v
	}
}
