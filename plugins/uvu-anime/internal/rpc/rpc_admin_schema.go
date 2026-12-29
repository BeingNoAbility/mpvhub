package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/security"
)

func describeDandanSource(cfg config.Config, zh bool) string {
	if cfg.DandanplayUseProxy {
		if strings.TrimSpace(cfg.DandanplayProxyURL) != "" {
			return pickLoc(zh, "自建弹幕网关", "Self-Hosted Relay")
		}
		if security.HasOfficialDandanplayProxy() {
			return pickLoc(zh, "内置官方网关 (cfdanban)", "Built-in Relay (cfdanban)")
		}
		return pickLoc(zh, "网关地址未填（仅本地 .xml）", "Relay URL Missing (Local .xml)")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.DandanplayBaseURL), "/")
	if base != "" && !strings.EqualFold(base, config.DefaultDandanplayBaseURL) {
		return pickLoc(zh, "自定义弹幕接口", "Custom Danmaku API")
	}
	hasID := strings.TrimSpace(cfg.DandanplayAppID) != ""
	hasSecret := strings.TrimSpace(cfg.DandanplayAppSecret) != "" || strings.TrimSpace(os.Getenv("UVU_DANDANPLAY_APP_SECRET")) != ""
	switch {
	case hasID && hasSecret:
		return pickLoc(zh, "自备弹弹play 凭证", "Own Dandanplay Credentials")
	case hasID || hasSecret:
		return pickLoc(zh, "弹弹play 凭证不完整", "Incomplete Dandanplay Creds")
	default:
		return pickLoc(zh, "本地 .xml 离线模式（未配在线凭证）", "Local .xml Only (No Online Creds)")
	}
}

func describeBangumiSource(cfg config.Config, zh bool) string {
	if !cfg.BangumiCommentsEnabled {
		return pickLoc(zh, "已关闭", "Disabled")
	}
	preset := strings.ToUpper(strings.TrimSpace(cfg.BangumiSourcePreset))
	if preset == "GATEWAY" {
		if strings.TrimSpace(cfg.BangumiGatewayURL) != "" {
			return pickLoc(zh, "自建 Bangumi 网关", "Self-Hosted Relay")
		}
		if security.HasOfficialBangumiGateway() {
			return pickLoc(zh, "内置官方网关 (cfdanban)", "Built-in Relay (cfdanban)")
		}
		return pickLoc(zh, "官方直连（网关未配自动回退）", "Official Direct (Fallback)")
	}
	if preset == "CUSTOM" {
		return pickLoc(zh, "自定义接口", "Custom API")
	}
	return pickLoc(zh, "官方直连", "Official Direct")
}

func describeChConvert(mode int, zh bool) string {
	switch mode {
	case 0:
		return pickLoc(zh, "保持原样", "Off (Original)")
	case 2:
		return pickLoc(zh, "自动转繁体", "To Traditional")
	default:
		return pickLoc(zh, "自动转简体", "To Simplified")
	}
}

func describeCacheStatus(danmakuFiles, matchEntries int, diskEnabled, zh bool) string {
	if !diskEnabled {
		if matchEntries > 0 {
			return fmt.Sprintf(pickLoc(zh, "磁盘缓存已关 · %d 条匹配记录", "Disk Cache Off · %d match records"), matchEntries)
		}
		return pickLoc(zh, "磁盘缓存已关", "Disk Cache Off")
	}
	switch {
	case danmakuFiles > 0 && matchEntries > 0:
		return fmt.Sprintf(pickLoc(zh, "%d 集弹幕 · %d 条匹配记录", "%d cached eps · %d matches"), danmakuFiles, matchEntries)
	case danmakuFiles > 0:
		return fmt.Sprintf(pickLoc(zh, "已缓存 %d 集弹幕", "%d cached episodes"), danmakuFiles)
	case matchEntries > 0:
		return fmt.Sprintf(pickLoc(zh, "%d 条匹配记录", "%d match records"), matchEntries)
	default:
		return pickLoc(zh, "已启用 · 暂无缓存", "Enabled · Empty")
	}
}

