package main_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/danmaku"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
)

func TestPhase1URLCredentialSanitization(t *testing.T) {
	gotSMB := app.SanitizeURLForStorage("smb://demo-user:p@ss%23word@nas.example.local/%E5%8A%A8%E7%94%BB/%E9%9B%B6%E4%B9%8B%E4%BD%BF%E9%AD%94/Ep01.mkv")
	if strings.Contains(gotSMB, "demo-user") || strings.Contains(gotSMB, "ss") {
		t.Fatalf("SMB credentials leaked in SanitizeURLForStorage: %q", gotSMB)
	}
	if !strings.HasPrefix(gotSMB, "smb://nas.example.local/") || !strings.Contains(gotSMB, "零之使魔/Ep01.mkv") {
		t.Fatalf("unexpected sanitized SMB URL: %q", gotSMB)
	}

	gotHTTP := app.SanitizeURLForStorage("https://emby.local:8096/Videos/12345/stream.mkv?api_key=SECRET_TOKEN#t=10")
	if strings.Contains(gotHTTP, "SECRET_TOKEN") || strings.Contains(gotHTTP, "?") || strings.Contains(gotHTTP, "#") {
		t.Fatalf("query/fragment leaked in SanitizeURLForStorage: %q", gotHTTP)
	}
	if gotHTTP != "https://emby.local:8096/Videos/12345/stream.mkv" {
		t.Fatalf("unexpected sanitized HTTP URL: %q", gotHTTP)
	}

	localPath := "/home/user/anime/Frieren S01E05.mkv"
	if got := app.SanitizeURLForStorage(localPath); got != localPath {
		t.Fatalf("local path should remain untouched, got %q", got)
	}
}

