package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
)

// ExtensionActionRequest triggers plugin-owned Companion actions via POST /ext/v1/companion/action.
type ExtensionActionRequest struct {
	ActionID string  `json:"actionId"` // toggle_danmaku | offset_delta
	Value    float64 `json:"value,omitempty"`
	Locale   string  `json:"-"`
}

// AdminActionRequest triggers plugin-owned Admin actions via POST /ext/v1/admin/action.
type AdminActionRequest struct {
	ActionID    string         `json:"actionId"` // clear_cache | test_connection
	DraftValues map[string]any `json:"draftValues,omitempty"`
	Locale      string         `json:"locale,omitempty"`
}

type AdminActionResult struct {
	OK            bool              `json:"ok"`
	Message       string            `json:"message"`
	FieldErrors   map[string]string `json:"fieldErrors,omitempty"`
	RefreshSchema bool              `json:"refreshSchema,omitempty"`
}

// ExecuteExtensionAction executes plugin-owned Companion actions (NOT mpv window playback).
func (e *Engine) ExecuteExtensionAction(ctx context.Context, act ExtensionActionRequest) (LiveStateSnapshot, string, error) {
	if e.offline {
		return LiveStateSnapshot{}, "", ErrOfflineAdminOnly
	}
	zh := isZhLocale(act.Locale)
	var snap LiveStateSnapshot
	var msg string
	var actErr error
	err := e.runSync(ctx, func() {
		runCtx := e.runCtx
		if runCtx == nil {
			runCtx = ctx
		}
		switch act.ActionID {
		case "offset_delta":
			delta := math.Max(-10, math.Min(10, act.Value))
			e.applyOffsetDelta(runCtx, delta)
			msg = fmt.Sprintf(pickLocaleText(zh, "时间偏移 %+.1fs", "Offset %+.1fs"), config.ClampOffsetSec(e.sessionOffsetSec))
		case "toggle_danmaku":
			e.dispatchCommand(runCtx, "toggle_danmaku", "")
			if e.cfg.DanmakuEnabled {
				msg = pickLocaleText(zh, "弹幕已开启", "Danmaku enabled")
			} else {
				msg = pickLocaleText(zh, "弹幕已关闭", "Danmaku disabled")
			}
		default:
			actErr = fmt.Errorf("unsupported extension action %q", act.ActionID)
			return
		}
		snap = e.buildLiveStateLocked()
	})
	if err != nil {
		return snap, "", err
	}
	return snap, msg, actErr
}

// normalizeEndpointForKeyMatch canonicalizes an HTTP(S) endpoint URL (scheme, lowercase host,
// default-port elision, trailing slash removal) so test_connection can reliably detect whether
// a draft URL matches the previously saved endpoint before reusing saved/env API keys.
func normalizeEndpointForKeyMatch(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return strings.TrimRight(strings.ToLower(trimmed), "/")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(strings.TrimRight(u.Hostname(), "."))
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostPort := host
	if port != "" {
		hostPort = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		hostPort = "[" + host + "]"
	}
	p := strings.TrimRight(u.EscapedPath(), "/")
	out := scheme + "://" + hostPort + p
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

func sameNormalizedEndpointURL(a, b string) bool {
	na := normalizeEndpointForKeyMatch(a)
	nb := normalizeEndpointForKeyMatch(b)
	return na != "" && nb != "" && na == nb
}

type connectionProbeSpec struct {
	label          string
	targetURL      string
	authHeader     string
	authValue      string
	isGateway      bool
	isBuiltIn      bool
	hasProxy       bool
	apiKeyField    string
	isDandanProxy  bool
	skipSummaryMsg string
}

type connectionProbeOutcome struct {
	ok         bool
	summary    string
	fieldKey   string
	fieldError string
}

// formatNetworkErrorText translates cryptic Go net/http transport errors into actionable bilingual advice.
func formatNetworkErrorText(err error, hasProxy bool, zh bool) string {
	if err == nil {
		return ""
	}
	raw := err.Error()
	low := strings.ToLower(raw)

	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) || strings.Contains(low, "timeout") {
		if hasProxy {
			return pickLocaleText(zh, "连接超时（请确认本地代理软件已启动，或清空代理后重试）", "connection timed out (check if your proxy client is running, or clear proxy URL)")
		}
		return pickLocaleText(zh, "连接超时（当前网络直连较慢或受限，可尝试开启代理或切换数据源）", "connection timed out (direct network slow or blocked; try a proxy or relay)")
	}
	if strings.Contains(low, "connection refused") || strings.Contains(low, "actively refused") {
		if hasProxy {
			return pickLocaleText(zh, "代理连接被拒绝（请确认代理软件已运行且端口填写正确）", "proxy connection refused (ensure your proxy client is running on that port)")
		}
		return pickLocaleText(zh, "服务器拒绝连接（请检查地址与端口是否正确）", "connection refused by server (verify URL and port)")
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) || strings.Contains(low, "no such host") || strings.Contains(low, "temporary failure in name resolution") {
		return pickLocaleText(zh, "域名解析失败（请检查网络连接或地址拼写）", "DNS lookup failed (check internet connection or URL spelling)")
	}
	if strings.Contains(low, "x509:") || strings.Contains(low, "tls:") || strings.Contains(low, "certificate") {
		return pickLocaleText(zh, "TLS 证书校验失败（请检查系统时间、代理 HTTPS 设置或网关地址）", "TLS certificate verification failed (check system clock, proxy, or gateway URL)")
	}
	if strings.Contains(low, "eof") || strings.Contains(low, "connection reset") {
		return pickLocaleText(zh, "连接被对端中断（可能是网络波动或直连被阻断，建议尝试代理/网关）", "connection reset by peer (network issue or blocked; try a proxy or relay)")
	}
	return pickLocaleText(zh, "连接失败", "connection failed") + " (" + raw + ")"
}

