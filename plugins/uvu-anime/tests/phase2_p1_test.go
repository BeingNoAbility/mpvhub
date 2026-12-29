package main_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/rpc"
)

type sseFrame struct {
	Event string
	Data  map[string]any
}

func subscribeRPCSSE(t *testing.T, ctx context.Context, cli *http.Client, secret string) <-chan sseFrame {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/ext/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := cli.Do(req) //nolint:bodyclose // response body is closed by the SSE reader goroutine below
	if err != nil {
		t.Fatalf("GET /ext/v1/events failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("GET /ext/v1/events status=%d", resp.StatusCode)
	}

	out := make(chan sseFrame, 64)
	ready := make(chan struct{})
	go func() {
		defer func() { _ = resp.Body.Close() }()
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 512*1024)
		var curEvent string
		var dataLines []string
		var readyOnce sync.Once
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, ": connected") {
				readyOnce.Do(func() { close(ready) })
				continue
			}
			if line == "" {
				if curEvent != "" && len(dataLines) > 0 {
					var m map[string]any
					if json.Unmarshal([]byte(strings.Join(dataLines, "\n")), &m) == nil {
						select {
						case out <- sseFrame{Event: curEvent, Data: m}:
						case <-ctx.Done():
							return
						}
					}
				}
				curEvent = ""
				dataLines = nil
				continue
			}
			if strings.HasPrefix(line, "event:") {
				curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		readyOnce.Do(func() { close(ready) })
	}()

	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE : connected handshake")
	}
	return out
}

