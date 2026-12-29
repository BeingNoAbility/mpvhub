package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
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

// exposedAdminNonSecretKeys is the strict allowlist of non-secret JSON keys exposed by
// handleAdminSchema. ValidateAndRenderConfig and SanitizedConfigMap only accept/expose these keys
// (plus the 3 write-only secret keys in secretKeyDefs), preventing callers from overwriting
// hidden/internal fields such as cacheDir, bangumiOfficialBaseUrl, dandanplayBaseUrl,
// hashTimeoutMillis, requestTimeoutMillis, or customPromptCommand.
var exposedAdminNonSecretKeys = map[string]struct{}{
	// Group 1: Danmaku Look & Feel
	"danmakuEnabled":     {},
	"danmakuOpacity":     {},
	"danmakuFontSize":    {},
	"danmakuDurationSec": {},
	"danmakuAreaRatio":   {},
	"danmakuMaxLines":    {},
	"danmakuChConvert":   {},
	"danmakuStrokeWidth": {},
	"danmakuBold":        {},
	"danmakuFontName":    {},
	"hudFontName":        {},
	"danmakuOffsetSec":   {},
	// Group 2: Filters & Comments
	"danmakuMergeDuplicates": {},
	"danmakuShowScroll":      {},
	"danmakuShowTop":         {},
	"danmakuShowBottom":      {},
	"danmakuShowColored":     {},
	"danmakuBlockedKeywords": {},
	"danmakuBlockedSources":  {},
	"bangumiCommentsEnabled": {},
	"commentsAutoPause":      {},
	// Group 3: Data Sources, Relay & Credentials (non-secret)
	"dandanplayUseProxy":  {},
	"dandanplayProxyUrl":  {},
	"dandanplayAppId":     {},
	"bangumiSourcePreset": {},
	"bangumiGatewayUrl":   {},
	"networkProxyUrl":     {},
	// Group 4: Local Cache & Offline Sidecar
	"localBiliXmlSidecar":             {},
	"danmakuDiskCacheEnabled":         {},
	"danmakuAllowInsecureHttpFallback": {},
}

