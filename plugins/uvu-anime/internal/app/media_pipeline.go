package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	stdpath "path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
)

const maxDesktopSiblingVideoFiles = 250

var desktopVideoExtensions = map[string]struct{}{
	".mkv": {}, ".mp4": {}, ".m4v": {}, ".avi": {}, ".mov": {}, ".wmv": {},
	".flv": {}, ".webm": {}, ".ts": {}, ".m2ts": {}, ".mts": {}, ".rmvb": {},
	".rm": {}, ".mpg": {}, ".mpeg": {}, ".vob": {}, ".ogm": {}, ".3gp": {},
}

var reOpaqueStreamStem = regexp.MustCompile(`(?i)^(?:stream|video|play|movie|media|index|master|playlist|file|download|watch|[0-9a-f]{8,}|[0-9]{1,12})$`)

func fallbackSanitizeRawURL(raw string) (scheme, host, cleanPath string) {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	sep := strings.Index(s, "://")
	if sep <= 0 {
		slashed := strings.ReplaceAll(s, "\\", "/")
		return "", "", slashed
	}
	scheme = strings.ToLower(strings.TrimSpace(s[:sep]))
	rest := s[sep+3:]
	rest = strings.ReplaceAll(rest, "\\", "/")
	var authority, rawPath string
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		authority = rest[:slash]
		rawPath = rest[slash:]
	} else {
		authority = rest
		rawPath = ""
	}
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
	}
	host = authority
	if rawPath != "" {
		segs := strings.Split(rawPath, "/")
		for i, seg := range segs {
			if seg == "" {
				continue
			}
			if dec, err := url.PathUnescape(seg); err == nil {
				segs[i] = dec
			}
		}
		cleanPath = strings.Join(segs, "/")
		if !strings.HasPrefix(cleanPath, "/") {
			cleanPath = "/" + cleanPath
		}
	}
	return scheme, host, cleanPath
}

// SanitizeURLForStorage removes userinfo credentials, query parameters (tokens/api_key),
// and fragments from scheme:// URLs so secrets are NEVER persisted to local cache JSON
// or debug snapshots. Local filesystem paths are returned unchanged.
func SanitizeURLForStorage(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.Contains(trimmed, "://") {
		return trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" {
		scheme, host, cleanPath := fallbackSanitizeRawURL(trimmed)
		if scheme != "" {
			return fmt.Sprintf("%s://%s%s", scheme, host, cleanPath)
		}
		return cleanPath
	}
	rawPath := u.RawPath
	if rawPath == "" {
		rawPath = u.Path
	}
	decoded, err := url.PathUnescape(rawPath)
	if err != nil {
		decoded = rawPath
	}
	decoded = strings.ReplaceAll(decoded, "\\", "/")
	if !strings.HasPrefix(decoded, "/") && decoded != "" {
		decoded = "/" + decoded
	}
	return fmt.Sprintf("%s://%s%s", strings.ToLower(u.Scheme), u.Host, decoded)
}

// DesensitizeLogicalPath strips URL credentials, host, query, and fragment while
// decoding percent-escapes and preserving literal '+' characters (e.g. "1.旧TV+剧场版").
func DesensitizeLogicalPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			_, _, cleanPath := fallbackSanitizeRawURL(trimmed)
			return strings.Trim(cleanPath, "/")
		}
		rawPath := u.RawPath
		if rawPath == "" {
			rawPath = u.Path
		}
		decoded, err := url.PathUnescape(rawPath)
		if err != nil {
			decoded = rawPath
		}
		decoded = strings.ReplaceAll(decoded, "\\", "/")
		return strings.Trim(decoded, "/")
	}
	slashed := strings.ReplaceAll(trimmed, "\\", "/")
	return strings.TrimLeft(slashed, "/")
}

// ExtractDisplayFileName returns the decoded filename (preserving '+' and stripping query/fragment)
// for both HTTP(S)/WebDAV/SMB URLs and local filesystem paths.
func ExtractDisplayFileName(mediaPath, logicalPath string) string {
	if strings.Contains(mediaPath, "://") {
		if logicalPath != "" {
			base := stdpath.Base(logicalPath)
			if base != "" && base != "." && base != "/" {
				return base
			}
		}
		_, _, cleanPath := fallbackSanitizeRawURL(mediaPath)
		if cleanPath != "" {
			base := stdpath.Base(cleanPath)
			if base != "" && base != "." && base != "/" {
				return base
			}
		}
		return ""
	}
	return filepath.Base(mediaPath)
}

func isOpaqueStreamFilename(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == "/" {
		return true
	}
	ext := filepath.Ext(trimmed)
	stem := strings.TrimSpace(strings.TrimSuffix(trimmed, ext))
	if stem == "" {
		return true
	}
	return reOpaqueStreamStem.MatchString(stem)
}

type mediaPipelineContext struct {
	logicalPath    string
	fileName       string
	signals        extract.MediaIdentitySignals
	folderCacheKey string
	epHint         *int
	seasonHint     *int
}