func classifyProbeHTTPStatus(spec connectionProbeSpec, statusCode int, ms int64, zh bool) connectionProbeOutcome {
	if statusCode >= 200 && statusCode < 300 {
		return connectionProbeOutcome{
			ok:      true,
			summary: fmt.Sprintf("%s: OK (HTTP %d, %dms)", spec.label, statusCode, ms),
		}
	}
	if statusCode >= 300 && statusCode < 400 {
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (HTTP %d, %dms)", spec.label, pickLocaleText(zh, "收到重定向响应，请填写最终直达地址", "redirect not followed; use final target URL"), statusCode, ms),
		}
	}
	// Direct API root endpoints (non-gateway) may not implement HEAD / and return 404/405 while reachable.
	if !spec.isGateway && (statusCode == http.StatusNotFound || statusCode == http.StatusMethodNotAllowed) {
		return connectionProbeOutcome{
			ok:      true,
			summary: fmt.Sprintf("%s: %s (HTTP %d, %dms)", spec.label, pickLocaleText(zh, "可达", "reachable"), statusCode, ms),
		}
	}
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		fe := pickLocaleText(zh,
			"网关鉴权失败（HTTP 401/403），请检查 API Key 是否正确",
			"Gateway authentication failed (HTTP 401/403); check your API key")
		if spec.isBuiltIn {
			fe = pickLocaleText(zh,
				"内置共享网关密钥已轮换或失效，请在商店升级 uvu-anime，或改填自有凭证/自建 cfdanban 网关",
				"Built-in gateway key rotated or rejected; upgrade uvu-anime in Store, or enter your own credentials / self-hosted cfdanban")
		}
		return connectionProbeOutcome{
			ok:         false,
			summary:    fmt.Sprintf("%s: %s (HTTP %d, %dms)", spec.label, pickLocaleText(zh, "鉴权失败", "auth failed"), statusCode, ms),
			fieldKey:   spec.apiKeyField,
			fieldError: fe,
		}
	case http.StatusTooManyRequests:
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (HTTP 429, %dms)", spec.label, pickLocaleText(zh, "请求限流，请稍后再试", "rate limited, retry shortly"), ms),
		}
	case http.StatusServiceUnavailable:
		detail := pickLocaleText(zh, "服务暂不可用", "service unavailable")
		if spec.isDandanProxy {
			detail = pickLocaleText(zh, "网关未配置上游弹弹play AppID/AppSecret", "gateway missing upstream Dandanplay AppID/AppSecret")
		}
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (HTTP 503, %dms)", spec.label, detail, ms),
		}
	default:
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (HTTP %d, %dms)", spec.label, pickLocaleText(zh, "连接失败", "failed"), statusCode, ms),
		}
	}
}

