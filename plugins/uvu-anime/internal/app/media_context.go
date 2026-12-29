package app

import (
	"context"
	"fmt"
	"net/url"
	"os"
	stdpath "path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/extract"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
)

const maxDesktopSiblingVideoFiles = 250

var desktopVideoExtensions = map[string]struct{}{
	".mkv": {}, ".mp4": {}, ".m4v": {}, ".avi": {}, ".mov": {}, ".wmv": {},
	".flv": {}, ".webm": {}, ".ts": {}, ".m2ts": {}, ".mts": {}, ".rmvb": {},
	".rm": {}, ".mpg": {}, ".mpeg": {}, ".vob": {}, ".ogm": {}, ".3gp": {},
}

var reOpaqueStreamStem = regexp.MustCompile(`(?i)^(?:stream|video|play|movie|media|index|master|playlist|file|download|watch|[0-9a-f]{8,}|[0-9]{1,12})$`)

func toMatchEpisodes(in []dandan.Episode) []match.Episode {
	eps := make([]match.Episode, len(in))
	for i, ep := range in {
		num := ep.EpisodeNumber
		eps[i] = match.Episode{
			EpisodeID:     ep.EpisodeID,
			EpisodeNumber: &num,
			EpisodeTitle:  ep.EpisodeTitle,
		}
	}
	return eps
}

