package dandan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
)

const (
	maxJSONBytes             = 16 * 1024 * 1024
	danmakuDiskCacheTTL      = 7 * 24 * time.Hour
	danmakuDiskCacheMaxFiles = 60
	maxDandanFileNameRunes   = 512
	maxDandanKeywordRunes    = 120
)

// ErrDandanplayCredentialsRequired is returned when targeting the official Dandanplay API
// without either user-configured credentials/proxy or a built-in official cfdanban proxy.
var ErrDandanplayCredentialsRequired = errors.New("dandanplay API credentials or proxy required")

// GatewayHTTPError carries structured status details for localized OSD/Companion/Studio guidance.
type GatewayHTTPError struct {
	StatusCode     int
	Body           string
	UseProxy       bool
	BuiltInGateway bool
	RetryAfterSec  int
}

func (e *GatewayHTTPError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("dandanplay HTTP %d: %s", e.StatusCode, e.Body)
	}
	return fmt.Sprintf("dandanplay HTTP %d", e.StatusCode)
}

// CredentialsRequiredMessage returns a localized, actionable hint for OSD and Companion UI.
func CredentialsRequiredMessage(zh bool) string {
	if zh {
		return "在线弹幕尚未配置凭证：请在 mpvhub 控制中心填入弹弹play AppID/AppSecret 或自建 cfdanban 代理（本地同名 .xml 弹幕与 Bangumi 评论可直接使用）"
	}
	return "Online danmaku requires Dandanplay AppID/AppSecret or a cfdanban proxy in mpvhub Studio (local .xml danmaku and Bangumi comments work out of the box)"
}

// IsTerminalAvailabilityError reports whether err indicates missing credentials,
// rejected auth, rate limiting, or an unconfigured/unavailable gateway (HTTP 401/403/429/503),
// meaning further DanDanPlay requests for the same playback item should short-circuit immediately.
func IsTerminalAvailabilityError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrDandanplayCredentialsRequired) {
		return true
	}
	var gerr *GatewayHTTPError
	if errors.As(err, &gerr) {
		switch gerr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable:
			return true
		}
	}
	return false
}

// FormatUserError translates credential or gateway HTTP errors (401/403/429/503) into clear bilingual guidance.
func FormatUserError(err error, zh bool) (string, bool) {
	if err == nil {
		return "", false
	}
	if errors.Is(err, ErrDandanplayCredentialsRequired) {
		return CredentialsRequiredMessage(zh), true
	}
	var gerr *GatewayHTTPError
	if !errors.As(err, &gerr) {
		return err.Error(), false
	}
	switch gerr.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		if gerr.BuiltInGateway {
			if zh {
				return "官方中转网关密钥已轮换或失效：请在 mpvhub 插件商店升级 uvu-anime，或改填自有凭证/自建网关（本地 .xml 弹幕与 Bangumi 评论不受影响）", true
			}
			return "Official relay key rotated or expired: update uvu-anime in mpvhub Store or configure your own credentials/proxy (local .xml and Bangumi comments still work)", true
		}
		if zh {
			return "弹弹play 鉴权失败（HTTP 401/403）：请检查控制中心内的代理 API Key 或 AppID/AppSecret", true
		}
		return "Dandanplay authentication failed (HTTP 401/403): check your proxy API key or AppID/AppSecret in mpvhub Studio", true
	case http.StatusTooManyRequests:
		sec := gerr.RetryAfterSec
		if sec <= 0 {
			sec = 5
		}
		if zh {
			return fmt.Sprintf("弹幕网关触发限流，请约 %d 秒后重试（本地 .xml 弹幕与 Bangumi 评论不受影响）", sec), true
		}
		return fmt.Sprintf("Danmaku gateway rate-limited; retry in ~%ds (local .xml and Bangumi comments still work)", sec), true
	case http.StatusServiceUnavailable:
		if gerr.UseProxy {
			if zh {
				return "弹幕网关尚未配置弹弹play AppID/AppSecret 或暂不可用：可在 mpvhub 控制中心关闭代理改填自有凭证/自建网关（本地 .xml 弹幕与 Bangumi 评论不受影响）", true
			}
			return "Danmaku gateway is missing upstream AppID/AppSecret or temporarily unavailable: disable proxy in mpvhub Studio to use your own credentials or self-hosted gateway (local .xml and Bangumi comments still work)", true
		}
	}
	return gerr.Error(), false
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

