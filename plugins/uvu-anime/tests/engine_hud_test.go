package main_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
)

func TestEngineEndToEndWithMockMPVandHTTP(t *testing.T) {
	td := t.TempDir()
	videoPath := filepath.Join(td, "[Group] 葬送的芙莉莲 S01E05.mkv")
	if err := os.WriteFile(videoPath, []byte("fake-mkv-content-for-hash"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/match":
			_, _ = w.Write([]byte(`{"isMatched":true,"matches":[{"episodeId":9005,"animeId":100,"animeTitle":"葬送的芙莉莲","episodeTitle":"第5话"}]}`))
		case "/api/v2/comment/9005":
			_, _ = w.Write([]byte(`{"count":2,"comments":[{"cid":1,"p":"1.0,1,16777215","m":"名场面打卡"},{"cid":2,"p":"1.5,5,16711680","m":"高能预警"}]}`))
		case "/api/v2/search/anime":
			_, _ = w.Write([]byte(`{"animes":[{"animeId":100,"animeTitle":"葬送的芙莉莲","type":"tvseries"}]}`))
		case "/api/v2/bangumi/100":
			_, _ = w.Write([]byte(`{"bangumi":{"animeId":100,"animeTitle":"葬送的芙莉莲","episodes":[{"episodeId":9005,"episodeNumber":"5","episodeTitle":"第5话"}]}}`))
		case "/v0/search/subjects":
			_, _ = w.Write([]byte(`{"data":[{"id":400602,"type":2,"name":"Sousou no Frieren","name_cn":"葬送的芙莉莲","date":"2023-09-29","total_episodes":28}]}`))
		case "/v0/episodes":
			_, _ = w.Write([]byte(`{"data":[{"id":1670640,"subject_id":400602,"type":0,"ep":5,"sort":5,"name":"Dead","name_cn":"死者的幻影","comment":42}],"total":1}`))
		case "/p1/episodes/1670640/comments":
			_, _ = w.Write([]byte(`[{"id":1,"mainID":1670640,"createdAt":1700000000,"content":"这一话封神 [mask]其实勇者早知道了[/mask]","user":{"id":10,"nickname":"评论者A"},"replies":[{"id":2,"mainID":1670640,"createdAt":1700000010,"content":"确实","user":{"id":11,"nickname":"评论者B"}}]}]`))
		case "/p1/subjects/400602/reviews":
			_, _ = w.Write([]byte(`{"data":[{"id":77,"user":{"id":9,"nickname":"长评作者"},"entry":{"id":888,"uid":9,"title":"为什么芙莉莲感人","summary":"慢热神作解析","replies":3}}],"total":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sockPath := mockMpvSocketAddr(t, td, "mpv.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.DandanplayBaseURL = srv.URL
	cfg.BangumiOfficialBaseURL = srv.URL
	cfg.BangumiNextBaseURL = srv.URL + "/p1"
	cancel, doneErr := startTestEngine(t, sockPath, cfg)

	// 1. Plain video (sid=false) MUST use Mode A ("sub-add") and keep Bangumi attribution lazy while HUD is closed
	s1 := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "sub-add" && s.DanmakuCount == 2
	})
	if s1.PrimarySid != "no" {
		t.Fatalf("expected primarySid=no in plain video, got %s", s1.PrimarySid)
	}
	if s1.BangumiSubjectID != 0 {
		t.Fatalf("expected lazy Bangumi attribution (subjectId=0) when danmaku matched and comments HUD closed, got %d", s1.BangumiSubjectID)
	}

	// 2. Primary embedded ASS track becomes active (sid=1) -> MUST remove injected sub-add and switch cleanly to "osd-pos"
	mpvMock.emitPropChange("track-list", []map[string]any{
		{"id": 1, "type": "sub", "selected": true, "external": false, "title": "简体&日文"},
		{"id": 2, "type": "sub", "selected": false, "external": true, "title": "UvU Danmaku"},
	})
	mpvMock.emitPropChange("sid", 1)

	s2 := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.RenderMode == "osd-pos" && s.PrimarySid == "1" && s.VisibleDanmakuCount >= 1
	})
	if s2.OSDWidth != 1920 || s2.OSDHeight != 1080 {
		t.Fatalf("expected 1920x1080 vo=null fallback, got %dx%d", s2.OSDWidth, s2.OSDHeight)
	}
	mpvMock.mu.Lock()
	removedLen := len(mpvMock.subRemoved)
	overlayDanmaku := mpvMock.overlays[10]
	mpvMock.mu.Unlock()
	if removedLen == 0 || !strings.Contains(overlayDanmaku, `\pos(`) {
		t.Fatalf("expected sub-remove and osd-pos overlay, removed=%d overlay=%q", removedLen, overlayDanmaku)
	}

	// 3. Interactive Comment HUD: open lazily resolves Bangumi subject/episode, check spoiler hidden -> press P -> spoiler revealed -> switch Reviews tab
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":1,"cmd":"toggle_comments"}`)
	s3 := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDMode == "comments" && s.BangumiSubjectID == 400602 && s.BangumiEpisodeID == 1670640 && s.HUDTotalItems == 1 && !s.HUDSpoilerRevealed
	})
	if len(s3.HUDVisibleLines) == 0 || !strings.Contains(strings.Join(s3.HUDVisibleLines, "\n"), "剧透已隐藏") {
		t.Fatalf("expected masked spoiler in comments HUD, got: %v", s3.HUDVisibleLines)
	}

	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":2,"cmd":"spoiler"}`)
	s4 := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDSpoilerRevealed && strings.Contains(strings.Join(s.HUDVisibleLines, "\n"), "其实勇者早知道了")
	})
	if s4.HUDTab != "episode" {
		t.Fatalf("expected episode tab, got %s", s4.HUDTab)
	}

	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":3,"cmd":"right"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDTab == "reviews" && s.HUDTotalItems == 1
	})

	// 4. Open IME-free Manual Match HUD + press K prompt via UVU_PROMPT_CMD
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":4,"cmd":"toggle_manual"}`)
	s5 := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDMode == "manual_match" && s.CandidateCount >= 1
	})
	if s5.CandidateCount > 8 {
		t.Fatalf("candidate count capped at 8, got %d", s5.CandidateCount)
	}

	// Clean exit check: verify temp .ass deleted
	mpvMock.mu.Lock()
	addedAssPaths := append([]string(nil), mpvMock.subAdded...)
	mpvMock.mu.Unlock()
	cancel()
	select {
	case err := <-doneErr:
		if err != nil {
			t.Fatalf("engine returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("engine did not exit on context cancel")
	}
	for _, p := range addedAssPaths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("temp ASS file leaked after exit: %s", p)
		}
	}
}

