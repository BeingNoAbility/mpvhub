package main_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/danmaku"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/rpc"
)

func buildTestUvuAnimeBinary(t *testing.T) string {
	t.Helper()
	binName := "uvu-anime"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(t.TempDir(), binName)
	cmd := exec.Command("go", "build", "-o", binPath, "../cmd/uvu-anime")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to build uvu-anime binary: %v\n%s", err, string(out))
	}
	return binPath
}

func waitReadyFile(t *testing.T, readyPath string, childDone <-chan struct{}, getWaitErr func() error) (string, string, int64) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(readyPath); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			var payload struct {
				RPCNetwork string `json:"rpcNetwork"`
				RPCAddr    string `json:"rpcAddr"`
				StartedAt  int64  `json:"startedAt"`
			}
			if json.Unmarshal(raw, &payload) == nil && payload.RPCNetwork != "" && payload.RPCAddr != "" {
				return payload.RPCNetwork, payload.RPCAddr, payload.StartedAt
			}
		}
		select {
		case <-childDone:
			t.Fatalf("uvu-anime exited before ready file was written: %v", getWaitErr())
		case <-time.After(25 * time.Millisecond):
		}
	}
	t.Fatalf("timed out waiting for ready file %s", readyPath)
	return "", "", 0
}

func TestOfflineAdminOnlyEndToEndProtocolAndZeroPollution(t *testing.T) {
	binPath := buildTestUvuAnimeBinary(t)

	// Start a mock upstream server for offline test_connection verification.
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && r.URL.Path == "/dandan" {
			if r.Header.Get("Authorization") != "Bearer my-draft-key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodHead && r.URL.Path == "/bgm" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer mockUpstream.Close()

	rtDir := newShortRuntimeDir(t)
	cfgDir := t.TempDir()
	cacheDir := t.TempDir()

	// Seed a cached danmaku file & match record so offline schema cache badge + clear_cache can be verified end-to-end.
	dmCacheDir := filepath.Join(cacheDir, "danmaku_cache")
	if err := os.MkdirAll(dmCacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seededDmFile := filepath.Join(dmCacheDir, "ep_9001_ch0_rel1.json")
	if err := os.WriteFile(seededDmFile, []byte(`{"savedAt":1700000000,"entries":[{"TimeSec":1,"Mode":1,"Color":16777215,"Text":"hi"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	instanceID := "offline-test01"
	rpcSecret := runtimehub.NewID(32)
	startedAt := time.Now().UnixMilli()
	readyPath := filepath.Join(rtDir, "offline-ready-"+instanceID+".json")
	if err := os.WriteFile(readyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binPath, "--admin-only", "--cache-dir", cacheDir)
	stdinW, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderrBuf syncBuffer
	cmd.Stderr = &stderrBuf
	cmd.Env = append(os.Environ(),
		"MPVHUB_EXT_PROTOCOL="+runtimehub.ProtocolVersionV1,
		"MPVHUB_EXT_MODE=admin-only",
		"MPVHUB_EXT_SECRET="+rpcSecret,
		"MPVHUB_EXT_READY_FILE="+readyPath,
		"MPVHUB_INSTANCE_ID="+instanceID,
		"MPVHUB_STARTED_AT="+strconv.FormatInt(startedAt, 10),
		"MPVHUB_RUNTIME_DIR="+rtDir,
		"MPVHUB_MPV_PID=0",
		"MPVHUB_MPV_SOCKET=",
		"MPVHUB_MPV_CONFIG_DIR="+cfgDir,
		"UVU_CACHE_DIR="+cacheDir,
		"UVU_BANGUMI_BASE_URL="+mockUpstream.URL+"/bgm",
	)
	if startErr := cmd.Start(); startErr != nil {
		t.Fatalf("failed to start uvu-anime --admin-only: %v", startErr)
	}
	childDone := make(chan struct{})
	var childWaitErr error
	go func() {
		childWaitErr = cmd.Wait()
		close(childDone)
	}()
	t.Cleanup(func() {
		_ = stdinW.Close()
		select {
		case <-childDone:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-childDone
		}
	})

	rpcNet, rpcAddr, readyStartedAt := waitReadyFile(t, readyPath, childDone, func() error { return childWaitErr })
	if readyStartedAt != startedAt {
		t.Fatalf("ready file startedAt mismatch: got=%d want=%d", readyStartedAt, startedAt)
	}
	if valErr := runtimehub.ValidateRPCTransport(rtDir, rpcNet, rpcAddr, rpcSecret); valErr != nil {
		t.Fatalf("ValidateRPCTransport failed: %v", valErr)
	}

	// 1) MUST NEVER write <runtimeDir>/instances/*.json
	if entries, readErr := os.ReadDir(filepath.Join(rtDir, "instances")); readErr == nil && len(entries) > 0 {
		t.Fatalf("offline --admin-only polluted runtimeDir/instances: %v", entries)
	}

	rec := runtimehub.InstanceRecord{
		InstanceID:   instanceID,
		Role:         "extension-offline",
		PID:          cmd.Process.Pid,
		MpvConfigDir: cfgDir,
		RPCNetwork:   rpcNet,
		RPCAddr:      rpcAddr,
		RPCSecret:    rpcSecret,
		StartedAt:    startedAt,
	}
	client := runtimehub.NewRPCClient(rec, 8*time.Second)
	defer client.CloseIdleConnections()
	baseURL := runtimehub.RPCBaseURL(rec)

	// 2) Unauthorized request MUST return 401
	unauthReq, _ := http.NewRequest(http.MethodGet, baseURL+"/ext/v1/health", nil)
	unauthResp, err := client.Do(unauthReq)
	if err != nil {
		t.Fatalf("unauth health request error: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer secret, got %d", unauthResp.StatusCode)
	}

	// 3) ProbeHealth strictly verifies instanceId, startedAt, pluginId, configFile, configMode, capabilities
	health, err := runtimehub.ProbeHealth(context.Background(), client, rtDir, rec)
	if err != nil {
		t.Fatalf("ProbeHealth failed: %v (stderr: %s)", err, stderrBuf.String())
	}
	if len(health.Extensions) != 1 {
		t.Fatalf("expected 1 extension in health, got %+v", health.Extensions)
	}
	ext := health.Extensions[0]
	if ext.PluginID != rpc.PluginID || ext.ConfigFile != "script-opts/uvu_plugin.json" || ext.ConfigMode != "0600" {
		t.Fatalf("unexpected health ExtensionDecl: %+v", ext)
	}
	if ext.DisplayName != rpc.DisplayNameEN || ext.DisplayNameL10n["en"] != rpc.DisplayNameEN || ext.DisplayNameL10n["zh-CN"] != rpc.DisplayNameZH {
		t.Fatalf("unexpected canonical displayName/displayNameL10n in /health: %+v", ext)
	}
	caps := ext.Capabilities
	if !caps.AdminSchema || !caps.AdminSave || !caps.AdminAction || caps.AdminTune ||
		caps.CompanionManifest || caps.CompanionState || caps.CompanionTune || caps.CompanionAction || caps.Events {
		t.Fatalf("unexpected offline capabilities: %+v", caps)
	}

	doAuthJSON := func(method, path, locale string, body any) (int, map[string]any) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, baseURL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+rpcSecret)
		req.Header.Set("X-Mpvhub-Plugin-Id", rpc.PluginID)
		if locale != "" {
			req.Header.Set("X-Mpvhub-Locale", locale)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// 4) Offline /ext/v1/admin/schema in zh-CN & en: clean noise-free statusItems, collapsible advanced groups, live=false
	for _, tc := range []struct {
		locale        string
		wantName      string
		forbiddenSubs []string
		wantCacheSub  string
	}{
		{
			locale:        "zh-CN",
			wantName:      rpc.DisplayNameZH,
			forbiddenSubs: []string{"未播放", "未匹配", "已载入弹幕", "渲染模式", "0 条弹幕", "当前匹配"},
			wantCacheSub:  "1 集弹幕",
		},
		{
			locale:        "en",
			wantName:      rpc.DisplayNameEN,
			forbiddenSubs: []string{"Unmatched", "Danmaku Loaded", "Render Mode", "Effective Offset"},
			wantCacheSub:  "1 cached episodes",
		},
	} {
		st, schema := doAuthJSON(http.MethodGet, "/ext/v1/admin/schema", tc.locale, nil)
		if st != http.StatusOK {
			t.Fatalf("schema (%s) status=%d body=%+v", tc.locale, st, schema)
		}
		if schema["displayName"] != tc.wantName {
			t.Fatalf("schema (%s) displayName mismatch: got=%v want=%q", tc.locale, schema["displayName"], tc.wantName)
		}
		rawStatus, _ := json.Marshal(schema["statusItems"])
		statusStr := string(rawStatus)
		for _, bad := range tc.forbiddenSubs {
			if strings.Contains(statusStr, bad) {
				t.Fatalf("offline schema (%s) leaked playback noise %q in statusItems: %s", tc.locale, bad, statusStr)
			}
		}
		if !strings.Contains(statusStr, tc.wantCacheSub) {
			t.Fatalf("offline schema (%s) expected cache status containing %q, got %s", tc.locale, tc.wantCacheSub, statusStr)
		}
		// Verify advanced groups are collapsible while basic groups stay expanded
		groups, _ := schema["groups"].([]any)
		groupCollapsible := map[string]bool{}
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			id, _ := gm["id"].(string)
			col, _ := gm["collapsible"].(bool)
			groupCollapsible[id] = col
		}
		if groupCollapsible["danmaku-basic"] || groupCollapsible["danmaku-filter"] {
			t.Fatalf("basic groups must stay expanded by default: %+v", groupCollapsible)
		}
		if !groupCollapsible["network-sources"] || !groupCollapsible["cache-advanced"] {
			t.Fatalf("advanced groups must be collapsible: %+v", groupCollapsible)
		}
		// Verify no field claims live:true in offline mode
		fields, _ := schema["fields"].([]any)
		if len(fields) < 20 {
			t.Fatalf("expected full fields list, got %d", len(fields))
		}
		for _, f := range fields {
			fm, _ := f.(map[string]any)
			if live, _ := fm["live"].(bool); live {
				t.Fatalf("offline schema field %v must not advertise live:true", fm["key"])
			}
			if lbl, _ := fm["label"].(string); strings.TrimSpace(lbl) == "" {
				t.Fatalf("schema field %v missing label", fm["key"])
			}
		}
	}

	// 5) Offline /tune rejected (400) and /companion/* + /events disabled (404)
	tuneSt, tuneBody := doAuthJSON(http.MethodPost, "/ext/v1/admin/tune", "en", map[string]any{"danmakuOpacity": 0.5})
	if tuneSt != http.StatusBadRequest || tuneBody["code"] != "offline_tune_unsupported" {
		t.Fatalf("expected 400 offline_tune_unsupported, got status=%d body=%+v", tuneSt, tuneBody)
	}
	for _, disabledPath := range []string{"/ext/v1/events", "/ext/v1/companion/manifest", "/ext/v1/companion/state"} {
		st, _ := doAuthJSON(http.MethodGet, disabledPath, "en", nil)
		if st != http.StatusNotFound {
			t.Fatalf("expected 404 on offline %s, got %d", disabledPath, st)
		}
	}

	// 6) Offline /ext/v1/admin/validate (bilingual errors + regex validation + 0600 secret render)
	badSt, badBody := doAuthJSON(http.MethodPost, "/ext/v1/admin/validate", "en", map[string]any{
		"values": map[string]any{
			"danmakuOpacity":         0,
			"danmakuBlockedKeywords": []string{"re:[unclosed"},
		},
		"currentDiskText": "",
	})
	if badSt != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid config, got %d body=%+v", badSt, badBody)
	}
	fe, _ := badBody["fieldErrors"].(map[string]any)
	if !strings.Contains(fe["danmakuOpacity"].(string), "Opacity") || !strings.Contains(fe["danmakuBlockedKeywords"].(string), "regex") {
		t.Fatalf("expected localized English validation errors, got %+v", fe)
	}

	valSt, valBody := doAuthJSON(http.MethodPost, "/ext/v1/admin/validate", "zh-CN", map[string]any{
		"values": map[string]any{
			"danmakuFontSize":                  44,
			"danmakuChConvert":                 2,
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               mockUpstream.URL + "/dandan",
			"dandanplayProxyApiKey":            "my-draft-key",
			"danmakuAllowInsecureHttpFallback": true,
		},
		"currentDiskText": `{"__custom_keep__": true}`,
	})
	if valSt != http.StatusOK || valBody["valid"] != true || valBody["hasSecrets"] != true {
		t.Fatalf("validate failed: status=%d body=%+v", valSt, valBody)
	}
	renderedText, _ := valBody["renderedText"].(string)
	if !strings.Contains(renderedText, "__custom_keep__") {
		t.Fatalf("validate dropped unknown key from currentDiskText: %s", renderedText)
	}

	// Write rendered 0600 config to <mpvConfigDir>/script-opts/uvu_plugin.json and call /ext/v1/admin/reload
	cfgFile := filepath.Join(cfgDir, "script-opts", "uvu_plugin.json")
	if err := os.MkdirAll(filepath.Dir(cfgFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgFile, []byte(renderedText), 0o600); err != nil {
		t.Fatal(err)
	}
	relSt, relBody := doAuthJSON(http.MethodPost, "/ext/v1/admin/reload", "zh-CN", map[string]any{"configPath": cfgFile})
	if relSt != http.StatusOK || relBody["ok"] != true {
		t.Fatalf("reload failed: status=%d body=%+v", relSt, relBody)
	}

	// Schema after reload MUST show updated font size, chConvert=2, masked secret hint, and "自建弹幕网关"
	scSt, scBody := doAuthJSON(http.MethodGet, "/ext/v1/admin/schema", "zh-CN", nil)
	if scSt != http.StatusOK {
		t.Fatalf("schema after reload failed: %d", scSt)
	}
	vals, _ := scBody["values"].(map[string]any)
	if vals["danmakuFontSize"] != float64(44) || vals["danmakuChConvert"] != float64(2) || vals["dandanplayProxyApiKey"] != "" {
		t.Fatalf("unexpected reloaded values: %+v", vals)
	}
	secState, _ := scBody["secretState"].(map[string]any)
	proxyKeyState, _ := secState["dandanplayProxyApiKey"].(map[string]any)
	if proxyKeyState["configured"] != true || proxyKeyState["source"] != "file" || proxyKeyState["maskedHint"] != "••••-key" {
		t.Fatalf("unexpected reloaded secretState: %+v", proxyKeyState)
	}
	rawStatusAfter, _ := json.Marshal(scBody["statusItems"])
	if !strings.Contains(string(rawStatusAfter), "自建弹幕网关") || !strings.Contains(string(rawStatusAfter), "自动转繁体") {
		t.Fatalf("expected updated offline statusItems after reload, got %s", string(rawStatusAfter))
	}

	// 7) Offline /ext/v1/admin/action: test_connection (draftValues), clear_cache, and unknown online-only action
	tcSt, tcBody := doAuthJSON(http.MethodPost, "/ext/v1/admin/action", "en", map[string]any{
		"actionId": "test_connection",
		"draftValues": map[string]any{
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               mockUpstream.URL + "/dandan",
			"dandanplayProxyApiKey":            "", // blank preserves reloaded saved key!
			"bangumiSourcePreset":              "OFFICIAL",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if tcSt != http.StatusOK || tcBody["ok"] != true {
		t.Fatalf("offline test_connection failed: status=%d body=%+v", tcSt, tcBody)
	}

	// test_connection against dead local port produces human-friendly diagnosis (not raw Go dial stack)
	refusedSt, refusedBody := doAuthJSON(http.MethodPost, "/ext/v1/admin/action", "zh-CN", map[string]any{
		"actionId": "test_connection",
		"draftValues": map[string]any{
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               "http://127.0.0.1:1/dandan",
			"bangumiSourcePreset":              "OFFICIAL",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if refusedSt != http.StatusOK || refusedBody["ok"] != false || !strings.Contains(refusedBody["message"].(string), "拒绝连接") {
		t.Fatalf("expected human-friendly connection-refused diagnosis, got status=%d body=%+v", refusedSt, refusedBody)
	}

	// clear_cache deletes seeded danmaku cache file and returns offline-appropriate message
	ccSt, ccBody := doAuthJSON(http.MethodPost, "/ext/v1/admin/action", "zh-CN", map[string]any{"actionId": "clear_cache"})
	if ccSt != http.StatusOK || ccBody["ok"] != true || ccBody["refreshSchema"] != true {
		t.Fatalf("offline clear_cache failed: status=%d body=%+v", ccSt, ccBody)
	}
	if strings.Contains(ccBody["message"].(string), "重新触发归属") {
		t.Fatalf("offline clear_cache must not mention playback rematching: %q", ccBody["message"])
	}
	if _, err := os.Stat(seededDmFile); !os.IsNotExist(err) {
		t.Fatalf("expected clear_cache to remove %s, stat err=%v", seededDmFile, err)
	}
	// Re-check schema shows Empty cache badge
	_, scEmptyCache := doAuthJSON(http.MethodGet, "/ext/v1/admin/schema", "zh-CN", nil)
	rawEmptyStatus, _ := json.Marshal(scEmptyCache["statusItems"])
	if !strings.Contains(string(rawEmptyStatus), "暂无缓存") {
		t.Fatalf("expected empty cache status after clear_cache, got %s", string(rawEmptyStatus))
	}

	// Unknown / online-only action returns graceful 200 ok=false bilingual notice (zero 500 or panic)
	unkSt, unkBody := doAuthJSON(http.MethodPost, "/ext/v1/admin/action", "en", map[string]any{"actionId": "rematch_current"})
	if unkSt != http.StatusOK || unkBody["ok"] != false || !strings.Contains(unkBody["message"].(string), "offline") {
		t.Fatalf("expected graceful offline action rejection, got status=%d body=%+v", unkSt, unkBody)
	}

	// 8) Closing stdin triggers graceful EOF exit (zero zombie/orphan process)
	_ = stdinW.Close()
	select {
	case <-childDone:
		if childWaitErr != nil {
			t.Fatalf("expected clean exit code 0 on stdin EOF, got %v (stderr: %s)", childWaitErr, stderrBuf.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("uvu-anime --admin-only did not exit promptly after stdin EOF")
	}
}

func TestOfflineAdminOnlyViaEnvVarWithoutFlag(t *testing.T) {
	binPath := buildTestUvuAnimeBinary(t)
	rtDir := newShortRuntimeDir(t)
	cfgDir := t.TempDir()
	readyPath := filepath.Join(rtDir, "ready-env.json")
	if err := os.WriteFile(readyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rpcSecret := runtimehub.NewID(32)
	startedAt := time.Now().UnixMilli()

	// No --admin-only flag; activate purely via MPVHUB_EXT_MODE=admin-only
	cmd := exec.Command(binPath)
	stdinW, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(),
		"MPVHUB_EXT_MODE=admin-only",
		"MPVHUB_EXT_SECRET="+rpcSecret,
		"MPVHUB_EXT_READY_FILE="+readyPath,
		"MPVHUB_INSTANCE_ID=offline-env01",
		"MPVHUB_STARTED_AT="+strconv.FormatInt(startedAt, 10),
		"MPVHUB_RUNTIME_DIR="+rtDir,
		"MPVHUB_MPV_CONFIG_DIR="+cfgDir,
	)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	childDone := make(chan struct{})
	var childWaitErr error
	go func() {
		childWaitErr = cmd.Wait()
		close(childDone)
	}()
	t.Cleanup(func() {
		_ = stdinW.Close()
		select {
		case <-childDone:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-childDone
		}
	})

	rpcNet, rpcAddr, _ := waitReadyFile(t, readyPath, childDone, func() error { return childWaitErr })
	rec := runtimehub.InstanceRecord{
		InstanceID: "offline-env01",
		RPCNetwork: rpcNet,
		RPCAddr:    rpcAddr,
		RPCSecret:  rpcSecret,
		StartedAt:  startedAt,
	}
	if _, err := runtimehub.ProbeHealth(context.Background(), nil, rtDir, rec); err != nil {
		t.Fatalf("ProbeHealth via env-activated admin-only failed: %v", err)
	}
	_ = stdinW.Close()
	select {
	case <-childDone:
		if childWaitErr != nil {
			t.Fatalf("expected clean exit on stdin EOF, got %v", childWaitErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("env-activated admin-only process did not exit on stdin EOF")
	}
}

func TestUXCrossScriptKeywordBlockingAndOSFontFallbackAndHUDWrapping(t *testing.T) {
	// 1) Cross-script blocked keywords work seamlessly under ChConvert=1 (Simplified) and ChConvert=2 (Traditional)
	entries := []dandan.CommentEntry{
		{TimeSec: 1.0, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "這段有劇透快跑"},
		{TimeSec: 2.0, Mode: dandan.ModeScroll, Color: 0xFFFFFF, Text: "正常弹幕保留"},
	}
	outSimp := danmaku.PreprocessEntries(entries, danmaku.PreprocessOptions{
		ChConvert:       danmaku.ChConvertSimplified,
		BlockedKeywords: []string{"劇透"}, // Traditional keyword blocks converted Simplified text!
	})
	if len(outSimp) != 1 || outSimp[0].Text != "正常弹幕保留" {
		t.Fatalf("expected Traditional keyword to block under ChConvert=1, got %+v", outSimp)
	}
	outTrad := danmaku.PreprocessEntries(entries, danmaku.PreprocessOptions{
		ChConvert:       danmaku.ChConvertTraditional,
		BlockedKeywords: []string{"剧透"}, // Simplified keyword blocks converted Traditional text!
	})
	if len(outTrad) != 1 || outTrad[0].Text != "正常彈幕保留" {
		t.Fatalf("expected Simplified keyword to block under ChConvert=2, got %+v", outTrad)
	}

	// 2) EffectiveFontName uses OS default instead of hardcoded sans-serif on empty DanmakuFontName
	if got := danmaku.EffectiveFontName(config.Config{}); got != config.DefaultFontNameForOS() {
		t.Fatalf("expected EffectiveFontName fallback %q, got %q", config.DefaultFontNameForOS(), got)
	}

	// 3) Search HUD wraps long ErrorText across multiple lines instead of overflowing off-screen
	longErr := dandan.CredentialsRequiredMessage(true)
	sr := osd.RenderManualSearchHUD(osd.ManualSearchState{
		Target:    osd.SearchTargetDanmaku,
		Keyword:   "Frieren",
		ErrorText: longErr,
	})
	if len(sr.VisibleLines) < 3 {
		t.Fatalf("expected long search ErrorText to wrap into multiple lines, got %d lines: %v", len(sr.VisibleLines), sr.VisibleLines)
	}

	// 4) RenderToastWithFont wraps long messages into 2 lines with auto-sized box height (86px)
	toast := osd.RenderToastWithFont(longErr, "")
	if !strings.Contains(toast, "l 0 86{\\p0}") || strings.Count(toast, `\fs22`) != 2 {
		t.Fatalf("expected 2-line auto-sized toast box (height 86), got:\n%s", toast)
	}

	// 5) Comments HUD shows explicit Shift+M hint, supports English locale, and shows loading indicator even with existing items
	zhHud := osd.RenderCommentsHUD(osd.CommentsState{
		Tab:     osd.TabEpisodeComments,
		Loading: true,
		Threads: []bangumi.EpisodeCommentThread{{ID: 1, Author: "U1", Content: bangumi.ParseBBCode("hello", "")}},
	})
	if !strings.Contains(zhHud.Data, "Shift+M") || !strings.Contains(zhHud.Data, "加载中") {
		t.Fatalf("expected Shift+M hint and inline loading indicator in zh Comments HUD:\n%s", zhHud.Data)
	}
	enHud := osd.RenderCommentsHUD(osd.CommentsState{
		Tab:    osd.TabEpisodeComments,
		Locale: "en",
	})
	if !strings.Contains(enHud.Data, "Shift+M") || !strings.Contains(enHud.Data, "Unmatched") || !strings.Contains(enHud.Data, "Comments") {
		t.Fatalf("expected English Comments HUD with Shift+M hint:\n%s", enHud.Data)
	}
}

func TestReloadCredentialsAutoRetriesUnmatchedActiveVideoAndBrowseEmptyStateSchema(t *testing.T) {
	td := t.TempDir()
	videoPath := filepath.Join(td, "Frieren S01E01.mkv")
	if err := os.WriteFile(videoPath, []byte("frieren-video-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/dandan/api/v2/match":
			_, _ = w.Write([]byte(`{"isMatched":true,"matches":[{"episodeId":9001,"animeId":100,"animeTitle":"葬送的芙莉莲","episodeTitle":"第1话"}]}`))
		case "/dandan/api/v2/comment/9001":
			_, _ = w.Write([]byte(`{"count":1,"comments":[{"cid":1,"p":"1.0,1,16777215","m":"配置完立刻出弹幕"}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	sockDir, err := os.MkdirTemp("", "uvu-reload-*")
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

	// Start with default unconfigured Dandanplay (triggers ErrDandanplayCredentialsRequired -> 0 danmaku)
	cfg := config.DefaultConfig()
	cfg.DebugState = true
	cfg.CacheDir = filepath.Join(td, "cache")
	cfg.BangumiCommentsEnabled = false

	eng := app.NewEngine(cfg, ipcClient)
	go func() { _ = eng.Run(ctx) }()

	// Wait for initial load with 0 danmaku
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.Path == videoPath && s.DanmakuCount == 0
	})

	// Also verify /ext/v1/companion/browse returns schema-compliant emptyState.kind=="empty" (never "unconfigured")
	rtDir, err := os.MkdirTemp("", "uvu-br-*")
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
	recs, _ := runtimehub.ListRawRecords(rtDir)
	var secret string
	for _, r := range recs {
		if r.InstanceID == rpcSrv.InstanceID() {
			secret = r.RPCSecret
		}
	}
	httpCli := rpcTestHTTPClient(rpcSrv.RPCNetwork(), rpcSrv.RPCAddr())
	// Verify canonical displayName on online /ext/v1/companion/manifest in both locales
	for _, tc := range []struct {
		loc  string
		want string
	}{
		{"en", rpc.DisplayNameEN},
		{"zh-CN", rpc.DisplayNameZH},
	} {
		mreq, _ := http.NewRequest(http.MethodGet, "http://unix/ext/v1/companion/manifest", nil)
		mreq.Header.Set("Authorization", "Bearer "+secret)
		mreq.Header.Set("X-Mpvhub-Locale", tc.loc)
		mresp, merr := httpCli.Do(mreq)
		if merr != nil {
			t.Fatal(merr)
		}
		var mbody map[string]any
		_ = json.NewDecoder(mresp.Body).Decode(&mbody)
		_ = mresp.Body.Close()
		if mresp.StatusCode != http.StatusOK || mbody["displayName"] != tc.want {
			t.Fatalf("companion manifest (%s) canonical displayName mismatch: status=%d got=%v want=%q", tc.loc, mresp.StatusCode, mbody["displayName"], tc.want)
		}
	}
	req, _ := http.NewRequest(http.MethodGet, "http://unix/ext/v1/companion/browse?target=danmaku&q=Frieren", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("X-Mpvhub-Locale", "en")
	resp, err := httpCli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var browseBody map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&browseBody)
	_ = resp.Body.Close()
	es, _ := browseBody["emptyState"].(map[string]any)
	if es["kind"] != "empty" {
		t.Fatalf("expected schema-compliant emptyState.kind=='empty', got %+v", es)
	}

	// Now user saves valid proxy config in Studio -> ReloadConfigFromFile auto-retries matching on active video!
	cfg.DandanplayUseProxy = true
	cfg.DandanplayProxyURL = srv.URL + "/dandan"
	cfg.DanmakuAllowInsecureHTTP = true
	cfgPath := filepath.Join(td, "uvu_plugin.json")
	rawCfg, _ := json.Marshal(cfg)
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ReloadConfigFromFile(ctx, cfgPath); err != nil {
		t.Fatalf("ReloadConfigFromFile failed: %v", err)
	}

	// Danmaku must load automatically on the active playing video without restarting mpv!
	_ = waitDebugCondition(t, mpvMock.debugEvents, func(s app.DebugSnapshot) bool {
		return s.DanmakuCount == 1 && s.RenderMode == "sub-add"
	})
}

func TestManifestLuaConsistencyAndZeroDeprecatedGateway(t *testing.T) {
	pluginManifest, err := os.ReadFile("../manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	regManifest, err := os.ReadFile("../../../registry/packages/uvu/uvu-anime/manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(pluginManifest) != string(regManifest) {
		t.Fatal("plugins/uvu-anime/manifest.yaml and registry/packages/uvu/uvu-anime/manifest.yaml diverged")
	}
	ms := string(pluginManifest)
	for _, want := range []string{
		"version: 0.2.4",
		"minMpvhubVersion: 0.2.0",
		"adminEntry:",
		"kind: binary",
		"path: scripts/uvu/uvu-anime",
		"default: Shift+c",
		"default: Shift+m",
		"default: Shift+d",
		"default: Shift+j",
		"default: Alt+Shift+j",
		"默认 Shift+D 会覆盖",
	} {
		if !strings.Contains(ms, want) {
			t.Fatalf("manifest.yaml missing expected declaration %q", want)
		}
	}

	luaBytes, err := os.ReadFile("../uvu_plugin.lua")
	if err != nil {
		t.Fatal(err)
	}
	ls := string(luaBytes)
	for _, want := range []string{
		`key_comments = "Shift+c"`,
		`key_manual = "Shift+m"`,
		`key_danmaku = "Shift+d"`,
		`key_sub_prev = "Shift+j"`,
		`key_sec_sub_prev = "Alt+Shift+j"`,
		`user-data/uvu-locale`,
		`host.json`,
	} {
		if !strings.Contains(ls, want) {
			t.Fatalf("uvu_plugin.lua missing expected update %q", want)
		}
	}

	// Ensure zero deprecated legacy gateway remnants across plugins/uvu-anime
	deprecatedNeedle := "unu" + "gateway"
	pluginRoot, err := os.OpenRoot("..")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pluginRoot.Close() }()
	err = fs.WalkDir(pluginRoot.FS(), ".", func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		b, rerr := pluginRoot.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(strings.ToLower(string(b)), deprecatedNeedle) {
			t.Fatalf("deprecated gateway string found in %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