type cachedBangumiAnime struct {
	anime     *BangumiAnime
	expiresAt time.Time
}

type Client struct {
	baseURL           string
	appID             string
	appSecret         string
	useProxy          bool
	useBuiltInGateway bool
	proxyURL          string
	proxyAPIKey       string
	allowInsecureHTTP bool
	chConvert         atomic.Int32
	diskCacheDir      string
	diskCacheEnabled  bool
	httpClient        *http.Client

	diskMu   sync.Mutex
	bgmMu    sync.Mutex
	nowFunc  func() time.Time
	bgmCache map[int64]cachedBangumiAnime
	bgmOrder []int64
}

type MatchRequest struct {
	FileName  string `json:"fileName"`
	FileHash  string `json:"fileHash"`
	FileSize  int64  `json:"fileSize"`
	MatchMode string `json:"matchMode"`
}

type MatchResponse struct {
	IsMatched bool          `json:"isMatched"`
	Matches   []MatchResult `json:"matches"`
}

type MatchResult struct {
	EpisodeID    int64  `json:"episodeId"`
	AnimeID      int64  `json:"animeId"`
	AnimeTitle   string `json:"animeTitle"`
	EpisodeTitle string `json:"episodeTitle"`
	Type         string `json:"type"`
	Shift        int    `json:"shift"`
}

type RawComment struct {
	Cid int64  `json:"cid"`
	P   string `json:"p"`
	M   string `json:"m"`
}

type CommentResponse struct {
	Count    int          `json:"count"`
	Comments []RawComment `json:"comments"`
}

type SearchAnimeResponse struct {
	Animes []AnimeSummary `json:"animes"`
}

type AnimeSummary struct {
	AnimeID    int64  `json:"animeId"`
	AnimeTitle string `json:"animeTitle"`
	Type       string `json:"type"`
	BangumiID  string `json:"bangumiId,omitempty"`
}

type BangumiResponse struct {
	Bangumi *BangumiAnime `json:"bangumi"`
}

type BangumiAnime struct {
	AnimeID    int64     `json:"animeId"`
	AnimeTitle string    `json:"animeTitle"`
	Type       string    `json:"type"`
	BangumiURL string    `json:"bangumiUrl,omitempty"`
	Episodes   []Episode `json:"episodes"`
}

type Episode struct {
	EpisodeID     int64  `json:"episodeId"`
	EpisodeNumber string `json:"episodeNumber"`
	EpisodeTitle  string `json:"episodeTitle"`
}

func NewClient(cfg config.Config) *Client {
	timeout := time.Duration(cfg.RequestTimeoutMillis) * time.Millisecond
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.DandanplayBaseURL), "/")
	if baseURL == "" {
		baseURL = config.DefaultDandanplayBaseURL
	}
	proxyURL := strings.TrimRight(strings.TrimSpace(cfg.DandanplayProxyURL), "/")
	proxyKey := strings.TrimSpace(cfg.DandanplayProxyAPIKey)
	useProxy := cfg.DandanplayUseProxy
	// If caller explicitly overrode DandanplayBaseURL to a custom endpoint without setting ProxyURL, respect it.
	if useProxy && proxyURL == "" && baseURL != config.DefaultDandanplayBaseURL {
		useProxy = false
	}
	useBuiltInGateway := false
	if useProxy {
		builtInProxy := security.DandanplayProxyURL()
		if proxyURL == "" {
			if builtInProxy != "" {
				proxyURL = builtInProxy
				useBuiltInGateway = true
			} else {
				// No user proxy URL and no built-in official proxy slot: fall back cleanly to direct mode.
				useProxy = false
			}
		} else if builtInProxy != "" && strings.EqualFold(proxyURL, builtInProxy) {
			useBuiltInGateway = true
		}
		// Security: ONLY inject built-in GatewayAPIKey when targeting the built-in gateway;
		// NEVER send built-in credentials to a user-configured third-party proxy URL!
		if useBuiltInGateway && proxyKey == "" {
			proxyKey = security.GatewayAPIKey()
		}
	}
	appID := strings.TrimSpace(cfg.DandanplayAppID)
	appSecret := strings.TrimSpace(cfg.DandanplayAppSecret)
	chConvert := cfg.DanmakuChConvert
	if chConvert < 0 || chConvert > 2 {
		chConvert = 1
	}
	diskDir := ""
	if cfg.DanmakuDiskCacheEnabled && strings.TrimSpace(cfg.CacheDir) != "" {
		diskDir = filepath.Join(cfg.CacheDir, "danmaku_cache")
	}
	cli := &Client{
		baseURL:           baseURL,
		appID:             appID,
		appSecret:         appSecret,
		useProxy:          useProxy,
		useBuiltInGateway: useBuiltInGateway,
		proxyURL:          proxyURL,
		proxyAPIKey:       proxyKey,
		allowInsecureHTTP: cfg.DanmakuAllowInsecureHTTP,
		diskCacheDir:      diskDir,
		diskCacheEnabled:  cfg.DanmakuDiskCacheEnabled && diskDir != "",
		httpClient:        config.BuildHTTPClient(timeout, cfg.NetworkProxyURL),
		nowFunc:           time.Now,
		bgmCache:          make(map[int64]cachedBangumiAnime),
	}
	cli.chConvert.Store(int32(chConvert))
	return cli
}