func (s *RPCServer) buildAdminStatusItems(ctx context.Context, snap app.LiveStateSnapshot, zh bool) []map[string]any {
	ddSrc := describeDandanSource(snap.Config, zh)
	bgmSrc := describeBangumiSource(snap.Config, zh)
	if s.adminOnly {
		dmFiles, matchEntries, diskEnabled := s.engine.CacheSummary(ctx)
		return []map[string]any{
			{"label": pickLoc(zh, "弹幕数据源", "Danmaku Source"), "value": ddSrc},
			{"label": pickLoc(zh, "Bangumi 评论", "Bangumi Comments"), "value": bgmSrc},
			{"label": pickLoc(zh, "繁简转换", "Chinese Conversion"), "value": describeChConvert(snap.Config.DanmakuChConvert, zh)},
			{"label": pickLoc(zh, "本地缓存", "Local Cache"), "value": describeCacheStatus(dmFiles, matchEntries, diskEnabled, zh)},
		}
	}
	matchText := snap.MatchTitle
	if matchText == "" {
		matchText = pickLoc(zh, "未匹配", "Unmatched")
	}
	return []map[string]any{
		{"label": pickLoc(zh, "数据源", "Data Sources"), "value": ddSrc + " · " + bgmSrc},
		{"label": pickLoc(zh, "渲染模式", "Render Mode"), "value": snap.RenderMode},
		{"label": pickLoc(zh, "已载入弹幕", "Danmaku Loaded"), "value": fmt.Sprintf("%d", snap.DanmakuCount)},
		{"label": pickLoc(zh, "当前匹配", "Matched"), "value": matchText},
		{"label": pickLoc(zh, "当前生效偏移", "Effective Offset"), "value": fmt.Sprintf("%+.1fs", snap.OffsetSec)},
	}
}

func buildAdminSchemaGroups(adminOnly, hasBuiltInRelay, zh bool) []map[string]any {
	basicGroupDesc := pickLoc(zh,
		"调节弹幕显示、透明度、字号、速度与繁简转换，拖动即实时预览",
		"Adjust visibility, opacity, size, speed, and Chinese conversion with live preview")
	if adminOnly {
		basicGroupDesc = pickLoc(zh,
			"调节弹幕显示、透明度、字号、速度与繁简转换，保存后下次打开 mpv 自动生效",
			"Adjust visibility, opacity, size, speed, and Chinese conversion; saved changes apply next time mpv starts")
	}
	networkGroupDesc := pickLoc(zh,
		"本地 .xml 弹幕与 Bangumi 评论免配置即用；如需在线弹幕，可展开填写自有弹弹play 凭证、自建 cfdanban 网关或全局代理",
		"Local .xml danmaku and Bangumi comments work out of the box; expand to configure Dandanplay credentials, a self-hosted cfdanban relay, or a proxy")
	if hasBuiltInRelay {
		networkGroupDesc = pickLoc(zh,
			"默认已配置好内置源，普通用户留空即可；进阶用户可展开改用自有凭证、自建 cfdanban 网关或全局代理",
			"Built-in defaults are ready out of the box — leave blank for normal use; expand to configure custom credentials, a self-hosted relay, or a proxy")
	}
	return []map[string]any{
		{
			"id":          "danmaku-basic",
			"label":       pickLoc(zh, "弹幕外观与基础", "Danmaku Look & Feel"),
			"description": basicGroupDesc,
			"collapsible": false,
		},
		{
			"id":          "danmaku-filter",
			"label":       pickLoc(zh, "过滤防剧透与评论习惯", "Filters & Comments"),
			"description": pickLoc(zh, "合并刷屏、按关键词/来源屏蔽弹幕，以及评论抽屉联动设置", "Reduce spam, block spoiler keywords/sources, and tune comments drawer behavior"),
			"collapsible": false,
		},
		{
			"id":          "network-sources",
			"label":       pickLoc(zh, "数据源、网关与凭证（进阶 · 0600 保护）", "Data Sources, Relay & Credentials (Advanced · 0600)"),
			"description": networkGroupDesc,
			"collapsible": true,
		},
		{
			"id":          "cache-advanced",
			"label":       pickLoc(zh, "本地缓存与离线弹幕（进阶）", "Local Cache & Offline Sidecar (Advanced)"),
			"description": pickLoc(zh, "控制本地 .xml 离线弹幕自动加载与磁盘缓存策略", "Control automatic local .xml loading and disk caching"),
			"collapsible": true,
		},
	}
}

