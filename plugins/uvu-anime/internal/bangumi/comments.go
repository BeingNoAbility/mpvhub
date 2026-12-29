package bangumi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
)

const (
	maxEpisodePages           = 32
	commentCacheTTL           = 5 * time.Minute
	episodeCacheMaxEntries    = 24
	commentsCacheMaxEntries   = 48
	detachedLeaderTimeout     = 25 * time.Second
	episodesPrimaryCap        = 5 * time.Second
	gatewayFallbackAttemptCap = 6 * time.Second
	episodesNextCooldownDur   = 5 * time.Minute
)

type cacheItem[V any] struct {
	val       V
	expiresAt time.Time
	accessSeq int64
}

type inFlightCall[V any] struct {
	done       chan struct{}
	val        V
	err        error
	generation int64
}

// CommentMemoryCache provides TTL + LRU + singleflight caching with a detached leader goroutine
// (so rapid episode switching / caller ctx cancellation never aborts a shared in-flight request)
// and generation-guarded Clear().
type CommentMemoryCache[K comparable, V any] struct {
	mu            sync.Mutex
	ttl           time.Duration
	maxEntries    int
	leaderTimeout time.Duration
	nowFunc       func() time.Time
	entries       map[K]cacheItem[V]
	inFlight      map[K]*inFlightCall[V]
	accessSeq     int64
	generation    int64
}

func NewCommentMemoryCache[K comparable, V any](ttl time.Duration, maxEntries int) *CommentMemoryCache[K, V] {
	if ttl <= 0 {
		ttl = commentCacheTTL
	}
	if maxEntries <= 0 {
		maxEntries = 32
	}
	return &CommentMemoryCache[K, V]{
		ttl:           ttl,
		maxEntries:    maxEntries,
		leaderTimeout: detachedLeaderTimeout,
		nowFunc:       time.Now,
		entries:       make(map[K]cacheItem[V]),
		inFlight:      make(map[K]*inFlightCall[V]),
	}
}

func (c *CommentMemoryCache[K, V]) SetNowFunc(fn func() time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if fn == nil {
		c.nowFunc = time.Now
	} else {
		c.nowFunc = fn
	}
}

func (c *CommentMemoryCache[K, V]) Clear() {
	c.mu.Lock()
	c.generation++
	c.entries = make(map[K]cacheItem[V])
	c.inFlight = make(map[K]*inFlightCall[V])
	c.mu.Unlock()
}

func (c *CommentMemoryCache[K, V]) GetOrLoad(ctx context.Context, key K, loader func(context.Context) (V, error)) (V, error) {
	var zero V
	if err := ctx.Err(); err != nil {
		return zero, err
	}

	c.mu.Lock()
	now := c.nowFunc()
	for k, item := range c.entries {
		if !now.Before(item.expiresAt) {
			delete(c.entries, k)
		}
	}
	if item, ok := c.entries[key]; ok {
		c.accessSeq++
		item.accessSeq = c.accessSeq
		c.entries[key] = item
		val := item.val
		c.mu.Unlock()
		return val, nil
	}
	call, exists := c.inFlight[key]
	if !exists {
		gen := c.generation
		call = &inFlightCall[V]{done: make(chan struct{}), generation: gen}
		c.inFlight[key] = call
		timeout := c.leaderTimeout
		go func() { //nolint:gosec // G118: intentional detached singleflight leader context so one cancelled caller does not abort shared load
			leaderCtx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			val, err := loader(leaderCtx)
			c.mu.Lock()
			call.val = val
			call.err = err
			if c.inFlight[key] == call {
				delete(c.inFlight, key)
			}
			if err == nil && call.generation == c.generation {
				for len(c.entries) >= c.maxEntries {
					var oldestK K
					var oldestSeq int64
					first := true
					for k, it := range c.entries {
						if first || it.accessSeq < oldestSeq {
							oldestK = k
							oldestSeq = it.accessSeq
							first = false
						}
					}
					if first {
						break
					}
					delete(c.entries, oldestK)
				}
				c.accessSeq++
				c.entries[key] = cacheItem[V]{
					val:       val,
					expiresAt: c.nowFunc().Add(c.ttl),
					accessSeq: c.accessSeq,
				}
			}
			close(call.done)
			c.mu.Unlock()
		}()
	}
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-call.done:
		return call.val, call.err
	}
}