func runConnectionProbe(ctx context.Context, client *http.Client, spec connectionProbeSpec, zh bool) connectionProbeOutcome {
	if spec.skipSummaryMsg != "" {
		return connectionProbeOutcome{ok: true, summary: spec.skipSummaryMsg}
	}
	httpReq, rerr := http.NewRequestWithContext(ctx, http.MethodHead, spec.targetURL, nil)
	if rerr != nil {
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s (%v)", spec.label, pickLocaleText(zh, "无效地址", "invalid URL"), rerr),
		}
	}
	httpReq.Header.Set("User-Agent", security.UserAgent())
	if spec.authHeader != "" && spec.authValue != "" {
		httpReq.Header.Set(spec.authHeader, spec.authValue)
	}
	start := time.Now()
	resp, derr := client.Do(httpReq)
	if derr != nil {
		return connectionProbeOutcome{
			ok:      false,
			summary: fmt.Sprintf("%s: %s", spec.label, formatNetworkErrorText(derr, spec.hasProxy, zh)),
		}
	}
	_ = resp.Body.Close()
	return classifyProbeHTTPStatus(spec, resp.StatusCode, time.Since(start).Milliseconds(), zh)
}

func (e *Engine) executeClearCacheAction(ctx context.Context, zh bool) AdminActionResult {
	if svc := e.svc(); svc != nil {
		if svc.cache != nil {
			svc.cache.Clear()
		}
		if svc.dandan != nil {
			svc.dandan.ClearCache()
		}
		if clearer, ok := svc.catalog.(interface{ ClearCache() }); ok {
			clearer.ClearCache()
		}
		if clearer, ok := svc.comments.(interface{ ClearCache() }); ok {
			clearer.ClearCache()
		}
	}
	if !e.offline {
		_ = e.runSync(ctx, func() {
			runCtx := e.runCtx
			if runCtx == nil {
				runCtx = ctx
			}
			e.resetCommentsStateForAutoClearLocked()
			if e.currentPath != "" && e.cfg.BangumiCommentsEnabled {
				e.reloadCommentsAttribution(runCtx)
			}
		})
		return AdminActionResult{
			OK:            true,
			Message:       pickLocaleText(zh, "已清空本地弹幕与 Bangumi 缓存并重新触发归属", "Cleared local danmaku & Bangumi caches and refreshed matching"),
			RefreshSchema: true,
		}
	}
	return AdminActionResult{
		OK:            true,
		Message:       pickLocaleText(zh, "已清空本地弹幕与 Bangumi 匹配缓存", "Cleared local danmaku & Bangumi match caches"),
		RefreshSchema: true,
	}
}

// applyDraftConnectionValues strictly whitelists ONLY exposed Admin schema keys (never allowing
// unexposed overrides such as bangumiOfficialBaseUrl, bangumiNextBaseUrl, bangumiImageBaseUrl,
// dandanplayBaseUrl, cacheDir, or customPromptCommand).
func applyDraftConnectionValues(draftCfg *config.Config, draftValues map[string]any, zh bool) (draftBgmKeyProvided, draftDandanKeyProvided bool, errRes *AdminActionResult) {
	if draftValues == nil {
		return false, false, nil
	}
	if rawProxy, ok := draftValues["networkProxyUrl"].(string); ok {
		if strings.TrimSpace(rawProxy) != "" {
			norm, valid := config.ValidateNetworkProxyURL(rawProxy)
			if !valid {
				msg := pickLocaleText(zh,
					"代理地址必须为 http://host:port 或 socks5://host:port（禁止携带账号密码）",
					"Proxy URL must be http://host:port or socks5://host:port (no embedded credentials)")
				return false, false, &AdminActionResult{
					OK:          false,
					Message:     pickLocaleText(zh, "全局代理格式错误", "Invalid global network proxy URL"),
					FieldErrors: map[string]string{"networkProxyUrl": msg},
				}
			}
			draftCfg.NetworkProxyURL = norm
		} else {
			draftCfg.NetworkProxyURL = ""
		}
	}
	if preset, ok := draftValues["bangumiSourcePreset"].(string); ok && strings.TrimSpace(preset) != "" {
		draftCfg.BangumiSourcePreset = strings.ToUpper(strings.TrimSpace(preset))
	}
	if gw, ok := draftValues["bangumiGatewayUrl"].(string); ok {
		draftCfg.BangumiGatewayURL = strings.TrimSpace(gw)
	}
	if gwKey, ok := draftValues["bangumiGatewayApiKey"].(string); ok && strings.TrimSpace(gwKey) != "" {
		draftCfg.BangumiGatewayAPIKey = strings.TrimSpace(gwKey)
		draftBgmKeyProvided = true
	}
	if useProxy, ok := draftValues["dandanplayUseProxy"].(bool); ok {
		draftCfg.DandanplayUseProxy = useProxy
	}
	if dProxy, ok := draftValues["dandanplayProxyUrl"].(string); ok {
		draftCfg.DandanplayProxyURL = strings.TrimSpace(dProxy)
	}
	if dProxyKey, ok := draftValues["dandanplayProxyApiKey"].(string); ok && strings.TrimSpace(dProxyKey) != "" {
		draftCfg.DandanplayProxyAPIKey = strings.TrimSpace(dProxyKey)
		draftDandanKeyProvided = true
	}
	if appID, ok := draftValues["dandanplayAppId"].(string); ok {
		draftCfg.DandanplayAppID = strings.TrimSpace(appID)
	}
	if appSecret, ok := draftValues["dandanplayAppSecret"].(string); ok && strings.TrimSpace(appSecret) != "" {
		draftCfg.DandanplayAppSecret = strings.TrimSpace(appSecret)
	}
	if allowInsec, ok := draftValues["danmakuAllowInsecureHttpFallback"].(bool); ok {
		draftCfg.DanmakuAllowInsecureHTTP = allowInsec
	}
	return draftBgmKeyProvided, draftDandanKeyProvided, nil
}