func waitSSEFrame(t *testing.T, ch <-chan sseFrame, desc string, pred func(sseFrame) bool) sseFrame {
	t.Helper()
	deadline := time.After(4 * time.Second)
	var seen []sseFrame
	for {
		select {
		case f, ok := <-ch:
			if !ok {
				t.Fatalf("SSE stream closed before %s; seen=%+v", desc, seen)
			}
			seen = append(seen, f)
			if pred(f) {
				return f
			}
		case <-deadline:
			t.Fatalf("timed out waiting for SSE frame (%s); seen=%+v", desc, seen)
		}
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newShortRuntimeDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "uvu-rt-*")
	if err != nil {
		t.Fatalf("MkdirTemp runtimeDir: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o700); err != nil {
			_ = os.RemoveAll(dir)
			t.Fatalf("Chmod runtimeDir: %v", err)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func startTestRPCServer(t *testing.T, eng *app.Engine, sockPath string) (*rpc.RPCServer, *http.Client, string) {
	t.Helper()
	rtDir := newShortRuntimeDir(t)
	rpcSrv, err := rpc.StartRPCServer(rpc.ServerOptions{
		Engine:     eng,
		RuntimeDir: rtDir,
		MpvSocket:  sockPath,
		MpvPID:     os.Getpid(),
	})
	if err != nil {
		t.Fatalf("StartRPCServer failed: %v", err)
	}
	t.Cleanup(func() { rpcSrv.Close() })

	recs, err := runtimehub.ListRawRecords(rtDir)
	if err != nil || len(recs) == 0 {
		t.Fatalf("ListRawRecords failed: recs=%+v err=%v", recs, err)
	}
	var secret string
	for _, r := range recs {
		if r.InstanceID == rpcSrv.InstanceID() {
			secret = r.RPCSecret
			break
		}
	}
	if secret == "" {
		t.Fatalf("missing rpcSecret for instance %s", rpcSrv.InstanceID())
	}
	return rpcSrv, rpcTestHTTPClient(rpcSrv.RPCNetwork(), rpcSrv.RPCAddr()), secret
}

func doRPCJSON(t *testing.T, cli *http.Client, secret, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, "http://unix"+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestPhase2HandleSelectLevel1EpisodePickRequiredAndBangumiPatch(t *testing.T) {
	td := t.TempDir()
	// Video filename intentionally has NO episode number so level-1 anime selection cannot auto-locate.
	videoPath := filepath.Join(td, "Unnumbered Special Movie.mkv")
	if err := os.WriteFile(videoPath, []byte("unnumbered-video"), 0o644); err != nil {
		t.Fatal(err)
	}

	var badCommentHit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/match":
			_, _ = w.Write([]byte(`{"isMatched":false,"matches":[]}`))
		case "/api/v2/search/anime":
			_, _ = w.Write([]byte(`{"animes":[]}`))
		case "/api/v2/bangumi/200":
			// Multiple regular episodes -> unnumbered file cannot auto-locate -> episode_pick_required!
			_, _ = w.Write([]byte(`{"bangumi":{"animeId":200,"animeTitle":"测试动画A","episodes":[{"episodeId":9001,"episodeNumber":"1","episodeTitle":"第1话"},{"episodeId":9002,"episodeNumber":"2","episodeTitle":"第2话"}]}}`))
		case "/api/v2/comment/200":
			badCommentHit.Store(true)
			http.Error(w, "animeId mistakenly passed as episodeId", http.StatusBadRequest)
		case "/api/v2/comment/9002":
			_, _ = w.Write([]byte(`{"count":1,"comments":[{"cid":1,"p":"1.0,1,16777215","m":"level2弹幕"}]}`))
		case "/v0/subjects/400602":
			_, _ = w.Write([]byte(`{"id":400602,"type":2,"name":"Sousou no Frieren","name_cn":"葬送的芙莉莲","total_episodes":1}`))
		case "/v0/episodes":
			_, _ = w.Write([]byte(`{"data":[{"id":1670640,"subject_id":400602,"type":0,"ep":1,"sort":1,"name":"Ep1","name_cn":"死者的幻影"}],"total":1}`))
		case "/p1/episodes/1670640/comments":
			_, _ = w.Write([]byte(`[{"id":1,"mainID":1670640,"createdAt":1700000000,"content":"神回","user":{"id":1,"nickname":"U1"}}]`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	sockPath := mockMpvSocketAddr(t, td, "sel.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ipcCli, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ipcCli.Close()

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.DandanplayUseProxy = false
	cfg.DandanplayBaseURL = srv.URL
	cfg.BangumiSourcePreset = "OFFICIAL"
	cfg.BangumiOfficialBaseURL = srv.URL
	cfg.BangumiNextBaseURL = srv.URL + "/p1"
	cfg.DanmakuAllowInsecureHTTP = true
	cfg.BangumiCommentsEnabled = false

	eng := app.NewEngine(cfg, ipcCli)
	go func() { _ = eng.Run(ctx) }()

	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.Path == videoPath
	})

	_, httpCli, secret := startTestRPCServer(t, eng, sockPath)
	sseCh := subscribeRPCSSE(t, ctx, httpCli, secret)

	// 1) Level-1 danmaku selection (parentId == "") must send AnimeID=200, EpisodeID=0 -> HTTP 409 episode_pick_required!
	st409, body409 := doRPCJSON(t, httpCli, secret, http.MethodPost, "/ext/v1/companion/select", map[string]any{
		"target": "danmaku",
		"id":     "200",
		"title":  "测试动画A",
	})
	if st409 != http.StatusConflict || body409["code"] != "episode_pick_required" {
		t.Fatalf("expected HTTP 409 episode_pick_required for level-1 anime select, got status=%d body=%+v", st409, body409)
	}
	if badCommentHit.Load() {
		t.Fatal("handleSelect passed level-1 animeId as EpisodeID to /api/v2/comment/200!")
	}

	// 2) Level-2 danmaku selection (parentId == "200") binds EpisodeID=9002 cleanly.
	st200, body200 := doRPCJSON(t, httpCli, secret, http.MethodPost, "/ext/v1/companion/select", map[string]any{
		"target":      "danmaku",
		"id":          "9002",
		"parentId":    "200",
		"parentTitle": "测试动画A",
		"title":       "第2话",
		"badge":       "#2",
	})
	if st200 != http.StatusOK || body200["ok"] != true {
		t.Fatalf("expected HTTP 200 for level-2 episode select, got status=%d body=%+v", st200, body200)
	}
	waitSSEFrame(t, sseCh, "danmaku state.changed", func(f sseFrame) bool {
		if f.Event != "state.changed" {
			return false
		}
		patch, _ := f.Data["patch"].(map[string]any)
		return patch["danmakuCount"] == float64(1) && strings.Contains(fmt.Sprint(patch["matchTitle"]), "第2话")
	})

	// 3) Bangumi target select MUST include Bangumi fields in state.changed patch AND emit view.invalidated ["comments","reviews"]!
	stBgm, bodyBgm := doRPCJSON(t, httpCli, secret, http.MethodPost, "/ext/v1/companion/select", map[string]any{
		"target": "bangumi",
		"id":     "400602",
		"title":  "葬送的芙莉莲",
	})
	if stBgm != http.StatusOK || bodyBgm["ok"] != true {
		t.Fatalf("expected HTTP 200 for bangumi select, got status=%d body=%+v", stBgm, bodyBgm)
	}
	bgmStateFrame := waitSSEFrame(t, sseCh, "bangumi state.changed patch", func(f sseFrame) bool {
		if f.Event != "state.changed" {
			return false
		}
		patch, _ := f.Data["patch"].(map[string]any)
		return patch["bangumiSubjectId"] == "400602" &&
			patch["bangumiSubjectTitle"] == "葬送的芙莉莲" &&
			patch["bangumiEpisodeId"] == "1670640" &&
			patch["bangumiEpisodeTitle"] == "死者的幻影"
	})
	if bgmStateFrame.Data["revision"] == nil {
		t.Fatalf("missing revision on bangumi state.changed frame: %+v", bgmStateFrame)
	}
	waitSSEFrame(t, sseCh, "bangumi view.invalidated", func(f sseFrame) bool {
		if f.Event != "view.invalidated" {
			return false
		}
		raw, _ := json.Marshal(f.Data["viewIds"])
		return strings.Contains(string(raw), "comments") && strings.Contains(string(raw), "reviews")
	})
}

func TestPhase2SSEHotkeysFileSwitchAndSetHudModeSync(t *testing.T) {
	td := t.TempDir()
	video1 := filepath.Join(td, "ShowA S01E01.mkv")
	video2 := filepath.Join(td, "ShowB S01E02.mkv")
	if err := os.WriteFile(video1, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(video2, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(td, "ShowA S01E01.xml"), []byte(`<i><d p="1.0,1,25,16777215">弹幕A</d></i>`), 0o644); err != nil {
		t.Fatal(err)
	}

	sockPath := mockMpvSocketAddr(t, td, "sse.sock")
	mpvMock := newMockMpvServer(t, sockPath, video1)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ipcCli, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ipcCli.Close()

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.BangumiCommentsEnabled = false

	eng := app.NewEngine(cfg, ipcCli)
	go func() { _ = eng.Run(ctx) }()

	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.Path == video1 && s.DanmakuCount == 1
	})

	_, httpCli, secret := startTestRPCServer(t, eng, sockPath)
	sseCh := subscribeRPCSSE(t, ctx, httpCli, secret)

	// Record initial revision from /ext/v1/companion/state
	_, initState := doRPCJSON(t, httpCli, secret, http.MethodGet, "/ext/v1/companion/state", nil)
	rev0, _ := initState["revision"].(float64)

	// 1) Hotkey Shift+D (toggle_danmaku) MUST bump revision & notify Companion via state.changed!
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":1,"cmd":"toggle_danmaku"}`)
	fToggle := waitSSEFrame(t, sseCh, "toggle_danmaku state.changed", func(f sseFrame) bool {
		if f.Event != "state.changed" {
			return false
		}
		patch, _ := f.Data["patch"].(map[string]any)
		return patch["danmakuEnabled"] == false
	})
	rev1, _ := fToggle.Data["revision"].(float64)
	if rev1 <= rev0 {
		t.Fatalf("expected Shift+D to bump revision > %v, got %v", rev0, rev1)
	}

	// 2) Hotkey Alt+] (offset_plus) MUST bump revision & emit offsetSec=0.5!
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":2,"cmd":"offset_plus"}`)
	fPlus := waitSSEFrame(t, sseCh, "offset_plus state.changed", func(f sseFrame) bool {
		if f.Event != "state.changed" {
			return false
		}
		patch, _ := f.Data["patch"].(map[string]any)
		off, ok := patch["offsetSec"].(float64)
		return ok && off >= 0.49 && off <= 0.51
	})
	rev2, _ := fPlus.Data["revision"].(float64)
	if rev2 <= rev1 {
		t.Fatalf("expected Alt+] to bump revision > %v, got %v", rev1, rev2)
	}

	// 3) Hotkey Alt+[ (offset_minus) MUST bump revision & emit offsetSec=0.0!
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":3,"cmd":"offset_minus"}`)
	fMinus := waitSSEFrame(t, sseCh, "offset_minus state.changed", func(f sseFrame) bool {
		if f.Event != "state.changed" {
			return false
		}
		patch, _ := f.Data["patch"].(map[string]any)
		off, ok := patch["offsetSec"].(float64)
		return ok && off >= -0.01 && off <= 0.01
	})
	rev3, _ := fMinus.Data["revision"].(float64)
	if rev3 <= rev2 {
		t.Fatalf("expected Alt+[ to bump revision > %v, got %v", rev2, rev3)
	}

	// 4) Open Comments HUD on video1 -> sets user-data/uvu-hud-mode="comments"
	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":4,"cmd":"toggle_comments"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.HUDMode == "comments"
	})

	// 5) File switch to video2 MUST:
	//    (a) call setHudMode(HUDNone) so user-data/uvu-hud-mode="none" AND lastHudModeStr="none"
	//    (b) emit SSE state.changed (resetting danmakuCount=0, matchTitle="") + view.invalidated ["comments","reviews"]!
	mpvMock.mu.Lock()
	mpvMock.props["path"] = video2
	mpvMock.mu.Unlock()
	mpvMock.writeJSON(map[string]any{"event": "file-loaded"})

	fFileState := waitSSEFrame(t, sseCh, "file-switch state.changed", func(f sseFrame) bool {
		if f.Event != "state.changed" {
			return false
		}
		patch, _ := f.Data["patch"].(map[string]any)
		return patch["danmakuCount"] == float64(0) && patch["matchTitle"] == ""
	})
	rev4, _ := fFileState.Data["revision"].(float64)
	if rev4 <= rev3 {
		t.Fatalf("expected file switch to bump revision > %v, got %v", rev3, rev4)
	}
	waitSSEFrame(t, sseCh, "file-switch view.invalidated", func(f sseFrame) bool {
		if f.Event != "view.invalidated" {
			return false
		}
		raw, _ := json.Marshal(f.Data["viewIds"])
		return strings.Contains(string(raw), "comments") && strings.Contains(string(raw), "reviews")
	})

	// 6) Verify reopening Comments HUD on video2 ACTUALLY writes user-data/uvu-hud-mode="comments" again
	//    (which previously failed because onMediaLoaded forgot to update lastHudModeStr!).
	mpvMock.mu.Lock()
	historyBeforeReopen := len(mpvMock.setPropHistory)
	mpvMock.mu.Unlock()

	mpvMock.emitPropChange("user-data/uvu-cmd", `{"seq":5,"cmd":"toggle_comments"}`)
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.Path == video2 && s.HUDMode == "comments"
	})

	mpvMock.mu.Lock()
	afterHistory := append([]string(nil), mpvMock.setPropHistory[historyBeforeReopen:]...)
	curHudProp := mpvMock.props["user-data/uvu-hud-mode"]
	mpvMock.mu.Unlock()
	foundHudSet := false
	for _, entry := range afterHistory {
		if entry == "user-data/uvu-hud-mode=comments" {
			foundHudSet = true
			break
		}
	}
	if !foundHudSet || curHudProp != "comments" {
		t.Fatalf("expected setHudMode to resync user-data/uvu-hud-mode=comments after file switch; prop=%v history=%v", curHudProp, afterHistory)
	}
}