func TestPhase1Gateway401And403FailoverToOfficial(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprintf("HTTP_%d", status), func(t *testing.T) {
			now := time.Unix(1700000000, 0)
			bangumi.ResetSharedGatewayGateForTest(func() time.Time { return now })
			defer bangumi.ResetSharedGatewayGateForTest(nil)

			var gwHits atomic.Int32
			var officialHits atomic.Int32
			var leakedKey atomic.Value

			gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gwHits.Add(1)
				http.Error(w, "key revoked", status)
			}))
			defer gwSrv.Close()

			officialSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				officialHits.Add(1)
				leakedKey.Store(r.Header.Get("X-API-Key"))
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasPrefix(r.URL.Path, "/v0/subjects/"):
					_, _ = w.Write([]byte(`{"id":400602,"type":2,"name":"Frieren","name_cn":"葬送的芙莉莲"}`))
				case strings.HasPrefix(r.URL.Path, "/v0/episodes"):
					_, _ = w.Write([]byte(`{"data":[{"id":1670640,"subject_id":400602,"type":0,"ep":1,"sort":1,"name":"Ep1"}],"total":1}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer officialSrv.Close()

			cfg := config.DefaultConfig()
			cfg.BangumiSourcePreset = "GATEWAY"
			cfg.DanmakuAllowInsecureHTTP = true

			cat := bangumi.NewHTTPCatalog(cfg)
			cat.SetGatewayBaseURLForTest(gwSrv.URL, "revoked-key")
			cat.SetOfficialFallbackURLForTest(officialSrv.URL)

			subj, err := cat.GetSubject(context.Background(), 400602)
			if err != nil || subj == nil || subj.SubjectID != 400602 {
				t.Fatalf("expected OFFICIAL failover on gateway HTTP %d, subj=%+v err=%v", status, subj, err)
			}
			if !bangumi.SharedGatewayGate().IsGatewayCircuitOpen() {
				t.Fatalf("expected gateway circuit to open after HTTP %d", status)
			}

			// Subsequent comment client call must bypass dead gateway directly to OFFICIAL
			cc := bangumi.NewHTTPCommentClient(cfg)
			cc.SetGatewayBaseURLForTest(gwSrv.URL, "revoked-key")
			cc.SetFallbackURLsForTest(officialSrv.URL, officialSrv.URL+"/p1")
			eps, err := cc.ResolveEpisodes(context.Background(), 400602)
			if err != nil || len(eps) != 1 || eps[0].ID != 1670640 {
				t.Fatalf("expected comment client OFFICIAL bypass after 401/403, eps=%+v err=%v", eps, err)
			}
			if gwHits.Load() != 1 {
				t.Fatalf("expected exactly 1 gateway hit before circuit opened, got %d", gwHits.Load())
			}
			if officialHits.Load() != 2 {
				t.Fatalf("expected 2 official fallback hits, got %d", officialHits.Load())
			}
			if k, _ := leakedKey.Load().(string); k != "" {
				t.Fatalf("OFFICIAL fallback must never receive X-API-Key, got %q", k)
			}
		})
	}
}

func TestPhase1DynamicAspectFontAreaAndRegexSourceFiltering(t *testing.T) {
	rx43, ry43 := danmaku.PlayResForAspect(4.0 / 3.0)
	if rx43 != 1440 || ry43 != 1080 {
		t.Fatalf("expected 4:3 -> 1440x1080, got %dx%d", rx43, ry43)
	}
	rxWide, ryWide := danmaku.PlayResForAspect(2.39)
	if rxWide != 2581 || ryWide != 1080 {
		t.Fatalf("expected 2.39:1 -> 2581x1080, got %dx%d", rxWide, ryWide)
	}

	cfg := config.DefaultConfig()
	cfg.DanmakuFontName = "PingFang SC"
	cfg.DanmakuAreaRatio = 0.45
	cfg.DanmakuBlockedKeywords = []string{"re:^第一+$", "广告"}
	cfg.DanmakuBlockedSources = []string{"QQ"}

	entries := []dandan.CommentEntry{
		{TimeSec: 1.0, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "第一", Source: "BiliBili"},
		{TimeSec: 1.2, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "QQ弹幕测试", Source: "QQ"},
		{TimeSec: 1.4, Mode: dandan.ModeBottom, Color: 0xFFFFFF, Text: "保留这条弹幕", Source: "BiliBili"},
	}

	ass43 := danmaku.BuildASSFileWithCanvas(entries, cfg, rx43, ry43)
	if !strings.Contains(ass43, "PlayResX: 1440\nPlayResY: 1080\n") {
		t.Fatalf("expected 1440x1080 PlayRes in ASS:\n%s", ass43)
	}
	if !strings.Contains(ass43, "Style: UvUDanmaku,PingFang SC,") {
		t.Fatalf("expected configured font PingFang SC in ASS:\n%s", ass43)
	}
	if strings.Contains(ass43, "第一") || strings.Contains(ass43, "QQ弹幕测试") {
		t.Fatalf("expected regex & source-blocked entries filtered out:\n%s", ass43)
	}
	if !strings.Contains(ass43, "保留这条弹幕") || !strings.Contains(ass43, `\pos(720.0,`) {
		t.Fatalf("expected bottom danmaku centered on 1440px canvas (x=720.0):\n%s", ass43)
	}
	// Verify bottom danmaku stays within 45% area ratio (Y <= 486)
	prep := danmaku.PrepareLayout(entries, cfg, rx43, ry43)
	if len(prep) != 1 || prep[0].Y > 1080*0.45 {
		t.Fatalf("expected bottom danmaku within 45%% area ratio, got %+v", prep)
	}
}

func TestPhase1DanmakuDiskCacheSourceParsingAndChConvert(t *testing.T) {
	var hits atomic.Int32
	var seenQuery atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		seenQuery.Store(r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"count":2,"comments":[{"cid":1,"p":"1.0,1,16777215,[BiliBili]12345","m":"B站弹幕"},{"cid":2,"p":"2.0,5,16711680,[Gamer]abc","m":"巴哈弹幕"}]}`))
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.DandanplayBaseURL = srv.URL
	cfg.DandanplayUseProxy = false
	cfg.DanmakuAllowInsecureHTTP = true
	cfg.DanmakuChConvert = 2
	cfg.DanmakuDiskCacheEnabled = true
	cfg.CacheDir = t.TempDir()

	cli := dandan.NewClient(cfg)
	first, err := cli.Comments(context.Background(), 778899, true)
	if err != nil || len(first) != 2 {
		t.Fatalf("first fetch failed: len=%d err=%v", len(first), err)
	}
	if q, _ := seenQuery.Load().(string); !strings.Contains(q, "chConvert=0") {
		t.Fatalf("expected canonical chConvert=0 query param for shared edge cache, got %q", q)
	}
	if first[0].Source != "BiliBili" || first[1].Source != "Gamer" {
		t.Fatalf("expected parsed sources BiliBili/Gamer, got %q / %q", first[0].Source, first[1].Source)
	}

	// Second call (even from a brand new Client with a different DanmakuChConvert mode) MUST hit the same ep_*_ch0 disk cache with zero HTTP!
	cfg.DanmakuChConvert = 1
	cli2 := dandan.NewClient(cfg)
	second, err := cli2.Comments(context.Background(), 778899, true)
	if err != nil || len(second) != 2 {
		t.Fatalf("disk cache fetch failed: len=%d err=%v", len(second), err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected disk cache hit across chConvert modes (HTTP hits=1), got %d", hits.Load())
	}
}

func TestPhase1SubAssOverrideProtectionAndOpaqueStreamMediaTitle(t *testing.T) {
	sockDir, err := os.MkdirTemp("", "uvu-p1-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	// Stream URL with opaque filename + sensitive token, real title in media-title!
	streamURL := "https://emby.local:8096/Videos/998877/stream.mkv?api_key=TOPSECRET"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/search/anime":
			_, _ = w.Write([]byte(`{"animes":[{"animeId":100,"animeTitle":"葬送的芙莉莲","type":"tvseries"}]}`))
		case r.URL.Path == "/api/v2/bangumi/100":
			_, _ = w.Write([]byte(`{"bangumi":{"animeId":100,"animeTitle":"葬送的芙莉莲","episodes":[{"episodeId":9005,"episodeNumber":"5","episodeTitle":"第5话"}]}}`))
		case r.URL.Path == "/api/v2/comment/9005":
			_, _ = w.Write([]byte(`{"count":2,"comments":[{"cid":1,"p":"1.0,1,16777215,[BiliBili]u1","m":"弹幕1"},{"cid":2,"p":"2.0,1,16777215,[BiliBili]u2","m":"弹幕2"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sockPath := mockMpvSocketAddr(t, sockDir, "m.sock")
	mpvMock := newMockMpvServer(t, sockPath, streamURL)
	mpvMock.mu.Lock()
	mpvMock.props["media-title"] = "葬送的芙莉莲 S01E05"
	mpvMock.props["sub-ass-override"] = "force"
	mpvMock.props["video-params/aspect"] = 4.0 / 3.0
	mpvMock.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = t.TempDir()
	cfg.DandanplayBaseURL = srv.URL
	cfg.BangumiCommentsEnabled = false

	eng := app.NewEngine(cfg, client)
	go func() { _ = eng.Run(ctx) }()

	snap := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "sub-add" && s.DanmakuCount == 2
	})
	if strings.Contains(snap.Path, "TOPSECRET") {
		t.Fatalf("DebugSnapshot.Path leaked stream token: %q", snap.Path)
	}
	mpvMock.mu.Lock()
	overrideWhileActive := mpvMock.props["sub-ass-override"]
	addedFiles := append([]string(nil), mpvMock.subAdded...)
	mpvMock.mu.Unlock()
	if overrideWhileActive != "no" {
		t.Fatalf("expected sub-ass-override='no' while Mode A active, got %v", overrideWhileActive)
	}
	if len(addedFiles) == 0 {
		t.Fatal("expected temp ASS file attached in Mode A")
	}
	rawAss, err := os.ReadFile(addedFiles[len(addedFiles)-1])
	if err != nil || !strings.Contains(string(rawAss), "PlayResX: 1440") {
		t.Fatalf("expected 4:3 aspect PlayResX=1440 in generated ASS, err=%v", err)
	}

	// Rapid offset_plus taps (3x) must debounce into ONE rebuild!
	beforeCount := len(addedFiles)
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":1,"cmd":"offset_plus"}`)
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":2,"cmd":"offset_plus"}`)
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":3,"cmd":"offset_plus"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.OffsetSec >= 1.49 && s.OffsetSec <= 1.51
	})
	time.Sleep(350 * time.Millisecond)
	mpvMock.mu.Lock()
	afterCount := len(mpvMock.subAdded)
	mpvMock.mu.Unlock()
	if afterCount-beforeCount != 1 {
		t.Fatalf("expected 3 rapid offset taps to debounce into 1 ASS rebuild, got %d rebuilds", afterCount-beforeCount)
	}

	// Disabling danmaku MUST restore user's original sub-ass-override="force"
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":4,"cmd":"toggle_danmaku"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "disabled"
	})
	mpvMock.mu.Lock()
	restored := mpvMock.props["sub-ass-override"]
	mpvMock.mu.Unlock()
	if restored != "force" {
		t.Fatalf("expected sub-ass-override restored to 'force' after disabling danmaku, got %v", restored)
	}
}

