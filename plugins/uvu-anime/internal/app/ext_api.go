package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

// LiveStateSnapshot is the sanitized live state of a 1:1 playback instance.
type LiveStateSnapshot struct {
	DisplayName         string        `json:"displayName"`
	MediaTitle          string        `json:"mediaTitle"`
	SanitizedPath       string        `json:"sanitizedPath,omitempty"`
	Paused              bool          `json:"paused"`
	TimePos             float64       `json:"timePos"`
	Duration            float64       `json:"duration"`
	Volume              float64       `json:"volume"`
	Speed               float64       `json:"speed"`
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
	Config              config.Config `json:"config"`
}

// CompanionStateSnapshot omits local paths and sensitive config fields for LAN clients.
type CompanionStateSnapshot struct {
	DisplayName         string  `json:"displayName"`
	MediaTitle          string  `json:"mediaTitle"`
	Paused              bool    `json:"paused"`
	TimePos             float64 `json:"timePos"`
	Duration            float64 `json:"duration"`
	Volume              float64 `json:"volume"`
	Speed               float64 `json:"speed"`
	RenderMode          string  `json:"renderMode"`
	DanmakuEnabled      bool    `json:"danmakuEnabled"`
	DanmakuCount        int     `json:"danmakuCount"`
	DanmakuOpacity      float64 `json:"danmakuOpacity"`
	DanmakuFontSize     float64 `json:"danmakuFontSize"`
	OffsetSec           float64 `json:"offsetSec"`
	MatchTitle          string  `json:"matchTitle"`
	BangumiSubjectID    int64   `json:"bangumiSubjectId"`
	BangumiSubjectTitle string  `json:"bangumiSubjectTitle"`
	BangumiEpisodeID    int64   `json:"bangumiEpisodeId"`
	BangumiEpisodeTitle string  `json:"bangumiEpisodeTitle"`
	BangumiEpisodeSort  *int    `json:"bangumiEpisodeSort,omitempty"`
	BangumiConflict     bool    `json:"bangumiConflict"`
	BangumiLoading      bool    `json:"bangumiLoading"`
}