type EpisodeRef struct {
	ID           int64
	SubjectID    int64
	Type         int
	Ep           *float64
	Sort         float64
	Name         string
	NameCN       string
	CommentCount int
}

type EpisodeReply struct {
	ID        int64
	Author    string
	CreatedAt int64
	Content   RichText
}

type EpisodeCommentThread struct {
	ID            int64
	Author        string
	CreatedAt     int64
	Content       RichText
	Replies       []EpisodeReply
	ReactionCount int
}

type SubjectReviewSummary struct {
	ID        int64
	BlogID    int64
	Author    string
	Title     string
	Summary   string
	Replies   int
	UpdatedAt int64
}

type ReviewDetail struct {
	BlogID   int64
	Title    string
	Author   string
	Content  RichText
	Comments []EpisodeReply
}

type CommentProvider interface {
	ResolveEpisodes(ctx context.Context, subjectID int64) ([]EpisodeRef, error)
	GetEpisodeComments(ctx context.Context, episodeID int64) ([]EpisodeCommentThread, error)
	GetSubjectReviews(ctx context.Context, subjectID int64, limit int, offset int) ([]SubjectReviewSummary, int, error)
	GetReviewDetail(ctx context.Context, blogID int64) (*ReviewDetail, error)
}

type reviewPageKey struct {
	subjectID int64
	limit     int
	offset    int
}

type reviewPageResult struct {
	items []SubjectReviewSummary
	total int
}

type HTTPCommentClient struct {
	officialBase              string
	nextBase                  string
	imageBase                 string
	fallbackOfficialBase      string
	fallbackNextBase          string
	fallbackImageBase         string
	gatewayMode               bool
	useBuiltInGateway         bool
	gatewayAPIKey             string
	allowInsecure             bool
	httpClient                *http.Client
	episodesPrimaryTimeout    time.Duration
	episodeCache              *CommentMemoryCache[int64, []EpisodeRef]
	commentsCache             *CommentMemoryCache[int64, []EpisodeCommentThread]
	reviewsCache              *CommentMemoryCache[reviewPageKey, reviewPageResult]
	reviewDetailCache         *CommentMemoryCache[int64, *ReviewDetail]
	epNextMu                  sync.Mutex
	episodesNextFallbackUntil time.Time
}

func NewHTTPCommentClient(cfg config.Config) *HTTPCommentClient {
	timeout := time.Duration(cfg.RequestTimeoutMillis) * time.Millisecond
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	officialBase := strings.TrimRight(strings.TrimSpace(cfg.BangumiOfficialBaseURL), "/")
	if officialBase == "" {
		officialBase = config.DefaultBangumiOfficialBase
	}
	nextBase := strings.TrimRight(strings.TrimSpace(cfg.BangumiNextBaseURL), "/")
	if nextBase == "" {
		nextBase = config.DefaultBangumiNextBase
	}
	imageBase := strings.TrimRight(strings.TrimSpace(cfg.BangumiImageBaseURL), "/")
	if imageBase == "" {
		imageBase = config.DefaultBangumiImageBase
	}
	fallbackOfficialBase := officialBase
	fallbackNextBase := nextBase
	fallbackImageBase := imageBase
	isGateway := strings.EqualFold(strings.TrimSpace(cfg.BangumiSourcePreset), "GATEWAY")
	useBuiltInGateway := false
	apiKey := ""
	if isGateway {
		builtInBase := security.BangumiGatewayAPIBaseURL()
		customGwURL := strings.TrimRight(strings.TrimSpace(cfg.BangumiGatewayURL), "/")
		if customGwURL != "" {
			officialBase = customGwURL
			nextBase = customGwURL + "/p1"
			if builtInBase != "" && strings.EqualFold(customGwURL, builtInBase) {
				useBuiltInGateway = true
			}
		} else if builtInBase != "" {
			officialBase = builtInBase
			nextBase = officialBase + "/p1"
			useBuiltInGateway = true
		} else {
			// No custom gateway URL and no built-in official gateway slot: gracefully use OFFICIAL API.
			isGateway = false
		}
		if isGateway {
			apiKey = strings.TrimSpace(cfg.BangumiGatewayAPIKey)
			// Security: ONLY inject built-in GatewayAPIKey for the built-in gateway;
			// NEVER send built-in credentials to a user-configured third-party gateway URL!
			if useBuiltInGateway && apiKey == "" {
				apiKey = security.GatewayAPIKey()
			}
		}
	}
	// Images ALWAYS stay on cfg.BangumiImageBaseURL (https://lain.bgm.tv) to avoid breaking
	// Companion mobile browsers (Sec-Fetch-Dest: image) and preserve Cloudflare free-tier quota.
	return &HTTPCommentClient{
		officialBase:           officialBase,
		nextBase:               nextBase,
		imageBase:              imageBase,
		fallbackOfficialBase:   fallbackOfficialBase,
		fallbackNextBase:       fallbackNextBase,
		fallbackImageBase:      fallbackImageBase,
		gatewayMode:            isGateway,
		useBuiltInGateway:      useBuiltInGateway,
		gatewayAPIKey:          apiKey,
		allowInsecure:          cfg.DanmakuAllowInsecureHTTP,
		httpClient:             config.BuildHTTPClient(timeout, cfg.NetworkProxyURL),
		episodesPrimaryTimeout: episodesPrimaryCap,
		episodeCache:           NewCommentMemoryCache[int64, []EpisodeRef](commentCacheTTL, episodeCacheMaxEntries),
		commentsCache:          NewCommentMemoryCache[int64, []EpisodeCommentThread](commentCacheTTL, commentsCacheMaxEntries),
		reviewsCache:           NewCommentMemoryCache[reviewPageKey, reviewPageResult](commentCacheTTL, episodeCacheMaxEntries),
		reviewDetailCache:      NewCommentMemoryCache[int64, *ReviewDetail](commentCacheTTL, commentsCacheMaxEntries),
	}
}

