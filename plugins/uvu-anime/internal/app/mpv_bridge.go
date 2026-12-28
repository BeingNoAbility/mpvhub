package app

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/danmaku"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvguard"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
)

func parseChoiceStringProp(raw json.RawMessage) (string, bool) {
	return mpvguard.ParseChoiceString(raw)
}

func (e *Engine) syncInitialProperties(ctx context.Context) {
	if raw, err := e.ipc.GetPropertyRaw(ctx, "secondary-sub-ass-override"); err == nil {
		if _, ok := parseChoiceStringProp(raw); ok {
			e.secondarySubSupported = true
		}
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "osd-dimensions"); err == nil {
		e.applyOSDDimensions(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "video-params/aspect"); err == nil {
		e.applyVideoAspect(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "media-title"); err == nil {
		var mt string
		if json.Unmarshal(raw, &mt) == nil {
			e.mediaTitle = strings.TrimSpace(mt)
		}
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "pause"); err == nil {
		var p bool
		if json.Unmarshal(raw, &p) == nil {
			e.paused = p
		}
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "speed"); err == nil {
		var sp float64
		if json.Unmarshal(raw, &sp) == nil && sp > 0 {
			e.speed = sp
		}
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "volume"); err == nil {
		var vol float64
		if json.Unmarshal(raw, &vol) == nil && vol >= 0 {
			e.volume = vol
		}
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "duration"); err == nil {
		var dur float64
		if json.Unmarshal(raw, &dur) == nil && dur > 0 {
			e.durationSec = dur
		}
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "time-pos"); err == nil {
		var tp float64
		if json.Unmarshal(raw, &tp) == nil {
			e.anchorTimeSec = tp
			e.anchorWall = time.Now()
		}
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "sub-visibility"); err == nil {
		var vis bool
		if json.Unmarshal(raw, &vis) == nil {
			e.subVisibility = vis
		}
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "secondary-sub-visibility"); err == nil {
		var vis bool
		if json.Unmarshal(raw, &vis) == nil {
			e.secondarySubVisibility = vis
		}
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
	if raw, err := e.ipc.GetPropertyRaw(ctx, "user-data/uvu-locale"); err == nil {
		var loc string
		if json.Unmarshal(raw, &loc) == nil && strings.TrimSpace(loc) != "" {
			e.locale = strings.TrimSpace(loc)
			e.explicitUvuLocale = true
		}
	}
	if !e.explicitUvuLocale {
		if raw, err := e.ipc.GetPropertyRaw(ctx, "user-data/mpvhub-locale"); err == nil {
			var loc string
			if json.Unmarshal(raw, &loc) == nil && strings.TrimSpace(loc) != "" {
				e.locale = strings.TrimSpace(loc)
			}
		}
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "path"); err == nil {
		var p string
		if json.Unmarshal(raw, &p) == nil && p != "" {
			e.onMediaLoaded(ctx, p)
		}
	}
}

func (e *Engine) applyVideoAspect(raw json.RawMessage) bool {
	var aspect float64
	if json.Unmarshal(raw, &aspect) != nil || aspect <= 0 {
		return false
	}
	e.videoAspect = aspect
	newResX, _ := danmaku.PlayResForAspect(aspect)
	return e.lastAssPlayResX > 0 && newResX != e.lastAssPlayResX
}

func (e *Engine) handleIPCEvent(ctx context.Context, ev mpvipc.Event) {
	switch ev.Event {
	case "end-file", "start-file":
		e.onFileTransitionStart(ctx)
	case "file-loaded":
		e.fileTransitioning = false
		if raw, err := e.ipc.GetPropertyRaw(ctx, "path"); err == nil {
			var p string
			if json.Unmarshal(raw, &p) == nil && p != "" {
				e.onMediaLoaded(ctx, p)
			}
		}
	case "seek", "playback-restart":
		if raw, err := e.ipc.GetPropertyRaw(ctx, "time-pos"); err == nil {
			var tp float64
			if json.Unmarshal(raw, &tp) == nil {
				e.anchorTimeSec = tp
				e.anchorWall = time.Now()
			}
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
	case "property-change":
		switch ev.Name {
		case "path":
			// As soon as mpv changes path (or clears it during loadfile teardown), lock out
			// refreshRenderMode immediately so transient sid=no/track-list=[] events before
			// file-loaded can NEVER inject a stale sub-add select into the incoming file!
			var nextPath string
			_ = json.Unmarshal(ev.Data, &nextPath)
			if e.currentPath != "" && nextPath != e.currentPath {
				e.onFileTransitionStart(ctx)
			}
		case "media-title":
			var mt string
			if json.Unmarshal(ev.Data, &mt) == nil {
				trimmed := strings.TrimSpace(mt)
				if trimmed != "" && trimmed != e.mediaTitle {
					e.mediaTitle = trimmed
					// For opaque stream URLs (Emby/Jellyfin/Plex/yt-dlp) where media-title arrives
					// after file-loaded and nothing matched yet, retry pipeline once with the rich title.
					if e.currentPath != "" && !e.fileTransitioning && !e.mediaTitleRetried &&
						strings.Contains(e.currentPath, "://") && len(e.entries) == 0 && e.manualDanmakuEpoch == 0 {
						base := ExtractDisplayFileName(e.currentPath, DesensitizeLogicalPath(e.currentPath))
						if isOpaqueStreamFilename(base) && !isOpaqueStreamFilename(trimmed) {
							e.mediaTitleRetried = true
							e.retryPipelineWithMediaTitle(ctx)
						}
					}
				}
			}
		case "video-params/aspect":
			if e.applyVideoAspect(ev.Data) && len(e.entries) > 0 &&
				(e.renderMode == RenderModeSubAdd || e.renderMode == RenderModeSecondarySub) {
				e.assDirty = true
				e.refreshRenderMode(ctx)
				e.syncDebugState(ctx, true)
			}
		case "pause":
			var p bool
			if json.Unmarshal(ev.Data, &p) == nil {
				wasPaused := e.paused
				e.paused = p
				if !p {
					e.pausedByCommentsHUD = false
				}
				if raw, err := e.ipc.GetPropertyRaw(ctx, "time-pos"); err == nil {
					var tp float64
					if json.Unmarshal(raw, &tp) == nil {
						e.anchorTimeSec = tp
					}
				}
				e.anchorWall = time.Now()
				if e.renderMode == RenderModeOSDPos && !wasPaused && e.paused {
					e.renderDanmakuOSDFrame(ctx)
				}
				e.syncDebugState(ctx, true)
			}
		case "time-pos":
			var tp float64
			if json.Unmarshal(ev.Data, &tp) == nil {
				e.anchorTimeSec = tp
				e.anchorWall = time.Now()
				if e.renderMode == RenderModeOSDPos && e.paused {
					e.renderDanmakuOSDFrame(ctx)
				}
			}
		case "speed":
			var sp float64
			if json.Unmarshal(ev.Data, &sp) == nil && sp > 0 {
				e.anchorTimeSec = e.currentVideoTime()
				e.anchorWall = time.Now()
				e.speed = sp
			}
		case "volume":
			var vol float64
			if json.Unmarshal(ev.Data, &vol) == nil && vol >= 0 {
				e.volume = vol
				e.notifyObserver("anime.state")
			}
		case "duration":
			var dur float64
			if json.Unmarshal(ev.Data, &dur) == nil && dur > 0 {
				e.durationSec = dur
			}
		case "sid":
			e.applySid(ev.Data)
			e.refreshRenderMode(ctx)
			e.syncDebugState(ctx, true)
		case "secondary-sid":
			e.applySecondarySid(ev.Data)
			e.refreshRenderMode(ctx)
			e.syncDebugState(ctx, true)
		case "sub-visibility":
			var vis bool
			if json.Unmarshal(ev.Data, &vis) == nil {
				e.subVisibility = vis
				e.refreshRenderMode(ctx)
				e.syncDebugState(ctx, true)
			}
		case "secondary-sub-visibility":
			var vis bool
			if json.Unmarshal(ev.Data, &vis) == nil {
				e.secondarySubVisibility = vis
				e.refreshRenderMode(ctx)
				e.syncDebugState(ctx, true)
			}
		case "track-list":
			prevHadMediaTrack := e.hasNonDanmakuMediaTrack()
			if prevHadMediaTrack && isTrackListEmpty(ev.Data) {
				// mpv emits track-list=[] BEFORE end-file and path=null during loadfile teardown.
				// Run onFileTransitionStart BEFORE applyTrackList clears e.danmakuSid so secondary-sid="no"
				// and sid="auto" are reliably restored before Episode N+1 opens!
				e.onFileTransitionStart(ctx)
				e.applyTrackList(ctx, ev.Data)
				e.syncDebugState(ctx, true)
				break
			}
			e.applyTrackList(ctx, ev.Data)
			e.refreshRenderMode(ctx)
			e.syncDebugState(ctx, true)
		case "osd-dimensions":
			e.applyOSDDimensions(ev.Data)
			if e.renderMode == RenderModeOSDPos {
				e.ensurePrepared()
				e.renderDanmakuOSDFrame(ctx)
			}
			if e.hudMode != osd.HUDNone {
				e.renderHUD(ctx)
			}
			e.syncDebugState(ctx, true)
		case "user-data/uvu-locale":
			var loc string
			if json.Unmarshal(ev.Data, &loc) == nil {
				trimmed := strings.TrimSpace(loc)
				if trimmed != "" {
					e.locale = trimmed
					e.explicitUvuLocale = true
					if e.hudMode != osd.HUDNone {
						e.renderHUD(ctx)
					}
				}
			}
		case "user-data/mpvhub-locale":
			if !e.explicitUvuLocale {
				var loc string
				if json.Unmarshal(ev.Data, &loc) == nil && strings.TrimSpace(loc) != "" {
					e.locale = strings.TrimSpace(loc)
					if e.hudMode != osd.HUDNone {
						e.renderHUD(ctx)
					}
				}
			}
		case "user-data/uvu-cmd":
			e.handleUserCmd(ctx, ev.Data)
		}
	}
}

func isTrackListEmpty(raw json.RawMessage) bool {
	var items []TrackItem
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	return len(items) == 0
}

func parseTrackIDProp(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "false" || string(raw) == `"no"` || string(raw) == `""` {
		return "no"
	}
	var id int64
	if json.Unmarshal(raw, &id) == nil {
		return strconv.FormatInt(id, 10)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(s)
		if s == "" || s == "no" || s == "false" {
			return "no"
		}
		return s
	}
	return "no"
}

func (e *Engine) applySid(raw json.RawMessage) {
	e.rawSid = parseTrackIDProp(raw)
}

func (e *Engine) applySecondarySid(raw json.RawMessage) {
	e.rawSecondarySid = parseTrackIDProp(raw)
}

func (e *Engine) isDanmakuTrack(t TrackItem) bool {
	return (e.danmakuSid > 0 && t.ID == e.danmakuSid) ||
		t.Title == "UvU Danmaku" ||
		(e.tempAssPath != "" && t.ExternalFilename == e.tempAssPath)
}

func (e *Engine) hasNonDanmakuMediaTrack() bool {
	for _, t := range e.tracks {
		if t.Type == "video" || t.Type == "audio" || (t.Type == "sub" && !e.isDanmakuTrack(t)) {
			return true
		}
	}
	return false
}

func (e *Engine) applyTrackList(ctx context.Context, raw json.RawMessage) {
	var items []TrackItem
	if json.Unmarshal(raw, &items) == nil {
		e.hasKnownTrackList = true
		e.tracks = items
		var foundDanmaku int64
		for _, t := range items {
			if t.Type == "sub" && (t.Title == "UvU Danmaku" || (e.tempAssPath != "" && t.ExternalFilename == e.tempAssPath)) {
				foundDanmaku = t.ID
				break
			}
		}
		if foundDanmaku != e.danmakuSid {
			if foundDanmaku == 0 && e.danmakuSid > 0 {
				oldStr := strconv.FormatInt(e.danmakuSid, 10)
				if e.rawSid == oldStr {
					e.rawSid = "no"
				}
				if e.rawSecondarySid == oldStr {
					e.rawSecondarySid = "no"
				}
			}
			e.danmakuSid = foundDanmaku
			_ = e.ipc.SetProperty(ctx, "user-data/uvu-danmaku-sid", foundDanmaku)
		}
	}
}

func (e *Engine) applyOSDDimensions(raw json.RawMessage) {
	var dim OSDDimensions
	if json.Unmarshal(raw, &dim) == nil {
		if dim.W > 0 && dim.H > 0 {
			e.osdW = dim.W
			e.osdH = dim.H
			return
		}
	}
	e.osdW = danmaku.CanonicalPlayResX
	e.osdH = danmaku.CanonicalPlayResY
}

func (e *Engine) primarySubState() (bool, string) {
	// Parse track-list using mpv's 0-based main-selection (0=primary, 1=secondary, nil=unselected)
	// so secondary tracks are NEVER confused with primary sid, and our injected "UvU Danmaku"
	// track is NEVER misidentified as a primary subtitle.
	for _, t := range e.tracks {
		if t.Type != "sub" || e.isDanmakuTrack(t) {
			continue
		}
		idStr := strconv.FormatInt(t.ID, 10)
		if t.MainSelection != nil {
			if *t.MainSelection == 0 {
				return true, idStr
			}
			continue
		}
		if e.rawSid != "" && e.rawSid != "no" && e.rawSid == idStr {
			return true, idStr
		}
		if t.Selected && (e.rawSecondarySid == "" || e.rawSecondarySid == "no" || e.rawSecondarySid != idStr) {
			return true, idStr
		}
	}
	if !e.hasKnownTrackList && e.rawSid != "" && e.rawSid != "no" {
		if e.danmakuSid > 0 && e.rawSid == strconv.FormatInt(e.danmakuSid, 10) {
			return false, "no"
		}
		return true, e.rawSid
	}
	return false, "no"
}

func (e *Engine) userSecondarySubState() (bool, string) {
	for _, t := range e.tracks {
		if t.Type != "sub" || e.isDanmakuTrack(t) {
			continue
		}
		idStr := strconv.FormatInt(t.ID, 10)
		if t.MainSelection != nil && *t.MainSelection == 1 {
			return true, idStr
		}
		if e.rawSecondarySid != "" && e.rawSecondarySid != "no" && e.rawSecondarySid != "auto" && e.rawSecondarySid == idStr {
			return true, idStr
		}
	}
	if e.rawSecondarySid != "" && e.rawSecondarySid != "no" && e.rawSecondarySid != "auto" {
		if e.danmakuSid > 0 && e.rawSecondarySid == strconv.FormatInt(e.danmakuSid, 10) {
			return false, "no"
		}
		return true, e.rawSecondarySid
	}
	return false, "no"
}

func (e *Engine) currentVideoTime() float64 {
	if e.paused {
		return e.anchorTimeSec
	}
	return e.anchorTimeSec + time.Since(e.anchorWall).Seconds()*e.speed
}

func (e *Engine) ensureSubAssOverrideNo(ctx context.Context) {
	_, _ = e.propGuard.CaptureChoiceAndSet(ctx, e.ipc, "sub-ass-override", "no", "no", "yes")
}

func (e *Engine) restoreSubAssOverride(ctx context.Context) {
	_ = e.propGuard.Restore(ctx, e.ipc, "sub-ass-override")
}

func (e *Engine) restoreSecondaryAssOverride(ctx context.Context) {
	_ = e.propGuard.Restore(ctx, e.ipc, "secondary-sub-ass-override")
}

func (e *Engine) removeDanmakuTrack(ctx context.Context) {
	if e.danmakuSid > 0 {
		removed := e.danmakuSid
		removedStr := strconv.FormatInt(removed, 10)
		// Query live secondary-sid before clearing: on mpv >= 0.39, track-list with user's new
		// main-selection=1 can arrive BEFORE secondary-sid property-change; relying on stale
		// e.rawSecondarySid would overwrite the user's newly selected secondary subtitle with "no"!
		if raw, err := e.ipc.GetPropertyRaw(ctx, "secondary-sid"); err == nil {
			e.applySecondarySid(raw)
		}
		if e.rawSecondarySid == removedStr {
			_ = e.ipc.SetProperty(ctx, "secondary-sid", "no")
			e.rawSecondarySid = "no"
		}
		_, _ = e.ipc.Command(ctx, []any{"sub-remove", removed})
		if e.rawSid == removedStr {
			e.rawSid = "no"
		}
		e.danmakuSid = 0
		_ = e.ipc.SetProperty(ctx, "user-data/uvu-danmaku-sid", 0)
	}
}

func (e *Engine) onFileTransitionStart(ctx context.Context) {
	e.fileTransitioning = true
	e.offsetRebuildAt = time.Time{}
	e.cancelActiveFile()
	e.restoreSubAssOverride(ctx)
	e.restoreSecondaryAssOverride(ctx)
	// Clear our own injected secondary-sid before the next file opens so mpv's persistent
	// secondary-sid option does NOT accidentally bind Episode N+1's embedded sub #2 as secondary!
	if e.danmakuSid > 0 {
		removedStr := strconv.FormatInt(e.danmakuSid, 10)
		if raw, err := e.ipc.GetPropertyRaw(ctx, "secondary-sid"); err == nil {
			e.applySecondarySid(raw)
		}
		if e.rawSecondarySid == removedStr {
			_ = e.ipc.SetProperty(ctx, "secondary-sid", "no")
			e.rawSecondarySid = "no"
		}
		// Similarly, if Mode A selected our danmaku track as sid, restore sid=auto so Episode N+1
		// picks its own default subtitle cleanly instead of inheriting a stale numeric sid!
		if raw, err := e.ipc.GetPropertyRaw(ctx, "sid"); err == nil {
			e.applySid(raw)
		}
		if e.rawSid == removedStr {
			_ = e.ipc.SetProperty(ctx, "sid", "auto")
			e.rawSid = "auto"
		}
	}
	e.danmakuSid = 0
	e.lastAssPlayResX = 0
	e.videoAspect = 0
	e.mediaTitle = ""
	e.mediaTitleRetried = false
	e.pausedByCommentsHUD = false
	_ = e.ipc.SetProperty(ctx, "user-data/uvu-danmaku-sid", 0)
	e.entries = nil
	e.prepared = nil
	e.dandanEpisodeID = 0
	e.renderMode = RenderModeDisabled
	e.cleanupTempAss()
	if e.lastOsdSentData != "" {
		_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDDanmaku)
		e.lastOsdSentData = ""
	}
	e.visibleDmCount = 0
}

func (e *Engine) refreshRenderMode(ctx context.Context) {
	if e.fileTransitioning || e.rawSid == "auto" {
		// mpv is transitioning files or has not settled automatic subtitle selection yet; never inject sub-add early.
		return
	}
	hasPrimary, _ := e.primarySubState()
	hasUserSecondary, _ := e.userSecondarySubState()
	target := DecideRenderMode(
		e.cfg.DanmakuEnabled,
		hasPrimary,
		e.subVisibility,
		e.secondarySubSupported,
		e.secondarySubVisibility,
		hasUserSecondary,
	)
	prev := e.renderMode
	e.renderMode = target

	if prev == RenderModeSubAdd && target != RenderModeSubAdd {
		e.restoreSubAssOverride(ctx)
	}
	if prev == RenderModeSecondarySub && target != RenderModeSecondarySub {
		e.restoreSecondaryAssOverride(ctx)
	}

	switch target {
	case RenderModeDisabled:
		e.restoreSubAssOverride(ctx)
		e.removeDanmakuTrack(ctx)
		e.cleanupTempAss()
		if e.lastOsdSentData != "" {
			_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDDanmaku)
			e.lastOsdSentData = ""
		}
		e.visibleDmCount = 0

	case RenderModeSubAdd:
		if e.lastOsdSentData != "" {
			_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDDanmaku)
			e.lastOsdSentData = ""
		}
		if len(e.entries) > 0 {
			if prev != RenderModeSubAdd || e.assDirty {
				e.applySubAddASS(ctx)
			} else if e.rawSid == "no" && e.danmakuSid > 0 {
				e.ensureSubAssOverrideNo(ctx)
				_ = e.ipc.SetProperty(ctx, "sid", e.danmakuSid)
				e.rawSid = strconv.FormatInt(e.danmakuSid, 10)
			}
		}

	case RenderModeSecondarySub:
		if e.lastOsdSentData != "" {
			_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDDanmaku)
			e.lastOsdSentData = ""
		}
		if len(e.entries) > 0 {
			attached := true
			if prev != RenderModeSecondarySub || e.assDirty {
				attached = e.applySecondarySubASS(ctx)
			} else if e.rawSecondarySid == "no" && e.danmakuSid > 0 {
				e.ensureSecondaryAssOverrideNo(ctx)
				if err := e.ipc.SetProperty(ctx, "secondary-sid", e.danmakuSid); err == nil {
					e.rawSecondarySid = strconv.FormatInt(e.danmakuSid, 10)
				} else {
					attached = false
				}
			}
			if !attached {
				e.restoreSecondaryAssOverride(ctx)
				e.removeDanmakuTrack(ctx)
				e.cleanupTempAss()
				e.renderMode = RenderModeOSDPos
				e.ensurePrepared()
				e.renderDanmakuOSDFrame(ctx)
			}
		}

	case RenderModeOSDPos:
		// Never steal primary sid or user's secondary-sid! Remove only our own injected track if one existed.
		e.removeDanmakuTrack(ctx)
		e.cleanupTempAss()
		e.ensurePrepared()
		e.renderDanmakuOSDFrame(ctx)
	}
}