func buildDanmakuBasicFields(canLive, zh bool) []map[string]any {
	defaultFontHint := fmt.Sprintf(
		pickLoc(zh, "留空使用系统默认（当前：%s）", "Blank = OS default (%s)"),
		config.DefaultFontNameForOS(),
	)
	return []map[string]any{
		{
			"key": "danmakuEnabled", "group": "danmaku-basic",
			"label":       pickLoc(zh, "默认开启弹幕", "Enable Danmaku"),
			"description": pickLoc(zh, "播放视频时自动加载并显示弹幕（播放中可按 Shift+D 随时开关）", "Show danmaku automatically during playback (press Shift+D anytime to toggle)"),
			"type":        "bool", "default": true, "live": canLive,
		},
		{
			"key": "danmakuOpacity", "group": "danmaku-basic",
			"label":       pickLoc(zh, "不透明度", "Opacity"),
			"description": pickLoc(zh, "1.0 为完全不透明，调低更不挡画面（推荐 0.75–0.90）", "1.0 is fully opaque; lower values keep the video clearer (0.75–0.90 recommended)"),
			"type":        "range", "default": 0.88, "min": 0.1, "max": 1.0, "step": 0.05, "live": canLive,
		},
		{
			"key": "danmakuFontSize", "group": "danmaku-basic",
			"label":       pickLoc(zh, "弹幕字号", "Font Size"),
			"description": pickLoc(zh, "基于 1080p 画布缩放，自动适配窗口大小（推荐 34–42 px）", "Scaled relative to a 1080p canvas (34–42 px recommended)"),
			"type":        "range", "default": 38, "min": 16, "max": 72, "step": 1, "unit": "px", "live": canLive,
		},
		{
			"key": "danmakuDurationSec", "group": "danmaku-basic",
			"label":       pickLoc(zh, "飘过屏幕时长", "Scroll Duration"),
			"description": pickLoc(zh, "单条滚动弹幕横跨屏幕的秒数：越小越快，越大越慢", "Seconds for a scrolling comment to cross the screen: lower = faster, higher = slower"),
			"type":        "range", "default": 8, "min": 3, "max": 16, "step": 0.5, "unit": "s", "live": canLive,
		},
		{
			"key": "danmakuAreaRatio", "group": "danmaku-basic",
			"label":       pickLoc(zh, "显示区域占比", "Screen Area Ratio"),
			"description": pickLoc(zh, "限制弹幕仅出现在画面上方，默认 0.78 自动避开底部字幕区", "Restrict danmaku to the top portion of the screen; 0.78 leaves room for bottom subtitles"),
			"type":        "range", "default": 0.78, "min": 0.25, "max": 1.0, "step": 0.05, "live": canLive,
		},
		{
			"key": "danmakuMaxLines", "group": "danmaku-basic",
			"label":       pickLoc(zh, "最大同屏行数", "Max Lines"),
			"description": pickLoc(zh, "控制同屏弹幕密度上限，数值越小画面越清爽", "Caps simultaneous danmaku rows on screen; lower values reduce visual clutter"),
			"type":        "range", "default": 12, "min": 2, "max": 24, "step": 1, "live": canLive,
		},
		{
			"key": "danmakuChConvert", "group": "danmaku-basic",
			"label":       pickLoc(zh, "本地繁简转换", "Chinese Conversion"),
			"description": pickLoc(zh, "纯本地离线转换，无损切换且对本地 .xml 与在线弹幕均生效", "Offline local converter; switches losslessly for both online danmaku and local .xml files"),
			"type":        "select", "default": 1, "live": canLive,
			"options": []map[string]any{
				{"value": 0, "label": pickLoc(zh, "保持原样（不转换）", "Off (Keep Original)")},
				{"value": 1, "label": pickLoc(zh, "自动转为简体中文（推荐）", "Convert to Simplified Chinese (Recommended)")},
				{"value": 2, "label": pickLoc(zh, "自动转为繁体中文", "Convert to Traditional Chinese")},
			},
		},
		{
			"key": "danmakuStrokeWidth", "group": "danmaku-basic",
			"label":       pickLoc(zh, "描边粗细", "Outline Width"),
			"description": pickLoc(zh, "黑色描边让浅色画面上的弹幕依然清晰易读", "Dark outline keeps text readable over bright scenes"),
			"type":        "range", "default": 2.2, "min": 0, "max": 6, "step": 0.2, "unit": "px", "live": canLive,
		},
		{
			"key": "danmakuBold", "group": "danmaku-basic",
			"label":       pickLoc(zh, "粗体显示", "Bold Text"),
			"description": pickLoc(zh, "加粗弹幕字体以提升高速滚动时的辨识度", "Use bold strokes for better readability while scrolling"),
			"type":        "bool", "default": true, "live": canLive,
		},
		{
			"key": "danmakuFontName", "group": "danmaku-basic",
			"label":       pickLoc(zh, "弹幕字体", "Danmaku Font"),
			"description": pickLoc(zh, "填写系统已安装的字体族名称，留空自动使用系统默认中文字体", "Installed font family name; leave blank to use the OS default CJK font"),
			"type":        "string", "placeholder": defaultFontHint, "live": canLive,
		},
		{
			"key": "hudFontName", "group": "danmaku-basic",
			"label":       pickLoc(zh, "评论与匹配面板字体", "Comments & Matcher HUD Font"),
			"description": pickLoc(zh, "留空自动跟随上方弹幕字体", "Leave blank to follow the danmaku font above"),
			"type":        "string", "placeholder": pickLoc(zh, "留空跟随弹幕字体", "Follow danmaku font"), "live": canLive,
		},
		{
			"key": "danmakuOffsetSec", "group": "danmaku-basic",
			"label":       pickLoc(zh, "默认时间偏移", "Default Time Offset"),
			"description": pickLoc(zh, "正数延后弹幕、负数提前弹幕（播放中可按 Alt+[ / Alt+] 临时微调）", "Positive delays danmaku, negative advances (use Alt+[ / Alt+] for temporary per-episode tweaks)"),
			"type":        "range", "default": 0, "min": -30, "max": 30, "step": 0.5, "unit": "s", "live": canLive,
		},
	}
}

