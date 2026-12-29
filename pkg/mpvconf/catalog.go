package mpvconf

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

// ChoiceOption represents one UI choice item enriched with local mpv capability availability.
type ChoiceOption struct {
	Value           string `json:"value"`
	Label           string `json:"label"`
	LabelEN         string `json:"labelEn,omitempty"`
	Supported       bool   `json:"supported"`
	Unsupported     string `json:"unsupportedReason,omitempty"`
	UnsupportedCode string `json:"unsupportedCode,omitempty"`
	UnsupportedEN   string `json:"unsupportedReasonEn,omitempty"`
}

// CatalogOption describes one curated high-frequency mpv.conf option (Top 65+ bilingual catalog).
type CatalogOption struct {
	Key             string         `json:"key"`
	Group           string         `json:"group"` // video | hwdec | sub | audio | cache | ui
	Tier            string         `json:"tier"`  // basic (Top 20) | standard (Top 65+)
	LabelZH         string         `json:"labelZh"`
	LabelEN         string         `json:"labelEn"`
	Description     string         `json:"description"`
	DescriptionEN   string         `json:"descriptionEn,omitempty"`
	Aliases         []string       `json:"aliases,omitempty"`
	Control         string         `json:"control"` // select | bool | number | string
	Default         string         `json:"default"`
	Recommended     string         `json:"recommended,omitempty"`
	Min             *float64       `json:"min,omitempty"`
	Max             *float64       `json:"max,omitempty"`
	Step            *float64       `json:"step,omitempty"`
	Choices         []ChoiceOption `json:"choices,omitempty"`
	LivePreview     bool           `json:"livePreview"`
	RestartRequired bool           `json:"restartRequired"`
}

// EnrichedOption merges a CatalogOption with live mpv capabilities and 4-state config provenance.
type EnrichedOption struct {
	CatalogOption
	SupportedByMpv bool   `json:"supportedByMpv"`
	MpvDefault     string `json:"mpvDefault,omitempty"`
	// 4-state provenance: "default" | "user" | "plugin" | "managed"
	Source          string `json:"source"`
	SourceLocation  string `json:"sourceLocation,omitempty"` // e.g. "mpv.conf:L14" | ".mpvhub/managed.mpv.conf"
	UserLocation    string `json:"userLocation,omitempty"`   // e.g. "mpv.conf:L14" (never overwritten when plugin/managed wins)
	EffectiveValue  string `json:"effectiveValue"`
	UserValue       string `json:"userValue,omitempty"`
	PluginSource    string `json:"pluginSource,omitempty"`
	PluginValue     string `json:"pluginValue,omitempty"`
	ManagedValue    string `json:"managedValue,omitempty"`
	UserAfterAnchor bool   `json:"userAfterAnchor,omitempty"`
}

var (
	reByteSizeDefault = regexp.MustCompile(`^(\d+)(?:\.(\d+))?\s*([KMGTPE]i?B)$`)
	reNumericDefault  = regexp.MustCompile(`^(-?\d+)\.(\d+)$`)
)

func normalizeMpvDefault(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := reByteSizeDefault.FindStringSubmatch(s); m != nil {
		intPart, fracPart, unit := m[1], strings.TrimRight(m[2], "0"), m[3]
		if fracPart == "" {
			return intPart + unit
		}
		return intPart + "." + fracPart + unit
	}
	if m := reNumericDefault.FindStringSubmatch(s); m != nil {
		intPart, fracPart := m[1], strings.TrimRight(m[2], "0")
		if fracPart == "" {
			if intPart == "-0" {
				return "0"
			}
			return intPart
		}
		return intPart + "." + fracPart
	}
	return s
}

func fptr(v float64) *float64 { return &v }

func choicesBi(triples ...string) []ChoiceOption {
	out := make([]ChoiceOption, 0, len(triples)/3)
	for i := 0; i+2 < len(triples); i += 3 {
		out = append(out, ChoiceOption{
			Value:     triples[i],
			Label:     triples[i+1],
			LabelEN:   triples[i+2],
			Supported: true,
		})
	}
	return out
}