func buildMediaPipelineContextWithSiblings(mediaPath, mediaTitle string, siblings []string) mediaPipelineContext {
	logicalPath := DesensitizeLogicalPath(mediaPath)
	fileName := ExtractDisplayFileName(mediaPath, logicalPath)
	signals := extract.ParseMediaIdentitySignals(fileName, logicalPath, siblings)

	// For streaming URLs (Emby/Jellyfin/Plex/Alist/yt-dlp) where URL basename is opaque
	// (e.g. "stream.mkv", "12345.mp4"), fall back to mpv's media-title when richer.
	titleTrim := strings.TrimSpace(mediaTitle)
	if strings.Contains(mediaPath, "://") && titleTrim != "" && titleTrim != mediaPath &&
		(isOpaqueStreamFilename(fileName) || (strings.TrimSpace(signals.SeriesRoot) == "" && len(signals.QueryCandidates) == 0)) &&
		!isOpaqueStreamFilename(titleTrim) {
		fileName = titleTrim
		titleSignals := extract.ParseMediaIdentitySignals(titleTrim, logicalPath, siblings)
		if strings.TrimSpace(titleSignals.SeriesRoot) != "" || len(titleSignals.QueryCandidates) > 0 {
			signals = titleSignals
		}
	}

	folderCacheKey := bangumi.BuildScopedFolderCacheKey("DESKTOP", signals.NormalizedParentDir)
	epHint := signals.EpisodeHint
	if epHint == nil && !signals.IsSpecial && signals.EpisodeDecimalHint == nil {
		epHint = extract.ExtractEpisode(fileName)
	}
	seasonHint := signals.SeasonHint
	if seasonHint == nil {
		seasonHint = extract.ExtractSeason(fileName)
	}
	return mediaPipelineContext{
		logicalPath:    logicalPath,
		fileName:       fileName,
		signals:        signals,
		folderCacheKey: folderCacheKey,
		epHint:         epHint,
		seasonHint:     seasonHint,
	}
}

// buildMediaPipelineContextFast parses path and title signals strictly in memory without
// calling os.ReadDir, so the Engine's single event-loop goroutine never stalls on slow
// SMB/NAS/FUSE mounts.
func buildMediaPipelineContextFast(mediaPath, mediaTitle string) mediaPipelineContext {
	return buildMediaPipelineContextWithSiblings(mediaPath, mediaTitle, nil)
}

func buildMediaPipelineContext(mediaPath, mediaTitle string) mediaPipelineContext {
	siblings := CollectLocalSiblingVideoNames(mediaPath)
	return buildMediaPipelineContextWithSiblings(mediaPath, mediaTitle, siblings)
}

// CollectLocalSiblingVideoNames reads sibling video filenames from a local or mounted
// directory (up to 250 entries) without performing any network I/O.
func CollectLocalSiblingVideoNames(mediaPath string) []string {
	trimmed := strings.TrimSpace(mediaPath)
	if trimmed == "" || strings.Contains(trimmed, "://") {
		return nil
	}
	dir := filepath.Dir(trimmed)
	if dir == "" || dir == "." {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	siblings := make([]string, 0, min(len(entries), maxDesktopSiblingVideoFiles))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if _, ok := desktopVideoExtensions[ext]; !ok {
			continue
		}
		siblings = append(siblings, name)
		if len(siblings) >= maxDesktopSiblingVideoFiles {
			break
		}
	}
	return siblings
}

func stableCacheKeyForPath(ctx context.Context, mediaPath string, hashTimeoutMillis int) (string, int64, string) {
	safePath := SanitizeURLForStorage(mediaPath)
	if safePath == "" {
		return "", 0, ""
	}
	if !strings.Contains(mediaPath, "://") && hashTimeoutMillis >= 0 {
		if info, err := os.Stat(mediaPath); err == nil && !info.IsDir() {
			hctx := ctx
			var cancel context.CancelFunc
			if hashTimeoutMillis > 0 {
				hctx, cancel = context.WithTimeout(ctx, time.Duration(hashTimeoutMillis)*time.Millisecond)
			}
			sz, md5Hex, herr := dandan.HashFilePrefixMD5Context(hctx, mediaPath)
			if cancel != nil {
				cancel()
			}
			if herr == nil {
				return fmt.Sprintf("%s:%d:%s", safePath, sz, md5Hex), sz, md5Hex
			}
		}
	}
	return safePath, 0, ""
}

