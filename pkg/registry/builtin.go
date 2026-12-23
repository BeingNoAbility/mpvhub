package registry

import "github.com/BeingNoAbility/mpvhub/pkg/mpvconf"

func fptr(v float64) *float64 { return &v }

func zhPkg(name, summary string) map[string]PackageL10n {
	return map[string]PackageL10n{"zh-CN": {Name: name, Summary: summary}}
}

func zhRec(name, desc string) map[string]RecipeL10n {
	return map[string]RecipeL10n{"zh-CN": {Name: name, Description: desc}}
}

func zhOpt(label string) map[string]OptionL10n {
	return map[string]OptionL10n{"zh-CN": {Label: label}}
}

func strOpts(vals ...string) []OptionChoice {
	out := make([]OptionChoice, 0, len(vals))
	for _, v := range vals {
		out = append(out, OptionChoice{Value: v, Label: v})
	}
	return out
}

// OfficialPublicKeyID and OfficialPublicKeyHex can be injected at release build time via -ldflags:
//   -X github.com/BeingNoAbility/mpvhub/pkg/registry.OfficialPublicKeyID=official-2026
//   -X github.com/BeingNoAbility/mpvhub/pkg/registry.OfficialPublicKeyHex=<64-hex-ed25519-pub>
var (
	OfficialPublicKeyID  = ""
	OfficialPublicKeyHex = ""
)

// DefaultOfficialTap returns the official mpvhub signed registry source configuration
// backed by BeingNoAbility/mpvhub-registry (GitHub Pages + jsDelivr global CDN + GitHub Releases fallback).
func DefaultOfficialTap() TapConfig {
	tap := TapConfig{
		ID:       "official",
		Name:     "mpvhub Official Registry",
		IndexURL: "https://beingnoability.github.io/mpvhub-registry/v1",
		Mirrors: []string{
			"https://cdn.jsdelivr.net/gh/BeingNoAbility/mpvhub-registry@gh-pages/v1",
			"https://github.com/BeingNoAbility/mpvhub-registry/releases/download/registry-blobs-v1",
			"https://github.com/BeingNoAbility/mpvhub/releases/latest/download",
		},
		Official: true,
	}
	if OfficialPublicKeyID != "" && OfficialPublicKeyHex != "" {
		tap.PublicKeys = []TrustedKey{{
			KeyID:        OfficialPublicKeyID,
			PublicKeyHex: OfficialPublicKeyHex,
		}}
	}
	return tap
}