func (c *Client) ChConvert() int {
	return int(c.chConvert.Load())
}

func (c *Client) SetChConvert(mode int) {
	if mode < 0 || mode > 2 {
		mode = 1
	}
	c.chConvert.Store(int32(mode))
}

func (c *Client) SetNowFuncForTest(fn func() time.Time) {
	c.bgmMu.Lock()
	defer c.bgmMu.Unlock()
	if fn == nil {
		c.nowFunc = time.Now
	} else {
		c.nowFunc = fn
	}
}

func (c *Client) now() time.Time {
	if c.nowFunc != nil {
		return c.nowFunc()
	}
	return time.Now()
}

// CacheStats returns the number of cached episode danmaku files on disk and whether disk caching is enabled.
func (c *Client) CacheStats() (int, bool) {
	if !c.diskCacheEnabled || c.diskCacheDir == "" {
		return 0, c.diskCacheEnabled
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	entries, err := os.ReadDir(c.diskCacheDir)
	if err != nil {
		return 0, true
	}
	count := 0
	for _, de := range entries {
		if !de.IsDir() && strings.HasSuffix(de.Name(), ".json") {
			count++
		}
	}
	return count, true
}

// ClearCache removes all cached danmaku disk JSON files and clears in-memory anime metadata cache.
func (c *Client) ClearCache() {
	c.bgmMu.Lock()
	c.bgmCache = make(map[int64]cachedBangumiAnime)
	c.bgmOrder = nil
	c.bgmMu.Unlock()

	if c.diskCacheDir == "" {
		return
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	entries, err := os.ReadDir(c.diskCacheDir)
	if err != nil {
		return
	}
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".tmp") || strings.Contains(name, ".json.tmp.") {
			_ = os.Remove(filepath.Join(c.diskCacheDir, name))
		}
	}
}

func (c *Client) effectiveBaseURL() (string, error) {
	target := c.baseURL
	if c.useProxy && c.proxyURL != "" {
		target = c.proxyURL
	}
	if err := ValidateEndpointURL(target, c.allowInsecureHTTP); err != nil {
		return "", err
	}
	return target, nil
}

var (
	prefixLinkLocalV4    = netip.MustParsePrefix("169.254.0.0/16")
	prefixLinkLocalV6    = netip.MustParsePrefix("fe80::/10")
	prefixUnspecifiedV4  = netip.MustParsePrefix("0.0.0.0/8")
	prefixNAT64WellKnown = netip.MustParsePrefix("64:ff9b::/96")
)

func isInetAtonPart(part string) bool {
	if part == "" {
		return false
	}
	if strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X") {
		if len(part) <= 2 {
			return false
		}
		for i := 2; i < len(part); i++ {
			c := part[i]
			isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
			if !isHex {
				return false
			}
		}
		return true
	}
	for i := 0; i < len(part); i++ {
		if part[i] < '0' || part[i] > '9' {
			return false
		}
	}
	return true
}

func isNonCanonicalIPv4Host(host string) bool {
	parts := strings.Split(host, ".")
	if len(parts) < 1 || len(parts) > 4 {
		return false
	}
	for _, p := range parts {
		if !isInetAtonPart(p) {
			return false
		}
	}
	if len(parts) == 4 {
		if addr, err := netip.ParseAddr(host); err == nil && addr.Is4() && addr.String() == host {
			return false
		}
	}
	return true
}

