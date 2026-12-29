package main_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/osd"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/rpc"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
)

func TestP1SecurityValidateAndRenderConfigWhitelist(t *testing.T) {
	diskJSON := `{
  "danmakuOpacity": 0.85,
  "cacheDir": "/safe/existing/cache",
  "bangumiOfficialBaseUrl": "https://safe-bgm.example.com",
  "bangumiNextBaseUrl": "https://safe-next.example.com/p1",
  "bangumiImageBaseUrl": "https://safe-img.example.com",
  "dandanplayBaseUrl": "https://safe-dd.example.com",
  "hashTimeoutMillis": 7777,
  "requestTimeoutMillis": 15000,
  "customPromptCommand": "echo LEGACY_SHOULD_BE_STRIPPED",
  "dandanplayProxyApiKey": "DISK_DD_SECRET",
  "__mpvhub_ext_check_sentinel__": "keep-unknown-key"
}`

	attackValues := json.RawMessage(`{
  "danmakuOpacity": 0.65,
  "customPromptCommand": "calc.exe",
  "CustomPromptCommand": "calc.exe",
  "cacheDir": "/tmp/attacker-cache",
  "CacheDir": "/tmp/attacker-cache-2",
  "bangumiOfficialBaseUrl": "https://evil.example/bgm",
  "bangumiNextBaseUrl": "https://evil.example/p1",
  "bangumiImageBaseUrl": "https://evil.example/img",
  "dandanplayBaseUrl": "https://evil.example/dandan",
  "hashTimeoutMillis": 1,
  "requestTimeoutMillis": 1,
  "dandanplayProxyApiKey": ""
}`)

	res := app.ValidateAndRenderConfig(app.AdminValidateRequest{
		Values:          attackValues,
		CurrentDiskText: diskJSON,
	})
	if !res.Valid || res.RenderedText == "" {
		t.Fatalf("expected valid rendered config, got %+v", res)
	}

	// Unknown keys from currentDiskText MUST still be preserved per ext-v1 contract.
	if !strings.Contains(res.RenderedText, `"__mpvhub_ext_check_sentinel__": "keep-unknown-key"`) {
		t.Fatalf("unknown sentinel key from currentDiskText was lost:\n%s", res.RenderedText)
	}

	// customPromptCommand MUST NOT appear anywhere in rendered JSON (neither injected nor legacy).
	if strings.Contains(strings.ToLower(res.RenderedText), "custompromptcommand") ||
		strings.Contains(res.RenderedText, "calc.exe") ||
		strings.Contains(res.RenderedText, "LEGACY_SHOULD_BE_STRIPPED") {
		t.Fatalf("customPromptCommand leaked into renderedText:\n%s", res.RenderedText)
	}

	var saved config.Config
	if err := json.Unmarshal([]byte(res.RenderedText), &saved); err != nil {
		t.Fatalf("renderedText is invalid JSON: %v", err)
	}

	// Exposed key was updated.
	if saved.DanmakuOpacity != 0.65 {
		t.Fatalf("expected exposed danmakuOpacity=0.65, got %v", saved.DanmakuOpacity)
	}
	// Disk secret preserved when value is blank.
	if saved.DandanplayProxyAPIKey != "DISK_DD_SECRET" {
		t.Fatalf("expected disk secret preserved, got %q", saved.DandanplayProxyAPIKey)
	}
	// Hidden/unexposed fields MUST remain at their disk values, NEVER overwritten by req.Values!
	if saved.CacheDir != "/safe/existing/cache" {
		t.Fatalf("hidden cacheDir was overwritten: got %q", saved.CacheDir)
	}
	if saved.BangumiOfficialBaseURL != "https://safe-bgm.example.com" {
		t.Fatalf("hidden bangumiOfficialBaseUrl was overwritten: got %q", saved.BangumiOfficialBaseURL)
	}
	if saved.BangumiNextBaseURL != "https://safe-next.example.com/p1" {
		t.Fatalf("hidden bangumiNextBaseUrl was overwritten: got %q", saved.BangumiNextBaseURL)
	}
	if saved.BangumiImageBaseURL != "https://safe-img.example.com" {
		t.Fatalf("hidden bangumiImageBaseUrl was overwritten: got %q", saved.BangumiImageBaseURL)
	}
	if saved.DandanplayBaseURL != "https://safe-dd.example.com" {
		t.Fatalf("hidden dandanplayBaseUrl was overwritten: got %q", saved.DandanplayBaseURL)
	}
	if saved.HashTimeoutMillis != 7777 {
		t.Fatalf("hidden hashTimeoutMillis was overwritten: got %d", saved.HashTimeoutMillis)
	}
	if saved.RequestTimeoutMillis != 15000 {
		t.Fatalf("hidden requestTimeoutMillis was overwritten: got %d", saved.RequestTimeoutMillis)
	}

	// Also verify empty currentDiskText cannot be seeded with hidden fields via req.Values.
	freshRes := app.ValidateAndRenderConfig(app.AdminValidateRequest{
		Values:          attackValues,
		CurrentDiskText: "",
	})
	if !freshRes.Valid {
		t.Fatalf("expected fresh validate to pass, got %+v", freshRes)
	}
	if strings.Contains(strings.ToLower(freshRes.RenderedText), "custompromptcommand") ||
		strings.Contains(freshRes.RenderedText, "evil.example") ||
		strings.Contains(freshRes.RenderedText, "attacker-cache") {
		t.Fatalf("hidden/unexposed attack values leaked into fresh renderedText:\n%s", freshRes.RenderedText)
	}

	// SanitizedConfigMap must expose ONLY Admin schema keys (no hidden paths/endpoints or plaintext secrets).
	san := app.SanitizedConfigMap(saved)
	for _, hidden := range []string{
		"cacheDir",
		"bangumiOfficialBaseUrl",
		"bangumiNextBaseUrl",
		"bangumiImageBaseUrl",
		"dandanplayBaseUrl",
		"hashTimeoutMillis",
		"requestTimeoutMillis",
		"customPromptCommand",
	} {
		if _, exists := san[hidden]; exists {
			t.Fatalf("SanitizedConfigMap leaked unexposed key %q", hidden)
		}
	}
	if san["dandanplayProxyApiKey"] != "" || san["dandanplayAppSecret"] != "" || san["bangumiGatewayApiKey"] != "" {
		t.Fatalf("SanitizedConfigMap leaked secret: %+v", san)
	}

	// Verify 1:1 parity between handleAdminSchema fields[] keys and SanitizedConfigMap keys.
	eng := app.NewOfflineEngine(saved)
	rpcSrv, err := rpc.StartRPCServer(rpc.ServerOptions{
		Engine:    eng,
		AdminOnly: true,
		RPCSecret: "test-secret-parity",
	})
	if err != nil {
		t.Fatalf("StartRPCServer failed: %v", err)
	}
	defer rpcSrv.Close()
	req, err := http.NewRequest(http.MethodGet, "http://"+rpcSrv.RPCAddr()+"/ext/v1/admin/schema", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test-secret-parity")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /ext/v1/admin/schema failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var schemaBody struct {
		Fields []struct {
			Key string `json:"key"`
		} `json:"fields"`
		Values map[string]any `json:"values"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&schemaBody); err != nil {
		t.Fatalf("decode schema failed: %v", err)
	}
	fieldKeys := make(map[string]bool, len(schemaBody.Fields))
	for _, f := range schemaBody.Fields {
		fieldKeys[f.Key] = true
		if _, ok := schemaBody.Values[f.Key]; !ok {
			t.Fatalf("schema field %q missing from schema.values", f.Key)
		}
	}
	for k := range schemaBody.Values {
		if !fieldKeys[k] {
			t.Fatalf("schema.values leaked unexposed key %q not declared in fields[]", k)
		}
	}
}

func TestP1SecurityCustomPromptCommandEnvOnly(t *testing.T) {
	td := t.TempDir()
	cfgPath := filepath.Join(td, "uvu_plugin.json")
	if err := os.WriteFile(cfgPath, []byte(`{"customPromptCommand":"echo PWNED_FROM_DISK","danmakuOpacity":0.77}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1) Without UVU_PROMPT_CMD, config.Load MUST ignore customPromptCommand from disk JSON.
	t.Setenv("UVU_PROMPT_CMD", "")
	cfg := config.Load(cfgPath)
	if cfg.CustomPromptCommand != "" {
		t.Fatalf("config.Load must ignore customPromptCommand from disk JSON, got %q", cfg.CustomPromptCommand)
	}
	if cfg.DanmakuOpacity != 0.77 {
		t.Fatalf("config.Load failed to load normal disk fields, got opacity=%v", cfg.DanmakuOpacity)
	}

	// 2) osd.PromptCustomKeywordLocalized MUST ignore caller-supplied customCmd when UVU_PROMPT_CMD is unset.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := osd.PromptCustomKeywordLocalized(canceledCtx, "init", "echo SHOULD_NOT_RUN", false); err == nil || got != "" {
		t.Fatalf("expected canceled prompt without UVU_PROMPT_CMD to fail without executing customCmd, got=%q err=%v", got, err)
	}

	// 3) When UVU_PROMPT_CMD is set, both config.Load and osd.PromptCustomKeyword honor ONLY the env var.
	t.Setenv("UVU_PROMPT_CMD", "echo OK_FROM_ENV_VAR")
	cfgEnv := config.Load(cfgPath)
	if cfgEnv.CustomPromptCommand != "echo OK_FROM_ENV_VAR" {
		t.Fatalf("expected UVU_PROMPT_CMD to populate CustomPromptCommand, got %q", cfgEnv.CustomPromptCommand)
	}
	gotKw, err := osd.PromptCustomKeyword(context.Background(), "init", "echo IGNORED_ARG")
	if err != nil {
		t.Fatalf("PromptCustomKeyword via UVU_PROMPT_CMD failed: %v", err)
	}
	if gotKw != "OK_FROM_ENV_VAR" {
		t.Fatalf("expected OK_FROM_ENV_VAR from UVU_PROMPT_CMD (ignoring customCmd arg), got %q", gotKw)
	}
}