func TestPhase2ConcurrentLiveTuneSerialization(t *testing.T) {
	td := t.TempDir()
	sockPath := mockMpvSocketAddr(t, td, "tune.sock")
	_ = newMockMpvServer(t, sockPath, "")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ipcCli, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ipcCli.Close()

	cfg := config.DefaultConfig()
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.BangumiCommentsEnabled = false

	eng := app.NewEngine(cfg, ipcCli)
	go func() { _ = eng.Run(ctx) }()

	_, httpCli, secret := startTestRPCServer(t, eng, sockPath)

	// Launch 20 concurrent /tune requests with clientSeq 1..20 and distinct opacity values.
	// Serialized execution guarantees the highest clientSeq applied ALWAYS wins!
	const n = 20
	var wg sync.WaitGroup
	var maxAcceptedSeq atomic.Int64
	var lastAppliedOpacity [n + 1]float64
	for seq := 1; seq <= n; seq++ {
		lastAppliedOpacity[seq] = 0.20 + float64(seq)*0.03
	}

	startCh := make(chan struct{})
	for seq := 1; seq <= n; seq++ {
		wg.Add(1)
		go func(s int) {
			defer wg.Done()
			<-startCh
			st, resp := doRPCJSON(t, httpCli, secret, http.MethodPost, "/ext/v1/companion/tune", map[string]any{
				"clientSeq":      s,
				"danmakuOpacity": lastAppliedOpacity[s],
			})
			if st != http.StatusOK || resp["ok"] != true {
				t.Errorf("tune seq=%d failed: status=%d resp=%+v", s, st, resp)
				return
			}
			if stale, _ := resp["stale"].(bool); !stale {
				for {
					cur := maxAcceptedSeq.Load()
					if int64(s) <= cur || maxAcceptedSeq.CompareAndSwap(cur, int64(s)) {
						break
					}
				}
			}
		}(seq)
	}
	close(startCh)
	wg.Wait()

	// Final state MUST match the highest non-stale clientSeq (which must be n=20).
	if gotMax := maxAcceptedSeq.Load(); gotMax != n {
		t.Fatalf("expected max accepted clientSeq=%d, got %d", n, gotMax)
	}
	snap, err := eng.SnapshotLiveState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantOp := lastAppliedOpacity[n]
	if diff := snap.Config.DanmakuOpacity - wantOp; diff < -0.0001 || diff > 0.0001 {
		t.Fatalf("concurrent /tune applied out of order: want opacity=%.3f (seq=%d), got %.3f", wantOp, n, snap.Config.DanmakuOpacity)
	}

	// Explicit stale clientSeq < lastSeq MUST return stale=true and NOT overwrite state.
	stStale, bodyStale := doRPCJSON(t, httpCli, secret, http.MethodPost, "/ext/v1/companion/tune", map[string]any{
		"clientSeq":      5,
		"danmakuOpacity": 0.11,
	})
	if stStale != http.StatusOK || bodyStale["stale"] != true {
		t.Fatalf("expected stale=true for clientSeq=5, got status=%d body=%+v", stStale, bodyStale)
	}
	snap2, err := eng.SnapshotLiveState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diff := snap2.Config.DanmakuOpacity - wantOp; diff < -0.0001 || diff > 0.0001 {
		t.Fatalf("stale clientSeq overwrote opacity: want %.3f got %.3f", wantOp, snap2.Config.DanmakuOpacity)
	}
}