// scrubChangedEndpointSecrets ensures previously saved/env API keys are NEVER transmitted
// to a different draft endpoint URL.
func scrubChangedEndpointSecrets(savedCfg config.Config, draftCfg *config.Config, builtInDandan, builtInBgm string, draftBgmKeyProvided, draftDandanKeyProvided bool) {
	savedDandan := strings.TrimSpace(savedCfg.DandanplayProxyURL)
	if savedDandan == "" {
		savedDandan = builtInDandan
	}
	draftDandan := strings.TrimSpace(draftCfg.DandanplayProxyURL)
	if draftDandan == "" {
		draftDandan = builtInDandan
	}
	if !draftDandanKeyProvided && !sameNormalizedEndpointURL(savedDandan, draftDandan) {
		draftCfg.DandanplayProxyAPIKey = ""
	}

	savedBgm := strings.TrimSpace(savedCfg.BangumiGatewayURL)
	if savedBgm == "" {
		savedBgm = builtInBgm
	}
	draftBgm := strings.TrimSpace(draftCfg.BangumiGatewayURL)
	if draftBgm == "" {
		draftBgm = builtInBgm
	}
	if !draftBgmKeyProvided && !sameNormalizedEndpointURL(savedBgm, draftBgm) {
		draftCfg.BangumiGatewayAPIKey = ""
	}
}

func buildDandanProxyProbeSpec(draftCfg config.Config, builtInProxy string, spec connectionProbeSpec, zh bool, fieldErrors map[string]string, validationMsgs *[]string) connectionProbeSpec {
	spec.isGateway = true
	spec.isDandanProxy = true
	target := strings.TrimRight(strings.TrimSpace(draftCfg.DandanplayProxyURL), "/")
	isBuiltIn := false
	if target != "" {
		isBuiltIn = builtInProxy != "" && sameNormalizedEndpointURL(target, builtInProxy)
	} else if builtInProxy != "" {
		target = builtInProxy
		isBuiltIn = true
	} else {
		msg := pickLocaleText(zh,
			"已开启弹弹play 代理但未配置代理地址（请填写自建 cfdanban 地址，例如 https://api.example.com/dandan）",
			"Dandanplay proxy is enabled without a URL (enter your cfdanban /dandan endpoint)")
		fieldErrors["dandanplayProxyUrl"] = msg
		*validationMsgs = append(*validationMsgs, msg)
		return spec
	}
	if verr := dandan.ValidateEndpointURL(target, draftCfg.DanmakuAllowInsecureHTTP); verr != nil {
		msg := fmt.Sprintf(pickLocaleText(zh, "弹弹play 代理地址不合法：%v", "Invalid Dandanplay proxy URL: %v"), verr)
		fieldErrors["dandanplayProxyUrl"] = msg
		*validationMsgs = append(*validationMsgs, msg)
		return spec
	}
	spec.targetURL = target
	spec.isBuiltIn = isBuiltIn
	key := strings.TrimSpace(draftCfg.DandanplayProxyAPIKey)
	if isBuiltIn && key == "" {
		key = security.GatewayAPIKey()
	}
	if key != "" {
		spec.authHeader = "Authorization"
		spec.authValue = "Bearer " + key
	}
	return spec
}