// CuratedCatalog returns the bilingual Top 65+ mpv.conf knowledge base.
func CuratedCatalog() []CatalogOption {
	return []CatalogOption{
		// ==================== 1. Video & Rendering (画质与渲染) ====================
		{
			Key: "vo", Group: "video", Tier: "basic", LabelZH: "视频输出驱动", LabelEN: "Video Output",
			Description:   "推荐现代显卡使用 gpu-next（基于 libplacebo，HDR/色调映射更强），老旧设备回退 gpu。",
			DescriptionEN: "Use gpu-next (libplacebo) on modern GPUs for superior HDR & tone mapping; fall back to gpu on older hardware.",
			Aliases:       []string{"渲染器", "libplacebo", "gpu-next", "renderer"}, Control: "select", Default: "", Recommended: "gpu-next",
			Choices: choicesBi(
				"gpu-next", "gpu-next (推荐 / libplacebo)", "gpu-next (Recommended / libplacebo)",
				"gpu", "gpu (经典稳定)", "gpu (Classic stable)",
				"libmpv", "libmpv", "libmpv",
				"wlshm", "wlshm", "wlshm",
				"x11", "x11", "x11",
			),
			RestartRequired: true,
		},
		{
			Key: "gpu-api", Group: "video", Tier: "basic", LabelZH: "图形 API", LabelEN: "GPU API",
			Description:   "Windows 推荐 d3d11 或 vulkan；Linux 推荐 vulkan/opengl；macOS 推荐 vulkan/opengl。",
			DescriptionEN: "d3d11 or vulkan on Windows; vulkan or opengl on Linux and macOS (auto works well on most systems).",
			Aliases:       []string{"vulkan", "d3d11", "opengl", "dx11"}, Control: "select", Default: "", Recommended: "auto",
			Choices: choicesBi(
				"auto", "auto (自动选择)", "auto (Auto-detect)",
				"vulkan", "vulkan", "vulkan",
				"d3d11", "d3d11 (Windows)", "d3d11 (Windows)",
				"opengl", "opengl", "opengl",
			),
			RestartRequired: true,
		},
		{
			Key: "profile", Group: "video", Tier: "basic", LabelZH: "内置画质预设", LabelEN: "Built-in Profile",
			Description:   "mpv >= 0.37 推荐 high-quality（已替代旧版 gpu-hq）；核显省电选 fast。",
			DescriptionEN: "high-quality is recommended on mpv 0.37+ (replaces legacy gpu-hq); choose fast for battery savings.",
			Aliases:       []string{"画质", "high-quality", "gpu-hq", "fast"}, Control: "select", Default: "", Recommended: "high-quality",
			Choices: choicesBi(
				"high-quality", "high-quality (高画质推荐)", "high-quality (Recommended)",
				"fast", "fast (低功耗省电)", "fast (Low power)",
				"default", "default (原版默认)", "default (Upstream default)",
			),
			RestartRequired: true,
		},
		{
			Key: "scale", Group: "video", Tier: "basic", LabelZH: "亮度放大算法", LabelEN: "Luma Upscaler",
			Description:   "视频放大时的主插值滤镜，spline36 兼顾锐度与性能，ewa_lanczossharp 更锐利。",
			DescriptionEN: "Primary upscaling filter; spline36 balances sharpness and GPU load, ewa_lanczossharp is crisper.",
			Aliases:       []string{"放大", "升频", "upscale", "lanczos"}, Control: "select", Default: "lanczos", Recommended: "spline36",
			Choices: choicesBi(
				"bilinear", "bilinear (最省电)", "bilinear (Lowest GPU)",
				"spline36", "spline36 (均衡推荐)", "spline36 (Balanced recommended)",
				"lanczos", "lanczos", "lanczos",
				"ewa_lanczos", "ewa_lanczos", "ewa_lanczos",
				"ewa_lanczossharp", "ewa_lanczossharp (高锐度)", "ewa_lanczossharp (Sharpest)",
				"hermite", "hermite", "hermite",
			),
			LivePreview: true,
		},
		{
			Key: "cscale", Group: "video", Tier: "standard", LabelZH: "色度放大算法", LabelEN: "Chroma Upscaler",
			Description:   "用于 4:2:0 视频的色度升频，推荐 spline36 或 mitchell。",
			DescriptionEN: "Chroma plane upscaler for 4:2:0 video; spline36 or mitchell is recommended.",
			Aliases:       []string{"色度", "chroma"}, Control: "select", Default: "", Recommended: "spline36",
			Choices: choicesBi(
				"bilinear", "bilinear", "bilinear",
				"mitchell", "mitchell", "mitchell",
				"spline36", "spline36 (推荐)", "spline36 (Recommended)",
				"ewa_lanczos", "ewa_lanczos", "ewa_lanczos",
			),
			LivePreview: true,
		},
		{
			Key: "dscale", Group: "video", Tier: "standard", LabelZH: "缩小算法", LabelEN: "Downscaler",
			Description:   "高分辨率视频缩放到小屏时的抗锯齿滤镜，mitchell / hermite 观感自然。",
			DescriptionEN: "Filter used when scaling high-res video down to smaller screens; mitchell or hermite looks natural.",
			Aliases:       []string{"缩小", "downscale"}, Control: "select", Default: "hermite", Recommended: "mitchell",
			Choices: choicesBi(
				"bilinear", "bilinear", "bilinear",
				"hermite", "hermite", "hermite",
				"mitchell", "mitchell (推荐)", "mitchell (Recommended)",
				"catmull_rom", "catmull_rom", "catmull_rom",
			),
			LivePreview: true,
		},
		{
			Key: "deband", Group: "video", Tier: "basic", LabelZH: "去色带（Deband）", LabelEN: "Debanding",
			Description:   "显著消除动漫暗场/渐变天空的 8-bit 色彩断层，强烈推荐番剧开启。",
			DescriptionEN: "Removes 8-bit color banding in dark scenes and sky gradients; strongly recommended for anime.",
			Aliases:       []string{"色带", "动漫", "banding"}, Control: "bool", Default: "no", Recommended: "yes", LivePreview: true,
		},
		{
			Key: "deband-iterations", Group: "video", Tier: "standard", LabelZH: "去色带迭代次数", LabelEN: "Deband Iterations",
			Description:   "迭代越多越平滑但越耗 GPU，1~2 为日常甜点。",
			DescriptionEN: "Higher iterations smooth banding further at higher GPU cost; 1–2 is the daily sweet spot.",
			Aliases:       []string{"色带强度"}, Control: "number", Default: "1", Min: fptr(1), Max: fptr(4), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "deband-threshold", Group: "video", Tier: "standard", LabelZH: "去色带阈值", LabelEN: "Deband Threshold",
			Description:   "越大去色带越激进（过高可能抹掉暗部细节），推荐 32~48。",
			DescriptionEN: "Controls debanding strength (too high blurs fine dark details); 32–48 works well.",
			Control:       "number", Default: "48", Recommended: "35", Min: fptr(8), Max: fptr(128), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "deband-range", Group: "video", Tier: "standard", LabelZH: "去色带采样半径", LabelEN: "Deband Range",
			Description:   "搜索色带的像素半径，默认 16。",
			DescriptionEN: "Pixel radius searched for banding gradients (default 16).",
			Control:       "number", Default: "16", Min: fptr(4), Max: fptr(32), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "deband-grain", Group: "video", Tier: "standard", LabelZH: "去色带微噪点", LabelEN: "Deband Grain",
			Description:   "加入轻微动态胶片颗粒掩盖残留色带（0 关闭，推荐 16~24）。",
			DescriptionEN: "Adds subtle dynamic grain to mask residual banding (0 disables; 16–24 recommended).",
			Control:       "number", Default: "32", Recommended: "16", Min: fptr(0), Max: fptr(64), Step: fptr(2), LivePreview: true,
		},
		{
			Key: "dither-depth", Group: "video", Tier: "standard", LabelZH: "色彩抖动位深", LabelEN: "Dither Depth",
			Description:   "auto 自动匹配显示器位深，8/10 强制输出位深。",
			DescriptionEN: "Match output dithering bit depth automatically or force 8-bit / 10-bit output.",
			Aliases:       []string{"抖动", "位深", "10bit"}, Control: "select", Default: "auto",
			Choices: choicesBi(
				"auto", "auto (自动)", "auto (Auto)",
				"no", "no (关闭)", "no (Off)",
				"8", "8-bit", "8-bit",
				"10", "10-bit", "10-bit",
			),
			LivePreview: true,
		},
		{
			Key: "correct-downscaling", Group: "video", Tier: "standard", LabelZH: "精确缩小采样", LabelEN: "Correct Downscaling",
			Description:   "缩小时减少摩尔纹与锯齿。",
			DescriptionEN: "Reduces aliasing and moire artifacts when downscaling video.",
			Control:       "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "linear-downscaling", Group: "video", Tier: "standard", LabelZH: "线性光缩小", LabelEN: "Linear Downscaling",
			Description:   "在线性光空间执行缩小计算，色彩更准确。",
			DescriptionEN: "Performs downscaling in linear light space for more accurate brightness and color.",
			Control:       "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "sigmoid-upscaling", Group: "video", Tier: "standard", LabelZH: "Sigmoid 抗振铃放大", LabelEN: "Sigmoid Upscaling",
			Description:   "减轻高对比边缘放大时的振铃/白边现象。",
			DescriptionEN: "Reduces ringing halos around high-contrast edges during upscaling.",
			Control:       "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "tone-mapping", Group: "video", Tier: "basic", LabelZH: "HDR 色调映射算法", LabelEN: "HDR Tone Mapping",
			Description:   "在 SDR 屏幕播放 HDR 原盘时的亮度压缩算法，bt.2446a / spline 观感最自然。",
			DescriptionEN: "Algorithm for mapping HDR video onto SDR monitors; spline and bt.2446a look most natural.",
			Aliases:       []string{"hdr", "映射", "发灰"}, Control: "select", Default: "auto", Recommended: "spline",
			Choices: choicesBi(
				"auto", "auto (自动)", "auto (Auto)",
				"spline", "spline (推荐)", "spline (Recommended)",
				"bt.2446a", "bt.2446a (ITU标准)", "bt.2446a (ITU standard)",
				"hable", "hable", "hable",
				"reinhard", "reinhard", "reinhard",
				"mobius", "mobius", "mobius",
				"clip", "clip", "clip",
			),
			LivePreview: true,
		},
		{
			Key: "hdr-compute-peak", Group: "video", Tier: "standard", LabelZH: "逐帧动态 HDR 峰值计算", LabelEN: "HDR Compute Peak",
			Description:   "实时计算每帧亮度峰值提升 HDR 转 SDR 层次感。",
			DescriptionEN: "Computes per-frame peak luminance dynamically for better HDR-to-SDR contrast.",
			Aliases:       []string{"hdr", "动态映射"}, Control: "select", Default: "auto",
			Choices: choicesBi(
				"auto", "auto", "auto",
				"yes", "yes (开启)", "yes (On)",
				"no", "no (关闭)", "no (Off)",
			),
			LivePreview: true,
		},
		{
			Key: "target-colorspace-hint", Group: "video", Tier: "standard", LabelZH: "HDR 直通信号输出", LabelEN: "Target Colorspace Hint",
			Description:   "搭配 vo=gpu-next 向 HDR 显示器直通 HDR 元数据（mpv 0.42+ 默认 auto；旧版为 yes/no，非 HDR 屏可设为 no）。",
			DescriptionEN: "Passes native HDR metadata to HDR displays with vo=gpu-next (auto on mpv 0.42+; yes/no on older builds; set no on SDR displays).",
			Aliases:       []string{"hdr直通", "passthrough"}, Control: "select", Default: "auto",
			Choices: choicesBi(
				"auto", "auto (自动)", "auto (Auto)",
				"no", "no (关闭)", "no (Off)",
				"yes", "yes (开启)", "yes (On)",
			),
			RestartRequired: true,
		},
		{
			Key: "icc-profile-auto", Group: "video", Tier: "standard", LabelZH: "自动加载系统 ICC 校色", LabelEN: "Auto ICC Profile",
			Description:   "广色域显示器开启可防止 SDR 画面过饱和。",
			DescriptionEN: "Loads your OS display ICC profile automatically to prevent oversaturated SDR colors on wide-gamut screens.",
			Aliases:       []string{"校色", "广色域", "p3", "srgb"}, Control: "bool", Default: "no", LivePreview: true,
		},
		{
			Key: "video-sync", Group: "video", Tier: "standard", LabelZH: "音画同步模式", LabelEN: "Video Sync",
			Description:   "默认 audio；配合补帧（interpolation）需设为 display-resample。",
			DescriptionEN: "Defaults to audio; set display-resample when enabling temporal interpolation.",
			Aliases:       []string{"同步", "撕裂", "丝滑"}, Control: "select", Default: "audio",
			Choices: choicesBi(
				"audio", "audio (默认)", "audio (Default)",
				"display-resample", "display-resample (配合补帧)", "display-resample (For interpolation)",
				"display-vdrop", "display-vdrop", "display-vdrop",
			),
			LivePreview: true,
		},
		{
			Key: "interpolation", Group: "video", Tier: "standard", LabelZH: "时间轴平滑补帧", LabelEN: "Temporal Interpolation",
			Description:   "减轻 24fps 电影在 60Hz/144Hz 屏幕上的平移抖动（需 video-sync=display-resample）。",
			DescriptionEN: "Reduces 24fps pan judder on 60Hz/144Hz monitors (requires video-sync=display-resample).",
			Aliases:       []string{"补帧", "丝滑", "judder"}, Control: "bool", Default: "no", LivePreview: true,
		},
		{
			Key: "tscale", Group: "video", Tier: "standard", LabelZH: "补帧时间滤镜", LabelEN: "Temporal Filter",
			Description:   "开启 interpolation 时生效，oversample 观感最接近原片。",
			DescriptionEN: "Temporal resampling filter used when interpolation is enabled; oversample stays closest to native motion.",
			Control:       "select", Default: "oversample",
			Choices: choicesBi(
				"oversample", "oversample (推荐)", "oversample (Recommended)",
				"linear", "linear", "linear",
				"mitchell", "mitchell", "mitchell",
				"sphinx", "sphinx", "sphinx",
			),
			LivePreview: true,
		},
		{
			Key: "brightness", Group: "video", Tier: "standard", LabelZH: "画面亮度微调", LabelEN: "Brightness",
			Description:   "实时亮度偏移（-100 到 100）。",
			DescriptionEN: "Live video brightness offset (-50 to +50).",
			Control:       "number", Default: "0", Min: fptr(-50), Max: fptr(50), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "contrast", Group: "video", Tier: "standard", LabelZH: "画面对比度微调", LabelEN: "Contrast",
			Description:   "实时对比度偏移（-100 到 100）。",
			DescriptionEN: "Live video contrast offset (-50 to +50).",
			Control:       "number", Default: "0", Min: fptr(-50), Max: fptr(50), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "saturation", Group: "video", Tier: "standard", LabelZH: "画面饱和度微调", LabelEN: "Saturation",
			Description:   "实时饱和度偏移（-100 到 100）。",
			DescriptionEN: "Live video color saturation offset (-50 to +50).",
			Control:       "number", Default: "0", Min: fptr(-50), Max: fptr(50), Step: fptr(1), LivePreview: true,
		},

		// ==================== 2. Hardware Decoding (硬件解码) ====================
		{
			Key: "hwdec", Group: "hwdec", Tier: "basic", LabelZH: "硬件解码模式", LabelEN: "Hardware Decoding",
			Description:   "推荐 auto-safe（零拷贝省电）或 auto-copy（兼容全部视频滤镜/截图）；老卡异常选 no 软解。",
			DescriptionEN: "auto-safe saves power via zero-copy decoding; use auto-copy if you rely on CPU video filters, or no for software decode.",
			Aliases:       []string{"硬解", "gpu解码", "dxva", "vaapi", "nvdec", "videotoolbox"}, Control: "select", Default: "no", Recommended: "auto-safe",
			Choices: choicesBi(
				"auto-safe", "auto-safe (安全自动推荐)", "auto-safe (Safe auto recommended)",
				"auto-copy", "auto-copy (滤镜兼容推荐)", "auto-copy (Filter compatible)",
				"auto", "auto", "auto",
				"no", "no (纯 CPU 软解)", "no (CPU software decode)",
				"d3d11va", "d3d11va", "d3d11va",
				"d3d11va-copy", "d3d11va-copy", "d3d11va-copy",
				"nvdec", "nvdec", "nvdec",
				"nvdec-copy", "nvdec-copy", "nvdec-copy",
				"vaapi", "vaapi", "vaapi",
				"vaapi-copy", "vaapi-copy", "vaapi-copy",
				"vulkan", "vulkan", "vulkan",
				"videotoolbox", "videotoolbox", "videotoolbox",
			),
			LivePreview: true,
		},
		{
			Key: "hwdec-codecs", Group: "hwdec", Tier: "standard", LabelZH: "启用硬解的编码白名单", LabelEN: "Hwdec Codecs",
			Description:   "默认仅常见编码；设为 all 对 AV1/VP9/HEVC 等全格式启用硬解。",
			DescriptionEN: "Codecs allowed to use hardware decoding; set all to include AV1, VP9, and HEVC.",
			Aliases:       []string{"av1", "hevc", "编码"}, Control: "select", Default: "", Recommended: "all",
			Choices: choicesBi(
				"all", "all (全编码启用)", "all (All supported codecs)",
				"h264,hevc,vp9,av1", "h264,hevc,vp9,av1", "h264,hevc,vp9,av1",
			),
			LivePreview: true,
		},
		{
			Key: "vd-lavc-threads", Group: "hwdec", Tier: "standard", LabelZH: "软解线程数", LabelEN: "Decoder Threads",
			Description:   "0 为自动匹配 CPU 核心数。",
			DescriptionEN: "CPU software decoding threads (0 auto-detects CPU cores).",
			Control:       "number", Default: "0", Min: fptr(0), Max: fptr(32), Step: fptr(1), RestartRequired: true,
		},

		// ==================== 3. Subtitles & Fonts (字幕与字体) ====================
		{
			Key: "sub-auto", Group: "sub", Tier: "basic", LabelZH: "自动加载外挂字幕", LabelEN: "Auto-load Subtitles",
			Description:   "fuzzy 自动加载同目录含相同前缀的外挂字幕；exact 仅加载完全同名。",
			DescriptionEN: "fuzzy loads nearby subtitles matching the filename prefix; exact requires an identical filename.",
			Aliases:       []string{"字幕", "外挂字幕"}, Control: "select", Default: "exact", Recommended: "fuzzy",
			Choices: choicesBi(
				"fuzzy", "fuzzy (模糊匹配推荐)", "fuzzy (Fuzzy match recommended)",
				"exact", "exact (仅同名)", "exact (Exact filename only)",
				"all", "all (同目录全部)", "all (All files in folder)",
				"no", "no (禁用)", "no (Disabled)",
			),
			RestartRequired: true,
		},
		{
			Key: "slang", Group: "sub", Tier: "basic", LabelZH: "首选字幕语言", LabelEN: "Preferred Subtitle Languages",
			Description:   "按逗号优先级自动选轨，如 chs,sc,zh-Hans,zh,chi,cht,tc,en。",
			DescriptionEN: "Comma-separated language preference order for auto-selecting subtitle tracks (e.g. en,eng,zh-Hans,chs).",
			Aliases:       []string{"中文", "简中", "语言"}, Control: "string", Default: "", Recommended: "chs,sc,zh-Hans,zh,chi,cht,tc,en", RestartRequired: true,
		},
		{
			Key: "alang", Group: "sub", Tier: "basic", LabelZH: "首选音轨语言", LabelEN: "Preferred Audio Languages",
			Description:   "如追番优先日语：jpn,ja,chi,zh,en。",
			DescriptionEN: "Comma-separated language preference order for audio tracks (e.g. jpn,ja,en,eng).",
			Aliases:       []string{"日语", "音轨", "语言"}, Control: "string", Default: "", Recommended: "jpn,ja,chi,zh,en", RestartRequired: true,
		},
		{
			Key: "sub-font", Group: "sub", Tier: "basic", LabelZH: "默认字幕字体", LabelEN: "Subtitle Font",
			Description:   "SRT/纯文本字幕使用的系统字体（Windows 推荐 Microsoft YaHei UI，macOS 推荐 PingFang SC）。",
			DescriptionEN: "System font used for plain-text SRT subtitles (e.g. sans-serif, Inter, Segoe UI, Microsoft YaHei UI).",
			Aliases:       []string{"字体", "中文字体", "乱码", "方块"}, Control: "string", Default: "sans-serif", LivePreview: true,
		},
		{
			Key: "sub-font-size", Group: "sub", Tier: "basic", LabelZH: "字幕字号", LabelEN: "Subtitle Font Size",
			Description:   "纯文本字幕基准字号（mpv 默认 38）。",
			DescriptionEN: "Base font size for plain-text subtitles (mpv default 38).",
			Aliases:       []string{"字号", "大小"}, Control: "number", Default: "38", Min: fptr(20), Max: fptr(96), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "sub-scale", Group: "sub", Tier: "standard", LabelZH: "字幕整体缩放倍率", LabelEN: "Subtitle Scale",
			Description:   "等比缩放全部字幕（1 为原始大小）。",
			DescriptionEN: "Uniform scale multiplier for subtitles (1 = original size).",
			Control:       "number", Default: "1", Min: fptr(0.5), Max: fptr(2.0), Step: fptr(0.05), LivePreview: true,
		},
		{
			Key: "sub-ass-override", Group: "sub", Tier: "basic", LabelZH: "ASS 特效字幕覆写策略", LabelEN: "ASS Style Override",
			Description:   "推荐 yes 或 no；设为 force/strip 会破坏动漫特效字幕与弹幕动画！",
			DescriptionEN: "Use yes or no; setting force or strip strips styled ASS animations, signs, and danmaku.",
			Aliases:       []string{"特效字幕", "弹幕", "ass"}, Control: "select", Default: "scale", Recommended: "yes",
			Choices: choicesBi(
				"no", "no (100% 保留原始特效)", "no (Preserve all original ASS styles)",
				"yes", "yes (默认平衡)", "yes (Balanced default)",
				"scale", "scale (仅允许缩放)", "scale (Allow scaling only)",
				"force", "force (强制覆写，不推荐)", "force (Force override, not recommended)",
				"strip", "strip (剥离特效，不推荐)", "strip (Strip styling, not recommended)",
			),
			LivePreview: true,
		},
		{
			Key: "sub-ass-vsfilter-aspect-compat", Group: "sub", Tier: "standard", LabelZH: "VSFilter 纵横比兼容", LabelEN: "VSFilter Aspect Compat",
			Description:   "兼容老字幕组 4:3/非标准纵横比 ASS 排版。",
			DescriptionEN: "Compatibility scaling for older fansub ASS scripts authored for 4:3 or non-square pixels.",
			Control:       "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "sub-use-margins", Group: "sub", Tier: "standard", LabelZH: "允许字幕渲染到黑边", LabelEN: "Subtitles in Black Bars",
			Description:   "宽屏电影时允许字幕落入上下黑边区域。",
			DescriptionEN: "Allows subtitles to render inside letterbox black bars on ultrawide movies.",
			Control:       "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "sub-fix-timing", Group: "sub", Tier: "standard", LabelZH: "修正微小字幕时间轴缝隙", LabelEN: "Fix Subtitle Timing",
			Description:   "减少连续对话字幕之间的短暂闪烁。",
			DescriptionEN: "Smooths tiny timing gaps between adjacent subtitle lines to reduce flicker.",
			Control:       "bool", Default: "no", LivePreview: true,
		},
		{
			Key: "sub-border-size", Group: "sub", Tier: "standard", LabelZH: "字幕描边粗细", LabelEN: "Subtitle Border Size",
			Description:   "纯文本字幕描边宽度（mpv 0.38+ 别名指向 sub-outline-size，默认 1.65）。",
			DescriptionEN: "Outline thickness around plain-text subtitles (alias for sub-outline-size on mpv 0.38+, default 1.65).",
			Control:       "number", Default: "1.65", Min: fptr(0), Max: fptr(8), Step: fptr(0.5), LivePreview: true,
		},
		{
			Key: "sub-pos", Group: "sub", Tier: "standard", LabelZH: "字幕垂直位置 (%)", LabelEN: "Subtitle Vertical Position",
			Description:   "100 为最底部，数值越小越靠上。",
			DescriptionEN: "Vertical position of subtitles (100 = bottom edge, smaller moves upward).",
			Control:       "number", Default: "100", Min: fptr(0), Max: fptr(100), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "blend-subtitles", Group: "sub", Tier: "standard", LabelZH: "字幕随视频色域混合", LabelEN: "Blend Subtitles",
			Description:   "让字幕参与视频色彩空间混合（可避免 HDR 下字幕刺眼）。",
			DescriptionEN: "Blends subtitles directly into the video color space (helps avoid overly bright subtitles in HDR).",
			Control:       "select", Default: "no",
			Choices: choicesBi(
				"no", "no (默认)", "no (Default)",
				"yes", "yes (跟随视频色彩)", "yes (Blend in video space)",
				"video", "video", "video",
			),
			LivePreview: true,
		},

		// ==================== 4. Audio (音频输出) ====================
		{
			Key: "volume", Group: "audio", Tier: "basic", LabelZH: "启动默认音量 (%)", LabelEN: "Startup Volume",
			Description:   "新打开 mpv 时的初始音量。",
			DescriptionEN: "Initial playback volume percentage when opening mpv.",
			Aliases:       []string{"音量", "声音"}, Control: "number", Default: "100", Min: fptr(0), Max: fptr(130), Step: fptr(5), LivePreview: true,
		},
		{
			Key: "volume-max", Group: "audio", Tier: "basic", LabelZH: "最大音量上限 (%)", LabelEN: "Max Volume",
			Description:   "允许软件放大到的最大音量（推荐 130~150，应对片源音量偏小）。",
			DescriptionEN: "Maximum software volume boost ceiling (130–150 helps with quiet releases).",
			Control:       "number", Default: "130", Min: fptr(100), Max: fptr(200), Step: fptr(10), LivePreview: true,
		},
		{
			Key: "audio-channels", Group: "audio", Tier: "standard", LabelZH: "声道布局", LabelEN: "Audio Channels",
			Description:   "耳机/双声道音箱播放 5.1/7.1 电影时选 stereo 或 auto-safe 防止人声过小。",
			DescriptionEN: "Use auto-safe or stereo on headphones/2.0 speakers so 5.1/7.1 dialogue stays clear.",
			Aliases:       []string{"声道", "5.1", "立体声"}, Control: "select", Default: "auto-safe",
			Choices: choicesBi(
				"auto-safe", "auto-safe (推荐)", "auto-safe (Recommended)",
				"auto", "auto", "auto",
				"stereo", "stereo (强制立体声)", "stereo (Force 2.0 stereo)",
			),
			RestartRequired: true,
		},
		{
			Key: "audio-pitch-correction", Group: "audio", Tier: "standard", LabelZH: "倍速不变调", LabelEN: "Pitch Correction",
			Description:   "加速/减速播放时保持原声调不变。",
			DescriptionEN: "Preserves natural voice pitch when changing playback speed.",
			Aliases:       []string{"倍速", "变调"}, Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "audio-file-auto", Group: "audio", Tier: "standard", LabelZH: "自动加载外挂音轨", LabelEN: "Auto-load External Audio",
			Description:   "加载同目录外挂音轨文件。",
			DescriptionEN: "Automatically loads external audio tracks from the same folder.",
			Control:       "select", Default: "no", Recommended: "fuzzy",
			Choices: choicesBi(
				"no", "no", "no",
				"exact", "exact", "exact",
				"fuzzy", "fuzzy (推荐)", "fuzzy (Recommended)",
			),
			RestartRequired: true,
		},
		{
			Key: "audio-normalize-downmix", Group: "audio", Tier: "standard", LabelZH: "多声道混音防削波", LabelEN: "Normalize Downmix",
			Description:   "多声道转立体声时避免爆音削波。",
			DescriptionEN: "Prevents audio clipping when downmixing surround tracks to stereo.",
			Control:       "bool", Default: "no", RestartRequired: true,
		},

		// ==================== 5. Cache & Network (缓存与网络) ====================
		{
			Key: "cache", Group: "cache", Tier: "basic", LabelZH: "流媒体/网络缓存", LabelEN: "Stream Cache",
			Description:   "播放 NAS/SMB/WebDAV/Emby 时推荐 yes 或 auto。",
			DescriptionEN: "Enable buffering for smooth NAS, SMB, WebDAV, or HTTP streaming.",
			Aliases:       []string{"缓存", "网络", "nas", "卡顿"}, Control: "select", Default: "auto", Recommended: "yes",
			Choices: choicesBi(
				"auto", "auto (自动)", "auto (Auto)",
				"yes", "yes (强制开启)", "yes (Always on)",
				"no", "no (禁用)", "no (Disabled)",
			),
			RestartRequired: true,
		},
		{
			Key: "demuxer-max-bytes", Group: "cache", Tier: "basic", LabelZH: "最大前向缓冲内存", LabelEN: "Demuxer Max Forward Bytes",
			Description:   "网络流预加载缓冲上限（推荐 256MiB~512MiB，拖拽进度条更顺滑）。",
			DescriptionEN: "Forward read-ahead RAM buffer limit (256MiB–512MiB makes network seeking snappy).",
			Aliases:       []string{"缓冲", "预加载", "内存"}, Control: "select", Default: "150MiB", Recommended: "256MiB",
			Choices: choicesBi(
				"64MiB", "64MiB (轻薄本省内存)", "64MiB (Low RAM)",
				"150MiB", "150MiB (默认)", "150MiB (Default)",
				"256MiB", "256MiB (推荐)", "256MiB (Recommended)",
				"512MiB", "512MiB (4K 原盘 NAS)", "512MiB (4K Remux / NAS)",
				"1GiB", "1GiB (超大内存)", "1GiB (High RAM)",
			),
			LivePreview: true,
		},
		{
			Key: "demuxer-max-back-bytes", Group: "cache", Tier: "standard", LabelZH: "最大后向回退缓存", LabelEN: "Demuxer Max Back Bytes",
			Description:   "保留已播放片段方便瞬时倒退重看。",
			DescriptionEN: "Keeps recently played segments in RAM for instant backward seeks.",
			Control:       "select", Default: "50MiB", Recommended: "128MiB",
			Choices: choicesBi(
				"32MiB", "32MiB", "32MiB",
				"50MiB", "50MiB (默认)", "50MiB (Default)",
				"128MiB", "128MiB (推荐)", "128MiB (Recommended)",
				"256MiB", "256MiB", "256MiB",
			),
			LivePreview: true,
		},
		{
			Key: "cache-secs", Group: "cache", Tier: "standard", LabelZH: "预缓冲时长上限 (秒)", LabelEN: "Cache Seconds",
			Description:   "网络播放提前缓冲的秒数上限（mpv 默认 3600000 即不限时，受最大缓冲内存限制；设为 60~600 可限制预读时长）。",
			DescriptionEN: "Maximum seconds to buffer ahead on network streams (mpv default 3600000 is effectively unlimited and capped by demuxer-max-bytes).",
			Control:       "select", Default: "3600000", Recommended: "120",
			Choices: choicesBi(
				"60", "60s (1 分钟)", "60s (1 min)",
				"120", "120s (2 分钟)", "120s (2 min)",
				"300", "300s (5 分钟)", "300s (5 min)",
				"600", "600s (10 分钟)", "600s (10 min)",
				"3600", "3600s (1 小时)", "3600s (1 hour)",
				"3600000", "3600000s (mpv 默认/不限时)", "3600000s (mpv default / unlimited)",
			),
			LivePreview: true,
		},
		{
			Key: "network-timeout", Group: "cache", Tier: "standard", LabelZH: "网络请求超时 (秒)", LabelEN: "Network Timeout",
			Description:   "流媒体断连超时阈值（默认 60 秒）。",
			DescriptionEN: "Network disconnect timeout threshold in seconds (default 60).",
			Control:       "number", Default: "60", Min: fptr(5), Max: fptr(300), Step: fptr(5), RestartRequired: true,
		},
		{
			Key: "demuxer-readahead-secs", Group: "cache", Tier: "standard", LabelZH: "解复用预读秒数", LabelEN: "Demuxer Readahead Secs",
			Description:   "本地/网络预读缓冲时长（mpv 默认 1 秒，流媒体推荐 20 秒）。",
			DescriptionEN: "Minimum seconds the demuxer tries to read ahead (mpv default 1s; 20s recommended for streaming).",
			Control:       "number", Default: "1", Recommended: "20", Min: fptr(1), Max: fptr(120), Step: fptr(5), LivePreview: true,
		},

		// ==================== 6. Interface & Behavior (界面与行为) ====================
		{
			Key: "osc", Group: "ui", Tier: "basic", LabelZH: "内置底栏界面（OSC）", LabelEN: "Built-in OSC",
			Description:   "若已安装 uosc / ModernZ 等第三方界面插件，必须设为 no 避免双底栏重叠。",
			DescriptionEN: "Built-in on-screen controller; set to no when using custom UI scripts like uosc or ModernZ.",
			Aliases:       []string{"界面", "底栏", "uosc", "modernz"}, Control: "bool", Default: "yes", RestartRequired: true,
		},
		{
			Key: "osd-bar", Group: "ui", Tier: "basic", LabelZH: "内置进度/音量 OSD 条", LabelEN: "OSD Bar",
			Description:   "使用 uosc 时建议设为 no 以免重复弹出原生大白条。",
			DescriptionEN: "Built-in seek/volume bar overlay; disable when using uosc to avoid duplicate overlays.",
			Control:       "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "border", Group: "ui", Tier: "standard", LabelZH: "系统窗口标题栏边框", LabelEN: "Window Border",
			Description:   "配合 uosc 设为 no 可实现无边框现代播放器外观。",
			DescriptionEN: "OS window title bar and frame; disable with uosc for a sleek borderless player.",
			Aliases:       []string{"无边框", "标题栏"}, Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "keep-open", Group: "ui", Tier: "basic", LabelZH: "播完不自动关闭窗口", LabelEN: "Keep Open After EOF",
			Description:   "推荐 yes：放完最后一秒停在末帧而不是直接闪退关闭窗口。",
			DescriptionEN: "Recommended yes: pause on the last frame at end-of-file instead of immediately closing mpv.",
			Aliases:       []string{"播完不关", "退出"}, Control: "select", Default: "no", Recommended: "yes",
			Choices: choicesBi(
				"no", "no (播完退出)", "no (Close at EOF)",
				"yes", "yes (停在末帧推荐)", "yes (Pause at end, recommended)",
				"always", "always (每集都停)", "always (Pause after every file)",
			),
			LivePreview: true,
		},
		{
			Key: "save-position-on-quit", Group: "ui", Tier: "basic", LabelZH: "退出时记住播放进度", LabelEN: "Save Position on Quit",
			Description:   "下次打开同一视频自动续播。",
			DescriptionEN: "Automatically resumes where you left off next time you open the same video.",
			Aliases:       []string{"续播", "记忆进度", "断点"}, Control: "bool", Default: "no", Recommended: "yes", LivePreview: true,
		},
		{
			Key: "autofit-larger", Group: "ui", Tier: "standard", LabelZH: "窗口最大初始尺寸", LabelEN: "Autofit Larger",
			Description:   "防止 4K 视频打开时撑爆 1080p 屏幕（推荐 85%x85%）。",
			DescriptionEN: "Caps initial window size so 4K videos fit comfortably on smaller screens (e.g. 85%x85%).",
			Aliases:       []string{"窗口大小", "适应屏幕"}, Control: "string", Default: "", Recommended: "85%x85%", RestartRequired: true,
		},
		{
			Key: "autofit-smaller", Group: "ui", Tier: "standard", LabelZH: "窗口最小初始尺寸", LabelEN: "Autofit Smaller",
			Description:   "防止低清老番窗口过小（如 40%x40%）。",
			DescriptionEN: "Sets a minimum initial window size for low-resolution videos (e.g. 40%x40%).",
			Control:       "string", Default: "", Recommended: "40%x40%", RestartRequired: true,
		},
		{
			Key: "hr-seek", Group: "ui", Tier: "standard", LabelZH: "精确帧级跳转（HR Seek）", LabelEN: "Exact Seeking",
			Description:   "设为 yes 后快进/快退可精准落到目标秒而非仅跳关键帧（mpv 默认 default）。",
			DescriptionEN: "Seeks accurately to the exact target timestamp instead of snapping only to keyframes (mpv default: default).",
			Aliases:       []string{"快进", "精准跳转"}, Control: "select", Default: "default", Recommended: "yes",
			Choices: choicesBi(
				"default", "default (mpv 默认)", "default (mpv default)",
				"no", "no (仅关键帧)", "no (Keyframes only)",
				"absolute", "absolute", "absolute",
				"yes", "yes (精确跳转推荐)", "yes (Exact seek recommended)",
				"always", "always (始终精确)", "always (Always exact)",
			),
			LivePreview: true,
		},
		{
			Key: "screenshot-format", Group: "ui", Tier: "standard", LabelZH: "截图格式", LabelEN: "Screenshot Format",
			Description:   "推荐 png（无损）或 webp/avif（体积小）。",
			DescriptionEN: "Image format for mpv screenshots; png is lossless and webp is compact.",
			Aliases:       []string{"截图"}, Control: "select", Default: "jpg", Recommended: "png",
			Choices: choicesBi(
				"png", "png (无损)", "png (Lossless)",
				"jpg", "jpg (默认)", "jpg (Default)",
				"webp", "webp (推荐均衡)", "webp (Compact balanced)",
				"jxl", "jxl", "jxl",
			),
			LivePreview: true,
		},
		{
			Key: "screenshot-high-bit-depth", Group: "ui", Tier: "standard", LabelZH: "高色深截图", LabelEN: "High Bit-Depth Screenshot",
			Description:   "保留 10-bit 色彩减少截图色带。",
			DescriptionEN: "Preserves 10-bit color precision in screenshots to avoid banding.",
			Control:       "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "osd-font", Group: "ui", Tier: "standard", LabelZH: "OSD 提示字体", LabelEN: "OSD Font",
			Description:   "左上角时间/提示使用的字体。",
			DescriptionEN: "Font used for mpv's on-screen status messages and timestamps.",
			Control:       "string", Default: "sans-serif", LivePreview: true,
		},
		{
			Key: "osd-font-size", Group: "ui", Tier: "standard", LabelZH: "OSD 提示字号", LabelEN: "OSD Font Size",
			Description:   "左上角时间/提示字号（mpv 默认 30）。",
			DescriptionEN: "Font size for OSD status messages (mpv default 30).",
			Control:       "number", Default: "30", Min: fptr(16), Max: fptr(72), Step: fptr(2), LivePreview: true,
		},
		{
			Key: "cursor-autohide", Group: "ui", Tier: "standard", LabelZH: "鼠标自动隐藏延迟 (ms)", LabelEN: "Cursor Autohide (ms)",
			Description:   "鼠标静止多少毫秒后自动隐藏（默认 1000）。",
			DescriptionEN: "Milliseconds of pointer inactivity before hiding the cursor over video (default 1000).",
			Control:       "number", Default: "1000", Min: fptr(0), Max: fptr(5000), Step: fptr(100), LivePreview: true,
		},
		{
			Key: "force-window", Group: "ui", Tier: "standard", LabelZH: "立即弹出播放窗口", LabelEN: "Force Window",
			Description:   "网络缓冲期间立即显示窗口而非等待首帧解码。",
			DescriptionEN: "Opens the mpv window immediately while buffering network streams instead of waiting for the first frame.",
			Control:       "select", Default: "no", Recommended: "immediate",
			Choices: choicesBi(
				"no", "no", "no",
				"yes", "yes", "yes",
				"immediate", "immediate (立即弹窗推荐)", "immediate (Open immediately, recommended)",
			),
			RestartRequired: true,
		},
	}
}

