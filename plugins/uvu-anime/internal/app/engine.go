package app

import (
	"context"
	"math"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvguard"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/danmaku"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
)

type RenderMode string

const (
	RenderModeDisabled     RenderMode = "disabled"
	RenderModeSubAdd       RenderMode = "sub-add"
	RenderModeSecondarySub RenderMode = "secondary-sub"
	RenderModeOSDPos       RenderMode = "osd-pos"

	tickIntervalActive   = 16 * time.Millisecond
	tickIntervalDebounce = 50 * time.Millisecond
	tickIntervalIdle     = 250 * time.Millisecond
	offsetDebounceWindow = 180 * time.Millisecond
)

type TrackItem struct {
	ID               int64  `json:"id"`
	Type             string `json:"type"`
	Selected         bool   `json:"selected"`
	MainSelection    *int64 `json:"main-selection"`
	External         bool   `json:"external"`
	ExternalFilename string `json:"external-filename"`
	Title            string `json:"title"`
}

type OSDDimensions struct {
	W int `json:"w"`
	H int `json:"h"`
}

type DebugSnapshot struct {
	PID                   int      `json:"pid"`
	Path                  string   `json:"path"`
	RenderMode            string   `json:"renderMode"`
	PrimarySid            string   `json:"primarySid"`
	SecondarySid          string   `json:"secondarySid"`
	SecondarySubSupported bool     `json:"secondarySubSupported"`
	DanmakuSid            int64    `json:"danmakuSid"`
	DanmakuEnabled        bool     `json:"danmakuEnabled"`
	DanmakuCount          int      `json:"danmakuCount"`
	VisibleDanmakuCount   int      `json:"visibleDanmakuCount"`
	OSDWidth              int      `json:"osdWidth"`
	OSDHeight             int      `json:"osdHeight"`
	VideoAspect           float64  `json:"videoAspect,omitempty"`
	Paused                bool     `json:"paused"`
	TimePos               float64  `json:"timePos"`
	OffsetSec             float64  `json:"offsetSec"`
	MatchTitle            string   `json:"matchTitle"`
	MatchMethod           string   `json:"matchMethod"`
	BangumiSubjectID      int64    `json:"bangumiSubjectId"`
	BangumiEpisodeID      int64    `json:"bangumiEpisodeId"`
	BangumiConflict       bool     `json:"bangumiConflict"`
	HUDMode               string   `json:"hudMode"`
	HUDTab                string   `json:"hudTab"`
	HUDSortMode           string   `json:"hudSortMode,omitempty"`
	HUDTarget             string   `json:"hudTarget,omitempty"`
	HUDThreadDetail       bool     `json:"hudThreadDetail,omitempty"`
	HUDPage               int      `json:"hudPage"`
	HUDTotalItems         int      `json:"hudTotalItems"`
	HUDSelectedIdx        int      `json:"hudSelectedIdx"`
	HUDSpoilerRevealed    bool     `json:"hudSpoilerRevealed"`
	HUDVisibleLines       []string `json:"hudVisibleLines"`
	CandidateCount        int      `json:"candidateCount"`
	CustomPromptActive    bool     `json:"customPromptActive"`
	LastTickSeq           int64    `json:"lastTickSeq"`
}

// DecideRenderMode implements 3-tier non-destructive desktop mpv routing:
//  1. RenderModeSubAdd: NO primary subtitle (sid == no) AND sub-visibility == true;
//  2. RenderModeSecondarySub: primary subtitle active, mpv >= 0.39 (secondary-sub-ass-override supported),
//     sub-visibility && secondary-sub-visibility == true, and user has NOT selected a secondary subtitle;
//  3. RenderModeOSDPos: mpv 0.37, user occupies secondary-sid, or subtitle visibility hides sub tracks.
func DecideRenderMode(
	danmakuEnabled bool,
	hasActivePrimarySub bool,
	subVisibility bool,
	secondarySubSupported bool,
	secondarySubVisibility bool,
	hasUserSecondarySub bool,
) RenderMode {
	if !danmakuEnabled {
		return RenderModeDisabled
	}
	if !hasActivePrimarySub && subVisibility {
		return RenderModeSubAdd
	}
	if hasActivePrimarySub && secondarySubSupported && subVisibility && secondarySubVisibility && !hasUserSecondarySub {
		return RenderModeSecondarySub
	}
	return RenderModeOSDPos
}

