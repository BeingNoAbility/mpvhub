package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
)

// ErrOfflineAdminOnly is returned when a playback-dependent RPC is called in --admin-only mode.
var ErrOfflineAdminOnly = errors.New("unavailable in offline admin-only mode")

// SecretFieldState reports write-only credential status without ever exposing plaintext values.
type SecretFieldState struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source,omitempty"`     // "file" | "env"
	MaskedHint string `json:"maskedHint,omitempty"` // e.g. "••••abcd"
}

// MaskSecretHint returns a short non-reversible tail hint for display only.
func MaskSecretHint(val string) string {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= 4 {
		return "••••"
	}
	return "••••" + string(runes[len(runes)-4:])
}

type secretKeyDef struct {
	jsonKey string
	envKey  string
	get     func(c config.Config) string
	set     func(c *config.Config, v string)
}

var secretKeyDefs = []secretKeyDef{
	{
		jsonKey: "dandanplayAppSecret",
		envKey:  "UVU_DANDANPLAY_APP_SECRET",
		get:     func(c config.Config) string { return c.DandanplayAppSecret },
		set:     func(c *config.Config, v string) { c.DandanplayAppSecret = v },
	},
	{
		jsonKey: "dandanplayProxyApiKey",
		envKey:  "UVU_DANDANPLAY_PROXY_API_KEY",
		get:     func(c config.Config) string { return c.DandanplayProxyAPIKey },
		set:     func(c *config.Config, v string) { c.DandanplayProxyAPIKey = v },
	},
	{
		jsonKey: "bangumiGatewayApiKey",
		envKey:  "UVU_BANGUMI_GATEWAY_API_KEY",
		get:     func(c config.Config) string { return c.BangumiGatewayAPIKey },
		set:     func(c *config.Config, v string) { c.BangumiGatewayAPIKey = v },
	},
}

// BuildSecretState reports configured status, source ("env" vs "file"), and maskedHint for all secret keys.
func BuildSecretState(cfg config.Config) map[string]SecretFieldState {
	out := make(map[string]SecretFieldState, len(secretKeyDefs))
	for _, def := range secretKeyDefs {
		if envVal := strings.TrimSpace(os.Getenv(def.envKey)); envVal != "" {
			out[def.jsonKey] = SecretFieldState{
				Configured: true,
				Source:     "env",
				MaskedHint: MaskSecretHint(envVal),
			}
			continue
		}
		if fileVal := strings.TrimSpace(def.get(cfg)); fileVal != "" {
			out[def.jsonKey] = SecretFieldState{
				Configured: true,
				Source:     "file",
				MaskedHint: MaskSecretHint(fileVal),
			}
			continue
		}
		out[def.jsonKey] = SecretFieldState{Configured: false}
	}
	return out
}

// LiveStateSnapshot is the internal sanitized live state of a 1:1 playback instance.
type LiveStateSnapshot struct {
	DisplayName         string        `json:"displayName"`
	MediaTitle          string        `json:"mediaTitle"`
	SanitizedPath       string        `json:"sanitizedPath,omitempty"`
	RenderMode          string        `json:"renderMode"`
	DanmakuEnabled      bool          `json:"danmakuEnabled"`
	DanmakuCount        int           `json:"danmakuCount"`
	OffsetSec           float64       `json:"offsetSec"`
	MatchTitle          string        `json:"matchTitle"`
	MatchMethod         string        `json:"matchMethod"`
	BangumiSubjectID    int64         `json:"bangumiSubjectId"`
	BangumiSubjectTitle string        `json:"bangumiSubjectTitle"`
	BangumiEpisodeID    int64         `json:"bangumiEpisodeId"`
	BangumiEpisodeTitle string        `json:"bangumiEpisodeTitle"`
	BangumiEpisodeSort  *int          `json:"bangumiEpisodeSort,omitempty"`
	BangumiConflict     bool          `json:"bangumiConflict"`
	BangumiLoading      bool          `json:"bangumiLoading"`
	Config              config.Config `json:"-"`
}

