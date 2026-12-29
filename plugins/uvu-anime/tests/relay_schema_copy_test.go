package main_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/rpc"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
)

func TestAdminSchemaRelayCopyBranchesOnBuiltInRelayAvailability(t *testing.T) {
	origBase := security.OfficialGatewayBaseURL
	origDandan := security.OfficialDandanplayProxyURL
	origBangumi := security.OfficialBangumiGatewayURL
	t.Cleanup(func() {
		security.OfficialGatewayBaseURL = origBase
		security.OfficialDandanplayProxyURL = origDandan
		security.OfficialBangumiGatewayURL = origBangumi
	})

	cfg := config.DefaultConfig()
	cfg.CacheDir = t.TempDir()
	eng := app.NewOfflineEngine(cfg)
	secret := runtimehub.NewID(32)
	srv, err := rpc.StartRPCServer(rpc.ServerOptions{
		Engine:    eng,
		AdminOnly: true,
		RPCSecret: secret,
	})
	if err != nil {
		t.Fatalf("StartRPCServer failed: %v", err)
	}
	defer srv.Close()

	client := rpcTestHTTPClient(srv.RPCNetwork(), srv.RPCAddr())
	fetchSchemaFields := func(locale string) map[string]map[string]any {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "http://unix/ext/v1/admin/schema", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("X-Mpvhub-Locale", locale)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET /admin/schema (%s) failed: %v", locale, err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /admin/schema (%s) status=%d", locale, resp.StatusCode)
		}
		var doc struct {
			Fields []map[string]any `json:"fields"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
			t.Fatal(err)
		}
		out := make(map[string]map[string]any, len(doc.Fields))
		for _, f := range doc.Fields {
			if k, ok := f["key"].(string); ok {
				out[k] = f
			}
		}
		return out
	}

	relayKeys := []string{
		"dandanplayUseProxy",
		"dandanplayProxyUrl",
		"dandanplayProxyApiKey",
		"bangumiGatewayUrl",
		"bangumiGatewayApiKey",
	}

	// 1) Open-source / local build (no official built-in relay injected)
	security.OfficialGatewayBaseURL = ""
	security.OfficialDandanplayProxyURL = ""
	security.OfficialBangumiGatewayURL = ""

	for _, tc := range []struct {
		locale    string
		forbidden []string
		mustHave  map[string]string
	}{
		{
			locale:    "en",
			forbidden: []string{"Leave URL blank for built-in relay", "Blank = built-in relay", "use the built-in relay", "use built-in relay", "use built-in key"},
			mustHave: map[string]string{
				"dandanplayUseProxy":    "self-hosted cfdanban",
				"dandanplayProxyUrl":    "Required when cfdanban relay is enabled",
				"dandanplayProxyApiKey": "self-hosted cfdanban",
				"bangumiGatewayUrl":     "Required when GATEWAY is selected",
				"bangumiGatewayApiKey":  "self-hosted Bangumi gateway",
			},
		},
		{
			locale:    "zh-CN",
			forbidden: []string{"留空下方地址即自动用内置网关", "留空使用内置网关", "自动使用内置官方网关", "自动使用内置网关 Key"},
			mustHave: map[string]string{
				"dandanplayUseProxy":    "未内置官方网关",
				"dandanplayProxyUrl":    "未内置官方网关",
				"dandanplayProxyApiKey": "自建 cfdanban",
				"bangumiGatewayUrl":     "未内置官方网关",
				"bangumiGatewayApiKey":  "自建 Bangumi 网关",
			},
		},
	} {
		fields := fetchSchemaFields(tc.locale)
		for _, key := range relayKeys {
			f, ok := fields[key]
			if !ok {
				t.Fatalf("missing field %q in %s schema", key, tc.locale)
			}
			desc, _ := f["description"].(string)
			ph, _ := f["placeholder"].(string)
			combined := desc + "\n" + ph
			for _, bad := range tc.forbidden {
				if containsSub(combined, bad) {
					t.Fatalf("local build (%s) field %q leaked built-in relay claim %q in %q", tc.locale, key, bad, combined)
				}
			}
			if want := tc.mustHave[key]; want != "" && !containsSub(combined, want) {
				t.Fatalf("local build (%s) field %q missing expected guidance %q in %q", tc.locale, key, want, combined)
			}
		}
	}

	// 2) Simulated release build with official built-in relay injected
	security.OfficialGatewayBaseURL = "https://relay.example.com"
	for _, tc := range []struct {
		locale   string
		mustHave map[string]string
	}{
		{
			locale: "en",
			mustHave: map[string]string{
				"dandanplayUseProxy":    "Leave URL blank for built-in relay",
				"dandanplayProxyUrl":    "Blank = built-in relay",
				"dandanplayProxyApiKey": "use built-in key",
				"bangumiGatewayUrl":     "Blank = built-in relay",
				"bangumiGatewayApiKey":  "use built-in key",
			},
		},
		{
			locale: "zh-CN",
			mustHave: map[string]string{
				"dandanplayUseProxy":    "内置网关",
				"dandanplayProxyUrl":    "留空使用内置网关",
				"dandanplayProxyApiKey": "内置网关 Key",
				"bangumiGatewayUrl":     "留空使用内置网关",
				"bangumiGatewayApiKey":  "内置网关 Key",
			},
		},
	} {
		fields := fetchSchemaFields(tc.locale)
		for key, want := range tc.mustHave {
			f := fields[key]
			desc, _ := f["description"].(string)
			ph, _ := f["placeholder"].(string)
			if !containsSub(desc+"\n"+ph, want) {
				t.Fatalf("release build (%s) field %q expected built-in relay text %q, got desc=%q placeholder=%q", tc.locale, key, want, desc, ph)
			}
		}
	}
}

func containsSub(s, sub string) bool {
	if sub == "" {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