func (e *Engine) onMediaLoaded(ctx context.Context, path string) {
	e.fileTransitioning = false
	e.offsetRebuildAt = time.Time{}
	e.cancelActiveFile()
	e.fileGen++
	gen := e.fileGen

	e.restoreSubAssOverride(ctx)
	e.restoreSecondaryAssOverride(ctx)
	e.cleanupTempAss()
	_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDDanmaku)

	// Re-sync track-list, sid, secondary-sid, video aspect, and media-title on fresh file
	e.hasKnownTrackList = false
	e.tracks = nil
	e.danmakuSid = 0
	e.lastAssPlayResX = 0
	e.videoAspect = 0
	e.mediaTitle = ""
	e.mediaTitleRetried = false
	e.pausedByCommentsHUD = false
	if raw, err := e.ipc.GetPropertyRaw(ctx, "sid"); err == nil {
		e.applySid(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "secondary-sid"); err == nil {
		e.applySecondarySid(raw)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "track-list"); err == nil {
		e.applyTrackList(ctx, raw)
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
	if e.danmakuSid > 0 {
		e.removeDanmakuTrack(ctx)
	} else {
		_ = e.ipc.SetProperty(ctx, "user-data/uvu-danmaku-sid", 0)
	}
	if raw, err := e.ipc.GetPropertyRaw(ctx, "time-pos"); err == nil {
		var tp float64
		if json.Unmarshal(raw, &tp) == nil {
			e.anchorTimeSec = tp
			e.anchorWall = time.Now()
		}
	}

	e.currentPath = path
	e.cacheKey = SanitizeURLForStorage(path)
	e.manualDanmakuEpoch = 0
	e.manualAttrEpoch = 0
	e.searchEpoch = 0
	e.entries = nil
	e.prepared = nil
	e.sessionOffsetSec = config.ClampOffsetSec(e.cfg.DanmakuOffsetSec)
	e.officialShiftSec = 0
	e.matchTitle = ""
	e.matchMethod = ""
	e.dandanAnimeTitle = ""
	e.dandanAnimeID = 0
	e.dandanEpisodeID = 0
	e.dandanBangumiURL = ""
	e.visibleDmCount = 0
	e.lastOsdSentData = ""
	e.rawThreads = nil
	e.reviewsLoadingMore = false
	e.commentsState = osd.CommentsState{
		Tab:      osd.TabEpisodeComments,
		SortMode: osd.SortDefault,
		FontName: e.cfg.HUDFontName,
	}
	mctx := buildMediaPipelineContextFast(path, e.mediaTitle)
	initialKw := extract.CleanSearchKeyword(mctx.fileName)
	if len(mctx.signals.QueryCandidates) > 0 {
		initialKw = mctx.signals.QueryCandidates[0]
	}
	e.searchState = osd.ManualSearchState{
		Target:   osd.SearchTargetDanmaku,
		FontName: e.cfg.HUDFontName,
		Keyword:  initialKw,
	}
	e.syncSearchKeywordProp(ctx)
	e.setHudMode(ctx, osd.HUDNone)
	_ = e.ipc.RemoveOSDOverlay(ctx, osd.OverlayIDHud)

	e.refreshRenderMode(ctx)
	e.syncDebugState(ctx, true)
	e.notifyObserver("anime.file")

	fileCtx, cancel := context.WithCancel(ctx)
	e.fileCtx = fileCtx
	e.fileCancel = cancel
	cfgSnap := e.cfg
	go e.loadPluginPipeline(ctx, fileCtx, gen, cfgSnap, path, e.mediaTitle, e.manualDanmakuEpoch, e.manualAttrEpoch)
}

func (e *Engine) retryPipelineWithMediaTitle(ctx context.Context) {
	e.cancelActiveFile()
	fileCtx, cancel := context.WithCancel(ctx)
	e.fileCtx = fileCtx
	e.fileCancel = cancel
	mctx := buildMediaPipelineContextFast(e.currentPath, e.mediaTitle)
	if len(mctx.signals.QueryCandidates) > 0 {
		e.searchState.Keyword = mctx.signals.QueryCandidates[0]
		e.syncSearchKeywordProp(ctx)
	}
	cfgSnap := e.cfg
	go e.loadPluginPipeline(ctx, fileCtx, e.fileGen, cfgSnap, e.currentPath, e.mediaTitle, e.manualDanmakuEpoch, e.manualAttrEpoch)
}

func sortCommentThreads(raw []bangumi.EpisodeCommentThread, mode osd.CommentsSortMode) []bangumi.EpisodeCommentThread {
	if len(raw) <= 1 || mode == osd.SortDefault || mode == "" {
		out := make([]bangumi.EpisodeCommentThread, len(raw))
		copy(out, raw)
		return out
	}
	out := make([]bangumi.EpisodeCommentThread, len(raw))
	copy(out, raw)
	switch mode {
	case osd.SortHot:
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].ReactionCount != out[j].ReactionCount {
				return out[i].ReactionCount > out[j].ReactionCount
			}
			if len(out[i].Replies) != len(out[j].Replies) {
				return len(out[i].Replies) > len(out[j].Replies)
			}
			return out[i].CreatedAt > out[j].CreatedAt
		})
	case osd.SortLatest:
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].CreatedAt > out[j].CreatedAt
		})
	}
	return out
}

func (e *Engine) applySortedThreads() {
	e.commentsState.Threads = sortCommentThreads(e.rawThreads, e.commentsState.SortMode)
	if e.commentsState.SelectedIdx >= len(e.commentsState.Threads) {
		e.commentsState.SelectedIdx = 0
	}
}

