package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvguard"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
)

func parseChoiceStringProp(raw json.RawMessage) (string, bool) {
	return mpvguard.ParseChoiceString(raw)
}

func (e *Engine) readBoolProp(ctx context.Context, name string) (bool, bool) {
	raw, err := e.ipc.GetPropertyRaw(ctx, name)
	if err != nil {
		return false, false
	}
	var v bool
	if json.Unmarshal(raw, &v) != nil {
		return false, false
	}
	return v, true
}

func (e *Engine) readFloatProp(ctx context.Context, name string) (float64, bool) {
	raw, err := e.ipc.GetPropertyRaw(ctx, name)
	if err != nil {
		return 0, false
	}
	var v float64
	if json.Unmarshal(raw, &v) != nil {
		return 0, false
	}
	return v, true
}

func (e *Engine) readStringProp(ctx context.Context, name string) (string, bool) {
	raw, err := e.ipc.GetPropertyRaw(ctx, name)
	if err != nil {
		return "", false
	}
	var v string
	if json.Unmarshal(raw, &v) != nil {
		return "", false
	}
	return v, true
}

func (e *Engine) syncInitialPlaybackProps(ctx context.Context) {
	if raw, err := e.ipc.GetPropertyRaw(ctx, "osd-dimensions"); err == nil {
		e.applyOSDDimensions(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "video-params/aspect"); err == nil {
		e.applyVideoAspect(raw)
	}
	if mt, ok := e.readStringProp(ctx, "media-title"); ok {
		e.mediaTitle = strings.TrimSpace(mt)
	}
	if p, ok := e.readBoolProp(ctx, "pause"); ok {
		e.paused = p
	}
	if sp, ok := e.readFloatProp(ctx, "speed"); ok && sp > 0 {
		e.speed = sp
	}
	if vol, ok := e.readFloatProp(ctx, "volume"); ok && vol >= 0 {
		e.volume = vol
	}
	if dur, ok := e.readFloatProp(ctx, "duration"); ok && dur > 0 {
		e.durationSec = dur
	}
	if tp, ok := e.readFloatProp(ctx, "time-pos"); ok {
		e.anchorTimeSec = tp
		e.anchorWall = time.Now()
	}
}

func (e *Engine) syncInitialSubProps(ctx context.Context) {
	if raw, err := e.ipc.GetPropertyRaw(ctx, "secondary-sub-ass-override"); err == nil {
		if _, ok := parseChoiceStringProp(raw); ok {
			e.secondarySubSupported = true
		}
	}
	if vis, ok := e.readBoolProp(ctx, "sub-visibility"); ok {
		e.subVisibility = vis
	}
	if vis, ok := e.readBoolProp(ctx, "secondary-sub-visibility"); ok {
		e.secondarySubVisibility = vis
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "sid"); err == nil {
		e.applySid(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "secondary-sid"); err == nil {
		e.applySecondarySid(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "track-list"); err == nil {
		e.applyTrackList(ctx, raw)
	}
}

func (e *Engine) syncInitialLocaleProps(ctx context.Context) {
	if loc, ok := e.readStringProp(ctx, "user-data/uvu-locale"); ok && strings.TrimSpace(loc) != "" {
		e.locale = strings.TrimSpace(loc)
		e.explicitUvuLocale = true
	}
	if !e.explicitUvuLocale {
		if loc, ok := e.readStringProp(ctx, "user-data/mpvhub-locale"); ok && strings.TrimSpace(loc) != "" {
			e.locale = strings.TrimSpace(loc)
		}
	}
}

func (e *Engine) syncInitialProperties(ctx context.Context) {
	e.syncInitialSubProps(ctx)
	e.syncInitialPlaybackProps(ctx)
	e.syncInitialLocaleProps(ctx)
	if p, ok := e.readStringProp(ctx, "path"); ok && p != "" {
		e.onMediaLoaded(ctx, p)
	}
}

func (e *Engine) handleIPCEvent(ctx context.Context, ev mpvipc.Event) {
	switch ev.Event {
	case "end-file", "start-file":
		e.onFileTransitionStart(ctx)
	case "file-loaded":
		e.handleFileLoadedEvent(ctx)
	case "seek", "playback-restart":
		e.handleSeekOrRestartEvent(ctx)
	case "property-change":
		e.handlePropertyChangeEvent(ctx, ev)
	}
}

func (e *Engine) handleFileLoadedEvent(ctx context.Context) {
	e.fileTransitioning = false
	if p, ok := e.readStringProp(ctx, "path"); ok && p != "" {
		e.onMediaLoaded(ctx, p)
	}
}

func (e *Engine) handleSeekOrRestartEvent(ctx context.Context) {
	if tp, ok := e.readFloatProp(ctx, "time-pos"); ok {
		e.anchorTimeSec = tp
		e.anchorWall = time.Now()
	}
	if e.rawSid == "auto" {
		if raw, err := e.ipc.GetPropertyRaw(ctx, "sid"); err == nil {
			e.applySid(raw)
		}
		if raw, err := e.ipc.GetPropertyRaw(ctx, "secondary-sid"); err == nil {
			e.applySecondarySid(raw)
		}
		if raw, err := e.ipc.GetPropertyRaw(ctx, "track-list"); err == nil {
			e.applyTrackList(ctx, raw)
		}
		if e.rawSid == "auto" {
			e.rawSid = "no"
		}
		e.refreshRenderMode(ctx)
	} else if e.renderMode == RenderModeOSDPos {
		e.renderDanmakuOSDFrame(ctx)
	}
	e.syncDebugState(ctx, true)
}

func (e *Engine) handlePropertyChangeEvent(ctx context.Context, ev mpvipc.Event) {
	switch ev.Name {
	case "path":
		e.handlePathChange(ctx, ev.Data)
	case "media-title":
		e.handleMediaTitleChange(ctx, ev.Data)
	case "video-params/aspect":
		e.handleVideoAspectChange(ctx, ev.Data)
	case "pause":
		e.handlePauseChange(ctx, ev.Data)
	case "time-pos":
		e.handleTimePosChange(ctx, ev.Data)
	case "speed":
		e.handleSpeedChange(ev.Data)
	case "volume":
		e.handleVolumeChange(ev.Data)
	case "duration":
		e.handleDurationChange(ev.Data)
	case "sid":
		e.applySid(ev.Data)
		e.refreshRenderMode(ctx)
		e.syncDebugState(ctx, true)
	case "secondary-sid":
		e.applySecondarySid(ev.Data)
		e.refreshRenderMode(ctx)
		e.syncDebugState(ctx, true)
	case "sub-visibility":
		e.handleSubVisibilityChange(ctx, ev.Data, false)
	case "secondary-sub-visibility":
		e.handleSubVisibilityChange(ctx, ev.Data, true)
	case "track-list":
		e.handleTrackListChange(ctx, ev.Data)
	case "osd-dimensions":
		e.handleOSDDimensionsChange(ctx, ev.Data)
	case "user-data/uvu-locale":
		e.handleLocaleChange(ctx, ev.Data, true)
	case "user-data/mpvhub-locale":
		e.handleLocaleChange(ctx, ev.Data, false)
	case "user-data/uvu-cmd":
		e.handleUserCmd(ctx, ev.Data)
	}
}

func (e *Engine) handlePathChange(ctx context.Context, data json.RawMessage) {
	// As soon as mpv changes path (or clears it during loadfile teardown), lock out
	// refreshRenderMode immediately so transient sid=no/track-list=[] events before
	// file-loaded can NEVER inject a stale sub-add select into the incoming file!
	var nextPath string
	_ = json.Unmarshal(data, &nextPath)
	if e.currentPath != "" && nextPath != e.currentPath {
		e.onFileTransitionStart(ctx)
	}
}

func (e *Engine) handleMediaTitleChange(ctx context.Context, data json.RawMessage) {
	var mt string
	if json.Unmarshal(data, &mt) != nil {
		return
	}
	trimmed := strings.TrimSpace(mt)
	if trimmed == "" || trimmed == e.mediaTitle {
		return
	}
	e.mediaTitle = trimmed
	// For opaque stream URLs (Emby/Jellyfin/Plex/yt-dlp) where media-title arrives
	// after file-loaded and nothing matched yet, retry pipeline once with the rich title.
	if e.currentPath == "" || e.fileTransitioning || e.mediaTitleRetried ||
		!strings.Contains(e.currentPath, "://") || len(e.entries) > 0 || e.manualDanmakuEpoch != 0 {
		return
	}
	base := ExtractDisplayFileName(e.currentPath, DesensitizeLogicalPath(e.currentPath))
	if isOpaqueStreamFilename(base) && !isOpaqueStreamFilename(trimmed) {
		e.mediaTitleRetried = true
		e.retryPipelineWithMediaTitle(ctx)
	}
}

func (e *Engine) handleVideoAspectChange(ctx context.Context, data json.RawMessage) {
	if e.applyVideoAspect(data) && len(e.entries) > 0 &&
		(e.renderMode == RenderModeSubAdd || e.renderMode == RenderModeSecondarySub) {
		e.assDirty = true
		e.refreshRenderMode(ctx)
		e.syncDebugState(ctx, true)
	}
}

func (e *Engine) handlePauseChange(ctx context.Context, data json.RawMessage) {
	var p bool
	if json.Unmarshal(data, &p) != nil {
		return
	}
	wasPaused := e.paused
	e.paused = p
	if !p {
		e.pausedByCommentsHUD = false
	}
	if tp, ok := e.readFloatProp(ctx, "time-pos"); ok {
		e.anchorTimeSec = tp
	}
	e.anchorWall = time.Now()
	if e.renderMode == RenderModeOSDPos && !wasPaused && e.paused {
		e.renderDanmakuOSDFrame(ctx)
	}
	e.syncDebugState(ctx, true)
}

func (e *Engine) handleTimePosChange(ctx context.Context, data json.RawMessage) {
	var tp float64
	if json.Unmarshal(data, &tp) != nil {
		return
	}
	e.anchorTimeSec = tp
	e.anchorWall = time.Now()
	if e.renderMode == RenderModeOSDPos && e.paused {
		e.renderDanmakuOSDFrame(ctx)
	}
}

func (e *Engine) handleSpeedChange(data json.RawMessage) {
	var sp float64
	if json.Unmarshal(data, &sp) == nil && sp > 0 {
		e.anchorTimeSec = e.currentVideoTime()
		e.anchorWall = time.Now()
		e.speed = sp
	}
}

func (e *Engine) handleVolumeChange(data json.RawMessage) {
	var vol float64
	if json.Unmarshal(data, &vol) == nil && vol >= 0 {
		e.volume = vol
		e.notifyObserver("anime.state")
	}
}

func (e *Engine) handleDurationChange(data json.RawMessage) {
	var dur float64
	if json.Unmarshal(data, &dur) == nil && dur > 0 {
		e.durationSec = dur
	}
}

func (e *Engine) handleSubVisibilityChange(ctx context.Context, data json.RawMessage, secondary bool) {
	var vis bool
	if json.Unmarshal(data, &vis) != nil {
		return
	}
	if secondary {
		e.secondarySubVisibility = vis
	} else {
		e.subVisibility = vis
	}
	e.refreshRenderMode(ctx)
	e.syncDebugState(ctx, true)
}

func (e *Engine) handleTrackListChange(ctx context.Context, data json.RawMessage) {
	if e.hasNonDanmakuMediaTrack() && isTrackListEmpty(data) {
		// mpv emits track-list=[] BEFORE end-file and path=null during loadfile teardown.
		// Run onFileTransitionStart BEFORE applyTrackList clears e.danmakuSid so secondary-sid="no"
		// and sid="auto" are reliably restored before Episode N+1 opens!
		e.onFileTransitionStart(ctx)
		e.applyTrackList(ctx, data)
		e.syncDebugState(ctx, true)
		return
	}
	e.applyTrackList(ctx, data)
	e.refreshRenderMode(ctx)
	e.syncDebugState(ctx, true)
}

func (e *Engine) handleOSDDimensionsChange(ctx context.Context, data json.RawMessage) {
	e.applyOSDDimensions(data)
	if e.renderMode == RenderModeOSDPos {
		e.ensurePrepared()
		e.renderDanmakuOSDFrame(ctx)
	}
	if e.hudMode != osd.HUDNone {
		e.renderHUD(ctx)
	}
	e.syncDebugState(ctx, true)
}

func (e *Engine) handleLocaleChange(ctx context.Context, data json.RawMessage, explicit bool) {
	if !explicit && e.explicitUvuLocale {
		return
	}
	var loc string
	if json.Unmarshal(data, &loc) != nil {
		return
	}
	trimmed := strings.TrimSpace(loc)
	if trimmed == "" {
		return
	}
	e.locale = trimmed
	if explicit {
		e.explicitUvuLocale = true
	}
	if e.hudMode != osd.HUDNone {
		e.renderHUD(ctx)
	}
}
