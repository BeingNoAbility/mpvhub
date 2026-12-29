package app

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/dandan"
)

// exposedAdminNonSecretKeys is the strict allowlist of non-secret JSON keys exposed by
// handleAdminSchema. ValidateAndRenderConfig and SanitizedConfigMap only accept/expose these keys
// (plus the 3 write-only secret keys in secretKeyDefs), preventing callers from overwriting
// hidden/internal fields such as cacheDir, bangumiOfficialBaseUrl, dandanplayBaseUrl,
// hashTimeoutMillis, requestTimeoutMillis, or customPromptCommand.
var exposedAdminNonSecretKeys = map[string]struct{}{
	// Group 1: Danmaku Look & Feel
	"danmakuEnabled":     {},
	"danmakuOpacity":     {},
	"danmakuFontSize":    {},
	"danmakuDurationSec": {},
	"danmakuAreaRatio":   {},
	"danmakuMaxLines":    {},
	"danmakuChConvert":   {},
	"danmakuStrokeWidth": {},
	"danmakuBold":        {},
	"danmakuFontName":    {},
	"hudFontName":        {},
	"danmakuOffsetSec":   {},
	// Group 2: Filters & Comments
	"danmakuMergeDuplicates": {},
	"danmakuShowScroll":      {},
	"danmakuShowTop":         {},
	"danmakuShowBottom":      {},
	"danmakuShowColored":     {},
	"danmakuBlockedKeywords": {},
	"danmakuBlockedSources":  {},
	"bangumiCommentsEnabled": {},
	"commentsAutoPause":      {},
	// Group 3: Data Sources, Relay & Credentials (non-secret)
	"dandanplayUseProxy":  {},
	"dandanplayProxyUrl":  {},
	"dandanplayAppId":     {},
	"bangumiSourcePreset": {},
	"bangumiGatewayUrl":   {},
	"networkProxyUrl":     {},
	// Group 4: Local Cache & Offline Sidecar
	"localBiliXmlSidecar":              {},
	"danmakuDiskCacheEnabled":          {},
	"danmakuAllowInsecureHttpFallback": {},
}

// SanitizedConfigMap returns only exposed Admin schema keys serialized as JSON values,
// with all write-only secret fields blanked out.
func SanitizedConfigMap(cfg config.Config) map[string]any {
	clean := cfg
	for _, def := range secretKeyDefs {
		def.set(&clean, "")
	}
	raw, _ := json.Marshal(clean)
	all := map[string]any{}
	_ = json.Unmarshal(raw, &all)
	out := make(map[string]any, len(exposedAdminNonSecretKeys)+len(secretKeyDefs))
	for k := range exposedAdminNonSecretKeys {
		if v, ok := all[k]; ok {
			out[k] = v
		}
	}
	if _, ok := out["bangumiGatewayUrl"]; !ok {
		out["bangumiGatewayUrl"] = ""
	}
	for _, def := range secretKeyDefs {
		out[def.jsonKey] = ""
	}
	return out
}

type AdminValidateRequest struct {
	Values          json.RawMessage `json:"values"`
	CurrentDiskText string          `json:"currentDiskText"`
	ClearSecrets    []string        `json:"clearSecrets,omitempty"`
	Locale          string          `json:"-"`
}

type AdminValidateResult struct {
	Valid        bool              `json:"valid"`
	Code         string            `json:"code,omitempty"`
	Error        string            `json:"error,omitempty"`
	FieldErrors  map[string]string `json:"fieldErrors,omitempty"`
	Errors       []string          `json:"errors,omitempty"`
	RenderedText string            `json:"renderedText,omitempty"`
	HasSecrets   bool              `json:"hasSecrets,omitempty"`
}

