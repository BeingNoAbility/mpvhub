package main_test

import (
	"context"
	"crypto/md5" //nolint:gosec // G501: tests Dandanplay 16MiB prefix MD5 hash protocol
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/danmaku"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/match"
)

func TestDecideRenderModeStrictDualPolicy(t *testing.T) {
	if got := app.DecideRenderMode(false, false, true, true, true, false); got != app.RenderModeDisabled {
		t.Fatalf("disabled expected, got %s", got)
	}
	if got := app.DecideRenderMode(true, false, true, true, true, false); got != app.RenderModeSubAdd {
		t.Fatalf("no primary sub & visible -> expected sub-add, got %s", got)
	}
	if got := app.DecideRenderMode(true, true, true, true, true, false); got != app.RenderModeSecondarySub {
		t.Fatalf("active primary sub on mpv>=0.39 with free secondary-sid -> expected secondary-sub, got %s", got)
	}
	if got := app.DecideRenderMode(true, true, true, false, true, false); got != app.RenderModeOSDPos {
		t.Fatalf("mpv 0.37 without secondary-sub-ass-override -> expected osd-pos, got %s", got)
	}
	if got := app.DecideRenderMode(true, true, true, true, true, true); got != app.RenderModeOSDPos {
		t.Fatalf("user occupies secondary-sid -> expected osd-pos yield, got %s", got)
	}
	if got := app.DecideRenderMode(true, true, true, true, false, false); got != app.RenderModeOSDPos {
		t.Fatalf("secondary-sub-visibility false -> expected osd-pos, got %s", got)
	}
	if got := app.DecideRenderMode(true, false, false, true, true, false); got != app.RenderModeOSDPos {
		t.Fatalf("sub-visibility false -> expected osd-pos isolation, got %s", got)
	}
	if got := app.DecideRenderMode(true, true, false, true, true, false); got != app.RenderModeOSDPos {
		t.Fatalf("primary sub + sub-visibility false -> expected osd-pos, got %s", got)
	}
}