func TestPhase1CommentsSortFullThreadDetailPaginationAutoPauseAndRichBBCode(t *testing.T) {
	// 1) Rich BBCode ASS rendering + responsive HUD canvas
	rt := bangumi.ParseBBCode("[b]粗体[/b] [i]斜体[/i] [color=#ff0000]红色[/color] [mask]隐藏剧透[/mask]", "https://lain.bgm.tv")
	assMasked := rt.RenderASSText(false, "F4F0EA")
	if !strings.Contains(assMasked, `{\b1}粗体{\b0}`) || !strings.Contains(assMasked, `{\i1}斜体{\i0}`) ||
		!strings.Contains(assMasked, `\1c&H0000FF&`) || !strings.Contains(assMasked, "剧透已隐藏") {
		t.Fatalf("unexpected BBCode ASS output: %s", assMasked)
	}
	resX43, resY43 := osd.HUDCanvasForOSD(1024, 768)
	if resX43 != 1440 || resY43 != 1080 {
		t.Fatalf("expected 4:3 HUD canvas 1440x1080, got %dx%d", resX43, resY43)
	}

	// 2) Full engine test: sort, full thread reader (>4 replies), review pagination (20 -> 25), auto-pause, M->Bangumi
	sockDir, err := os.MkdirTemp("", "uvu-p1c-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	videoPath := filepath.Join(t.TempDir(), "TestAnime S01E01.mkv")
	if err := os.WriteFile(videoPath, []byte("test-data"), 0o644); err != nil {
		t.Fatal(err)
	}

	var repliesJSON []string
	for i := 1; i <= 6; i++ {
		repliesJSON = append(repliesJSON, fmt.Sprintf(`{"id":%d,"mainID":901,"createdAt":%d,"content":"第%d条完整回复内容","user":{"id":%d,"nickname":"Replier%d"}}`, 50+i, 1700000000+i*10, i, 50+i, i))
	}

	var page2Requested atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/match":
			_, _ = w.Write([]byte(`{"isMatched":true,"matches":[{"episodeId":9001,"animeId":100,"animeTitle":"葬送的芙莉莲","episodeTitle":"第1话"}]}`))
		case r.URL.Path == "/api/v2/comment/9001":
			_, _ = w.Write([]byte(`{"count":1,"comments":[{"cid":1,"p":"1.0,1,16777215","m":"ok"}]}`))
		case r.URL.Path == "/api/v2/bangumi/100":
			_, _ = w.Write([]byte(`{"bangumi":{"animeId":100,"animeTitle":"葬送的芙莉莲","bangumiUrl":"https://bgm.tv/subject/400602","episodes":[{"episodeId":9001,"episodeNumber":"1","episodeTitle":"第1话"}]}}`))
		case r.URL.Path == "/v0/subjects/400602":
			_, _ = w.Write([]byte(`{"id":400602,"type":2,"name":"Sousou no Frieren","name_cn":"葬送的芙莉莲","total_episodes":28}`))
		case r.URL.Path == "/v0/episodes":
			_, _ = w.Write([]byte(`{"data":[{"id":901,"subject_id":400602,"type":0,"ep":1,"sort":1,"name":"Ep1","name_cn":"冒险的终点"}],"total":1}`))
		case r.URL.Path == "/p1/episodes/901/comments":
			_, _ = w.Write([]byte(`[` +
				`{"id":1,"mainID":901,"createdAt":1700000100,"content":"最早楼","user":{"id":1,"nickname":"FirstUser"},"replies":[` + strings.Join(repliesJSON, ",") + `],"reactions":[]},` +
				`{"id":2,"mainID":901,"createdAt":1700000200,"content":"高赞热评","user":{"id":2,"nickname":"HotUser"},"replies":[],"reactions":[{"users":[1,2,3,4,5]}]},` +
				`{"id":3,"mainID":901,"createdAt":1700000900,"content":"最新评论","user":{"id":3,"nickname":"NewestUser"},"replies":[],"reactions":[]}` +
				`]`))
		case r.URL.Path == "/p1/subjects/400602/reviews":
			off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			var items []string
			if off == 0 {
				for i := 1; i <= 20; i++ {
					items = append(items, fmt.Sprintf(`{"id":%d,"user":{"id":%d,"nickname":"U%d"},"entry":{"id":%d,"uid":%d,"title":"长评_%02d","summary":"摘要","replies":1,"updatedAt":1700000000}}`, i, i, i, 1000+i, i, i))
				}
			} else {
				page2Requested.Store(true)
				for i := 21; i <= 25; i++ {
					items = append(items, fmt.Sprintf(`{"id":%d,"user":{"id":%d,"nickname":"U%d"},"entry":{"id":%d,"uid":%d,"title":"长评_%02d","summary":"摘要","replies":1,"updatedAt":1700000000}}`, i, i, i, 1000+i, i, i))
				}
			}
			_, _ = w.Write([]byte(`{"data":[` + strings.Join(items, ",") + `],"total":25}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sockPath := mockMpvSocketAddr(t, sockDir, "c.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = t.TempDir()
	cfg.CommentsAutoPause = true
	cfg.DandanplayBaseURL = srv.URL
	cfg.BangumiOfficialBaseURL = srv.URL
	cfg.BangumiNextBaseURL = srv.URL + "/p1"

	eng := app.NewEngine(cfg, client)
	go func() { _ = eng.Run(ctx) }()

	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.DanmakuCount == 1
	})

	// Open Comments HUD -> auto-pauses playback & loads 3 threads
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":1,"cmd":"toggle_comments"}`)
	sOpen := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDMode == "comments" && s.HUDTotalItems == 3
	})
	mpvMock.mu.Lock()
	pausedVal := mpvMock.props["pause"]
	mpvMock.mu.Unlock()
	if pausedVal != true {
		t.Fatalf("expected CommentsAutoPause to set pause=true, got %v", pausedVal)
	}
	if sOpen.HUDSortMode != "default" {
		t.Fatalf("expected default sort mode, got %q", sOpen.HUDSortMode)
	}

	// Press Enter on thread #0 (FirstUser with 6 replies) -> opens full scrollable thread detail showing reply #6!
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":2,"cmd":"enter"}`)
	sDetail := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDThreadDetail && strings.Contains(strings.Join(s.HUDVisibleLines, "\n"), "第6条完整回复内容")
	})
	if !sDetail.HUDThreadDetail {
		t.Fatal("expected full thread detail view")
	}
	// Back to list
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":3,"cmd":"bs"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return !s.HUDThreadDetail
	})

	// Press S -> Hot sort (HotUser becomes first!)
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":4,"cmd":"sort"}`)
	sHot := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDSortMode == "hot"
	})
	if len(sHot.HUDVisibleLines) < 2 || !strings.Contains(sHot.HUDVisibleLines[1], "HotUser") {
		t.Fatalf("expected HotUser first under hot sort, got %v", sHot.HUDVisibleLines)
	}

	// Press S again -> Latest sort (NewestUser becomes first!)
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":5,"cmd":"sort"}`)
	sLatest := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDSortMode == "latest"
	})
	if len(sLatest.HUDVisibleLines) < 2 || !strings.Contains(sLatest.HUDVisibleLines[1], "NewestUser") {
		t.Fatalf("expected NewestUser first under latest sort, got %v", sLatest.HUDVisibleLines)
	}

	// Switch to reviews tab -> loads 20 of 25, then pgdwn to bottom triggers pagination to 25!
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":6,"cmd":"right"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDTab == "reviews" && s.HUDTotalItems == 20
	})
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":7,"cmd":"pgdwn"}`)
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":8,"cmd":"pgdwn"}`)
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":9,"cmd":"pgdwn"}`)
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":10,"cmd":"pgdwn"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDTab == "reviews" && s.HUDTotalItems == 25
	})
	if !page2Requested.Load() {
		t.Fatal("expected reviews page 2 to be requested")
	}

	// Close Comments HUD -> resumes playback because plugin paused it
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":11,"cmd":"esc"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDMode == "none"
	})
	mpvMock.mu.Lock()
	resumedVal := mpvMock.props["pause"]
	mpvMock.mu.Unlock()
	if resumedVal != false {
		t.Fatalf("expected closing Comments HUD to resume pause=false, got %v", resumedVal)
	}
}