func TestBangumiDisambiguationRankingAndEpisodeZeroCount(t *testing.T) {
	epZero := 0
	epOne := 1
	epTwelve := 12
	typeAnime := 2
	hint := 6
	cands := []bangumi.Candidate{
		{SubjectID: 1, Title: "某番剧 前传 PV", Type: &typeAnime, EpisodeCount: &epOne},
		{SubjectID: 2, Title: "某番剧（特别篇） 剧场版", Type: &typeAnime, EpisodeCount: &epTwelve},
		{SubjectID: 3, Title: "某番剧！", Type: &typeAnime, EpisodeCount: &epZero},
	}
	res := bangumi.DisambiguateCandidates(cands, "某番剧", nil, &hint)
	if res.Chosen == nil || res.Chosen.SubjectID != 3 {
		t.Fatalf("expected EpisodeCount=0 exact-normalized candidate id=3 to win, got %+v", res)
	}
	if res.Conflict {
		t.Fatalf("expected exact title match id=3 to resolve uniquely without conflict, got %+v", res)
	}

	// Specifically exercise step-3 episodeHint filtering when titles don't exact-match:
	// EpisodeCount=1 must be dropped when hint=6, while EpisodeCount=0 (unknown) must stay eligible!
	epFilterCands := []bangumi.Candidate{
		{SubjectID: 20, Title: "某新番 PV", Type: &typeAnime, EpisodeCount: &epOne},
		{SubjectID: 21, Title: "某新番 特别篇", Type: &typeAnime, EpisodeCount: &epZero},
	}
	resEp := bangumi.DisambiguateCandidates(epFilterCands, "某新番", nil, &hint)
	if resEp.Chosen == nil || resEp.Chosen.SubjectID != 21 || resEp.Conflict {
		t.Fatalf("expected EpisodeCount=0 candidate id=21 to survive episodeHint=6 uniquely, got %+v", resEp)
	}

	// Multi-candidate tie still ranks exact substring + >1 eps first and flags Conflict=true
	cands2 := []bangumi.Candidate{
		{SubjectID: 10, Title: "完全不相关标题", Type: &typeAnime, EpisodeCount: &epTwelve},
		{SubjectID: 11, Title: "葬送的芙莉莲（2023）", Type: &typeAnime, EpisodeCount: &epTwelve},
	}
	res2 := bangumi.DisambiguateCandidates(cands2, "葬送的芙莉莲", nil, &hint)
	if res2.Chosen == nil || res2.Chosen.SubjectID != 11 || !res2.Conflict {
		t.Fatalf("expected ranked id=11 with Conflict=true, got %+v", res2)
	}
}

