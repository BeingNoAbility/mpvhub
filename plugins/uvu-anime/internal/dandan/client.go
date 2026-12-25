package dandan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
)

const (
	maxJSONBytes             = 16 * 1024 * 1024
	danmakuDiskCacheTTL      = 7 * 24 * time.Hour
	danmakuDiskCacheMaxFiles = 60
)

// ErrDandanplayCredentialsRequired is returned when targeting the official Dandanplay API
// without either user-configured credentials/proxy or build-time official API slots.
var ErrDandanplayCredentialsRequired = errors.New("dandanplay API credentials or proxy required")

// CredentialsRequiredMessage returns a localized, actionable hint for OSD and Companion UI.
func CredentialsRequiredMessage(zh bool) string {
	if zh {
		return "在线弹幕尚未配置凭证：请在 mpvhub 控制中心填入弹弹play AppID/AppSecret 或自建代理（本地同名 .xml 弹幕与 Bangumi 评论可直接使用）"
	}
	return "Online danmaku requires Dandanplay AppID/AppSecret or a proxy in mpvhub Studio (local .xml danmaku and Bangumi comments work out of the box)"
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
	// Security: ONLY fall back to build-time official Dandanplay credentials when targeting
	// the official Dandanplay endpoint (never leak built-in credentials to custom URLs) and
	// never write them back to config/disk.
	if !useProxy && appID == "" && appSecret == "" &&
		strings.EqualFold(baseURL, config.DefaultDandanplayBaseURL) &&
		security.HasOfficialDandanplayApp() {
		appID = security.DandanplayAppID()
		appSecret = security.DandanplayAppSecret()
	}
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
		if strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".tmp") {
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

// ValidateEndpointURL enforces HTTPS for non-loopback targets unless insecure fallback is opted in.
func ValidateEndpointURL(raw string, allowInsecure bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if allowInsecure || host == "127.0.0.1" || host == "localhost" || host == "::1" {
			return nil
		}
		return fmt.Errorf("insecure http URL rejected: %s", u.Host)
	default:
		return fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
	}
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
	maxAttempts := 1
	if c.useProxy {
		maxAttempts = 2
	}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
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
		if resp.StatusCode == http.StatusTooManyRequests && attempt < maxAttempts {
			retryAfter := strings.TrimSpace(resp.Header.Get("Retry-After"))
			errPayload, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			waitSec := 1
			if sec, convErr := strconv.Atoi(retryAfter); convErr == nil && sec >= 1 {
				waitSec = sec
			} else {
				var rl struct {
					Error struct {
						RetryAfterSeconds int `json:"retryAfterSeconds"`
					} `json:"error"`
				}
				if json.Unmarshal(errPayload, &rl) == nil && rl.Error.RetryAfterSeconds >= 1 {
					waitSec = rl.Error.RetryAfterSeconds
				}
			}
			if waitSec > 3 {
				waitSec = 3
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(waitSec) * time.Second):
			}
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			errPayload, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			return nil, fmt.Errorf("dandanplay HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errPayload)))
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
	return nil, fmt.Errorf("dandanplay request exhausted")
}

func (c *Client) Match(ctx context.Context, fileName, fileHash string, fileSize int64) (*MatchResponse, error) {
	reqBody, err := json.Marshal(MatchRequest{
		FileName:  fileName,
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
	return filepath.Join(c.diskCacheDir, fmt.Sprintf("ep_%d_ch%d_rel%d.json", episodeID, c.ChConvert(), rel))
}

func (c *Client) loadDiskCache(episodeID int64, withRelated bool) ([]CommentEntry, bool) {
	if !c.diskCacheEnabled || c.diskCacheDir == "" || episodeID <= 0 {
		return nil, false
	}
	p := c.diskCachePath(episodeID, withRelated)
	raw, err := os.ReadFile(p)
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
	if err := os.MkdirAll(c.diskCacheDir, 0o755); err != nil {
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
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(dst)
		if rerr := os.Rename(tmp, dst); rerr != nil {
			_ = os.WriteFile(dst, data, 0o600)
			_ = os.Remove(tmp)
		}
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
	q := fmt.Sprintf("withRelated=%t&chConvert=%d", withRelated, c.ChConvert())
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
	q := "keyword=" + url.QueryEscape(keyword)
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

func (c *Client) Bangumi(ctx context.Context, animeID int64) (*BangumiAnime, error) {
	now := time.Now()
	c.bgmMu.Lock()
	if c.bgmCache != nil {
		if entry, ok := c.bgmCache[animeID]; ok {
			if now.Before(entry.expiresAt) {
				c.bgmMu.Unlock()
				return entry.anime, nil
			}
			delete(c.bgmCache, animeID)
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
		if _, exists := c.bgmCache[animeID]; !exists {
			if len(c.bgmOrder) >= 64 {
				evict := c.bgmOrder[0]
				c.bgmOrder = c.bgmOrder[1:]
				delete(c.bgmCache, evict)
			}
			c.bgmOrder = append(c.bgmOrder, animeID)
		}
		c.bgmCache[animeID] = cachedBangumiAnime{
			anime:     resp.Bangumi,
			expiresAt: time.Now().Add(10 * time.Minute),
		}
		c.bgmMu.Unlock()
	}
	return resp.Bangumi, nil
}