func (c *HTTPCommentClient) ClearCache() {
	if c.episodeCache != nil {
		c.episodeCache.Clear()
	}
	if c.commentsCache != nil {
		c.commentsCache.Clear()
	}
	if c.reviewsCache != nil {
		c.reviewsCache.Clear()
	}
	if c.reviewDetailCache != nil {
		c.reviewDetailCache.Clear()
	}
}

func (c *HTTPCommentClient) SetFallbackURLsForTest(officialBase, nextBase string) {
	c.fallbackOfficialBase = strings.TrimRight(officialBase, "/")
	c.fallbackNextBase = strings.TrimRight(nextBase, "/")
}

func (c *HTTPCommentClient) SetGatewayBaseURLForTest(url, apiKey string) {
	c.officialBase = strings.TrimRight(url, "/")
	c.nextBase = c.officialBase + "/p1"
	c.gatewayMode = true
	c.gatewayAPIKey = apiKey
}

func (c *HTTPCommentClient) SetEpisodesPrimaryTimeoutForTest(d time.Duration) {
	if d > 0 {
		c.episodesPrimaryTimeout = d
	}
}

type userDTO struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}

func resolveAuthorName(u *userDTO, fallback *userDTO, creatorID int64) string {
	for _, cand := range []*userDTO{u, fallback} {
		if cand != nil {
			if s := strings.TrimSpace(cand.Nickname); s != "" {
				return s
			}
			if s := strings.TrimSpace(cand.Username); s != "" {
				return s
			}
		}
	}
	if creatorID > 0 {
		return fmt.Sprintf("用户#%d", creatorID)
	}
	return "匿名用户"
}

func (c *HTTPCommentClient) getJSON(ctx context.Context, useGatewayAuth bool, fullURL string, limit int64) ([]byte, error) {
	if err := dandan.ValidateEndpointURL(fullURL, c.allowInsecure); err != nil {
		return nil, err
	}
	if useGatewayAuth {
		if err := sharedGatewayGate.AwaitSlot(ctx); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", security.UserAgent())
	if useGatewayAuth && c.gatewayAPIKey != "" {
		req.Header.Set("X-API-Key", c.gatewayAPIKey)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if useGatewayAuth && ctx.Err() == nil {
			sharedGatewayGate.RecordGatewayFailure()
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusTooManyRequests {
		var sec int64
		if useGatewayAuth {
			sec = sharedGatewayGate.RecordRateLimit(resp.Header.Get("Retry-After"))
		} else if parsed, perr := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("Retry-After")), 10, 64); perr == nil && parsed > 0 {
			sec = parsed
		}
		return nil, &RateLimitError{RemainingSec: sec}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if useGatewayAuth {
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				sharedGatewayGate.RecordGatewayAuthFailure()
			} else if resp.StatusCode >= 500 {
				sharedGatewayGate.RecordGatewayFailure()
			}
		}
		return nil, &httpStatusError{statusCode: resp.StatusCode, msg: fmt.Sprintf("bangumi HTTP %d for %s", resp.StatusCode, fullURL)}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if useGatewayAuth && ctx.Err() == nil {
			sharedGatewayGate.RecordGatewayFailure()
		}
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%w (%d bytes)", errBangumiResponseTooLarge, limit)
	}
	if useGatewayAuth {
		sharedGatewayGate.RecordGatewaySuccess()
	}
	return raw, nil
}