// ExtensionStateSnapshot is the frozen ext-v1 Companion state owned strictly by this plugin
// (window playback/transport state is owned directly by Studio via mpvSocket).
type ExtensionStateSnapshot struct {
	RenderMode          string  `json:"renderMode"`
	DanmakuEnabled      bool    `json:"danmakuEnabled"`
	DanmakuCount        int     `json:"danmakuCount"`
	DanmakuOpacity      float64 `json:"danmakuOpacity"`
	DanmakuFontSize     float64 `json:"danmakuFontSize"`
	OffsetSec           float64 `json:"offsetSec"`
	MatchTitle          string  `json:"matchTitle"`
	MatchMethod         string  `json:"matchMethod,omitempty"`
	BangumiSubjectID    string  `json:"bangumiSubjectId,omitempty"`
	BangumiSubjectTitle string  `json:"bangumiSubjectTitle,omitempty"`
	BangumiEpisodeID    string  `json:"bangumiEpisodeId,omitempty"`
	BangumiEpisodeTitle string  `json:"bangumiEpisodeTitle,omitempty"`
	BangumiEpisodeSort  *int    `json:"bangumiEpisodeSort,omitempty"`
	BangumiConflict     bool    `json:"bangumiConflict"`
	BangumiLoading      bool    `json:"bangumiLoading"`
}

func (s LiveStateSnapshot) ToExtensionState() ExtensionStateSnapshot {
	var subjID, epID string
	if s.BangumiSubjectID > 0 {
		subjID = strconv.FormatInt(s.BangumiSubjectID, 10)
	}
	if s.BangumiEpisodeID > 0 {
		epID = strconv.FormatInt(s.BangumiEpisodeID, 10)
	}
	return ExtensionStateSnapshot{
		RenderMode:          s.RenderMode,
		DanmakuEnabled:      s.DanmakuEnabled,
		DanmakuCount:        s.DanmakuCount,
		DanmakuOpacity:      s.Config.DanmakuOpacity,
		DanmakuFontSize:     s.Config.DanmakuFontSize,
		OffsetSec:           s.OffsetSec,
		MatchTitle:          s.MatchTitle,
		MatchMethod:         s.MatchMethod,
		BangumiSubjectID:    subjID,
		BangumiSubjectTitle: s.BangumiSubjectTitle,
		BangumiEpisodeID:    epID,
		BangumiEpisodeTitle: s.BangumiEpisodeTitle,
		BangumiEpisodeSort:  s.BangumiEpisodeSort,
		BangumiConflict:     s.BangumiConflict,
		BangumiLoading:      s.BangumiLoading,
	}
}

// DanmakuTunePatch holds in-memory live tuning parameters (zero disk writes).
type DanmakuTunePatch struct {
	ClientSeq              int64     `json:"clientSeq,omitempty"`
	DanmakuEnabled         *bool     `json:"danmakuEnabled,omitempty"`
	DanmakuOpacity         *float64  `json:"danmakuOpacity,omitempty"`
	DanmakuFontName        *string   `json:"danmakuFontName,omitempty"`
	HUDFontName            *string   `json:"hudFontName,omitempty"`
	DanmakuFontSize        *float64  `json:"danmakuFontSize,omitempty"`
	DanmakuStrokeWidth     *float64  `json:"danmakuStrokeWidth,omitempty"`
	DanmakuBold            *bool     `json:"danmakuBold,omitempty"`
	DanmakuDurationSec     *float64  `json:"danmakuDurationSec,omitempty"`
	DanmakuMaxLines        *int      `json:"danmakuMaxLines,omitempty"`
	DanmakuAreaRatio       *float64  `json:"danmakuAreaRatio,omitempty"`
	DanmakuShowScroll      *bool     `json:"danmakuShowScroll,omitempty"`
	DanmakuShowTop         *bool     `json:"danmakuShowTop,omitempty"`
	DanmakuShowBottom      *bool     `json:"danmakuShowBottom,omitempty"`
	DanmakuShowColored     *bool     `json:"danmakuShowColored,omitempty"`
	DanmakuMergeDuplicates *bool     `json:"danmakuMergeDuplicates,omitempty"`
	DanmakuBlockedKeywords *[]string `json:"danmakuBlockedKeywords,omitempty"`
	DanmakuBlockedSources  *[]string `json:"danmakuBlockedSources,omitempty"`
	DanmakuChConvert       *int      `json:"danmakuChConvert,omitempty"`
	DanmakuOffsetSec       *float64  `json:"danmakuOffsetSec,omitempty"`
	CommentsAutoPause      *bool     `json:"commentsAutoPause,omitempty"`
}

func isZhLocale(loc string) bool {
	l := strings.ToLower(strings.TrimSpace(loc))
	return l == "" || strings.HasPrefix(l, "zh")
}

func pickLocaleText(zh bool, zhText, enText string) string {
	if zh {
		return zhText
	}
	return enText
}

