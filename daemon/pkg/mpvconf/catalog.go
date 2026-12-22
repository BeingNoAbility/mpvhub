package mpvconf

import (
	"fmt"
	"strings"

	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvenv"
)

// ChoiceOption represents one UI choice item enriched with local mpv capability availability.
type ChoiceOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Supported   bool   `json:"supported"`
	Unsupported string `json:"unsupportedReason,omitempty"`
}

// CatalogOption describes one curated high-frequency mpv.conf option (Top 65+ bilingual catalog).
type CatalogOption struct {
	Key             string         `json:"key"`
	Group           string         `json:"group"`           // video | hwdec | sub | audio | cache | ui
	Tier            string         `json:"tier"`            // basic (Top 20) | standard (Top 65+)
	LabelZH         string         `json:"labelZh"`
	LabelEN         string         `json:"labelEn"`
	Description     string         `json:"description"`
	Aliases         []string       `json:"aliases,omitempty"`
	Control         string         `json:"control"`         // select | bool | number | string
	Default         string         `json:"default"`
	Min             *float64       `json:"min,omitempty"`
	Max             *float64       `json:"max,omitempty"`
	Step            *float64       `json:"step,omitempty"`
	Choices         []ChoiceOption `json:"choices,omitempty"`
	LivePreview     bool           `json:"livePreview"`
	RestartRequired bool           `json:"restartRequired"`
}

// EnrichedOption merges a CatalogOption with live mpv capabilities and 3-state config provenance.
type EnrichedOption struct {
	CatalogOption
	SupportedByMpv bool   `json:"supportedByMpv"`
	MpvDefault     string `json:"mpvDefault,omitempty"`
	// 3-state provenance: "default" | "user" | "managed"
	Source         string `json:"source"`
	SourceLocation string `json:"sourceLocation,omitempty"` // e.g. "mpv.conf:L14"
	EffectiveValue string `json:"effectiveValue"`
	UserValue      string `json:"userValue,omitempty"`
	ManagedValue   string `json:"managedValue,omitempty"`
}

func fptr(v float64) *float64 { return &v }

func choices(pairs ...string) []ChoiceOption {
	out := make([]ChoiceOption, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, ChoiceOption{Value: pairs[i], Label: pairs[i+1], Supported: true})
	}
	return out
}

