package main_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/danmaku"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/rpc"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
)

func TestZhConvCoverageAndLosslessRoundTrip(t *testing.T) {
	tradSample := "體國臺電視畫語說這個來點開關時間們會對還從進過後樣發經動漫彈幕評論番劇集話無與為麼裡麵髮鬱龜龍齊齒樂廣應當實際現場觀眾感覺謝請問題難總結果變化轉換簡繁體書寫讀聽見記憶愛戀夢聲響優秀質量設置選擇確認取消錯誤網絡連接資源檔案視頻音頻字幕軌道顏色透明度速度密度偏移屏蔽"
	simpWant := "体国台电视画语说这个来点开关时间们会对还从进过后样发经动漫弹幕评论番剧集话无与为么里面发郁龟龙齐齿乐广应当实际现场观众感觉谢请问题难总结果变化转换简繁体书写读听见记忆爱恋梦声响优秀质量设置选择确认取消错误网络连接资源档案视频音频字幕轨道颜色透明度速度密度偏移屏蔽"
	if got := danmaku.ConvertChinese(tradSample, danmaku.ChConvertSimplified); got != simpWant {
		t.Fatalf("T2S mismatch:\nwant: %s\ngot:  %s", simpWant, got)
	}
	if got := danmaku.ConvertChinese(tradSample, danmaku.ChConvertOriginal); got != tradSample {
		t.Fatalf("ChConvertOriginal must preserve text verbatim, got %s", got)
	}

	// Context-sensitive S2T phrase disambiguation
	phraseCases := []struct {
		simp string
		trad string
	}{
		{"她的头发很长，发现里面有拉面", "她的頭髮很長，發現裡面有拉麵"},
		{"皇后后来决定复活并解决复杂问题", "皇后後來決定復活並解決複雜問題"},
		{"只有一只小猫在干净的舞台上干嘛", "只有一隻小貓在乾淨的舞臺上幹嘛"},
		{"游戏画面太美了，弹幕护体，完结撒花", "遊戲畫面太美了，彈幕護體，完結撒花"},
	}
	for _, tc := range phraseCases {
		gotTrad := danmaku.ConvertChinese(tc.simp, danmaku.ChConvertTraditional)
		if gotTrad != tc.trad {
			t.Fatalf("S2T(%q): want %q, got %q", tc.simp, tc.trad, gotTrad)
		}
		gotBack := danmaku.ConvertChinese(gotTrad, danmaku.ChConvertSimplified)
		if gotBack != tc.simp {
			t.Fatalf("T2S round-trip(%q): want %q, got %q", gotTrad, tc.simp, gotBack)
		}
	}

	// PreprocessEntries must convert before dedup AND never mutate caller's slice
	raw := []dandan.CommentEntry{
		{TimeSec: 1.0, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "畫面太美了"},
		{TimeSec: 2.0, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "画面太美了"},
	}
	orig0 := raw[0].Text
	orig1 := raw[1].Text
	opts := danmaku.PreprocessOptions{MergeDuplicates: true, ChConvert: danmaku.ChConvertSimplified}
	out := danmaku.PreprocessEntries(raw, opts)
	if len(out) != 1 || out[0].Text != "画面太美了 ×2" {
		t.Fatalf("expected T+S dedup merge under ChConvert=1, got %+v", out)
	}
	if raw[0].Text != orig0 || raw[1].Text != orig1 {
		t.Fatalf("PreprocessEntries mutated caller's input slice: %+v", raw)
	}
}