func (e *Engine) ensureSecondaryAssOverrideNo(ctx context.Context) {
	_, _ = e.propGuard.CaptureChoiceAndSet(ctx, e.ipc, "secondary-sub-ass-override", "no", "", "strip")
}

func (e *Engine) writeTempASSFile() (string, bool) {
	playResX, playResY := danmaku.PlayResForAspect(e.videoAspect)
	e.lastAssPlayResX = playResX
	content := danmaku.BuildASSFileWithCanvas(e.entries, e.effectiveDanmakuConfig(), playResX, playResY)
	tmpFile, err := os.CreateTemp("", "uvu-danmaku-*.ass")
	if err != nil {
		return "", false
	}
	tmpPath := tmpFile.Name()
	_, werr := tmpFile.WriteString(content)
	_ = tmpFile.Close()
	if werr != nil {
		_ = os.Remove(tmpPath)
		return "", false
	}
	return tmpPath, true
}

func (e *Engine) applySubAddASS(ctx context.Context) {
	e.removeDanmakuTrack(ctx)
	e.cleanupTempAss()
	tmpPath, ok := e.writeTempASSFile()
	if !ok {
		return
	}
	e.tempAssPath = tmpPath
	e.assDirty = false
	e.ensureSubAssOverrideNo(ctx)
	if _, err := e.ipc.Command(ctx, []any{"sub-add", tmpPath, "select", "UvU Danmaku"}); err == nil {
		if raw, gerr := e.ipc.GetPropertyRaw(ctx, "track-list"); gerr == nil {
			e.applyTrackList(ctx, raw)
		}
		if raw, gerr := e.ipc.GetPropertyRaw(ctx, "sid"); gerr == nil {
			var sidNum int64
			if json.Unmarshal(raw, &sidNum) == nil && sidNum > 0 {
				e.danmakuSid = sidNum
				e.rawSid = strconv.FormatInt(sidNum, 10)
				_ = e.ipc.SetProperty(ctx, "user-data/uvu-danmaku-sid", sidNum)
			}
		}
	}
}