// CuratedCatalog returns the bilingual Top 65+ mpv.conf knowledge base.
func CuratedCatalog() []CatalogOption {
	return []CatalogOption{
		// ==================== 1. Video & Rendering (画质与渲染) ====================
		{
			Key: "vo", Group: "video", Tier: "basic", LabelZH: "视频输出驱动", LabelEN: "Video Output",
			Description: "推荐现代显卡使用 gpu-next（基于 libplacebo，HDR/色调映射更强），老旧设备回退 gpu。",
			Aliases: []string{"渲染器", "libplacebo", "gpu-next", "renderer"}, Control: "select", Default: "gpu-next",
			Choices: choices("gpu-next", "gpu-next (推荐 / libplacebo)", "gpu", "gpu (经典稳定)", "libmpv", "libmpv", "wlshm", "wlshm", "x11", "x11"),
			RestartRequired: true,
		},
		{
			Key: "gpu-api", Group: "video", Tier: "basic", LabelZH: "图形 API", LabelEN: "GPU API",
			Description: "Windows 推荐 d3d11 或 vulkan；Linux 推荐 vulkan/opengl；macOS 推荐 vulkan/opengl。",
			Aliases: []string{"vulkan", "d3d11", "opengl", "dx11"}, Control: "select", Default: "auto",
			Choices: choices("auto", "auto (自动选择)", "vulkan", "vulkan", "d3d11", "d3d11 (Windows)", "opengl", "opengl"),
			RestartRequired: true,
		},
		{
			Key: "profile", Group: "video", Tier: "basic", LabelZH: "内置画质预设", LabelEN: "Built-in Profile",
			Description: "mpv >= 0.37 推荐 high-quality（已替代旧版 gpu-hq）；核显省电选 fast。",
			Aliases: []string{"画质", "high-quality", "gpu-hq", "fast"}, Control: "select", Default: "high-quality",
			Choices: choices("high-quality", "high-quality (高画质推荐)", "fast", "fast (低功耗省电)", "default", "default (原版默认)"),
			RestartRequired: true,
		},
		{
			Key: "scale", Group: "video", Tier: "basic", LabelZH: "亮度放大算法", LabelEN: "Luma Upscaler",
			Description: "视频放大时的主插值滤镜，spline36 兼顾锐度与性能，ewa_lanczossharp 更锐利。",
			Aliases: []string{"放大", "升频", "upscale", "lanczos"}, Control: "select", Default: "spline36",
			Choices: choices("bilinear", "bilinear (最省电)", "spline36", "spline36 (均衡推荐)", "lanczos", "lanczos", "ewa_lanczos", "ewa_lanczos", "ewa_lanczossharp", "ewa_lanczossharp (高锐度)", "hermite", "hermite"),
			LivePreview: true,
		},
		{
			Key: "cscale", Group: "video", Tier: "standard", LabelZH: "色度放大算法", LabelEN: "Chroma Upscaler",
			Description: "用于 4:2:0 视频的色度升频，推荐 spline36 或 mitchell。",
			Aliases: []string{"色度", "chroma"}, Control: "select", Default: "spline36",
			Choices: choices("bilinear", "bilinear", "mitchell", "mitchell", "spline36", "spline36 (推荐)", "ewa_lanczos", "ewa_lanczos"),
			LivePreview: true,
		},
		{
			Key: "dscale", Group: "video", Tier: "standard", LabelZH: "缩小算法", LabelEN: "Downscaler",
			Description: "高分辨率视频缩放到小屏时的抗锯齿滤镜，mitchell / hermite 观感自然。",
			Aliases: []string{"缩小", "downscale"}, Control: "select", Default: "mitchell",
			Choices: choices("bilinear", "bilinear", "hermite", "hermite", "mitchell", "mitchell (推荐)", "catmull_rom", "catmull_rom"),
			LivePreview: true,
		},
		{
			Key: "deband", Group: "video", Tier: "basic", LabelZH: "去色带（Deband）", LabelEN: "Debanding",
			Description: "显著消除动漫暗场/渐变天空的 8-bit 色彩断层，强烈推荐番剧开启。",
			Aliases: []string{"色带", "动漫", "banding"}, Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "deband-iterations", Group: "video", Tier: "standard", LabelZH: "去色带迭代次数", LabelEN: "Deband Iterations",
			Description: "迭代越多越平滑但越耗 GPU，1~2 为日常甜点。",
			Aliases: []string{"色带强度"}, Control: "number", Default: "1", Min: fptr(1), Max: fptr(4), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "deband-threshold", Group: "video", Tier: "standard", LabelZH: "去色带阈值", LabelEN: "Deband Threshold",
			Description: "越大去色带越激进（过高可能抹掉暗部细节），推荐 32~48。",
			Control: "number", Default: "35", Min: fptr(8), Max: fptr(128), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "deband-range", Group: "video", Tier: "standard", LabelZH: "去色带采样半径", LabelEN: "Deband Range",
			Description: "搜索色带的像素半径，默认 16。",
			Control: "number", Default: "16", Min: fptr(4), Max: fptr(32), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "deband-grain", Group: "video", Tier: "standard", LabelZH: "去色带微噪点", LabelEN: "Deband Grain",
			Description: "加入轻微动态胶片颗粒掩盖残留色带（0 关闭，推荐 16~24）。",
			Control: "number", Default: "16", Min: fptr(0), Max: fptr(64), Step: fptr(2), LivePreview: true,
		},
		{
			Key: "dither-depth", Group: "video", Tier: "standard", LabelZH: "色彩抖动位深", LabelEN: "Dither Depth",
			Description: "auto 自动匹配显示器位深，8/10 强制输出位深。",
			Aliases: []string{"抖动", "位深", "10bit"}, Control: "select", Default: "auto",
			Choices: choices("auto", "auto (自动)", "no", "no (关闭)", "8", "8-bit", "10", "10-bit"), LivePreview: true,
		},
		{
			Key: "correct-downscaling", Group: "video", Tier: "standard", LabelZH: "精确缩小采样", LabelEN: "Correct Downscaling",
			Description: "缩小时减少摩尔纹与锯齿。",
			Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "linear-downscaling", Group: "video", Tier: "standard", LabelZH: "线性光缩小", LabelEN: "Linear Downscaling",
			Description: "在线性光空间执行缩小计算，色彩更准确。",
			Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "sigmoid-upscaling", Group: "video", Tier: "standard", LabelZH: "Sigmoid 抗振铃放大", LabelEN: "Sigmoid Upscaling",
			Description: "减轻高对比边缘放大时的振铃/白边现象。",
			Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "tone-mapping", Group: "video", Tier: "basic", LabelZH: "HDR 色调映射算法", LabelEN: "HDR Tone Mapping",
			Description: "在 SDR 屏幕播放 HDR 原盘时的亮度压缩算法，bt.2446a / spline 观感最自然。",
			Aliases: []string{"hdr", "映射", "发灰"}, Control: "select", Default: "auto",
			Choices: choices("auto", "auto (自动)", "spline", "spline (推荐)", "bt.2446a", "bt.2446a (ITU标准)", "hable", "hable", "reinhard", "reinhard", "mobius", "mobius", "clip", "clip"),
			LivePreview: true,
		},
		{
			Key: "hdr-compute-peak", Group: "video", Tier: "standard", LabelZH: "逐帧动态 HDR 峰值计算", LabelEN: "HDR Compute Peak",
			Description: "实时计算每帧亮度峰值提升 HDR 转 SDR 层次感。",
			Aliases: []string{"hdr", "动态映射"}, Control: "select", Default: "auto",
			Choices: choices("auto", "auto", "yes", "yes (开启)", "no", "no (关闭)"), LivePreview: true,
		},
		{
			Key: "target-colorspace-hint", Group: "video", Tier: "standard", LabelZH: "HDR 直通信号输出", LabelEN: "Target Colorspace Hint",
			Description: "搭配 vo=gpu-next 向 HDR 显示器直通 HDR 元数据（非 HDR 屏保持 no）。",
			Aliases: []string{"hdr直通", "passthrough"}, Control: "bool", Default: "no", RestartRequired: true,
		},
		{
			Key: "icc-profile-auto", Group: "video", Tier: "standard", LabelZH: "自动加载系统 ICC 校色", LabelEN: "Auto ICC Profile",
			Description: "广色域显示器开启可防止 SDR 画面过饱和。",
			Aliases: []string{"校色", "广色域", "p3", "srgb"}, Control: "bool", Default: "no", LivePreview: true,
		},
		{
			Key: "video-sync", Group: "video", Tier: "standard", LabelZH: "音画同步模式", LabelEN: "Video Sync",
			Description: "默认 audio；配合补帧（interpolation）需设为 display-resample。",
			Aliases: []string{"同步", "撕裂", "丝滑"}, Control: "select", Default: "audio",
			Choices: choices("audio", "audio (默认)", "display-resample", "display-resample (配合补帧)", "display-vdrop", "display-vdrop"),
			LivePreview: true,
		},
		{
			Key: "interpolation", Group: "video", Tier: "standard", LabelZH: "时间轴平滑补帧", LabelEN: "Temporal Interpolation",
			Description: "减轻 24fps 电影在 60Hz/144Hz 屏幕上的平移抖动（需 video-sync=display-resample）。",
			Aliases: []string{"补帧", "丝滑", "judder"}, Control: "bool", Default: "no", LivePreview: true,
		},
		{
			Key: "tscale", Group: "video", Tier: "standard", LabelZH: "补帧时间滤镜", LabelEN: "Temporal Filter",
			Description: "开启 interpolation 时生效，oversample 观感最接近原片。",
			Control: "select", Default: "oversample",
			Choices: choices("oversample", "oversample (推荐)", "linear", "linear", "mitchell", "mitchell", "sphinx", "sphinx"), LivePreview: true,
		},
		{
			Key: "brightness", Group: "video", Tier: "standard", LabelZH: "画面亮度微调", LabelEN: "Brightness",
			Description: "实时亮度偏移（-100 到 100）。",
			Control: "number", Default: "0", Min: fptr(-50), Max: fptr(50), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "contrast", Group: "video", Tier: "standard", LabelZH: "画面对比度微调", LabelEN: "Contrast",
			Description: "实时对比度偏移（-100 到 100）。",
			Control: "number", Default: "0", Min: fptr(-50), Max: fptr(50), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "saturation", Group: "video", Tier: "standard", LabelZH: "画面饱和度微调", LabelEN: "Saturation",
			Description: "实时饱和度偏移（-100 到 100）。",
			Control: "number", Default: "0", Min: fptr(-50), Max: fptr(50), Step: fptr(1), LivePreview: true,
		},

		// ==================== 2. Hardware Decoding (硬件解码) ====================
		{
			Key: "hwdec", Group: "hwdec", Tier: "basic", LabelZH: "硬件解码模式", LabelEN: "Hardware Decoding",
			Description: "推荐 auto-safe（零拷贝省电）或 auto-copy（兼容全部视频滤镜/截图）；老卡异常选 no 软解。",
			Aliases: []string{"硬解", "gpu解码", "dxva", "vaapi", "nvdec", "videotoolbox"}, Control: "select", Default: "auto-safe",
			Choices: choices("auto-safe", "auto-safe (安全自动推荐)", "auto-copy", "auto-copy (滤镜兼容推荐)", "auto", "auto", "no", "no (纯 CPU 软解)", "d3d11va", "d3d11va", "d3d11va-copy", "d3d11va-copy", "nvdec", "nvdec", "nvdec-copy", "nvdec-copy", "vaapi", "vaapi", "vaapi-copy", "vaapi-copy", "vulkan", "vulkan", "videotoolbox", "videotoolbox"),
			LivePreview: true,
		},
		{
			Key: "hwdec-codecs", Group: "hwdec", Tier: "standard", LabelZH: "启用硬解的编码白名单", LabelEN: "Hwdec Codecs",
			Description: "默认仅常见编码；设为 all 对 AV1/VP9/HEVC 等全格式启用硬解。",
			Aliases: []string{"av1", "hevc", "编码"}, Control: "select", Default: "all",
			Choices: choices("all", "all (全编码启用)", "h264,hevc,vp9,av1", "h264,hevc,vp9,av1"), LivePreview: true,
		},
		{
			Key: "vd-lavc-threads", Group: "hwdec", Tier: "standard", LabelZH: "软解线程数", LabelEN: "Decoder Threads",
			Description: "0 为自动匹配 CPU 核心数。",
			Control: "number", Default: "0", Min: fptr(0), Max: fptr(32), Step: fptr(1), RestartRequired: true,
		},

		// ==================== 3. Subtitles & Fonts (字幕与字体) ====================
		{
			Key: "sub-auto", Group: "sub", Tier: "basic", LabelZH: "自动加载外挂字幕", LabelEN: "Auto-load Subtitles",
			Description: "fuzzy 自动加载同目录含相同前缀的外挂字幕；exact 仅加载完全同名。",
			Aliases: []string{"字幕", "外挂字幕"}, Control: "select", Default: "fuzzy",
			Choices: choices("fuzzy", "fuzzy (模糊匹配推荐)", "exact", "exact (仅同名)", "all", "all (同目录全部)", "no", "no (禁用)"),
			RestartRequired: true,
		},
		{
			Key: "slang", Group: "sub", Tier: "basic", LabelZH: "首选字幕语言", LabelEN: "Preferred Subtitle Languages",
			Description: "按逗号优先级自动选轨，如 chs,sc,zh-Hans,zh,chi,cht,tc,en。",
			Aliases: []string{"中文", "简中", "语言"}, Control: "string", Default: "chs,sc,zh-Hans,zh,chi,cht,tc,en", RestartRequired: true,
		},
		{
			Key: "alang", Group: "sub", Tier: "basic", LabelZH: "首选音轨语言", LabelEN: "Preferred Audio Languages",
			Description: "如追番优先日语：jpn,ja,chi,zh,en。",
			Aliases: []string{"日语", "音轨", "语言"}, Control: "string", Default: "jpn,ja,chi,zh,en", RestartRequired: true,
		},
		{
			Key: "sub-font", Group: "sub", Tier: "basic", LabelZH: "默认字幕字体", LabelEN: "Subtitle Font",
			Description: "SRT/纯文本字幕使用的系统字体（Windows 推荐 Microsoft YaHei UI，macOS 推荐 PingFang SC）。",
			Aliases: []string{"字体", "中文字体", "乱码", "方块"}, Control: "string", Default: "sans-serif", LivePreview: true,
		},
		{
			Key: "sub-font-size", Group: "sub", Tier: "basic", LabelZH: "字幕字号", LabelEN: "Subtitle Font Size",
			Description: "纯文本字幕基准字号（默认 55）。",
			Aliases: []string{"字号", "大小"}, Control: "number", Default: "55", Min: fptr(20), Max: fptr(96), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "sub-scale", Group: "sub", Tier: "standard", LabelZH: "字幕整体缩放倍率", LabelEN: "Subtitle Scale",
			Description: "等比缩放全部字幕（1.0 为原始大小）。",
			Control: "number", Default: "1.0", Min: fptr(0.5), Max: fptr(2.0), Step: fptr(0.05), LivePreview: true,
		},
		{
			Key: "sub-ass-override", Group: "sub", Tier: "basic", LabelZH: "ASS 特效字幕覆写策略", LabelEN: "ASS Style Override",
			Description: "推荐 yes 或 no；设为 force/strip 会破坏动漫特效字幕与弹幕动画！",
			Aliases: []string{"特效字幕", "弹幕", "ass"}, Control: "select", Default: "yes",
			Choices: choices("no", "no (100% 保留原始特效)", "yes", "yes (默认平衡)", "scale", "scale (仅允许缩放)", "force", "force (强制覆写，不推荐)", "strip", "strip (剥离特效，不推荐)"),
			LivePreview: true,
		},
		{
			Key: "sub-ass-vsfilter-aspect-compat", Group: "sub", Tier: "standard", LabelZH: "VSFilter 纵横比兼容", LabelEN: "VSFilter Aspect Compat",
			Description: "兼容老字幕组 4:3/非标准纵横比 ASS 排版。",
			Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "sub-use-margins", Group: "sub", Tier: "standard", LabelZH: "允许字幕渲染到黑边", LabelEN: "Subtitles in Black Bars",
			Description: "宽屏电影时允许字幕落入上下黑边区域。",
			Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "sub-fix-timing", Group: "sub", Tier: "standard", LabelZH: "修正微小字幕时间轴缝隙", LabelEN: "Fix Subtitle Timing",
			Description: "减少连续对话字幕之间的短暂闪烁。",
			Control: "bool", Default: "no", LivePreview: true,
		},
		{
			Key: "sub-border-size", Group: "sub", Tier: "standard", LabelZH: "字幕描边粗细", LabelEN: "Subtitle Border Size",
			Description: "纯文本字幕描边宽度。",
			Control: "number", Default: "3", Min: fptr(0), Max: fptr(8), Step: fptr(0.5), LivePreview: true,
		},
		{
			Key: "sub-pos", Group: "sub", Tier: "standard", LabelZH: "字幕垂直位置 (%)", LabelEN: "Subtitle Vertical Position",
			Description: "100 为最底部，数值越小越靠上。",
			Control: "number", Default: "100", Min: fptr(0), Max: fptr(100), Step: fptr(1), LivePreview: true,
		},
		{
			Key: "blend-subtitles", Group: "sub", Tier: "standard", LabelZH: "字幕随视频色域混合", LabelEN: "Blend Subtitles",
			Description: "让字幕参与视频色彩空间混合（可避免 HDR 下字幕刺眼）。",
			Control: "select", Default: "no",
			Choices: choices("no", "no (默认)", "yes", "yes (跟随视频色彩)", "video", "video"), LivePreview: true,
		},

		// ==================== 4. Audio (音频输出) ====================
		{
			Key: "volume", Group: "audio", Tier: "basic", LabelZH: "启动默认音量 (%)", LabelEN: "Startup Volume",
			Description: "新打开 mpv 时的初始音量。",
			Aliases: []string{"音量", "声音"}, Control: "number", Default: "100", Min: fptr(0), Max: fptr(130), Step: fptr(5), LivePreview: true,
		},
		{
			Key: "volume-max", Group: "audio", Tier: "basic", LabelZH: "最大音量上限 (%)", LabelEN: "Max Volume",
			Description: "允许软件放大到的最大音量（推荐 130~150，应对片源音量偏小）。",
			Control: "number", Default: "130", Min: fptr(100), Max: fptr(200), Step: fptr(10), LivePreview: true,
		},
		{
			Key: "audio-channels", Group: "audio", Tier: "standard", LabelZH: "声道布局", LabelEN: "Audio Channels",
			Description: "耳机/双声道音箱播放 5.1/7.1 电影时选 stereo 或 auto-safe 防止人声过小。",
			Aliases: []string{"声道", "5.1", "立体声"}, Control: "select", Default: "auto-safe",
			Choices: choices("auto-safe", "auto-safe (推荐)", "auto", "auto", "stereo", "stereo (强制立体声)"),
			RestartRequired: true,
		},
		{
			Key: "audio-pitch-correction", Group: "audio", Tier: "standard", LabelZH: "倍速不变调", LabelEN: "Pitch Correction",
			Description: "加速/减速播放时保持原声调不变。",
			Aliases: []string{"倍速", "变调"}, Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "audio-file-auto", Group: "audio", Tier: "standard", LabelZH: "自动加载外挂音轨", LabelEN: "Auto-load External Audio",
			Description: "加载同目录外挂音轨文件。",
			Control: "select", Default: "fuzzy",
			Choices: choices("no", "no", "exact", "exact", "fuzzy", "fuzzy (推荐)"), RestartRequired: true,
		},
		{
			Key: "audio-normalize-downmix", Group: "audio", Tier: "standard", LabelZH: "多声道混音防削波", LabelEN: "Normalize Downmix",
			Description: "多声道转立体声时避免爆音削波。",
			Control: "bool", Default: "no", RestartRequired: true,
		},

		// ==================== 5. Cache & Network (缓存与网络) ====================
		{
			Key: "cache", Group: "cache", Tier: "basic", LabelZH: "流媒体/网络缓存", LabelEN: "Stream Cache",
			Description: "播放 NAS/SMB/WebDAV/Emby 时推荐 yes 或 auto。",
			Aliases: []string{"缓存", "网络", "nas", "卡顿"}, Control: "select", Default: "auto",
			Choices: choices("auto", "auto (自动)", "yes", "yes (强制开启)", "no", "no (禁用)"), RestartRequired: true,
		},
		{
			Key: "demuxer-max-bytes", Group: "cache", Tier: "basic", LabelZH: "最大前向缓冲内存", LabelEN: "Demuxer Max Forward Bytes",
			Description: "网络流预加载缓冲上限（推荐 256MiB~512MiB，拖拽进度条更顺滑）。",
			Aliases: []string{"缓冲", "预加载", "内存"}, Control: "select", Default: "256MiB",
			Choices: choices("64MiB", "64MiB (轻薄本省内存)", "150MiB", "150MiB (默认)", "256MiB", "256MiB (推荐)", "512MiB", "512MiB (4K 原盘 NAS)", "1GiB", "1GiB (超大内存)"),
			LivePreview: true,
		},
		{
			Key: "demuxer-max-back-bytes", Group: "cache", Tier: "standard", LabelZH: "最大后向回退缓存", LabelEN: "Demuxer Max Back Bytes",
			Description: "保留已播放片段方便瞬时倒退重看。",
			Control: "select", Default: "128MiB",
			Choices: choices("32MiB", "32MiB", "50MiB", "50MiB (默认)", "128MiB", "128MiB (推荐)", "256MiB", "256MiB"), LivePreview: true,
		},
		{
			Key: "cache-secs", Group: "cache", Tier: "standard", LabelZH: "预缓冲时长上限 (秒)", LabelEN: "Cache Seconds",
			Description: "网络播放提前缓冲的秒数上限。",
			Control: "number", Default: "120", Min: fptr(10), Max: fptr(600), Step: fptr(10), LivePreview: true,
		},
		{
			Key: "network-timeout", Group: "cache", Tier: "standard", LabelZH: "网络请求超时 (秒)", LabelEN: "Network Timeout",
			Description: "流媒体断连超时阈值（默认 60 秒）。",
			Control: "number", Default: "60", Min: fptr(5), Max: fptr(300), Step: fptr(5), RestartRequired: true,
		},
		{
			Key: "demuxer-readahead-secs", Group: "cache", Tier: "standard", LabelZH: "解复用预读秒数", LabelEN: "Demuxer Readahead Secs",
			Description: "本地/网络预读缓冲时长。",
			Control: "number", Default: "20", Min: fptr(1), Max: fptr(120), Step: fptr(5), LivePreview: true,
		},

		// ==================== 6. Interface & Behavior (界面与行为) ====================
		{
			Key: "osc", Group: "ui", Tier: "basic", LabelZH: "内置底栏界面（OSC）", LabelEN: "Built-in OSC",
			Description: "若已安装 uosc / ModernZ 等第三方界面插件，必须设为 no 避免双底栏重叠。",
			Aliases: []string{"界面", "底栏", "uosc", "modernz"}, Control: "bool", Default: "yes", RestartRequired: true,
		},
		{
			Key: "osd-bar", Group: "ui", Tier: "basic", LabelZH: "内置进度/音量 OSD 条", LabelEN: "OSD Bar",
			Description: "使用 uosc 时建议设为 no 以免重复弹出原生大白条。",
			Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "border", Group: "ui", Tier: "standard", LabelZH: "系统窗口标题栏边框", LabelEN: "Window Border",
			Description: "配合 uosc 设为 no 可实现无边框现代播放器外观。",
			Aliases: []string{"无边框", "标题栏"}, Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "keep-open", Group: "ui", Tier: "basic", LabelZH: "播完不自动关闭窗口", LabelEN: "Keep Open After EOF",
			Description: "推荐 yes：放完最后一秒停在末帧而不是直接闪退关闭窗口。",
			Aliases: []string{"播完不关", "退出"}, Control: "select", Default: "yes",
			Choices: choices("no", "no (播完退出)", "yes", "yes (停在末帧推荐)", "always", "always (每集都停)"), LivePreview: true,
		},
		{
			Key: "save-position-on-quit", Group: "ui", Tier: "basic", LabelZH: "退出时记住播放进度", LabelEN: "Save Position on Quit",
			Description: "下次打开同一视频自动续播。",
			Aliases: []string{"续播", "记忆进度", "断点"}, Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "autofit-larger", Group: "ui", Tier: "standard", LabelZH: "窗口最大初始尺寸", LabelEN: "Autofit Larger",
			Description: "防止 4K 视频打开时撑爆 1080p 屏幕（推荐 85%x85%）。",
			Aliases: []string{"窗口大小", "适应屏幕"}, Control: "string", Default: "85%x85%", RestartRequired: true,
		},
		{
			Key: "autofit-smaller", Group: "ui", Tier: "standard", LabelZH: "窗口最小初始尺寸", LabelEN: "Autofit Smaller",
			Description: "防止低清老番窗口过小（如 40%x40%）。",
			Control: "string", Default: "40%x40%", RestartRequired: true,
		},
		{
			Key: "hr-seek", Group: "ui", Tier: "standard", LabelZH: "精确帧级跳转（HR Seek）", LabelEN: "Exact Seeking",
			Description: "设为 yes 后快进/快退可精准落到目标秒而非仅跳关键帧。",
			Aliases: []string{"快进", "精准跳转"}, Control: "select", Default: "yes",
			Choices: choices("no", "no (仅关键帧)", "absolute", "absolute", "yes", "yes (精确跳转推荐)"), LivePreview: true,
		},
		{
			Key: "screenshot-format", Group: "ui", Tier: "standard", LabelZH: "截图格式", LabelEN: "Screenshot Format",
			Description: "推荐 png（无损）或 webp/avif（体积小）。",
			Aliases: []string{"截图"}, Control: "select", Default: "png",
			Choices: choices("png", "png (无损)", "jpg", "jpg", "webp", "webp (推荐均衡)", "jxl", "jxl"), LivePreview: true,
		},
		{
			Key: "screenshot-high-bit-depth", Group: "ui", Tier: "standard", LabelZH: "高色深截图", LabelEN: "High Bit-Depth Screenshot",
			Description: "保留 10-bit 色彩减少截图色带。",
			Control: "bool", Default: "yes", LivePreview: true,
		},
		{
			Key: "osd-font", Group: "ui", Tier: "standard", LabelZH: "OSD 提示字体", LabelEN: "OSD Font",
			Description: "左上角时间/提示使用的字体。",
			Control: "string", Default: "sans-serif", LivePreview: true,
		},
		{
			Key: "osd-font-size", Group: "ui", Tier: "standard", LabelZH: "OSD 提示字号", LabelEN: "OSD Font Size",
			Description: "默认 32~40 较舒适。",
			Control: "number", Default: "36", Min: fptr(16), Max: fptr(72), Step: fptr(2), LivePreview: true,
		},
		{
			Key: "cursor-autohide", Group: "ui", Tier: "standard", LabelZH: "鼠标自动隐藏延迟 (ms)", LabelEN: "Cursor Autohide (ms)",
			Description: "鼠标静止多少毫秒后自动隐藏（默认 1000）。",
			Control: "number", Default: "1000", Min: fptr(0), Max: fptr(5000), Step: fptr(100), LivePreview: true,
		},
		{
			Key: "force-window", Group: "ui", Tier: "standard", LabelZH: "立即弹出播放窗口", LabelEN: "Force Window",
			Description: "网络缓冲期间立即显示窗口而非等待首帧解码。",
			Control: "select", Default: "immediate",
			Choices: choices("no", "no", "yes", "yes", "immediate", "immediate (立即弹窗推荐)"), RestartRequired: true,
		},
	}
}