type asyncMsg struct {
	gen int64
	fn  func()
}

type serviceBundle struct {
	dandan   *dandan.Client
	catalog  bangumi.Catalog
	comments bangumi.CommentProvider
	cache    *bangumi.LocalCache
	resolver *bangumi.StandaloneResolver
}

func newServiceBundle(cfg config.Config, reuseCache *bangumi.LocalCache) *serviceBundle {
	dandanClient := dandan.NewClient(cfg)
	catalog := bangumi.NewHTTPCatalog(cfg)
	comments := bangumi.NewHTTPCommentClient(cfg)
	cache := reuseCache
	if cache == nil {
		cache = bangumi.NewLocalCache(cfg.CacheDir)
	}
	resolver := bangumi.NewStandaloneResolver(catalog, comments, cache)
	return &serviceBundle{
		dandan:   dandanClient,
		catalog:  catalog,
		comments: comments,
		cache:    cache,
		resolver: resolver,
	}
}

func serviceConfigChanged(a, b config.Config) bool {
	return a.NetworkProxyURL != b.NetworkProxyURL ||
		a.RequestTimeoutMillis != b.RequestTimeoutMillis ||
		a.DanmakuAllowInsecureHTTP != b.DanmakuAllowInsecureHTTP ||
		a.DandanplayUseProxy != b.DandanplayUseProxy ||
		a.DandanplayBaseURL != b.DandanplayBaseURL ||
		a.DandanplayProxyURL != b.DandanplayProxyURL ||
		a.DandanplayProxyAPIKey != b.DandanplayProxyAPIKey ||
		a.DandanplayAppID != b.DandanplayAppID ||
		a.DandanplayAppSecret != b.DandanplayAppSecret ||
		a.DanmakuChConvert != b.DanmakuChConvert ||
		a.DanmakuDiskCacheEnabled != b.DanmakuDiskCacheEnabled ||
		a.CacheDir != b.CacheDir ||
		a.BangumiSourcePreset != b.BangumiSourcePreset ||
		a.BangumiGatewayURL != b.BangumiGatewayURL ||
		a.BangumiGatewayAPIKey != b.BangumiGatewayAPIKey ||
		a.BangumiOfficialBaseURL != b.BangumiOfficialBaseURL ||
		a.BangumiNextBaseURL != b.BangumiNextBaseURL ||
		a.BangumiImageBaseURL != b.BangumiImageBaseURL
}

func dataSourceCredentialsChanged(a, b config.Config) bool {
	return a.NetworkProxyURL != b.NetworkProxyURL ||
		a.DanmakuAllowInsecureHTTP != b.DanmakuAllowInsecureHTTP ||
		a.DandanplayUseProxy != b.DandanplayUseProxy ||
		a.DandanplayBaseURL != b.DandanplayBaseURL ||
		a.DandanplayProxyURL != b.DandanplayProxyURL ||
		a.DandanplayProxyAPIKey != b.DandanplayProxyAPIKey ||
		a.DandanplayAppID != b.DandanplayAppID ||
		a.DandanplayAppSecret != b.DandanplayAppSecret ||
		a.LocalBiliXmlSidecar != b.LocalBiliXmlSidecar ||
		a.BangumiSourcePreset != b.BangumiSourcePreset ||
		a.BangumiGatewayURL != b.BangumiGatewayURL ||
		a.BangumiGatewayAPIKey != b.BangumiGatewayAPIKey ||
		a.BangumiOfficialBaseURL != b.BangumiOfficialBaseURL ||
		a.BangumiNextBaseURL != b.BangumiNextBaseURL
}