func (c *HTTPCommentClient) getWithFallback(ctx context.Context, gatewayURL, officialURL string, limit int64) ([]byte, bool, error) {
	if !c.gatewayMode {
		raw, err := c.getJSON(ctx, false, officialURL, limit)
		return raw, false, err
	}
	if sharedGatewayGate.IsGatewayCircuitOpen() {
		raw, err := c.getJSON(ctx, false, officialURL, limit)
		return raw, true, err
	}
	gwCtx, gwCancel := context.WithTimeout(ctx, gatewayFallbackAttemptCap)
	raw, err := c.getJSON(gwCtx, true, gatewayURL, limit)
	gwTimedOut := gwCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil
	gwCancel()
	if gwTimedOut {
		sharedGatewayGate.RecordGatewayFailure()
	}
	if err != nil && shouldFallbackFromGatewayErr(err) {
		raw, err = c.getJSON(ctx, false, officialURL, limit)
		return raw, true, err
	}
	return raw, false, err
}

func (c *HTTPCommentClient) shouldPreferNextEpisodes() bool {
	c.epNextMu.Lock()
	defer c.epNextMu.Unlock()
	return time.Now().Before(c.episodesNextFallbackUntil)
}

func (c *HTTPCommentClient) markNextEpisodesPreferred() {
	c.epNextMu.Lock()
	c.episodesNextFallbackUntil = time.Now().Add(episodesNextCooldownDur)
	c.epNextMu.Unlock()
}

func (c *HTTPCommentClient) fetchEpisodesPage(loadCtx context.Context, subjectID int64, offset int, preferNext bool) ([]byte, bool, error) {
	offNextURL := fmt.Sprintf("%s/subjects/%d/episodes?limit=100&offset=%d", c.fallbackNextBase, subjectID, offset)
	if !c.gatewayMode {
		offNextURL = fmt.Sprintf("%s/subjects/%d/episodes?limit=100&offset=%d", c.nextBase, subjectID, offset)
	}
	gwNextURL := fmt.Sprintf("%s/subjects/%d/episodes?limit=100&offset=%d", c.nextBase, subjectID, offset)

	if preferNext {
		raw, _, err := c.getWithFallback(loadCtx, gwNextURL, offNextURL, 2*1024*1024)
		return raw, true, err
	}

	offURL := fmt.Sprintf("%s/v0/episodes?subject_id=%d&limit=200&offset=%d", c.fallbackOfficialBase, subjectID, offset)
	if !c.gatewayMode {
		offURL = fmt.Sprintf("%s/v0/episodes?subject_id=%d&limit=200&offset=%d", c.officialBase, subjectID, offset)
	}
	gwURL := fmt.Sprintf("%s/v0/episodes?subject_id=%d&limit=200&offset=%d", c.officialBase, subjectID, offset)

	// Bound primary /v0/episodes attempts so a hanging upstream fails over promptly to /p1/subjects/{id}/episodes.
	primaryCap := c.episodesPrimaryTimeout
	if primaryCap <= 0 {
		primaryCap = episodesPrimaryCap
	}
	var raw []byte
	var err error
	if c.gatewayMode {
		if !sharedGatewayGate.IsGatewayCircuitOpen() {
			gwCtx, gwCancel := context.WithTimeout(loadCtx, primaryCap)
			raw, err = c.getJSON(gwCtx, true, gwURL, 2*1024*1024)
			gwTimedOut := gwCtx.Err() == context.DeadlineExceeded && loadCtx.Err() == nil
			gwCancel()
			if gwTimedOut {
				sharedGatewayGate.RecordGatewayFailure()
			}
			if err == nil {
				return raw, false, nil
			}
			if !shouldFallbackFromGatewayErr(err) {
				return nil, false, err
			}
		}
		offCtx, offCancel := context.WithTimeout(loadCtx, primaryCap)
		raw, err = c.getJSON(offCtx, false, offURL, 2*1024*1024)
		offCancel()
		if err == nil {
			return raw, false, nil
		}
	} else {
		offCtx, offCancel := context.WithTimeout(loadCtx, primaryCap)
		raw, err = c.getJSON(offCtx, false, offURL, 2*1024*1024)
		offCancel()
		if err == nil {
			return raw, false, nil
		}
	}

	// Final resilient fallback: Bangumi Next API /p1/subjects/{id}/episodes
	if loadCtx.Err() == nil && offNextURL != "" {
		if nextRaw, _, nerr := c.getWithFallback(loadCtx, gwNextURL, offNextURL, 2*1024*1024); nerr == nil {
			c.markNextEpisodesPreferred()
			return nextRaw, true, nil
		}
	}
	return nil, false, err
}