func buildDanmakuFilterFields(canLive, zh bool) []map[string]any {
	return []map[string]any{
		{
			"key": "danmakuMergeDuplicates", "group": "danmaku-filter",
			"label":       pickLoc(zh, "合并重复刷屏弹幕", "Merge Duplicate Spam"),
			"description": pickLoc(zh, "5 秒内相同内容自动合并为「原文 ×N」，大幅减少遮挡", "Collapses identical comments within 5 seconds into \"text ×N\""),
			"type":        "bool", "default": true, "live": canLive,
		},
		{
			"key": "danmakuShowScroll", "group": "danmaku-filter",
			"label": pickLoc(zh, "显示滚动弹幕", "Show Scrolling Danmaku"),
			"type":  "bool", "default": true, "live": canLive,
		},
		{
			"key": "danmakuShowTop", "group": "danmaku-filter",
			"label": pickLoc(zh, "显示顶部弹幕", "Show Top Danmaku"),
			"type":  "bool", "default": true, "live": canLive,
		},
		{
			"key": "danmakuShowBottom", "group": "danmaku-filter",
			"label":       pickLoc(zh, "显示底部弹幕", "Show Bottom Danmaku"),
			"description": pickLoc(zh, "会自动堆叠在字幕区上方；若仍觉得挡视线可关闭", "Stacked above the subtitle safe zone; turn off if distracting"),
			"type":        "bool", "default": true, "live": canLive,
		},
		{
			"key": "danmakuShowColored", "group": "danmaku-filter",
			"label":       pickLoc(zh, "显示彩色弹幕", "Show Colored Danmaku"),
			"description": pickLoc(zh, "关闭后仅保留白色弹幕，观感更统一柔和", "Turn off to hide non-white danmaku for a cleaner look"),
			"type":        "bool", "default": true, "live": canLive,
		},
		{
			"key": "danmakuBlockedKeywords", "group": "danmaku-filter",
			"label":       pickLoc(zh, "屏蔽关键词 / 正则", "Blocked Keywords / Regex"),
			"description": pickLoc(zh, "逗号或换行分隔；自动兼容简繁体；以 re: 开头可写正则（如 re:^第一+$）", "Comma or newline separated; matches across Simplified/Traditional; prefix with re: for regex (e.g. re:^first+$)"),
			"placeholder": pickLoc(zh, "剧透, 打卡, re:^第一+$", "spoiler, re:^spam$"),
			"type":        "tags", "live": canLive,
		},
		{
			"key": "danmakuBlockedSources", "group": "danmaku-filter",
			"label":       pickLoc(zh, "屏蔽弹幕来源平台", "Blocked Danmaku Sources"),
			"description": pickLoc(zh, "逗号或换行分隔要过滤的弹幕来源，例如 BiliBili、AcFun、Gamer、QQ", "Comma or newline separated source tags to hide, e.g. BiliBili, AcFun, Gamer, QQ"),
			"placeholder": "BiliBili, AcFun, Gamer",
			"type":        "tags", "live": canLive,
		},
		{
			"key": "bangumiCommentsEnabled", "group": "danmaku-filter",
			"label":       pickLoc(zh, "启用 Bangumi 单集评论与长评", "Enable Bangumi Comments & Reviews"),
			"description": pickLoc(zh, "默认按需拉取（不打开评论抽屉不联网）；关闭后彻底停用 Bangumi 评论功能", "Fetched lazily on demand; turn off to disable Bangumi comments completely"),
			"type":        "bool", "default": true,
		},
		{
			"key": "commentsAutoPause", "group": "danmaku-filter",
			"label":       pickLoc(zh, "看评论时自动暂停视频", "Auto-Pause When Opening Comments"),
			"description": pickLoc(zh, "按 Shift+C 打开评论抽屉时自动暂停，关闭抽屉后自动恢复播放", "Automatically pauses playback when pressing Shift+C and resumes on close"),
			"type":        "bool", "default": false, "live": canLive,
		},
	}
}