// BuiltinPreviewIndex provides the curated 31-package + 5-recipe catalog metadata for offline browsing
// when no remote signed index is reachable yet; installs always require verified artifacts + SHA-256.
func BuiltinPreviewIndex() RegistryIndex {
	return RegistryIndex{
		FormatVersion: 1,
		Serial:        1,
		Packages: []PackageManifest{
			// Modern UI (slot:osc)
			{
				SchemaVersion: 1, ID: "tomasklaen/uosc", Namespace: "tomasklaen", Slug: "uosc", Name: "uosc",
				Summary: "Feature-rich minimalist proximity-based UI for mpv",
				L10n:    zhPkg("uosc 现代界面", "极简高颜值贴边交互界面、菜单与文件浏览器（主流首选）"),
				Category: "ui", Version: "5.13.0", Homepage: "https://github.com/tomasklaen/uosc", License: "LGPL-3.0",
				Provides: []string{"slot:osc"}, Recommends: []string{"po5/thumbfast"},
				MpvConfPatches: map[string]string{"osc": "no", "osd-bar": "no", "border": "no"},
				ScriptOptsName: "uosc", RiskBadges: []string{"native-binary", "subprocess-network"},
				OptionsSchema: []OptionSchemaField{
					{Key: "timeline_style", Label: "Timeline Style", L10n: zhOpt("进度条样式"), Type: "select", Default: "line", Options: strOpts("line", "bar")},
					{Key: "timeline_size", Label: "Timeline Size", L10n: zhOpt("进度条高度(px)"), Type: "number", Default: "40", Min: fptr(16), Max: fptr(80), Unit: "px"},
					{Key: "progress", Label: "Mini Progress Bar", L10n: zhOpt("常驻迷你进度条"), Type: "select", Default: "windowed", Options: strOpts("always", "fullscreen", "windowed", "never")},
					{Key: "volume", Label: "Volume Control", L10n: zhOpt("音量滑块位置"), Type: "select", Default: "right", Options: strOpts("left", "right", "none")},
					{Key: "top_bar", Label: "Top Bar Visibility", L10n: zhOpt("顶栏显示时机"), Type: "select", Default: "no-border", Options: strOpts("never", "no-border", "always")},
					{Key: "scale", Label: "UI Scale", L10n: zhOpt("界面缩放倍率"), Type: "number", Default: "1", Min: fptr(0.5), Max: fptr(2.5), Step: fptr(0.1)},
					{Key: "languages", Label: "UI Language", L10n: zhOpt("菜单语言"), Type: "string", Default: "slang,en"},
				},
			},
			{
				SchemaVersion: 1, ID: "samillion/modernz", Namespace: "samillion", Slug: "modernz", Name: "ModernZ",
				Summary: "Sleek modern OSC replacing deprecated ModernX with active maintenance",
				L10n:    zhPkg("ModernZ 现代底栏", "活跃维护的现代化底栏 OSC（替代停更的 ModernX）"),
				Category: "ui", Version: "0.3.3", Homepage: "https://github.com/Samillion/ModernZ", License: "MIT",
				Provides: []string{"slot:osc"}, Recommends: []string{"po5/thumbfast"},
				MpvConfPatches: map[string]string{"osc": "no"},
				ScriptOptsName: "modernz", RiskBadges: []string{"pure-script"},
				OptionsSchema: []OptionSchemaField{
					{Key: "showwindowed", Label: "Show in Windowed Mode", L10n: zhOpt("窗口模式显示控制栏"), Type: "bool", Default: "yes"},
					{Key: "showfullscreen", Label: "Show in Fullscreen", L10n: zhOpt("全屏模式显示控制栏"), Type: "bool", Default: "yes"},
					{Key: "hidetimeout", Label: "Hide Timeout (ms)", L10n: zhOpt("自动隐藏延迟(毫秒)"), Type: "number", Default: "2000", Min: fptr(300), Max: fptr(10000), Unit: "ms"},
					{Key: "seekbarfg_color", Label: "Seekbar Color", L10n: zhOpt("进度条高亮色"), Type: "color", Default: "#E39C42"},
				},
			},
			{
				SchemaVersion: 1, ID: "po5/thumbfast", Namespace: "po5", Slug: "thumbfast", Name: "thumbfast",
				Summary: "High-performance on-the-fly thumbnailer script for mpv",
				L10n:    zhPkg("thumbfast 进度条缩略图", "高性能零缓存进度条实时预览缩略图引擎"),
				Category: "ui", Version: "1.0.0", Homepage: "https://github.com/po5/thumbfast", License: "MPL-2.0",
				Provides: []string{"slot:thumbnailer"},
				ScriptOptsName: "thumbfast", RiskBadges: []string{"subprocess-network"},
				OptionsSchema: []OptionSchemaField{
					{Key: "max_height", Label: "Max Height", L10n: zhOpt("缩略图最大高度"), Type: "number", Default: "200", Min: fptr(80), Max: fptr(480), Unit: "px"},
					{Key: "max_width", Label: "Max Width", L10n: zhOpt("缩略图最大宽度"), Type: "number", Default: "200", Min: fptr(80), Max: fptr(640), Unit: "px"},
					{Key: "hwdec", Label: "Hardware Decode", L10n: zhOpt("缩略图硬解加速"), Type: "bool", Default: "yes"},
					{Key: "network", Label: "Enable on Network/NAS", L10n: zhOpt("网络/SMB 路径启用缩略图"), Type: "bool", Default: "no"},
				},
			},
			// Studio Extension Plugins
			{
				SchemaVersion: 1, ID: "uvu/uvu-anime", Namespace: "uvu", Slug: "uvu-anime", Name: "UvU Anime",
				Summary: "Cross-platform Danmaku (Dandanplay) + Bangumi Comments HUD & Phone Companion",
				L10n:    zhPkg("UvU 弹幕与 Bangumi 评论", "三档无损弹幕渲染 + Bangumi 单集评论/长评 + 手机副屏联动扩展"),
				Category: "extension", Version: "0.2.0", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/uvu-anime", License: "GPL-3.0",
				Provides: []string{"slot:danmaku"},
				ScriptOptsName: "uvu_plugin", RiskBadges: []string{"native-binary", "subprocess-network"},
				Extension: &ExtensionSpec{Protocol: "ext-v1", ConfigFile: "script-opts/uvu_plugin.json", ConfigMode: "0600"},
				OptionsSchema: []OptionSchemaField{
					{Key: "prefer_external_prompt", Label: "Prefer Native OS Search Dialog", L10n: zhOpt("使用系统原生搜索框（Linux 中文输入法）"), Type: "bool", Default: "no"},
					{Key: "key_comments", Label: "Comments HUD Key", L10n: zhOpt("评论抽屉快捷键"), Type: "string", Default: "C"},
					{Key: "key_manual", Label: "Manual Match Key", L10n: zhOpt("手动匹配快捷键"), Type: "string", Default: "M"},
					{Key: "key_danmaku", Label: "Toggle Danmaku Key", L10n: zhOpt("弹幕开关快捷键"), Type: "string", Default: "D"},
					{Key: "key_studio", Label: "Open Studio Key", L10n: zhOpt("打开控制中心快捷键（留空不占用）"), Type: "string", Default: ""},
				},
			},
			// First-Party v1 Plugins (mpvhub/*)
			{
				SchemaVersion: 1, ID: "mpvhub/sub-pause", Namespace: "mpvhub", Slug: "sub-pause", Name: "Subtitle Line Pause",
				Summary: "Automatically pause at the end of each subtitle line for effortless language listening & shadowing",
				L10n:    zhPkg("外语逐句暂停", "每句字幕播完自动暂停，方便外语精听与影子跟读练习，按快捷键随时继续下一句"),
				Category: "script", Version: "1.0.0", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/sub-pause", License: "MIT",
				ScriptOptsName: "sub_pause", RiskBadges: []string{"pure-script"},
			},
			{
				SchemaVersion: 1, ID: "mpvhub/chapter-skip", Namespace: "mpvhub", Slug: "chapter-skip", Name: "Chapter Auto-Skip",
				Summary: "Automatically skip anime openings, endings, and sponsor chapters with one-key undo",
				L10n:    zhPkg("片头片尾自动跳过", "自动识别并跳过 MKV 剧集的片头、片尾与预告章节，支持一键撤销回到原位置"),
				Category: "script", Version: "1.0.0", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/chapter-skip", License: "MIT",
				Provides: []string{"slot:mpvhub.chapter-skip"}, ScriptOptsName: "chapter_skip", RiskBadges: []string{"pure-script"},
			},
			{
				SchemaVersion: 1, ID: "mpvhub/sharpen-lite", Namespace: "mpvhub", Slug: "sharpen-lite", Name: "Sharpen Lite",
				Summary: "Ultra-lightweight contrast sharpening filter that crisps up soft videos with minimal GPU load",
				L10n:    zhPkg("轻度画面锐化", "极低显卡占用的柔和锐化滤镜，让偏糊的老片和网盘视频线条更清晰自然"),
				Category: "shader", Version: "1.0.0", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/sharpen-lite", License: "MIT",
				Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/mpvhub_sharpen_lite.glsl", Stage: "sharpen", Order: 10}},
				RiskBadges: []string{"pure-script"},
			},
			{
				SchemaVersion: 1, ID: "mpvhub/file-remote", Namespace: "mpvhub", Slug: "file-remote", Name: "Remote Media Browser",
				Summary: "Browse local folders and switch or queue videos right from your phone on the same Wi-Fi",
				L10n:    zhPkg("手机远程选片", "躺在沙发上用手机浏览电脑里的本地影视文件夹，一键切集或加入播放列表"),
				Category: "extension", Version: "1.0.0", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/file-remote", License: "MIT",
				Provides: []string{"slot:media-browser"}, SystemDeps: []string{"python3"}, ScriptOptsName: "mpvhub_file_remote",
				Extension: &ExtensionSpec{Protocol: "ext-v1", ConfigFile: "script-opts/mpvhub_file_remote.conf", ConfigMode: "0644"},
				RiskBadges: []string{"subprocess-network"},
			},
			{
				SchemaVersion: 1, ID: "mpvhub/bookmarks", Namespace: "mpvhub", Slug: "bookmarks", Name: "Bookmarks & A-B Loop",
				Summary: "Save favorite moments, jump between timestamps, and loop A-B clips from mpv or your phone",
				L10n:    zhPkg("时间书签与片段循环", "一键收藏精彩画面时间点、随时回跳，并支持手机与快捷键设置 A-B 片段循环"),
				Category: "extension", Version: "1.0.0", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/bookmarks", License: "MIT",
				Provides: []string{"slot:mpvhub.bookmarks"}, ScriptOptsName: "mpvhub_bookmarks",
				Extension: &ExtensionSpec{Protocol: "ext-v1", ConfigFile: "script-opts/mpvhub_bookmarks.json", ConfigMode: "0600"},
				RiskBadges: []string{"native-binary", "subprocess-network"},
			},
			// Playback Experience Scripts
			{SchemaVersion: 1, ID: "mpv-org/autoload", Namespace: "mpv-org", Slug: "autoload", Name: "autoload", Summary: "Auto-populate playlist with sibling directory media", L10n: zhPkg("同目录自动连播", "打开单集自动加载同文件夹后续剧集连播"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/mpv-player/mpv", License: "ISC", ScriptOptsName: "autoload", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "po5/memo", Namespace: "po5", Slug: "memo", Name: "memo", Summary: "Recent files menu for mpv", L10n: zhPkg("最近播放历史记录", "可视化最近观看历史与一键续播菜单"), Category: "script", Version: "1.4.0", Homepage: "https://github.com/po5/memo", License: "MIT", ScriptOptsName: "memo", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "dyphire/sponsorblock-minimal", Namespace: "dyphire", Slug: "sponsorblock-minimal", Name: "sponsorblock_minimal", Summary: "Minimal SponsorBlock segment skipper", L10n: zhPkg("自动跳过片头/广告", "极简自动跳过赞助/片头片段脚本"), Category: "script", Version: "1.1.0", Homepage: "https://github.com/dyphire/mpv-scripts", License: "MIT", Provides: []string{"slot:sponsor-skip"}, ScriptOptsName: "sponsorblock_minimal", RiskBadges: []string{"subprocess-network"}},
			{SchemaVersion: 1, ID: "benjamin-v/sub-pause", Namespace: "benjamin-v", Slug: "sub-pause", Name: "sub-pause", Summary: "Pause after each subtitle line for language study", L10n: zhPkg("逐句字幕暂停（外语学习）", "每句字幕结束自动暂停，适合精听跟读"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/benjamin-v/mpv-sub-pause", License: "MIT", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "ekisu/mpv-webm", Namespace: "ekisu", Slug: "mpv-webm", Name: "mpv-webm", Summary: "Interactive clip encoder for mpv", L10n: zhPkg("片段截取导出 GIF/WebM", "播放器内直接选起止点截取片段"), Category: "script", Version: "1.2.0", Homepage: "https://github.com/ekisu/mpv-webm", License: "MIT", ScriptOptsName: "webm", RiskBadges: []string{"subprocess-network"}},
			{SchemaVersion: 1, ID: "christoph-heinrich/quality-menu", Namespace: "christoph-heinrich", Slug: "quality-menu", Name: "quality-menu", Summary: "Switch yt-dlp video/audio formats on the fly", L10n: zhPkg("在线流画质切换菜单", "播放网络流时一键切换清晰度与音轨"), Category: "script", Version: "4.1.0", Homepage: "https://github.com/christoph-heinrich/mpv-quality-menu", License: "MIT", ScriptOptsName: "quality_menu", RiskBadges: []string{"subprocess-network"}},
			{SchemaVersion: 1, ID: "4e6/mpv-reload", Namespace: "4e6", Slug: "mpv-reload", Name: "reload", Summary: "Automatic and manual stream reload on stall", L10n: zhPkg("断流自动重载", "NAS/网络流卡死时自动重连恢复播放"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/4e6/mpv-reload", License: "MIT", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "occivink/seek-to", Namespace: "occivink", Slug: "seek-to", Name: "seek-to", Summary: "Jump directly to HH:MM:SS timestamp", L10n: zhPkg("精准时间点跳转", "键入时分秒精准空降时间点"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/occivink/mpv-scripts", License: "Unlicense", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "eisa01/smart-copy-paste", Namespace: "eisa01", Slug: "smart-copy-paste", Name: "SmartCopyPaste", Summary: "Paste URLs/paths directly into mpv", L10n: zhPkg("剪贴板粘贴即播", "Ctrl+V 直接把剪贴板链接或路径丢进播放器"), Category: "script", Version: "2.3.0", Homepage: "https://github.com/Eisa01/mpv-scripts", License: "MIT", RiskBadges: []string{"subprocess-network"}},
			{SchemaVersion: 1, ID: "jonniek/playlistmanager", Namespace: "jonniek", Slug: "playlistmanager", Name: "playlistmanager", Summary: "Interactive playlist editor & sort", L10n: zhPkg("可视化播放列表管理", "键盘排序、筛选、保存播放列表"), Category: "script", Version: "1.3.0", Homepage: "https://github.com/jonniek/mpv-playlistmanager", License: "Unlicense", Provides: []string{"slot:playlist"}, ScriptOptsName: "playlistmanager", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "dyphire/chapterskip", Namespace: "dyphire", Slug: "chapterskip", Name: "chapterskip", Summary: "Skip Opening/Ending chapters automatically", L10n: zhPkg("章节自动跳过 OP/ED", "识别 MKV 章节名自动跳过 OP/ED"), Category: "script", Version: "1.2.0", Homepage: "https://github.com/dyphire/mpv-scripts", License: "MIT", ScriptOptsName: "chapterskip", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "cogentredtester/file-browser", Namespace: "cogentredtester", Slug: "file-browser", Name: "file-browser", Summary: "Browse local & remote directories inside mpv", L10n: zhPkg("多协议文件浏览器", "在 mpv 内浏览本地与 FTP/WebDAV 目录"), Category: "script", Version: "1.5.0", Homepage: "https://github.com/CogentRedTester/mpv-file-browser", License: "MIT", Provides: []string{"slot:media-browser"}, ScriptOptsName: "file_browser", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "occivink/crop", Namespace: "occivink", Slug: "crop", Name: "crop", Summary: "Interactive video cropping tool", L10n: zhPkg("可视化画面裁切", "鼠标框选裁切视频黑边"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/occivink/mpv-scripts", License: "Unlicense", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "observeroftime/clipshot", Namespace: "observeroftime", Slug: "clipshot", Name: "clipshot", Summary: "Copy current frame screenshot directly to OS clipboard", L10n: zhPkg("截图直存剪贴板", "一键截屏直接复制进系统剪贴板"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/ObserverOfTime/mpv-scripts", License: "MIT", RiskBadges: []string{"subprocess-network"}},
			{SchemaVersion: 1, ID: "dyphire/sub-search", Namespace: "dyphire", Slug: "sub-search", Name: "sub-search", Summary: "Search and load subtitles from online providers", L10n: zhPkg("在线字幕搜挂", "播放器内搜索并即时挂载外挂字幕"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/dyphire/mpv-scripts", License: "MIT", Provides: []string{"slot:subtitle-search"}, RiskBadges: []string{"subprocess-network"}},
			{SchemaVersion: 1, ID: "mpv-org/stats-plus", Namespace: "mpv-org", Slug: "stats-plus", Name: "stats-plus", Summary: "Enhanced playback & GPU telemetry overlay", L10n: zhPkg("增强画质信息面板", "按 i 展示详细解码/着色器/掉帧统计"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/mpv-player/mpv", License: "LGPL-2.1", RiskBadges: []string{"pure-script"}},
			// GLSL Shaders
			{SchemaVersion: 1, ID: "bloc97/anime4k", Namespace: "bloc97", Slug: "anime4k", Name: "Anime4K v4", Summary: "High-quality real-time anime upscaling GLSL shaders", L10n: zhPkg("Anime4K 动漫实时超分着色器", "1080p 番剧实时 4K 线条锐化与去模糊着色器"), Category: "shader", Version: "4.0.1", Homepage: "https://github.com/bloc97/Anime4K", License: "MIT", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "igv/fsrcnnx", Namespace: "igv", Slug: "fsrcnnx", Name: "FSRCNNX", Summary: "Neural network luma upscaler shader", L10n: zhPkg("FSRCNNX 神经网络升频", "高还原度轻量级 CNN 亮度升频着色器"), Category: "shader", Version: "1.1.0", Homepage: "https://github.com/igv/FSRCNN-TensorFlow", License: "MIT", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "igv/ssimsuperres", Namespace: "igv", Slug: "ssimsuperres", Name: "SSimSuperRes", Summary: "Structure-preserving super resolution down/upscaler", L10n: zhPkg("SSimSuperRes 锐度保真升频", "自然无油画感的电影级结构保真超分"), Category: "shader", Version: "1.0.0", Homepage: "https://gist.github.com/igv", License: "MIT", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "igv/krigbilateral", Namespace: "igv", Slug: "krigbilateral", Name: "KrigBilateral", Summary: "High-accuracy chroma upscaling shader", L10n: zhPkg("KrigBilateral 色度升频", "消除 4:2:0 红蓝边缘锯齿的高精度色度着色器"), Category: "shader", Version: "1.0.0", Homepage: "https://gist.github.com/igv", License: "MIT", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "bjin/ravu", Namespace: "bjin", Slug: "ravu", Name: "RAVU Lite", Summary: "Rapid and accurate video upscaling shaders", L10n: zhPkg("RAVU 轻量超分", "低功耗中端核显友好的实时超分着色器"), Category: "shader", Version: "1.0.0", Homepage: "https://github.com/bjin/mpv-prescalers", License: "GPL-3.0", RiskBadges: []string{"pure-script"}},
			{SchemaVersion: 1, ID: "igv/adaptive-sharpen", Namespace: "igv", Slug: "adaptive-sharpen", Name: "Adaptive Sharpen", Summary: "Edge-aware curve-guided sharpening", L10n: zhPkg("自适应锐化着色器", "不产生白边振铃的温和边缘自适应锐化"), Category: "shader", Version: "1.0.0", Homepage: "https://gist.github.com/igv", License: "MIT", RiskBadges: []string{"pure-script"}},
		},
		Recipes: []RecipeSpec{
			{
				SchemaVersion: 1, ID: "mpvhub-essentials", Name: "mpvhub Official Essentials",
				Description: "Ready-to-watch official starter pack: subtitle line pause, chapter auto-skip, light sharpening, phone file browser, and timestamp bookmarks",
				L10n:        zhRec("mpvhub 官方精选开箱套装", "官方精选即装即用：外语逐句暂停 + 片头片尾跳过 + 轻度画面锐化 + 手机远程选片 + 时间书签与片段循环。"),
				Packages:    []string{"mpvhub/sub-pause", "mpvhub/chapter-skip", "mpvhub/sharpen-lite", "mpvhub/file-remote", "mpvhub/bookmarks"},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"keep-open": "yes", "save-position-on-quit": "yes",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11", "sub-font": "Microsoft YaHei UI"},
					"darwin":  {"gpu-api": "vulkan", "sub-font": "PingFang SC"},
					"linux":   {"gpu-api": "vulkan"},
				},
			},
			{
				SchemaVersion: 1, ID: "minimal-modern", Name: "Minimal Modern",
				Description: "Clean uosc interface, timeline thumbnails, auto next episode, and smooth hardware decoding",
				L10n:        zhRec("极简现代（全平台通用）", "清爽的 uosc 现代界面 + 进度条预览缩略图 + 自动连播下一集 + 流畅省电硬解，开箱即用。"),
				Packages:    []string{"tomasklaen/uosc", "po5/thumbfast", "mpv-org/autoload", "po5/memo"},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"keep-open": "yes", "save-position-on-quit": "yes", "demuxer-max-bytes": "256MiB",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11", "sub-font": "Microsoft YaHei UI"},
					"darwin":  {"gpu-api": "vulkan", "sub-font": "PingFang SC"},
					"linux":   {"gpu-api": "vulkan"},
				},
			},
			{
				SchemaVersion: 1, ID: "anime-danmaku", Name: "Anime 4K + Danmaku",
				Description: "uosc UI, timeline thumbnails, Anime4K upscaling, danmaku & Bangumi comments, and debanding",
				L10n:        zhRec("二次元追番全家桶", "uosc 界面 + 进度条缩略图 + Anime4K 清晰度增强 + 弹幕与番剧评论 + 暗场去色带，追番一步到位。"),
				Packages:    []string{"tomasklaen/uosc", "po5/thumbfast", "mpv-org/autoload", "bloc97/anime4k", "uvu/uvu-anime"},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"deband": "yes", "deband-iterations": "2", "sub-ass-override": "yes",
					"slang": "chs,sc,zh-Hans,zh,chi,cht", "alang": "jpn,ja,chi,zh",
					"keep-open": "yes", "save-position-on-quit": "yes",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11", "sub-font": "Microsoft YaHei UI"},
					"darwin":  {"gpu-api": "vulkan", "sub-font": "PingFang SC"},
					"linux":   {"gpu-api": "vulkan"},
				},
			},
			{
				SchemaVersion: 1, ID: "cinema-hdr", Name: "Cinema HDR",
				Description: "Tuned for 4K HDR movies with natural HDR tone mapping, high-fidelity upscaling, and large NAS buffer",
				L10n:        zhRec("电影原盘 HDR 影院", "为 4K HDR 电影调校：自然细腻的 HDR 色调映射 + 电影级画质增强 + 512 MiB 大缓冲，局域网看原盘更稳。"),
				Packages:    []string{"tomasklaen/uosc", "po5/thumbfast", "igv/ssimsuperres", "igv/krigbilateral"},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"tone-mapping": "spline", "hdr-compute-peak": "yes", "dither-depth": "auto",
					"demuxer-max-bytes": "512MiB", "keep-open": "yes", "save-position-on-quit": "yes",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11"},
					"darwin":  {"gpu-api": "vulkan"},
					"linux":   {"gpu-api": "vulkan"},
				},
			},
			{
				SchemaVersion: 1, ID: "laptop-eco", Name: "Low-Power Laptop",
				Description: "Battery-first setup with lightweight ModernZ controls, low-power hardware decoding, and slim memory buffer",
				L10n:        zhRec("轻薄本低功耗省电", "笔记本续航优先：轻巧 ModernZ 控制栏 + 省电硬件解码 + 低内存占用，风扇安静、看剧更持久。"),
				Packages:    []string{"samillion/modernz", "po5/thumbfast", "mpv-org/autoload"},
				Options: map[string]string{
					"vo": "gpu", "profile": "fast", "hwdec": "auto-safe",
					"deband": "no", "interpolation": "no", "demuxer-max-bytes": "64MiB",
					"keep-open": "yes", "save-position-on-quit": "yes",
				},
			},
		},
	}
}