func TestLiveTuneChConvertLosslessSwitchAndLocalTraditionalBiliXML(t *testing.T) {
	td := t.TempDir()
	videoPath := filepath.Join(td, "Frieren S01E01.mkv")
	if err := os.WriteFile(videoPath, []byte("dummy-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Sidecar Bili XML with Traditional text, mixed Simplified text, numeric entities, and mode 7/8/9 junk
	xmlPath := filepath.Join(td, "Frieren S01E01.xml")
	xmlBody := `<i>` +
		`<d p="1.0,1,25,16777215">這部動漫的畫面太美了 &#x27;OK&#x27;</d>` +
		`<d p="2.0,1,25,16777215">游戏画面太美了</d>` +
		`<d p="3.0,7,25,16777215">[0.1,0.2,"advanced json"]</d>` +
		`<d p="4.0,8,25,16777215">Script.run()</d>` +
		`<d p="5.0,9,25,16777215">BAS_CODE</d>` +
		`</i>`
	if err := os.WriteFile(xmlPath, []byte(xmlBody), 0o644); err != nil {
		t.Fatal(err)
	}

	parsed := dandan.ParseBiliXML(xmlBody)
	if len(parsed) != 2 {
		t.Fatalf("expected mode 7/8/9 dropped leaving 2 entries, got %d: %+v", len(parsed), parsed)
	}
	if parsed[0].Source != "BiliBili" || parsed[0].Text != "這部動漫的畫面太美了 'OK'" {
		t.Fatalf("expected BiliBili source and unescaped numeric entity, got %+v", parsed[0])
	}

	sockDir, err := os.MkdirTemp("", "uvu-zh-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := mockMpvSocketAddr(t, sockDir, "m.sock")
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
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.LocalBiliXmlSidecar = true
	cfg.BangumiCommentsEnabled = false
	cfg.DanmakuChConvert = 1

	eng := app.NewEngine(cfg, client)
	go func() { _ = eng.Run(ctx) }()

	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "sub-add" && s.DanmakuCount == 2
	})

	readLatestASS := func() string {
		mpvMock.mu.Lock()
		files := append([]string(nil), mpvMock.subAdded...)
		mpvMock.mu.Unlock()
		if len(files) == 0 {
			t.Fatal("expected generated ASS file")
		}
		b, rerr := os.ReadFile(files[len(files)-1])
		if rerr != nil {
			t.Fatalf("failed to read ASS %s: %v", files[len(files)-1], rerr)
		}
		return string(b)
	}

	// 1) Initial chConvert=1 -> Traditional sidecar converted to Simplified!
	ass1 := readLatestASS()
	if !strings.Contains(ass1, "这部动漫的画面太美了 'OK'") {
		t.Fatalf("expected simplified sidecar text under chConvert=1:\n%s", ass1)
	}

	// 2) Live Tune chConvert=2 -> Immediate conversion to Traditional!
	c2 := 2
	if _, err := eng.ApplyLiveDanmakuTune(ctx, app.DanmakuTunePatch{DanmakuChConvert: &c2}); err != nil {
		t.Fatalf("live tune chConvert=2 failed: %v", err)
	}
	ass2 := readLatestASS()
	if !strings.Contains(ass2, "這部動漫的畫面太美了 'OK'") || !strings.Contains(ass2, "遊戲畫面太美了") {
		t.Fatalf("expected traditional text after Live Tune chConvert=2:\n%s", ass2)
	}

	// 3) Live Tune chConvert=0 -> Lossless restore of original mixed Traditional + Simplified entries!
	c0 := 0
	if _, err := eng.ApplyLiveDanmakuTune(ctx, app.DanmakuTunePatch{DanmakuChConvert: &c0}); err != nil {
		t.Fatalf("live tune chConvert=0 failed: %v", err)
	}
	ass0 := readLatestASS()
	if !strings.Contains(ass0, "這部動漫的畫面太美了 'OK'") || !strings.Contains(ass0, "游戏画面太美了") {
		t.Fatalf("expected lossless original entries after Live Tune chConvert=0:\n%s", ass0)
	}

	// 4) Live Tune back to chConvert=1 -> Simplified again!
	c1 := 1
	if _, err := eng.ApplyLiveDanmakuTune(ctx, app.DanmakuTunePatch{DanmakuChConvert: &c1}); err != nil {
		t.Fatalf("live tune chConvert=1 failed: %v", err)
	}
	ass1Again := readLatestASS()
	if !strings.Contains(ass1Again, "这部动漫的画面太美了 'OK'") || !strings.Contains(ass1Again, "游戏画面太美了") {
		t.Fatalf("expected simplified text after Live Tune chConvert=1:\n%s", ass1Again)
	}
}

func TestReloadConfigFromFileUpdatesDandanClientAfterLiveTuneAndRaceFree(t *testing.T) {
	var lastChQuery atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v2/comment/"):
			lastChQuery.Store(r.URL.Query().Get("chConvert"))
			_, _ = w.Write([]byte(`{"count":1,"comments":[{"cid":1,"p":"1.0,1,16777215,[BiliBili]u1","m":"測試彈幕"}]}`))
		case r.URL.Path == "/api/v2/search/anime":
			_, _ = w.Write([]byte(`{"animes":[{"animeId":10,"animeTitle":"测试番","type":"tvseries"}]}`))
		case r.URL.Path == "/api/v2/bangumi/10":
			_, _ = w.Write([]byte(`{"bangumi":{"animeId":10,"animeTitle":"测试番","episodes":[{"episodeId":1001,"episodeNumber":"1","episodeTitle":"第1话"}]}}`))
		case r.URL.Path == "/v0/search/subjects":
			_, _ = w.Write([]byte(`{"data":[{"id":555,"type":2,"name":"Test","name_cn":"测试番"}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	td := t.TempDir()
	sockDir, err := os.MkdirTemp("", "uvu-race-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := mockMpvSocketAddr(t, sockDir, "m.sock")
	mpvMock := newMockMpvServer(t, sockPath, "")
	_ = mpvMock

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	cfgPath := filepath.Join(td, "uvu_plugin.json")
	cfg := config.DefaultConfig()
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.DandanplayUseProxy = false
	cfg.DandanplayBaseURL = srv.URL
	cfg.DanmakuAllowInsecureHTTP = true
	cfg.BangumiSourcePreset = "OFFICIAL"
	cfg.BangumiOfficialBaseURL = srv.URL
	cfg.BangumiNextBaseURL = srv.URL
	cfg.DanmakuChConvert = 1
	cfg.DanmakuDiskCacheEnabled = false

	eng := app.NewEngine(cfg, client)
	go func() { _ = eng.Run(ctx) }()

	// Simulate 2nd-order masking trap: Live Tune changes e.cfg.DanmakuChConvert to 2 BEFORE Save+Reload!
	c2 := 2
	if _, err := eng.ApplyLiveDanmakuTune(ctx, app.DanmakuTunePatch{DanmakuChConvert: &c2}); err != nil {
		t.Fatal(err)
	}
	cfg.DanmakuChConvert = 2
	rawCfg, _ := json.Marshal(cfg)
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ReloadConfigFromFile(ctx, cfgPath); err != nil {
		t.Fatal(err)
	}
	// Trigger a Dandanplay Comments fetch via SelectMatch:
	// upstream MUST always receive chConvert=0 (3x cfdanban edge cache sharing), while ReloadConfigFromFile
	// persists DanmakuChConvert=2 for local zhconv conversion.
	snapAfterReload, err := eng.SelectMatch(ctx, app.MatchSelectRequest{
		Target:       "danmaku",
		AnimeID:      10,
		AnimeTitle:   "测试番",
		EpisodeID:    1001,
		EpisodeNum:   "1",
		EpisodeTitle: "第1话",
	})
	if err != nil {
		t.Fatalf("SelectMatch failed: %v", err)
	}
	if got, _ := lastChQuery.Load().(string); got != "0" {
		t.Fatalf("expected upstream Dandanplay comment fetch to always send chConvert=0, got %q", got)
	}
	if snapAfterReload.Config.DanmakuChConvert != 2 {
		t.Fatalf("expected ReloadConfigFromFile to preserve DanmakuChConvert=2, got %d", snapAfterReload.Config.DanmakuChConvert)
	}

	// Concurrent -race stress: ReloadConfigFromFile vs SearchMatch / SnapshotLiveState / ApplyLiveDanmakuTune
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 15; j++ {
				if id%2 == 0 {
					_, _ = eng.ReloadConfigFromFile(ctx, cfgPath)
				} else {
					_, _ = eng.SearchMatch(ctx, "bangumi", "测试番")
					_, _ = eng.SearchMatch(ctx, "danmaku", "测试番")
					_, _ = eng.SnapshotLiveState(ctx)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestGatewayAPIKeyZeroLeakToCustomThirdPartyURL(t *testing.T) {
	var mu sync.Mutex
	var gotAuth, gotAPIKey, gotUA []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		gotAPIKey = append(gotAPIKey, r.Header.Get("X-API-Key"))
		gotUA = append(gotUA, r.Header.Get("User-Agent"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/search/anime":
			_, _ = w.Write([]byte(`{"animes":[]}`))
		case r.URL.Path == "/v0/subjects/100":
			_, _ = w.Write([]byte(`{"id":100,"type":2,"name":"A","name_cn":"A"}`))
		case r.URL.Path == "/v0/episodes":
			_, _ = w.Write([]byte(`{"data":[],"total":0}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.DanmakuAllowInsecureHTTP = true
	cfg.DandanplayUseProxy = true
	cfg.DandanplayProxyURL = srv.URL
	cfg.DandanplayProxyAPIKey = "" // Blank key with custom third-party proxy URL!
	cfg.BangumiSourcePreset = "GATEWAY"
	cfg.BangumiGatewayURL = srv.URL
	cfg.BangumiGatewayAPIKey = "" // Blank key with custom third-party gateway URL!

	// Simulate build-time injected official gateway secrets to prove they NEVER leak to a user's custom third-party URL!
	origBase, origProxy, origGw, origKey := security.OfficialGatewayBaseURL, security.OfficialDandanplayProxyURL, security.OfficialBangumiGatewayURL, security.OfficialGatewayAPIKey
	security.OfficialGatewayBaseURL = "https://official-built-in.example.invalid"
	security.OfficialDandanplayProxyURL = ""
	security.OfficialBangumiGatewayURL = ""
	security.OfficialGatewayAPIKey = "BUILT_IN_SECRET_NEVER_LEAK"
	defer func() {
		security.OfficialGatewayBaseURL = origBase
		security.OfficialDandanplayProxyURL = origProxy
		security.OfficialBangumiGatewayURL = origGw
		security.OfficialGatewayAPIKey = origKey
	}()

	dCli := dandan.NewClient(cfg)
	if _, err := dCli.SearchAnime(context.Background(), "test"); err != nil {
		t.Fatalf("dandan SearchAnime failed: %v", err)
	}
	cat := bangumi.NewHTTPCatalog(cfg)
	if _, err := cat.GetSubject(context.Background(), 100); err != nil {
		t.Fatalf("bangumi GetSubject failed: %v", err)
	}
	cc := bangumi.NewHTTPCommentClient(cfg)
	if _, err := cc.ResolveEpisodes(context.Background(), 100); err != nil {
		t.Fatalf("bangumi ResolveEpisodes failed: %v", err)
	}

	builtInKey := security.GatewayAPIKey()
	mu.Lock()
	defer mu.Unlock()
	if len(gotAuth) != 3 {
		t.Fatalf("expected 3 HTTP calls, got %d", len(gotAuth))
	}
	for i := range gotAuth {
		if gotAuth[i] != "" || strings.Contains(gotAuth[i], builtInKey) {
			t.Fatalf("call #%d leaked Authorization header to custom URL: %q", i, gotAuth[i])
		}
		if gotAPIKey[i] != "" || strings.Contains(gotAPIKey[i], builtInKey) {
			t.Fatalf("call #%d leaked X-API-Key header to custom URL: %q", i, gotAPIKey[i])
		}
		if !strings.HasPrefix(gotUA[i], "mpvhub-uvu-anime/") {
			t.Fatalf("call #%d unexpected User-Agent: %q", i, gotUA[i])
		}
	}
}

func TestClearCacheDiskAndMemoryAndTestConnectionValidation(t *testing.T) {
	var revHits atomic.Int32
	var seenProbeKey atomic.Value
	var probeStatus atomic.Int32
	probeStatus.Store(http.StatusInternalServerError)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			seenProbeKey.Store(r.Header.Get("X-API-Key"))
			w.WriteHeader(int(probeStatus.Load()))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/comment/42":
			_, _ = w.Write([]byte(`{"count":1,"comments":[{"cid":1,"p":"1.0,1,16777215","m":"cached"}]}`))
		case r.URL.Path == "/p1/subjects/777/reviews":
			revHits.Add(1)
			_, _ = w.Write([]byte(`{"data":[{"id":1,"entry":{"id":5001,"uid":1,"title":"R1","summary":"S1","replies":0,"updatedAt":1}}],"total":1}`))
		case r.URL.Path == "/p1/blogs/5001":
			revHits.Add(1)
			_, _ = w.Write([]byte(`{"id":5001,"uid":1,"title":"R1","content":"Body"}`))
		case r.URL.Path == "/p1/blogs/5001/comments":
			_, _ = w.Write([]byte(`[]`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	td := t.TempDir()
	cacheDir := filepath.Join(td, "cache")
	cfg := config.DefaultConfig()
	cfg.CacheDir = cacheDir
	cfg.DanmakuDiskCacheEnabled = true
	cfg.DandanplayUseProxy = false
	cfg.DandanplayBaseURL = srv.URL
	cfg.DanmakuAllowInsecureHTTP = true
	cfg.BangumiSourcePreset = "OFFICIAL"
	cfg.BangumiOfficialBaseURL = srv.URL
	cfg.BangumiNextBaseURL = srv.URL + "/p1"

	// Populate disk danmaku cache
	cli := dandan.NewClient(cfg)
	if _, err := cli.Comments(context.Background(), 42, true); err != nil {
		t.Fatal(err)
	}
	diskFile := filepath.Join(cacheDir, "danmaku_cache", "ep_42_ch0_rel1.json")
	if _, err := os.Stat(diskFile); err != nil {
		t.Fatalf("expected disk cache file %s to exist: %v", diskFile, err)
	}

	// Verify Bangumi review list & detail caching (P2-3)
	cc := bangumi.NewHTTPCommentClient(cfg)
	if _, _, err := cc.GetSubjectReviews(context.Background(), 777, 20, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cc.GetSubjectReviews(context.Background(), 777, 20, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := cc.GetReviewDetail(context.Background(), 5001); err != nil {
		t.Fatal(err)
	}
	if _, err := cc.GetReviewDetail(context.Background(), 5001); err != nil {
		t.Fatal(err)
	}
	if revHits.Load() != 2 {
		t.Fatalf("expected review list + detail caches to coalesce 4 calls into 2 HTTP hits, got %d", revHits.Load())
	}
	cc.ClearCache()
	if _, _, err := cc.GetSubjectReviews(context.Background(), 777, 20, 0); err != nil {
		t.Fatal(err)
	}
	if revHits.Load() != 3 {
		t.Fatalf("expected ClearCache to evict review cache (3 HTTP hits), got %d", revHits.Load())
	}

	// Test Engine ExecuteAdminAction clear_cache + test_connection
	sockDir, err := os.MkdirTemp("", "uvu-act-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := mockMpvSocketAddr(t, sockDir, "m.sock")
	_ = newMockMpvServer(t, sockPath, "")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ipcClient, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ipcClient.Close()

	eng := app.NewEngine(cfg, ipcClient)
	go func() { _ = eng.Run(ctx) }()

	// clear_cache must delete danmaku_cache/*.json on disk
	res := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{ActionID: "clear_cache"})
	if !res.OK {
		t.Fatalf("clear_cache failed: %+v", res)
	}
	if _, err := os.Stat(diskFile); !os.IsNotExist(err) {
		t.Fatalf("expected clear_cache to remove %s, stat err=%v", diskFile, err)
	}

	// test_connection: invalid URL rejected with fieldErrors
	badURLRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		DraftValues: map[string]any{
			"bangumiSourcePreset": "GATEWAY",
			"bangumiGatewayUrl":   "ftp://invalid.example",
		},
	})
	if badURLRes.OK || badURLRes.FieldErrors["bangumiGatewayUrl"] == "" {
		t.Fatalf("expected invalid gateway URL error, got %+v", badURLRes)
	}

	// test_connection: HTTP 500 must return OK: false AND never leak built-in key to custom URL
	seenProbeKey.Store("unset")
	errStatusRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		DraftValues: map[string]any{
			"bangumiSourcePreset":             "GATEWAY",
			"bangumiGatewayUrl":               srv.URL,
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if errStatusRes.OK {
		t.Fatalf("expected HTTP 500 to fail test_connection, got %+v", errStatusRes)
	}
	if k, _ := seenProbeKey.Load().(string); k != "" {
		t.Fatalf("test_connection leaked X-API-Key to custom gateway URL: %q", k)
	}

	// test_connection: HTTP 200 returns OK: true
	probeStatus.Store(http.StatusOK)
	okRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		DraftValues: map[string]any{
			"bangumiSourcePreset":             "GATEWAY",
			"bangumiGatewayUrl":               srv.URL,
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if !okRes.OK {
		t.Fatalf("expected HTTP 200 to pass test_connection, got %+v", okRes)
	}

	// test_connection: concurrent dual-path cfdanban HEAD /dandan + HEAD /bgm probes
	var dandanHeadStatus atomic.Int32
	var bgmHeadStatus atomic.Int32
	var seenDandanAuth, seenBgmKey atomic.Value
	dandanHeadStatus.Store(http.StatusNoContent)
	bgmHeadStatus.Store(http.StatusNoContent)
	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case "/dandan":
			seenDandanAuth.Store(r.Header.Get("Authorization"))
			w.WriteHeader(int(dandanHeadStatus.Load()))
		case "/bgm":
			seenBgmKey.Store(r.Header.Get("X-API-Key"))
			w.WriteHeader(int(bgmHeadStatus.Load()))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cfSrv.Close()

	origBase, origKey := security.OfficialGatewayBaseURL, security.OfficialGatewayAPIKey
	security.OfficialGatewayBaseURL = cfSrv.URL
	security.OfficialGatewayAPIKey = "cf-built-in-key"
	defer func() {
		security.OfficialGatewayBaseURL = origBase
		security.OfficialGatewayAPIKey = origKey
	}()

	dualOK := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               "",
			"bangumiSourcePreset":              "GATEWAY",
			"bangumiGatewayUrl":                "",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if !dualOK.OK || !strings.Contains(dualOK.Message, "Dandanplay: OK (HTTP 204") || !strings.Contains(dualOK.Message, "Bangumi: OK (HTTP 204") {
		t.Fatalf("expected dual cfdanban HEAD 204 probe to pass in English, got %+v", dualOK)
	}
	if auth, _ := seenDandanAuth.Load().(string); auth != "Bearer cf-built-in-key" {
		t.Fatalf("expected built-in Bearer auth on HEAD /dandan, got %q", auth)
	}
	if key, _ := seenBgmKey.Load().(string); key != "cf-built-in-key" {
		t.Fatalf("expected built-in X-API-Key on HEAD /bgm, got %q", key)
	}

	// HEAD /dandan 401 -> fieldError on dandanplayProxyApiKey with upgrade guidance
	dandanHeadStatus.Store(http.StatusUnauthorized)
	dual401 := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               "",
			"bangumiSourcePreset":              "GATEWAY",
			"bangumiGatewayUrl":                "",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if dual401.OK || !strings.Contains(dual401.FieldErrors["dandanplayProxyApiKey"], "uvu-anime") {
		t.Fatalf("expected 401 fieldError with upgrade guidance, got %+v", dual401)
	}

	// HEAD /dandan 503 -> explains gateway missing upstream AppID/AppSecret
	dandanHeadStatus.Store(http.StatusServiceUnavailable)
	dual503 := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "zh-CN",
		DraftValues: map[string]any{
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               "",
			"bangumiSourcePreset":              "GATEWAY",
			"bangumiGatewayUrl":                "",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if dual503.OK || !strings.Contains(dual503.Message, "503") || !strings.Contains(dual503.Message, "AppID") {
		t.Fatalf("expected 503 upstream AppID/AppSecret hint, got %+v", dual503)
	}

	// HEAD /bgm 401 -> fieldError on bangumiGatewayApiKey
	dandanHeadStatus.Store(http.StatusNoContent)
	bgmHeadStatus.Store(http.StatusUnauthorized)
	bgm401 := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               "",
			"bangumiSourcePreset":              "GATEWAY",
			"bangumiGatewayUrl":                "",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if bgm401.OK || bgm401.FieldErrors["bangumiGatewayApiKey"] == "" {
		t.Fatalf("expected bangumiGatewayApiKey fieldError on HEAD /bgm 401, got %+v", bgm401)
	}

	// Direct unconfigured Dandanplay + healthy Bangumi OFFICIAL -> non-blocking OK with .xml note
	cfgDirect := config.DefaultConfig()
	cfgDirect.DandanplayUseProxy = false
	cfgDirect.DandanplayBaseURL = config.DefaultDandanplayBaseURL
	cfgDirect.BangumiSourcePreset = "OFFICIAL"
	cfgDirect.BangumiOfficialBaseURL = srv.URL
	cfgDirect.DanmakuAllowInsecureHTTP = true
	engDirect := app.NewOfflineEngine(cfgDirect)
	directNoCreds := engDirect.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":               false,
			"dandanplayAppId":                  "",
			"bangumiSourcePreset":              "OFFICIAL",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if !directNoCreds.OK || !strings.Contains(directNoCreds.Message, ".xml") {
		t.Fatalf("expected direct unconfigured Dandanplay + healthy Bangumi to pass with .xml hint, got %+v", directNoCreds)
	}
}

func TestModeDropURLFallbackOfficialShiftIsolationAndRPCMethods(t *testing.T) {
	// 1) ModeFromCode drops 7/8/9
	for _, code := range []int{1, 2, 3, 6} {
		if dandan.ModeFromCode(code) != dandan.ModeScroll {
			t.Fatalf("expected code %d -> ModeScroll", code)
		}
	}
	if dandan.ModeFromCode(4) != dandan.ModeBottom || dandan.ModeFromCode(5) != dandan.ModeTop {
		t.Fatal("expected 4->Bottom, 5->Top")
	}
	for _, code := range []int{0, 7, 8, 9, 99, -1} {
		if dandan.ModeFromCode(code) != dandan.ModeUnsupported {
			t.Fatalf("expected code %d -> ModeUnsupported, got %v", code, dandan.ModeFromCode(code))
		}
	}

	// 2) SanitizeURLForStorage / DesensitizeLogicalPath / ExtractDisplayFileName on malformed '%' URL
	malformed := "https://user:s3cr3t@nas.local:8443/anime/100%_complete/Ep01.mkv?api_key=TOPSECRET#frag"
	san := app.SanitizeURLForStorage(malformed)
	logical := app.DesensitizeLogicalPath(malformed)
	disp := app.ExtractDisplayFileName(malformed, logical)
	for name, val := range map[string]string{"san": san, "logical": logical, "disp": disp} {
		if val == "" {
			t.Fatalf("%s unexpectedly empty for malformed percent URL", name)
		}
		for _, secret := range []string{"user", "s3cr3t", "TOPSECRET", "?", "#"} {
			if strings.Contains(val, secret) {
				t.Fatalf("%s leaked %q: %q", name, secret, val)
			}
		}
	}
	if disp != "Ep01.mkv" {
		t.Fatalf("expected display filename Ep01.mkv, got %q", disp)
	}

	// 3) ValidateAndRenderConfig rejects opacity==0 and insecure custom endpoint URLs
	badVal := app.ValidateAndRenderConfig(app.AdminValidateRequest{
		Values: json.RawMessage(`{"danmakuOpacity": 0, "dandanplayProxyUrl": "http://thirdparty.example/dandan", "bangumiGatewayUrl": "http://thirdparty.example/bgm"}`),
	})
	if badVal.Valid || badVal.FieldErrors["danmakuOpacity"] == "" || badVal.FieldErrors["dandanplayProxyUrl"] == "" || badVal.FieldErrors["bangumiGatewayUrl"] == "" {
		t.Fatalf("expected opacity=0 and insecure URL fieldErrors, got %+v", badVal)
	}

	// 4) ASS Style font size consistency for 12..15
	cfgSmall := config.DefaultConfig()
	cfgSmall.DanmakuFontSize = 12
	assSmall := danmaku.BuildASSFile([]dandan.CommentEntry{{TimeSec: 1, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "hi"}}, cfgSmall)
	if !strings.Contains(assSmall, ",16,&H") {
		t.Fatalf("expected ASS Style font size clamped to 16 matching PrepareLayout:\n%s", assSmall)
	}

	// 5) ResolveEpisodes v0 page 1 -> Next API page 2 preserves regularSeq continuity
	bangumi.ResetSharedGatewayGateForTest(nil)
	epSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		switch {
		case r.URL.Path == "/v0/episodes" && off == 0:
			_, _ = w.Write([]byte(`{"data":[{"id":1,"subject_id":999,"type":0,"ep":1,"sort":1,"name":"E1"},{"id":2,"subject_id":999,"type":0,"ep":2,"sort":2,"name":"E2"}],"total":4}`))
		case r.URL.Path == "/v0/episodes" && off > 0:
			http.Error(w, "v0 page 2 timeout", http.StatusGatewayTimeout)
		case r.URL.Path == "/p1/subjects/999/episodes":
			_, _ = w.Write([]byte(`{"data":[{"id":3,"subjectID":999,"type":0,"sort":13,"name":"E3"},{"id":4,"subjectID":999,"type":0,"sort":14,"name":"E4"}],"total":4}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer epSrv.Close()
	cfgEp := config.DefaultConfig()
	cfgEp.BangumiSourcePreset = "OFFICIAL"
	cfgEp.BangumiOfficialBaseURL = epSrv.URL
	cfgEp.BangumiNextBaseURL = epSrv.URL + "/p1"
	cfgEp.DanmakuAllowInsecureHTTP = true
	ccEp := bangumi.NewHTTPCommentClient(cfgEp)
	eps, err := ccEp.ResolveEpisodes(context.Background(), 999)
	if err != nil || len(eps) != 4 {
		t.Fatalf("expected 4 episodes across failover, len=%d err=%v", len(eps), err)
	}
	if eps[2].Ep == nil || *eps[2].Ep != 3 || eps[3].Ep == nil || *eps[3].Ep != 4 {
		t.Fatalf("expected regularSeq continuity ep=3,4 on page 2 Next failover, got ep2=%v ep3=%v", eps[2].Ep, eps[3].Ep)
	}

	// 6) officialShiftSec must NOT pollute Config.DanmakuOffsetSec + Live Tune clear font + Companion SelectMatch parity + RPC 405
	td := t.TempDir()
	videoPath := filepath.Join(td, "Anime", "Frieren", "Frieren S01E01.mkv")
	if err := os.MkdirAll(filepath.Dir(videoPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(videoPath, []byte("shift-test-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/match":
			_, _ = w.Write([]byte(`{"isMatched":true,"matches":[{"episodeId":9001,"animeId":100,"animeTitle":"葬送的芙莉莲","episodeTitle":"第1话","shift":3}]}`))
		case r.URL.Path == "/api/v2/comment/9001":
			_, _ = w.Write([]byte(`{"count":2,"comments":[{"cid":1,"p":"1.0,1,16777215","m":"normal"},{"cid":2,"p":"2.0,7,16777215","m":"[advanced]"}]}`))
		case r.URL.Path == "/api/v2/bangumi/100":
			_, _ = w.Write([]byte(`{"bangumi":{"animeId":100,"animeTitle":"葬送的芙莉莲","bangumiUrl":"https://bgm.tv/subject/400602","episodes":[{"episodeId":9001,"episodeNumber":"1","episodeTitle":"第1话"}]}}`))
		case r.URL.Path == "/api/v2/search/anime":
			_, _ = w.Write([]byte(`{"animes":[{"animeId":100,"animeTitle":"葬送的芙莉莲","type":"tvseries","bangumiId":"400602"}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer apiSrv.Close()

	sockDir, err := os.MkdirTemp("", "uvu-shift-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := mockMpvSocketAddr(t, sockDir, "m.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ipcClient, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ipcClient.Close()

	cfgShift := config.DefaultConfig()
	cfgShift.DebugState = true
	cfgShift.CacheDir = filepath.Join(td, "cache")
	cfgShift.DanmakuOffsetSec = 1.0
	cfgShift.DandanplayUseProxy = false
	cfgShift.DandanplayBaseURL = apiSrv.URL
	cfgShift.DanmakuAllowInsecureHTTP = true
	cfgShift.BangumiCommentsEnabled = false

	eng := app.NewEngine(cfgShift, ipcClient)
	go func() { _ = eng.Run(ctx) }()

	// Wait for match (mode 7 dropped -> 1 entry; shift=3 -> effective offset 4.0)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.DanmakuCount == 1 && s.OffsetSec >= 3.99 && s.OffsetSec <= 4.01
	})

	snap, err := eng.SnapshotLiveState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.OffsetSec != 4.0 {
		t.Fatalf("expected effective session OffsetSec=4.0, got %v", snap.OffsetSec)
	}
	if snap.Config.DanmakuOffsetSec != 1.0 {
		t.Fatalf("officialShiftSec polluted Config.DanmakuOffsetSec: want 1.0, got %v", snap.Config.DanmakuOffsetSec)
	}

	// Clearing font name via Live Tune must restore OS default instead of being ignored
	customFont := "CustomFontTest"
	emptyFont := ""
	if _, err := eng.ApplyLiveDanmakuTune(ctx, app.DanmakuTunePatch{DanmakuFontName: &customFont, HUDFontName: &customFont}); err != nil {
		t.Fatal(err)
	}
	snapAfterClear, err := eng.ApplyLiveDanmakuTune(ctx, app.DanmakuTunePatch{DanmakuFontName: &emptyFont, HUDFontName: &emptyFont})
	if err != nil {
		t.Fatal(err)
	}
	if snapAfterClear.Config.DanmakuFontName != config.DefaultFontNameForOS() {
		t.Fatalf("expected empty DanmakuFontName to restore OS default %q, got %q", config.DefaultFontNameForOS(), snapAfterClear.Config.DanmakuFontName)
	}
	if snapAfterClear.Config.HUDFontName != config.DefaultFontNameForOS() {
		t.Fatalf("expected empty HUDFontName to follow DanmakuFontName %q, got %q", config.DefaultFontNameForOS(), snapAfterClear.Config.HUDFontName)
	}

	// Companion SelectMatch("danmaku") with explicit EpisodeID>0 must write FolderDanmakuBinding
	if _, err := eng.SelectMatch(ctx, app.MatchSelectRequest{
		Target:       "danmaku",
		AnimeID:      100,
		AnimeTitle:   "葬送的芙莉莲",
		EpisodeID:    9001,
		EpisodeNum:   "#1",
		EpisodeTitle: "第1话",
	}); err != nil {
		t.Fatalf("Companion SelectMatch danmaku failed: %v", err)
	}
	folderCacheFile := filepath.Join(cfgShift.CacheDir, "folder_danmaku.json")
	if _, statErr := os.Stat(folderCacheFile); statErr != nil {
		t.Fatalf("expected Companion SelectMatch to persist folder_danmaku.json: %v", statErr)
	}

	// RPC GET-only routes reject POST with 405
	rtDir, err := os.MkdirTemp("", "uvu-rt-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rtDir) })
	rpcSrv, err := rpc.StartRPCServer(rpc.ServerOptions{
		Engine:     eng,
		RuntimeDir: rtDir,
		MpvSocket:  sockPath,
		MpvPID:     os.Getpid(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rpcSrv.Close()

	// Read secret via runtimehub.ListRawRecords
	recs, err := runtimehub.ListRawRecords(rtDir)
	if err != nil || len(recs) == 0 {
		t.Fatalf("runtimehub.ListRawRecords failed: recs=%+v err=%v", recs, err)
	}
	rpcSecret := ""
	for _, r := range recs {
		if r.InstanceID == rpcSrv.InstanceID() {
			rpcSecret = r.RPCSecret
			break
		}
	}
	if rpcSecret == "" {
		t.Fatalf("missing rpcSecret for instance %s", rpcSrv.InstanceID())
	}
	httpCli := rpcTestHTTPClient(rpcSrv.RPCNetwork(), rpcSrv.RPCAddr())
	for _, path := range []string{"/ext/v1/companion/comments", "/ext/v1/companion/reviews", "/ext/v1/companion/review-detail"} {
		req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://unix%s", path), nil)
		req.Header.Set("Authorization", "Bearer "+rpcSecret)
		resp, derr := httpCli.Do(req)
		if derr != nil {
			t.Fatalf("POST %s failed: %v", path, derr)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405 for POST %s, got %d", path, resp.StatusCode)
		}
	}
}

func rpcTestHTTPClient(network, addr string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, network, addr)
			},
		},
	}
}