func buildNetworkSourceFields(hasBuiltInDandan, hasBuiltInBangumi, zh bool) []map[string]any {
	dandanUseProxyDesc := pickLoc(zh,
		"通过只读 cfdanban 网关代签请求（仅发视频前 16MB 哈希与文件名，零追踪）。当前构建未内置官方网关，开启时必须在下方填写自建 cfdanban 地址；或关闭此开关改填自有弹弹play AppID/AppSecret，也可仅用本地 .xml",
		"Routes Dandanplay through a read-only cfdanban relay (sends only 16 MiB prefix MD5 & filename; zero tracking). This build has no built-in relay — enter a self-hosted cfdanban URL below when enabled, or turn off to use direct API credentials or local .xml")
	dandanProxyURLDesc := pickLoc(zh,
		"开启上方 cfdanban 网关时必填（当前构建未内置官方网关）；关闭网关直连或仅用本地 .xml 时留空",
		"Required when cfdanban relay is enabled (no built-in relay in this build); leave blank when relay is off (direct credentials or local .xml)")
	dandanProxyURLPlaceholder := pickLoc(zh,
		"https://api.example.com/dandan（自建 cfdanban 地址）",
		"https://api.example.com/dandan (self-hosted cfdanban URL)")
	dandanProxyAPIKeyDesc := pickLoc(zh,
		"0600 只写保护；仅当自建 cfdanban 网关需要认证密钥时填写（留空保留磁盘原值）",
		"Saved with 0600 write-only protection; set only if your self-hosted cfdanban relay requires an API key (leave blank to keep disk value)")
	if hasBuiltInDandan {
		dandanUseProxyDesc = pickLoc(zh,
			"通过只读网关代签请求（仅发视频前 16MB 哈希与文件名，零追踪）。发行版开启后留空下方地址即自动用内置网关；关闭后可填自有弹弹play AppID/AppSecret，或仅用本地 .xml",
			"Routes Dandanplay through a read-only cfdanban relay (sends only 16 MiB prefix MD5 & filename; zero tracking). Leave URL blank for built-in relay, or disable to use your own AppID/AppSecret or local .xml")
		dandanProxyURLDesc = pickLoc(zh,
			"一般留空即可（自动使用内置官方网关）；仅自建 cfdanban 时填写",
			"Usually leave blank to use the built-in relay; set only for a self-hosted cfdanban instance")
		dandanProxyURLPlaceholder = pickLoc(zh,
			"留空使用内置网关；自建填 https://api.example.com/dandan",
			"Blank = built-in relay; self-hosted: https://api.example.com/dandan")
		dandanProxyAPIKeyDesc = pickLoc(zh,
			"0600 只写保护；一般留空即可（留空保留磁盘原值，或自动使用内置网关 Key）",
			"Saved with 0600 write-only protection; leave blank to keep existing value or use built-in key")
	}

	bangumiGatewayOptionLabel := pickLoc(zh,
		"网关代理 (GATEWAY · 需自建 cfdanban)",
		"Relay Gateway (GATEWAY · Self-Hosted cfdanban)")
	bangumiGatewayURLDesc := pickLoc(zh,
		"选择 GATEWAY 时必填（当前构建未内置官方网关）；使用官方直连 (OFFICIAL) 时留空",
		"Required when GATEWAY is selected (no built-in relay in this build); leave blank when using Official Direct")
	bangumiGatewayURLPlaceholder := pickLoc(zh,
		"https://api.example.com/bgm（自建 cfdanban 地址）",
		"https://api.example.com/bgm (self-hosted cfdanban URL)")
	bangumiGatewayAPIKeyDesc := pickLoc(zh,
		"0600 只写保护；仅当自建 Bangumi 网关需要认证密钥时填写（留空保留磁盘原值）",
		"Saved with 0600 write-only protection; set only if your self-hosted Bangumi gateway requires an API key (leave blank to keep disk value)")
	if hasBuiltInBangumi {
		bangumiGatewayOptionLabel = pickLoc(zh,
			"网关代理 (GATEWAY · 官方/自建 cfdanban)",
			"Relay Gateway (GATEWAY · Official/Self-Hosted cfdanban)")
		bangumiGatewayURLDesc = pickLoc(zh,
			"一般留空即可（选 GATEWAY 时自动使用内置官方网关）；仅自建时填写",
			"Usually leave blank to use built-in relay when GATEWAY is selected; set only for self-hosting")
		bangumiGatewayURLPlaceholder = pickLoc(zh,
			"留空使用内置网关；自建填 https://api.example.com/bgm",
			"Blank = built-in relay; self-hosted: https://api.example.com/bgm")
		bangumiGatewayAPIKeyDesc = pickLoc(zh,
			"0600 只写保护；一般留空即可（留空保留磁盘原值，或自动使用内置网关 Key）",
			"Saved with 0600 write-only protection; leave blank to keep disk value or use built-in key")
	}

	return []map[string]any{
		{
			"key": "dandanplayUseProxy", "group": "network-sources",
			"label":       pickLoc(zh, "通过 cfdanban 网关获取弹幕", "Use cfdanban Relay for Danmaku"),
			"description": dandanUseProxyDesc,
			"type":        "bool", "default": hasBuiltInDandan,
		},
		{
			"key": "dandanplayProxyUrl", "group": "network-sources",
			"label":       pickLoc(zh, "自定义弹弹play 网关地址", "Custom DanDanPlay Relay URL"),
			"description": dandanProxyURLDesc,
			"type":        "string",
			"placeholder": dandanProxyURLPlaceholder,
		},
		{
			"key": "dandanplayProxyApiKey", "group": "network-sources",
			"label":       pickLoc(zh, "弹弹play 网关 API Key", "DanDanPlay Relay API Key"),
			"description": dandanProxyAPIKeyDesc,
			"type":        "secret",
		},
		{
			"key": "dandanplayAppId", "group": "network-sources",
			"label":       pickLoc(zh, "自备弹弹play AppID", "Own DanDanPlay AppID"),
			"description": pickLoc(zh, "仅在关闭上方网关开关、直连弹弹play 官方接口时填写；留空时本地 .xml 离线弹幕仍可用", "Only needed when relay is disabled for direct official API access (local .xml works without credentials)"),
			"type":        "string",
			"placeholder": pickLoc(zh, "关闭网关直连时填写（可选）", "Optional: only for direct official API"),
		},
		{
			"key": "dandanplayAppSecret", "group": "network-sources",
			"label":       pickLoc(zh, "自备弹弹play AppSecret", "Own DanDanPlay AppSecret"),
			"description": pickLoc(zh, "0600 只写保护；留空保留磁盘原值，环境变量凭证永不落盘", "Saved with 0600 write-only protection; leave blank to keep disk value (env secrets never written to disk)"),
			"type":        "secret",
		},
		{
			"key": "bangumiSourcePreset", "group": "network-sources",
			"label":       pickLoc(zh, "Bangumi 评论数据源", "Bangumi Data Source"),
			"description": pickLoc(zh, "推荐保持「官方直连」无中转；若本地网络访问 bgm.tv 不稳，可一键切换为「网关代理」", "Recommended to keep Official Direct; switch to Relay Gateway if direct access to bgm.tv is unstable"),
			"type":        "select", "default": config.DefaultBangumiSourcePreset(),
			"options": []map[string]any{
				{"value": "OFFICIAL", "label": pickLoc(zh, "官方直连 (OFFICIAL · 推荐)", "Official Direct (OFFICIAL · Recommended)")},
				{"value": "GATEWAY", "label": bangumiGatewayOptionLabel},
			},
		},
		{
			"key": "bangumiGatewayUrl", "group": "network-sources",
			"label":       pickLoc(zh, "自定义 Bangumi 网关地址", "Custom Bangumi Gateway URL"),
			"description": bangumiGatewayURLDesc,
			"type":        "string",
			"placeholder": bangumiGatewayURLPlaceholder,
		},
		{
			"key": "bangumiGatewayApiKey", "group": "network-sources",
			"label":       pickLoc(zh, "Bangumi 网关 API Key", "Bangumi Gateway API Key"),
			"description": bangumiGatewayAPIKeyDesc,
			"type":        "secret",
		},
		{
			"key": "networkProxyUrl", "group": "network-sources",
			"label":       pickLoc(zh, "全局 HTTP / SOCKS5 代理", "Global HTTP / SOCKS5 Proxy"),
			"description": pickLoc(zh, "可选：仅作用于本插件的网络请求，留空则自动跟随系统代理或直连（不支持含账号密码的代理地址）", "Optional plugin-scoped proxy; leave blank to follow system proxy or connect directly (no embedded user:pass)"),
			"type":        "string",
			"placeholder": "http://127.0.0.1:7890",
		},
	}
}

