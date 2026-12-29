package main_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/rpc"
)

func doCompanionRPC(
	t *testing.T,
	cli *http.Client,
	secret, locale, method, path string,
	body any,
) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	switch v := body.(type) {
	case nil:
	case string:
		buf.WriteString(v)
	default:
		if err := json.NewEncoder(&buf).Encode(v); err != nil {
			t.Fatalf("encode request body: %v", err)
		}
	}
	req, err := http.NewRequest(method, "http://unix"+path, &buf)
	if err != nil {
		t.Fatalf("NewRequest %s %s: %v", method, path, err)
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	if locale != "" {
		req.Header.Set("X-Mpvhub-Locale", locale)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func newCompanionMockUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/match":
			_, _ = w.Write([]byte(`{"isMatched":false,"matches":[]}`))
		case "/api/v2/search/anime":
			kw := strings.ToLower(r.URL.Query().Get("keyword"))
			switch {
			case strings.Contains(kw, "fail"):
				http.Error(w, "upstream down", http.StatusInternalServerError)
			case strings.Contains(kw, "empty"):
				_, _ = w.Write([]byte(`{"animes":[]}`))
			default:
				_, _ = w.Write([]byte(`{"animes":[{"animeId":200,"animeTitle":"测试动画A","type":"tvseries"}]}`))
			}
		case "/api/v2/bangumi/200":
			_, _ = w.Write([]byte(`{"bangumi":{"animeId":200,"animeTitle":"测试动画A","episodes":[{"episodeId":9001,"episodeNumber":"1","episodeTitle":"第1话"},{"episodeId":9002,"episodeNumber":"2","episodeTitle":"第2话"}]}}`))
		case "/api/v2/bangumi/201":
			_, _ = w.Write([]byte(`{"bangumi":{"animeId":201,"animeTitle":"空番剧","episodes":[]}}`))
		case "/api/v2/bangumi/500":
			http.Error(w, "bangumi error", http.StatusInternalServerError)
		case "/api/v2/comment/9002":
			_, _ = w.Write([]byte(`{"count":2,"comments":[{"cid":1,"p":"1.0,1,16777215,[BiliBili]u1","m":"弹幕1"},{"cid":2,"p":"2.5,5,16776960,[Dandan]u2","m":"弹幕2"}]}`))
		case "/v0/search/subjects":
			var req struct {
				Keyword string `json:"keyword"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			kw := strings.ToLower(req.Keyword)
			switch {
			case strings.Contains(kw, "fail"):
				http.Error(w, "bgm search down", http.StatusInternalServerError)
			case strings.Contains(kw, "empty"):
				_, _ = w.Write([]byte(`{"data":[]}`))
			default:
				_, _ = w.Write([]byte(`{"data":[{"id":400602,"type":2,"name":"Sousou no Frieren","name_cn":"葬送的芙莉莲","date":"2023-09-29","total_episodes":12}]}`))
			}
		case "/v0/subjects/400602":
			_, _ = w.Write([]byte(`{"id":400602,"type":2,"name":"Sousou no Frieren","name_cn":"葬送的芙莉莲","date":"2023-09-29","total_episodes":12}`))
		case "/v0/episodes":
			_, _ = w.Write([]byte(`{"data":[{"id":1670640,"subject_id":400602,"type":0,"ep":1,"sort":1,"name":"The Journey's End","name_cn":"冒险的终点"}],"total":1}`))
		case "/p1/episodes/1670640/comments":
			_, _ = w.Write([]byte(`[
				{"id":101,"mainID":1670640,"createdAt":1700000100,"content":"默认第一条 [b]加粗[/b]","user":{"id":1,"nickname":"Alice"},"reactions":[{"users":[1]}]},
				{"id":102,"mainID":1670640,"createdAt":1700000200,"content":"最热门评论 [mask]隐藏剧透[/mask]","user":{"id":2,"nickname":"Bob"},"reactions":[{"users":[1,2,3,4,5]}],"replies":[{"id":201,"mainID":1670640,"createdAt":1700000250,"content":"附议 (bgm38)","user":{"id":3,"nickname":"Carol"}}]},
				{"id":103,"mainID":1670640,"createdAt":1700000900,"content":"最新发布评论","user":{"id":4,"nickname":"Dave"}}
			]`))
		case "/p1/subjects/400602/reviews":
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			const total = 22
			limit := 20
			items := make([]map[string]any, 0, limit)
			for i := offset; i < total && len(items) < limit; i++ {
				id := int64(8801 + i)
				items = append(items, map[string]any{
					"id":   id,
					"user": map[string]any{"id": i + 1, "nickname": fmt.Sprintf("Reviewer%d", i+1)},
					"entry": map[string]any{
						"id":        id,
						"uid":       i + 1,
						"title":     fmt.Sprintf("Review #%d", i+1),
						"summary":   fmt.Sprintf("Summary #%d", i+1),
						"replies":   i + 1,
						"updatedAt": int64(1700000000 + i*60),
					},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": items, "total": total})
		case "/p1/blogs/8801":
			bb := strings.Join([]string{
				"[b]bold[/b] [i]italic[/i] [u]under[/u] [s]strike[/s] [quote]quoted[/quote]",
				"[mask]hidden spoiler[/mask] [color=red]crimson[/color] [size=40]big[/size] [size=8]tiny[/size]",
				"(bgm38) [url=https://bgm.tv/subject/400602]BGM[/url]",
				"[img]https://lain.bgm.tv/pic/a.jpg[/img] [img]javascript:alert(1)[/img]",
			}, " ")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      8801,
				"uid":     1,
				"user":    map[string]any{"id": 1, "nickname": "Reviewer1"},
				"title":   "Deep Dive Review",
				"content": bb,
			})
		case "/p1/blogs/8801/comments":
			_, _ = w.Write([]byte(`[{"id":301,"creatorID":9,"createdAt":1700001000,"content":"[mask]reply spoiler[/mask]","user":{"id":9,"nickname":"Eve"}}]`))
		case "/p1/blogs/9999":
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func startCompanionTestHarness(
	t *testing.T,
	upstreamURL, videoPath string,
	mutateCfg func(*config.Config),
) (*rpc.RPCServer, *http.Client, string, *mockMpvServer, context.Context) {
	t.Helper()
	td := t.TempDir()
	sockPath := mockMpvSocketAddr(t, td, "comp.sock")
	mpvMock := newMockMpvServer(t, sockPath, videoPath)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ipcCli, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		t.Fatalf("mpvipc.Connect: %v", err)
	}
	t.Cleanup(func() { ipcCli.Close() })

	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.DandanplayUseProxy = false
	cfg.DandanplayBaseURL = upstreamURL
	cfg.BangumiSourcePreset = "OFFICIAL"
	cfg.BangumiOfficialBaseURL = upstreamURL
	cfg.BangumiNextBaseURL = upstreamURL + "/p1"
	cfg.DanmakuAllowInsecureHTTP = true
	cfg.BangumiCommentsEnabled = false
	if mutateCfg != nil {
		mutateCfg(&cfg)
	}

	eng := app.NewEngine(cfg, ipcCli)
	go func() { _ = eng.Run(ctx) }()

	if videoPath != "" {
		_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool { return s.Path == videoPath })
	} else {
		_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool { return s.Path == "" })
	}

	srv, cli, secret := startTestRPCServer(t, eng, sockPath)
	return srv, cli, secret, mpvMock, ctx
}

func TestCompanionManifestHealthAuthAndMethods(t *testing.T) {
	upstream := newCompanionMockUpstream(t)
	_, cli, secret, _, _ := startCompanionTestHarness(t, upstream.URL, "", nil)

	// 1) Auth rejection (401) for missing or wrong bearer token across endpoints.
	for _, tc := range []struct {
		method, path, tok string
	}{
		{http.MethodGet, "/ext/v1/health", ""},
		{http.MethodGet, "/ext/v1/companion/manifest", "wrong-secret"},
		{http.MethodGet, "/ext/v1/companion/state", ""},
		{http.MethodPost, "/ext/v1/companion/tune", "bad"},
		{http.MethodPost, "/ext/v1/companion/action", ""},
		{http.MethodGet, "/ext/v1/companion/comments", ""},
		{http.MethodGet, "/ext/v1/companion/reviews", ""},
		{http.MethodGet, "/ext/v1/companion/review-detail?id=1", ""},
		{http.MethodGet, "/ext/v1/companion/browse?target=bangumi&q=x", ""},
		{http.MethodPost, "/ext/v1/companion/select", ""},
		{http.MethodGet, "/ext/v1/events", "invalid"},
	} {
		st, body := doCompanionRPC(t, cli, tc.tok, "en", tc.method, tc.path, nil)
		if st != http.StatusUnauthorized || body["code"] != "unauthorized" {
			t.Fatalf("%s %s (tok=%q): expected 401 unauthorized, got %d %+v", tc.method, tc.path, tc.tok, st, body)
		}
	}

	// 2) Method rejection (405) on GET-only and POST-only routes.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/ext/v1/health"},
		{http.MethodPost, "/ext/v1/companion/manifest"},
		{http.MethodPost, "/ext/v1/companion/state"},
		{http.MethodPost, "/ext/v1/companion/browse"},
		{http.MethodPost, "/ext/v1/events"},
		{http.MethodGet, "/ext/v1/companion/tune"},
		{http.MethodGet, "/ext/v1/companion/action"},
		{http.MethodGet, "/ext/v1/companion/select"},
		{http.MethodGet, "/ext/v1/admin/tune"},
		{http.MethodGet, "/ext/v1/admin/action"},
		{http.MethodGet, "/ext/v1/admin/validate"},
		{http.MethodGet, "/ext/v1/admin/reload"},
	} {
		st, body := doCompanionRPC(t, cli, secret, "en", tc.method, tc.path, nil)
		if st != http.StatusMethodNotAllowed || body["code"] != "method_not_allowed" {
			t.Fatalf("%s %s: expected 405 method_not_allowed, got %d %+v", tc.method, tc.path, st, body)
		}
	}

	// 3) GET & HEAD /ext/v1/health -> displayNameL10n, capabilities, allowedCompanionRoutes.
	stHead, _ := doCompanionRPC(t, cli, secret, "en", http.MethodHead, "/ext/v1/health", nil)
	if stHead != http.StatusOK {
		t.Fatalf("HEAD /ext/v1/health expected 200, got %d", stHead)
	}
	stHealth, health := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/health", nil)
	if stHealth != http.StatusOK || health["ok"] != true {
		t.Fatalf("GET /ext/v1/health failed: %d %+v", stHealth, health)
	}
	exts, _ := health["extensions"].([]any)
	if len(exts) != 1 {
		t.Fatalf("expected 1 extension decl, got %+v", health["extensions"])
	}
	decl, _ := exts[0].(map[string]any)
	l10n, _ := decl["displayNameL10n"].(map[string]any)
	if l10n["en"] != rpc.DisplayNameEN || l10n["zh-CN"] != rpc.DisplayNameZH {
		t.Fatalf("unexpected displayNameL10n: %+v", l10n)
	}
	allowed, _ := decl["allowedCompanionRoutes"].([]any)
	if len(allowed) != 5 {
		t.Fatalf("expected 5 allowedCompanionRoutes, got %+v", allowed)
	}

	// 4) GET /ext/v1/companion/manifest in EN and ZH.
	for _, tc := range []struct {
		locale   string
		wantName string
		wantHide string
		wantTab0 string
	}{
		{"en", rpc.DisplayNameEN, "Hide", "Comments"},
		{"zh-CN", rpc.DisplayNameZH, "关弹", "单集评论"},
	} {
		st, mf := doCompanionRPC(t, cli, secret, tc.locale, http.MethodGet, "/ext/v1/companion/manifest", nil)
		if st != http.StatusOK {
			t.Fatalf("manifest (%s) status=%d body=%+v", tc.locale, st, mf)
		}
		if mf["displayName"] != tc.wantName || mf["pluginId"] != rpc.PluginID {
			t.Fatalf("manifest (%s) header mismatch: %+v", tc.locale, mf)
		}
		qas, _ := mf["quickActions"].([]any)
		if len(qas) != 1 || qas[0].(map[string]any)["onLabel"] != tc.wantHide {
			t.Fatalf("manifest (%s) quickActions mismatch: %+v", tc.locale, qas)
		}
		tabs, _ := mf["tabs"].([]any)
		if len(tabs) != 4 {
			t.Fatalf("manifest (%s) expected 4 tabs, got %d", tc.locale, len(tabs))
		}
		tab0 := tabs[0].(map[string]any)
		if tab0["id"] != "comments" || tab0["label"] != tc.wantTab0 {
			t.Fatalf("manifest (%s) tab0 mismatch: %+v", tc.locale, tab0)
		}
		tuneTab := tabs[3].(map[string]any)
		if tuneTab["primitive"] != "controls" || len(tuneTab["sliders"].([]any)) != 2 || len(tuneTab["steppers"].([]any)) != 1 {
			t.Fatalf("manifest (%s) tune controls mismatch: %+v", tc.locale, tuneTab)
		}
	}
}

func TestCompanionStateTuneActionsAndAdminRPC(t *testing.T) {
	upstream := newCompanionMockUpstream(t)
	td := t.TempDir()
	videoPath := filepath.Join(td, "Sample Unmatched.mkv")
	if err := os.WriteFile(videoPath, []byte("sample-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(td, "uvu_plugin.json")
	if err := os.WriteFile(cfgFile, []byte(`{"danmakuOpacity":0.55,"danmakuFontSize":44}`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, cli, secret, _, ctx := startCompanionTestHarness(t, upstream.URL, videoPath, nil)
	sseCh := subscribeRPCSSE(t, ctx, cli, secret)

	// 1) Initial unmatched GET /ext/v1/companion/state.
	st, stBody := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/companion/state", nil)
	if st != http.StatusOK {
		t.Fatalf("state status=%d body=%+v", st, stBody)
	}
	initRev, _ := stBody["revision"].(float64)
	extSt, _ := stBody["state"].(map[string]any)
	if initRev < 1 || extSt["danmakuEnabled"] != true || extSt["matchTitle"] != "" || extSt["bangumiSubjectId"] != nil {
		t.Fatalf("unexpected initial unmatched state: rev=%v state=%+v", initRev, extSt)
	}

	// 2) POST /ext/v1/companion/tune: bad JSON, bounds clamping, stale clientSeq rejection, and /admin/tune.
	if st, body := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/tune", "{broken"); st != http.StatusBadRequest || body["code"] != "invalid_json" {
		t.Fatalf("expected 400 invalid_json on bad tune JSON, got %d %+v", st, body)
	}
	stTune, tuneRes := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/tune", map[string]any{
		"clientSeq": 5, "danmakuOpacity": 9.9, "danmakuFontSize": 2, "danmakuOffsetSec": 999.0,
	})
	if stTune != http.StatusOK || tuneRes["ok"] != true || tuneRes["stale"] != false || tuneRes["clientSeq"] != float64(5) {
		t.Fatalf("valid tune failed: %d %+v", stTune, tuneRes)
	}
	tunedSt := tuneRes["state"].(map[string]any)
	if tunedSt["danmakuOpacity"] != float64(1.0) || tunedSt["danmakuFontSize"] != float64(12) || tunedSt["offsetSec"] != float64(60) {
		t.Fatalf("expected clamped bounds (opacity=1, fontSize=12, offset=60), got %+v", tunedSt)
	}
	waitSSEFrame(t, sseCh, "tune state.changed", func(f sseFrame) bool {
		p, _ := f.Data["patch"].(map[string]any)
		return f.Event == "state.changed" && p["danmakuOpacity"] == float64(1.0) && p["danmakuFontSize"] == float64(12)
	})
	stStale, staleRes := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/tune", map[string]any{"clientSeq": 3, "danmakuOpacity": 0.2})
	if stStale != http.StatusOK || staleRes["stale"] != true || staleRes["clientSeq"] != float64(5) || staleRes["state"].(map[string]any)["danmakuOpacity"] != float64(1.0) {
		t.Fatalf("expected stale=true rejection without mutating opacity, got %d %+v", stStale, staleRes)
	}
	if st, res := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/admin/tune", map[string]any{"clientSeq": 6, "danmakuOpacity": 0.65}); st != http.StatusOK || res["stale"] != false || res["state"].(map[string]any)["danmakuOpacity"] != float64(0.65) {
		t.Fatalf("POST /ext/v1/admin/tune failed: %d %+v", st, res)
	}

	// 3) POST /ext/v1/companion/action: invalid JSON, toggle_danmaku, offset_delta, unknown action 400.
	if st, _ := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/action", "{not-json"); st != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid action JSON, got %d", st)
	}
	stTogOff, togOff := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/action", map[string]any{"actionId": "toggle_danmaku"})
	if stTogOff != http.StatusOK || togOff["ok"] != true || togOff["state"].(map[string]any)["danmakuEnabled"] != false || !strings.Contains(fmt.Sprint(togOff["message"]), "disabled") {
		t.Fatalf("toggle_danmaku off failed: %d %+v", stTogOff, togOff)
	}
	if st, res := doCompanionRPC(t, cli, secret, "zh-CN", http.MethodPost, "/ext/v1/companion/action", map[string]any{"actionId": "toggle_danmaku"}); st != http.StatusOK || res["state"].(map[string]any)["danmakuEnabled"] != true {
		t.Fatalf("toggle_danmaku on failed: %d %+v", st, res)
	}
	if st, res := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/action", map[string]any{"actionId": "offset_delta", "value": -2.5}); st != http.StatusOK || res["state"].(map[string]any)["offsetSec"] != float64(57.5) {
		t.Fatalf("offset_delta failed: %d %+v", st, res)
	}
	if st, res := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/action", map[string]any{"actionId": "no_such_action"}); st != http.StatusBadRequest || res["code"] != "action_failed" {
		t.Fatalf("expected 400 action_failed for unknown action, got %d %+v", st, res)
	}

	// 4) Admin RPC endpoints: /validate, /action (clear_cache -> SSE view.invalidated), /reload -> SSE schema.invalidated.
	if st, _ := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/admin/validate", "{"); st != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed validate JSON, got %d", st)
	}
	if st, res := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/admin/validate", map[string]any{"values": map[string]any{"danmakuOpacity": 4.2}}); st != http.StatusBadRequest || res["valid"] != false {
		t.Fatalf("expected 400 invalid validate response, got %d %+v", st, res)
	}
	if st, res := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/admin/validate", map[string]any{"values": map[string]any{"danmakuOpacity": 0.75}}); st != http.StatusOK || res["valid"] != true {
		t.Fatalf("expected 200 valid validate response, got %d %+v", st, res)
	}
	if st, _ := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/admin/action", "{"); st != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad admin action JSON, got %d", st)
	}
	if st, res := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/admin/action", map[string]any{"actionId": "clear_cache"}); st != http.StatusOK || res["ok"] != true {
		t.Fatalf("clear_cache admin action failed: %d %+v", st, res)
	}
	waitSSEFrame(t, sseCh, "clear_cache view.invalidated", func(f sseFrame) bool { return f.Event == "view.invalidated" })
	if st, res := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/admin/reload", map[string]any{"configPath": cfgFile}); st != http.StatusOK || res["ok"] != true || res["state"].(map[string]any)["danmakuOpacity"] != float64(0.55) {
		t.Fatalf("POST /ext/v1/admin/reload failed: %d %+v", st, res)
	}
	waitSSEFrame(t, sseCh, "reload schema.invalidated", func(f sseFrame) bool { return f.Event == "schema.invalidated" })
}

func collectRichTextShapes(nodes []any, styles map[string]string, kinds map[string]bool) {
	for _, raw := range nodes {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := m["kind"].(string)
		kinds[kind] = true
		if kind == "styled" {
			style, _ := m["style"].(string)
			val, _ := m["value"].(string)
			key := style
			if val != "" {
				key += "=" + val
			}
			styles[key] = style
		}
		if children, ok := m["children"].([]any); ok {
			collectRichTextShapes(children, styles, kinds)
		}
	}
}

func TestCompanionCommentsReviewsDetailBrowseAndSelect(t *testing.T) {
	upstream := newCompanionMockUpstream(t)
	_, cli, secret, mpvMock, _ := startCompanionTestHarness(t, upstream.URL, "", nil)

	// 1) Idle/unmatched state on comments & reviews returns emptyState (EN & ZH).
	for _, tc := range []struct {
		path, locale, wantLabel string
	}{
		{"/ext/v1/companion/comments", "en", "Match Entry"},
		{"/ext/v1/companion/comments", "zh-CN", "搜番绑定"},
		{"/ext/v1/companion/reviews", "en", "Match Entry"},
	} {
		st, body := doCompanionRPC(t, cli, secret, tc.locale, http.MethodGet, tc.path, nil)
		if st != http.StatusOK || body["status"] != "empty" {
			t.Fatalf("unmatched %s (%s): expected status=empty, got %d %+v", tc.path, tc.locale, st, body)
		}
		es, _ := body["emptyState"].(map[string]any)
		act, _ := es["action"].(map[string]any)
		if es["kind"] != "unlinked" || act["label"] != tc.wantLabel {
			t.Fatalf("unmatched %s (%s) emptyState mismatch: %+v", tc.path, tc.locale, es)
		}
	}

	// Switch to a concrete unnumbered video so select/browse/comments/reviews run against active media.
	td := t.TempDir()
	videoPath := filepath.Join(td, "Unnumbered Special OVA.mkv")
	if err := os.WriteFile(videoPath, []byte("ova-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	mpvMock.mu.Lock()
	mpvMock.props["path"] = videoPath
	mpvMock.mu.Unlock()
	mpvMock.writeJSON(map[string]any{"event": "file-loaded"})
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.Path == videoPath
	})

	// 2) Browse: bangumi & danmaku search + level-2 episode drill-down + error/empty cases.
	for _, tc := range []struct {
		query      string
		wantCode   int
		wantField  string
		wantVal    string
		wantExpand *bool
	}{
		{"target=bangumi&q=frieren", http.StatusOK, "status", "ready", new(false)},
		{"target=bangumi&q=empty", http.StatusOK, "status", "empty", nil},
		{"target=bangumi&q=fail", http.StatusBadGateway, "code", "search_failed", nil},
		{"target=danmaku&q=frieren", http.StatusOK, "status", "ready", new(true)},
		{"target=danmaku&parentId=200", http.StatusOK, "header", "测试动画A", new(false)},
		{"target=danmaku&parentId=201", http.StatusOK, "status", "empty", nil},
		{"target=danmaku&parentId=abc", http.StatusBadRequest, "code", "invalid_parent_id", nil},
		{"target=danmaku&parentId=500", http.StatusBadGateway, "code", "upstream_error", nil},
	} {
		st, res := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/companion/browse?"+tc.query, nil)
		if st != tc.wantCode || res[tc.wantField] != tc.wantVal {
			t.Fatalf("browse %s: expected %d %s=%s, got %d %+v", tc.query, tc.wantCode, tc.wantField, tc.wantVal, st, res)
		}
		if tc.wantExpand != nil {
			items := res["items"].([]any)
			if len(items) == 0 || items[0].(map[string]any)["expandable"] != *tc.wantExpand {
				t.Fatalf("browse %s unexpected items: %+v", tc.query, items)
			}
		}
	}

	// 3) Select: invalid payloads (400), unsupported target (502), level-1 (409), level-2 danmaku & bangumi binds (200).
	for _, tc := range []struct {
		body     any
		wantCode int
		wantErr  string
	}{
		{"{bad-json", http.StatusBadRequest, "invalid_json"},
		{map[string]any{"target": "bangumi", "id": "nope"}, http.StatusBadRequest, "invalid_id"},
		{map[string]any{"target": "danmaku", "id": "9002", "parentId": "0"}, http.StatusBadRequest, "invalid_parent_id"},
		{map[string]any{"target": "unknown", "id": "1"}, http.StatusBadGateway, "select_failed"},
		{map[string]any{"target": "danmaku", "id": "200", "title": "测试动画A"}, http.StatusConflict, "episode_pick_required"},
	} {
		st, body := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/select", tc.body)
		if st != tc.wantCode || body["code"] != tc.wantErr {
			t.Fatalf("select %+v: expected %d/%s, got %d %+v", tc.body, tc.wantCode, tc.wantErr, st, body)
		}
	}

	stSelDm, selDm := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/select", map[string]any{
		"target":      "danmaku",
		"id":          "9002",
		"parentId":    "200",
		"parentTitle": "测试动画A",
		"title":       "第2话",
		"badge":       "#2",
	})
	if stSelDm != http.StatusOK || selDm["ok"] != true || selDm["state"].(map[string]any)["danmakuCount"] != float64(2) {
		t.Fatalf("level-2 danmaku select failed: %d %+v", stSelDm, selDm)
	}

	stSelBgm, selBgm := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/companion/select", map[string]any{
		"target": "bangumi",
		"id":     "400602",
		"title":  "葬送的芙莉莲",
	})
	if stSelBgm != http.StatusOK || selBgm["ok"] != true {
		t.Fatalf("bangumi select failed: %d %+v", stSelBgm, selBgm)
	}

	// Verify GET /ext/v1/companion/state now reflects matched Bangumi + Danmaku state.
	stMatched, matchedBody := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/companion/state", nil)
	if stMatched != http.StatusOK {
		t.Fatalf("matched state failed: %d %+v", stMatched, matchedBody)
	}
	mSt := matchedBody["state"].(map[string]any)
	if mSt["bangumiSubjectId"] != "400602" || mSt["bangumiSubjectTitle"] != "葬送的芙莉莲" || mSt["bangumiEpisodeSort"] != float64(1) {
		t.Fatalf("matched Bangumi state fields mismatch: %+v", mSt)
	}

	// 4) Comments feed sorting: default / hot / latest + reply & reaction metadata.
	firstID := func(sortMode string) (string, map[string]any) {
		st, body := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/companion/comments?sort="+sortMode, nil)
		if st != http.StatusOK || body["status"] != "ready" {
			t.Fatalf("comments sort=%s failed: %d %+v", sortMode, st, body)
		}
		items := body["items"].([]any)
		if len(items) != 3 {
			t.Fatalf("comments sort=%s expected 3 items, got %d", sortMode, len(items))
		}
		return fmt.Sprint(items[0].(map[string]any)["id"]), body
	}
	idDef, defBody := firstID("default")
	idHot, hotBody := firstID("hot")
	idLatest, _ := firstID("latest")
	if idDef != "101" || idHot != "102" || idLatest != "103" {
		t.Fatalf("unexpected sort order: default=%s hot=%s latest=%s", idDef, idHot, idLatest)
	}
	if !strings.Contains(fmt.Sprint(defBody["header"]), "EP 1") {
		t.Fatalf("expected EP 1 in comments header, got %+v", defBody["header"])
	}
	topHot := hotBody["items"].([]any)[0].(map[string]any)
	if len(topHot["children"].([]any)) != 1 || len(topHot["metrics"].([]any)) != 1 {
		t.Fatalf("expected replies and metrics on hot thread: %+v", topHot)
	}

	// 5) Reviews cursor pagination (page 1 -> nextCursor=20 -> page 2).
	stRev1, rev1 := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/companion/reviews", nil)
	if stRev1 != http.StatusOK || rev1["status"] != "ready" || rev1["nextCursor"] != "20" || rev1["total"] != float64(22) {
		t.Fatalf("reviews page 1 failed: %d %+v", stRev1, rev1)
	}
	rev1Items := rev1["items"].([]any)
	if len(rev1Items) != 20 || rev1Items[0].(map[string]any)["hasDetail"] != true {
		t.Fatalf("unexpected reviews page 1 items: len=%d", len(rev1Items))
	}
	stRev2, rev2 := doCompanionRPC(t, cli, secret, "zh-CN", http.MethodGet, "/ext/v1/companion/reviews?cursor=20", nil)
	if stRev2 != http.StatusOK || rev2["status"] != "ready" || rev2["nextCursor"] != nil {
		t.Fatalf("reviews page 2 failed: %d %+v", stRev2, rev2)
	}
	rev2Items := rev2["items"].([]any)
	if len(rev2Items) != 2 || !strings.Contains(fmt.Sprint(rev2Items[0].(map[string]any)["metrics"]), "回复") {
		t.Fatalf("unexpected reviews page 2 items: %+v", rev2Items)
	}

	// 6) Review detail: invalid/missing ID -> 400, missing upstream blog -> 502, valid -> full rich-text AST.
	for _, bad := range []string{"", "abc", "0", "-5"} {
		st, body := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/companion/review-detail?id="+bad, nil)
		if st != http.StatusBadRequest || body["code"] != "invalid_id" {
			t.Fatalf("review-detail id=%q expected 400 invalid_id, got %d %+v", bad, st, body)
		}
	}
	st404, body404 := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/companion/review-detail?id=9999", nil)
	if st404 != http.StatusBadGateway || body404["code"] != "upstream_error" {
		t.Fatalf("review-detail missing blog expected 502 upstream_error, got %d %+v", st404, body404)
	}
	stDet, det := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/companion/review-detail?id=8801", nil)
	if stDet != http.StatusOK || det["status"] != "ready" {
		t.Fatalf("review-detail 8801 failed: %d %+v", stDet, det)
	}
	entry := det["entry"].(map[string]any)
	if entry["title"] != "Deep Dive Review" || len(entry["children"].([]any)) != 1 {
		t.Fatalf("unexpected review-detail entry: %+v", entry)
	}
	styles := map[string]string{}
	kinds := map[string]bool{}
	collectRichTextShapes(entry["body"].(map[string]any)["nodes"].([]any), styles, kinds)
	for _, wantStyle := range []string{"bold", "italic", "underline", "strike", "quote", "masked", "color=red", "size=32", "size=10", "muted"} {
		if _, ok := styles[wantStyle]; !ok {
			t.Fatalf("missing expected rich-text style %q; got styles=%+v kinds=%+v", wantStyle, styles, kinds)
		}
	}
	for _, wantKind := range []string{"text", "styled", "link", "image"} {
		if !kinds[wantKind] {
			t.Fatalf("missing expected rich-text kind %q; got kinds=%+v", wantKind, kinds)
		}
	}
}

func TestRPCServerOfflineModeReadyFileAndAdminSchemaVariants(t *testing.T) {
	// 1) Nil engine rejected.
	if _, err := rpc.StartRPCServer(rpc.ServerOptions{}); err == nil {
		t.Fatal("expected StartRPCServer(nil engine) to fail")
	}

	// 2) Offline mode: ReadyFile written atomically, health/admin-schema/offline-tune/reload/idempotent Close.
	td := t.TempDir()
	readyPath := filepath.Join(td, "ready.json")
	cfgPath := filepath.Join(td, "uvu_plugin.json")
	if err := os.WriteFile(cfgPath, []byte(`{"danmakuChConvert":2}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig()
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.DandanplayUseProxy = true
	cfg.DandanplayProxyURL = "https://relay.example.invalid/dandan"
	cfg.BangumiSourcePreset = "GATEWAY"
	cfg.BangumiGatewayURL = "https://relay.example.invalid/bgm"
	cfg.DanmakuChConvert = 0
	cfg.DanmakuDiskCacheEnabled = false

	secret := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv, err := rpc.StartRPCServer(rpc.ServerOptions{
		Engine:     app.NewOfflineEngine(cfg),
		AdminOnly:  true,
		ConfigPath: cfgPath,
		RPCSecret:  secret,
		ReadyFile:  readyPath,
	})
	if err != nil {
		t.Fatalf("StartRPCServer offline failed: %v", err)
	}
	t.Cleanup(func() {
		srv.Close()
		srv.Close() // idempotent second Close
	})

	readyRaw, err := os.ReadFile(readyPath)
	if err != nil {
		t.Fatalf("ReadFile readyPath: %v", err)
	}
	var readyObj map[string]any
	if err := json.Unmarshal(readyRaw, &readyObj); err != nil || readyObj["rpcAddr"] != srv.RPCAddr() {
		t.Fatalf("invalid readyFile payload: %s err=%v", string(readyRaw), err)
	}

	cli := rpcTestHTTPClient(srv.RPCNetwork(), srv.RPCAddr())
	stH, hBody := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/health", nil)
	if stH != http.StatusOK || hBody["ok"] != true {
		t.Fatalf("offline health failed: %d %+v", stH, hBody)
	}
	ext0 := hBody["extensions"].([]any)[0].(map[string]any)
	caps := ext0["capabilities"].(map[string]any)
	if caps["adminSchema"] != true || caps["companionManifest"] == true {
		t.Fatalf("unexpected offline capabilities: %+v", caps)
	}

	stTune, tuneBody := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/admin/tune", map[string]any{"danmakuOpacity": 0.5})
	if stTune != http.StatusBadRequest || tuneBody["code"] != "offline_tune_unsupported" {
		t.Fatalf("expected 400 offline_tune_unsupported, got %d %+v", stTune, tuneBody)
	}

	stSchema, schemaBody := doCompanionRPC(t, cli, secret, "en", http.MethodGet, "/ext/v1/admin/schema", nil)
	if stSchema != http.StatusOK || len(schemaBody["statusItems"].([]any)) != 4 {
		t.Fatalf("offline admin schema failed: %d %+v", stSchema, schemaBody)
	}

	stRel, relBody := doCompanionRPC(t, cli, secret, "en", http.MethodPost, "/ext/v1/admin/reload", map[string]any{})
	if stRel != http.StatusOK || relBody["ok"] != true {
		t.Fatalf("offline reload failed: %d %+v", stRel, relBody)
	}

	// Verify schema status descriptions across additional source/cache combinations.
	for _, tc := range []struct {
		name   string
		mutate func(*config.Config)
	}{
		{
			name: "custom_dandan_and_disabled_bangumi",
			mutate: func(c *config.Config) {
				c.DandanplayUseProxy = false
				c.DandanplayBaseURL = "https://custom.example.invalid"
				c.BangumiCommentsEnabled = false
				c.DanmakuChConvert = 2
				c.DanmakuDiskCacheEnabled = true
			},
		},
		{
			name: "direct_dandan_creds_and_custom_bangumi",
			mutate: func(c *config.Config) {
				c.DandanplayUseProxy = false
				c.DandanplayBaseURL = config.DefaultDandanplayBaseURL
				c.DandanplayAppID = "app-id"
				c.DandanplayAppSecret = "app-sec"
				c.BangumiSourcePreset = "CUSTOM"
				c.DanmakuChConvert = 1
			},
		},
		{
			name: "incomplete_dandan_creds_and_gateway_fallback",
			mutate: func(c *config.Config) {
				c.DandanplayUseProxy = false
				c.DandanplayBaseURL = config.DefaultDandanplayBaseURL
				c.DandanplayAppID = "only-id"
				c.DandanplayAppSecret = ""
				c.BangumiSourcePreset = "GATEWAY"
				c.BangumiGatewayURL = ""
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config.DefaultConfig()
			c.CacheDir = filepath.Join(t.TempDir(), "cache")
			tc.mutate(&c)
			s2, serr := rpc.StartRPCServer(rpc.ServerOptions{
				Engine:    app.NewOfflineEngine(c),
				AdminOnly: true,
				RPCSecret: secret,
			})
			if serr != nil {
				t.Fatalf("StartRPCServer %s: %v", tc.name, serr)
			}
			defer s2.Close()
			c2 := rpcTestHTTPClient(s2.RPCNetwork(), s2.RPCAddr())
			code, body := doCompanionRPC(t, c2, secret, "zh-CN", http.MethodGet, "/ext/v1/admin/schema", nil)
			if code != http.StatusOK || len(body["statusItems"].([]any)) != 4 {
				t.Fatalf("schema %s failed: %d %+v", tc.name, code, body)
			}
		})
	}

	// 3) Online browse episodes returns friendly Dandanplay emptyState when online creds are missing.
	upstream := newCompanionMockUpstream(t)
	_, onlineCli, onlineSecret, _, _ := startCompanionTestHarness(t, upstream.URL, "", func(c *config.Config) {
		c.DandanplayUseProxy = false
		c.DandanplayBaseURL = config.DefaultDandanplayBaseURL
		c.DandanplayAppID = ""
		c.DandanplayAppSecret = ""
	})
	stCreds, credsBody := doCompanionRPC(t, onlineCli, onlineSecret, "en", http.MethodGet, "/ext/v1/companion/browse?target=danmaku&parentId=200", nil)
	if stCreds != http.StatusOK || credsBody["status"] != "empty" {
		t.Fatalf("expected friendly emptyState for missing dandanplay creds, got %d %+v", stCreds, credsBody)
	}
	es := credsBody["emptyState"].(map[string]any)
	if es["title"] != "Danmaku Source Unavailable" {
		t.Fatalf("unexpected emptyState title: %+v", es)
	}
}