func TestDandanClientProxyUsesBearerHeader(t *testing.T) {
	var gotAuth, gotApiKey, gotAppId string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotApiKey = r.Header.Get("X-API-Key")
		gotAppId = r.Header.Get("X-AppId")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"count":0,"comments":[]}`))
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.DandanplayUseProxy = true
	cfg.DandanplayProxyURL = srv.URL
	cfg.DandanplayProxyAPIKey = "test-bearer-token"

	client := dandan.NewClient(cfg)
	if _, err := client.Comments(context.Background(), 9005, true); err != nil {
		t.Fatalf("Comments failed: %v", err)
	}
	if gotAuth != "Bearer test-bearer-token" || gotApiKey != "" || gotAppId != "" {
		t.Fatalf("proxy header mismatch: auth=%q x-api-key=%q x-appid=%q", gotAuth, gotApiKey, gotAppId)
	}
}

func TestManualSearchEpochDropsStaleOutOfOrderResponse(t *testing.T) {
	td := t.TempDir()
	videoPath := filepath.Join(td, "stale_search_ep01.mkv")
	if err := os.WriteFile(videoPath, []byte("stale-search-data"), 0o644); err != nil {
		t.Fatal(err)
	}

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var firstOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v2/search/anime" {
			kw := r.URL.Query().Get("keyword")
			if kw == "slow_first" {
				firstOnce.Do(func() { close(firstStarted) })
				<-releaseFirst
				_, _ = w.Write([]byte(`{"animes":[{"animeId":1,"animeTitle":"STALE_RESULT_1","type":"tvseries"},{"animeId":2,"animeTitle":"STALE_RESULT_2","type":"tvseries"}]}`))
				return
			}
			if kw == "fast_second" {
				_, _ = w.Write([]byte(`{"animes":[{"animeId":99,"animeTitle":"FRESH_SECOND_RESULT","type":"tvseries"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"animes":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"isMatched":false,"matches":[]}`))
	}))
	defer srv.Close()

	sockPath := mockMpvSocketAddr(t, td, "mpv.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.DandanplayBaseURL = srv.URL
	cfg.BangumiCommentsEnabled = false
	startTestEngine(t, sockPath, cfg)

	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.Path == videoPath
	})

	// Open manual match HUD and trigger slow search #1
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":1,"cmd":"toggle_manual"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDMode == "manual_match"
	})
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":2,"cmd":"prompt","arg":"slow_first"}`)
	select {
	case <-firstStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("first search never reached server")
	}

	// Trigger fast search #2 before #1 finishes
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":3,"cmd":"prompt","arg":"fast_second"}`)
	sFresh := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.CandidateCount == 1 && strings.Contains(strings.Join(s.HUDVisibleLines, "\n"), "FRESH_SECOND_RESULT")
	})
	if sFresh.CandidateCount != 1 {
		t.Fatalf("expected 1 fresh candidate, got %d", sFresh.CandidateCount)
	}

	// Now let stale search #1 finish and confirm it does NOT overwrite fresh results!
	close(releaseFirst)
	time.Sleep(300 * time.Millisecond)

	mpvMock.mu.Lock()
	rawDebug, _ := mpvMock.props["user-data/uvu-osd-debug"].(string)
	mpvMock.mu.Unlock()
	var finalSnap app.DebugSnapshot
	if err := json.Unmarshal([]byte(rawDebug), &finalSnap); err != nil {
		t.Fatalf("failed to parse final debug snapshot: %v", err)
	}
	lines := strings.Join(finalSnap.HUDVisibleLines, "\n")
	if finalSnap.CandidateCount != 1 || strings.Contains(lines, "STALE_RESULT") || !strings.Contains(lines, "FRESH_SECOND_RESULT") {
		t.Fatalf("stale search overwrote fresh search: count=%d lines=%v", finalSnap.CandidateCount, finalSnap.HUDVisibleLines)
	}
}