func preferredSearchKeyword(mctx mediaPipelineContext) string {
	if len(mctx.signals.QueryCandidates) > 0 {
		return mctx.signals.QueryCandidates[0]
	}
	return extract.CleanSearchKeyword(mctx.fileName)
}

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
	rest := strings.ReplaceAll(s[sep+3:], "\\", "/")
	var authority, rawPath string
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		authority = rest[:slash]
		rawPath = rest[slash:]
	} else {
		authority = rest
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

type danmakuMatchResult struct {
	entries          []dandan.CommentEntry
	matchTitle       string
	matchMethod      string
	dandanTitle      string
	dandanAnimeID    int64
	dandanEpisodeID  int64
	dandanBangumiURL string
	officialShift    int
}

func loadLocalSidecarDanmaku(cfg config.Config, mediaPath string) (danmakuMatchResult, bool) {
	if !cfg.LocalBiliXmlSidecar || strings.Contains(mediaPath, "://") {
		return danmakuMatchResult{}, false
	}
	sidecar := dandan.FindSidecarXML(mediaPath)
	if sidecar == "" {
		return danmakuMatchResult{}, false
	}
	raw, err := os.ReadFile(sidecar) //nolint:gosec // G304: reads local sidecar XML located beside the active media file
	if err != nil {
		return danmakuMatchResult{}, false
	}
	return danmakuMatchResult{
		entries:     dandan.ParseBiliXML(string(raw)),
		matchTitle:  filepath.Base(sidecar),
		matchMethod: "BILI_XML",
	}, true
}

func pickBestDandanHashMatch(mr *dandan.MatchResponse, mctx mediaPipelineContext) *dandan.MatchResult {
	if mr == nil || len(mr.Matches) == 0 {
		return nil
	}
	if mr.IsMatched {
		b := mr.Matches[0]
		return &b
	}
	cands := make([]match.DandanMatchCandidate, len(mr.Matches))
	for i, m := range mr.Matches {
		cands[i] = match.DandanMatchCandidate{
			EpisodeID: m.EpisodeID, AnimeID: m.AnimeID, AnimeTitle: m.AnimeTitle,
			EpisodeTitle: m.EpisodeTitle, Type: m.Type, Shift: m.Shift,
		}
	}
	dis := match.DisambiguateDandanMatches(cands, mctx.fileName, &mctx.signals, mctx.seasonHint, mctx.epHint)
	if dis == nil {
		return nil
	}
	return &dandan.MatchResult{
		EpisodeID: dis.EpisodeID, AnimeID: dis.AnimeID, AnimeTitle: dis.AnimeTitle,
		EpisodeTitle: dis.EpisodeTitle, Type: dis.Type, Shift: dis.Shift,
	}
}

func findUniqueBangumiBridgedAnime(animes []dandan.AnimeSummary, targetBangumiSubjectID int64) (int64, bool) {
	var bridgedID int64
	count := 0
	for _, a := range animes {
		if bid, perr := strconv.ParseInt(strings.TrimSpace(a.BangumiID), 10, 64); perr == nil && bid == targetBangumiSubjectID {
			bridgedID = a.AnimeID
			count++
		}
	}
	return bridgedID, count == 1
}

func selectDandanAnimeByKeyword(animes []dandan.AnimeSummary, mctx mediaPipelineContext, kw string) (int64, bool) {
	if len(animes) == 0 {
		return 0, false
	}
	converted := make([]match.Anime, len(animes))
	for i, a := range animes {
		converted[i] = match.Anime{AnimeID: a.AnimeID, AnimeTitle: a.AnimeTitle, Type: a.Type}
	}
	sel := match.SelectAnimeForFileNameSearchDetailed(converted, mctx.seasonHint, mctx.signals.ArcSubtitle, mctx.signals.MediaFormHint, kw, mctx.signals.PartHint)
	if sel == nil {
		return 0, false
	}
	return sel.Anime.AnimeID, true
}

func resolveAttributionAndEpisodeComments(
	ctx context.Context,
	svc *serviceBundle,
	req bangumi.AttributionRequest,
	formatErr func(error) string,
) (bangumi.AttributionResult, []bangumi.EpisodeCommentThread, string) {
	attrib := svc.resolver.Resolve(ctx, req)
	if attrib.EpisodeID == nil || *attrib.EpisodeID <= 0 {
		return attrib, nil, ""
	}
	threads, err := svc.comments.GetEpisodeComments(ctx, *attrib.EpisodeID)
	if err != nil {
		return attrib, nil, formatErr(err)
	}
	return attrib, threads, ""
}

func (p *mediaPipelineRunner) fetchDandanAnimeComments(animeID int64, matchMethod string, locate func([]match.Episode) *match.Episode) bool {
	bgmAnime, err := p.svc.dandan.Bangumi(p.ctx, animeID)
	if err != nil {
		p.recordDandanErr(err)
		return false
	}
	if bgmAnime == nil {
		return false
	}
	located := locate(toMatchEpisodes(bgmAnime.Episodes))
	if located == nil {
		return false
	}
	c, cerr := p.svc.dandan.Comments(p.ctx, located.EpisodeID, true)
	if cerr != nil {
		p.recordDandanErr(cerr)
		return false
	}
	p.dm = danmakuMatchResult{
		entries: c, matchTitle: bgmAnime.AnimeTitle + " - " + located.EpisodeTitle,
		matchMethod: matchMethod, dandanTitle: bgmAnime.AnimeTitle,
		dandanAnimeID: bgmAnime.AnimeID, dandanEpisodeID: located.EpisodeID,
		dandanBangumiURL: bgmAnime.BangumiURL,
	}
	return true
}

func (p *mediaPipelineRunner) locateWithHints(eps []match.Episode) *match.Episode {
	return match.LocateEpisodeWithHints(eps, p.mctx.fileName, p.mctx.epHint, nil, 0, false, true, p.mctx.signals.SiblingMinEpisode, p.mctx.signals.IsSpecial, p.mctx.signals.SpecialIndex, p.mctx.signals.EpisodeDecimalHint)
}

func (p *mediaPipelineRunner) tryBridgeBangumiSubject(keywords []string, targetBangumiSubjectID int64) bool {
	for _, kw := range keywords {
		if strings.TrimSpace(kw) == "" {
			continue
		}
		animes, err := p.svc.dandan.SearchAnime(p.ctx, kw)
		if err != nil {
			if p.recordDandanErr(err) {
				return false
			}
			continue
		}
		if bridgedID, ok := findUniqueBangumiBridgedAnime(animes, targetBangumiSubjectID); ok {
			if p.fetchDandanAnimeComments(bridgedID, "BANGUMI_DATABASE", p.locateWithHints) {
				return true
			}
			if p.dandanTerminalErr != nil {
				return false
			}
		}
	}
	return false
}

func (p *mediaPipelineRunner) searchDandanByKeywords(keywords []string, targetBangumiSubjectID int64) {
	if p.dandanTerminalErr != nil {
		return
	}
	if targetBangumiSubjectID > 0 && p.tryBridgeBangumiSubject(keywords, targetBangumiSubjectID) {
		return
	}
	if p.dandanTerminalErr != nil {
		return
	}
	for _, kw := range keywords {
		if strings.TrimSpace(kw) == "" {
			continue
		}
		animes, err := p.svc.dandan.SearchAnime(p.ctx, kw)
		if err != nil {
			if p.recordDandanErr(err) {
				return
			}
			continue
		}
		if animeID, ok := selectDandanAnimeByKeyword(animes, p.mctx, kw); ok {
			if p.fetchDandanAnimeComments(animeID, "FILENAME_SEARCH", p.locateWithHints) || p.dandanTerminalErr != nil {
				return
			}
		}
	}
}