// runSync executes fn on the Engine's single event-loop goroutine (or directly under offlineMu
// in --admin-only mode) and never deadlocks even if ctx cancels, mpv IPC closes, or Engine.Run exits.
func (e *Engine) runSync(ctx context.Context, fn func()) error {
	if e.offline {
		if err := ctx.Err(); err != nil {
			return err
		}
		e.offlineMu.Lock()
		defer e.offlineMu.Unlock()
		fn()
		return nil
	}
	done := make(chan struct{})
	msg := asyncMsg{
		gen: 0,
		fn: func() {
			defer close(done)
			fn()
		},
	}
	select {
	case e.asyncCh <- msg:
	case <-ctx.Done():
		return ctx.Err()
	case <-e.ipc.Done():
		return errors.New("mpv ipc closed")
	case <-e.stoppedCh:
		return errors.New("engine stopped")
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-e.ipc.Done():
		return errors.New("mpv ipc closed")
	case <-e.stoppedCh:
		return errors.New("engine stopped")
	}
}

// CacheSummary returns read-only cache statistics for Studio status badges without blocking playback.
func (e *Engine) CacheSummary(_ context.Context) (danmakuFiles int, matchEntries int, diskEnabled bool) {
	svc := e.svc()
	if svc == nil {
		return 0, 0, false
	}
	if svc.dandan != nil {
		danmakuFiles, diskEnabled = svc.dandan.CacheStats()
	}
	if svc.cache != nil {
		matchEntries = svc.cache.EntryCount()
	}
	return danmakuFiles, matchEntries, diskEnabled
}

func (e *Engine) buildLiveStateLocked() LiveStateSnapshot {
	safePath := SanitizeURLForStorage(e.currentPath)
	display := strings.TrimSpace(e.commentsState.SubjectTitle)
	if display != "" && e.commentsState.EpisodeSort != nil {
		display = fmt.Sprintf("%s · 第%d话", display, *e.commentsState.EpisodeSort)
	}
	if display == "" {
		display = strings.TrimSpace(e.matchTitle)
	}
	if display == "" {
		display = strings.TrimSpace(e.mediaTitle)
	}
	if display == "" {
		display = runtimehub.SafeDisplayBase(safePath)
	}

	var subjID, epID int64
	if e.commentsState.SubjectID != nil {
		subjID = *e.commentsState.SubjectID
	}
	if e.commentsState.EpisodeID != nil {
		epID = *e.commentsState.EpisodeID
	}
	// Keep Admin Schema Config.DanmakuOffsetSec as the global base offset so per-episode officialShiftSec
	// never leaks back into uvu_plugin.json on Save. Effective session offset is exposed via OffsetSec/statusItems.
	cfgCopy := e.cfg
	cfgCopy.DanmakuOffsetSec = config.ClampOffsetSec(e.cfg.DanmakuOffsetSec)

	return LiveStateSnapshot{
		DisplayName:         display,
		MediaTitle:          e.mediaTitle,
		SanitizedPath:       safePath,
		RenderMode:          string(e.renderMode),
		DanmakuEnabled:      e.cfg.DanmakuEnabled,
		DanmakuCount:        len(e.entries),
		OffsetSec:           config.ClampOffsetSec(e.sessionOffsetSec),
		MatchTitle:          e.matchTitle,
		MatchMethod:         e.matchMethod,
		BangumiSubjectID:    subjID,
		BangumiSubjectTitle: e.commentsState.SubjectTitle,
		BangumiEpisodeID:    epID,
		BangumiEpisodeTitle: e.commentsState.EpisodeTitle,
		BangumiEpisodeSort:  e.commentsState.EpisodeSort,
		BangumiConflict:     e.commentsState.Conflict,
		BangumiLoading:      e.commentsState.Loading,
		Config:              cfgCopy,
	}
}

func (e *Engine) SnapshotLiveState(ctx context.Context) (LiveStateSnapshot, error) {
	var snap LiveStateSnapshot
	err := e.runSync(ctx, func() {
		snap = e.buildLiveStateLocked()
	})
	return snap, err
}