type episodeItemDTO struct {
	ID          int64    `json:"id"`
	SubjectID   int64    `json:"subject_id"`
	SubjectIDCC int64    `json:"subjectID"`
	Type        int      `json:"type"`
	Ep          *float64 `json:"ep"`
	Sort        float64  `json:"sort"`
	Name        string   `json:"name"`
	NameCN      string   `json:"name_cn"`
	NameCNCC    string   `json:"nameCN"`
	Comment     int      `json:"comment"`
}

func decodeEpisodeItem(ep episodeItemDTO, subjectID int64, usedNext bool, regularSeq *int) (EpisodeRef, bool, error) {
	epSubjID := ep.SubjectID
	if epSubjID == 0 {
		epSubjID = ep.SubjectIDCC
	}
	if epSubjID != 0 && epSubjID != subjectID {
		return EpisodeRef{}, false, fmt.Errorf("episode subject mismatch: %d != %d", epSubjID, subjectID)
	}
	nameCN := ep.NameCN
	if nameCN == "" {
		nameCN = ep.NameCNCC
	}
	epVal := ep.Ep
	isRegularInt := ep.Type == 0 && ep.Sort >= 1 && ep.Sort == math.Floor(ep.Sort)
	if isRegularInt {
		*regularSeq++
		if epVal != nil && int(math.Floor(*epVal)) > *regularSeq {
			*regularSeq = int(math.Floor(*epVal))
		}
	}
	if usedNext && epVal == nil && isRegularInt {
		v := float64(*regularSeq)
		epVal = &v
	}
	if ep.ID <= 0 {
		return EpisodeRef{}, false, nil
	}
	return EpisodeRef{
		ID:           ep.ID,
		SubjectID:    subjectID,
		Type:         ep.Type,
		Ep:           epVal,
		Sort:         ep.Sort,
		Name:         ep.Name,
		NameCN:       nameCN,
		CommentCount: ep.Comment,
	}, true, nil
}