// applySecondarySubASS attaches danmaku on mpv >= 0.39 using `sub-add <path> auto` (NEVER `select`,
// guaranteeing primary subtitle sid is never hijacked), then routes it to `secondary-sid` with
// `secondary-sub-ass-override=no` (saving the original value to restore on every exit).
// Returns false on any IPC failure so refreshRenderMode can restore override and fall back to osd-pos.
func (e *Engine) applySecondarySubASS(ctx context.Context) bool {
	e.removeDanmakuTrack(ctx)
	e.cleanupTempAss()
	tmpPath, ok := e.writeTempASSFile()
	if !ok {
		return false
	}
	e.tempAssPath = tmpPath
	e.assDirty = false
	if _, err := e.ipc.Command(ctx, []any{"sub-add", tmpPath, "auto", "UvU Danmaku"}); err != nil {
		return false
	}
	if raw, gerr := e.ipc.GetPropertyRaw(ctx, "track-list"); gerr == nil {
		e.applyTrackList(ctx, raw)
	}
	if e.danmakuSid <= 0 {
		return false
	}
	e.ensureSecondaryAssOverrideNo(ctx)
	if err := e.ipc.SetProperty(ctx, "secondary-sid", e.danmakuSid); err != nil {
		return false
	}
	e.rawSecondarySid = strconv.FormatInt(e.danmakuSid, 10)
	return true
}