func parseDiskConfigForValidation(rawDiskText string) (map[string]any, config.Config, *AdminValidateResult) {
	rawDiskMap := map[string]any{}
	base := config.DefaultConfig()
	if strings.TrimSpace(rawDiskText) == "" {
		return rawDiskMap, base, nil
	}
	if err := json.Unmarshal([]byte(rawDiskText), &rawDiskMap); err != nil {
		return nil, base, &AdminValidateResult{
			Valid: false,
			Code:  "invalid_disk_json",
			Error: fmt.Sprintf("existing disk config is not valid JSON: %v", err),
		}
	}
	if err := json.Unmarshal([]byte(rawDiskText), &base); err != nil {
		return nil, base, &AdminValidateResult{
			Valid: false,
			Code:  "invalid_disk_json",
			Error: fmt.Sprintf("existing disk config is not valid JSON: %v", err),
		}
	}
	return rawDiskMap, base, nil
}

// mergeExposedConfigPatch strictly whitelists ONLY non-secret keys exposed in handleAdminSchema
// when merging req.Values onto base, preserving unexposed disk fields and blocking hidden-field overwrites.
func mergeExposedConfigPatch(base *config.Config, patchMap map[string]json.RawMessage) *AdminValidateResult {
	filteredPatch := make(map[string]json.RawMessage, len(patchMap))
	for k, v := range patchMap {
		if _, allowed := exposedAdminNonSecretKeys[k]; allowed {
			filteredPatch[k] = v
		}
	}
	if len(filteredPatch) == 0 {
		return nil
	}
	patchBytes, err := json.Marshal(filteredPatch)
	if err != nil {
		return &AdminValidateResult{Valid: false, Code: "invalid_values", Error: err.Error()}
	}
	if err := json.Unmarshal(patchBytes, base); err != nil {
		return &AdminValidateResult{Valid: false, Code: "invalid_values", Error: fmt.Sprintf("invalid field types: %v", err)}
	}
	return nil
}

// applyThreeStateSecrets enforces the 3-state write-only secret policy:
// 1) In clearSecrets -> clear to ""
// 2) Non-empty string in values -> set new secret
// 3) Empty/absent -> preserve diskSecrets[key] (never pull from env!)
func applyThreeStateSecrets(base *config.Config, patchMap map[string]json.RawMessage, diskSecrets map[string]string, clearSecrets []string) {
	clearMap := make(map[string]bool, len(clearSecrets))
	for _, k := range clearSecrets {
		clearMap[strings.TrimSpace(k)] = true
	}
	for _, def := range secretKeyDefs {
		if clearMap[def.jsonKey] {
			def.set(base, "")
			continue
		}
		if rawVal, exists := patchMap[def.jsonKey]; exists {
			var strVal string
			if err := json.Unmarshal(rawVal, &strVal); err == nil && strings.TrimSpace(strVal) != "" {
				def.set(base, strings.TrimSpace(strVal))
				continue
			}
		}
		def.set(base, diskSecrets[def.jsonKey])
	}
}

func validateDanmakuDisplayConfig(base config.Config, zh bool, addErr func(field, msg string)) {
	if base.DanmakuOpacity <= 0 || base.DanmakuOpacity > 1 {
		addErr("danmakuOpacity", pickLocaleText(zh,
			"不透明度必须在 0.05 到 1.0 之间（必须大于 0）",
			"Opacity must be greater than 0 and at most 1.0"))
	}
	if base.DanmakuFontSize < 12 || base.DanmakuFontSize > 96 {
		addErr("danmakuFontSize", pickLocaleText(zh,
			"字号必须在 12 到 96 px 之间",
			"Font size must be between 12 and 96 px"))
	}
	if base.DanmakuStrokeWidth < 0 || base.DanmakuStrokeWidth > 8 {
		addErr("danmakuStrokeWidth", pickLocaleText(zh,
			"描边宽度必须在 0 到 8 px 之间",
			"Stroke width must be between 0 and 8 px"))
	}
	if base.DanmakuDurationSec < 2 || base.DanmakuDurationSec > 20 {
		addErr("danmakuDurationSec", pickLocaleText(zh,
			"滚动时长必须在 2 到 20 秒之间",
			"Scroll duration must be between 2 and 20 seconds"))
	}
	if base.DanmakuMaxLines < 1 || base.DanmakuMaxLines > 30 {
		addErr("danmakuMaxLines", pickLocaleText(zh,
			"最大同屏行数必须在 1 到 30 之间",
			"Max lines must be between 1 and 30"))
	}
	if base.DanmakuAreaRatio < 0.25 || base.DanmakuAreaRatio > 1.0 {
		addErr("danmakuAreaRatio", pickLocaleText(zh,
			"显示区域占比必须在 0.25 到 1.0 之间",
			"Screen area ratio must be between 0.25 and 1.0"))
	}
	if base.DanmakuOffsetSec < -60 || base.DanmakuOffsetSec > 60 {
		addErr("danmakuOffsetSec", pickLocaleText(zh,
			"时间偏移必须在 -60 到 60 秒之间",
			"Time offset must be between -60 and 60 seconds"))
	}
	if base.DanmakuChConvert < 0 || base.DanmakuChConvert > 2 {
		addErr("danmakuChConvert", pickLocaleText(zh,
			"简繁转换仅支持 0（不转换）、1（转简体）或 2（转繁体）",
			"Chinese conversion must be 0 (Off), 1 (Simplified), or 2 (Traditional)"))
	}
}