func isBlockedEndpointIP(addr netip.Addr) bool {
	a := addr.WithZone("").Unmap()
	if a.IsUnspecified() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() {
		return true
	}
	if prefixLinkLocalV4.Contains(a) || prefixLinkLocalV6.Contains(a) || prefixUnspecifiedV4.Contains(a) {
		return true
	}
	if a.Is6() && prefixNAT64WellKnown.Contains(a) {
		b := a.As16()
		embedded := netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
		return isBlockedEndpointIP(embedded)
	}
	return false
}

// ValidateEndpointURL enforces strict HTTP(S) endpoint hygiene:
//   - requires http/https scheme, non-empty hostname, valid port, and zero embedded credentials;
//   - always blocks link-local / cloud-metadata / multicast / unspecified IPs (169.254.0.0/16,
//     fe80::/10, 0.0.0.0/8, ::) and non-canonical IPv4 literals (0177.0.0.1, 127.1, decimal/hex IP)
//     even when allowInsecure is true;
//   - enforces HTTPS for non-loopback targets unless allowInsecure is true, while preserving
//     canonical loopback hosts (127.0.0.1, localhost, ::1).
func ValidateEndpointURL(raw string, allowInsecure bool) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("empty URL")
	}
	if strings.ContainsAny(trimmed, "\\\r\n\t\x00") {
		return errors.New("URL contains disallowed characters")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
	}
	if u.User != nil {
		return errors.New("embedded credentials in URL are not allowed")
	}
	rawHost := strings.TrimSpace(u.Hostname())
	if rawHost == "" {
		return errors.New("missing host in URL")
	}
	if p := u.Port(); p != "" {
		n, perr := strconv.Atoi(p)
		if perr != nil || n < 1 || n > 65535 {
			return fmt.Errorf("invalid URL port: %s", p)
		}
	}
	hostLower := strings.ToLower(rawHost)
	hostNorm := strings.TrimRight(hostLower, ".")
	if hostNorm == "" {
		return errors.New("missing host in URL")
	}
	if isNonCanonicalIPv4Host(hostNorm) {
		return fmt.Errorf("non-canonical IPv4 host rejected: %s", rawHost)
	}
	if addr, perr := netip.ParseAddr(hostNorm); perr == nil {
		if hostLower != hostNorm {
			return fmt.Errorf("non-canonical IP literal rejected: %s", rawHost)
		}
		if isBlockedEndpointIP(addr) {
			return fmt.Errorf("disallowed endpoint IP address: %s", rawHost)
		}
	}
	if hostNorm == "metadata.google.internal" {
		return fmt.Errorf("disallowed metadata host: %s", rawHost)
	}
	if scheme == "https" {
		return nil
	}
	if allowInsecure || hostNorm == "127.0.0.1" || hostNorm == "localhost" || hostNorm == "::1" {
		return nil
	}
	return fmt.Errorf("insecure http URL rejected: %s", u.Host)
}