func (e *Engine) ensurePrepared() {
	w, h := e.osdW, e.osdH
	if w <= 0 || h <= 0 {
		w, h = danmaku.CanonicalPlayResX, danmaku.CanonicalPlayResY
	}
	if e.prepared == nil || e.preparedW != w || e.preparedH != h {
		e.prepared = danmaku.PrepareLayout(e.entries, e.effectiveDanmakuConfig(), w, h)
		e.preparedW = w
		e.preparedH = h
	}
}

func (e *Engine) renderDanmakuOSDFrame(_ context.Context) {
	e.ensurePrepared()
	frame := danmaku.RenderOSDFrame(e.prepared, e.currentVideoTime(), e.effectiveDanmakuConfig(), e.osdW, e.osdH)
	e.visibleDmCount = frame.VisibleCount
	e.tickSeq.Add(1)
	if frame.Data == e.lastOsdSentData {
		return
	}
	e.lastOsdSentData = frame.Data
	if frame.Data == "" {
		_ = e.ipc.RemoveOSDOverlayAsync(osd.OverlayIDDanmaku)
		return
	}
	_ = e.ipc.ShowOSDOverlayAsync(osd.OverlayIDDanmaku, frame.Data, frame.ResX, frame.ResY)
}

func (e *Engine) showToast(ctx context.Context, msg string) {
	e.toastText = msg
	e.toastUntil = time.Now().Add(3500 * time.Millisecond)
	resX, resY := osd.HUDCanvasForOSD(e.osdW, e.osdH)
	_ = e.ipc.ShowOSDOverlay(ctx, osd.OverlayIDToast, osd.RenderToastWithFont(msg, e.cfg.HUDFontName), resX, resY)
}

