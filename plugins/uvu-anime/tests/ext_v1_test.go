package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
)

func TestExtV1ValidateAndRenderConfigSecretsAndFieldErrors(t *testing.T) {
	// 1. Secret env var MUST NEVER be written to disk, while existing disk secret & unexposed fields MUST be preserved!
	t.Setenv("UVU_DANDANPLAY_APP_SECRET", "ENV_ONLY_DO_NOT_WRITE")
	diskJSON := `{
  "danmakuOpacity": 0.88,
  "dandanplayProxyApiKey": "DISK_PROXY_KEY_1234",
  "bangumiGatewayApiKey": "DISK_BGM_KEY_5678",
  "hashTimeoutMillis": 7777,
  "__mpvhub_ext_check_sentinel__": "keep-me"
}`
	res := app.ValidateAndRenderConfig(app.AdminValidateRequest{
		Values:          json.RawMessage(`{"danmakuOpacity": 0.72, "dandanplayAppSecret": "", "dandanplayProxyApiKey": ""}`),
		CurrentDiskText: diskJSON,
		ClearSecrets:    []string{"bangumiGatewayApiKey"},
	})
	if !res.Valid || !res.HasSecrets || res.RenderedText == "" {
		t.Fatalf("expected valid renderedText, got %+v", res)
	}
	if !strings.Contains(res.RenderedText, "__mpvhub_ext_check_sentinel__") {
		t.Fatalf("ValidateAndRenderConfig MUST preserve unknown keys from currentDiskText:\n%s", res.RenderedText)
	}
	if strings.Contains(res.RenderedText, "ENV_ONLY_DO_NOT_WRITE") {
		t.Fatalf("env-sourced secret MUST NEVER be written to disk:\n%s", res.RenderedText)
	}
	var saved config.Config
	if err := json.Unmarshal([]byte(res.RenderedText), &saved); err != nil {
		t.Fatalf("renderedText invalid JSON: %v", err)
	}
	if saved.DanmakuOpacity != 0.72 {
		t.Fatalf("expected updated opacity 0.72, got %v", saved.DanmakuOpacity)
	}
	if saved.DandanplayProxyAPIKey != "DISK_PROXY_KEY_1234" {
		t.Fatalf("empty secret field must preserve disk secret, got %q", saved.DandanplayProxyAPIKey)
	}
	if saved.BangumiGatewayAPIKey != "" {
		t.Fatalf("clearSecrets must clear bangumiGatewayApiKey, got %q", saved.BangumiGatewayAPIKey)
	}
	if saved.HashTimeoutMillis != 7777 {
		t.Fatalf("unexposed field hashTimeoutMillis must be preserved from currentDiskText, got %d", saved.HashTimeoutMillis)
	}

	// 2. SanitizedConfigMap & BuildSecretState never leak plaintext secrets
	cfg := config.DefaultConfig()
	cfg.DandanplayProxyAPIKey = "SECRET_ABC1234"
	secState := app.BuildSecretState(cfg)
	if !secState["dandanplayAppSecret"].Configured || secState["dandanplayAppSecret"].Source != "env" {
		t.Fatalf("expected env secret state, got %+v", secState["dandanplayAppSecret"])
	}
	if !secState["dandanplayProxyApiKey"].Configured || secState["dandanplayProxyApiKey"].Source != "file" || secState["dandanplayProxyApiKey"].MaskedHint != "••••1234" {
		t.Fatalf("expected file secret state with masked hint, got %+v", secState["dandanplayProxyApiKey"])
	}
	sanitized := app.SanitizedConfigMap(cfg)
	if sanitized["dandanplayProxyApiKey"] != "" || sanitized["dandanplayAppSecret"] != "" {
		t.Fatalf("SanitizedConfigMap leaked plaintext secret: %+v", sanitized)
	}

	// 3. Invalid fields return structured fieldErrors
	badRes := app.ValidateAndRenderConfig(app.AdminValidateRequest{
		Values: json.RawMessage(`{"danmakuOpacity": 9.9, "networkProxyUrl": "http://user:pass@127.0.0.1:7890"}`),
	})
	if badRes.Valid || badRes.FieldErrors["danmakuOpacity"] == "" || badRes.FieldErrors["networkProxyUrl"] == "" {
		t.Fatalf("expected structured fieldErrors, got %+v", badRes)
	}
}