func (e *Engine) applyAttributionState(
	attrib bangumi.AttributionResult,
	threads []bangumi.EpisodeCommentThread,
	loadErr string,
	clearReviews bool,
	overrideConflict *bool,
) {
	e.commentsState.Loading = false
	e.commentsState.SubjectID = attrib.SubjectID
	e.commentsState.SubjectTitle = attrib.SubjectTitle
	e.commentsState.EpisodeID = attrib.EpisodeID
	e.commentsState.EpisodeTitle = attrib.EpisodeTitle
	e.commentsState.EpisodeSort = attrib.EpisodeSort
	e.commentsState.AttributionSrc = attrib.Source
	if overrideConflict != nil {
		e.commentsState.Conflict = *overrideConflict
	} else {
		e.commentsState.Conflict = attrib.Conflict
	}
	e.rawThreads = threads
	e.applySortedThreads()
	e.commentsState.SelectedThread = nil
	e.commentsState.ThreadDetailScroll = 0
	if clearReviews {
		e.commentsState.Reviews = nil
		e.commentsState.ReviewTotal = 0
		e.reviewsLoadingMore = false
	}
	e.commentsState.ErrorText = loadErr
}

func (e *Engine) loadPluginPipeline(runCtx, ctx context.Context, gen int64, cfg config.Config, mediaPath, mediaTitle string, startDmEpoch, startAttrEpoch int64) {
	svc := e.svc()
	fastCtx := buildMediaPipelineContextFast(mediaPath, mediaTitle)
	mctx := buildMediaPipelineContext(mediaPath, mediaTitle)
	fileName := mctx.fileName
	signals := mctx.signals
	folderCacheKey := mctx.folderCacheKey
	safeMediaPath := SanitizeURLForStorage(mediaPath)

	fastKw := extract.CleanSearchKeyword(fastCtx.fileName)
	if len(fastCtx.signals.QueryCandidates) > 0 {
		fastKw = fastCtx.signals.QueryCandidates[0]
	}
	refinedKw := extract.CleanSearchKeyword(mctx.fileName)
	if len(mctx.signals.QueryCandidates) > 0 {
		refinedKw = mctx.signals.QueryCandidates[0]
	}
	if refinedKw != "" && refinedKw != fastKw && ctx.Err() == nil {
		kwCopy := refinedKw
		e.sendAsync(ctx, asyncMsg{
			gen: gen,
			fn: func() {
				if e.searchEpoch == 0 && e.hudMode != osd.HUDManualMatch && !e.searchState.PromptActive {
					e.searchState.Keyword = kwCopy
					e.syncSearchKeywordProp(runCtx)
				}
			},
		})
	}

	var entries []dandan.CommentEntry
	var matchTitle string
	var matchMethod string
	var dandanTitle string
	var dandanAnimeID int64
	var dandanEpisodeID int64
	var dandanBangumiURL string
	var officialShift int
	epHint := mctx.epHint
	seasonHint := mctx.seasonHint

	// 1) Local Bili XML sidecar check BEFORE computing 16MB file hash (zero wasted disk I/O)
	if cfg.LocalBiliXmlSidecar && !strings.Contains(mediaPath, "://") {
		if sidecar := dandan.FindSidecarXML(mediaPath); sidecar != "" {
			if raw, err := os.ReadFile(sidecar); err == nil {
				entries = dandan.ParseBiliXML(string(raw))
				matchTitle = filepath.Base(sidecar)
				matchMethod = "BILI_XML"
			}
		}
	}

	var cacheKey string
	var fileSize int64
	var fileHash string
	hashComputed := false
	ensureCacheKey := func() (string, int64, string) {
		if !hashComputed {
			cacheKey, fileSize, fileHash = stableCacheKeyForPath(ctx, mediaPath, cfg.HashTimeoutMillis)
			hashComputed = true
		}
		return cacheKey, fileSize, fileHash
	}

	// Push sidecar danmaku immediately before computing hash for Bangumi attribution!
	pushedDanmaku := false
	pushDanmakuNow := func(ck string) {
		if len(entries) == 0 || ctx.Err() != nil {
			return
		}
		pushedDanmaku = true
		entriesSnap := entries
		shiftSnap := officialShift
		matchTitleSnap := matchTitle
		matchMethodSnap := matchMethod
		dandanTitleSnap := dandanTitle
		dandanAnimeIDSnap := dandanAnimeID
		dandanEpisodeIDSnap := dandanEpisodeID
		dandanBangumiURLSnap := dandanBangumiURL
		e.sendAsync(ctx, asyncMsg{
			gen: gen,
			fn: func() {
				if ck != "" {
					e.cacheKey = ck
				}
				if e.manualDanmakuEpoch != startDmEpoch {
					return
				}
				e.entries = entriesSnap
				e.prepared = nil
				e.assDirty = true
				if shiftSnap != 0 {
					e.officialShiftSec = float64(shiftSnap)
					e.sessionOffsetSec = config.ClampOffsetSec(e.cfg.DanmakuOffsetSec + float64(shiftSnap))
				}
				e.matchTitle = matchTitleSnap
				e.matchMethod = matchMethodSnap
				e.dandanAnimeTitle = dandanTitleSnap
				e.dandanAnimeID = dandanAnimeIDSnap
				e.dandanEpisodeID = dandanEpisodeIDSnap
				if dandanBangumiURLSnap != "" {
					e.dandanBangumiURL = dandanBangumiURLSnap
				}
				e.refreshRenderMode(runCtx)
				e.showToast(runCtx, fmt.Sprintf(pickLocaleText(e.isZh(), "已加载弹幕 %d 条 (%s)", "Loaded %d danmaku (%s)"), len(entriesSnap), matchMethodSnap))
				e.notifyObserver("anime.state")
				e.notifyObserver("anime.schema")
				if e.hudMode == osd.HUDComments && e.commentsState.SubjectID == nil && !e.commentsState.Loading {
					e.reloadCommentsAttribution(runCtx)
				}
			},
		})
	}
	if len(entries) > 0 {
		pushDanmakuNow("")
	}

	if len(entries) == 0 {
		ensureCacheKey()
	}

	var dandanTerminalErr error
	recordDandanErr := func(err error) bool {
		if dandan.IsTerminalAvailabilityError(err) {
			if dandanTerminalErr == nil {
				dandanTerminalErr = err
			}
			return true
		}
		return false
	}

	// 2) Persisted manual / auto per-episode danmaku cache
	if len(entries) == 0 && svc.cache != nil {
		manual, ok := svc.cache.LoadManualDanmaku(cacheKey)
		if !ok && cacheKey != safeMediaPath {
			manual, ok = svc.cache.LoadManualDanmaku(safeMediaPath)
		}
		if ok {
			if c, err := svc.dandan.Comments(ctx, manual.EpisodeID, true); err == nil {
				entries = c
				matchTitle = manual.AnimeTitle + " - " + manual.EpisodeTitle
				dandanTitle = manual.AnimeTitle
				dandanAnimeID = manual.AnimeID
				dandanEpisodeID = manual.EpisodeID
				if manual.MatchMethod != "" {
					matchMethod = manual.MatchMethod
				} else {
					matchMethod = "MANUAL"
				}
			} else {
				recordDandanErr(err)
			}
		}
	}

	// 2.5) FolderDanmakuBinding propagation (safe guarded folder-level danmaku reuse)
	if len(entries) == 0 && dandanTerminalErr == nil && svc.cache != nil && folderCacheKey != "" {
		if fb, ok := svc.cache.LoadFolderDanmaku(folderCacheKey); ok && bangumi.ShouldUseFolderDanmakuBinding(fb, &signals) {
			if bgmAnime, err := svc.dandan.Bangumi(ctx, fb.AnimeID); err == nil && bgmAnime != nil {
				eps := make([]match.Episode, len(bgmAnime.Episodes))
				for i, ep := range bgmAnime.Episodes {
					num := ep.EpisodeNumber
					eps[i] = match.Episode{EpisodeID: ep.EpisodeID, EpisodeNumber: &num, EpisodeTitle: ep.EpisodeTitle}
				}
				if located := match.LocateEpisodeForFolderBinding(eps, fileName, epHint, int64(fb.EpisodeOffset), signals.SiblingMinEpisode, signals.IsSpecial, signals.SpecialIndex, signals.EpisodeDecimalHint); located != nil {
					if c, cerr := svc.dandan.Comments(ctx, located.EpisodeID, true); cerr == nil {
						entries = c
						matchTitle = bgmAnime.AnimeTitle + " - " + located.EpisodeTitle
						dandanTitle = bgmAnime.AnimeTitle
						dandanAnimeID = bgmAnime.AnimeID
						dandanEpisodeID = located.EpisodeID
						dandanBangumiURL = bgmAnime.BangumiURL
						if fb.Manual {
							matchMethod = "MANUAL"
						} else {
							matchMethod = "DANDANPLAY_DATABASE"
						}
					} else {
						recordDandanErr(cerr)
					}
				}
			} else if err != nil {
				recordDandanErr(err)
			}
		}
	}

	// 3) Dandanplay v2 Hash match (including safe disambiguation of !isMatched candidates)
	if len(entries) == 0 && dandanTerminalErr == nil && fileHash != "" {
		if mr, err := svc.dandan.Match(ctx, fileName, fileHash, fileSize); err == nil && len(mr.Matches) > 0 {
			var best *dandan.MatchResult
			if mr.IsMatched {
				b := mr.Matches[0]
				best = &b
			} else {
				cands := make([]match.DandanMatchCandidate, len(mr.Matches))
				for i, m := range mr.Matches {
					cands[i] = match.DandanMatchCandidate{
						EpisodeID:    m.EpisodeID,
						AnimeID:      m.AnimeID,
						AnimeTitle:   m.AnimeTitle,
						EpisodeTitle: m.EpisodeTitle,
						Type:         m.Type,
						Shift:        m.Shift,
					}
				}
				if dis := match.DisambiguateDandanMatches(cands, fileName, &signals, seasonHint, epHint); dis != nil {
					best = &dandan.MatchResult{
						EpisodeID:    dis.EpisodeID,
						AnimeID:      dis.AnimeID,
						AnimeTitle:   dis.AnimeTitle,
						EpisodeTitle: dis.EpisodeTitle,
						Type:         dis.Type,
						Shift:        dis.Shift,
					}
				}
			}
			if best != nil {
				if c, cerr := svc.dandan.Comments(ctx, best.EpisodeID, true); cerr == nil {
					entries = c
					matchTitle = best.AnimeTitle + " - " + best.EpisodeTitle
					dandanTitle = best.AnimeTitle
					dandanAnimeID = best.AnimeID
					dandanEpisodeID = best.EpisodeID
					officialShift = best.Shift
					matchMethod = "HASH"
					if svc.cache != nil && epHint != nil && *epHint > 0 && bangumi.CanWriteFolderDanmakuBinding(folderCacheKey, &signals, *epHint, *epHint) {
						svc.cache.SaveFolderDanmaku(folderCacheKey, bangumi.FolderDanmakuBinding{
							AnimeID:         best.AnimeID,
							AnimeTitle:      best.AnimeTitle,
							EpisodeOffset:   0,
							MediaForm:       string(signals.MediaFormHint),
							SampleFileTitle: extract.ParseMediaIdentitySignals(signals.FileName, "", nil).SeriesRoot,
							Manual:          false,
						}, bangumi.DefaultAutoCacheTTL)
					}
				} else {
					recordDandanErr(cerr)
				}
			}
		} else if err != nil {
			recordDandanErr(err)
		}
	}

	searchDandanByKeywords := func(keywords []string, targetBangumiSubjectID int64) {
		if dandanTerminalErr != nil {
			return
		}
		// If targetBangumiSubjectID is provided, first attempt exact bangumiId bridge across searchAnime results
		if targetBangumiSubjectID > 0 {
			for _, kw := range keywords {
				if strings.TrimSpace(kw) == "" {
					continue
				}
				animes, err := svc.dandan.SearchAnime(ctx, kw)
				if err != nil {
					if recordDandanErr(err) {
						return
					}
					continue
				}
				if len(animes) == 0 {
					continue
				}
				var bridged []dandan.AnimeSummary
				for _, a := range animes {
					if bid, perr := strconv.ParseInt(strings.TrimSpace(a.BangumiID), 10, 64); perr == nil && bid == targetBangumiSubjectID {
						bridged = append(bridged, a)
					}
				}
				if len(bridged) == 1 {
					if bgmAnime, berr := svc.dandan.Bangumi(ctx, bridged[0].AnimeID); berr == nil && bgmAnime != nil {
						eps := make([]match.Episode, len(bgmAnime.Episodes))
						for i, ep := range bgmAnime.Episodes {
							num := ep.EpisodeNumber
							eps[i] = match.Episode{EpisodeID: ep.EpisodeID, EpisodeNumber: &num, EpisodeTitle: ep.EpisodeTitle}
						}
						if located := match.LocateEpisodeWithHints(eps, fileName, epHint, nil, 0, false, true, signals.SiblingMinEpisode, signals.IsSpecial, signals.SpecialIndex, signals.EpisodeDecimalHint); located != nil {
							if c, cerr := svc.dandan.Comments(ctx, located.EpisodeID, true); cerr == nil {
								entries = c
								matchTitle = bgmAnime.AnimeTitle + " - " + located.EpisodeTitle
								dandanTitle = bgmAnime.AnimeTitle
								dandanAnimeID = bgmAnime.AnimeID
								dandanEpisodeID = located.EpisodeID
								dandanBangumiURL = bgmAnime.BangumiURL
								matchMethod = "BANGUMI_DATABASE"
								return
							} else if recordDandanErr(cerr) {
								return
							}
						}
					} else if recordDandanErr(berr) {
						return
					}
				}
			}
		}
		for _, kw := range keywords {
			if strings.TrimSpace(kw) == "" {
				continue
			}
			animes, err := svc.dandan.SearchAnime(ctx, kw)
			if err != nil {
				if recordDandanErr(err) {
					return
				}
				continue
			}
			if len(animes) == 0 {
				continue
			}
			converted := make([]match.Anime, len(animes))
			for i, a := range animes {
				converted[i] = match.Anime{AnimeID: a.AnimeID, AnimeTitle: a.AnimeTitle, Type: a.Type}
			}
			sel := match.SelectAnimeForFileNameSearchDetailed(converted, seasonHint, signals.ArcSubtitle, signals.MediaFormHint, kw, signals.PartHint)
			if sel == nil {
				continue
			}
			bgmAnime, err := svc.dandan.Bangumi(ctx, sel.Anime.AnimeID)
			if err != nil {
				if recordDandanErr(err) {
					return
				}
				continue
			}
			if bgmAnime == nil {
				continue
			}
			eps := make([]match.Episode, len(bgmAnime.Episodes))
			for i, ep := range bgmAnime.Episodes {
				num := ep.EpisodeNumber
				eps[i] = match.Episode{EpisodeID: ep.EpisodeID, EpisodeNumber: &num, EpisodeTitle: ep.EpisodeTitle}
			}
			if located := match.LocateEpisodeWithHints(eps, fileName, epHint, nil, 0, false, true, signals.SiblingMinEpisode, signals.IsSpecial, signals.SpecialIndex, signals.EpisodeDecimalHint); located != nil {
				if c, cerr := svc.dandan.Comments(ctx, located.EpisodeID, true); cerr == nil {
					entries = c
					matchTitle = bgmAnime.AnimeTitle + " - " + located.EpisodeTitle
					dandanTitle = bgmAnime.AnimeTitle
					dandanAnimeID = bgmAnime.AnimeID
					dandanEpisodeID = located.EpisodeID
					dandanBangumiURL = bgmAnime.BangumiURL
					matchMethod = "FILENAME_SEARCH"
					return
				} else if recordDandanErr(cerr) {
					return
				}
			}
		}
	}

	// 4) Multi-query MediaIdentitySignals filename search fallback
	if len(entries) == 0 && dandanTerminalErr == nil {
		kws := append([]string{}, signals.QueryCandidates...)
		if fallback := extract.CleanSearchKeyword(fileName); fallback != "" {
			kws = append(kws, fallback)
		}
		searchDandanByKeywords(kws, 0)
	}

	if ctx.Err() != nil {
		return
	}

	// Push Danmaku immediately to main loop BEFORE fetching bangumiUrl metadata!
	if len(entries) > 0 && !pushedDanmaku {
		pushDanmakuNow(cacheKey)
	}

	// Fetch bangumiUrl AFTER danmaku is already displayed (uses 10-min in-memory cache)
	if dandanAnimeID > 0 && dandanBangumiURL == "" {
		if bgmAnime, err := svc.dandan.Bangumi(ctx, dandanAnimeID); err == nil && bgmAnime != nil {
			dandanBangumiURL = bgmAnime.BangumiURL
			if dandanBangumiURL != "" {
				urlCopy := dandanBangumiURL
				e.sendAsync(ctx, asyncMsg{
					gen: gen,
					fn: func() {
						e.dandanBangumiURL = urlCopy
					},
				})
			}
		}
	}

	// 5) Lazy Bangumi attribution: only run eagerly when Danmaku did not match (needed for reverse-rescue).
	// When Danmaku already matched (including local .xml sidecar), skip 16 MiB hash & Bangumi HTTP until
	// the user opens Comments HUD (`openCommentsHUD` triggers `reloadCommentsAttribution` lazily using dandanAnimeID/URL).
	if cfg.BangumiCommentsEnabled && len(entries) == 0 {
		ensureCacheKey()
		sigCopy := signals
		attrib := svc.resolver.Resolve(ctx, bangumi.AttributionRequest{
			CacheKey:         cacheKey,
			FileName:         fileName,
			DandanAnimeTitle: dandanTitle,
			DandanAnimeID:    dandanAnimeID,
			DandanBangumiURL: dandanBangumiURL,
			EpisodeHint:      epHint,
			SeasonHint:       seasonHint,
			Signals:          &sigCopy,
			FolderCacheKey:   folderCacheKey,
		})

		// Reverse rescue: Bangumi subjectId exact bridge first, then official title fallback
		if len(entries) == 0 && dandanTerminalErr == nil && attrib.SubjectID != nil && !attrib.Conflict && strings.TrimSpace(attrib.SubjectTitle) != "" {
			searchDandanByKeywords([]string{attrib.SubjectTitle}, *attrib.SubjectID)
			if len(entries) > 0 {
				pushDanmakuNow(cacheKey)
			}
		}

		var threads []bangumi.EpisodeCommentThread
		var loadErr string
		if attrib.EpisodeID != nil && *attrib.EpisodeID > 0 {
			th, err := svc.comments.GetEpisodeComments(ctx, *attrib.EpisodeID)
			if err != nil {
				loadErr = err.Error()
			} else {
				threads = th
			}
		}
		if ctx.Err() != nil {
			return
		}
		e.sendAsync(ctx, asyncMsg{
			gen: gen,
			fn: func() {
				if e.cacheKey == safeMediaPath && cacheKey != "" {
					e.cacheKey = cacheKey
				}
				if e.manualAttrEpoch != startAttrEpoch {
					return
				}
				e.applyAttributionState(attrib, threads, loadErr, false, nil)
				e.notifyObserver("anime.comments")
				if e.hudMode == osd.HUDComments {
					e.renderHUD(runCtx)
				}
			},
		})
	}

	// Lightweight shortcut discovery OSD hint when auto-match finds no danmaku
	if len(entries) == 0 && ctx.Err() == nil {
		termErr := dandanTerminalErr
		e.sendAsync(ctx, asyncMsg{
			gen: gen,
			fn: func() {
				if e.manualDanmakuEpoch == startDmEpoch && len(e.entries) == 0 {
					zh := e.isZh()
					toastMsg := pickLocaleText(zh,
						"未自动匹配到弹幕 · 按 Shift+M 手动匹配 / Shift+C 评论 / Shift+D 开关",
						"No auto-matched danmaku · Shift+M Match / Shift+C Comments / Shift+D Toggle")
					if termErr != nil {
						if friendly, ok := dandan.FormatUserError(termErr, zh); ok {
							toastMsg = friendly
						}
					}
					e.showToast(runCtx, toastMsg)
				}
			},
		})
	}
}