func (s LiveStateSnapshot) ToCompanion() CompanionStateSnapshot {
	return CompanionStateSnapshot{
		DisplayName:         s.DisplayName,
		MediaTitle:          s.MediaTitle,
		Paused:              s.Paused,
		TimePos:             s.TimePos,
		Duration:            s.Duration,
		Volume:              s.Volume,
		Speed:               s.Speed,
		RenderMode:          s.RenderMode,
		DanmakuEnabled:      s.DanmakuEnabled,
		DanmakuCount:        s.DanmakuCount,
		DanmakuOpacity:      s.Config.DanmakuOpacity,
		DanmakuFontSize:     s.Config.DanmakuFontSize,
		OffsetSec:           s.OffsetSec,
		MatchTitle:          s.MatchTitle,
		BangumiSubjectID:    s.BangumiSubjectID,
		BangumiSubjectTitle: s.BangumiSubjectTitle,
		BangumiEpisodeID:    s.BangumiEpisodeID,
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

type PlaybackAction struct {
	Action string  `json:"action"` // toggle_pause | set_pause | seek_rel | seek_abs | volume_delta | set_volume | offset_delta | toggle_danmaku
	Value  float64 `json:"value,omitempty"`
	Bool   *bool   `json:"bool,omitempty"`
}

type ReplyPayload struct {
	ID        int64            `json:"id"`
	Author    string           `json:"author"`
	CreatedAt int64            `json:"createdAt"`
	Content   bangumi.RichText `json:"content"`
}

type ThreadPayload struct {
	ID            int64            `json:"id"`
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
	ID        int64  `json:"id"`
	BlogID    int64  `json:"blogId"`
	Author    string `json:"author"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Replies   int    `json:"replies"`
	UpdatedAt int64  `json:"updatedAt"`
}

type ReviewsSnapshot struct {
	Status       string                 `json:"status"` // loading | ready | unmatched | conflict | error
	Error        string                 `json:"error,omitempty"`
	SubjectID    int64                  `json:"subjectId,omitempty"`
	SubjectTitle string                 `json:"subjectTitle,omitempty"`
	Total        int                    `json:"total"`
	HasMore      bool                   `json:"hasMore"`
	Reviews      []ReviewSummaryPayload `json:"reviews"`
}

type ReviewDetailPayload struct {
	BlogID   int64            `json:"blogId"`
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

// runSync executes fn on the Engine's single event-loop goroutine and never deadlocks
// even if ctx cancels, mpv IPC closes, or Engine.Run exits simultaneously.
func (e *Engine) runSync(ctx context.Context, fn func()) error {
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
	cfgCopy := e.cfg
	cfgCopy.DanmakuOffsetSec = config.ClampOffsetSec(e.sessionOffsetSec)

	return LiveStateSnapshot{
		DisplayName:         display,
		MediaTitle:          e.mediaTitle,
		SanitizedPath:       safePath,
		Paused:              e.paused,
		TimePos:             e.currentVideoTime(),
		Duration:            e.durationSec,
		Volume:              e.volume,
		Speed:               e.speed,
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
	var snap LiveStateSnapshot
	err := e.runSync(ctx, func() {
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		needRefresh := false
		toggledEnable := false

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
		if patch.DanmakuFontName != nil && strings.TrimSpace(*patch.DanmakuFontName) != "" {
			e.cfg.DanmakuFontName = strings.TrimSpace(*patch.DanmakuFontName)
			needRefresh = true
		}
		if patch.HUDFontName != nil && strings.TrimSpace(*patch.HUDFontName) != "" {
			e.cfg.HUDFontName = strings.TrimSpace(*patch.HUDFontName)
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
				e.cfg.DanmakuChConvert = v
				needRefresh = true
			}
		}
		if patch.DanmakuOffsetSec != nil {
			e.sessionOffsetSec = config.ClampOffsetSec(*patch.DanmakuOffsetSec)
			e.cfg.DanmakuOffsetSec = e.sessionOffsetSec
			needRefresh = true
		}
		if patch.CommentsAutoPause != nil {
			e.cfg.CommentsAutoPause = *patch.CommentsAutoPause
		}

		if needRefresh {
			e.prepared = nil
			e.assDirty = true
			if toggledEnable {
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
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		newCfg.DebugState = e.cfg.DebugState
		if e.cfg.CacheDir != "" && newCfg.CacheDir == "" {
			newCfg.CacheDir = e.cfg.CacheDir
		}
		e.cfg = newCfg
		e.sessionOffsetSec = config.ClampOffsetSec(newCfg.DanmakuOffsetSec)
		e.prepared = nil
		e.assDirty = true
		e.refreshRenderMode(runCtx)
		e.syncDebugState(runCtx, true)
		e.notifyObserver("anime.state")
		snap = e.buildLiveStateLocked()
	})
	return snap, err
}

// ValidateConfigJSON validates and normalizes candidate uvu_plugin.json content on behalf of Studio.
func ValidateConfigJSON(raw json.RawMessage) ([]byte, []string, error) {
	cfg := config.DefaultConfig()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, nil, fmt.Errorf("invalid JSON config: %w", err)
	}
	var errs []string
	if cfg.DanmakuOpacity < 0 || cfg.DanmakuOpacity > 1 {
		errs = append(errs, "danmakuOpacity must be between 0.0 and 1.0")
	}
	if cfg.DanmakuFontSize < 12 || cfg.DanmakuFontSize > 96 {
		errs = append(errs, "danmakuFontSize must be between 12 and 96")
	}
	if cfg.DanmakuDurationSec < 2 || cfg.DanmakuDurationSec > 20 {
		errs = append(errs, "danmakuDurationSec must be between 2 and 20")
	}
	if cfg.DanmakuMaxLines < 1 || cfg.DanmakuMaxLines > 30 {
		errs = append(errs, "danmakuMaxLines must be between 1 and 30")
	}
	if cfg.DanmakuAreaRatio < 0.25 || cfg.DanmakuAreaRatio > 1.0 {
		errs = append(errs, "danmakuAreaRatio must be between 0.25 and 1.0")
	}
	if cfg.DanmakuOffsetSec < -60 || cfg.DanmakuOffsetSec > 60 {
		errs = append(errs, "danmakuOffsetSec must be between -60 and 60")
	}
	if cfg.DanmakuChConvert < 0 || cfg.DanmakuChConvert > 2 {
		errs = append(errs, "danmakuChConvert must be 0, 1, or 2")
	}
	if strings.TrimSpace(cfg.NetworkProxyURL) != "" {
		if norm, ok := config.ValidateNetworkProxyURL(cfg.NetworkProxyURL); !ok {
			errs = append(errs, "networkProxyUrl must be http://host:port or socks5://host:port without credentials")
		} else {
			cfg.NetworkProxyURL = norm
		}
	}
	switch strings.ToUpper(strings.TrimSpace(cfg.BangumiSourcePreset)) {
	case "", "GATEWAY", "OFFICIAL", "CUSTOM":
		if strings.TrimSpace(cfg.BangumiSourcePreset) == "" {
			cfg.BangumiSourcePreset = "GATEWAY"
		} else {
			cfg.BangumiSourcePreset = strings.ToUpper(strings.TrimSpace(cfg.BangumiSourcePreset))
		}
	default:
		errs = append(errs, "bangumiSourcePreset must be GATEWAY, OFFICIAL, or CUSTOM")
	}
	if len(errs) > 0 {
		return nil, errs, errors.New(strings.Join(errs, "; "))
	}
	if strings.TrimSpace(cfg.DanmakuFontName) == "" {
		cfg.DanmakuFontName = config.DefaultFontNameForOS()
	}
	if strings.TrimSpace(cfg.HUDFontName) == "" {
		cfg.HUDFontName = cfg.DanmakuFontName
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return append(out, '\n'), nil, nil
}

// ExecutePlaybackAction executes strictly whitelisted safe playback commands.
func (e *Engine) ExecutePlaybackAction(ctx context.Context, act PlaybackAction) (LiveStateSnapshot, error) {
	var snap LiveStateSnapshot
	var actErr error
	err := e.runSync(ctx, func() {
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		switch act.Action {
		case "toggle_pause":
			next := !e.paused
			if serr := e.ipc.SetProperty(runCtx, "pause", next); serr != nil {
				actErr = serr
			} else {
				e.paused = next
			}
		case "set_pause":
			if act.Bool == nil {
				actErr = errors.New("missing bool for set_pause")
				return
			}
			if serr := e.ipc.SetProperty(runCtx, "pause", *act.Bool); serr != nil {
				actErr = serr
			} else {
				e.paused = *act.Bool
			}
		case "seek_rel":
			delta := math.Max(-600, math.Min(600, act.Value))
			_, actErr = e.ipc.Command(runCtx, []any{"seek", delta, "relative"})
		case "seek_abs":
			pos := math.Max(0, act.Value)
			_, actErr = e.ipc.Command(runCtx, []any{"seek", pos, "absolute"})
		case "volume_delta":
			next := math.Max(0, math.Min(150, e.volume+act.Value))
			if serr := e.ipc.SetProperty(runCtx, "volume", next); serr != nil {
				actErr = serr
			} else {
				e.volume = next
			}
		case "set_volume":
			next := math.Max(0, math.Min(150, act.Value))
			if serr := e.ipc.SetProperty(runCtx, "volume", next); serr != nil {
				actErr = serr
			} else {
				e.volume = next
			}
		case "offset_delta":
			delta := math.Max(-10, math.Min(10, act.Value))
			e.applyOffsetDelta(runCtx, delta)
		case "toggle_danmaku":
			e.dispatchCommand(runCtx, "toggle_danmaku", "")
		default:
			actErr = fmt.Errorf("unsupported playback action %q", act.Action)
			return
		}
		if actErr == nil {
			e.notifyObserver("anime.state")
		}
		snap = e.buildLiveStateLocked()
	})
	if err != nil {
		return snap, err
	}
	return snap, actErr
}

func toRepliesPayload(in []bangumi.EpisodeReply) []ReplyPayload {
	out := make([]ReplyPayload, 0, len(in))
	for _, r := range in {
		out = append(out, ReplyPayload{
			ID:        r.ID,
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
// (solving the empty companion screen when desktop C HUD hasn't been opened yet)
// and returns a 5-state snapshot with typed RichText ASTs.
func (e *Engine) GetCommentsOrTriggerLazyLoad(ctx context.Context, sortMode string, forceRefresh bool) (CommentsSnapshot, error) {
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
				ID:            th.ID,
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

// GetReviewsOrTriggerLazyLoad triggers lazy Bangumi attribution or subject review loading.
func (e *Engine) GetReviewsOrTriggerLazyLoad(ctx context.Context, loadMore bool) (ReviewsSnapshot, error) {
	var out ReviewsSnapshot
	err := e.runSync(ctx, func() {
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		if e.currentPath != "" && e.commentsState.SubjectID == nil && !e.commentsState.Loading && !e.commentsState.Conflict {
			e.reloadCommentsAttribution(runCtx)
		} else if e.commentsState.SubjectID != nil && *e.commentsState.SubjectID > 0 && !e.commentsState.Loading {
			if len(e.commentsState.Reviews) == 0 {
				e.loadReviewsAsync(runCtx)
			} else if loadMore && len(e.commentsState.Reviews) < e.commentsState.ReviewTotal {
				e.loadReviewsPageAsync(runCtx, true)
			}
		}

		var status string
		switch {
		case e.commentsState.Loading && len(e.commentsState.Reviews) == 0:
			status = "loading"
		case e.commentsState.ErrorText != "" && len(e.commentsState.Reviews) == 0:
			status = "error"
		case e.commentsState.Conflict:
			status = "conflict"
		case e.commentsState.SubjectID != nil && *e.commentsState.SubjectID > 0:
			status = "ready"
		default:
			status = "unmatched"
		}

		revs := make([]ReviewSummaryPayload, 0, len(e.commentsState.Reviews))
		for _, r := range e.commentsState.Reviews {
			revs = append(revs, ReviewSummaryPayload{
				ID:        r.ID,
				BlogID:    r.BlogID,
				Author:    r.Author,
				Title:     r.Title,
				Summary:   r.Summary,
				Replies:   r.Replies,
				UpdatedAt: r.UpdatedAt,
			})
		}
		var subjID int64
		if e.commentsState.SubjectID != nil {
			subjID = *e.commentsState.SubjectID
		}
		out = ReviewsSnapshot{
			Status:       status,
			Error:        e.commentsState.ErrorText,
			SubjectID:    subjID,
			SubjectTitle: e.commentsState.SubjectTitle,
			Total:        e.commentsState.ReviewTotal,
			HasMore:      len(revs) < e.commentsState.ReviewTotal,
			Reviews:      revs,
		}
	})
	return out, err
}

func (e *Engine) GetReviewDetailByID(ctx context.Context, blogID int64) (*ReviewDetailPayload, error) {
	if blogID <= 0 {
		return nil, errors.New("invalid blogId")
	}
	detail, err := e.comments.GetReviewDetail(ctx, blogID)
	if err != nil {
		return nil, err
	}
	if detail == nil {
		return nil, errors.New("review not found")
	}
	return &ReviewDetailPayload{
		BlogID:   detail.BlogID,
		Title:    detail.Title,
		Author:   detail.Author,
		Content:  detail.Content,
		Comments: toRepliesPayload(detail.Comments),
	}, nil
}

// SearchMatch searches Bangumi subjects or Dandanplay anime entries for two-level companion binding.
func (e *Engine) SearchMatch(ctx context.Context, target, keyword string) ([]MatchSearchItem, error) {
	kw := strings.TrimSpace(keyword)
	if kw == "" {
		return nil, errors.New("empty search keyword")
	}
	if target == "bangumi" {
		var res []bangumi.Candidate
		var err error
		if sid, perr := strconv.ParseInt(kw, 10, 64); perr == nil && sid > 0 {
			var subj *bangumi.Candidate
			subj, err = e.catalog.GetSubject(ctx, sid)
			if err == nil && subj != nil {
				res = []bangumi.Candidate{*subj}
			}
		} else if extCat, ok := e.catalog.(bangumi.ExtendedCatalog); ok {
			res, err = extCat.SearchWithTypes(ctx, kw, 20, []int{2, 6})
		} else {
			res, err = e.catalog.Search(ctx, kw, 20)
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
	res, err := e.dandan.SearchAnime(ctx, kw)
	if err != nil {
		return nil, err
	}
	out := make([]MatchSearchItem, 0, len(res))
	for _, a := range res {
		out = append(out, MatchSearchItem{ID: a.AnimeID, Title: a.AnimeTitle, Subtitle: a.Type})
	}
	return out, nil
}

// ListMatchEpisodes returns episodes for a Dandanplay anime entry (level 2 of two-level search/select).
func (e *Engine) ListMatchEpisodes(ctx context.Context, animeID int64) (string, []MatchEpisodeItem, error) {
	if animeID <= 0 {
		return "", nil, errors.New("invalid animeId")
	}
	bgmAnime, err := e.dandan.Bangumi(ctx, animeID)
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
		attrib := e.resolver.Resolve(ctx, bangumi.AttributionRequest{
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
			loaded, err := e.comments.GetEpisodeComments(ctx, *attrib.EpisodeID)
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
			e.manualAttrEpoch++
			if e.cacheKey == safeMediaPath && ck != "" {
				e.cacheKey = ck
			}
			noConflict := false
			e.applyAttributionState(attrib, th, lerr, true, &noConflict)
			e.notifyObserver("anime.comments")
			e.notifyObserver("anime.state")
			snap = e.buildLiveStateLocked()
		})
		return snap, err
	}

	if req.Target == "danmaku" {
		epID := req.EpisodeID
		epTitle := req.EpisodeTitle
		animeTitle := req.AnimeTitle
		animeID := req.AnimeID
		var linkedURL string
		if epID <= 0 {
			if animeID <= 0 {
				return LiveStateSnapshot{}, errors.New("missing animeId or episodeId")
			}
			bgmAnime, err := e.dandan.Bangumi(ctx, animeID)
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
			epTitle = loc.EpisodeTitle
		}
		comments, err := e.dandan.Comments(ctx, epID, true)
		if err != nil {
			return LiveStateSnapshot{}, err
		}
		if e.cache != nil && ck != "" {
			e.cache.SaveManualDanmaku(ck, bangumi.ManualDanmakuEntry{
				EpisodeID:    epID,
				AnimeID:      animeID,
				AnimeTitle:   animeTitle,
				EpisodeTitle: epTitle,
				MatchMethod:  "MANUAL",
				Manual:       true,
			})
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
			e.entries = comments
			e.prepared = nil
			e.assDirty = true
			e.matchTitle = strings.TrimSpace(animeTitle + " - " + epTitle)
			e.matchMethod = "MANUAL"
			e.dandanAnimeTitle = animeTitle
			e.dandanAnimeID = animeID
			if linkedURL != "" {
				e.dandanBangumiURL = linkedURL
			}
			e.refreshRenderMode(runCtx)
			e.notifyObserver("anime.state")
			snap = e.buildLiveStateLocked()
		})
		return snap, rerr
	}

	return LiveStateSnapshot{}, fmt.Errorf("unsupported match target %q", req.Target)
}

// Keep unused dandan import referenced cleanly if needed.
var _ = dandan.ModeScroll