func TestFileSwitchCancelsInFlightManualSearchContext(t *testing.T) {
	td := t.TempDir()
	video1 := filepath.Join(td, "ep01.mkv")
	video2 := filepath.Join(td, "ep02.mkv")
	if err := os.WriteFile(video1, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(video2, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}

	searchStarted := make(chan struct{})
	searchCancelled := make(chan struct{})
	var startOnce, cancelOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v2/search/anime" && r.URL.Query().Get("keyword") == "hanging_query" {
			startOnce.Do(func() { close(searchStarted) })
			<-r.Context().Done()
			cancelOnce.Do(func() { close(searchCancelled) })
			return
		}
		_, _ = w.Write([]byte(`{"isMatched":false,"matches":[]}`))
	}))
	defer srv.Close()

	sockPath := mockMpvSocketAddr(t, td, "mpv.sock")
	mpvMock := newMockMpvServer(t, sockPath, video1)

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.DandanplayBaseURL = srv.URL
	cfg.BangumiCommentsEnabled = false
	startTestEngine(t, sockPath, cfg)

	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.Path == video1
	})
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":1,"cmd":"toggle_manual"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDMode == "manual_match"
	})
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":2,"cmd":"prompt","arg":"hanging_query"}`)
	select {
	case <-searchStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("hanging search request never started")
	}

	// Switch to video2 -> fileCtx MUST cancel the in-flight manual search HTTP request immediately!
	mpvMock.mu.Lock()
	mpvMock.props["path"] = video2
	mpvMock.mu.Unlock()
	mpvMock.writeJSON(map[string]any{"event": "file-loaded"})

	select {
	case <-searchCancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("switching file did NOT cancel in-flight manual search via fileCtx")
	}
}