func buildDandanProbeSpec(draftCfg config.Config, builtInProxy string, hasNetProxy, zh bool, fieldErrors map[string]string, validationMsgs *[]string) connectionProbeSpec {
	spec := connectionProbeSpec{
		label:       pickLocaleText(zh, "弹弹play", "Dandanplay"),
		apiKeyField: "dandanplayProxyApiKey",
		hasProxy:    hasNetProxy,
	}
	if draftCfg.DandanplayUseProxy {
		return buildDandanProxyProbeSpec(draftCfg, builtInProxy, spec, zh, fieldErrors, validationMsgs)
	}
	base := strings.TrimRight(strings.TrimSpace(draftCfg.DandanplayBaseURL), "/")
	if base == "" {
		base = config.DefaultDandanplayBaseURL
	}
	if verr := dandan.ValidateEndpointURL(base, draftCfg.DanmakuAllowInsecureHTTP); verr != nil {
		msg := fmt.Sprintf(pickLocaleText(zh, "弹弹play 接口地址不合法：%v", "Invalid Dandanplay base URL: %v"), verr)
		fieldErrors["dandanplayBaseUrl"] = msg
		*validationMsgs = append(*validationMsgs, msg)
		return spec
	}
	if !strings.EqualFold(base, config.DefaultDandanplayBaseURL) {
		spec.targetURL = base
		return spec
	}
	hasID := strings.TrimSpace(draftCfg.DandanplayAppID) != ""
	hasSecret := strings.TrimSpace(draftCfg.DandanplayAppSecret) != ""
	switch {
	case !hasID && !hasSecret:
		spec.skipSummaryMsg = pickLocaleText(zh,
			"弹弹play: 未配置凭证（本地 .xml 弹幕可用）",
			"Dandanplay: no credentials configured (local .xml works)")
	case !hasID:
		msg := pickLocaleText(zh, "已填写 AppSecret 但缺少 AppID", "AppSecret is set, but AppID is missing")
		fieldErrors["dandanplayAppId"] = msg
		*validationMsgs = append(*validationMsgs, msg)
	case !hasSecret:
		msg := pickLocaleText(zh, "已填写 AppID 但缺少 AppSecret", "AppID is set, but AppSecret is missing")
		fieldErrors["dandanplayAppSecret"] = msg
		*validationMsgs = append(*validationMsgs, msg)
	default:
		spec.targetURL = base
	}
	return spec
}

func buildBangumiProbeSpec(draftCfg config.Config, builtInBase string, hasNetProxy, zh bool, fieldErrors map[string]string, validationMsgs *[]string) connectionProbeSpec {
	spec := connectionProbeSpec{
		label:       "Bangumi",
		apiKeyField: "bangumiGatewayApiKey",
		hasProxy:    hasNetProxy,
	}
	preset := strings.ToUpper(strings.TrimSpace(draftCfg.BangumiSourcePreset))
	switch preset {
	case "", "OFFICIAL", "GATEWAY", "CUSTOM":
	default:
		msg := pickLocaleText(zh,
			"Bangumi 预设必须为 GATEWAY、OFFICIAL 或 CUSTOM",
			"Bangumi source preset must be GATEWAY, OFFICIAL, or CUSTOM")
		fieldErrors["bangumiSourcePreset"] = msg
		*validationMsgs = append(*validationMsgs, msg)
	}
	bgmField := "bangumiOfficialBaseUrl"
	if preset == "GATEWAY" {
		gw := strings.TrimRight(strings.TrimSpace(draftCfg.BangumiGatewayURL), "/")
		if gw != "" || builtInBase != "" {
			if gw != "" {
				spec.targetURL = gw
				spec.isBuiltIn = builtInBase != "" && sameNormalizedEndpointURL(gw, builtInBase)
			} else {
				spec.targetURL = builtInBase
				spec.isBuiltIn = true
			}
			spec.isGateway = true
			bgmField = "bangumiGatewayUrl"
			key := strings.TrimSpace(draftCfg.BangumiGatewayAPIKey)
			if spec.isBuiltIn && key == "" {
				key = security.GatewayAPIKey()
			}
			if key != "" {
				spec.authHeader = "X-API-Key"
				spec.authValue = key
			}
		} else {
			spec.label = pickLocaleText(zh, "Bangumi（未配网关，已测官方直连）", "Bangumi (no relay URL; tested Official Direct)")
		}
	}
	if spec.targetURL == "" {
		spec.targetURL = strings.TrimRight(strings.TrimSpace(draftCfg.BangumiOfficialBaseURL), "/")
		if spec.targetURL == "" {
			spec.targetURL = config.DefaultBangumiOfficialBase
		}
	}
	if verr := dandan.ValidateEndpointURL(spec.targetURL, draftCfg.DanmakuAllowInsecureHTTP); verr != nil {
		msg := fmt.Sprintf(pickLocaleText(zh, "Bangumi 目标地址不合法：%v", "Invalid Bangumi URL: %v"), verr)
		fieldErrors[bgmField] = msg
		*validationMsgs = append(*validationMsgs, msg)
	}
	return spec
}