func (e *Engine) reloadCommentsAttribution(ctx context.Context) {
	e.commentsState.Loading = true
	e.commentsState.ErrorText = ""
	e.renderHUD(ctx)
	gen := e.fileGen
	attrEpoch := e.manualAttrEpoch
	path := e.currentPath
	mediaTitle := e.mediaTitle
	safePath := SanitizeURLForStorage(path)
	ck := e.cacheKey
	dTitle := e.dandanAnimeTitle
	if dTitle == "" {
		dTitle = strings.Split(e.matchTitle, " - ")[0]
	}
	dAnimeID := e.dandanAnimeID
	dBangumiURL := e.dandanBangumiURL
	hashTimeout := e.cfg.HashTimeoutMillis
	zh := e.isZh()
	fctx := e.activeFileCtx(ctx)
	svc := e.svc()
	go func() {
		if ck == safePath && path != "" {
			ck, _, _ = stableCacheKeyForPath(fctx, path, hashTimeout)
		}
		mctx := buildMediaPipelineContext(path, mediaTitle)
		sigCopy := mctx.signals
		if dBangumiURL == "" && dAnimeID > 0 {
			if bgm, err := svc.dandan.Bangumi(fctx, dAnimeID); err == nil && bgm != nil {
				dBangumiURL = bgm.BangumiURL
			}
		}
		attrib := svc.resolver.Resolve(fctx, bangumi.AttributionRequest{
			CacheKey:         ck,
			FileName:         mctx.fileName,
			DandanAnimeTitle: dTitle,
			DandanAnimeID:    dAnimeID,
			DandanBangumiURL: dBangumiURL,
			EpisodeHint:      mctx.epHint,
			SeasonHint:       mctx.seasonHint,
			Signals:          &sigCopy,
			FolderCacheKey:   mctx.folderCacheKey,
		})
		var th []bangumi.EpisodeCommentThread
		var lerr string
		if attrib.EpisodeID != nil && *attrib.EpisodeID > 0 {
			loaded, err := svc.comments.GetEpisodeComments(fctx, *attrib.EpisodeID)
			if err != nil {
				lerr = formatBangumiUserError(err, zh)
			} else {
				th = loaded
			}
		}
		if fctx.Err() != nil {
			return
		}
		e.sendAsync(fctx, asyncMsg{
			gen: gen,
			fn: func() {
				if e.cacheKey == safePath {
					e.cacheKey = ck
				}
				if e.manualAttrEpoch != attrEpoch {
					return
				}
				e.applyAttributionState(attrib, th, lerr, false, nil)
				e.commentsState.SelectedIdx = 0
				e.notifyObserver("anime.comments")
				if e.hudMode == osd.HUDComments {
					e.renderHUD(ctx)
					if lerr != "" && len(e.commentsState.Threads) > 0 {
						e.showToast(ctx, pickLocaleText(e.isZh(), "评论刷新失败: ", "Refresh failed: ")+lerr)
					}
				}
			},
		})
	}()
}

