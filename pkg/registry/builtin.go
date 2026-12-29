package registry

import "github.com/BeingNoAbility/mpvhub/pkg/mpvconf"

func fptr(v float64) *float64    { return &v }
func sptr(v ...string) *[]string { s := append([]string(nil), v...); return &s }

func zhPkg(name, summary string) map[string]PackageL10n {
	return map[string]PackageL10n{"zh-CN": {Name: name, Summary: summary}}
}

func zhRec(name, desc string) map[string]RecipeL10n {
	return map[string]RecipeL10n{"zh-CN": {Name: name, Description: desc}}
}

func zhOpt(label string) map[string]OptionL10n {
	return map[string]OptionL10n{"zh-CN": {Label: label}}
}

func zhBind(comment string) map[string]mpvconf.InputBindingL10n {
	return map[string]mpvconf.InputBindingL10n{"zh-CN": {Comment: comment}}
}

func strOpts(vals ...string) []OptionChoice {
	out := make([]OptionChoice, 0, len(vals))
	for _, v := range vals {
		out = append(out, OptionChoice{Value: v, Label: v})
	}
	return out
}

// OfficialPublicKeyID and OfficialPublicKeyHex default to the official mpvhub registry Ed25519
// public key so local `go build` binaries verify the official signed index out of the box,
// while still remaining overridable at release build time via -ldflags:
//
//	-X github.com/BeingNoAbility/mpvhub/pkg/registry.OfficialPublicKeyID=<key-id>
//	-X github.com/BeingNoAbility/mpvhub/pkg/registry.OfficialPublicKeyHex=<64-hex-ed25519-pub>
var (
	OfficialPublicKeyID  = "official-2026"
	OfficialPublicKeyHex = "e1c317b33ff30c798dc297b29a6094e222f73bdab5fa7648749305308a2a5c11"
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

// BuiltinPreviewIndex provides the curated catalog metadata for offline browsing
// when no remote signed index is reachable yet; installs always require verified artifacts + SHA-256.
func BuiltinPreviewIndex() RegistryIndex {
	return RegistryIndex{
		FormatVersion: 1,
		Serial:        1,
		Packages: []PackageManifest{
			// Modern UI (slot:osc)
			{
				SchemaVersion: 1, ID: "tomasklaen/uosc", Name: "uosc",
				Summary:  "Feature-rich minimalist proximity-based UI for mpv",
				L10n:     zhPkg("uosc 现代界面", "极简高颜值贴边交互界面、菜单与文件浏览器（主流首选）"),
				Category: "ui", Version: "5.13.0", Homepage: "https://github.com/tomasklaen/uosc", License: "LGPL-2.1",
				Provides: []string{"slot:osc"}, Recommends: []string{"po5/thumbfast"},
				MpvConfPatches: map[string]string{"osc": "no", "osd-bar": "no", "border": "no"},
				ScriptOptsName: "uosc", Capabilities: []string{"native-binary", "subprocess"},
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
				SchemaVersion: 1, ID: "samillion/modernz", Name: "ModernZ",
				Summary:  "Sleek modern OSC replacing deprecated ModernX with active maintenance",
				L10n:     zhPkg("ModernZ 现代底栏", "活跃维护的现代化底栏 OSC（替代停更的 ModernX）"),
				Category: "ui", Version: "0.3.3", Homepage: "https://github.com/Samillion/ModernZ", License: "LGPL-2.1",
				Provides: []string{"slot:osc"}, Recommends: []string{"po5/thumbfast"},
				MpvConfPatches: map[string]string{"osc": "no"},
				ScriptOptsName: "modernz",
				OptionsSchema: []OptionSchemaField{
					{Key: "showwindowed", Label: "Show in Windowed Mode", L10n: zhOpt("窗口模式显示控制栏"), Type: "bool", Default: "yes"},
					{Key: "showfullscreen", Label: "Show in Fullscreen", L10n: zhOpt("全屏模式显示控制栏"), Type: "bool", Default: "yes"},
					{Key: "hidetimeout", Label: "Hide Timeout (ms)", L10n: zhOpt("自动隐藏延迟(毫秒)"), Type: "number", Default: "2000", Min: fptr(300), Max: fptr(10000), Unit: "ms"},
					{Key: "seekbarfg_color", Label: "Seekbar Color", L10n: zhOpt("进度条高亮色"), Type: "color", Default: "#E39C42"},
				},
			},
			{
				SchemaVersion: 1, ID: "po5/thumbfast", Name: "thumbfast",
				Summary:  "High-performance on-the-fly thumbnailer script for mpv",
				L10n:     zhPkg("thumbfast 进度条缩略图", "高性能零缓存进度条实时预览缩略图引擎"),
				Category: "ui", Version: "1.0.0", Homepage: "https://github.com/po5/thumbfast", License: "MPL-2.0",
				Provides:       []string{"slot:thumbnailer"},
				ScriptOptsName: "thumbfast", Capabilities: []string{"subprocess"},
				OptionsSchema: []OptionSchemaField{
					{Key: "max_height", Label: "Max Height", L10n: zhOpt("缩略图最大高度"), Type: "number", Default: "200", Min: fptr(80), Max: fptr(480), Unit: "px"},
					{Key: "max_width", Label: "Max Width", L10n: zhOpt("缩略图最大宽度"), Type: "number", Default: "200", Min: fptr(80), Max: fptr(640), Unit: "px"},
					{Key: "hwdec", Label: "Hardware Decode", L10n: zhOpt("缩略图硬解加速"), Type: "bool", Default: "yes"},
					{Key: "network", Label: "Enable on Network/NAS", L10n: zhOpt("网络/SMB 路径启用缩略图"), Type: "bool", Default: "no"},
				},
			},
			// Studio Extension Plugins
			{
				SchemaVersion: 1, ID: "uvu/uvu-anime", Name: "UvU Anime",
				Summary:  "Cross-platform Danmaku (Dandanplay) + Bangumi Comments HUD & Phone Companion",
				L10n:     zhPkg("UvU 弹幕与 Bangumi 评论", "三档无损弹幕渲染 + 本地繁简实时转换 + Bangumi 单集评论/长评 + 手机副屏联动扩展"),
				Category: "extension", Version: "0.2.4", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/uvu-anime", License: "GPL-3.0",
				Provides:       []string{"slot:danmaku"},
				ScriptOptsName: "uvu_plugin", Capabilities: []string{"native-binary", "network", "subprocess"},
				Extension: &ExtensionSpec{
					Protocol:   "ext-v1",
					ConfigFile: "script-opts/uvu_plugin.json",
					ConfigMode: "0600",
					AdminEntry: &AdminEntrySpec{Kind: "binary", Path: "scripts/uvu/uvu-anime"},
				},
			},
			// First-Party v1 Plugins (mpvhub/*)
			{
				SchemaVersion: 1, ID: "mpvhub/hold-speed", Name: "Hold to Fast-Forward",
				Summary:  "Press and hold a key for instant 2x–3x playback speed, and release to snap right back",
				L10n:     zhPkg("长按倍速播放", "长按快捷键临时开启 2x/3x 倍速快进，松手瞬间恢复原倍速，追剧刷片更顺手"),
				Category: "script", Version: "1.0.2", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/hold-speed", License: "MIT",
				ScriptOptsName: "hold_speed",
			},
			{
				SchemaVersion: 1, ID: "mpvhub/smart-pause", Name: "Smart Pause on Minimize",
				Summary:  "Automatically pause video playback when minimized and resume when restored, without interrupting audio-only listening",
				L10n:     zhPkg("最小化自动暂停", "窗口最小化或失焦时自动暂停视频、还原后无缝续播；纯音频听歌不打断，也不误恢复手动暂停的画面"),
				Category: "script", Version: "1.0.2", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/smart-pause", License: "MIT",
				ScriptOptsName: "smart_pause",
			},
			{
				SchemaVersion: 1, ID: "mpvhub/stream-reload", Name: "Auto Stream Reconnect",
				Summary:  "Automatically reconnect and resume playback when NAS, WebDAV, or HTTP streams stall or drop",
				L10n:     zhPkg("断流自动重连", "看 NAS、WebDAV 或网络流媒体卡顿断流时自动记进度并退避重连续播，不影响本地文件正常播完"),
				Category: "script", Version: "1.0.2", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/stream-reload", License: "MIT",
				ScriptOptsName: "stream_reload",
			},
			{
				SchemaVersion: 1, ID: "mpvhub/auto-crop", Name: "Auto Black-Bar Crop",
				Summary:  "One-key black bar detection and cropping for ultrawide screens, with instant lossless restore",
				L10n:     zhPkg("超宽屏自动去黑边", "一键识别并裁掉影片自带的上下或左右黑边，适配带鱼屏与超宽屏，再按一次无损还原"),
				Category: "script", Version: "1.0.2", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/auto-crop", License: "MIT",
				Provides: []string{"slot:mpvhub.auto-crop"}, ScriptOptsName: "auto_crop",
			},
			{
				SchemaVersion: 1, ID: "mpvhub/night-audio", Name: "Night Audio & Clear Voice",
				Summary:  "Tame sudden loud explosions for late-night viewing or boost dialogue clarity without touching your other audio filters",
				L10n:     zhPkg("深夜护耳与人声增强", "一键切换深夜护耳（柔和压缩防爆炸震耳）与清晰人声（提升对白），采用独立命名滤镜不覆盖你原有的音频滤镜"),
				Category: "script", Version: "1.0.2", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/night-audio", License: "MIT",
				Provides: []string{"slot:mpvhub.night-audio"}, ScriptOptsName: "night_audio",
			},
			{
				SchemaVersion: 1, ID: "mpvhub/sleep-timer", Name: "Sleep Timer & Gentle Fade",
				Summary:  "Set a bedtime countdown or stop after the current episode, smoothly fading out volume before pausing",
				L10n:     zhPkg("睡前定时与渐弱暂停", "支持 15/30/45/60 分钟睡前倒计时与播完当前集自动停止，到期前渐弱音量再暂停，取消或续播自动恢复原音量"),
				Category: "script", Version: "1.0.2", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/sleep-timer", License: "MIT",
				Provides: []string{"slot:mpvhub.sleep-timer"}, ScriptOptsName: "sleep_timer",
				InputBindings: []mpvconf.InputBinding{
					{Key: "Alt+t", Command: "script-message mpvhub-sleep-timer-cycle", Comment: "! Playback > Sleep Timer (Cycle Presets)", L10n: zhBind("循环切换睡前定时档位")},
					{Key: "Alt+Shift+t", Command: "script-message mpvhub-sleep-timer-end-of-file", Comment: "! Playback > Sleep After Current Episode", L10n: zhBind("播完当前集后自动停止")},
					{Key: "Alt+x", Command: "script-message mpvhub-sleep-timer-cancel", Comment: "! Playback > Cancel Sleep Timer", L10n: zhBind("取消睡前定时")},
				},
			},
			{
				SchemaVersion: 1, ID: "mpvhub/sub-pause", Name: "Language Listening Assistant",
				Summary:  "Auto-pause at each subtitle line, replay sentences with one key, and practice blind listening with quick subtitle peek",
				L10n:     zhPkg("外语精听学习助手", "支持每句字幕自动暂停、一键复读当前或上一句台词，以及盲听隐藏字幕与临时偷看字幕"),
				Category: "script", Version: "1.1.2", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/sub-pause", License: "MIT",
				ScriptOptsName: "sub_pause",
			},
			{
				SchemaVersion: 1, ID: "mpvhub/chapter-skip", Name: "Chapter Auto-Skip",
				Summary:  "Automatically skip anime openings, endings, and sponsor chapters with one-key undo",
				L10n:     zhPkg("片头片尾自动跳过", "自动识别并跳过 MKV 剧集的片头、片尾与预告章节，支持一键撤销回到原位置"),
				Category: "script", Version: "1.0.2", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/chapter-skip", License: "MIT",
				Provides: []string{"slot:mpvhub.chapter-skip"}, ScriptOptsName: "chapter_skip",
			},
			{
				SchemaVersion: 1, ID: "mpvhub/sharpen-lite", Name: "Sharpen Lite",
				Summary:  "Ultra-lightweight contrast sharpening filter that crisps up soft videos with minimal GPU load",
				L10n:     zhPkg("轻度画面锐化", "极低显卡占用的柔和锐化滤镜，让偏糊的老片和网盘视频线条更清晰自然"),
				Category: "shader", Version: "1.0.1", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/sharpen-lite", License: "MIT",
				Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/mpvhub_sharpen_lite.glsl", Stage: "sharpen", Order: 10}},
			},
			{
				SchemaVersion: 1, ID: "mpvhub/file-remote", Name: "Remote Media Browser",
				Summary:  "Browse local folders and switch or queue videos right from your phone on the same Wi-Fi",
				L10n:     zhPkg("手机远程选片", "躺在沙发上用手机浏览电脑里的本地影视文件夹，一键切集或加入播放列表"),
				Category: "extension", Version: "1.0.3", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/file-remote", License: "MIT",
				Provides: []string{"slot:media-browser"}, SystemDeps: []string{"python3"}, ScriptOptsName: "mpvhub_file_remote",
				OSOverrides: map[string]OSOverrideBlock{"windows": {SystemDeps: sptr("python")}},
				Extension: &ExtensionSpec{
					Protocol:   "ext-v1",
					ConfigFile: "script-opts/mpvhub_file_remote.conf",
					ConfigMode: "0644",
					AdminEntry: &AdminEntrySpec{Kind: "python", Path: "scripts/mpvhub_file_remote/file_remote_server.py"},
				},
				Capabilities: []string{"fs-write", "native-binary", "subprocess"},
			},
			{
				SchemaVersion: 1, ID: "mpvhub/bookmarks", Name: "Bookmarks & A-B Loop",
				Summary:  "Save favorite moments, jump between timestamps, and loop A-B clips from mpv or your phone",
				L10n:     zhPkg("时间书签与片段循环", "一键收藏精彩画面时间点、随时回跳，并支持手机与快捷键设置 A-B 片段循环"),
				Category: "extension", Version: "1.0.3", Homepage: "https://github.com/BeingNoAbility/mpvhub/tree/main/plugins/bookmarks", License: "MIT",
				Provides: []string{"slot:mpvhub.bookmarks"}, ScriptOptsName: "mpvhub_bookmarks",
				Extension: &ExtensionSpec{
					Protocol:   "ext-v1",
					ConfigFile: "script-opts/mpvhub_bookmarks.json",
					ConfigMode: "0600",
					AdminEntry: &AdminEntrySpec{Kind: "binary", Path: "scripts/mpvhub_bookmarks/mpvhub-bookmarks"},
				},
				Capabilities: []string{"native-binary", "subprocess"},
			},
			// Playback Experience Scripts
			{SchemaVersion: 1, ID: "mpv-org/autoload", Name: "autoload", Summary: "Auto-populate playlist with sibling directory media", L10n: zhPkg("同目录自动连播", "打开单集自动加载同文件夹后续剧集连播"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/mpv-player/mpv", License: "LGPL-2.1-or-later", ScriptOptsName: "autoload"},
			{SchemaVersion: 1, ID: "po5/memo", Name: "memo", Summary: "Recent files menu for mpv", L10n: zhPkg("最近播放历史记录", "可视化最近观看历史与一键续播菜单"), Category: "script", Version: "1.4.0", Homepage: "https://github.com/po5/memo", License: "GPL-3.0", ScriptOptsName: "memo"},
			{SchemaVersion: 1, ID: "christoph-heinrich/quality-menu", Name: "quality-menu", Summary: "Switch yt-dlp video/audio formats on the fly", L10n: zhPkg("在线流画质切换菜单", "播放网络流时一键切换清晰度与音轨"), Category: "script", Version: "4.2.1", Homepage: "https://github.com/christoph-heinrich/mpv-quality-menu", License: "GPL-2.0", SystemDeps: []string{"yt-dlp"}, ScriptOptsName: "quality-menu", Capabilities: []string{"subprocess"}},
			{SchemaVersion: 1, ID: "occivink/seek-to", Name: "seek-to", Summary: "Jump directly to HH:MM:SS timestamp", L10n: zhPkg("精准时间点跳转", "键入时分秒精准空降时间点"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/occivink/mpv-scripts", License: "Unlicense"},
			{SchemaVersion: 1, ID: "eisa01/smart-copy-paste", Name: "SmartCopyPaste", Summary: "Paste URLs/paths directly into mpv", L10n: zhPkg("剪贴板粘贴即播", "Ctrl+V 直接把剪贴板链接或路径丢进播放器"), Category: "script", Version: "2.3.0", Homepage: "https://github.com/Eisa01/mpv-scripts", License: "BSD-2-Clause", Capabilities: []string{"subprocess"}},
			{SchemaVersion: 1, ID: "jonniek/playlistmanager", Name: "playlistmanager", Summary: "Interactive playlist editor & sort", L10n: zhPkg("可视化播放列表管理", "键盘排序、筛选、保存播放列表"), Category: "script", Version: "1.3.0", Homepage: "https://github.com/jonniek/mpv-playlistmanager", License: "Unlicense", Provides: []string{"slot:playlist"}, ScriptOptsName: "playlistmanager"},
			{SchemaVersion: 1, ID: "cogentredtester/file-browser", Name: "file-browser", Summary: "Browse local & remote directories inside mpv", L10n: zhPkg("多协议文件浏览器", "在 mpv 内浏览本地与 FTP/WebDAV 目录"), Category: "script", Version: "1.5.0", Homepage: "https://github.com/CogentRedTester/mpv-file-browser", License: "MIT", Provides: []string{"slot:media-browser"}, ScriptOptsName: "file_browser", Capabilities: []string{"subprocess"}},
			{SchemaVersion: 1, ID: "occivink/crop", Name: "crop", Summary: "Interactive video cropping tool", L10n: zhPkg("可视化画面裁切", "鼠标框选裁切视频黑边"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/occivink/mpv-scripts", License: "Unlicense"},
			{SchemaVersion: 1, ID: "observeroftime/clipshot", Name: "clipshot", Summary: "Copy current frame screenshot directly to OS clipboard", L10n: zhPkg("截图直存剪贴板", "一键截屏直接复制进系统剪贴板"), Category: "script", Version: "1.0.0", Homepage: "https://github.com/ObserverOfTime/mpv-scripts", License: "0BSD", Capabilities: []string{"subprocess"}},
			// GLSL Shaders
			{
				SchemaVersion: 1, ID: "bloc97/anime4k", Name: "Anime4K v4",
				Summary:  "High-quality real-time anime upscaling GLSL shaders with multi-mode presets",
				L10n:     zhPkg("Anime4K 动漫实时超分着色器", "支持 Mode A / B / C 多档预设切换的 1080p 番剧实时 4K 线条锐化与去模糊着色器"),
				Category: "shader", Version: "4.0.1", Homepage: "https://github.com/bloc97/Anime4K", License: "MIT",
				ShaderPresets: []mpvconf.ShaderPreset{
					{
						ID: "mode-a", Label: "Mode A (Restore + Upscale)", Default: true,
						L10n: map[string]mpvconf.ShaderPresetL10n{"zh-CN": {Label: "模式 A（新番修复 + 超分）"}},
						When: &mpvconf.ShaderWhen{MaxHeight: 1080},
						Shaders: []mpvconf.ShaderEntry{
							{Path: "~~/shaders/anime4k/Anime4K_Clamp_Highlights.glsl", Stage: "pre-scale", Order: 10},
							{Path: "~~/shaders/anime4k/Anime4K_Restore_CNN_M.glsl", Stage: "pre-scale", Order: 20},
							{Path: "~~/shaders/anime4k/Anime4K_Upscale_CNN_x2_M.glsl", Stage: "luma-upscale", Order: 10},
							{Path: "~~/shaders/anime4k/Anime4K_AutoDownscalePre_x2.glsl", Stage: "post-scale", Order: 10},
							{Path: "~~/shaders/anime4k/Anime4K_AutoDownscalePre_x4.glsl", Stage: "post-scale", Order: 20},
							{Path: "~~/shaders/anime4k/Anime4K_Upscale_CNN_x2_S.glsl", Stage: "post-scale", Order: 30},
						},
					},
					{
						ID: "mode-b", Label: "Mode B (720p Soft Restore)",
						L10n: map[string]mpvconf.ShaderPresetL10n{"zh-CN": {Label: "模式 B（720p 柔和修复）"}},
						When: &mpvconf.ShaderWhen{MaxHeight: 1080},
						Shaders: []mpvconf.ShaderEntry{
							{Path: "~~/shaders/anime4k/Anime4K_Clamp_Highlights.glsl", Stage: "pre-scale", Order: 10},
							{Path: "~~/shaders/anime4k/Anime4K_Restore_CNN_Soft_M.glsl", Stage: "pre-scale", Order: 20},
							{Path: "~~/shaders/anime4k/Anime4K_Upscale_CNN_x2_M.glsl", Stage: "luma-upscale", Order: 10},
							{Path: "~~/shaders/anime4k/Anime4K_AutoDownscalePre_x2.glsl", Stage: "post-scale", Order: 10},
							{Path: "~~/shaders/anime4k/Anime4K_AutoDownscalePre_x4.glsl", Stage: "post-scale", Order: 20},
							{Path: "~~/shaders/anime4k/Anime4K_Upscale_CNN_x2_S.glsl", Stage: "post-scale", Order: 30},
						},
					},
					{
						ID: "mode-c", Label: "Mode C (Clean Upscale Only)",
						L10n: map[string]mpvconf.ShaderPresetL10n{"zh-CN": {Label: "模式 C（纯净高码率仅超分）"}},
						When: &mpvconf.ShaderWhen{MaxHeight: 1080},
						Shaders: []mpvconf.ShaderEntry{
							{Path: "~~/shaders/anime4k/Anime4K_Clamp_Highlights.glsl", Stage: "pre-scale", Order: 10},
							{Path: "~~/shaders/anime4k/Anime4K_Upscale_Denoise_CNN_x2_M.glsl", Stage: "luma-upscale", Order: 10},
							{Path: "~~/shaders/anime4k/Anime4K_AutoDownscalePre_x2.glsl", Stage: "post-scale", Order: 10},
							{Path: "~~/shaders/anime4k/Anime4K_AutoDownscalePre_x4.glsl", Stage: "post-scale", Order: 20},
							{Path: "~~/shaders/anime4k/Anime4K_Upscale_CNN_x2_S.glsl", Stage: "post-scale", Order: 30},
						},
					},
				},
			},
			{SchemaVersion: 1, ID: "igv/fsrcnnx", Name: "FSRCNNX", Summary: "Neural network luma upscaler shader", L10n: zhPkg("FSRCNNX 神经网络升频", "高还原度轻量级 CNN 亮度升频着色器"), Category: "shader", Version: "1.1.0", Homepage: "https://github.com/igv/FSRCNN-TensorFlow", License: "LGPL-3.0-or-later"},
			{SchemaVersion: 1, ID: "igv/ssimsuperres", Name: "SSimSuperRes", Summary: "Structure-preserving super resolution down/upscaler", L10n: zhPkg("SSimSuperRes 锐度保真升频", "自然无油画感的电影级结构保真超分"), Category: "shader", Version: "1.0.0", Homepage: "https://gist.github.com/igv", License: "LGPL-3.0-or-later"},
			{SchemaVersion: 1, ID: "igv/krigbilateral", Name: "KrigBilateral", Summary: "High-accuracy chroma upscaling shader", L10n: zhPkg("KrigBilateral 色度升频", "消除 4:2:0 红蓝边缘锯齿的高精度色度着色器"), Category: "shader", Version: "1.0.0", Homepage: "https://gist.github.com/igv", License: "LGPL-3.0-or-later"},
			{SchemaVersion: 1, ID: "bjin/ravu", Name: "RAVU Lite", Summary: "Rapid and accurate video upscaling shaders", L10n: zhPkg("RAVU 轻量超分", "低功耗中端核显友好的实时超分着色器"), Category: "shader", Version: "1.0.0", Homepage: "https://github.com/bjin/mpv-prescalers", License: "LGPL-3.0", Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/ravu/ravu-lite-ar-r4.hook", Stage: "luma-upscale", Order: 20}}},
			{SchemaVersion: 1, ID: "igv/adaptive-sharpen", Name: "Adaptive Sharpen", Summary: "Edge-aware curve-guided sharpening", L10n: zhPkg("自适应锐化着色器", "不产生白边振铃的温和边缘自适应锐化"), Category: "shader", Version: "1.0.0", Homepage: "https://gist.github.com/igv", License: "BSD-2-Clause"},
			// Subtitle Font Packs (SIL OFL-1.1)
			{SchemaVersion: 1, ID: "lxgw/wenkai-lite", Name: "LXGW WenKai Lite", Summary: "Elegant open-source Chinese & English subtitle font (SIL OFL-1.1) installed directly to mpv fonts/", L10n: zhPkg("霞鹜文楷精简版字幕字体", "温润耐看的中英开源字幕字体（SIL OFL-1.1），装入 mpv fonts/ 后可在「播放与画质」中选用"), Category: "font", Version: "1.530.0", Homepage: "https://github.com/lxgw/LxgwWenKai-Lite", License: "OFL-1.1"},
			{SchemaVersion: 1, ID: "rsms/inter", Name: "Inter Subtitle Font", Summary: "Crisp, highly readable modern sans-serif subtitle font (Regular & SemiBold, SIL OFL-1.1)", L10n: zhPkg("Inter 现代英文字幕字体", "专为屏幕阅读优化的清晰无衬线字幕字体（含常规与半粗体，SIL OFL-1.1）"), Category: "font", Version: "4.1.0", Homepage: "https://github.com/rsms/inter", License: "OFL-1.1"},
		},
		Recipes: []RecipeSpec{
			{
				SchemaVersion: 1, ID: "mpvhub-essentials", Name: "mpvhub Official Essentials",
				Description: "Ready-to-watch official starter pack: hold-to-speed, night audio, chapter auto-skip, light sharpening, language listening, phone file browser, and bookmarks",
				L10n:        zhRec("mpvhub 官方精选开箱套装", "官方精选即装即用：长按倍速 + 深夜护耳人声 + 片头片尾跳过 + 轻度锐化 + 外语精听 + 手机远程选片 + 时间书签。"),
				Packages:    []string{"mpvhub/hold-speed", "mpvhub/night-audio", "mpvhub/chapter-skip", "mpvhub/sub-pause", "mpvhub/sharpen-lite", "mpvhub/file-remote", "mpvhub/bookmarks"},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"keep-open": "yes", "save-position-on-quit": "yes",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11", "sub-font": "Microsoft YaHei UI"},
					"darwin":  {"gpu-api": "auto", "sub-font": "PingFang SC"},
					"linux":   {"gpu-api": "vulkan"},
				},
			},
			{
				SchemaVersion: 1, ID: "minimal-modern", Name: "Minimal Modern",
				Description: "Clean uosc interface, thumbnails, auto next episode, hold-to-speed, smart pause on minimize, and auto stream reconnect",
				L10n:        zhRec("极简现代（全平台通用）", "清爽 uosc 界面 + 进度条缩略图 + 自动连播 + 长按倍速 + 最小化自动暂停 + 断流重连，零折腾平替商业播放器。"),
				Packages:    []string{"tomasklaen/uosc", "po5/thumbfast", "mpv-org/autoload", "po5/memo", "mpvhub/hold-speed", "mpvhub/smart-pause", "mpvhub/stream-reload"},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"keep-open": "yes", "save-position-on-quit": "yes", "demuxer-max-bytes": "256MiB",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11", "sub-font": "Microsoft YaHei UI"},
					"darwin":  {"gpu-api": "auto", "sub-font": "PingFang SC"},
					"linux":   {"gpu-api": "vulkan"},
				},
			},
			{
				SchemaVersion: 1, ID: "anime-danmaku", Name: "Anime 4K + Danmaku",
				Description: "uosc UI, thumbnails, Anime4K upscaling, danmaku & Bangumi comments, hold-to-speed, OP/ED auto-skip, and debanding",
				L10n:        zhRec("二次元追番全家桶", "uosc 界面 + 进度条缩略图 + Anime4K 增强 + 弹幕与番剧评论 + 长按倍速 + 片头片尾跳过 + 去色带，追番一步到位。"),
				Packages:    []string{"tomasklaen/uosc", "po5/thumbfast", "mpv-org/autoload", "bloc97/anime4k", "uvu/uvu-anime", "mpvhub/hold-speed", "mpvhub/chapter-skip"},
				ShaderPresets: map[string]string{
					"bloc97/anime4k": "mode-a",
				},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"deband": "yes", "deband-iterations": "2", "sub-ass-override": "yes",
					"slang": "chs,sc,zh-Hans,zh,chi,cht", "alang": "jpn,ja,chi,zh",
					"keep-open": "yes", "save-position-on-quit": "yes",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11", "sub-font": "Microsoft YaHei UI"},
					"darwin":  {"gpu-api": "auto", "sub-font": "PingFang SC"},
					"linux":   {"gpu-api": "vulkan"},
				},
			},
			{
				SchemaVersion: 1, ID: "cinema-hdr", Name: "Cinema HDR",
				Description: "Tuned for 4K HDR movies with natural tone mapping, high-fidelity upscaling, auto black-bar crop, night audio, and NAS reconnect",
				L10n:        zhRec("电影原盘 HDR 影院", "为 4K HDR 电影调校：自然色调映射 + 电影级画质增强 + 超宽屏去黑边 + 深夜护耳人声 + NAS 断流重连与大缓冲。"),
				Packages:    []string{"tomasklaen/uosc", "po5/thumbfast", "igv/ssimsuperres", "igv/krigbilateral", "mpvhub/auto-crop", "mpvhub/night-audio", "mpvhub/stream-reload"},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"tone-mapping": "spline", "hdr-compute-peak": "yes", "dither-depth": "auto",
					"demuxer-max-bytes": "512MiB", "keep-open": "yes", "save-position-on-quit": "yes",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11"},
					"darwin":  {"gpu-api": "auto"},
					"linux":   {"gpu-api": "vulkan"},
				},
			},
			{
				SchemaVersion: 1, ID: "laptop-eco", Name: "Low-Power Laptop",
				Description: "Battery-first setup with lightweight ModernZ controls, smart pause on minimize, sleep timer, and gentle night audio",
				L10n:        zhRec("轻薄本低功耗省电", "笔记本续航优先：轻巧 ModernZ 控制栏 + 省电硬解 + 最小化自动暂停 + 睡前定时 + 深夜护耳，安静更持久。"),
				Packages:    []string{"samillion/modernz", "po5/thumbfast", "mpv-org/autoload", "mpvhub/smart-pause", "mpvhub/sleep-timer", "mpvhub/night-audio"},
				Options: map[string]string{
					"vo": "gpu", "profile": "fast", "hwdec": "auto-safe",
					"deband": "no", "interpolation": "no", "demuxer-max-bytes": "64MiB",
					"keep-open": "yes", "save-position-on-quit": "yes",
				},
			},
			{
				SchemaVersion: 1, ID: "language-learning", Name: "Language Listening & Shadowing",
				Description: "Designed for foreign-language listening practice with subtitle-line auto-pause, sentence replay, blind peek, clip bookmarks, and hold-to-speed",
				L10n:        zhRec("外语精听与影子跟读", "为美剧/日剧/外语学习打造：逐句暂停 + 一键复读 + 盲听偷看字幕 + 金句时间书签 + 长按倍速，精听跟读效率翻倍。"),
				Packages:    []string{"tomasklaen/uosc", "mpvhub/sub-pause", "mpvhub/bookmarks", "mpvhub/hold-speed"},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"keep-open": "yes", "save-position-on-quit": "yes", "sub-auto": "fuzzy",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11", "sub-font": "Microsoft YaHei UI"},
					"darwin":  {"gpu-api": "auto", "sub-font": "PingFang SC"},
					"linux":   {"gpu-api": "vulkan"},
				},
				ScriptOptsDefaults: map[string]map[string]string{
					"mpvhub/sub-pause": {"auto-pause": "yes"},
				},
			},
			{
				SchemaVersion: 1, ID: "bedtime-cozy", Name: "Late-Night Cozy Bedside",
				Description: "Perfect for dorms or bedtime viewing with gentle night audio, smooth volume-fade sleep timer, phone remote folder browsing, and smart pause",
				L10n:        zhRec("深夜寝室 / 躺床伴侣", "寝室与睡前观影专属：轻巧 ModernZ 底栏 + 深夜护耳不炸耳 + 渐弱休眠定时 + 躺床手机远程选片 + 最小化暂停。"),
				Packages:    []string{"samillion/modernz", "po5/thumbfast", "mpvhub/night-audio", "mpvhub/sleep-timer", "mpvhub/file-remote", "mpvhub/smart-pause"},
				Options: map[string]string{
					"vo": "gpu-next", "profile": "high-quality", "hwdec": "auto-safe",
					"keep-open": "yes", "save-position-on-quit": "yes",
				},
				OSOptions: map[string]map[string]string{
					"windows": {"gpu-api": "d3d11", "sub-font": "Microsoft YaHei UI"},
					"darwin":  {"gpu-api": "auto", "sub-font": "PingFang SC"},
					"linux":   {"gpu-api": "vulkan"},
				},
				ScriptOptsDefaults: map[string]map[string]string{
					"mpvhub/night-audio": {"default_mode": "night"},
				},
			},
		},
	}
}