func buildCacheAdvancedFields(zh bool) []map[string]any {
	return []map[string]any{
		{
			"key": "localBiliXmlSidecar", "group": "cache-advanced",
			"label":       pickLoc(zh, "自动加载同目录 .xml 离线弹幕", "Auto-Load Local .xml Danmaku"),
			"description": pickLoc(zh, "优先读取与视频同名的 .xml / .danmaku.xml 文件，完全离线零联网", "Automatically loads <video>.xml or <video>.danmaku.xml next to your video with zero network traffic"),
			"type":        "bool", "default": true,
		},
		{
			"key": "danmakuDiskCacheEnabled", "group": "cache-advanced",
			"label":       pickLoc(zh, "启用本地弹幕磁盘缓存", "Enable Danmaku Disk Cache"),
			"description": pickLoc(zh, "将拉取过的弹幕在本地缓存 7 天，重看同集秒开且节省网络请求", "Caches fetched danmaku locally for 7 days for instant replay and fewer requests"),
			"type":        "bool", "default": true,
		},
		{
			"key": "danmakuAllowInsecureHttpFallback", "group": "cache-advanced",
			"label":       pickLoc(zh, "允许非本机明文 HTTP 网关", "Allow Non-Loopback Plain HTTP"),
			"description": pickLoc(zh, "默认仅允许 HTTPS 与本机回环地址；仅在局域网内自建无 HTTPS 网关时才需要开启", "Defaults to HTTPS and loopback only; enable only for a plain HTTP relay on your trusted LAN"),
			"type":        "bool", "default": false,
		},
	}
}