type Engine struct {
	offline           bool
	offlineMu         sync.Mutex
	locale            string
	explicitUvuLocale bool
	cfg               config.Config
	ipc               *mpvipc.Client
	propGuard         *mpvguard.PropertyGuard
	services          atomic.Pointer[serviceBundle]
	servicesCfg       config.Config

	asyncCh            chan asyncMsg
	runCtx             context.Context
	stoppedCh          chan struct{}
	stoppedOnce        sync.Once
	observerMu         sync.RWMutex
	stateObserver      func(event string)
	latestExtState     atomic.Pointer[ExtensionStateSnapshot]
	fileGen            int64
	fileCtx            context.Context
	fileCancel         context.CancelFunc
	manualDanmakuEpoch int64
	manualAttrEpoch    int64
	searchEpoch        int64

	// Playback state
	currentPath            string
	mediaTitle             string
	mediaTitleRetried      bool
	cacheKey               string
	fileTransitioning      bool
	tracks                 []TrackItem
	hasKnownTrackList      bool
	rawSid                 string
	rawSecondarySid        string
	subVisibility          bool
	secondarySubVisibility bool
	secondarySubSupported  bool
	paused                 bool
	pausedByCommentsHUD    bool
	speed                  float64
	volume                 float64
	durationSec            float64
	anchorTimeSec          float64
	anchorWall             time.Time
	osdW                   int
	osdH                   int
	videoAspect            float64
	lastAssPlayResX        int

	// Danmaku state
	entries          []dandan.CommentEntry
	prepared         []danmaku.PreparedDanmaku
	preparedW        int
	preparedH        int
	renderMode       RenderMode
	danmakuSid       int64
	tempAssPath      string
	assDirty         bool
	offsetRebuildAt  time.Time
	sessionOffsetSec float64
	officialShiftSec float64
	matchTitle       string
	matchMethod      string
	dandanAnimeTitle string
	dandanAnimeID    int64
	dandanEpisodeID  int64
	dandanBangumiURL string
	visibleDmCount   int
	lastOsdSentData  string
	lastCmdSeq       int64
	tickSeq          atomic.Int64

	// HUD & Bangumi state
	hudMode            osd.HUDMode
	rawThreads         []bangumi.EpisodeCommentThread
	commentsState      osd.CommentsState
	reviewsLoadingMore bool
	searchState        osd.ManualSearchState
	toastText          string
	toastUntil         time.Time
	lastDebugJSON      string
	lastDebugPush      time.Time
	lastHudModeStr     string
}

func NewEngine(cfg config.Config, client *mpvipc.Client) *Engine {
	eng := &Engine{
		cfg:                    cfg,
		servicesCfg:            cfg,
		ipc:                    client,
		propGuard:              mpvguard.NewPropertyGuard(),
		asyncCh:                make(chan asyncMsg, 64),
		stoppedCh:              make(chan struct{}),
		rawSecondarySid:        "no",
		subVisibility:          true,
		secondarySubVisibility: true,
		speed:                  1.0,
		volume:                 100.0,
		anchorWall:             time.Now(),
		osdW:                   danmaku.CanonicalPlayResX,
		osdH:                   danmaku.CanonicalPlayResY,
		renderMode:             RenderModeDisabled,
		sessionOffsetSec:       config.ClampOffsetSec(cfg.DanmakuOffsetSec),
		hudMode:                osd.HUDNone,
		commentsState:          osd.CommentsState{Tab: osd.TabEpisodeComments, SortMode: osd.SortDefault, FontName: cfg.HUDFontName},
		searchState:            osd.ManualSearchState{Target: osd.SearchTargetDanmaku, FontName: cfg.HUDFontName},
	}
	eng.services.Store(newServiceBundle(cfg, nil))
	initSt := eng.buildLiveStateLocked().ToExtensionState()
	eng.latestExtState.Store(&initSt)
	return eng
}