// BuildEnrichedCatalog merges curated options with live mpvenv capabilities and 3-state provenance
// ("default" | "user" with mpv.conf:Lxx | "managed" from ~~/.mpvhub/managed.mpv.conf).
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

	userTop := make(map[string]ParsedEntry)
	for _, e := range userEntries {
		if e.Profile == "" && !e.InsideAnchor {
			userTop[e.Key] = e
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
		if caps != nil && len(caps.Options) > 0 {
			if spec, ok := caps.Options[item.Key]; ok {
				en.SupportedByMpv = true
				if spec.Default != "" {
					en.MpvDefault = spec.Default
				}
			} else {
				en.SupportedByMpv = false
			}
		}

		// Filter / annotate dynamic VO and hwdec choices against local mpv capabilities
		if len(item.Choices) > 0 {
			en.Choices = make([]ChoiceOption, len(item.Choices))
			for i, ch := range item.Choices {
				cp := ch
				if item.Key == "vo" && len(voSet) > 0 && !voSet[ch.Value] {
					cp.Supported = false
					cp.Unsupported = "当前 mpv 未编译该视频输出驱动"
				}
				if item.Key == "hwdec" && len(hwSet) > 0 && !hwSet[ch.Value] && ch.Value != "auto" && ch.Value != "no" {
					cp.Supported = false
					cp.Unsupported = "当前系统/mpv 不支持该硬解后端"
				}
				en.Choices[i] = cp
			}
		}

		if ue, ok := userTop[item.Key]; ok {
			en.UserValue = ue.Value
			en.Source = "user"
			en.SourceLocation = fmt.Sprintf("mpv.conf:L%d", ue.Line)
			en.EffectiveValue = ue.Value
		}
		if mv, ok := managed.GlobalOptions[item.Key]; ok && strings.TrimSpace(mv) != "" {
			en.ManagedValue = mv
			en.Source = "managed"
			en.SourceLocation = ManagedRelPath
			en.EffectiveValue = mv
		}
		out = append(out, en)
	}
	return out
}