func (c *Client) doRequest(ctx context.Context, method, path, query string, body []byte) ([]byte, error) {
	if !c.useProxy && strings.EqualFold(c.baseURL, config.DefaultDandanplayBaseURL) && (c.appID == "" || c.appSecret == "") {
		return nil, ErrDandanplayCredentialsRequired
	}
	base, err := c.effectiveBaseURL()
	if err != nil {
		return nil, err
	}
	fullURL := base + path
	if query != "" {
		fullURL += "?" + query
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", security.UserAgent())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.useProxy && c.proxyURL != "" && c.proxyAPIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.proxyAPIKey)
	} else if c.appID != "" && c.appSecret != "" {
		ts := time.Now().Unix()
		req.Header.Set("X-AppId", c.appID)
		req.Header.Set("X-Timestamp", strconv.FormatInt(ts, 10))
		req.Header.Set("X-Signature", Signature(c.appID, ts, path, c.appSecret))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errPayload, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		retrySec := 0
		if sec, convErr := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); convErr == nil && sec > 0 {
			retrySec = sec
		} else {
			var rl struct {
				Error struct {
					RetryAfterSeconds int `json:"retryAfterSeconds"`
				} `json:"error"`
			}
			if json.Unmarshal(errPayload, &rl) == nil && rl.Error.RetryAfterSeconds > 0 {
				retrySec = rl.Error.RetryAfterSeconds
			}
		}
		// Never retry 400/401/403/429/503 — avoids double-burning Cloudflare Workers free quota.
		return nil, &GatewayHTTPError{
			StatusCode:     resp.StatusCode,
			Body:           strings.TrimSpace(string(errPayload)),
			UseProxy:       c.useProxy,
			BuiltInGateway: c.useBuiltInGateway,
			RetryAfterSec:  retrySec,
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxJSONBytes {
		return nil, fmt.Errorf("dandanplay response exceeded %d bytes", maxJSONBytes)
	}
	return data, nil
}

func (c *Client) Match(ctx context.Context, fileName, fileHash string, fileSize int64) (*MatchResponse, error) {
	reqBody, err := json.Marshal(MatchRequest{
		FileName:  truncateRunes(strings.TrimSpace(fileName), maxDandanFileNameRunes),
		FileHash:  fileHash,
		FileSize:  fileSize,
		MatchMode: "hashAndFileName",
	})
	if err != nil {
		return nil, err
	}
	raw, err := c.doRequest(ctx, http.MethodPost, "/api/v2/match", "", reqBody)
	if err != nil {
		return nil, err
	}
	var out MatchResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ParseDandanSource extracts the platform source tag from Dandanplay's 4th `p` field
// (e.g. "[BiliBili]12345" -> "BiliBili", "[Gamer]abc" -> "Gamer"), defaulting to "DANDAN".
func ParseDandanSource(pParts []string) string {
	if len(pParts) >= 4 {
		u := strings.TrimSpace(pParts[3])
		if strings.HasPrefix(u, "[") {
			if closeIdx := strings.IndexByte(u, ']'); closeIdx > 1 {
				tag := strings.TrimSpace(u[1:closeIdx])
				if tag != "" {
					return tag
				}
			}
		}
	}
	return "DANDAN"
}

type diskCachedDanmaku struct {
	SavedAtUnix int64          `json:"savedAt"`
	Entries     []CommentEntry `json:"entries"`
}

func (c *Client) diskCachePath(episodeID int64, withRelated bool) string {
	rel := 0
	if withRelated {
		rel = 1
	}
	// Always store original chConvert=0 entries; local zhconv converts on the fly at render time.
	return filepath.Join(c.diskCacheDir, fmt.Sprintf("ep_%d_ch0_rel%d.json", episodeID, rel))
}

func (c *Client) loadDiskCache(episodeID int64, withRelated bool) ([]CommentEntry, bool) {
	if !c.diskCacheEnabled || c.diskCacheDir == "" || episodeID <= 0 {
		return nil, false
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	p := c.diskCachePath(episodeID, withRelated)
	raw, err := os.ReadFile(p) //nolint:gosec // G304: reads disk cache path formatted from integer episodeID under diskCacheDir
	if err != nil {
		return nil, false
	}
	var payload diskCachedDanmaku
	if json.Unmarshal(raw, &payload) != nil || len(payload.Entries) == 0 {
		return nil, false
	}
	if payload.SavedAtUnix > 0 && time.Since(time.Unix(payload.SavedAtUnix, 0)) > danmakuDiskCacheTTL {
		_ = os.Remove(p)
		return nil, false
	}
	return payload.Entries, true
}

func (c *Client) saveDiskCache(episodeID int64, withRelated bool, entries []CommentEntry) {
	if !c.diskCacheEnabled || c.diskCacheDir == "" || episodeID <= 0 || len(entries) == 0 {
		return
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	if err := os.MkdirAll(c.diskCacheDir, 0o750); err != nil {
		return
	}
	data, err := json.Marshal(diskCachedDanmaku{
		SavedAtUnix: time.Now().Unix(),
		Entries:     entries,
	})
	if err != nil {
		return
	}
	dst := c.diskCachePath(episodeID, withRelated)
	tmp := dst + ".tmp." + runtimehub.NewID(4)
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := runtimehub.AtomicReplaceFile(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return
	}
	c.trimDiskCacheLocked()
}

func (c *Client) trimDiskCacheLocked() {
	dirEntries, err := os.ReadDir(c.diskCacheDir)
	if err != nil || len(dirEntries) <= danmakuDiskCacheMaxFiles {
		return
	}
	type fileMeta struct {
		path string
		mod  int64
	}
	files := make([]fileMeta, 0, len(dirEntries))
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		info, ierr := de.Info()
		if ierr != nil {
			continue
		}
		files = append(files, fileMeta{
			path: filepath.Join(c.diskCacheDir, de.Name()),
			mod:  info.ModTime().UnixNano(),
		})
	}
	if len(files) <= danmakuDiskCacheMaxFiles {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod > files[j].mod })
	for _, drop := range files[danmakuDiskCacheMaxFiles:] {
		_ = os.Remove(drop.path)
	}
}

func (c *Client) Comments(ctx context.Context, episodeID int64, withRelated bool) ([]CommentEntry, error) {
	if cached, ok := c.loadDiskCache(episodeID, withRelated); ok {
		return cached, nil
	}
	return c.CommentsFresh(ctx, episodeID, withRelated)
}

func (c *Client) CommentsFresh(ctx context.Context, episodeID int64, withRelated bool) ([]CommentEntry, error) {
	// Always request chConvert=0 so Original/Simplified/Traditional users share a single
	// cfdanban 6h edge cache entry; local zhconv.go performs lossless conversion at render time.
	q := fmt.Sprintf("withRelated=%t&chConvert=0", withRelated)
	raw, err := c.doRequest(ctx, http.MethodGet, fmt.Sprintf("/api/v2/comment/%d", episodeID), q, nil)
	if err != nil {
		return nil, err
	}
	var resp CommentResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	out := make([]CommentEntry, 0, len(resp.Comments))
	for _, rc := range resp.Comments {
		parts := strings.Split(rc.P, ",")
		if len(parts) < 3 {
			continue
		}
		t, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		modeCode, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		color, err3 := strconv.Atoi(strings.TrimSpace(parts[2]))
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		mode := ModeFromCode(modeCode)
		if mode == ModeUnsupported {
			continue
		}
		if strings.TrimSpace(rc.M) == "" {
			continue
		}
		out = append(out, CommentEntry{
			TimeSec:  t,
			Mode:     mode,
			Color:    color,
			Text:     rc.M,
			FontSize: 25,
			Source:   ParseDandanSource(parts),
		})
	}
	c.saveDiskCache(episodeID, withRelated, out)
	return out, nil
}

func (c *Client) SearchAnime(ctx context.Context, keyword string) ([]AnimeSummary, error) {
	q := "keyword=" + url.QueryEscape(truncateRunes(strings.TrimSpace(keyword), maxDandanKeywordRunes))
	raw, err := c.doRequest(ctx, http.MethodGet, "/api/v2/search/anime", q, nil)
	if err != nil {
		return nil, err
	}
	var resp SearchAnimeResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Animes, nil
}

func (c *Client) removeFromBgmOrderLocked(animeID int64) {
	if len(c.bgmOrder) == 0 {
		return
	}
	n := 0
	for _, id := range c.bgmOrder {
		if id != animeID {
			c.bgmOrder[n] = id
			n++
		}
	}
	c.bgmOrder = c.bgmOrder[:n]
}

func (c *Client) Bangumi(ctx context.Context, animeID int64) (*BangumiAnime, error) {
	c.bgmMu.Lock()
	now := c.now()
	if c.bgmCache != nil {
		if entry, ok := c.bgmCache[animeID]; ok {
			if now.Before(entry.expiresAt) {
				// Promote to most-recently-used position so hot anime entries are not evicted prematurely.
				c.removeFromBgmOrderLocked(animeID)
				c.bgmOrder = append(c.bgmOrder, animeID)
				c.bgmMu.Unlock()
				return entry.anime, nil
			}
			delete(c.bgmCache, animeID)
			c.removeFromBgmOrderLocked(animeID)
		}
	}
	c.bgmMu.Unlock()

	raw, err := c.doRequest(ctx, http.MethodGet, fmt.Sprintf("/api/v2/bangumi/%d", animeID), "", nil)
	if err != nil {
		return nil, err
	}
	var resp BangumiResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if resp.Bangumi != nil {
		c.bgmMu.Lock()
		if c.bgmCache == nil {
			c.bgmCache = make(map[int64]cachedBangumiAnime)
		}
		// Always strip any existing/duplicate key before inserting at the tail.
		c.removeFromBgmOrderLocked(animeID)
		for len(c.bgmOrder) >= 64 {
			evict := c.bgmOrder[0]
			c.bgmOrder = c.bgmOrder[1:]
			delete(c.bgmCache, evict)
		}
		c.bgmOrder = append(c.bgmOrder, animeID)
		c.bgmCache[animeID] = cachedBangumiAnime{
			anime:     resp.Bangumi,
			expiresAt: c.now().Add(10 * time.Minute),
		}
		c.bgmMu.Unlock()
	}
	return resp.Bangumi, nil
}