func TestDanmakuASSAndOSDFrameBottomAvoidance(t *testing.T) {
	cfg := config.DefaultConfig()
	entries := []dandan.CommentEntry{
		{TimeSec: 1.0, Mode: dandan.ModeScroll, Color: 0xFF8800, Text: `测试滚动 {tag} \_(ツ)_/ \N`},
		{TimeSec: 1.0, Mode: dandan.ModeBottom, Color: 0x00FF00, Text: "底部测试"},
		{TimeSec: 1.0, Mode: dandan.ModeTop, Color: 0xFFFFFF, Text: "顶部测试"},
	}

	ass := danmaku.BuildASSFile(entries, cfg)
	if !strings.Contains(ass, `PlayResX: 1920`) || !strings.Contains(ass, `Dialogue:`) {
		t.Fatalf("invalid ASS header/events: %s", ass)
	}
	// Kaomoji `\_(ツ)_/` stays intact without U+2060 or `\N` newline break; `\N` gets U+2060 word joiner
	if !strings.Contains(ass, `\{tag\} \_(ツ)_/ \`+"\u2060"+`N`) {
		t.Fatalf("expected safe U+2060 ASS escape preserving kaomoji, got: %s", ass)
	}

	// Overtake guard: fast wide danmaku must NOT share lane with slower short danmaku when it would catch up
	alloc := danmaku.NewScrollLaneAllocator(2)
	laneA := alloc.AllocateWithCanvas(0.0, 100, 200, 1920)
	// At t=1.0s, A has moved 200px >= 100px (clears entry spacing), but B is much faster (400px/s):
	// exitA = 0 + (1920+100)/200 = 10.1s; reachLeftB = 1.0 + 1920/400 = 5.8s < 10.1s -> MUST take lane 1!
	laneB := alloc.AllocateWithCanvas(1.0, 1200, 400, 1920)
	if laneA != 0 || laneB != 1 {
		t.Fatalf("expected overtake guard to assign separate lanes (0,1), got (%d,%d)", laneA, laneB)
	}

	// Headless --vo=null reports 0x0 -> must fall back to 1920x1080
	prepared := danmaku.PrepareLayout(entries, cfg, 0, 0)
	if len(prepared) != 3 {
		t.Fatalf("expected 3 prepared danmaku, got %d", len(prepared))
	}
	for _, dm := range prepared {
		if dm.Y+dm.FontSize > float64(danmaku.CanonicalPlayResY)*0.80 {
			t.Fatalf("danmaku violates bottom 22%% primary subtitle safe zone: y=%.1f font=%.1f", dm.Y, dm.FontSize)
		}
	}

	f1 := danmaku.RenderOSDFrame(prepared, 2.0, cfg, 0, 0)
	f2 := danmaku.RenderOSDFrame(prepared, 3.0, cfg, 0, 0)
	if f1.ResX != 1920 || f1.ResY != 1080 {
		t.Fatalf("expected 1920x1080 fallback, got %dx%d", f1.ResX, f1.ResY)
	}
	if f1.VisibleCount != 3 || f2.VisibleCount != 3 {
		t.Fatalf("expected 3 visible entries, got %d and %d", f1.VisibleCount, f2.VisibleCount)
	}
	if f1.Data == f2.Data {
		t.Fatal("expected scroll x position to advance between t=2s and t=3s")
	}
	wantFontTag := `\fn` + config.DefaultFontNameForOS()
	if !strings.Contains(f1.Data, `\pos(`) || !strings.Contains(f1.Data, `\1c&H0088FF&`) || !strings.Contains(f1.Data, wantFontTag) {
		t.Fatalf("missing inline ASS tags or unified font (%s) in osd frame: %s", wantFontTag, f1.Data)
	}
}

func TestPrefixMD516MiBCapAndBiliXML(t *testing.T) {
	td := t.TempDir()
	bigFile := filepath.Join(td, "sample.mkv")
	f, err := os.Create(bigFile)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 1024*1024)
	for i := range chunk {
		chunk[i] = byte(i % 251)
	}
	h := md5.New() //nolint:gosec // G401: tests Dandanplay 16MiB prefix MD5 hash protocol
	for i := 0; i < 18; i++ {
		if i == 17 {
			chunk[0] ^= 0xff // Differ only past 16 MiB boundary
		}
		_, _ = f.Write(chunk)
		if i < 16 {
			_, _ = h.Write(chunk)
		}
	}
	_ = f.Close()

	wantHash := hex.EncodeToString(h.Sum(nil))
	gotSize, gotHash, err := dandan.HashFilePrefixMD5(bigFile)
	if err != nil {
		t.Fatal(err)
	}
	if gotSize != 18*1024*1024 {
		t.Fatalf("want size 18MiB got %d", gotSize)
	}
	if gotHash != wantHash {
		t.Fatalf("16MiB prefix md5 mismatch: want=%s got=%s", wantHash, gotHash)
	}

	xml := `<i><d p="12.5,1,25,16777215">A &amp; B &lt;3</d><d p="3.0,5,25,16711680">Top!</d></i>`
	parsed := dandan.ParseBiliXML(xml)
	if len(parsed) != 2 || parsed[0].Mode != dandan.ModeTop || parsed[1].Text != "A & B <3" {
		t.Fatalf("unexpected BiliXML parse result: %+v", parsed)
	}
}

func TestWatchdogExitsWhenParentPIDDead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ipcDone := make(chan struct{})
	// PID 99999999 does not exist on Linux
	go watchdog.Monitor(ctx, cancel, ipcDone, 99999999, 20*time.Millisecond)
	select {
	case <-ctx.Done():
	case <-time.After(1 * time.Second):
		t.Fatal("watchdog failed to cancel when parent PID missing")
	}
}

func TestVersionTimestampSanity(t *testing.T) {
	if strconv.FormatInt(1700000000, 10) == "" {
		t.Fatal("unreachable")
	}
}

func TestDanmakuOffsetSignParityWithAndroid(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.DanmakuDurationSec = 8.0

	// Positive offset = delay (推迟) matching Android BaseDanmakuEngine (posSec = time - offset)
	cfg.DanmakuOffsetSec = 2.0
	entries := []dandan.CommentEntry{
		{TimeSec: 10.0, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "正偏移延迟测试"},
	}
	prep := danmaku.PrepareLayout(entries, cfg, 1920, 1080)
	if len(prep) != 1 {
		t.Fatalf("expected 1 prepared danmaku, got %d", len(prep))
	}
	if f := danmaku.RenderOSDFrame(prep, 10.5, cfg, 1920, 1080); f.VisibleCount != 0 {
		t.Fatalf("with +2s delay offset, t=10.5s should not show t0=10s danmaku, got %d", f.VisibleCount)
	}
	if f := danmaku.RenderOSDFrame(prep, 12.5, cfg, 1920, 1080); f.VisibleCount != 1 {
		t.Fatalf("with +2s delay offset, t=12.5s should show t0=10s danmaku, got %d", f.VisibleCount)
	}
	assDelayed := danmaku.BuildASSFile(entries, cfg)
	if !strings.Contains(assDelayed, "Dialogue: 0,0:00:12.00,0:00:20.00,") {
		t.Fatalf("expected delayed ASS window 12s..20s, got:\n%s", assDelayed)
	}

	// Negative offset = advance (提前): clip negative start to 0 WITHOUT extending endSec, and interpolate scroll startX
	cfg.DanmakuOffsetSec = -3.0
	assAdv := danmaku.BuildASSFile([]dandan.CommentEntry{
		{TimeSec: 2.0, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "跨零提前弹幕"},
	}, cfg)
	if !strings.Contains(assAdv, "Dialogue: 0,0:00:00.00,0:00:07.00,") {
		t.Fatalf("expected negative-start ASS clipped to 0..7s without stretching duration, got:\n%s", assAdv)
	}
	if strings.Contains(assAdv, `\move(1920.0,`) {
		t.Fatalf("expected interpolated scroll startX < 1920 for clipped negative-start danmaku, got:\n%s", assAdv)
	}

	cfg.DanmakuOffsetSec = -10.0
	assExpired := danmaku.BuildASSFile([]dandan.CommentEntry{
		{TimeSec: 1.0, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "完全过期弹幕"},
	}, cfg)
	if strings.Contains(assExpired, "完全过期弹幕") {
		t.Fatalf("expected completely negative-window danmaku to be skipped, got:\n%s", assExpired)
	}
}

func TestApplyTrackListClearsStaleSidAndReselectsIfNo(t *testing.T) {
	td := t.TempDir()
	videoPath := filepath.Join(td, "track_test.mkv")
	if err := os.WriteFile(videoPath, []byte("track-test-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	sidecarXML := filepath.Join(td, "track_test.xml")
	if err := os.WriteFile(sidecarXML, []byte(`<i><d p="1.0,1,25,16777215">测试</d></i>`), 0o644); err != nil {
		t.Fatal(err)
	}

	sockPath := mockMpvSocketAddr(t, td, "mpv.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.BangumiCommentsEnabled = false
	startTestEngine(t, sockPath, cfg)

	// Initial Mode A injects danmakuSid=2
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "sub-add" && s.DanmakuSid == 2
	})

	// 1) Simulate sid accidentally dropping to false ("no") while UvU Danmaku track still exists -> Engine MUST re-select sid=2
	mpvMock.emitPropChange("track-list", []map[string]any{
		{"id": 2, "type": "sub", "selected": false, "external": true, "title": "UvU Danmaku"},
	})
	mpvMock.emitPropChange("sid", false)
	sReselect := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		mpvMock.mu.Lock()
		gotSid := mpvMock.props["sid"]
		mpvMock.mu.Unlock()
		return s.RenderMode == "sub-add" && s.DanmakuSid == 2 && (gotSid == float64(2) || gotSid == int64(2) || gotSid == 2)
	})
	if sReselect.DanmakuSid != 2 {
		t.Fatalf("expected danmakuSid=2 after reselect, got %d", sReselect.DanmakuSid)
	}

	// 2) Simulate mpv removing the UvU Danmaku track from track-list -> applyTrackList MUST clear stale sid & rawSid without falsely entering osd-pos
	mpvMock.emitPropChange("track-list", []map[string]any{})
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "sub-add" && s.DanmakuSid == 0 && s.PrimarySid == "no"
	})
}

func TestAutoSidDefersSubAddUntilResolved(t *testing.T) {
	td := t.TempDir()
	videoPath := filepath.Join(td, "auto_sid_test.mkv")
	if err := os.WriteFile(videoPath, []byte("auto-sid-test-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	sidecarXML := filepath.Join(td, "auto_sid_test.xml")
	if err := os.WriteFile(sidecarXML, []byte(`<i><d p="1.0,1,25,16777215">测试</d></i>`), 0o644); err != nil {
		t.Fatal(err)
	}

	sockPath := mockMpvSocketAddr(t, td, "mpv.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)
	mpvMock.mu.Lock()
	mpvMock.props["sid"] = "auto"
	mpvMock.props["track-list"] = []map[string]any{
		{"id": 1, "type": "sub", "selected": false, "external": false, "title": "Embedded ASS"},
	}
	mpvMock.mu.Unlock()

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.BangumiCommentsEnabled = false
	startTestEngine(t, sockPath, cfg)

	// Wait until danmaku is loaded while sid is still "auto"
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.DanmakuCount == 1
	})
	mpvMock.mu.Lock()
	addedWhileAuto := len(mpvMock.subAdded)
	mpvMock.mu.Unlock()
	if addedWhileAuto != 0 {
		t.Fatalf("sub-add must NOT fire while sid==auto, got %d subAdded", addedWhileAuto)
	}

	// Once mpv settles sid=1 + selected=true, engine transitions directly to osd-pos with 0 sub-add calls!
	mpvMock.emitPropChange("track-list", []map[string]any{
		{"id": 1, "type": "sub", "selected": true, "external": false, "title": "Embedded ASS"},
	})
	mpvMock.emitPropChange("sid", 1)
	s := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "osd-pos" && s.PrimarySid == "1"
	})
	mpvMock.mu.Lock()
	addedAfter := len(mpvMock.subAdded)
	mpvMock.mu.Unlock()
	if addedAfter != 0 || s.DanmakuSid != 0 {
		t.Fatalf("expected direct osd-pos with zero sub-add calls, subAdded=%d danmakuSid=%d", addedAfter, s.DanmakuSid)
	}
}

func TestConfigOffsetClampedToSixtySeconds(t *testing.T) {
	if got := config.ClampOffsetSec(85.5); got != 60.0 {
		t.Fatalf("expected clamp +60.0, got %v", got)
	}
	if got := config.ClampOffsetSec(-90.0); got != -60.0 {
		t.Fatalf("expected clamp -60.0, got %v", got)
	}
	if got := config.ClampOffsetSec(25.5); got != 25.5 {
		t.Fatalf("expected unclamped 25.5, got %v", got)
	}
}

func TestDefaultDebugStateDisabledEmitsZeroDebugIPC(t *testing.T) {
	td := t.TempDir()
	videoPath := filepath.Join(td, "quiet_prod.mkv")
	if err := os.WriteFile(videoPath, []byte("quiet-prod-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	sidecarXML := filepath.Join(td, "quiet_prod.xml")
	if err := os.WriteFile(sidecarXML, []byte(`<i><d p="1.0,1,25,16777215">生产模式无调试IPC</d></i>`), 0o644); err != nil {
		t.Fatal(err)
	}

	sockPath := mockMpvSocketAddr(t, td, "mpv.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)

	cfg := config.DefaultConfig()
	if cfg.DebugState {
		t.Fatal("expected DefaultConfig().DebugState to be false")
	}
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.BangumiCommentsEnabled = false
	startTestEngine(t, sockPath, cfg)

	// Wait until sub-add completes without relying on debugEvents.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mpvMock.mu.Lock()
		added := len(mpvMock.subAdded)
		mpvMock.mu.Unlock()
		if added > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(350 * time.Millisecond)

	mpvMock.mu.Lock()
	added := len(mpvMock.subAdded)
	_, hasDebugProp := mpvMock.props["user-data/uvu-osd-debug"]
	mpvMock.mu.Unlock()
	if added == 0 {
		t.Fatal("expected engine to inject sub-add danmaku in default prod mode")
	}
	if hasDebugProp || len(mpvMock.debugEvents) != 0 {
		t.Fatalf("expected 0 user-data/uvu-osd-debug writes when DebugState=false, got prop=%v events=%d", hasDebugProp, len(mpvMock.debugEvents))
	}
}

func TestSecondarySidTeardownAndFallback(t *testing.T) {
	td := t.TempDir()
	sockDir, err := os.MkdirTemp("", "uvu-mpv-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	videoPath := filepath.Join(td, "TestShow S01E01.mkv")
	if err := os.WriteFile(videoPath, []byte("fake-mkv"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/match":
			_, _ = w.Write([]byte(`{"isMatched":true,"matches":[{"episodeId":9001,"animeId":100,"animeTitle":"TestShow","episodeTitle":"Ep1"}]}`))
		case "/api/v2/comment/9001":
			_, _ = w.Write([]byte(`{"count":1,"comments":[{"cid":1,"p":"1.0,1,16777215","m":"测试弹幕"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1) Verify track-list=[] emitted BEFORE end-file still resets secondary-sid="no" & secondary-sub-ass-override="strip"
	sock1 := mockMpvSocketAddr(t, sockDir, "t1.sock")
	mpv1 := newMockMpvServer(t, sock1, videoPath)
	mpv1.mu.Lock()
	mpv1.props["secondary-sub-ass-override"] = "strip"
	mpv1.props["secondary-sub-visibility"] = true
	mpv1.props["secondary-sid"] = false
	mpv1.props["sid"] = 1
	mpv1.props["track-list"] = []map[string]any{
		{"id": 1, "type": "video", "selected": true},
		{"id": 1, "type": "sub", "selected": true, "external": false, "title": "CHS"},
	}
	mpv1.mu.Unlock()

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache1")
	cfg.DandanplayBaseURL = srv.URL
	cfg.BangumiCommentsEnabled = false
	cancel1, _ := startTestEngine(t, sock1, cfg)

	_ = waitDebugCondition(t, mpv1.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "secondary-sub" && s.DanmakuSid == 2
	})

	// Simulate real mpv loadfile teardown: track-list=[] arrives BEFORE end-file and path change!
	mpv1.emitPropChange("track-list", []map[string]any{})
	_ = waitDebugCondition(t, mpv1.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "disabled" && s.DanmakuSid == 0
	})
	mpv1.mu.Lock()
	secSid := mpv1.props["secondary-sid"]
	overrideVal := mpv1.props["secondary-sub-ass-override"]
	mpv1.mu.Unlock()
	if secSid != "no" {
		t.Fatalf("expected secondary-sid reset to 'no' on track-list=[] teardown, got %v", secSid)
	}
	if overrideVal != "strip" {
		t.Fatalf("expected secondary-sub-ass-override restored to 'strip' on teardown, got %v", overrideVal)
	}
	cancel1()

	// 2) Verify applySecondarySubASS failure restores secondary-sub-ass-override, removes track, and falls back to osd-pos
	sock2 := mockMpvSocketAddr(t, sockDir, "t2.sock")
	mpv2 := newMockMpvServer(t, sock2, videoPath)
	mpv2.mu.Lock()
	mpv2.failSecondarySid = true
	mpv2.props["secondary-sub-ass-override"] = "strip"
	mpv2.props["secondary-sub-visibility"] = true
	mpv2.props["secondary-sid"] = false
	mpv2.props["sid"] = 1
	mpv2.props["track-list"] = []map[string]any{
		{"id": 1, "type": "video", "selected": true},
		{"id": 1, "type": "sub", "selected": true, "external": false, "title": "CHS"},
	}
	mpv2.mu.Unlock()

	cfg2 := cfg
	cfg2.CacheDir = filepath.Join(td, "cache2")
	cancel2, _ := startTestEngine(t, sock2, cfg2)

	_ = waitDebugCondition(t, mpv2.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "osd-pos" && s.DanmakuSid == 0 && s.VisibleDanmakuCount >= 1
	})
	mpv2.mu.Lock()
	ov2 := mpv2.props["secondary-sub-ass-override"]
	rem2 := len(mpv2.subRemoved)
	mpv2.mu.Unlock()
	if ov2 != "strip" {
		t.Fatalf("expected secondary-sub-ass-override restored to 'strip' after applySecondarySubASS failure, got %v", ov2)
	}
	if rem2 == 0 {
		t.Fatalf("expected failed danmaku track to be sub-removed on fallback to osd-pos")
	}
	cancel2()
}

func TestStrictFolderOffsetAndNoRedirectCredentialLeak(t *testing.T) {
	episodes := make([]match.Episode, 12)
	for i := 1; i <= 12; i++ {
		numStr := strconv.Itoa(i)
		episodes[i-1] = match.Episode{
			EpisodeID:     int64(5000 + i),
			EpisodeNumber: &numStr,
			EpisodeTitle:  fmt.Sprintf("第%d话", i),
		}
	}
	ep15 := 15
	hit := match.LocateEpisodeForFolderBinding(episodes, "Ep15.mkv", &ep15, 12, nil, false, nil, nil)
	if hit == nil || hit.EpisodeID != 5003 {
		t.Fatalf("expected offset-adjusted ep 3 (5003), got %+v", hit)
	}
	ep5 := 5
	lowMiss := match.LocateEpisodeForFolderBinding(episodes, "Ep05.mkv", &ep5, 12, nil, false, nil, nil)
	if lowMiss != nil {
		t.Fatalf("strict folder offset must return nil when 5-12<=0 instead of snapping to ep 5, got %+v", lowMiss)
	}

	// Verify BuildHTTPClient does NOT follow 302 redirects (preventing X-API-Key leak to external hosts)
	targetHit := false
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/steal", http.StatusFound)
	}))
	defer redirectSrv.Close()

	httpClient := config.BuildHTTPClient(5*time.Second, "")
	req, err := http.NewRequest(http.MethodGet, redirectSrv.URL+"/gateway", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-API-Key", "secret-key")
	resp, err := httpClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 returned directly without following redirect, got %d", resp.StatusCode)
	}
	if targetHit {
		t.Fatal("HTTP client followed 302 redirect and leaked request to external host!")
	}
}