// SanitizedConfigMap returns only exposed Admin schema keys serialized as JSON values,
// with all write-only secret fields blanked out.
func SanitizedConfigMap(cfg config.Config) map[string]any {
	clean := cfg
	for _, def := range secretKeyDefs {
		def.set(&clean, "")
	}
	raw, _ := json.Marshal(clean)
	all := map[string]any{}
	_ = json.Unmarshal(raw, &all)
	out := make(map[string]any, len(exposedAdminNonSecretKeys)+len(secretKeyDefs))
	for k := range exposedAdminNonSecretKeys {
		if v, ok := all[k]; ok {
			out[k] = v
		}
	}
	if _, ok := out["bangumiGatewayUrl"]; !ok {
		out["bangumiGatewayUrl"] = ""
	}
	for _, def := range secretKeyDefs {
		out[def.jsonKey] = ""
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

// ExtensionActionRequest triggers plugin-owned Companion actions via POST /ext/v1/companion/action.
type ExtensionActionRequest struct {
	ActionID string  `json:"actionId"` // toggle_danmaku | offset_delta
	Value    float64 `json:"value,omitempty"`
	Locale   string  `json:"-"`
}

// AdminActionRequest triggers plugin-owned Admin actions via POST /ext/v1/admin/action.
type AdminActionRequest struct {
	ActionID    string         `json:"actionId"` // clear_cache | test_connection
	DraftValues map[string]any `json:"draftValues,omitempty"`
	Locale      string         `json:"locale,omitempty"`
}

type AdminActionResult struct {
	OK            bool              `json:"ok"`
	Message       string            `json:"message"`
	FieldErrors   map[string]string `json:"fieldErrors,omitempty"`
	RefreshSchema bool              `json:"refreshSchema,omitempty"`
}

type AdminValidateRequest struct {
	Values          json.RawMessage `json:"values"`
	CurrentDiskText string          `json:"currentDiskText"`
	ClearSecrets    []string        `json:"clearSecrets,omitempty"`
	Locale          string          `json:"-"`
}

type AdminValidateResult struct {
	Valid        bool              `json:"valid"`
	Code         string            `json:"code,omitempty"`
	Error        string            `json:"error,omitempty"`
	FieldErrors  map[string]string `json:"fieldErrors,omitempty"`
	Errors       []string          `json:"errors,omitempty"`
	RenderedText string            `json:"renderedText,omitempty"`
	HasSecrets   bool              `json:"hasSecrets,omitempty"`
}

type ReplyPayload struct {
	ID        string           `json:"id"`
	Author    string           `json:"author"`
	CreatedAt int64            `json:"createdAt"`
	Content   bangumi.RichText `json:"content"`
}

type ThreadPayload struct {
	ID            string           `json:"id"`
	Author        string           `json:"author"`
	CreatedAt     int64            `json:"createdAt"`
	Content       bangumi.RichText `json:"content"`
	Replies       []ReplyPayload   `json:"replies"`
	ReactionCount int              `json:"reactionCount"`
}

type CommentsSnapshot struct {
	Status       string          `json:"status"` // loading | ready | unmatched | conflict | error
	Error        string          `json:"error,omitempty"`
	SubjectID    int64           `json:"subjectId,omitempty"`
	SubjectTitle string          `json:"subjectTitle,omitempty"`
	EpisodeID    int64           `json:"episodeId,omitempty"`
	EpisodeTitle string          `json:"episodeTitle,omitempty"`
	EpisodeSort  *int            `json:"episodeSort,omitempty"`
	SortMode     string          `json:"sortMode"`
	Total        int             `json:"total"`
	Threads      []ThreadPayload `json:"threads"`
}

type ReviewSummaryPayload struct {
	ID        string `json:"id"`
	Author    string `json:"author"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Replies   int    `json:"replies"`
	UpdatedAt int64  `json:"updatedAt"`
}

type ReviewsSnapshot struct {
	Status       string                 `json:"status"` // loading | ready | unmatched | conflict | error
	Error        string                 `json:"error,omitempty"`
	SubjectTitle string                 `json:"subjectTitle,omitempty"`
	Total        int                    `json:"total"`
	NextCursor   string                 `json:"nextCursor,omitempty"`
	Reviews      []ReviewSummaryPayload `json:"reviews"`
}

type ReviewDetailPayload struct {
	ID       string           `json:"id"`
	Title    string           `json:"title"`
	Author   string           `json:"author"`
	Content  bangumi.RichText `json:"content"`
	Comments []ReplyPayload   `json:"comments"`
}

type MatchSearchItem struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
}

type MatchEpisodeItem struct {
	EpisodeID     int64  `json:"episodeId"`
	EpisodeNumber string `json:"episodeNumber"`
	EpisodeTitle  string `json:"episodeTitle"`
}

type MatchSelectRequest struct {
	Target       string `json:"target"` // "bangumi" | "danmaku"
	SubjectID    int64  `json:"subjectId,omitempty"`
	AnimeID      int64  `json:"animeId,omitempty"`
	AnimeTitle   string `json:"animeTitle,omitempty"`
	EpisodeID    int64  `json:"episodeId,omitempty"`
	EpisodeNum   string `json:"episodeNumber,omitempty"`
	EpisodeTitle string `json:"episodeTitle,omitempty"`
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
		needRefresh := false
		toggledEnable := false
		chConvertChanged := false
		hudFontChanged := false

		if patch.DanmakuEnabled != nil && e.cfg.DanmakuEnabled != *patch.DanmakuEnabled {
			e.cfg.DanmakuEnabled = *patch.DanmakuEnabled
			toggledEnable = true
			needRefresh = true
		}
		if patch.DanmakuOpacity != nil {
			v := math.Max(0.05, math.Min(1.0, *patch.DanmakuOpacity))
			e.cfg.DanmakuOpacity = v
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
			v := math.Max(12, math.Min(96, *patch.DanmakuFontSize))
			e.cfg.DanmakuFontSize = v
			needRefresh = true
		}
		if patch.DanmakuStrokeWidth != nil {
			v := math.Max(0, math.Min(8, *patch.DanmakuStrokeWidth))
			e.cfg.DanmakuStrokeWidth = v
			needRefresh = true
		}
		if patch.DanmakuBold != nil {
			e.cfg.DanmakuBold = *patch.DanmakuBold
			needRefresh = true
		}
		if patch.DanmakuDurationSec != nil {
			v := math.Max(2, math.Min(20, *patch.DanmakuDurationSec))
			e.cfg.DanmakuDurationSec = v
			needRefresh = true
		}
		if patch.DanmakuMaxLines != nil {
			v := *patch.DanmakuMaxLines
			if v < 1 {
				v = 1
			} else if v > 30 {
				v = 30
			}
			e.cfg.DanmakuMaxLines = v
			needRefresh = true
		}
		if patch.DanmakuAreaRatio != nil {
			v := math.Max(0.25, math.Min(1.0, *patch.DanmakuAreaRatio))
			e.cfg.DanmakuAreaRatio = v
			needRefresh = true
		}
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

// ReloadConfigFromFile reloads uvu_plugin.json after Studio atomically saves it.
func (e *Engine) ReloadConfigFromFile(ctx context.Context, configPath string) (LiveStateSnapshot, error) {
	newCfg := config.Load(configPath)
	var snap LiveStateSnapshot
	err := e.runSync(ctx, func() {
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
			snap = e.buildLiveStateLocked()
			return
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
		snap = e.buildLiveStateLocked()
	})
	return snap, err
}

// ValidateAndRenderConfig validates candidate Admin form values against currentDiskText,
// merges unexposed fields + write-only 3-state secrets without ever leaking env secrets to disk,
// and returns the final UTF-8 JSON document as renderedText for Studio's CAS atomic write.
func ValidateAndRenderConfig(req AdminValidateRequest) AdminValidateResult {
	rawDiskMap := map[string]any{}
	base := config.DefaultConfig()
	if strings.TrimSpace(req.CurrentDiskText) != "" {
		if err := json.Unmarshal([]byte(req.CurrentDiskText), &rawDiskMap); err != nil {
			return AdminValidateResult{
				Valid: false,
				Code:  "invalid_disk_json",
				Error: fmt.Sprintf("existing disk config is not valid JSON: %v", err),
			}
		}
		if err := json.Unmarshal([]byte(req.CurrentDiskText), &base); err != nil {
			return AdminValidateResult{
				Valid: false,
				Code:  "invalid_disk_json",
				Error: fmt.Sprintf("existing disk config is not valid JSON: %v", err),
			}
		}
	}
	diskSecrets := map[string]string{}
	for _, def := range secretKeyDefs {
		diskSecrets[def.jsonKey] = def.get(base)
	}

	patchMap := map[string]json.RawMessage{}
	if err := json.Unmarshal(req.Values, &patchMap); err != nil {
		return AdminValidateResult{
			Valid: false,
			Code:  "invalid_json",
			Error: fmt.Sprintf("invalid JSON values: %v", err),
		}
	}

	// Strictly whitelist ONLY non-secret keys exposed in handleAdminSchema when merging
	// req.Values onto base (preserving all unexposed fields already on disk in base and
	// blocking overwrite of hidden fields like customPromptCommand, cacheDir,
	// bangumiOfficialBaseUrl, dandanplayBaseUrl, hashTimeoutMillis, requestTimeoutMillis).
	filteredPatch := make(map[string]json.RawMessage, len(patchMap))
	for k, v := range patchMap {
		if _, allowed := exposedAdminNonSecretKeys[k]; !allowed {
			continue
		}
		filteredPatch[k] = v
	}
	if len(filteredPatch) > 0 {
		patchBytes, err := json.Marshal(filteredPatch)
		if err != nil {
			return AdminValidateResult{Valid: false, Code: "invalid_values", Error: err.Error()}
		}
		if err := json.Unmarshal(patchBytes, &base); err != nil {
			return AdminValidateResult{Valid: false, Code: "invalid_values", Error: fmt.Sprintf("invalid field types: %v", err)}
		}
	}

	// Apply 3-state write-only secret policy:
	// 1) In clearSecrets -> clear to ""
	// 2) Non-empty string in values -> set new secret
	// 3) Empty/absent -> preserve diskSecrets[key] (never pull from env!)
	clearMap := map[string]bool{}
	for _, k := range req.ClearSecrets {
		clearMap[strings.TrimSpace(k)] = true
	}
	for _, def := range secretKeyDefs {
		if clearMap[def.jsonKey] {
			def.set(&base, "")
			continue
		}
		if rawVal, exists := patchMap[def.jsonKey]; exists {
			var strVal string
			if err := json.Unmarshal(rawVal, &strVal); err == nil && strings.TrimSpace(strVal) != "" {
				def.set(&base, strings.TrimSpace(strVal))
				continue
			}
		}
		def.set(&base, diskSecrets[def.jsonKey])
	}

	zh := isZhLocale(req.Locale)
	fieldErrors := map[string]string{}
	var errs []string
	addErr := func(field, msg string) {
		fieldErrors[field] = msg
		errs = append(errs, msg)
	}

	if base.DanmakuOpacity <= 0 || base.DanmakuOpacity > 1 {
		addErr("danmakuOpacity", pickLocaleText(zh,
			"不透明度必须在 0.05 到 1.0 之间（必须大于 0）",
			"Opacity must be greater than 0 and at most 1.0"))
	}
	if base.DanmakuFontSize < 12 || base.DanmakuFontSize > 96 {
		addErr("danmakuFontSize", pickLocaleText(zh,
			"字号必须在 12 到 96 px 之间",
			"Font size must be between 12 and 96 px"))
	}
	if base.DanmakuStrokeWidth < 0 || base.DanmakuStrokeWidth > 8 {
		addErr("danmakuStrokeWidth", pickLocaleText(zh,
			"描边宽度必须在 0 到 8 px 之间",
			"Stroke width must be between 0 and 8 px"))
	}
	if base.DanmakuDurationSec < 2 || base.DanmakuDurationSec > 20 {
		addErr("danmakuDurationSec", pickLocaleText(zh,
			"滚动时长必须在 2 到 20 秒之间",
			"Scroll duration must be between 2 and 20 seconds"))
	}
	if base.DanmakuMaxLines < 1 || base.DanmakuMaxLines > 30 {
		addErr("danmakuMaxLines", pickLocaleText(zh,
			"最大同屏行数必须在 1 到 30 之间",
			"Max lines must be between 1 and 30"))
	}
	if base.DanmakuAreaRatio < 0.25 || base.DanmakuAreaRatio > 1.0 {
		addErr("danmakuAreaRatio", pickLocaleText(zh,
			"显示区域占比必须在 0.25 到 1.0 之间",
			"Screen area ratio must be between 0.25 and 1.0"))
	}
	if base.DanmakuOffsetSec < -60 || base.DanmakuOffsetSec > 60 {
		addErr("danmakuOffsetSec", pickLocaleText(zh,
			"时间偏移必须在 -60 到 60 秒之间",
			"Time offset must be between -60 and 60 seconds"))
	}
	if base.DanmakuChConvert < 0 || base.DanmakuChConvert > 2 {
		addErr("danmakuChConvert", pickLocaleText(zh,
			"简繁转换仅支持 0（不转换）、1（转简体）或 2（转繁体）",
			"Chinese conversion must be 0 (Off), 1 (Simplified), or 2 (Traditional)"))
	}
	for _, kw := range base.DanmakuBlockedKeywords {
		trimmed := strings.TrimSpace(kw)
		if len(trimmed) > 3 && strings.EqualFold(trimmed[:3], "re:") {
			pat := strings.TrimSpace(trimmed[3:])
			if pat == "" {
				continue
			}
			if _, rerr := regexp.Compile("(?i)" + pat); rerr != nil {
				addErr("danmakuBlockedKeywords", fmt.Sprintf(pickLocaleText(zh,
					"屏蔽正则 %q 语法无效：%v",
					"Invalid regex %q in blocked keywords: %v"), trimmed, rerr))
				break
			}
		}
	}
	if strings.TrimSpace(base.NetworkProxyURL) != "" {
		if norm, ok := config.ValidateNetworkProxyURL(base.NetworkProxyURL); !ok {
			addErr("networkProxyUrl", pickLocaleText(zh,
				"代理地址必须为 http://host:port 或 socks5://host:port（禁止携带账号密码）",
				"Proxy URL must be http://host:port or socks5://host:port (without credentials)"))
		} else {
			base.NetworkProxyURL = norm
		}
	}
	base.DandanplayProxyURL = strings.TrimSpace(base.DandanplayProxyURL)
	if base.DandanplayProxyURL != "" {
		if err := dandan.ValidateEndpointURL(base.DandanplayProxyURL, base.DanmakuAllowInsecureHTTP); err != nil {
			addErr("dandanplayProxyUrl", fmt.Sprintf(pickLocaleText(zh,
				"弹弹play 代理地址不合法：%v",
				"Invalid DanDanPlay relay URL: %v"), err))
		}
	}
	base.BangumiGatewayURL = strings.TrimSpace(base.BangumiGatewayURL)
	if base.BangumiGatewayURL != "" {
		if err := dandan.ValidateEndpointURL(base.BangumiGatewayURL, base.DanmakuAllowInsecureHTTP); err != nil {
			addErr("bangumiGatewayUrl", fmt.Sprintf(pickLocaleText(zh,
				"Bangumi 网关地址不合法：%v",
				"Invalid Bangumi gateway URL: %v"), err))
		}
	}
	base.DandanplayBaseURL = strings.TrimSpace(base.DandanplayBaseURL)
	if base.DandanplayBaseURL != "" {
		if err := dandan.ValidateEndpointURL(base.DandanplayBaseURL, base.DanmakuAllowInsecureHTTP); err != nil {
			addErr("dandanplayBaseUrl", fmt.Sprintf(pickLocaleText(zh,
				"弹弹play 接口地址不合法：%v",
				"Invalid DanDanPlay API URL: %v"), err))
		}
	}
	switch strings.ToUpper(strings.TrimSpace(base.BangumiSourcePreset)) {
	case "", "GATEWAY", "OFFICIAL", "CUSTOM":
		if strings.TrimSpace(base.BangumiSourcePreset) == "" {
			base.BangumiSourcePreset = config.DefaultBangumiSourcePreset()
		} else {
			base.BangumiSourcePreset = strings.ToUpper(strings.TrimSpace(base.BangumiSourcePreset))
		}
	default:
		addErr("bangumiSourcePreset", pickLocaleText(zh,
			"Bangumi 预设必须为 GATEWAY、OFFICIAL 或 CUSTOM",
			"Bangumi source preset must be GATEWAY, OFFICIAL, or CUSTOM"))
	}

	if len(errs) > 0 {
		sep := pickLocaleText(zh, "；", "; ")
		return AdminValidateResult{
			Valid:       false,
			Code:        "validation_failed",
			Error:       strings.Join(errs, sep),
			FieldErrors: fieldErrors,
			Errors:      errs,
		}
	}

	if strings.TrimSpace(base.DanmakuFontName) == "" {
		base.DanmakuFontName = config.DefaultFontNameForOS()
	}
	if strings.TrimSpace(base.HUDFontName) == "" {
		base.HUDFontName = base.DanmakuFontName
	}

	structBytes, err := json.Marshal(base)
	if err != nil {
		return AdminValidateResult{Valid: false, Code: "marshal_failed", Error: err.Error()}
	}
	var out []byte
	if len(rawDiskMap) > 0 {
		merged := make(map[string]any, len(rawDiskMap)+32)
		var normMap map[string]any
		if json.Unmarshal(structBytes, &normMap) == nil {
			for k, v := range normMap {
				merged[k] = v
			}
		}
		knownKeys := structJSONKeys(reflect.TypeOf(base))
		for k, v := range rawDiskMap {
			// Retired security-sensitive key: never preserve customPromptCommand on disk.
			if strings.EqualFold(k, "customPromptCommand") {
				continue
			}
			if _, isKnown := knownKeys[k]; !isKnown {
				merged[k] = v
			}
		}
		out, err = json.MarshalIndent(merged, "", "  ")
	} else {
		out, err = json.MarshalIndent(base, "", "  ")
	}
	if err != nil {
		return AdminValidateResult{Valid: false, Code: "marshal_failed", Error: err.Error()}
	}
	return AdminValidateResult{
		Valid:        true,
		RenderedText: string(append(out, '\n')),
		HasSecrets:   true,
	}
}

func structJSONKeys(t reflect.Type) map[string]struct{} {
	keys := make(map[string]struct{}, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = f.Name
		}
		keys[name] = struct{}{}
	}
	return keys
}

// ExecuteExtensionAction executes plugin-owned Companion actions (NOT mpv window playback).
func (e *Engine) ExecuteExtensionAction(ctx context.Context, act ExtensionActionRequest) (LiveStateSnapshot, string, error) {
	if e.offline {
		return LiveStateSnapshot{}, "", ErrOfflineAdminOnly
	}
	zh := isZhLocale(act.Locale)
	var snap LiveStateSnapshot
	var msg string
	var actErr error
	err := e.runSync(ctx, func() {
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		switch act.ActionID {
		case "offset_delta":
			delta := math.Max(-10, math.Min(10, act.Value))
			e.applyOffsetDelta(runCtx, delta)
			msg = fmt.Sprintf(pickLocaleText(zh, "时间偏移 %+.1fs", "Offset %+.1fs"), config.ClampOffsetSec(e.sessionOffsetSec))
		case "toggle_danmaku":
			e.dispatchCommand(runCtx, "toggle_danmaku", "")
			if e.cfg.DanmakuEnabled {
				msg = pickLocaleText(zh, "弹幕已开启", "Danmaku enabled")
			} else {
				msg = pickLocaleText(zh, "弹幕已关闭", "Danmaku disabled")
			}
		default:
			actErr = fmt.Errorf("unsupported extension action %q", act.ActionID)
			return
		}
		snap = e.buildLiveStateLocked()
	})
	if err != nil {
		return snap, "", err
	}
	return snap, msg, actErr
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

// normalizeEndpointForKeyMatch canonicalizes an HTTP(S) endpoint URL (scheme, lowercase host,
// default-port elision, trailing slash removal) so test_connection can reliably detect whether
// a draft URL matches the previously saved endpoint before reusing saved/env API keys.
func normalizeEndpointForKeyMatch(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return strings.TrimRight(strings.ToLower(trimmed), "/")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(strings.TrimRight(u.Hostname(), "."))
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostPort := host
	if port != "" {
		hostPort = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		hostPort = "[" + host + "]"
	}
	p := strings.TrimRight(u.EscapedPath(), "/")
	out := scheme + "://" + hostPort + p
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

func sameNormalizedEndpointURL(a, b string) bool {
	na := normalizeEndpointForKeyMatch(a)
	nb := normalizeEndpointForKeyMatch(b)
	return na != "" && nb != "" && na == nb
}

type connectionProbeSpec struct {
	label          string
	targetURL      string
	authHeader     string
	authValue      string
	isGateway      bool
	isBuiltIn      bool
	hasProxy       bool
	apiKeyField    string
	isDandanProxy  bool
	skipSummaryMsg string
}

type connectionProbeOutcome struct {
	ok         bool
	summary    string
	fieldKey   string
	fieldError string
}

// formatNetworkErrorText translates cryptic Go net/http transport errors into actionable bilingual advice.
func formatNetworkErrorText(err error, hasProxy bool, zh bool) string {
	if err == nil {
		return ""
	}
	raw := err.Error()
	low := strings.ToLower(raw)

	var netErr net.Error
	isTimeout := errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) || strings.Contains(low, "timeout")
	if isTimeout {
		if hasProxy {
			return pickLocaleText(zh,
				"连接超时（请确认本地代理软件已启动，或清空代理后重试）",
				"connection timed out (check if your proxy client is running, or clear proxy URL)")
		}
		return pickLocaleText(zh,
			"连接超时（当前网络直连较慢或受限，可尝试开启代理或切换数据源）",
			"connection timed out (direct network slow or blocked; try a proxy or relay)")
	}
	if strings.Contains(low, "connection refused") || strings.Contains(low, "actively refused") {
		if hasProxy {
			return pickLocaleText(zh,
				"代理连接被拒绝（请确认代理软件已运行且端口填写正确）",
				"proxy connection refused (ensure your proxy client is running on that port)")
		}
		return pickLocaleText(zh,
			"服务器拒绝连接（请检查地址与端口是否正确）",
			"connection refused by server (verify URL and port)")
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) || strings.Contains(low, "no such host") || strings.Contains(low, "temporary failure in name resolution") {
		return pickLocaleText(zh,
			"域名解析失败（请检查网络连接或地址拼写）",
			"DNS lookup failed (check internet connection or URL spelling)")
	}
	if strings.Contains(low, "x509:") || strings.Contains(low, "tls:") || strings.Contains(low, "certificate") {
		return pickLocaleText(zh,
			"TLS 证书校验失败（请检查系统时间、代理 HTTPS 设置或网关地址）",
			"TLS certificate verification failed (check system clock, proxy, or gateway URL)")
	}
	if strings.Contains(low, "eof") || strings.Contains(low, "connection reset") {
		return pickLocaleText(zh,
			"连接被对端中断（可能是网络波动或直连被阻断，建议尝试代理/网关）",
			"connection reset by peer (network issue or blocked; try a proxy or relay)")
	}
	return pickLocaleText(zh, "连接失败", "connection failed") + " (" + raw + ")"
}

func runConnectionProbe(ctx context.Context, client *http.Client, spec connectionProbeSpec, zh bool) connectionProbeOutcome {
	if spec.skipSummaryMsg != "" {
		return connectionProbeOutcome{ok: true, summary: spec.skipSummaryMsg}
	}
	httpReq, rerr := http.NewRequestWithContext(ctx, http.MethodHead, spec.targetURL, nil)
	if rerr != nil {
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (%v)", spec.label, pickLocaleText(zh, "无效地址", "invalid URL"), rerr),
		}
	}
	httpReq.Header.Set("User-Agent", security.UserAgent())
	if spec.authHeader != "" && spec.authValue != "" {
		httpReq.Header.Set(spec.authHeader, spec.authValue)
	}
	start := time.Now()
	resp, derr := client.Do(httpReq)
	if derr != nil {
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s", spec.label, formatNetworkErrorText(derr, spec.hasProxy, zh)),
		}
	}
	_ = resp.Body.Close()
	ms := time.Since(start).Milliseconds()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return connectionProbeOutcome{
			ok:      true,
			summary: fmt.Sprintf("%s: OK (HTTP %d, %dms)", spec.label, resp.StatusCode, ms),
		}
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (HTTP %d, %dms)", spec.label, pickLocaleText(zh, "收到重定向响应，请填写最终直达地址", "redirect not followed; use final target URL"), resp.StatusCode, ms),
		}
	}
	// Direct API root endpoints (non-gateway) may not implement HEAD / and return 404/405 while reachable.
	if !spec.isGateway && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed) {
		return connectionProbeOutcome{
			ok:      true,
			summary: fmt.Sprintf("%s: %s (HTTP %d, %dms)", spec.label, pickLocaleText(zh, "可达", "reachable"), resp.StatusCode, ms),
		}
	}

	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		var fe string
		if spec.isBuiltIn {
			fe = pickLocaleText(zh,
				"内置共享网关密钥已轮换或失效，请在商店升级 uvu-anime，或改填自有凭证/自建 cfdanban 网关",
				"Built-in gateway key rotated or rejected; upgrade uvu-anime in Store, or enter your own credentials / self-hosted cfdanban")
		} else {
			fe = pickLocaleText(zh,
				"网关鉴权失败（HTTP 401/403），请检查 API Key 是否正确",
				"Gateway authentication failed (HTTP 401/403); check your API key")
		}
		return connectionProbeOutcome{
			ok:         false,
			summary:    fmt.Sprintf("%s: %s (HTTP %d, %dms)", spec.label, pickLocaleText(zh, "鉴权失败", "auth failed"), resp.StatusCode, ms),
			fieldKey:   spec.apiKeyField,
			fieldError: fe,
		}
	case http.StatusTooManyRequests:
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (HTTP 429, %dms)", spec.label, pickLocaleText(zh, "请求限流，请稍后再试", "rate limited, retry shortly"), ms),
		}
	case http.StatusServiceUnavailable:
		detail := pickLocaleText(zh, "服务暂不可用", "service unavailable")
		if spec.isDandanProxy {
			detail = pickLocaleText(zh, "网关未配置上游弹弹play AppID/AppSecret", "gateway missing upstream Dandanplay AppID/AppSecret")
		}
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (HTTP 503, %dms)", spec.label, detail, ms),
		}
	default:
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (HTTP %d, %dms)", spec.label, pickLocaleText(zh, "连接失败", "failed"), resp.StatusCode, ms),
		}
	}
}

// ExecuteAdminAction handles Admin quick actions (clear_cache / test_connection).
func (e *Engine) ExecuteAdminAction(ctx context.Context, req AdminActionRequest) AdminActionResult {
	zh := isZhLocale(req.Locale)
	switch req.ActionID {
	case "clear_cache":
		if svc := e.svc(); svc != nil {
			if svc.cache != nil {
				svc.cache.Clear()
			}
			if svc.dandan != nil {
				svc.dandan.ClearCache()
			}
			if clearer, ok := svc.catalog.(interface{ ClearCache() }); ok {
				clearer.ClearCache()
			}
			if clearer, ok := svc.comments.(interface{ ClearCache() }); ok {
				clearer.ClearCache()
			}
		}
		if !e.offline {
			_ = e.runSync(ctx, func() {
				runCtx := e.runCtx
				if runCtx == nil {
					runCtx = ctx
				}
				e.resetCommentsStateForAutoClearLocked()
				if e.currentPath != "" && e.cfg.BangumiCommentsEnabled {
					e.reloadCommentsAttribution(runCtx)
				}
			})
			return AdminActionResult{
				OK:            true,
				Message:       pickLocaleText(zh, "已清空本地弹幕与 Bangumi 缓存并重新触发归属", "Cleared local danmaku & Bangumi caches and refreshed matching"),
				RefreshSchema: true,
			}
		}
		return AdminActionResult{
			OK:            true,
			Message:       pickLocaleText(zh, "已清空本地弹幕与 Bangumi 匹配缓存", "Cleared local danmaku & Bangumi match caches"),
			RefreshSchema: true,
		}

	case "test_connection":
		snap, err := e.SnapshotLiveState(ctx)
		if err != nil {
			return AdminActionResult{OK: false, Message: err.Error()}
		}
		savedCfg := snap.Config
		draftCfg := snap.Config
		draftBgmKeyProvided := false
		draftDandanKeyProvided := false
		if req.DraftValues != nil {
			// Strictly whitelist ONLY exposed Admin schema keys (never allow overriding unexposed
			// bangumiOfficialBaseUrl, bangumiNextBaseUrl, bangumiImageBaseUrl, dandanplayBaseUrl,
			// cacheDir, customPromptCommand, etc.).
			if rawProxy, ok := req.DraftValues["networkProxyUrl"].(string); ok {
				if strings.TrimSpace(rawProxy) != "" {
					norm, valid := config.ValidateNetworkProxyURL(rawProxy)
					if !valid {
						msg := pickLocaleText(zh,
							"代理地址必须为 http://host:port 或 socks5://host:port（禁止携带账号密码）",
							"Proxy URL must be http://host:port or socks5://host:port (no embedded credentials)")
						return AdminActionResult{
							OK:      false,
							Message: pickLocaleText(zh, "全局代理格式错误", "Invalid global network proxy URL"),
							FieldErrors: map[string]string{
								"networkProxyUrl": msg,
							},
						}
					}
					draftCfg.NetworkProxyURL = norm
				} else {
					draftCfg.NetworkProxyURL = ""
				}
			}
			if preset, ok := req.DraftValues["bangumiSourcePreset"].(string); ok && strings.TrimSpace(preset) != "" {
				draftCfg.BangumiSourcePreset = strings.ToUpper(strings.TrimSpace(preset))
			}
			if gw, ok := req.DraftValues["bangumiGatewayUrl"].(string); ok {
				draftCfg.BangumiGatewayURL = strings.TrimSpace(gw)
			}
			if gwKey, ok := req.DraftValues["bangumiGatewayApiKey"].(string); ok && strings.TrimSpace(gwKey) != "" {
				draftCfg.BangumiGatewayAPIKey = strings.TrimSpace(gwKey)
				draftBgmKeyProvided = true
			}
			if useProxy, ok := req.DraftValues["dandanplayUseProxy"].(bool); ok {
				draftCfg.DandanplayUseProxy = useProxy
			}
			if dProxy, ok := req.DraftValues["dandanplayProxyUrl"].(string); ok {
				draftCfg.DandanplayProxyURL = strings.TrimSpace(dProxy)
			}
			if dProxyKey, ok := req.DraftValues["dandanplayProxyApiKey"].(string); ok && strings.TrimSpace(dProxyKey) != "" {
				draftCfg.DandanplayProxyAPIKey = strings.TrimSpace(dProxyKey)
				draftDandanKeyProvided = true
			}
			if appID, ok := req.DraftValues["dandanplayAppId"].(string); ok {
				draftCfg.DandanplayAppID = strings.TrimSpace(appID)
			}
			if appSecret, ok := req.DraftValues["dandanplayAppSecret"].(string); ok && strings.TrimSpace(appSecret) != "" {
				draftCfg.DandanplayAppSecret = strings.TrimSpace(appSecret)
			}
			if allowInsec, ok := req.DraftValues["danmakuAllowInsecureHttpFallback"].(bool); ok {
				draftCfg.DanmakuAllowInsecureHTTP = allowInsec
			}
		}

		// Security: NEVER transmit previously saved/env API keys to a different draft endpoint URL.
		builtInDandanProxy := security.DandanplayProxyURL()
		savedDandanTarget := strings.TrimSpace(savedCfg.DandanplayProxyURL)
		if savedDandanTarget == "" {
			savedDandanTarget = builtInDandanProxy
		}
		draftDandanTarget := strings.TrimSpace(draftCfg.DandanplayProxyURL)
		if draftDandanTarget == "" {
			draftDandanTarget = builtInDandanProxy
		}
		if !draftDandanKeyProvided && !sameNormalizedEndpointURL(savedDandanTarget, draftDandanTarget) {
			draftCfg.DandanplayProxyAPIKey = ""
		}

		builtInBgmBase := security.BangumiGatewayAPIBaseURL()
		savedBgmTarget := strings.TrimSpace(savedCfg.BangumiGatewayURL)
		if savedBgmTarget == "" {
			savedBgmTarget = builtInBgmBase
		}
		draftBgmTarget := strings.TrimSpace(draftCfg.BangumiGatewayURL)
		if draftBgmTarget == "" {
			draftBgmTarget = builtInBgmBase
		}
		if !draftBgmKeyProvided && !sameNormalizedEndpointURL(savedBgmTarget, draftBgmTarget) {
			draftCfg.BangumiGatewayAPIKey = ""
		}

		fieldErrors := map[string]string{}
		var validationMsgs []string

		hasNetProxy := strings.TrimSpace(draftCfg.NetworkProxyURL) != ""

		// 1) Resolve DanDanPlay probe spec
		dandanSpec := connectionProbeSpec{
			label:       pickLocaleText(zh, "弹弹play", "Dandanplay"),
			apiKeyField: "dandanplayProxyApiKey",
			hasProxy:    hasNetProxy,
		}
		if draftCfg.DandanplayUseProxy {
			dandanSpec.isGateway = true
			dandanSpec.isDandanProxy = true
			builtInProxy := builtInDandanProxy
			customProxy := strings.TrimRight(strings.TrimSpace(draftCfg.DandanplayProxyURL), "/")
			switch {
			case customProxy != "":
				if verr := dandan.ValidateEndpointURL(customProxy, draftCfg.DanmakuAllowInsecureHTTP); verr != nil {
					msg := fmt.Sprintf(pickLocaleText(zh, "弹弹play 代理地址不合法：%v", "Invalid Dandanplay proxy URL: %v"), verr)
					fieldErrors["dandanplayProxyUrl"] = msg
					validationMsgs = append(validationMsgs, msg)
				} else {
					dandanSpec.targetURL = customProxy
					if builtInProxy != "" && sameNormalizedEndpointURL(customProxy, builtInProxy) {
						dandanSpec.isBuiltIn = true
					}
					key := strings.TrimSpace(draftCfg.DandanplayProxyAPIKey)
					if dandanSpec.isBuiltIn && key == "" {
						key = security.GatewayAPIKey()
					}
					if key != "" {
						dandanSpec.authHeader = "Authorization"
						dandanSpec.authValue = "Bearer " + key
					}
				}
			case builtInProxy != "":
				if verr := dandan.ValidateEndpointURL(builtInProxy, draftCfg.DanmakuAllowInsecureHTTP); verr != nil {
					msg := fmt.Sprintf(pickLocaleText(zh, "弹弹play 代理地址不合法：%v", "Invalid Dandanplay proxy URL: %v"), verr)
					fieldErrors["dandanplayProxyUrl"] = msg
					validationMsgs = append(validationMsgs, msg)
				} else {
					dandanSpec.targetURL = builtInProxy
					dandanSpec.isBuiltIn = true
					key := strings.TrimSpace(draftCfg.DandanplayProxyAPIKey)
					if key == "" {
						key = security.GatewayAPIKey()
					}
					if key != "" {
						dandanSpec.authHeader = "Authorization"
						dandanSpec.authValue = "Bearer " + key
					}
				}
			default:
				msg := pickLocaleText(zh,
					"已开启弹弹play 代理但未配置代理地址（请填写自建 cfdanban 地址，例如 https://api.example.com/dandan）",
					"Dandanplay proxy is enabled without a URL (enter your cfdanban /dandan endpoint)")
				fieldErrors["dandanplayProxyUrl"] = msg
				validationMsgs = append(validationMsgs, msg)
			}
		} else {
			base := strings.TrimRight(strings.TrimSpace(draftCfg.DandanplayBaseURL), "/")
			if base == "" {
				base = config.DefaultDandanplayBaseURL
			}
			if verr := dandan.ValidateEndpointURL(base, draftCfg.DanmakuAllowInsecureHTTP); verr != nil {
				msg := fmt.Sprintf(pickLocaleText(zh, "弹弹play 接口地址不合法：%v", "Invalid Dandanplay base URL: %v"), verr)
				fieldErrors["dandanplayBaseUrl"] = msg
				validationMsgs = append(validationMsgs, msg)
			} else {
				hasID := strings.TrimSpace(draftCfg.DandanplayAppID) != ""
				hasSecret := strings.TrimSpace(draftCfg.DandanplayAppSecret) != ""
				if strings.EqualFold(base, config.DefaultDandanplayBaseURL) {
					switch {
					case !hasID && !hasSecret:
						dandanSpec.skipSummaryMsg = pickLocaleText(zh,
							"弹弹play: 未配置凭证（本地 .xml 弹幕可用）",
							"Dandanplay: no credentials configured (local .xml works)")
					case !hasID:
						msg := pickLocaleText(zh, "已填写 AppSecret 但缺少 AppID", "AppSecret is set, but AppID is missing")
						fieldErrors["dandanplayAppId"] = msg
						validationMsgs = append(validationMsgs, msg)
					case !hasSecret:
						msg := pickLocaleText(zh, "已填写 AppID 但缺少 AppSecret", "AppID is set, but AppSecret is missing")
						fieldErrors["dandanplayAppSecret"] = msg
						validationMsgs = append(validationMsgs, msg)
					default:
						dandanSpec.targetURL = base
					}
				} else {
					dandanSpec.targetURL = base
				}
			}
		}

		// 2) Resolve Bangumi probe spec
		bgmSpec := connectionProbeSpec{
			label:       "Bangumi",
			apiKeyField: "bangumiGatewayApiKey",
			hasProxy:    hasNetProxy,
		}
		preset := strings.ToUpper(strings.TrimSpace(draftCfg.BangumiSourcePreset))
		var bgmField string
		switch preset {
		case "", "OFFICIAL", "GATEWAY", "CUSTOM":
		default:
			msg := pickLocaleText(zh,
				"Bangumi 预设必须为 GATEWAY、OFFICIAL 或 CUSTOM",
				"Bangumi source preset must be GATEWAY, OFFICIAL, or CUSTOM")
			fieldErrors["bangumiSourcePreset"] = msg
			validationMsgs = append(validationMsgs, msg)
		}
		if preset == "GATEWAY" {
			builtInBase := builtInBgmBase
			gw := strings.TrimRight(strings.TrimSpace(draftCfg.BangumiGatewayURL), "/")
			if gw != "" {
				bgmSpec.targetURL = gw
				bgmSpec.isGateway = true
				bgmField = "bangumiGatewayUrl"
				if builtInBase != "" && sameNormalizedEndpointURL(gw, builtInBase) {
					bgmSpec.isBuiltIn = true
				}
				key := strings.TrimSpace(draftCfg.BangumiGatewayAPIKey)
				if bgmSpec.isBuiltIn && key == "" {
					key = security.GatewayAPIKey()
				}
				if key != "" {
					bgmSpec.authHeader = "X-API-Key"
					bgmSpec.authValue = key
				}
			} else if builtInBase != "" {
				bgmSpec.targetURL = builtInBase
				bgmSpec.isGateway = true
				bgmSpec.isBuiltIn = true
				bgmField = "bangumiGatewayUrl"
				key := strings.TrimSpace(draftCfg.BangumiGatewayAPIKey)
				if key == "" {
					key = security.GatewayAPIKey()
				}
				if key != "" {
					bgmSpec.authHeader = "X-API-Key"
					bgmSpec.authValue = key
				}
			} else {
				bgmSpec.label = pickLocaleText(zh, "Bangumi（未配网关，已测官方直连）", "Bangumi (no relay URL; tested Official Direct)")
				bgmSpec.targetURL = strings.TrimRight(strings.TrimSpace(draftCfg.BangumiOfficialBaseURL), "/")
				if bgmSpec.targetURL == "" {
					bgmSpec.targetURL = config.DefaultBangumiOfficialBase
				}
				bgmField = "bangumiOfficialBaseUrl"
			}
		} else {
			bgmSpec.targetURL = strings.TrimRight(strings.TrimSpace(draftCfg.BangumiOfficialBaseURL), "/")
			if bgmSpec.targetURL == "" {
				bgmSpec.targetURL = config.DefaultBangumiOfficialBase
			}
			bgmField = "bangumiOfficialBaseUrl"
		}
		if bgmSpec.targetURL != "" {
			if verr := dandan.ValidateEndpointURL(bgmSpec.targetURL, draftCfg.DanmakuAllowInsecureHTTP); verr != nil {
				msg := fmt.Sprintf(pickLocaleText(zh, "Bangumi 目标地址不合法：%v", "Invalid Bangumi URL: %v"), verr)
				if bgmField != "" {
					fieldErrors[bgmField] = msg
				}
				validationMsgs = append(validationMsgs, msg)
			}
		}

		if len(validationMsgs) > 0 {
			res := AdminActionResult{
				OK:      false,
				Message: strings.Join(validationMsgs, " | "),
			}
			if len(fieldErrors) > 0 {
				res.FieldErrors = fieldErrors
			}
			return res
		}

		// 3) Run DanDanPlay & Bangumi probes concurrently (4s shared timeout)
		client := config.BuildHTTPClient(4*time.Second, draftCfg.NetworkProxyURL)
		tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()

		var dandanRes, bgmRes connectionProbeOutcome
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			dandanRes = runConnectionProbe(tctx, client, dandanSpec, zh)
		}()
		go func() {
			defer wg.Done()
			bgmRes = runConnectionProbe(tctx, client, bgmSpec, zh)
		}()
		wg.Wait()

		if dandanRes.fieldKey != "" && dandanRes.fieldError != "" {
			fieldErrors[dandanRes.fieldKey] = dandanRes.fieldError
		}
		if bgmRes.fieldKey != "" && bgmRes.fieldError != "" {
			fieldErrors[bgmRes.fieldKey] = bgmRes.fieldError
		}
		res := AdminActionResult{
			OK:      dandanRes.ok && bgmRes.ok,
			Message: dandanRes.summary + " | " + bgmRes.summary,
		}
		if len(fieldErrors) > 0 {
			res.FieldErrors = fieldErrors
		}
		return res

	default:
		if e.offline {
			return AdminActionResult{
				OK: false,
				Message: fmt.Sprintf(pickLocaleText(zh,
					"动作 %q 仅在 mpv 播放视频时可用（当前为离线设置模式）",
					"Action %q is only available while mpv is playing (currently in offline settings mode)"), req.ActionID),
			}
		}
		return AdminActionResult{
			OK:      false,
			Message: fmt.Sprintf(pickLocaleText(zh, "未知动作：%s", "Unknown action: %s"), req.ActionID),
		}
	}
}

func toRepliesPayload(in []bangumi.EpisodeReply) []ReplyPayload {
	out := make([]ReplyPayload, 0, len(in))
	for _, r := range in {
		out = append(out, ReplyPayload{
			ID:        strconv.FormatInt(r.ID, 10),
			Author:    r.Author,
			CreatedAt: r.CreatedAt,
			Content:   r.Content,
		})
	}
	return out
}

func sortThreadsCopy(in []bangumi.EpisodeCommentThread, mode string) []bangumi.EpisodeCommentThread {
	out := append([]bangumi.EpisodeCommentThread(nil), in...)
	switch mode {
	case "hot":
		sort.SliceStable(out, func(i, j int) bool {
			si := out[i].ReactionCount + len(out[i].Replies)*2
			sj := out[j].ReactionCount + len(out[j].Replies)*2
			if si != sj {
				return si > sj
			}
			return out[i].CreatedAt > out[j].CreatedAt
		})
	case "latest":
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].CreatedAt > out[j].CreatedAt
		})
	}
	return out
}

// GetCommentsOrTriggerLazyLoad explicitly triggers Bangumi lazy attribution if needed
// and returns a 5-state snapshot with typed RichText ASTs and string IDs.
func (e *Engine) GetCommentsOrTriggerLazyLoad(ctx context.Context, sortMode string, forceRefresh bool) (CommentsSnapshot, error) {
	if e.offline {
		return CommentsSnapshot{}, ErrOfflineAdminOnly
	}
	if sortMode != "hot" && sortMode != "latest" {
		sortMode = "default"
	}
	var out CommentsSnapshot
	err := e.runSync(ctx, func() {
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		if e.currentPath != "" && !e.commentsState.Loading && (forceRefresh || (e.commentsState.SubjectID == nil && !e.commentsState.Conflict && e.commentsState.ErrorText == "")) {
			e.reloadCommentsAttribution(runCtx)
		}

		var status string
		switch {
		case e.commentsState.Loading:
			status = "loading"
		case e.commentsState.ErrorText != "":
			status = "error"
		case e.commentsState.Conflict:
			status = "conflict"
		case e.commentsState.SubjectID != nil && *e.commentsState.SubjectID > 0:
			status = "ready"
		default:
			status = "unmatched"
		}

		srcThreads := e.rawThreads
		if len(srcThreads) == 0 {
			srcThreads = e.commentsState.Threads
		}
		sorted := sortThreadsCopy(srcThreads, sortMode)
		threads := make([]ThreadPayload, 0, len(sorted))
		for _, th := range sorted {
			threads = append(threads, ThreadPayload{
				ID:            strconv.FormatInt(th.ID, 10),
				Author:        th.Author,
				CreatedAt:     th.CreatedAt,
				Content:       th.Content,
				Replies:       toRepliesPayload(th.Replies),
				ReactionCount: th.ReactionCount,
			})
		}

		var subjID, epID int64
		if e.commentsState.SubjectID != nil {
			subjID = *e.commentsState.SubjectID
		}
		if e.commentsState.EpisodeID != nil {
			epID = *e.commentsState.EpisodeID
		}
		out = CommentsSnapshot{
			Status:       status,
			Error:        e.commentsState.ErrorText,
			SubjectID:    subjID,
			SubjectTitle: e.commentsState.SubjectTitle,
			EpisodeID:    epID,
			EpisodeTitle: e.commentsState.EpisodeTitle,
			EpisodeSort:  e.commentsState.EpisodeSort,
			SortMode:     sortMode,
			Total:        len(threads),
			Threads:      threads,
		}
	})
	return out, err
}

// GetReviewsPage implements stateless cursor-based pagination safe for multiple concurrent Companion devices.
func (e *Engine) GetReviewsPage(ctx context.Context, cursor string) (ReviewsSnapshot, error) {
	if e.offline {
		return ReviewsSnapshot{}, ErrOfflineAdminOnly
	}
	const pageSize = 20
	offset := 0
	if c := strings.TrimSpace(cursor); c != "" {
		if n, perr := strconv.Atoi(c); perr == nil && n >= 0 {
			offset = n
		}
	}

	var sid int64
	var subjectTitle string
	var status string
	var errText string
	var cachedPage []bangumi.SubjectReviewSummary
	var cachedTotal int

	err := e.runSync(ctx, func() {
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		if e.currentPath != "" && e.commentsState.SubjectID == nil && !e.commentsState.Loading && !e.commentsState.Conflict {
			e.reloadCommentsAttribution(runCtx)
		}
		subjectTitle = e.commentsState.SubjectTitle
		errText = e.commentsState.ErrorText
		if e.commentsState.SubjectID != nil && *e.commentsState.SubjectID > 0 {
			sid = *e.commentsState.SubjectID
			status = "ready"
			if offset == 0 && len(e.commentsState.Reviews) > 0 {
				end := pageSize
				if end > len(e.commentsState.Reviews) {
					end = len(e.commentsState.Reviews)
				}
				cachedPage = append([]bangumi.SubjectReviewSummary(nil), e.commentsState.Reviews[:end]...)
				cachedTotal = e.commentsState.ReviewTotal
			}
			return
		}
		switch {
		case e.commentsState.Loading:
			status = "loading"
		case e.commentsState.ErrorText != "":
			status = "error"
		case e.commentsState.Conflict:
			status = "conflict"
		default:
			status = "unmatched"
		}
	})
	if err != nil {
		return ReviewsSnapshot{}, err
	}
	if status != "ready" || sid <= 0 {
		return ReviewsSnapshot{
			Status:       status,
			Error:        errText,
			SubjectTitle: subjectTitle,
		}, nil
	}

	pageItems := cachedPage
	total := cachedTotal
	if len(pageItems) == 0 {
		svc := e.svc()
		fetched, fetchedTotal, ferr := svc.comments.GetSubjectReviews(ctx, sid, pageSize, offset)
		if ferr != nil {
			return ReviewsSnapshot{
				Status:       "error",
				Error:        ferr.Error(),
				SubjectTitle: subjectTitle,
			}, nil
		}
		pageItems = fetched
		total = fetchedTotal
		if offset == 0 {
			_ = e.runSync(ctx, func() {
				if e.commentsState.SubjectID != nil && *e.commentsState.SubjectID == sid && len(e.commentsState.Reviews) == 0 {
					e.commentsState.Reviews = append([]bangumi.SubjectReviewSummary(nil), fetched...)
					e.commentsState.ReviewTotal = fetchedTotal
				}
			})
		}
	}

	revs := make([]ReviewSummaryPayload, 0, len(pageItems))
	for _, r := range pageItems {
		revs = append(revs, ReviewSummaryPayload{
			ID:        strconv.FormatInt(r.BlogID, 10),
			Author:    r.Author,
			Title:     r.Title,
			Summary:   r.Summary,
			Replies:   r.Replies,
			UpdatedAt: r.UpdatedAt,
		})
	}
	nextCursor := ""
	if len(revs) > 0 && offset+len(revs) < total {
		nextCursor = strconv.Itoa(offset + len(revs))
	}
	return ReviewsSnapshot{
		Status:       "ready",
		SubjectTitle: subjectTitle,
		Total:        total,
		NextCursor:   nextCursor,
		Reviews:      revs,
	}, nil
}

func (e *Engine) GetReviewDetailByID(ctx context.Context, blogID int64) (*ReviewDetailPayload, error) {
	if e.offline {
		return nil, ErrOfflineAdminOnly
	}
	if blogID <= 0 {
		return nil, errors.New("invalid blogId")
	}
	svc := e.svc()
	detail, err := svc.comments.GetReviewDetail(ctx, blogID)
	if err != nil {
		return nil, err
	}
	if detail == nil {
		return nil, errors.New("review not found")
	}
	return &ReviewDetailPayload{
		ID:       strconv.FormatInt(detail.BlogID, 10),
		Title:    detail.Title,
		Author:   detail.Author,
		Content:  detail.Content,
		Comments: toRepliesPayload(detail.Comments),
	}, nil
}

// SearchMatch searches Bangumi subjects or Dandanplay anime entries for Companion browser drill-down.
func (e *Engine) SearchMatch(ctx context.Context, target, keyword string) ([]MatchSearchItem, error) {
	if e.offline {
		return nil, ErrOfflineAdminOnly
	}
	kw := strings.TrimSpace(keyword)
	if kw == "" {
		return nil, errors.New("empty search keyword")
	}
	svc := e.svc()
	if target == "bangumi" {
		var res []bangumi.Candidate
		var err error
		if sid, perr := strconv.ParseInt(kw, 10, 64); perr == nil && sid > 0 {
			var subj *bangumi.Candidate
			subj, err = svc.catalog.GetSubject(ctx, sid)
			if err == nil && subj != nil {
				res = []bangumi.Candidate{*subj}
			}
		} else if extCat, ok := svc.catalog.(bangumi.ExtendedCatalog); ok {
			res, err = extCat.SearchWithTypes(ctx, kw, 20, []int{2, 6})
		} else {
			res, err = svc.catalog.Search(ctx, kw, 20)
		}
		if err != nil {
			return nil, err
		}
		out := make([]MatchSearchItem, 0, len(res))
		for _, r := range res {
			sub := fmt.Sprintf("bgm#%d", r.SubjectID)
			if r.Date != nil && *r.Date != "" {
				sub += " · " + *r.Date
			}
			out = append(out, MatchSearchItem{ID: r.SubjectID, Title: r.Title, Subtitle: sub})
		}
		return out, nil
	}
	res, err := svc.dandan.SearchAnime(ctx, kw)
	if err != nil {
		return nil, err
	}
	out := make([]MatchSearchItem, 0, len(res))
	for _, a := range res {
		out = append(out, MatchSearchItem{ID: a.AnimeID, Title: a.AnimeTitle, Subtitle: a.Type})
	}
	return out, nil
}

// ListMatchEpisodes returns episodes for a Dandanplay anime entry (level 2 of browser drill-down).
func (e *Engine) ListMatchEpisodes(ctx context.Context, animeID int64) (string, []MatchEpisodeItem, error) {
	if e.offline {
		return "", nil, ErrOfflineAdminOnly
	}
	if animeID <= 0 {
		return "", nil, errors.New("invalid animeId")
	}
	svc := e.svc()
	bgmAnime, err := svc.dandan.Bangumi(ctx, animeID)
	if err != nil {
		return "", nil, err
	}
	if bgmAnime == nil {
		return "", nil, errors.New("anime not found")
	}
	eps := make([]MatchEpisodeItem, 0, len(bgmAnime.Episodes))
	for _, ep := range bgmAnime.Episodes {
		eps = append(eps, MatchEpisodeItem{
			EpisodeID:     ep.EpisodeID,
			EpisodeNumber: ep.EpisodeNumber,
			EpisodeTitle:  ep.EpisodeTitle,
		})
	}
	return bgmAnime.AnimeTitle, eps, nil
}

// SelectMatch binds either a Bangumi subject or a Dandanplay anime/episode (updates match cache only; zero config writes).
func (e *Engine) SelectMatch(ctx context.Context, req MatchSelectRequest) (LiveStateSnapshot, error) {
	if e.offline {
		return LiveStateSnapshot{}, ErrOfflineAdminOnly
	}
	var mediaPath, mediaTitle, ck string
	var hashTimeout int
	var gen int64
	if err := e.runSync(ctx, func() {
		mediaPath = e.currentPath
		mediaTitle = e.mediaTitle
		ck = e.cacheKey
		hashTimeout = e.cfg.HashTimeoutMillis
		gen = e.fileGen
	}); err != nil {
		return LiveStateSnapshot{}, err
	}

	svc := e.svc()
	safeMediaPath := SanitizeURLForStorage(mediaPath)
	if ck == safeMediaPath && mediaPath != "" {
		ck, _, _ = stableCacheKeyForPath(ctx, mediaPath, hashTimeout)
	}
	mctx := buildMediaPipelineContext(mediaPath, mediaTitle)

	if req.Target == "bangumi" {
		if req.SubjectID <= 0 {
			return LiveStateSnapshot{}, errors.New("invalid subjectId")
		}
		subjID := req.SubjectID
		sigCopy := mctx.signals
		attrib := svc.resolver.Resolve(ctx, bangumi.AttributionRequest{
			CacheKey:        ck,
			FileName:        mctx.fileName,
			EpisodeHint:     mctx.epHint,
			SeasonHint:      mctx.seasonHint,
			ManualSubjectID: &subjID,
			Signals:         &sigCopy,
			FolderCacheKey:  mctx.folderCacheKey,
		})
		var th []bangumi.EpisodeCommentThread
		var lerr string
		if attrib.EpisodeID != nil && *attrib.EpisodeID > 0 {
			loaded, err := svc.comments.GetEpisodeComments(ctx, *attrib.EpisodeID)
			if err != nil {
				lerr = err.Error()
			} else {
				th = loaded
			}
		}
		var snap LiveStateSnapshot
		err := e.runSync(ctx, func() {
			if e.fileGen != gen {
				snap = e.buildLiveStateLocked()
				return
			}
			runCtx := e.runCtx
			if runCtx == nil {
				runCtx = ctx
			}
			e.manualAttrEpoch++
			if e.cacheKey == safeMediaPath && ck != "" {
				e.cacheKey = ck
			}
			noConflict := false
			e.applyAttributionState(attrib, th, lerr, true, &noConflict)
			// Bidirectional linkage (Bangumi -> Dandanplay): rescue danmaku identically to OSD
			rescueTitle := strings.TrimSpace(attrib.SubjectTitle)
			if rescueTitle == "" {
				rescueTitle = strings.TrimSpace(req.EpisodeTitle)
			}
			e.rescueDanmakuFromBangumiAsync(runCtx, e.activeFileCtx(runCtx), gen, mctx, subjID, rescueTitle)
			e.notifyObserver("anime.comments")
			e.notifyObserver("anime.schema")
			snap = e.buildLiveStateLocked()
		})
		return snap, err
	}

	if req.Target == "danmaku" {
		epID := req.EpisodeID
		epNum := req.EpisodeNum
		epTitle := req.EpisodeTitle
		animeTitle := req.AnimeTitle
		animeID := req.AnimeID
		var linkedURL string
		if epID <= 0 {
			if animeID <= 0 {
				return LiveStateSnapshot{}, errors.New("missing animeId or episodeId")
			}
			bgmAnime, err := svc.dandan.Bangumi(ctx, animeID)
			if err != nil || bgmAnime == nil {
				return LiveStateSnapshot{}, fmt.Errorf("failed to resolve anime episodes: %w", err)
			}
			animeTitle = bgmAnime.AnimeTitle
			linkedURL = bgmAnime.BangumiURL
			eps := make([]match.Episode, len(bgmAnime.Episodes))
			for i, ep := range bgmAnime.Episodes {
				num := ep.EpisodeNumber
				eps[i] = match.Episode{EpisodeID: ep.EpisodeID, EpisodeNumber: &num, EpisodeTitle: ep.EpisodeTitle}
			}
			loc := match.LocateEpisodeWithHints(eps, mctx.fileName, mctx.epHint, nil, 0, false, true, mctx.signals.SiblingMinEpisode, mctx.signals.IsSpecial, mctx.signals.SpecialIndex, mctx.signals.EpisodeDecimalHint)
			if loc == nil {
				return LiveStateSnapshot{}, errors.New("episode_pick_required")
			}
			epID = loc.EpisodeID
			if loc.EpisodeNumber != nil {
				epNum = *loc.EpisodeNumber
			}
			epTitle = loc.EpisodeTitle
		}
		bindRes, err := e.bindManualDanmakuEpisode(ctx, svc, ck, mctx, animeID, animeTitle, epID, epNum, epTitle, linkedURL)
		if err != nil {
			return LiveStateSnapshot{}, err
		}
		var snap LiveStateSnapshot
		rerr := e.runSync(ctx, func() {
			if e.fileGen != gen {
				snap = e.buildLiveStateLocked()
				return
			}
			runCtx := e.runCtx
			if runCtx == nil {
				runCtx = ctx
			}
			e.manualDanmakuEpoch++
			e.applyManualDanmakuBindLocked(runCtx, bindRes, safeMediaPath, ck)
			if bindRes.autoBangumiCleared {
				e.notifyObserver("anime.comments")
			} else {
				e.notifyObserver("anime.state")
			}
			e.notifyObserver("anime.schema")
			snap = e.buildLiveStateLocked()
		})
		return snap, rerr
	}

	return LiveStateSnapshot{}, fmt.Errorf("unsupported match target %q", req.Target)
}

var _ = dandan.ModeScroll