// NewOfflineEngine constructs a lightweight, zero-mpv-IPC Engine for Studio's --admin-only
// offline settings mode (supports schema, validate, reload, test_connection, clear_cache).
func NewOfflineEngine(cfg config.Config) *Engine {
	eng := &Engine{
		offline:          true,
		cfg:              cfg,
		servicesCfg:      cfg,
		stoppedCh:        make(chan struct{}),
		renderMode:       RenderModeDisabled,
		sessionOffsetSec: config.ClampOffsetSec(cfg.DanmakuOffsetSec),
		hudMode:          osd.HUDNone,
	}
	eng.services.Store(newServiceBundle(cfg, nil))
	initSt := eng.buildLiveStateLocked().ToExtensionState()
	eng.latestExtState.Store(&initSt)
	return eng
}

func (e *Engine) IsOffline() bool {
	return e != nil && e.offline
}

func (e *Engine) isZh() bool {
	return isZhLocale(e.locale)
}

func (e *Engine) svc() *serviceBundle {
	return e.services.Load()
}

func (e *Engine) SetStateObserver(fn func(event string)) {
	e.observerMu.Lock()
	e.stateObserver = fn
	e.observerMu.Unlock()
}

// LatestExtensionState returns the most recently published ExtensionStateSnapshot without
// blocking on the Engine event loop (safe to call from SetStateObserver callbacks).
func (e *Engine) LatestExtensionState() ExtensionStateSnapshot {
	if snap := e.latestExtState.Load(); snap != nil {
		return *snap
	}
	return ExtensionStateSnapshot{}
}

func (e *Engine) notifyObserver(event string) {
	extSt := e.buildLiveStateLocked().ToExtensionState()
	e.latestExtState.Store(&extSt)
	e.observerMu.RLock()
	fn := e.stateObserver
	e.observerMu.RUnlock()
	if fn != nil {
		fn(event)
	}
}

func (e *Engine) markStopped() {
	e.stoppedOnce.Do(func() {
		close(e.stoppedCh)
	})
}

func (e *Engine) effectiveDanmakuConfig() config.Config {
	cfg := e.cfg
	cfg.DanmakuOffsetSec = config.ClampOffsetSec(e.sessionOffsetSec)
	return cfg
}

func (e *Engine) activeFileCtx(fallback context.Context) context.Context {
	if e.fileCtx != nil {
		return e.fileCtx
	}
	return fallback
}

func (e *Engine) cancelActiveFile() {
	if e.fileCancel != nil {
		e.fileCancel()
		e.fileCancel = nil
	}
	e.fileCtx = nil
}

func (e *Engine) sendAsync(ctx context.Context, msg asyncMsg) {
	if e.offline || e.ipc == nil || ctx.Err() != nil {
		return
	}
	select {
	case e.asyncCh <- msg:
	case <-ctx.Done():
	case <-e.ipc.Done():
	}
}

func (e *Engine) hasActiveScrollDanmaku() bool {
	if len(e.prepared) == 0 || !e.cfg.DanmakuEnabled || !e.cfg.DanmakuShowScroll {
		return false
	}
	effectiveTime := e.currentVideoTime() - e.sessionOffsetSec
	lookahead := 0.5 * math.Max(1.0, e.speed)
	endIdx := sort.Search(len(e.prepared), func(i int) bool {
		return e.prepared[i].Entry.TimeSec > effectiveTime+lookahead
	})
	maxWindow := e.cfg.DanmakuDurationSec
	if maxWindow < 6.0 {
		maxWindow = 6.0
	}
	startThreshold := effectiveTime - maxWindow - 0.5
	for i := endIdx - 1; i >= 0; i-- {
		dm := e.prepared[i]
		if dm.Entry.TimeSec < startThreshold {
			break
		}
		if dm.Entry.Mode != dandan.ModeScroll {
			continue
		}
		if effectiveTime >= dm.Entry.TimeSec-lookahead && effectiveTime <= dm.Entry.TimeSec+dm.DurationSec+0.25 {
			return true
		}
	}
	return false
}