// handleAdminSchema returns the endgame flat fields[] + groups[] schema respecting X-Mpvhub-Locale.
func (s *RPCServer) handleAdminSchema(w http.ResponseWriter, r *http.Request) {
	zh := isZhReq(r)
	snap, err := s.engine.SnapshotLiveState(r.Context())
	if err != nil {
		writeRPCError(w, http.StatusServiceUnavailable, "engine_unavailable", err.Error())
		return
	}

	canLive := !s.adminOnly
	hasBuiltInDandan := security.HasOfficialDandanplayProxy()
	hasBuiltInBangumi := security.HasOfficialBangumiGateway()

	clearCacheDesc := pickLoc(zh,
		"清除本地弹幕与 Bangumi 缓存并重新匹配当前视频",
		"Clear cached danmaku and Bangumi matches, then refresh current video")
	if s.adminOnly {
		clearCacheDesc = pickLoc(zh,
			"清除本地磁盘弹幕缓存与番剧匹配记录（不影响你的插件设置）",
			"Clear cached danmaku files and match records (keeps your settings intact)")
	}

	fields := make([]map[string]any, 0, 33)
	fields = append(fields, buildDanmakuBasicFields(canLive, zh)...)
	fields = append(fields, buildDanmakuFilterFields(canLive, zh)...)
	fields = append(fields, buildNetworkSourceFields(hasBuiltInDandan, hasBuiltInBangumi, zh)...)
	fields = append(fields, buildCacheAdvancedFields(zh)...)

	writeRPCJSON(w, http.StatusOK, map[string]any{
		"protocolVersion": runtimehub.ProtocolVersionV1,
		"schemaVersion":   1,
		"pluginId":        PluginID,
		"displayName":     pickLoc(zh, DisplayNameZH, DisplayNameEN),
		"configFile":      "script-opts/uvu_plugin.json",
		"configMode":      "0600",
		"statusItems":     s.buildAdminStatusItems(r.Context(), snap, zh),
		"actions": []map[string]any{
			{
				"id":              "test_connection",
				"label":           pickLoc(zh, "测试接口连通性", "Test Connection"),
				"description":     pickLoc(zh, "使用当前表单草稿（无需先保存）检测弹幕源与 Bangumi 连通性", "Check DanDanPlay and Bangumi reachability using your current unsaved form values"),
				"passDraftValues": true,
			},
			{
				"id":          "clear_cache",
				"label":       pickLoc(zh, "清理本地缓存", "Clear Local Cache"),
				"description": clearCacheDesc,
				"variant":     "danger",
			},
		},
		"values":      app.SanitizedConfigMap(snap.Config),
		"secretState": app.BuildSecretState(snap.Config),
		"groups":      buildAdminSchemaGroups(s.adminOnly, hasBuiltInDandan || hasBuiltInBangumi, zh),
		"fields":      fields,
	})
}

func (s *RPCServer) handleAdminAction(w http.ResponseWriter, r *http.Request) {
	var req app.AdminActionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeRPCError(w, http.StatusBadRequest, "invalid_json", "invalid_json")
		return
	}
	req.Locale = r.Header.Get("X-Mpvhub-Locale")
	res := s.engine.ExecuteAdminAction(r.Context(), req)
	if !s.adminOnly && req.ActionID == "clear_cache" && res.OK {
		s.bumpRevisionAndNotify(nil, []string{"comments", "reviews"})
	}
	writeRPCJSON(w, http.StatusOK, res)
}

func (s *RPCServer) handleAdminValidate(w http.ResponseWriter, r *http.Request) {
	var req app.AdminValidateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeRPCError(w, http.StatusBadRequest, "invalid_json", "invalid_json")
		return
	}
	req.Locale = r.Header.Get("X-Mpvhub-Locale")
	res := app.ValidateAndRenderConfig(req)
	if !res.Valid {
		writeRPCJSON(w, http.StatusBadRequest, res)
		return
	}
	writeRPCJSON(w, http.StatusOK, res)
}