func parseEpisodesPage(raw []byte, subjectID int64, usedNext bool, regularSeq *int) ([]EpisodeRef, int, int, error) {
	var dto struct {
		Data  []episodeItemDTO `json:"data"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(raw, &dto); err != nil {
		return nil, 0, 0, err
	}
	refs := make([]EpisodeRef, 0, len(dto.Data))
	for _, ep := range dto.Data {
		ref, ok, err := decodeEpisodeItem(ep, subjectID, usedNext, regularSeq)
		if err != nil {
			return nil, 0, 0, err
		}
		if ok {
			refs = append(refs, ref)
		}
	}
	return refs, len(dto.Data), dto.Total, nil
}

func (c *HTTPCommentClient) ResolveEpisodes(ctx context.Context, subjectID int64) ([]EpisodeRef, error) {
	if subjectID <= 0 {
		return nil, nil
	}
	return c.episodeCache.GetOrLoad(ctx, subjectID, func(loadCtx context.Context) ([]EpisodeRef, error) {
		var out []EpisodeRef
		offset := 0
		preferNext := c.shouldPreferNextEpisodes()
		regularSeq := 0
		for page := 0; page < maxEpisodePages; page++ {
			raw, usedNext, err := c.fetchEpisodesPage(loadCtx, subjectID, offset, preferNext)
			if err != nil {
				return nil, err
			}
			if usedNext {
				preferNext = true
			}
			refs, rawCount, total, err := parseEpisodesPage(raw, subjectID, usedNext, &regularSeq)
			if err != nil {
				return nil, err
			}
			out = append(out, refs...)
			if rawCount == 0 || offset+rawCount >= total {
				break
			}
			offset += rawCount
		}
		return out, nil
	})
}

func (c *HTTPCommentClient) GetEpisodeComments(ctx context.Context, episodeID int64) ([]EpisodeCommentThread, error) {
	if episodeID <= 0 {
		return nil, nil
	}
	return c.commentsCache.GetOrLoad(ctx, episodeID, func(loadCtx context.Context) ([]EpisodeCommentThread, error) {
		offURL := fmt.Sprintf("%s/episodes/%d/comments", c.fallbackNextBase, episodeID)
		if !c.gatewayMode {
			offURL = fmt.Sprintf("%s/episodes/%d/comments", c.nextBase, episodeID)
		}
		gwURL := fmt.Sprintf("%s/episodes/%d/comments", c.nextBase, episodeID)
		raw, usedFallback, err := c.getWithFallback(loadCtx, gwURL, offURL, 4*1024*1024)
		if err != nil {
			return nil, err
		}
		imgBase := c.imageBase
		if usedFallback {
			imgBase = c.fallbackImageBase
		}
		var dtos []struct {
			ID        int64    `json:"id"`
			MainID    int64    `json:"mainID"`
			CreatorID int64    `json:"creatorID"`
			CreatedAt int64    `json:"createdAt"`
			Content   string   `json:"content"`
			User      *userDTO `json:"user"`
			Creator   *userDTO `json:"creator"`
			Replies   []struct {
				ID        int64    `json:"id"`
				MainID    int64    `json:"mainID"`
				CreatorID int64    `json:"creatorID"`
				CreatedAt int64    `json:"createdAt"`
				Content   string   `json:"content"`
				User      *userDTO `json:"user"`
				Creator   *userDTO `json:"creator"`
			} `json:"replies"`
			Reactions []struct {
				Users []json.RawMessage `json:"users"`
			} `json:"reactions"`
		}
		if err := json.Unmarshal(raw, &dtos); err != nil {
			return nil, err
		}
		out := make([]EpisodeCommentThread, 0, len(dtos))
		seen := make(map[int64]bool, len(dtos))
		for _, item := range dtos {
			if item.ID <= 0 || seen[item.ID] {
				continue
			}
			if item.MainID != 0 && item.MainID != episodeID {
				return nil, fmt.Errorf("comment mainID mismatch: %d != %d", item.MainID, episodeID)
			}
			seen[item.ID] = true
			var replies []EpisodeReply
			for _, r := range item.Replies {
				if r.ID <= 0 {
					continue
				}
				replies = append(replies, EpisodeReply{
					ID:        r.ID,
					Author:    resolveAuthorName(r.User, r.Creator, r.CreatorID),
					CreatedAt: r.CreatedAt,
					Content:   ParseBBCode(r.Content, imgBase),
				})
			}
			reactCount := 0
			for _, rx := range item.Reactions {
				reactCount += len(rx.Users)
			}
			out = append(out, EpisodeCommentThread{
				ID:            item.ID,
				Author:        resolveAuthorName(item.User, item.Creator, item.CreatorID),
				CreatedAt:     item.CreatedAt,
				Content:       ParseBBCode(item.Content, imgBase),
				Replies:       replies,
				ReactionCount: reactCount,
			})
		}
		return out, nil
	})
}

func (c *HTTPCommentClient) GetSubjectReviews(ctx context.Context, subjectID int64, limit int, offset int) ([]SubjectReviewSummary, int, error) {
	if subjectID <= 0 {
		return nil, 0, nil
	}
	if limit <= 0 || limit > 20 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	res, err := c.reviewsCache.GetOrLoad(ctx, reviewPageKey{subjectID: subjectID, limit: limit, offset: offset}, func(loadCtx context.Context) (reviewPageResult, error) {
		offURL := fmt.Sprintf("%s/subjects/%d/reviews?limit=%d&offset=%d", c.fallbackNextBase, subjectID, limit, offset)
		if !c.gatewayMode {
			offURL = fmt.Sprintf("%s/subjects/%d/reviews?limit=%d&offset=%d", c.nextBase, subjectID, limit, offset)
		}
		gwURL := fmt.Sprintf("%s/subjects/%d/reviews?limit=%d&offset=%d", c.nextBase, subjectID, limit, offset)
		raw, _, err := c.getWithFallback(loadCtx, gwURL, offURL, 2*1024*1024)
		if err != nil {
			return reviewPageResult{}, err
		}
		var dto struct {
			Data []struct {
				ID    int64    `json:"id"`
				User  *userDTO `json:"user"`
				Entry *struct {
					ID        int64  `json:"id"`
					UID       int64  `json:"uid"`
					Title     string `json:"title"`
					Summary   string `json:"summary"`
					Replies   int    `json:"replies"`
					UpdatedAt int64  `json:"updatedAt"`
				} `json:"entry"`
			} `json:"data"`
			Total int `json:"total"`
		}
		if err := json.Unmarshal(raw, &dto); err != nil {
			return reviewPageResult{}, err
		}
		var out []SubjectReviewSummary
		for _, r := range dto.Data {
			if r.Entry == nil || r.Entry.ID <= 0 {
				continue
			}
			out = append(out, SubjectReviewSummary{
				ID:        r.ID,
				BlogID:    r.Entry.ID,
				Author:    resolveAuthorName(r.User, nil, r.Entry.UID),
				Title:     r.Entry.Title,
				Summary:   r.Entry.Summary,
				Replies:   r.Entry.Replies,
				UpdatedAt: r.Entry.UpdatedAt,
			})
		}
		return reviewPageResult{items: out, total: dto.Total}, nil
	})
	if err != nil {
		return nil, 0, err
	}
	itemsCopy := append([]SubjectReviewSummary(nil), res.items...)
	return itemsCopy, res.total, nil
}

func (c *HTTPCommentClient) GetReviewDetail(ctx context.Context, blogID int64) (*ReviewDetail, error) {
	if blogID <= 0 {
		return nil, nil
	}
	return c.reviewDetailCache.GetOrLoad(ctx, blogID, func(loadCtx context.Context) (*ReviewDetail, error) {
		offURL := fmt.Sprintf("%s/blogs/%d", c.fallbackNextBase, blogID)
		if !c.gatewayMode {
			offURL = fmt.Sprintf("%s/blogs/%d", c.nextBase, blogID)
		}
		gwURL := fmt.Sprintf("%s/blogs/%d", c.nextBase, blogID)
		raw, usedFallback, err := c.getWithFallback(loadCtx, gwURL, offURL, 2*1024*1024)
		if err != nil {
			return nil, err
		}
		imgBase := c.imageBase
		if usedFallback {
			imgBase = c.fallbackImageBase
		}
		var dto struct {
			ID      int64    `json:"id"`
			UID     int64    `json:"uid"`
			User    *userDTO `json:"user"`
			Title   string   `json:"title"`
			Content string   `json:"content"`
		}
		if err := json.Unmarshal(raw, &dto); err != nil {
			return nil, err
		}
		var replies []EpisodeReply
		offCommentsURL := fmt.Sprintf("%s/blogs/%d/comments", c.fallbackNextBase, blogID)
		if !c.gatewayMode {
			offCommentsURL = fmt.Sprintf("%s/blogs/%d/comments", c.nextBase, blogID)
		}
		gwCommentsURL := fmt.Sprintf("%s/blogs/%d/comments", c.nextBase, blogID)
		commentsRaw, _, cerr := c.getWithFallback(loadCtx, gwCommentsURL, offCommentsURL, 2*1024*1024)
		if cerr == nil {
			var cdtos []struct {
				ID        int64    `json:"id"`
				CreatorID int64    `json:"creatorID"`
				CreatedAt int64    `json:"createdAt"`
				Content   string   `json:"content"`
				User      *userDTO `json:"user"`
				Creator   *userDTO `json:"creator"`
			}
			if json.Unmarshal(commentsRaw, &cdtos) == nil {
				for _, cd := range cdtos {
					if cd.ID > 0 {
						replies = append(replies, EpisodeReply{
							ID:        cd.ID,
							Author:    resolveAuthorName(cd.User, cd.Creator, cd.CreatorID),
							CreatedAt: cd.CreatedAt,
							Content:   ParseBBCode(cd.Content, imgBase),
						})
					}
				}
			}
		}
		return &ReviewDetail{
			BlogID:   dto.ID,
			Title:    dto.Title,
			Author:   resolveAuthorName(dto.User, nil, dto.UID),
			Content:  ParseBBCode(dto.Content, imgBase),
			Comments: replies,
		}, nil
	})
}