func (e *Engine) applyDanmakuVisualTuneLocked(patch DanmakuTunePatch) (needRefresh, toggledEnable, hudFontChanged bool) {
	if patch.DanmakuEnabled != nil && e.cfg.DanmakuEnabled != *patch.DanmakuEnabled {
		e.cfg.DanmakuEnabled = *patch.DanmakuEnabled
		toggledEnable = true
		needRefresh = true
	}
	if patch.DanmakuOpacity != nil {
		e.cfg.DanmakuOpacity = math.Max(0.05, math.Min(1.0, *patch.DanmakuOpacity))
		needRefresh = true
	}
	if patch.DanmakuFontName != nil {
		v := strings.TrimSpace(*patch.DanmakuFontName)
		if v == "" {
			v = config.DefaultFontNameForOS()
		}
		e.cfg.DanmakuFontName = v
		needRefresh = true
	}
	if patch.HUDFontName != nil {
		v := strings.TrimSpace(*patch.HUDFontName)
		if v == "" {
			v = e.cfg.DanmakuFontName
		}
		e.cfg.HUDFontName = v
		hudFontChanged = true
	}
	if patch.DanmakuFontSize != nil {
		e.cfg.DanmakuFontSize = math.Max(12, math.Min(96, *patch.DanmakuFontSize))
		needRefresh = true
	}
	if patch.DanmakuStrokeWidth != nil {
		e.cfg.DanmakuStrokeWidth = math.Max(0, math.Min(8, *patch.DanmakuStrokeWidth))
		needRefresh = true
	}
	if patch.DanmakuBold != nil {
		e.cfg.DanmakuBold = *patch.DanmakuBold
		needRefresh = true
	}
	if patch.DanmakuDurationSec != nil {
		e.cfg.DanmakuDurationSec = math.Max(2, math.Min(20, *patch.DanmakuDurationSec))
		needRefresh = true
	}
	if patch.DanmakuMaxLines != nil {
		v := max(1, min(30, *patch.DanmakuMaxLines))
		e.cfg.DanmakuMaxLines = v
		needRefresh = true
	}
	if patch.DanmakuAreaRatio != nil {
		e.cfg.DanmakuAreaRatio = math.Max(0.25, math.Min(1.0, *patch.DanmakuAreaRatio))
		needRefresh = true
	}
	return needRefresh, toggledEnable, hudFontChanged
}

func (e *Engine) applyDanmakuFilterTuneLocked(patch DanmakuTunePatch) (needRefresh, chConvertChanged bool) {
	if patch.DanmakuShowScroll != nil {
		e.cfg.DanmakuShowScroll = *patch.DanmakuShowScroll
		needRefresh = true
	}
	if patch.DanmakuShowTop != nil {
		e.cfg.DanmakuShowTop = *patch.DanmakuShowTop
		needRefresh = true
	}
	if patch.DanmakuShowBottom != nil {
		e.cfg.DanmakuShowBottom = *patch.DanmakuShowBottom
		needRefresh = true
	}
	if patch.DanmakuShowColored != nil {
		e.cfg.DanmakuShowColored = *patch.DanmakuShowColored
		needRefresh = true
	}
	if patch.DanmakuMergeDuplicates != nil {
		e.cfg.DanmakuMergeDuplicates = *patch.DanmakuMergeDuplicates
		needRefresh = true
	}
	if patch.DanmakuBlockedKeywords != nil {
		e.cfg.DanmakuBlockedKeywords = append([]string(nil), (*patch.DanmakuBlockedKeywords)...)
		needRefresh = true
	}
	if patch.DanmakuBlockedSources != nil {
		e.cfg.DanmakuBlockedSources = append([]string(nil), (*patch.DanmakuBlockedSources)...)
		needRefresh = true
	}
	if patch.DanmakuChConvert != nil {
		v := *patch.DanmakuChConvert
		if v >= 0 && v <= 2 {
			if e.cfg.DanmakuChConvert != v {
				chConvertChanged = true
			}
			e.cfg.DanmakuChConvert = v
			if svc := e.svc(); svc != nil && svc.dandan != nil {
				svc.dandan.SetChConvert(v)
			}
			needRefresh = true
		}
	}
	if patch.DanmakuOffsetSec != nil {
		baseOffset := config.ClampOffsetSec(*patch.DanmakuOffsetSec)
		e.cfg.DanmakuOffsetSec = baseOffset
		e.sessionOffsetSec = config.ClampOffsetSec(baseOffset + e.officialShiftSec)
		needRefresh = true
	}
	if patch.CommentsAutoPause != nil {
		e.cfg.CommentsAutoPause = *patch.CommentsAutoPause
	}
	return needRefresh, chConvertChanged
}