func (e *Engine) desiredTickInterval() time.Duration {
	if e.renderMode == RenderModeOSDPos && !e.paused && e.hasActiveScrollDanmaku() {
		return tickIntervalActive
	}
	if !e.offsetRebuildAt.IsZero() {
		return tickIntervalDebounce
	}
	return tickIntervalIdle
}

func (e *Engine) Run(ctx context.Context) error {
	e.runCtx = ctx
	defer e.markStopped()
	defer e.cleanupTempAss()
	defer e.cancelActiveFile()

	props := []string{
		"path",
		"pause",
		"time-pos",
		"duration",
		"speed",
		"volume",
		"sid",
		"sub-visibility",
		"osd-dimensions",
		"track-list",
		"user-data/uvu-cmd",
		"secondary-sid",
		"secondary-sub-visibility",
		"video-params/aspect",
		"media-title",
		"user-data/uvu-locale",
		"user-data/mpvhub-locale",
	}
	optionalProps := map[string]bool{
		"duration":                 true,
		"volume":                   true,
		"secondary-sid":            true,
		"secondary-sub-visibility": true,
		"video-params/aspect":      true,
		"media-title":              true,
		"user-data/uvu-locale":     true,
		"user-data/mpvhub-locale":  true,
	}
	for i, p := range props {
		if err := e.ipc.ObserveProperty(ctx, int64(i+1), p); err != nil {
			if optionalProps[p] {
				continue
			}
			return err
		}
	}

	e.syncInitialProperties(ctx)
	e.syncDebugState(ctx, true)

	curInterval := e.desiredTickInterval()
	frameTicker := time.NewTicker(curInterval)
	defer frameTicker.Stop()

	updateTicker := func() {
		next := e.desiredTickInterval()
		if next != curInterval {
			curInterval = next
			frameTicker.Reset(next)
		}
	}

	for {
		select {
		case <-ctx.Done():
			e.shutdownCleanup()
			return nil
		case <-e.ipc.Done():
			e.cleanupTempAss()
			return nil
		case ev := <-e.ipc.Events():
			e.handleIPCEvent(ctx, ev)
			updateTicker()
		case msg := <-e.asyncCh:
			if msg.gen == e.fileGen || msg.gen == 0 {
				msg.fn()
				e.syncDebugState(ctx, false)
				updateTicker()
			}
		case <-frameTicker.C:
			if !e.offsetRebuildAt.IsZero() && !time.Now().Before(e.offsetRebuildAt) {
				e.offsetRebuildAt = time.Time{}
				if e.assDirty {
					e.refreshRenderMode(ctx)
					e.syncDebugState(ctx, true)
				}
			}
			if !e.toastTextEmptyAndExpired() && time.Now().After(e.toastUntil) {
				e.toastText = ""
				_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDToast)
			}
			if e.renderMode == RenderModeOSDPos && !e.paused {
				e.renderDanmakuOSDFrame(ctx)
			}
			if e.cfg.DebugState && time.Since(e.lastDebugPush) >= 250*time.Millisecond {
				e.syncDebugState(ctx, false)
			}
			updateTicker()
		}
	}
}

func (e *Engine) toastTextEmptyAndExpired() bool {
	return e.toastText == ""
}

func (e *Engine) shutdownCleanup() {
	cctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	e.restoreSubAssOverride(cctx)
	e.restoreSecondaryAssOverride(cctx)
	if e.danmakuSid > 0 {
		_, _ = e.ipc.Command(cctx, []any{"sub-remove", e.danmakuSid})
	}
	_ = e.ipc.RemoveOSDOverlay(cctx, osd.OverlayIDDanmaku)
	_ = e.ipc.RemoveOSDOverlay(cctx, osd.OverlayIDHud)
	_ = e.ipc.RemoveOSDOverlay(cctx, osd.OverlayIDToast)
	e.cleanupTempAss()
}

func (e *Engine) cleanupTempAss() {
	if e.tempAssPath != "" {
		_ = os.Remove(e.tempAssPath)
		e.tempAssPath = ""
	}
}
