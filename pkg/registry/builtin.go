package registry

func fptr(v float64) *float64 { return &v }

// DefaultOfficialTap returns the official mpvhub signed registry source configuration.
// Supports key rotation via multiple TrustedKeys and mirror fallback.
func DefaultOfficialTap() TapConfig {
	return TapConfig{
		ID:       "official",
		Name:     "mpvhub Official Registry",
		IndexURL: "https://beingnoability.github.io/mpvhub-registry/v1",
		Mirrors: []string{
			"https://cdn.jsdelivr.net/gh/BeingNoAbility/mpvhub-registry@gh-pages/v1",
		},
		Official: true,
	}
}

// BuiltinPreviewIndex provides the curated 26-package + 4-recipe catalog metadata for offline browsing
// when no remote signed index is reachable yet; installs always require verified artifacts + SHA-256.
func BuiltinPreviewIndex() RegistryIndex {
	return RegistryIndex{
		FormatVersion: 1,
		Serial:        1,
		Packages: []PackageManifest{
			// Modern UI (slot:osc)
			{
				ID: "tomasklaen/uosc", Namespace: "tomasklaen", Slug: "uosc", Name: "uosc", DisplayNameZH: "uosc 现代界面",
				Summary: "Feature-rich minimalist proximity-based UI for mpv", SummaryZH: "极简高颜值贴边交互界面、菜单与文件浏览器（主流首选）",
				Category: "ui", Version: "5.8.0", Homepage: "https://github.com/tomasklaen/uosc", License: "LGPL-3.0",
				Provides: []string{"slot:osc"}, Requires: []string{"po5/thumbfast"},
				MpvConfPatches: map[string]string{"osc": "no", "osd-bar": "no", "border": "no"},
				ScriptOptsName: "uosc", RiskBadges: []string{"native-binary", "subprocess-network"},
				OptionsSchema: []OptionSchemaField{
					{Key: "timeline_style", Label: "Timeline Style", LabelZH: "进度条样式", Type: "select", Default: "line", Choices: []string{"line", "bar"}},
					{Key: "timeline_size", Label: "Timeline Size", LabelZH: "进度条高度(px)", Type: "number", Default: "40", Min: fptr(16), Max: fptr(80)},
					{Key: "progress", Label: "Mini Progress Bar", LabelZH: "常驻迷你进度条", Type: "select", Default: "windowed", Choices: []string{"always", "fullscreen", "windowed", "never"}},
					{Key: "volume", Label: "Volume Control", LabelZH: "音量滑块位置", Type: "select", Default: "right", Choices: []string{"left", "right", "none"}},
					{Key: "top_bar", Label: "Top Bar Visibility", LabelZH: "顶栏显示时机", Type: "select", Default: "no-border", Choices: []string{"never", "no-border", "always"}},
					{Key: "scale", Label: "UI Scale", LabelZH: "界面缩放倍率", Type: "number", Default: "1", Min: fptr(0.5), Max: fptr(2.5)},
					{Key: "languages", Label: "UI Language", LabelZH: "菜单语言", Type: "string", Default: "slang,en"},
				},
			},
			{
				ID: "samillion/modernz", Namespace: "samillion", Slug: "modernz", Name: "ModernZ", DisplayNameZH: "ModernZ 现代底栏",
				Summary: "Sleek modern OSC replacing deprecated ModernX with active maintenance", SummaryZH: "活跃维护的现代化底栏 OSC（替代停更的 ModernX）",
				Category: "ui", Version: "0.2.5", Homepage: "https://github.com/Samillion/ModernZ", License: "MIT",
				Provides: []string{"slot:osc"}, Requires: []string{"po5/thumbfast"},
				MpvConfPatches: map[string]string{"osc": "no"},
				ScriptOptsName: "modernz", RiskBadges: []string{"pure-script"},
				OptionsSchema: []OptionSchemaField{
					{Key: "showwindowed", Label: "Show in Windowed Mode", LabelZH: "窗口模式显示控制栏", Type: "bool", Default: "yes"},
					{Key: "showfullscreen", Label: "Show in Fullscreen", LabelZH: "全屏模式显示控制栏", Type: "bool", Default: "yes"},
					{Key: "hidetimeout", Label: "Hide Timeout (ms)", LabelZH: "自动隐藏延迟(毫秒)", Type: "number", Default: "2000", Min: fptr(300), Max: fptr(10000)},
					{Key: "seekbarfg_color", Label: "Seekbar Color", LabelZH: "进度条高亮色", Type: "color", Default: "#E39C42"},
				},
			},
			{
				ID: "po5/thumbfast", Namespace: "po5", Slug: "thumbfast", Name: "thumbfast", DisplayNameZH: "thumbfast 进度条缩略图",
				Summary: "High-performance on-the-fly thumbnailer script for mpv", SummaryZH: "高性能零缓存进度条实时预览缩略图引擎",
				Category: "ui", Version: "1.0.0", Homepage: "https://github.com/po5/thumbfast", License: "MPL-2.0",
				Provides: []string{"slot:thumbnailer"},
				ScriptOptsName: "thumbfast", RiskBadges: []string{"subprocess-network"},
				OptionsSchema: []OptionSchemaField{
					{Key: "max_height", Label: "Max Height", LabelZH: "缩略图最大高度", Type: "number", Default: "200", Min: fptr(80), Max: fptr(480)},
					{Key: "max_width", Label: "Max Width", LabelZH: "缩略图最大宽度", Type: "number", Default: "200", Min: fptr(80), Max: fptr(640)},
					{Key: "hwdec", Label: "Hardware Decode", LabelZH: "缩略图硬解加速", Type: "bool", Default: "yes"},
					{Key: "network", Label: "Enable on Network/NAS", LabelZH: "网络/SMB 路径启用缩略图", Type: "bool", Default: "no"},
				},
			},
			// Studio Extension Plugins
			{
				ID: "uvu/uvu-anime", Namespace: "uvu", Slug: "uvu-anime", Name: "UvU Anime", DisplayNameZH: "UvU 弹幕与 Bangumi 评论",
				Summary: "Cross-platform Danmaku (Dandanplay) + Bangumi Comments HUD & Phone Companion", SummaryZH: "三档无损弹幕渲染 + Bangumi 单集评论/长评 + 手机副屏联动扩展",
				Category: "extension", Version: "0.2.0", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/uvu-anime", License: "GPL-3.0",
				Provides: []string{"slot:danmaku"},
				ScriptOptsName: "uvu_plugin", RiskBadges: []string{"native-binary", "subprocess-network"}, StudioExtension: true,
				OptionsSchema: []OptionSchemaField{
					{Key: "prefer_external_prompt", Label: "Prefer Native OS Search Dialog", LabelZH: "使用系统原生搜索框（Linux 中文输入法）", Type: "bool", Default: "no"},
					{Key: "key_comments", Label: "Comments HUD Key", LabelZH: "评论抽屉快捷键", Type: "string", Default: "C"},
					{Key: "key_manual", Label: "Manual Match Key", LabelZH: "手动匹配快捷键", Type: "string", Default: "M"},
					{Key: "key_danmaku", Label: "Toggle Danmaku Key", LabelZH: "弹幕开关快捷键", Type: "string", Default: "D"},
					{Key: "key_studio", Label: "Open Studio Key", LabelZH: "打开控制中心快捷键", Type: "string", Default: "Ctrl+,"},
				},
			},
			// Playback Experience Scripts
			{ID: "mpv-org/autoload", Namespace: "mpv-org", Slug: "autoload", Name: "autoload", DisplayNameZH: "同目录自动连播", Summary: "Auto-populate playlist with sibling directory media", SummaryZH: "打开单集自动加载同文件夹后续剧集连播", Category: "script", Version: "1.0.0", Homepage: "https://github.com/mpv-player/mpv", License: "ISC", ScriptOptsName: "autoload", RiskBadges: []string{"pure-script"}},
			{ID: "po5/memo", Namespace: "po5", Slug: "memo", Name: "memo", DisplayNameZH: "最近播放历史记录", Summary: "Recent files menu for mpv", SummaryZH: "可视化最近观看历史与一键续播菜单", Category: "script", Version: "1.4.0", Homepage: "https://github.com/po5/memo", License: "MIT", ScriptOptsName: "memo", RiskBadges: []string{"pure-script"}},
			{ID: "dyphire/sponsorblock-minimal", Namespace: "dyphire", Slug: "sponsorblock-minimal", Name: "sponsorblock_minimal", DisplayNameZH: "自动跳过片头/广告", Summary: "Minimal SponsorBlock segment skipper", SummaryZH: "极简自动跳过赞助/片头片段脚本", Category: "script", Version: "1.1.0", Homepage: "https://github.com/dyphire/mpv-scripts", License: "MIT", ScriptOptsName: "sponsorblock_minimal", RiskBadges: []string{"subprocess-network"}},
			{ID: "benjamin-v/sub-pause", Namespace: "benjamin-v", Slug: "sub-pause", Name: "sub-pause", DisplayNameZH: "逐句字幕暂停（外语学习）", Summary: "Pause after each subtitle line for language study", SummaryZH: "每句字幕结束自动暂停，适合精听跟读", Category: "script", Version: "1.0.0", Homepage: "https://github.com/benjamin-v/mpv-sub-pause", License: "MIT", RiskBadges: []string{"pure-script"}},
			{ID: "ekisu/mpv-webm", Namespace: "ekisu", Slug: "mpv-webm", Name: "mpv-webm", DisplayNameZH: "片段截取导出 GIF/WebM", Summary: "Interactive clip encoder for mpv", SummaryZH: "播放器内直接选起止点截取片段", Category: "script", Version: "1.2.0", Homepage: "https://github.com/ekisu/mpv-webm", License: "MIT", ScriptOptsName: "webm", RiskBadges: []string{"subprocess-network"}},
			{ID: "christoph-heinrich/quality-menu", Namespace: "christoph-heinrich", Slug: "quality-menu", Name: "quality-menu", DisplayNameZH: "在线流画质切换菜单", Summary: "Switch yt-dlp video/audio formats on the fly", SummaryZH: "播放网络流时一键切换清晰度与音轨", Category: "script", Version: "4.1.0", Homepage: "https://github.com/christoph-heinrich/mpv-quality-menu", License: "MIT", ScriptOptsName: "quality_menu", RiskBadges: []string{"subprocess-network"}},
			{ID: "4e6/mpv-reload", Namespace: "4e6", Slug: "mpv-reload", Name: "reload", DisplayNameZH: "断流自动重载", Summary: "Automatic and manual stream reload on stall", SummaryZH: "NAS/网络流卡死时自动重连恢复播放", Category: "script", Version: "1.0.0", Homepage: "https://github.com/4e6/mpv-reload", License: "MIT", RiskBadges: []string{"pure-script"}},
			{ID: "occivink/seek-to", Namespace: "occivink", Slug: "seek-to", Name: "seek-to", DisplayNameZH: "精准时间点跳转", Summary: "Jump directly to HH:MM:SS timestamp", SummaryZH: "键入时分秒精准空降时间点", Category: "script", Version: "1.0.0", Homepage: "https://github.com/occivink/mpv-scripts", License: "Unlicense", RiskBadges: []string{"pure-script"}},
			{ID: "ema/smart-copy-paste", Namespace: "ema", Slug: "smart-copy-paste", Name: "SmartCopyPaste", DisplayNameZH: "剪贴板粘贴即播", Summary: "Paste URLs/paths directly into mpv", SummaryZH: "Ctrl+V 直接把剪贴板链接或路径丢进播放器", Category: "script", Version: "2.3.0", Homepage: "https://github.com/Eisa01/mpv-scripts", License: "MIT", RiskBadges: []string{"subprocess-network"}},
			{ID: "jonniek/playlistmanager", Namespace: "jonniek", Slug: "playlistmanager", Name: "playlistmanager", DisplayNameZH: "可视化播放列表管理", Summary: "Interactive playlist editor & sort", SummaryZH: "键盘排序、筛选、保存播放列表", Category: "script", Version: "1.3.0", Homepage: "https://github.com/jonniek/mpv-playlistmanager", License: "Unlicense", ScriptOptsName: "playlistmanager", RiskBadges: []string{"pure-script"}},
			{ID: "dyphire/chapterskip", Namespace: "dyphire", Slug: "chapterskip", Name: "chapterskip", DisplayNameZH: "章节自动跳过 OP/ED", Summary: "Skip Opening/Ending chapters automatically", SummaryZH: "识别 MKV 章节名自动跳过 OP/ED", Category: "script", Version: "1.2.0", Homepage: "https://github.com/dyphire/mpv-scripts", License: "MIT", ScriptOptsName: "chapterskip", RiskBadges: []string{"pure-script"}},
			{ID: "cogentredtester/file-browser", Namespace: "cogentredtester", Slug: "file-browser", Name: "file-browser", DisplayNameZH: "多协议文件浏览器", Summary: "Browse local & remote directories inside mpv", SummaryZH: "在 mpv 内浏览本地与 FTP/WebDAV 目录", Category: "script", Version: "1.5.0", Homepage: "https://github.com/CogentRedTester/mpv-file-browser", License: "MIT", ScriptOptsName: "file_browser", RiskBadges: []string{"pure-script"}},
			{ID: "occivink/crop", Namespace: "occivink", Slug: "crop", Name: "crop", DisplayNameZH: "可视化画面裁切", Summary: "Interactive video cropping tool", SummaryZH: "鼠标框选裁切视频黑边", Category: "script", Version: "1.0.0", Homepage: "https://github.com/occivink/mpv-scripts", License: "Unlicense", RiskBadges: []string{"pure-script"}},
			{ID: "aves/clipshot", Namespace: "aves", Slug: "clipshot", Name: "clipshot", DisplayNameZH: "截图直存剪贴板", Summary: "Copy current frame screenshot directly to OS clipboard", SummaryZH: "一键截屏直接复制进系统剪贴板", Category: "script", Version: "1.0.0", Homepage: "https://github.com/ObserverOfTime/mpv4discord", License: "MIT", RiskBadges: []string{"subprocess-network"}},
			{ID: "dyphire/sub-search", Namespace: "dyphire", Slug: "sub-search", Name: "sub-search", DisplayNameZH: "在线字幕搜挂", Summary: "Search and load subtitles from online providers", SummaryZH: "播放器内搜索并即时挂载外挂字幕", Category: "script", Version: "1.0.0", Homepage: "https://github.com/dyphire/mpv-scripts", License: "MIT", Provides: []string{"slot:sub-search"}, RiskBadges: []string{"subprocess-network"}},
			{ID: "mpv-org/stats-plus", Namespace: "mpv-org", Slug: "stats-plus", Name: "stats-plus", DisplayNameZH: "增强画质信息面板", Summary: "Enhanced playback & GPU telemetry overlay", SummaryZH: "按 i 展示详细解码/着色器/掉帧统计", Category: "script", Version: "1.0.0", Homepage: "https://github.com/mpv-player/mpv", License: "LGPL-2.1", RiskBadges: []string{"pure-script"}},
			// GLSL Shaders
			{ID: "bloc97/anime4k", Namespace: "bloc97", Slug: "anime4k", Name: "Anime4K v4", DisplayNameZH: "Anime4K 动漫实时超分着色器", Summary: "High-quality real-time anime upscaling GLSL shaders", SummaryZH: "1080p 番剧实时 4K 线条锐化与去模糊着色器", Category: "shader", Version: "4.0.1", Homepage: "https://github.com/bloc97/Anime4K", License: "MIT", RiskBadges: []string{"pure-script"}},
			{ID: "igv/fsrcnnx", Namespace: "igv", Slug: "fsrcnnx", Name: "FSRCNNX", DisplayNameZH: "FSRCNNX 神经网络升频", Summary: "Neural network luma upscaler shader", SummaryZH: "高还原度轻量级 CNN 亮度升频着色器", Category: "shader", Version: "1.1.0", Homepage: "https://github.com/igv/FSRCNN-TensorFlow", License: "MIT", RiskBadges: []string{"pure-script"}},
			{ID: "igv/ssimsuperres", Namespace: "igv", Slug: "ssimsuperres", Name: "SSimSuperRes", DisplayNameZH: "SSimSuperRes 锐度保真升频", Summary: "Structure-preserving super resolution down/upscaler", SummaryZH: "自然无油画感的电影级结构保真超分", Category: "shader", Version: "1.0.0", Homepage: "https://gist.github.com/igv", License: "MIT", RiskBadges: []string{"pure-script"}},
			{ID: "igv/krigbilateral", Namespace: "igv", Slug: "krigbilateral", Name: "KrigBilateral", DisplayNameZH: "KrigBilateral 色度升频", Summary: "High-accuracy chroma upscaling shader", SummaryZH: "消除 4:2:0 红蓝边缘锯齿的高精度色度着色器", Category: "shader", Version: "1.0.0", Homepage: "https://gist.github.com/igv", License: "MIT", RiskBadges: []string{"pure-script"}},
			{ID: "bjin/ravu", Namespace: "bjin", Slug: "ravu", Name: "RAVU Lite", DisplayNameZH: "RAVU 轻量超分", Summary: "Rapid and accurate video upscaling shaders", SummaryZH: "低功耗中端核显友好的实时超分着色器", Category: "shader", Version: "1.0.0", Homepage: "https://github.com/bjin/mpv-prescalers", License: "GPL-3.0", RiskBadges: []string{"pure-script"}},
			{ID: "igv/adaptive-sharpen", Namespace: "igv", Slug: "adaptive-sharpen", Name: "Adaptive Sharpen", DisplayNameZH: "自适应锐化着色器", Summary: "Edge-aware curve-guided sharpening", SummaryZH: "不产生白边振铃的温和边缘自适应锐化", Category: "shader", Version: "1.0.0", Homepage: "https://gist.github.com/igv", License: "MIT", RiskBadges: []string{"pure-script"}},
		},
		Recipes: []RecipeSpec{
			{
				ID: "minimal-modern", Name: "Minimal Modern", NameZH: "极简现代（全平台通用）",
				Description: "Clean uosc UI + thumbnails + auto playlist + safe hardware decoding",
				DescriptionZH: "uosc 现代界面 + 进度条缩略图 + 自动连播 + 稳健硬解，零折腾平替商业播放器。",
				Packages: []string{"tomasklaen/uosc", "po5/thumbfast", "mpv-org/autoload", "po5/memo"},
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
				ID: "anime-danmaku", Name: "Anime 4K + Danmaku", NameZH: "二次元追番全家桶",
				Description: "uosc + thumbfast + Anime4K + UvU Danmaku & Bangumi Comments + Deband",
				DescriptionZH: "uosc + 缩略图 + Anime4K + 弹幕/评论扩展 + 去色带，追番一步到位。",
				Packages: []string{"tomasklaen/uosc", "po5/thumbfast", "mpv-org/autoload", "bloc97/anime4k", "uvu/uvu-anime"},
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
				ID: "cinema-hdr", Name: "Cinema HDR", NameZH: "电影原盘 HDR 影院",
				Description: "libplacebo gpu-next + dynamic HDR tone mapping + SSimSuperRes + KrigBilateral",
				DescriptionZH: "针对 4K HDR 蓝光原盘调校：libplacebo 动态色调映射 + SSimSuperRes + KrigBilateral + 大缓存。",
				Packages: []string{"tomasklaen/uosc", "po5/thumbfast", "igv/ssimsuperres", "igv/krigbilateral"},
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
				ID: "laptop-eco", Name: "Low-Power Laptop", NameZH: "轻薄本低功耗省电",
				Description: "Fast profile + zero-copy hwdec + lightweight ModernZ UI + low RAM cache",
				DescriptionZH: "核显/电池续航优先：fast 预设 + 零拷贝硬解 + 轻量 ModernZ 底栏 + 低内存缓存。",
				Packages: []string{"samillion/modernz", "po5/thumbfast", "mpv-org/autoload"},
				Options: map[string]string{
					"vo": "gpu", "profile": "fast", "hwdec": "auto-safe",
					"deband": "no", "interpolation": "no", "demuxer-max-bytes": "64MiB",
					"keep-open": "yes", "save-position-on-quit": "yes",
				},
			},
		},
	}
}