// BuildEnrichedCatalog merges curated options with live mpvenv capabilities and 4-state provenance
// ("default" -> "user" before anchor -> "plugin" -> "managed" -> "user" after anchor).
func BuildEnrichedCatalog(caps *mpvenv.Capabilities, userEntries []ParsedEntry, managed ManagedState) []EnrichedOption {
	voSet := make(map[string]bool)
	hwSet := make(map[string]bool)
	if caps != nil {
		for _, v := range caps.VOs {
			voSet[v] = true
		}
		for _, h := range caps.Hwdecs {
			hwSet[h] = true
		}
	}

	userBefore := make(map[string]ParsedEntry)
	userAfter := make(map[string]ParsedEntry)
	for _, e := range userEntries {
		if e.Profile != "" || e.InsideAnchor {
			continue
		}
		if e.AfterAnchor {
			userAfter[e.Key] = e
		} else {
			userBefore[e.Key] = e
		}
	}

	type pluginPatchVal struct {
		pluginID string
		value    string
	}
	pluginOpts := make(map[string]pluginPatchVal)
	if len(managed.PluginPatches) > 0 {
		patches := append([]PluginPatch(nil), managed.PluginPatches...)
		sort.Slice(patches, func(i, j int) bool { return patches[i].PluginID < patches[j].PluginID })
		for _, p := range patches {
			for k, v := range p.Options {
				if strings.TrimSpace(v) != "" {
					pluginOpts[k] = pluginPatchVal{pluginID: p.PluginID, value: v}
				}
			}
		}
	}

	base := CuratedCatalog()
	out := make([]EnrichedOption, 0, len(base))
	for _, item := range base {
		en := EnrichedOption{
			CatalogOption:  item,
			SupportedByMpv: true,
			Source:         "default",
			EffectiveValue: item.Default,
		}
		var resolvedSpec *mpvenv.OptionSpec
		if caps != nil && len(caps.Options) > 0 {
			if spec, ok := caps.Options[item.Key]; ok {
				cur := spec
				for depth := 0; depth < 4 && cur.AliasFor != ""; depth++ {
					next, exists := caps.Options[cur.AliasFor]
					if !exists {
						break
					}
					cur = next
				}
				resolvedSpec = &cur
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cur.Type)), "removed") {
					en.SupportedByMpv = false
				} else {
					en.SupportedByMpv = true
					if normDef := normalizeMpvDefault(cur.Default); normDef != "" {
						en.MpvDefault = normDef
						en.EffectiveValue = normDef
					}
				}
			} else {
				en.SupportedByMpv = false
			}
		}

		// Filter / annotate dynamic VO, hwdec, and spec-constrained Choices against local mpv capabilities
		if len(item.Choices) > 0 {
			var allowedChoices map[string]bool
			if resolvedSpec != nil && (item.Key == "target-colorspace-hint" || item.Key == "hr-seek") {
				if len(resolvedSpec.Choices) > 0 {
					allowedChoices = make(map[string]bool, len(resolvedSpec.Choices))
					for _, c := range resolvedSpec.Choices {
						if t := strings.TrimSpace(c); t != "" {
							allowedChoices[t] = true
						}
					}
				} else if item.Key == "target-colorspace-hint" && strings.EqualFold(strings.TrimSpace(resolvedSpec.Type), "flag") {
					allowedChoices = map[string]bool{"yes": true, "no": true}
				}
			}
			en.Choices = make([]ChoiceOption, 0, len(item.Choices))
			for _, ch := range item.Choices {
				if len(allowedChoices) > 0 && !allowedChoices[ch.Value] {
					continue
				}
				cp := ch
				if item.Key == "vo" && len(voSet) > 0 && !voSet[ch.Value] {
					cp.Supported = false
					cp.UnsupportedCode = "vo_unsupported"
					cp.Unsupported = "当前 mpv 未编译该视频输出驱动"
					cp.UnsupportedEN = "Not compiled into this mpv build"
				}
				if item.Key == "hwdec" && len(hwSet) > 0 && !hwSet[ch.Value] && ch.Value != "auto" && ch.Value != "no" {
					cp.Supported = false
					cp.UnsupportedCode = "hwdec_unsupported"
					cp.Unsupported = "当前系统/mpv 不支持该硬解后端"
					cp.UnsupportedEN = "Unsupported on this OS/mpv build"
				}
				en.Choices = append(en.Choices, cp)
			}
		}

		// Evaluate in true mpv top-to-bottom precedence:
		//   1. mpv upstream default
		//   2. user entries before the last managed include anchor
		//   3. enabled plugin patches (~~/.mpvhub/managed.mpv.conf)
		//   4. managed GlobalOptions (~~/.mpvhub/managed.mpv.conf)
		//   5. user entries manually placed AFTER the last managed include anchor (they override managed!)
		if ue, ok := userBefore[item.Key]; ok {
			loc := fmt.Sprintf("mpv.conf:L%d", ue.Line)
			en.UserValue = ue.Value
			en.UserLocation = loc
			en.Source = "user"
			en.SourceLocation = loc
			en.EffectiveValue = ue.Value
		}
		if po, ok := pluginOpts[item.Key]; ok {
			en.PluginSource = po.pluginID
			en.PluginValue = po.value
			en.Source = "plugin"
			en.SourceLocation = ManagedRelPath
			en.EffectiveValue = po.value
		}
		if mv, ok := managed.GlobalOptions[item.Key]; ok && strings.TrimSpace(mv) != "" {
			en.ManagedValue = mv
			en.Source = "managed"
			en.SourceLocation = ManagedRelPath
			en.EffectiveValue = mv
		}
		if ue, ok := userAfter[item.Key]; ok {
			loc := fmt.Sprintf("mpv.conf:L%d", ue.Line)
			en.UserValue = ue.Value
			en.UserLocation = loc
			en.Source = "user"
			en.SourceLocation = loc
			en.EffectiveValue = ue.Value
			en.UserAfterAnchor = true
		}
		out = append(out, en)
	}
	return out
}