func (e *Engine) executeTestConnectionAction(ctx context.Context, draftValues map[string]any, zh bool) AdminActionResult {
	snap, err := e.SnapshotLiveState(ctx)
	if err != nil {
		return AdminActionResult{OK: false, Message: err.Error()}
	}
	savedCfg := snap.Config
	draftCfg := snap.Config
	draftBgmKey, draftDandanKey, errRes := applyDraftConnectionValues(&draftCfg, draftValues, zh)
	if errRes != nil {
		return *errRes
	}
	builtInDandan := security.DandanplayProxyURL()
	builtInBgm := security.BangumiGatewayAPIBaseURL()
	scrubChangedEndpointSecrets(savedCfg, &draftCfg, builtInDandan, builtInBgm, draftBgmKey, draftDandanKey)

	fieldErrors := map[string]string{}
	var validationMsgs []string
	hasNetProxy := strings.TrimSpace(draftCfg.NetworkProxyURL) != ""
	dandanSpec := buildDandanProbeSpec(draftCfg, builtInDandan, hasNetProxy, zh, fieldErrors, &validationMsgs)
	bgmSpec := buildBangumiProbeSpec(draftCfg, builtInBgm, hasNetProxy, zh, fieldErrors, &validationMsgs)

	if len(validationMsgs) > 0 {
		res := AdminActionResult{OK: false, Message: strings.Join(validationMsgs, " | ")}
		if len(fieldErrors) > 0 {
			res.FieldErrors = fieldErrors
		}
		return res
	}

	client := config.BuildHTTPClient(4*time.Second, draftCfg.NetworkProxyURL)
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	var dandanRes, bgmRes connectionProbeOutcome
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		dandanRes = runConnectionProbe(tctx, client, dandanSpec, zh)
	}()
	go func() {
		defer wg.Done()
		bgmRes = runConnectionProbe(tctx, client, bgmSpec, zh)
	}()
	wg.Wait()

	if dandanRes.fieldKey != "" && dandanRes.fieldError != "" {
		fieldErrors[dandanRes.fieldKey] = dandanRes.fieldError
	}
	if bgmRes.fieldKey != "" && bgmRes.fieldError != "" {
		fieldErrors[bgmRes.fieldKey] = bgmRes.fieldError
	}
	res := AdminActionResult{
		OK:      dandanRes.ok && bgmRes.ok,
		Message: dandanRes.summary + " | " + bgmRes.summary,
	}
	if len(fieldErrors) > 0 {
		res.FieldErrors = fieldErrors
	}
	return res
}

// ExecuteAdminAction handles Admin quick actions (clear_cache / test_connection).
func (e *Engine) ExecuteAdminAction(ctx context.Context, req AdminActionRequest) AdminActionResult {
	zh := isZhLocale(req.Locale)
	switch req.ActionID {
	case "clear_cache":
		return e.executeClearCacheAction(ctx, zh)
	case "test_connection":
		return e.executeTestConnectionAction(ctx, req.DraftValues, zh)
	default:
		if e.offline {
			return AdminActionResult{
				OK: false,
				Message: fmt.Sprintf(pickLocaleText(zh,
					"动作 %q 仅在 mpv 播放视频时可用（当前为离线设置模式）",
					"Action %q is only available while mpv is playing (currently in offline settings mode)"), req.ActionID),
			}
		}
		return AdminActionResult{
			OK:      false,
			Message: fmt.Sprintf(pickLocaleText(zh, "未知动作：%s", "Unknown action: %s"), req.ActionID),
		}
	}
}