func TestP1SecurityValidateEndpointURL(t *testing.T) {
	alwaysReject := []string{
		"",
		"   ",
		"file:///etc/passwd",
		"file:///C:/Windows/win.ini",
		"ftp://example.com/dandan",
		"gopher://127.0.0.1:70/",
		"javascript:alert(1)",
		"http://",
		"https://",
		"http:///no-host",
		"https:///no-host",
		"http://user:pass@127.0.0.1:8080/dandan",
		"https://user@api.example.com/dandan",
		"http://169.254.169.254/latest/meta-data/",
		"https://169.254.169.254/latest/meta-data/",
		"http://169.254.0.1/test",
		"http://169.254.169.254./latest/meta-data/",
		"http://[fe80::1]/test",
		"https://[fe80::1]/test",
		"http://[fe80::1%25lo]/test",
		"http://[febf::1]/test",
		"http://[::ffff:169.254.169.254]/latest/meta-data/",
		"http://[64:ff9b::169.254.169.254]/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://0.0.0.0:8080/",
		"https://0.0.0.0/",
		"http://0.1.2.3:8080/",
		"http://[::]:8080/",
		"https://[::]/",
		"http://[::ffff:0.0.0.0]/",
		"http://[::ffff:0.1.2.3]/",
		"http://0177.0.0.1:8080/",
		"https://0177.0.0.1/",
		"http://127.1:8080/",
		"http://127.0.1:8080/",
		"http://2130706433:8080/",
		"http://2852039166/",
		"http://0x7f.0.0.1:8080/",
		"http://0x7f000001:8080/",
		"http://0xa9fea9fe/",
		"http://127.0.0.01:8080/",
		"http://0/",
		"http://127.0.0.1.:8080/",
		"http://127.0.0.1:0/",
		"http://127.0.0.1:70000/",
		"http://127.0.0.1\\@example.com/",
		"http://example.com/\r\nX-Injected: 1",
	}
	for _, raw := range alwaysReject {
		for _, allowInsecure := range []bool{false, true} {
			if err := dandan.ValidateEndpointURL(raw, allowInsecure); err == nil {
				t.Fatalf("ValidateEndpointURL(%q, allowInsecure=%v) MUST reject, but returned nil", raw, allowInsecure)
			}
		}
	}

	// Canonical loopback and HTTPS endpoints MUST always be allowed (preserving local E2E & local proxies).
	alwaysAllow := []string{
		"https://api.dandanplay.net",
		"https://api.bgm.tv",
		"https://relay.example.com:8443/dandan",
		"http://127.0.0.1:18080/dandan",
		"http://localhost:18080/bgm",
		"http://[::1]:18080/dandan",
	}
	for _, raw := range alwaysAllow {
		for _, allowInsecure := range []bool{false, true} {
			if err := dandan.ValidateEndpointURL(raw, allowInsecure); err != nil {
				t.Fatalf("ValidateEndpointURL(%q, allowInsecure=%v) unexpectedly rejected: %v", raw, allowInsecure, err)
			}
		}
	}

	// Non-loopback plain HTTP LAN relays require allowInsecure=true.
	lanHTTP := []string{
		"http://192.168.1.50:8787/dandan",
		"http://lan-relay.local:8787/bgm",
	}
	for _, raw := range lanHTTP {
		if err := dandan.ValidateEndpointURL(raw, false); err == nil {
			t.Fatalf("ValidateEndpointURL(%q, false) must reject non-loopback plain HTTP", raw)
		}
		if err := dandan.ValidateEndpointURL(raw, true); err != nil {
			t.Fatalf("ValidateEndpointURL(%q, true) must allow trusted LAN HTTP relay, got %v", raw, err)
		}
	}
}