func validateBlockedKeywordsConfig(keywords []string, zh bool, addErr func(field, msg string)) {
	for _, kw := range keywords {
		trimmed := strings.TrimSpace(kw)
		if len(trimmed) <= 3 || !strings.EqualFold(trimmed[:3], "re:") {
			continue
		}
		pat := strings.TrimSpace(trimmed[3:])
		if pat == "" {
			continue
		}
		if _, rerr := regexp.Compile("(?i)" + pat); rerr != nil {
			addErr("danmakuBlockedKeywords", fmt.Sprintf(pickLocaleText(zh,
				"屏蔽正则 %q 语法无效：%v",
				"Invalid regex %q in blocked keywords: %v"), trimmed, rerr))
			break
		}
	}
}

func validateNetworkEndpointsConfig(base *config.Config, zh bool, addErr func(field, msg string)) {
	if strings.TrimSpace(base.NetworkProxyURL) != "" {
		if norm, ok := config.ValidateNetworkProxyURL(base.NetworkProxyURL); !ok {
			addErr("networkProxyUrl", pickLocaleText(zh,
				"代理地址必须为 http://host:port 或 socks5://host:port（禁止携带账号密码）",
				"Proxy URL must be http://host:port or socks5://host:port (without credentials)"))
		} else {
			base.NetworkProxyURL = norm
		}
	}
	base.DandanplayProxyURL = strings.TrimSpace(base.DandanplayProxyURL)
	if base.DandanplayProxyURL != "" {
		if err := dandan.ValidateEndpointURL(base.DandanplayProxyURL, base.DanmakuAllowInsecureHTTP); err != nil {
			addErr("dandanplayProxyUrl", fmt.Sprintf(pickLocaleText(zh,
				"弹弹play 代理地址不合法：%v",
				"Invalid DanDanPlay relay URL: %v"), err))
		}
	}
	base.BangumiGatewayURL = strings.TrimSpace(base.BangumiGatewayURL)
	if base.BangumiGatewayURL != "" {
		if err := dandan.ValidateEndpointURL(base.BangumiGatewayURL, base.DanmakuAllowInsecureHTTP); err != nil {
			addErr("bangumiGatewayUrl", fmt.Sprintf(pickLocaleText(zh,
				"Bangumi 网关地址不合法：%v",
				"Invalid Bangumi gateway URL: %v"), err))
		}
	}
	base.DandanplayBaseURL = strings.TrimSpace(base.DandanplayBaseURL)
	if base.DandanplayBaseURL != "" {
		if err := dandan.ValidateEndpointURL(base.DandanplayBaseURL, base.DanmakuAllowInsecureHTTP); err != nil {
			addErr("dandanplayBaseUrl", fmt.Sprintf(pickLocaleText(zh,
				"弹弹play 接口地址不合法：%v",
				"Invalid DanDanPlay API URL: %v"), err))
		}
	}
	switch strings.ToUpper(strings.TrimSpace(base.BangumiSourcePreset)) {
	case "", "GATEWAY", "OFFICIAL", "CUSTOM":
		if strings.TrimSpace(base.BangumiSourcePreset) == "" {
			base.BangumiSourcePreset = config.DefaultBangumiSourcePreset()
		} else {
			base.BangumiSourcePreset = strings.ToUpper(strings.TrimSpace(base.BangumiSourcePreset))
		}
	default:
		addErr("bangumiSourcePreset", pickLocaleText(zh,
			"Bangumi 预设必须为 GATEWAY、OFFICIAL 或 CUSTOM",
			"Bangumi source preset must be GATEWAY, OFFICIAL, or CUSTOM"))
	}
}