func TestPhase2ReloadConfigPreservesCLICacheDirOverride(t *testing.T) {
	td := t.TempDir()
	cliCacheDir := filepath.Join(td, "cli-cache")
	diskCacheDir := filepath.Join(td, "disk-cache")
	cfgPath := filepath.Join(td, "uvu_plugin.json")

	// Case 1: uvu_plugin.json specifies a different cacheDir; CLI CacheDirOverride MUST win across reload.
	cfg := config.DefaultConfig()
	cfg.CacheDir = cliCacheDir
	cfg.CacheDirOverride = cliCacheDir
	eng := app.NewOfflineEngine(cfg)

	if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf(`{"danmakuFontSize":46,"cacheDir":%q}`, diskCacheDir)), 0o600); err != nil {
		t.Fatal(err)
	}
	snap1, err := eng.ReloadConfigFromFile(context.Background(), cfgPath)
	if err != nil {
		t.Fatalf("ReloadConfigFromFile failed: %v", err)
	}
	if snap1.Config.CacheDir != cliCacheDir {
		t.Fatalf("CLI --cache-dir override lost on reload (explicit disk cacheDir): want %q got %q", cliCacheDir, snap1.Config.CacheDir)
	}
	if snap1.Config.DanmakuFontSize != 46 {
		t.Fatalf("expected reloaded font size 46, got %v", snap1.Config.DanmakuFontSize)
	}

	// Case 2: uvu_plugin.json omits cacheDir completely; CLI CacheDirOverride MUST STILL win (not OS default!).
	if wErr := os.WriteFile(cfgPath, []byte(`{"danmakuFontSize":50}`), 0o600); wErr != nil {
		t.Fatal(wErr)
	}
	snap2, err := eng.ReloadConfigFromFile(context.Background(), cfgPath)
	if err != nil {
		t.Fatalf("second ReloadConfigFromFile failed: %v", err)
	}
	if snap2.Config.CacheDir != cliCacheDir {
		t.Fatalf("CLI --cache-dir override lost on reload (omitted cacheDir): want %q got %q", cliCacheDir, snap2.Config.CacheDir)
	}
}