func (e *Engine) syncDebugState(ctx context.Context, force bool) {
	if !e.cfg.DebugState {
		return
	}
	_, primarySid := e.primarySubState()
	_, userSecondarySid := e.userSecondarySubState()
	secSid := e.rawSecondarySid
	if secSid == "" {
		secSid = userSecondarySid
	}
	var subjID, epID int64
	if e.commentsState.SubjectID != nil {
		subjID = *e.commentsState.SubjectID
	}
	if e.commentsState.EpisodeID != nil {
		epID = *e.commentsState.EpisodeID
	}
	totalItems := len(e.commentsState.Threads)
	selectedIdx := e.commentsState.SelectedIdx
	if e.hudMode == osd.HUDManualMatch {
		if e.searchState.PickingEpisodes {
			totalItems = len(e.searchState.AllEpisodes)
		} else {
			totalItems = len(e.searchState.AllCandidates)
		}
		selectedIdx = e.searchState.SelectedIdx
	} else if e.commentsState.Tab == osd.TabSubjectReviews {
		totalItems = len(e.commentsState.Reviews)
	}
	resX, resY := osd.HUDCanvasForOSD(e.osdW, e.osdH)
	var visLines []string
	switch e.hudMode {
	case osd.HUDComments:
		visLines = osd.RenderCommentsHUDWithCanvas(e.commentsState, resX, resY).VisibleLines
	case osd.HUDManualMatch:
		visLines = osd.RenderManualSearchHUDWithCanvas(e.searchState, resX, resY).VisibleLines
	}

	snap := DebugSnapshot{
		PID:                   os.Getpid(),
		Path:                  SanitizeURLForStorage(e.currentPath),
		RenderMode:            string(e.renderMode),
		PrimarySid:            primarySid,
		SecondarySid:          secSid,
		SecondarySubSupported: e.secondarySubSupported,
		DanmakuSid:            e.danmakuSid,
		DanmakuEnabled:        e.cfg.DanmakuEnabled,
		DanmakuCount:          len(e.entries),
		VisibleDanmakuCount:   e.visibleDmCount,
		OSDWidth:              e.osdW,
		OSDHeight:             e.osdH,
		VideoAspect:           e.videoAspect,
		Paused:                e.paused,
		TimePos:               e.currentVideoTime(),
		OffsetSec:             e.sessionOffsetSec,
		MatchTitle:            e.matchTitle,
		MatchMethod:           e.matchMethod,
		BangumiSubjectID:      subjID,
		BangumiEpisodeID:      epID,
		BangumiConflict:       e.commentsState.Conflict,
		HUDMode:               string(e.hudMode),
		HUDTab:                string(e.commentsState.Tab),
		HUDSortMode:           string(e.commentsState.SortMode),
		HUDTarget:             string(e.searchState.Target),
		HUDThreadDetail:       e.commentsState.SelectedThread != nil,
		HUDPage:               e.searchState.Page,
		HUDTotalItems:         totalItems,
		HUDSelectedIdx:        selectedIdx,
		HUDSpoilerRevealed:    e.commentsState.SpoilerRevealed,
		HUDVisibleLines:       visLines,
		CandidateCount:        len(e.searchState.Candidates),
		CustomPromptActive:    e.searchState.PromptActive,
		LastTickSeq:           e.tickSeq.Load(),
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return
	}
	s := string(raw)
	if !force && s == e.lastDebugJSON {
		return
	}
	e.lastDebugJSON = s
	e.lastDebugPush = time.Now()
	_ = e.ipc.SetProperty(ctx, "user-data/uvu-osd-debug", s)
}