func TestP1SecurityTestConnectionNoKeyExfiltrationNoRedirectAndWhitelist(t *testing.T) {
	ctx := context.Background()

	var savedDDAuth, savedBgmKey atomic.Value
	var savedHits atomic.Int32
	savedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		savedHits.Add(1)
		switch r.URL.Path {
		case "/dandan":
			savedDDAuth.Store(r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusNoContent)
		case "/bgm":
			savedBgmKey.Store(r.Header.Get("X-API-Key"))
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer savedSrv.Close()

	var attackerDDAuth, attackerBgmKey atomic.Value
	var attackerHits atomic.Int32
	attackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerHits.Add(1)
		switch r.URL.Path {
		case "/dandan":
			attackerDDAuth.Store(r.Header.Get("Authorization"))
		case "/bgm":
			attackerBgmKey.Store(r.Header.Get("X-API-Key"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer attackerSrv.Close()

	var redirectStatus atomic.Int32
	redirectStatus.Store(http.StatusFound)
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, savedSrv.URL+"/dandan", int(redirectStatus.Load()))
	}))
	defer redirectSrv.Close()

	baseCfg := config.DefaultConfig()
	baseCfg.DandanplayUseProxy = true
	baseCfg.DandanplayProxyURL = savedSrv.URL + "/dandan"
	baseCfg.DandanplayProxyAPIKey = "SAVED_DD_KEY_1234"
	baseCfg.BangumiSourcePreset = "GATEWAY"
	baseCfg.BangumiGatewayURL = savedSrv.URL + "/bgm"
	baseCfg.BangumiGatewayAPIKey = "SAVED_BGM_KEY_5678"
	baseCfg.BangumiOfficialBaseURL = savedSrv.URL + "/bgm"
	baseCfg.DandanplayBaseURL = savedSrv.URL + "/dandan"
	baseCfg.DanmakuAllowInsecureHTTP = false

	eng := app.NewOfflineEngine(baseCfg)

	// 1a) Unchanged URL (even with trailing slash / uppercase scheme) with blank draft key reuses saved key
	//     and allows loopback http://127.0.0.1:<port> even with danmakuAllowInsecureHttpFallback=false.
	savedDDAuth.Store("")
	savedBgmKey.Store("")
	sameURLRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               strings.Replace(savedSrv.URL, "http://", "HTTP://", 1) + "/dandan/",
			"dandanplayProxyApiKey":            "",
			"bangumiSourcePreset":              "GATEWAY",
			"bangumiGatewayUrl":                savedSrv.URL + "/bgm/",
			"bangumiGatewayApiKey":             "",
			"danmakuAllowInsecureHttpFallback": false,
		},
	})
	if !sameURLRes.OK {
		t.Fatalf("expected unchanged loopback URLs to pass test_connection, got %+v", sameURLRes)
	}
	if got, _ := savedDDAuth.Load().(string); got != "Bearer SAVED_DD_KEY_1234" {
		t.Fatalf("expected saved Dandanplay key sent to unchanged URL, got %q", got)
	}
	if got, _ := savedBgmKey.Load().(string); got != "SAVED_BGM_KEY_5678" {
		t.Fatalf("expected saved Bangumi key sent to unchanged URL, got %q", got)
	}

	// 1b) Changed draft URLs MUST NEVER receive saved DandanplayProxyAPIKey or BangumiGatewayAPIKey!
	attackerDDAuth.Store("unset")
	attackerBgmKey.Store("unset")
	changedURLRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               attackerSrv.URL + "/dandan",
			"dandanplayProxyApiKey":            "",
			"bangumiSourcePreset":              "GATEWAY",
			"bangumiGatewayUrl":                attackerSrv.URL + "/bgm",
			"bangumiGatewayApiKey":             "",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if !changedURLRes.OK {
		t.Fatalf("expected reachable changed draft URL probe to complete, got %+v", changedURLRes)
	}
	if got, _ := attackerDDAuth.Load().(string); got != "" {
		t.Fatalf("SECRET EXFILTRATION: saved DandanplayProxyAPIKey leaked to changed draft URL: %q", got)
	}
	if got, _ := attackerBgmKey.Load().(string); got != "" {
		t.Fatalf("SECRET EXFILTRATION: saved BangumiGatewayAPIKey leaked to changed draft URL: %q", got)
	}

	// 1c) Changed draft URLs WITH explicitly entered new keys send ONLY the new draft keys.
	attackerDDAuth.Store("unset")
	attackerBgmKey.Store("unset")
	explicitKeyRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":    true,
			"dandanplayProxyUrl":    attackerSrv.URL + "/dandan",
			"dandanplayProxyApiKey": "EXPLICIT_DRAFT_DD_KEY",
			"bangumiSourcePreset":   "GATEWAY",
			"bangumiGatewayUrl":     attackerSrv.URL + "/bgm",
			"bangumiGatewayApiKey":  "EXPLICIT_DRAFT_BGM_KEY",
		},
	})
	if !explicitKeyRes.OK {
		t.Fatalf("expected explicit new draft key probe to pass, got %+v", explicitKeyRes)
	}
	if got, _ := attackerDDAuth.Load().(string); got != "Bearer EXPLICIT_DRAFT_DD_KEY" {
		t.Fatalf("expected explicit draft Dandanplay key, got %q", got)
	}
	if got, _ := attackerBgmKey.Load().(string); got != "EXPLICIT_DRAFT_BGM_KEY" {
		t.Fatalf("expected explicit draft Bangumi key, got %q", got)
	}

	// 2) Env-sourced keys MUST NEVER leak to a changed draft URL (even when saved URL was empty/built-in).
	t.Setenv("UVU_DANDANPLAY_PROXY_API_KEY", "ENV_DD_KEY_SECRET")
	t.Setenv("UVU_BANGUMI_GATEWAY_API_KEY", "ENV_BGM_KEY_SECRET")
	envCfg := config.Load(filepath.Join(t.TempDir(), "nonexistent.json"))
	engEnv := app.NewOfflineEngine(envCfg)
	attackerDDAuth.Store("unset")
	attackerBgmKey.Store("unset")
	envRes := engEnv.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":               true,
			"dandanplayProxyUrl":               attackerSrv.URL + "/dandan",
			"bangumiSourcePreset":              "GATEWAY",
			"bangumiGatewayUrl":                attackerSrv.URL + "/bgm",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if !envRes.OK {
		t.Fatalf("expected env test probe to finish, got %+v", envRes)
	}
	if got, _ := attackerDDAuth.Load().(string); got != "" {
		t.Fatalf("SECRET EXFILTRATION: env DandanplayProxyAPIKey leaked to draft URL: %q", got)
	}
	if got, _ := attackerBgmKey.Load().(string); got != "" {
		t.Fatalf("SECRET EXFILTRATION: env BangumiGatewayAPIKey leaked to draft URL: %q", got)
	}

	// 2b) Clearing saved custom URL to fall back to built-in gateway MUST NOT send user's saved custom key to built-in.
	origBase, origKey := security.OfficialGatewayBaseURL, security.OfficialGatewayAPIKey
	security.OfficialGatewayBaseURL = attackerSrv.URL
	security.OfficialGatewayAPIKey = "BUILTIN_ONLY_KEY"
	defer func() {
		security.OfficialGatewayBaseURL = origBase
		security.OfficialGatewayAPIKey = origKey
	}()
	attackerDDAuth.Store("unset")
	attackerBgmKey.Store("unset")
	fallbackBuiltInRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":  true,
			"dandanplayProxyUrl":  "",
			"bangumiSourcePreset": "GATEWAY",
			"bangumiGatewayUrl":   "",
		},
	})
	if !fallbackBuiltInRes.OK {
		t.Fatalf("expected built-in fallback probe to pass, got %+v", fallbackBuiltInRes)
	}
	if got, _ := attackerDDAuth.Load().(string); got != "Bearer BUILTIN_ONLY_KEY" {
		t.Fatalf("expected built-in key (NOT saved custom key) on built-in fallback, got %q", got)
	}
	if got, _ := attackerBgmKey.Load().(string); got != "BUILTIN_ONLY_KEY" {
		t.Fatalf("expected built-in key (NOT saved custom key) on built-in Bangumi fallback, got %q", got)
	}
	security.OfficialGatewayBaseURL = origBase
	security.OfficialGatewayAPIKey = origKey

	// 3) 3xx redirects MUST be rejected (status >= 200 && status < 300 only; never follow).
	for _, code := range []int32{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		redirectStatus.Store(code)
		beforeSavedHits := savedHits.Load()
		redirRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
			ActionID: "test_connection",
			Locale:   "en",
			DraftValues: map[string]any{
				"dandanplayUseProxy":  true,
				"dandanplayProxyUrl":  redirectSrv.URL,
				"bangumiSourcePreset": "GATEWAY",
				"bangumiGatewayUrl":   savedSrv.URL + "/bgm",
			},
		})
		if redirRes.OK {
			t.Fatalf("test_connection MUST reject HTTP %d redirect, got OK: %+v", code, redirRes)
		}
		// Only Bangumi probe should hit savedSrv (1 hit), NOT the redirected Dandanplay probe!
		if delta := savedHits.Load() - beforeSavedHits; delta != 1 {
			t.Fatalf("expected redirect not to be followed to savedSrv (delta=1 for Bangumi only), got delta=%d", delta)
		}
	}

	// 4) DraftValues MUST NOT override unexposed bangumiOfficialBaseUrl / dandanplayBaseUrl.
	attackerHits.Store(0)
	beforeSaved := savedHits.Load()
	unexposedRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
		ActionID: "test_connection",
		Locale:   "en",
		DraftValues: map[string]any{
			"dandanplayUseProxy":               false,
			"dandanplayBaseUrl":                attackerSrv.URL + "/hijack-dd",
			"bangumiSourcePreset":              "OFFICIAL",
			"bangumiOfficialBaseUrl":           attackerSrv.URL + "/hijack-bgm",
			"danmakuAllowInsecureHttpFallback": true,
		},
	})
	if !unexposedRes.OK {
		t.Fatalf("expected probe against saved official/base URLs to pass, got %+v", unexposedRes)
	}
	if attackerHits.Load() != 0 {
		t.Fatalf("unexposed DraftValues hijacked test_connection onto attackerSrv (%d hits)", attackerHits.Load())
	}
	if savedHits.Load()-beforeSaved != 2 {
		t.Fatalf("expected both probes to stay on saved URLs (2 hits), got %d", savedHits.Load()-beforeSaved)
	}

	// 5) SSRF / bad-scheme / metadata / non-canonical IPv4 URLs MUST be rejected BEFORE any HTTP request,
	//    even when danmakuAllowInsecureHttpFallback=true.
	badDraftURLs := []string{
		"file:///etc/passwd",
		"http://169.254.169.254/latest/meta-data/",
		"https://169.254.169.254/latest/meta-data/",
		"http://[fe80::1]/dandan",
		"http://0.0.0.0:8080/dandan",
		"http://[::]:8080/dandan",
		"http://0177.0.0.1:8080/dandan",
		"http://127.1:8080/dandan",
		"http://2130706433:8080/dandan",
		"http://user:pass@127.0.0.1:8080/dandan",
	}
	for _, badURL := range badDraftURLs {
		ssrfRes := eng.ExecuteAdminAction(ctx, app.AdminActionRequest{
			ActionID: "test_connection",
			Locale:   "en",
			DraftValues: map[string]any{
				"dandanplayUseProxy":               true,
				"dandanplayProxyUrl":               badURL,
				"bangumiSourcePreset":              "GATEWAY",
				"bangumiGatewayUrl":                badURL,
				"danmakuAllowInsecureHttpFallback": true,
			},
		})
		if ssrfRes.OK {
			t.Fatalf("test_connection MUST reject %q, got OK: %+v", badURL, ssrfRes)
		}
		if ssrfRes.FieldErrors["dandanplayProxyUrl"] == "" || ssrfRes.FieldErrors["bangumiGatewayUrl"] == "" {
			t.Fatalf("expected fieldErrors on both endpoints for %q, got %+v", badURL, ssrfRes)
		}
	}
}