func TestPhase1ResolveEpisodesFallsBackToNextP1CamelCase(t *testing.T) {
	bangumi.ResetSharedGatewayGateForTest(nil)
	defer bangumi.ResetSharedGatewayGateForTest(nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v0/episodes"):
			http.Error(w, "v0 episodes down", http.StatusGatewayTimeout)
		case r.URL.Path == "/p1/subjects/3166/episodes":
			_, _ = w.Write([]byte(`{"data":[{"id":22670,"subjectID":3166,"type":0,"sort":13,"name":"Ep13","nameCN":"第13话","comment":12},{"id":22671,"subjectID":3166,"type":0,"sort":14,"name":"Ep14","nameCN":"倒计时","comment":26}],"total":2}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.BangumiSourcePreset = "GATEWAY"
	cfg.DanmakuAllowInsecureHTTP = true
	cc := bangumi.NewHTTPCommentClient(cfg)
	cc.SetGatewayBaseURLForTest(srv.URL, "k")
	cc.SetFallbackURLsForTest(srv.URL, srv.URL+"/p1")

	eps, err := cc.ResolveEpisodes(context.Background(), 3166)
	if err != nil || len(eps) != 2 {
		t.Fatalf("expected /p1/subjects/3166/episodes fallback to succeed, len=%d err=%v", len(eps), err)
	}
	if eps[1].ID != 22671 || eps[1].NameCN != "倒计时" || eps[1].Sort != 14 || eps[1].Ep == nil || *eps[1].Ep != 2 {
		t.Fatalf("unexpected camelCase episode mapping: %+v", eps[1])
	}
}