func renderValidatedConfigJSON(base config.Config, rawDiskMap map[string]any) ([]byte, error) {
	structBytes, err := json.Marshal(base)
	if err != nil {
		return nil, err
	}
	if len(rawDiskMap) == 0 {
		return json.MarshalIndent(base, "", "  ")
	}
	merged := make(map[string]any, len(rawDiskMap)+32)
	var normMap map[string]any
	if json.Unmarshal(structBytes, &normMap) == nil {
		for k, v := range normMap {
			merged[k] = v
		}
	}
	knownKeys := structJSONKeys(reflect.TypeOf(base))
	for k, v := range rawDiskMap {
		// Retired security-sensitive key: never preserve customPromptCommand on disk.
		if strings.EqualFold(k, "customPromptCommand") {
			continue
		}
		if _, isKnown := knownKeys[k]; !isKnown {
			merged[k] = v
		}
	}
	return json.MarshalIndent(merged, "", "  ")
}

// ValidateAndRenderConfig validates candidate Admin form values against currentDiskText,
// merges unexposed fields + write-only 3-state secrets without ever leaking env secrets to disk,
// and returns the final UTF-8 JSON document as renderedText for Studio's CAS atomic write.
func ValidateAndRenderConfig(req AdminValidateRequest) AdminValidateResult {
	rawDiskMap, base, parseErr := parseDiskConfigForValidation(req.CurrentDiskText)
	if parseErr != nil {
		return *parseErr
	}
	diskSecrets := make(map[string]string, len(secretKeyDefs))
	for _, def := range secretKeyDefs {
		diskSecrets[def.jsonKey] = def.get(base)
	}

	patchMap := map[string]json.RawMessage{}
	if err := json.Unmarshal(req.Values, &patchMap); err != nil {
		return AdminValidateResult{
			Valid: false,
			Code:  "invalid_json",
			Error: fmt.Sprintf("invalid JSON values: %v", err),
		}
	}
	if mergeErr := mergeExposedConfigPatch(&base, patchMap); mergeErr != nil {
		return *mergeErr
	}
	applyThreeStateSecrets(&base, patchMap, diskSecrets, req.ClearSecrets)

	zh := isZhLocale(req.Locale)
	fieldErrors := map[string]string{}
	var errs []string
	addErr := func(field, msg string) {
		fieldErrors[field] = msg
		errs = append(errs, msg)
	}

	validateDanmakuDisplayConfig(base, zh, addErr)
	validateBlockedKeywordsConfig(base.DanmakuBlockedKeywords, zh, addErr)
	validateNetworkEndpointsConfig(&base, zh, addErr)

	if len(errs) > 0 {
		sep := pickLocaleText(zh, "；", "; ")
		return AdminValidateResult{
			Valid:       false,
			Code:        "validation_failed",
			Error:       strings.Join(errs, sep),
			FieldErrors: fieldErrors,
			Errors:      errs,
		}
	}

	if strings.TrimSpace(base.DanmakuFontName) == "" {
		base.DanmakuFontName = config.DefaultFontNameForOS()
	}
	if strings.TrimSpace(base.HUDFontName) == "" {
		base.HUDFontName = base.DanmakuFontName
	}

	out, err := renderValidatedConfigJSON(base, rawDiskMap)
	if err != nil {
		return AdminValidateResult{Valid: false, Code: "marshal_failed", Error: err.Error()}
	}
	return AdminValidateResult{
		Valid:        true,
		RenderedText: string(append(out, '\n')),
		HasSecrets:   true,
	}
}

func structJSONKeys(t reflect.Type) map[string]struct{} {
	keys := make(map[string]struct{}, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = f.Name
		}
		keys[name] = struct{}{}
	}
	return keys
}