// ApplyLiveDanmakuTune updates in-memory danmaku settings and triggers live ASS/OSD refresh (zero disk writes).
func (e *Engine) ApplyLiveDanmakuTune(ctx context.Context, patch DanmakuTunePatch) (LiveStateSnapshot, error) {
	if e.offline {
		return LiveStateSnapshot{}, ErrOfflineAdminOnly
	}
	var snap LiveStateSnapshot
	err := e.runSync(ctx, func() {
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		visualRefresh, toggledEnable, hudFontChanged := e.applyDanmakuVisualTuneLocked(patch)
		filterRefresh, chConvertChanged := e.applyDanmakuFilterTuneLocked(patch)
		needRefresh := visualRefresh || filterRefresh

		if hudFontChanged && e.hudMode != osd.HUDNone {
			e.renderHUD(runCtx)
		}
		if needRefresh {
			e.prepared = nil
			e.assDirty = true
			if toggledEnable || chConvertChanged {
				e.refreshRenderMode(runCtx)
			} else if e.renderMode == RenderModeOSDPos {
				e.renderDanmakuOSDFrame(runCtx)
			} else if len(e.entries) > 0 && (e.renderMode == RenderModeSubAdd || e.renderMode == RenderModeSecondarySub) {
				e.offsetRebuildAt = time.Now().Add(offsetDebounceWindow)
			}
			e.syncDebugState(runCtx, true)
			e.notifyObserver("anime.state")
		}
		snap = e.buildLiveStateLocked()
	})
	return snap, err
}

func (e *Engine) applyReloadedConfigLocked(ctx context.Context, newCfg config.Config) LiveStateSnapshot {
	prevSvcCfg := e.servicesCfg
	newCfg.DebugState = e.cfg.DebugState
	newCfg.CacheDirOverride = e.cfg.CacheDirOverride
	if e.cfg.CacheDirOverride != "" {
		newCfg.CacheDir = e.cfg.CacheDirOverride
	} else if e.cfg.CacheDir != "" && newCfg.CacheDir == "" {
		newCfg.CacheDir = e.cfg.CacheDir
	}
	// Compare against e.servicesCfg (the config last used to build e.services), NOT e.cfg,
	// so prior Live Tune mutations to e.cfg can never mask a required client rebuild.
	if serviceConfigChanged(e.servicesCfg, newCfg) {
		var reuseCache *bangumi.LocalCache
		if prev := e.svc(); prev != nil && newCfg.CacheDir == e.servicesCfg.CacheDir {
			reuseCache = prev.cache
		}
		e.services.Store(newServiceBundle(newCfg, reuseCache))
		e.servicesCfg = newCfg
	}
	e.cfg = newCfg
	if e.offline {
		e.sessionOffsetSec = config.ClampOffsetSec(newCfg.DanmakuOffsetSec)
		return e.buildLiveStateLocked()
	}
	runCtx := e.runCtx
	if runCtx == nil {
		runCtx = ctx
	}
	e.sessionOffsetSec = config.ClampOffsetSec(newCfg.DanmakuOffsetSec + e.officialShiftSec)
	e.prepared = nil
	e.assDirty = true
	e.refreshRenderMode(runCtx)
	if e.hudMode != osd.HUDNone {
		e.renderHUD(runCtx)
	}
	// If the user just configured credentials/gateway/proxy while watching an unmatched video,
	// automatically re-run matching so danmaku appears right away without restarting mpv.
	if dataSourceCredentialsChanged(prevSvcCfg, newCfg) &&
		e.currentPath != "" && !e.fileTransitioning && len(e.entries) == 0 && e.manualDanmakuEpoch == 0 {
		e.cancelActiveFile()
		fileCtx, cancel := context.WithCancel(runCtx)
		e.fileCtx = fileCtx
		e.fileCancel = cancel
		cfgSnap := e.cfg
		go e.loadPluginPipeline(runCtx, fileCtx, e.fileGen, cfgSnap, e.currentPath, e.mediaTitle, e.manualDanmakuEpoch, e.manualAttrEpoch)
	}
	e.syncDebugState(runCtx, true)
	e.notifyObserver("anime.state")
	e.notifyObserver("anime.schema")
	return e.buildLiveStateLocked()
}

// ReloadConfigFromFile reloads uvu_plugin.json after Studio atomically saves it.
func (e *Engine) ReloadConfigFromFile(ctx context.Context, configPath string) (LiveStateSnapshot, error) {
	newCfg := config.Load(configPath)
	var snap LiveStateSnapshot
	err := e.runSync(ctx, func() {
		snap = e.applyReloadedConfigLocked(ctx, newCfg)
	})
	return snap, err
}