func (e *Engine) loadReviewsAsync(ctx context.Context) {
	e.loadReviewsPageAsync(ctx, false)
}

func (e *Engine) loadReviewsPageAsync(ctx context.Context, appendMore bool) {
	if e.commentsState.SubjectID == nil || *e.commentsState.SubjectID <= 0 {
		return
	}
	if appendMore && e.reviewsLoadingMore {
		return
	}
	sid := *e.commentsState.SubjectID
	offset := 0
	if appendMore {
		offset = len(e.commentsState.Reviews)
		e.reviewsLoadingMore = true
	} else {
		e.commentsState.Loading = true
		e.renderHUD(ctx)
	}
	gen := e.fileGen
	fctx := e.activeFileCtx(ctx)
	svc := e.svc()
	go func() {
		revs, total, err := svc.comments.GetSubjectReviews(fctx, sid, 20, offset)
		if fctx.Err() != nil {
			return
		}
		e.sendAsync(fctx, asyncMsg{
			gen: gen,
			fn: func() {
				e.commentsState.Loading = false
				e.reviewsLoadingMore = false
				if err != nil {
					if !appendMore {
						e.commentsState.ErrorText = err.Error()
					}
				} else {
					if appendMore {
						seen := make(map[int64]struct{}, len(e.commentsState.Reviews))
						for _, existing := range e.commentsState.Reviews {
							seen[existing.BlogID] = struct{}{}
						}
						for _, item := range revs {
							if _, dup := seen[item.BlogID]; !dup {
								seen[item.BlogID] = struct{}{}
								e.commentsState.Reviews = append(e.commentsState.Reviews, item)
							}
						}
					} else {
						e.commentsState.Reviews = revs
						e.commentsState.SelectedIdx = 0
					}
					if total > e.commentsState.ReviewTotal || !appendMore {
						e.commentsState.ReviewTotal = total
					}
				}
				e.notifyObserver("anime.comments")
				if e.hudMode == osd.HUDComments {
					e.renderHUD(ctx)
				}
			},
		})
	}()
}