func TestManualHUDFullPaginationAndCommentsViewportAnchoring(t *testing.T) {
	// 1) Dynamic height-based viewport anchoring in comments HUD: expanding thread #0 with 4 replies
	// must NOT clip SelectedIdx=5 off screen, and MaxReviewDetailScroll clamps DetailScroll.
	longText := strings.Repeat("这是一条非常长的评论正文用于测试折行高度锚定", 6)
	longRich := bangumi.RichText{Nodes: []bangumi.RichTextNode{{Kind: bangumi.NodeText, Text: longText}}}
	threads := make([]bangumi.EpisodeCommentThread, 10)
	for i := range threads {
		reps := make([]bangumi.EpisodeReply, 0)
		if i == 0 {
			for r := 0; r < 4; r++ {
				reps = append(reps, bangumi.EpisodeReply{
					ID:      int64(100 + r),
					Author:  fmt.Sprintf("ReplyUser%d", r),
					Content: longRich,
				})
			}
		}
		threads[i] = bangumi.EpisodeCommentThread{
			ID:      int64(i + 1),
			Author:  fmt.Sprintf("AuthorMarker_%02d", i),
			Content: longRich,
			Replies: reps,
		}
	}
	cmRender := osd.RenderCommentsHUD(osd.CommentsState{
		Tab:              osd.TabEpisodeComments,
		Threads:          threads,
		SelectedIdx:      6,
		ExpandedThreadID: 1,
	})
	joined := strings.Join(cmRender.VisibleLines, "\n")
	if !strings.Contains(joined, "AuthorMarker_06") {
		t.Fatalf("dynamic viewport failed to keep SelectedIdx=6 visible when thread 0 expanded: %v", cmRender.VisibleLines)
	}
	if !strings.Contains(cmRender.Data, "7/10") {
		t.Fatalf("expected 7/10 position counter in comments HUD header")
	}
	reviewSt := osd.CommentsState{
		Tab: osd.TabSubjectReviews,
		SelectedReview: &bangumi.ReviewDetail{
			BlogID:  1,
			Title:   "Long Review",
			Author:  "Critique",
			Content: bangumi.RichText{Nodes: []bangumi.RichTextNode{{Kind: bangumi.NodeText, Text: strings.Repeat("line\n", 60)}}},
		},
	}
	maxScr := osd.MaxReviewDetailScroll(reviewSt)
	if maxScr <= 10 || maxScr >= 60 {
		t.Fatalf("expected bounded MaxReviewDetailScroll between 10 and 60, got %d", maxScr)
	}

	// 2) Full pagination (>8 anime results AND >8 episodes) with pgdwn, digit_1 on page 2, and BS return
	td := t.TempDir()
	videoPath := filepath.Join(td, "Unmatched Special Movie.mkv")
	if err := os.WriteFile(videoPath, []byte("unmatched"), 0o644); err != nil {
		t.Fatal(err)
	}

	var animesJSON []string
	for i := 1; i <= 11; i++ {
		animesJSON = append(animesJSON, fmt.Sprintf(`{"animeId":%d,"animeTitle":"测试番剧_%02d","type":"tvseries"}`, 200+i, i))
	}
	var epsJSON []string
	for i := 1; i <= 12; i++ {
		epsJSON = append(epsJSON, fmt.Sprintf(`{"episodeId":%d,"episodeNumber":"%d","episodeTitle":"第%d话标题"}`, 8000+i, i, i))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/match":
			_, _ = w.Write([]byte(`{"isMatched":false,"matches":[]}`))
		case "/api/v2/search/anime":
			_, _ = w.Write([]byte(`{"animes":[` + strings.Join(animesJSON, ",") + `]}`))
		case "/api/v2/bangumi/209":
			_, _ = w.Write([]byte(`{"bangumi":{"animeId":209,"animeTitle":"测试番剧_09","episodes":[` + strings.Join(epsJSON, ",") + `]}}`))
		case "/api/v2/comment/8009":
			_, _ = w.Write([]byte(`{"count":1,"comments":[{"cid":1,"p":"1.0,1,16777215","m":"第9话弹幕"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sockPath := mockMpvSocketAddr(t, td, "mpv.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.DandanplayBaseURL = srv.URL
	cfg.BangumiCommentsEnabled = false
	startTestEngine(t, sockPath, cfg)

	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.Path == videoPath
	})
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":1,"cmd":"toggle_manual"}`)
	sP0 := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDMode == "manual_match" && s.HUDTotalItems == 11 && s.CandidateCount == 8 && s.HUDPage == 0
	})
	if !strings.Contains(strings.Join(sP0.HUDVisibleLines, "\n"), "第 1/2 页") {
		t.Fatalf("expected page 1/2 header, got: %v", sP0.HUDVisibleLines)
	}

	// Page down -> page 2 (items 9..11, 3 candidates)
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":2,"cmd":"pgdwn"}`)
	sP1 := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDPage == 1 && s.CandidateCount == 3 && strings.Contains(strings.Join(s.HUDVisibleLines, "\n"), "测试番剧_09")
	})
	if sP1.HUDTotalItems != 11 {
		t.Fatalf("expected total 11 on page 2, got %d", sP1.HUDTotalItems)
	}

	// Pick [1] on page 2 -> selects anime #9 (animeId=209), enters Step 2 with all 12 episodes!
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":3,"cmd":"digit_1"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDTotalItems == 12 && s.CandidateCount == 8 && s.HUDPage == 0 && strings.Contains(strings.Join(s.HUDVisibleLines, "\n"), "第1话标题")
	})

	// BS returns to Step 1 preserving page 1!
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":4,"cmd":"bs"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDTotalItems == 11 && s.HUDPage == 1 && s.CandidateCount == 3
	})

	// Re-enter Step 2, flip right to page 2 of episodes (ep 9..12), pick [1] -> ep 9 (8009)!
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":5,"cmd":"digit_1"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDTotalItems == 12 && s.HUDPage == 0
	})
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":6,"cmd":"right"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDTotalItems == 12 && s.HUDPage == 1 && s.CandidateCount == 4 && strings.Contains(strings.Join(s.HUDVisibleLines, "\n"), "第9话标题")
	})
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":7,"cmd":"digit_1"}`)
	sPicked := waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDMode == "none" && s.DanmakuCount == 1 && strings.Contains(s.MatchTitle, "第9话标题")
	})
	if sPicked.MatchMethod != "MANUAL" {
		t.Fatalf("expected MANUAL match method, got %s", sPicked.MatchMethod)
	}
}