func TestPhase2BangumiGatewayCustomOfficialURLAndEpisodesTimeoutCircuitBreaker(t *testing.T) {
	t.Run("GatewayStaysEnabledWithCustomOfficialBaseURL", func(t *testing.T) {
		bangumi.ResetSharedGatewayGateForTest(nil)
		defer bangumi.ResetSharedGatewayGateForTest(nil)

		var gwHits, officialHits atomic.Int32
		var gwKey atomic.Value
		gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gwHits.Add(1)
			gwKey.Store(r.Header.Get("X-API-Key"))
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v0/subjects/400602":
				_, _ = w.Write([]byte(`{"id":400602,"type":2,"name":"Frieren","name_cn":"葬送的芙莉莲"}`))
			case "/v0/episodes":
				_, _ = w.Write([]byte(`{"data":[{"id":1670640,"subject_id":400602,"type":0,"ep":1,"sort":1,"name":"Ep1"}],"total":1}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer gwSrv.Close()

		customOfficialSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			officialHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}))
		defer customOfficialSrv.Close()

		cfg := config.DefaultConfig()
		cfg.BangumiSourcePreset = "GATEWAY"
		cfg.BangumiGatewayURL = gwSrv.URL
		cfg.BangumiGatewayAPIKey = "custom-gw-key"
		// Non-default BangumiOfficialBaseURL MUST NOT disable GATEWAY mode!
		cfg.BangumiOfficialBaseURL = customOfficialSrv.URL
		cfg.BangumiNextBaseURL = customOfficialSrv.URL + "/p1"
		cfg.DanmakuAllowInsecureHTTP = true

		cat := bangumi.NewHTTPCatalog(cfg)
		subj, err := cat.GetSubject(context.Background(), 400602)
		if err != nil || subj == nil || subj.SubjectID != 400602 {
			t.Fatalf("HTTPCatalog GATEWAY failed with custom official URL: subj=%+v err=%v", subj, err)
		}
		cc := bangumi.NewHTTPCommentClient(cfg)
		eps, err := cc.ResolveEpisodes(context.Background(), 400602)
		if err != nil || len(eps) != 1 || eps[0].ID != 1670640 {
			t.Fatalf("HTTPCommentClient GATEWAY failed with custom official URL: eps=%+v err=%v", eps, err)
		}
		if gwHits.Load() != 2 || officialHits.Load() != 0 {
			t.Fatalf("expected both calls to route through GATEWAY (gw=2, official=0), got gw=%d official=%d", gwHits.Load(), officialHits.Load())
		}
		if k, _ := gwKey.Load().(string); k != "custom-gw-key" {
			t.Fatalf("expected X-API-Key=custom-gw-key on GATEWAY, got %q", k)
		}
	})

	t.Run("EpisodesTimeoutTripsGatewayCircuitBreaker", func(t *testing.T) {
		now := time.Unix(1700000000, 0)
		bangumi.ResetSharedGatewayGateForTest(func() time.Time { return now })
		defer bangumi.ResetSharedGatewayGateForTest(nil)

		var gwHits, officialHits atomic.Int32
		hangingGwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gwHits.Add(1)
			// Hang until client's primaryCap ctx times out
			<-r.Context().Done()
		}))
		defer hangingGwSrv.Close()

		officialSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			officialHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			sidNum, _ := strconv.Atoi(r.URL.Query().Get("subject_id"))
			_, _ = fmt.Fprintf(w, `{"data":[{"id":5001,"subject_id":%d,"type":0,"ep":1,"sort":1,"name":"Ep1"}],"total":1}`, sidNum)
		}))
		defer officialSrv.Close()

		cfg := config.DefaultConfig()
		cfg.BangumiSourcePreset = "GATEWAY"
		cfg.BangumiGatewayURL = hangingGwSrv.URL
		cfg.BangumiOfficialBaseURL = officialSrv.URL
		cfg.BangumiNextBaseURL = officialSrv.URL + "/p1"
		cfg.DanmakuAllowInsecureHTTP = true

		cc := bangumi.NewHTTPCommentClient(cfg)
		cc.SetEpisodesPrimaryTimeoutForTest(60 * time.Millisecond)

		// Timeout #1: fails over to official, records failure #1 (circuit threshold is 2)
		eps1, err := cc.ResolveEpisodes(context.Background(), 1001)
		if err != nil || len(eps1) != 1 {
			t.Fatalf("first ResolveEpisodes failed: eps=%+v err=%v", eps1, err)
		}
		if bangumi.SharedGatewayGate().IsGatewayCircuitOpen() {
			t.Fatal("circuit should not open after only 1 timeout")
		}

		// Advance past 275ms pacing interval and trigger Timeout #2 -> MUST trip 5-min circuit breaker!
		now = now.Add(time.Second)
		eps2, err := cc.ResolveEpisodes(context.Background(), 1002)
		if err != nil || len(eps2) != 1 {
			t.Fatalf("second ResolveEpisodes failed: eps=%+v err=%v", eps2, err)
		}
		if !bangumi.SharedGatewayGate().IsGatewayCircuitOpen() {
			t.Fatal("expected 2 consecutive /v0/episodes timeouts to trip the 5-minute gateway circuit breaker")
		}

		// Call #3: circuit is open -> MUST bypass hanging gateway immediately!
		now = now.Add(time.Second)
		eps3, err := cc.ResolveEpisodes(context.Background(), 1003)
		if err != nil || len(eps3) != 1 {
			t.Fatalf("third ResolveEpisodes failed: eps=%+v err=%v", eps3, err)
		}
		if gwHits.Load() != 2 {
			t.Fatalf("expected open circuit breaker to bypass hanging gateway (gwHits=2), got %d", gwHits.Load())
		}
		if officialHits.Load() != 3 {
			t.Fatalf("expected all 3 calls to succeed via official fallback (officialHits=3), got %d", officialHits.Load())
		}
	})
}

func TestPhase2DandanBgmCacheDuplicateEvictionAndDiskCacheConcurrency(t *testing.T) {
	t.Run("BgmCacheRefreshDoesNotDuplicateOrEvictFreshEntry", func(t *testing.T) {
		var mu sync.Mutex
		hitsByID := make(map[int64]int)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			idStr := strings.TrimPrefix(r.URL.Path, "/api/v2/bangumi/")
			id, err := strconv.ParseInt(idStr, 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			mu.Lock()
			hitsByID[id]++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"bangumi":{"animeId":%d,"animeTitle":"Anime #%d","episodes":[]}}`, id, id)
		}))
		defer srv.Close()

		cfg := config.DefaultConfig()
		cfg.DandanplayUseProxy = false
		cfg.DandanplayBaseURL = srv.URL
		cfg.DanmakuAllowInsecureHTTP = true

		now := time.Unix(1700000000, 0)
		cli := dandan.NewClient(cfg)
		cli.SetNowFuncForTest(func() time.Time { return now })

		ctx := context.Background()
		// 1) Fill all 64 cache slots with anime IDs 1..64.
		// Insert ID 1 at t=0, and IDs 2..64 at t=+2m so ID 1 expires first while 2..64 are still valid.
		if _, err := cli.Bangumi(ctx, 1); err != nil {
			t.Fatal(err)
		}
		now = now.Add(2 * time.Minute)
		for id := int64(2); id <= 64; id++ {
			if _, err := cli.Bangumi(ctx, id); err != nil {
				t.Fatalf("Bangumi(%d) failed: %v", id, err)
			}
		}

		// 2) Advance to t=+11m: ID 1 has expired (>10m), while IDs 2..64 are still live (<10m).
		//    Refresh ID 1 -> old key 1 must be removed from bgmOrder and re-appended at tail!
		now = now.Add(9 * time.Minute)
		if _, err := cli.Bangumi(ctx, 1); err != nil {
			t.Fatal(err)
		}

		// 3) Insert ID 65 -> cache is at 64 capacity, so oldest (ID 2) is evicted, NOT freshly refreshed ID 1!
		if _, err := cli.Bangumi(ctx, 65); err != nil {
			t.Fatal(err)
		}

		// 4) Query ID 1 again -> MUST be a cache hit (total HTTP hits for ID 1 == 2, NOT 3!).
		if _, err := cli.Bangumi(ctx, 1); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		hits1 := hitsByID[1]
		mu.Unlock()
		if hits1 != 2 {
			t.Fatalf("expected freshly refreshed animeId=1 to stay cached after inserting #65 (hits=2), got %d", hits1)
		}
	})

	t.Run("DiskCacheAndLocalCacheConcurrentAtomicReplace", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"count":1,"comments":[{"cid":1,"p":"1.0,1,16777215","m":"并发测试弹幕"}]}`))
		}))
		defer srv.Close()

		cacheDir := t.TempDir()
		cfg := config.DefaultConfig()
		cfg.CacheDir = cacheDir
		cfg.DanmakuDiskCacheEnabled = true
		cfg.DandanplayUseProxy = false
		cfg.DandanplayBaseURL = srv.URL
		cfg.DanmakuAllowInsecureHTTP = true

		cli := dandan.NewClient(cfg)
		lc := bangumi.NewLocalCache(cacheDir)

		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				for j := 0; j < 10; j++ {
					if j%2 == 0 {
						if _, err := cli.CommentsFresh(context.Background(), 7001, true); err != nil {
							t.Errorf("worker %d CommentsFresh: %v", worker, err)
						}
					} else {
						if _, err := cli.Comments(context.Background(), 7001, true); err != nil {
							t.Errorf("worker %d Comments: %v", worker, err)
						}
					}
					lc.SaveAttribution(fmt.Sprintf("k-%d-%d", worker, j), int64(100+worker), "测试番", false)
					_, _ = lc.LoadAttribution(fmt.Sprintf("k-%d-%d", worker, j))
				}
			}(i)
		}
		wg.Wait()

		// Verify zero leftover .tmp* files in cacheDir and danmaku_cache/
		for _, dir := range []string{cacheDir, filepath.Join(cacheDir, "danmaku_cache")} {
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("ReadDir(%s): %v", dir, err)
			}
			for _, de := range entries {
				if strings.Contains(de.Name(), ".tmp") {
					t.Fatalf("leftover temp file in %s: %s", dir, de.Name())
				}
			}
		}
	})
}

func TestPhase2OnlineMpvConfigDirDerivationAndLuaChecks(t *testing.T) {
	// 1) Verify uvu_plugin.lua has on_update hot-reload callback AND passes ~~/script-opts/uvu_plugin.json unconditionally.
	luaBytes, err := os.ReadFile("../uvu_plugin.lua")
	if err != nil {
		t.Fatal(err)
	}
	luaText := string(luaBytes)
	if !strings.Contains(luaText, `options.read_options(opts, "uvu_plugin", on_options_updated)`) {
		t.Fatal("uvu_plugin.lua missing on_update callback in options.read_options")
	}
	if strings.Contains(luaText, `file_exists(expanded)`) && strings.Contains(luaText, `~~/script-opts/uvu_plugin.json`) {
		// Verify specifically resolve_default_config_path no longer gates on file_exists(expanded).
		idx := strings.Index(luaText, `~~/script-opts/uvu_plugin.json`)
		snippet := luaText[idx:min(len(luaText), idx+200)]
		if strings.Contains(snippet, `file_exists(expanded)`) {
			t.Fatalf("uvu_plugin.lua still gates ~~/script-opts/uvu_plugin.json on file_exists:\n%s", snippet)
		}
	}

	// 2) Verify compiled uvu-anime binary in ONLINE mode derives <mpv-config-dir>/script-opts/uvu_plugin.json
	//    when --config is omitted, and never silently loads global config dir!
	binPath := buildTestUvuAnimeBinary(t)

	decoyGlobalRoot := t.TempDir()
	decoyCfgPath := filepath.Join(decoyGlobalRoot, "mpv", "script-opts", "uvu_plugin.json")
	if err := os.MkdirAll(filepath.Dir(decoyCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(decoyCfgPath, []byte(`{"danmakuFontSize":18}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runOnlineSchemaCheck := func(t *testing.T, mpvCfgDir string, wantFontSize float64) {
		t.Helper()
		rtDir := newShortRuntimeDir(t)
		sockPath := mockMpvSocketAddr(t, rtDir, "online.sock")
		_ = newMockMpvServer(t, sockPath, "")

		cmd := exec.Command(binPath,
			"--socket", sockPath,
			"--parent-pid", strconv.Itoa(os.Getpid()),
			"--mpv-config-dir", mpvCfgDir,
			"--runtime-dir", rtDir,
			"--cache-dir", filepath.Join(rtDir, "cache"),
		)
		// Strip UVU_PLUGIN_CONFIG and redirect OS config root to decoyGlobalRoot
		var env []string
		for _, kv := range os.Environ() {
			key := strings.ToUpper(strings.SplitN(kv, "=", 2)[0])
			if key == "UVU_PLUGIN_CONFIG" || key == "APPDATA" || key == "XDG_CONFIG_HOME" || key == "HOME" {
				continue
			}
			env = append(env, kv)
		}
		env = append(env,
			"APPDATA="+decoyGlobalRoot,
			"XDG_CONFIG_HOME="+decoyGlobalRoot,
			"HOME="+decoyGlobalRoot,
		)
		cmd.Env = env
		var stderrBuf syncBuffer
		cmd.Stderr = &stderrBuf
		if err := cmd.Start(); err != nil {
			t.Fatalf("start online uvu-anime: %v", err)
		}
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			<-done
		})

		// Wait for online daemon to register in rtDir/instances/*.json
		var rec runtimehub.InstanceRecord
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			recs, _ := runtimehub.ListRawRecords(rtDir)
			if len(recs) > 0 {
				rec = recs[0]
				break
			}
			select {
			case <-done:
				t.Fatalf("online uvu-anime exited early; stderr:\n%s", stderrBuf.String())
			case <-time.After(30 * time.Millisecond):
			}
		}
		if rec.InstanceID == "" {
			t.Fatalf("online uvu-anime did not register in %s; stderr:\n%s", rtDir, stderrBuf.String())
		}

		cli := runtimehub.NewRPCClient(rec, 5*time.Second)
		defer cli.CloseIdleConnections()
		req, _ := http.NewRequest(http.MethodGet, runtimehub.RPCBaseURL(rec)+"/ext/v1/admin/schema", nil)
		req.Header.Set("Authorization", "Bearer "+rec.RPCSecret)
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("GET /ext/v1/admin/schema failed: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		var body struct {
			Values map[string]any `json:"values"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode schema: %v", err)
		}
		if got := body.Values["danmakuFontSize"]; got != wantFontSize {
			t.Fatalf("online --mpv-config-dir font size mismatch: want %v, got %v (decoy was 18)", wantFontSize, got)
		}
	}

	// Subcase A: Portable dir has its own uvu_plugin.json -> MUST load 52 (not decoy 18).
	portableWithCfg := t.TempDir()
	portableCfgFile := filepath.Join(portableWithCfg, "script-opts", "uvu_plugin.json")
	if err := os.MkdirAll(filepath.Dir(portableCfgFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(portableCfgFile, []byte(`{"danmakuFontSize":52}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runOnlineSchemaCheck(t, portableWithCfg, 52)

	// Subcase B: Portable dir has NO uvu_plugin.json -> MUST use default 38 (NEVER fall back to decoy 18!).
	portableEmpty := t.TempDir()
	runOnlineSchemaCheck(t, portableEmpty, 38)
}
