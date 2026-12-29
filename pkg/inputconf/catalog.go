package inputconf

var curatedActionCatalog = []CatalogAction{
	// ==================== Playback ====================
	{
		ID: "play-pause", Category: "playback", DefaultKey: "SPACE", Command: "cycle pause",
		LabelEN: "Play / Pause", LabelZH: "播放 / 暂停",
		DescEN: "Toggle playback pause state.", DescZH: "切换视频播放或暂停状态。",
	},
	{
		ID: "seek-forward", Category: "playback", DefaultKey: "RIGHT", Command: "seek 5",
		LabelEN: "Seek Forward", LabelZH: "快进",
		DescEN: "Jump forward by a short interval.", DescZH: "向前快进指定秒数。",
		AltCommands: []CatalogVariant{
			{Command: "seek 3", LabelEN: "+3s", LabelZH: "快进 3 秒"},
			{Command: "seek 5", LabelEN: "+5s (Default)", LabelZH: "快进 5 秒（默认）"},
			{Command: "seek 10", LabelEN: "+10s", LabelZH: "快进 10 秒"},
			{Command: "no-osd seek 1 exact", LabelEN: "+1s (Exact)", LabelZH: "精确快进 1 秒"},
		},
	},
	{
		ID: "seek-backward", Category: "playback", DefaultKey: "LEFT", Command: "seek -5",
		LabelEN: "Seek Backward", LabelZH: "快退",
		DescEN: "Jump backward by a short interval.", DescZH: "向后快退指定秒数。",
		AltCommands: []CatalogVariant{
			{Command: "seek -3", LabelEN: "-3s", LabelZH: "快退 3 秒"},
			{Command: "seek -5", LabelEN: "-5s (Default)", LabelZH: "快退 5 秒（默认）"},
			{Command: "seek -10", LabelEN: "-10s", LabelZH: "快退 10 秒"},
			{Command: "no-osd seek -1 exact", LabelEN: "-1s (Exact)", LabelZH: "精确快退 1 秒"},
		},
	},
	{
		ID: "seek-forward-long", Category: "playback", DefaultKey: "UP", Command: "seek 60",
		LabelEN: "Long Seek Forward", LabelZH: "大幅快进",
		DescEN: "Jump forward by a longer step (e.g. 60s or 85s OP/ED skip).", DescZH: "向前大幅跳转（如 60 秒或 85 秒跳过片头曲）。",
		AltCommands: []CatalogVariant{
			{Command: "seek 30", LabelEN: "+30s", LabelZH: "快进 30 秒"},
			{Command: "seek 60", LabelEN: "+60s (Default)", LabelZH: "快进 60 秒（默认）"},
			{Command: "seek 85", LabelEN: "+85s (OP/ED Skip)", LabelZH: "快进 85 秒（跳过 OP/ED）"},
		},
	},
	{
		ID: "seek-backward-long", Category: "playback", DefaultKey: "DOWN", Command: "seek -60",
		LabelEN: "Long Seek Backward", LabelZH: "大幅快退",
		DescEN: "Jump backward by a longer step.", DescZH: "向后大幅回退指定秒数。",
		AltCommands: []CatalogVariant{
			{Command: "seek -30", LabelEN: "-30s", LabelZH: "快退 30 秒"},
			{Command: "seek -60", LabelEN: "-60s (Default)", LabelZH: "快退 60 秒（默认）"},
			{Command: "seek -85", LabelEN: "-85s", LabelZH: "快退 85 秒"},
		},
	},
	{
		ID: "speed-up", Category: "playback", DefaultKey: "]", Command: "multiply speed 1.1",
		LabelEN: "Speed Up", LabelZH: "加速播放",
		DescEN: "Increase playback speed by 10%.", DescZH: "提高播放倍速（默认 ×1.1）。",
		AltCommands: []CatalogVariant{
			{Command: "multiply speed 1.1", LabelEN: "x1.1 (Default)", LabelZH: "×1.1（默认）"},
			{Command: "add speed 0.1", LabelEN: "+0.1x", LabelZH: "+0.1 倍速"},
			{Command: "add speed 0.25", LabelEN: "+0.25x", LabelZH: "+0.25 倍速"},
		},
	},
	{
		ID: "speed-down", Category: "playback", DefaultKey: "[", Command: "multiply speed 1/1.1",
		LabelEN: "Speed Down", LabelZH: "减速播放",
		DescEN: "Decrease playback speed by 10%.", DescZH: "降低播放倍速（默认 ÷1.1）。",
		AltCommands: []CatalogVariant{
			{Command: "multiply speed 1/1.1", LabelEN: "/1.1 (Default)", LabelZH: "÷1.1（默认）"},
			{Command: "add speed -0.1", LabelEN: "-0.1x", LabelZH: "-0.1 倍速"},
			{Command: "add speed -0.25", LabelEN: "-0.25x", LabelZH: "-0.25 倍速"},
		},
	},
	{
		ID: "speed-reset", Category: "playback", DefaultKey: "BS", Command: "set speed 1",
		LabelEN: "Reset Speed", LabelZH: "重置倍速",
		DescEN: "Reset playback speed back to 1.0x.", DescZH: "恢复正常 1.0× 播放速度。",
	},
	{
		ID: "fullscreen", Category: "playback", DefaultKey: "f", Command: "cycle fullscreen",
		LabelEN: "Toggle Fullscreen", LabelZH: "切换全屏",
		DescEN: "Enter or exit fullscreen playback.", DescZH: "切换窗口全屏显示。",
	},
	{
		ID: "frame-step", Category: "playback", DefaultKey: ".", Command: "frame-step",
		LabelEN: "Next Frame", LabelZH: "逐帧前进",
		DescEN: "Advance video by one frame and pause.", DescZH: "向前步进一帧并暂停。",
	},
	{
		ID: "frame-back-step", Category: "playback", DefaultKey: ",", Command: "frame-back-step",
		LabelEN: "Previous Frame", LabelZH: "逐帧后退",
		DescEN: "Step backward by one frame and pause.", DescZH: "向后退回一帧并暂停。",
	},

	// ==================== Volume & Mouse ====================
	{
		ID: "wheel-up", Category: "volume-mouse", DefaultKey: "WHEEL_UP", Command: "add volume 2",
		LabelEN: "Mouse Wheel Up", LabelZH: "鼠标滚轮上滚",
		DescEN: "Adjust volume or seek forward with the scroll wheel.", DescZH: "滚轮上滚时调节音量或快进。",
		AltCommands: []CatalogVariant{
			{Command: "add volume 2", LabelEN: "Volume +2 (Default)", LabelZH: "音量 +2（默认）"},
			{Command: "add volume 5", LabelEN: "Volume +5", LabelZH: "音量 +5"},
			{Command: "seek 5", LabelEN: "Seek +5s", LabelZH: "快进 5 秒"},
			{Command: "seek 10", LabelEN: "Seek +10s", LabelZH: "快进 10 秒"},
		},
	},
	{
		ID: "wheel-down", Category: "volume-mouse", DefaultKey: "WHEEL_DOWN", Command: "add volume -2",
		LabelEN: "Mouse Wheel Down", LabelZH: "鼠标滚轮下滚",
		DescEN: "Adjust volume or seek backward with the scroll wheel.", DescZH: "滚轮下滚时调节音量或快退。",
		AltCommands: []CatalogVariant{
			{Command: "add volume -2", LabelEN: "Volume -2 (Default)", LabelZH: "音量 -2（默认）"},
			{Command: "add volume -5", LabelEN: "Volume -5", LabelZH: "音量 -5"},
			{Command: "seek -5", LabelEN: "Seek -5s", LabelZH: "快退 5 秒"},
			{Command: "seek -10", LabelEN: "Seek -10s", LabelZH: "快退 10 秒"},
		},
	},
	{
		ID: "volume-up", Category: "volume-mouse", DefaultKey: "0", Command: "add volume 2",
		LabelEN: "Volume Up", LabelZH: "增大音量",
		DescEN: "Increase audio volume.", DescZH: "提高播放音量。",
		AltCommands: []CatalogVariant{
			{Command: "add volume 2", LabelEN: "+2 (Default)", LabelZH: "+2（默认）"},
			{Command: "add volume 5", LabelEN: "+5", LabelZH: "+5"},
		},
	},
	{
		ID: "volume-down", Category: "volume-mouse", DefaultKey: "9", Command: "add volume -2",
		LabelEN: "Volume Down", LabelZH: "减小音量",
		DescEN: "Decrease audio volume.", DescZH: "降低播放音量。",
		AltCommands: []CatalogVariant{
			{Command: "add volume -2", LabelEN: "-2 (Default)", LabelZH: "-2（默认）"},
			{Command: "add volume -5", LabelEN: "-5", LabelZH: "-5"},
		},
	},
	{
		ID: "mute", Category: "volume-mouse", DefaultKey: "m", Command: "cycle mute",
		LabelEN: "Mute / Unmute", LabelZH: "静音切换",
		DescEN: "Toggle audio mute.", DescZH: "切换静音与取消静音。",
	},
	{
		ID: "mbtn-left-dbl", Category: "volume-mouse", DefaultKey: "MBTN_LEFT_DBL", Command: "cycle fullscreen",
		LabelEN: "Double-Click Left Mouse", LabelZH: "鼠标左键双击",
		DescEN: "Action when double-clicking the video canvas.", DescZH: "双击视频画面时触发的动作。",
		AltCommands: []CatalogVariant{
			{Command: "cycle fullscreen", LabelEN: "Fullscreen (Default)", LabelZH: "切换全屏（默认）"},
			{Command: "cycle pause", LabelEN: "Play / Pause", LabelZH: "播放 / 暂停"},
			{Command: "ignore", LabelEN: "Disabled (ignore)", LabelZH: "禁用（ignore）"},
		},
	},
	{
		ID: "mbtn-right", Category: "volume-mouse", DefaultKey: "MBTN_RIGHT", Command: "cycle pause",
		LabelEN: "Right-Click Mouse", LabelZH: "鼠标右键点击",
		DescEN: "Action when right-clicking the video canvas.", DescZH: "右键点击视频画面时触发的动作。",
		AltCommands: []CatalogVariant{
			{Command: "script-binding select/context-menu", LabelEN: "Context Menu (Default)", LabelZH: "内置右键菜单（默认）"},
			{Command: "cycle pause", LabelEN: "Play / Pause", LabelZH: "播放 / 暂停"},
			{Command: "ignore", LabelEN: "Disabled (ignore)", LabelZH: "禁用（ignore）"},
		},
	},

	// ==================== Subtitles & Audio ====================
	{
		ID: "sub-visibility", Category: "subtitles-audio", DefaultKey: "v", Command: "cycle sub-visibility",
		LabelEN: "Toggle Subtitles", LabelZH: "显示 / 隐藏字幕",
		DescEN: "Show or hide subtitle rendering.", DescZH: "开关当前字幕显示。",
	},
	{
		ID: "sub-cycle", Category: "subtitles-audio", DefaultKey: "j", Command: "cycle sub",
		LabelEN: "Cycle Subtitle Track", LabelZH: "切换字幕轨",
		DescEN: "Switch to the next available subtitle track.", DescZH: "循环切换到下一条可用字幕轨。",
		AltCommands: []CatalogVariant{
			{Command: "cycle sub", LabelEN: "Next Subtitle", LabelZH: "下一字幕轨"},
			{Command: "cycle sub down", LabelEN: "Previous Subtitle", LabelZH: "上一字幕轨"},
		},
	},
	{
		ID: "sub-delay-up", Category: "subtitles-audio", DefaultKey: "Z", Command: "add sub-delay +0.1",
		LabelEN: "Subtitle Delay +0.1s", LabelZH: "字幕延迟 +0.1 秒",
		DescEN: "Delay subtitles by 100 ms.", DescZH: "字幕延后显示 0.1 秒。",
		AltCommands: []CatalogVariant{
			{Command: "add sub-delay +0.1", LabelEN: "+0.1s (Default)", LabelZH: "+0.1 秒（默认）"},
			{Command: "add sub-delay +0.05", LabelEN: "+0.05s", LabelZH: "+0.05 秒"},
		},
	},
	{
		ID: "sub-delay-down", Category: "subtitles-audio", DefaultKey: "z", Command: "add sub-delay -0.1",
		LabelEN: "Subtitle Delay -0.1s", LabelZH: "字幕提前 -0.1 秒",
		DescEN: "Advance subtitles by 100 ms.", DescZH: "字幕提前显示 0.1 秒。",
		AltCommands: []CatalogVariant{
			{Command: "add sub-delay -0.1", LabelEN: "-0.1s (Default)", LabelZH: "-0.1 秒（默认）"},
			{Command: "add sub-delay -0.05", LabelEN: "-0.05s", LabelZH: "-0.05 秒"},
		},
	},
	{
		ID: "audio-cycle", Category: "subtitles-audio", DefaultKey: "SHARP", Command: "cycle audio",
		LabelEN: "Cycle Audio Track", LabelZH: "切换音轨",
		DescEN: "Switch to the next available audio track.", DescZH: "循环切换到下一条可用音轨。",
	},

	// ==================== Window & Capture ====================
	{
		ID: "screenshot", Category: "window-capture", DefaultKey: "s", Command: "screenshot",
		LabelEN: "Take Screenshot", LabelZH: "截屏",
		DescEN: "Save a screenshot of the current frame.", DescZH: "截取当前画面并保存。",
		AltCommands: []CatalogVariant{
			{Command: "screenshot", LabelEN: "With Subtitles (Default)", LabelZH: "含字幕截屏（默认）"},
			{Command: "screenshot video", LabelEN: "Video Only (No Subs)", LabelZH: "纯净视频帧（无字幕）"},
			{Command: "screenshot window", LabelEN: "Window (With OSD)", LabelZH: "窗口截屏（含 OSD）"},
		},
	},
	{
		ID: "ontop", Category: "window-capture", DefaultKey: "T", Command: "cycle ontop",
		LabelEN: "Always On Top", LabelZH: "窗口置顶",
		DescEN: "Pin or unpin the mpv window above other windows.", DescZH: "切换播放器窗口置顶状态。",
	},
	{
		ID: "ab-loop", Category: "window-capture", DefaultKey: "l", Command: "ab-loop",
		LabelEN: "A-B Loop", LabelZH: "A-B 区间循环",
		DescEN: "Set or clear A-B playback loop points.", DescZH: "设置或清除 A-B 区间循环点。",
	},
	{
		ID: "osd-level", Category: "window-capture", DefaultKey: "O", Command: "no-osd cycle-values osd-level 3 1",
		LabelEN: "Toggle Persistent OSD", LabelZH: "常驻时间进度条",
		DescEN: "Toggle always-visible timestamp OSD overlay.", DescZH: "切换常驻时间戳 OSD 显示。",
	},
}

// ActionCatalogForOptions returns a fresh copy of the curated EN/ZH catalog of safe everyday mpv
// actions filtered by introspected mpv option availability (opts == nil keeps the full catalog).
func ActionCatalogForOptions(opts map[string]bool) []CatalogAction {
	hasContextMenu := opts == nil || opts["load-context-menu"]
	out := make([]CatalogAction, len(curatedActionCatalog))
	for i, a := range curatedActionCatalog {
		if hasContextMenu && a.ID == "mbtn-right" {
			a.Command = "script-binding select/context-menu"
		}
		if len(a.AltCommands) > 0 {
			alts := make([]CatalogVariant, 0, len(a.AltCommands))
			for _, v := range a.AltCommands {
				if !hasContextMenu && v.Command == "script-binding select/context-menu" {
					continue
				}
				if !hasContextMenu && a.ID == "mbtn-right" && v.Command == "cycle pause" {
					v.LabelEN = "Play / Pause (Default)"
					v.LabelZH = "播放 / 暂停（默认）"
				}
				alts = append(alts, v)
			}
			a.AltCommands = alts
		}
		out[i] = a
	}
	return out
}

// ActionCatalog returns a fresh copy of the curated EN/ZH catalog of safe everyday mpv actions.
func ActionCatalog() []CatalogAction {
	return ActionCatalogForOptions(nil)
}

var builtInDefaultBindingsList = []DefaultBinding{
	{Key: "MBTN_LEFT", Command: "ignore"},
	{Key: "MBTN_LEFT_DBL", Command: "cycle fullscreen"},
	{Key: "MBTN_RIGHT", Command: "script-binding select/context-menu"},
	{Key: "MBTN_BACK", Command: "playlist-prev"},
	{Key: "MBTN_FORWARD", Command: "playlist-next"},
	{Key: "WHEEL_UP", Command: "add volume 2"},
	{Key: "WHEEL_DOWN", Command: "add volume -2"},
	{Key: "WHEEL_LEFT", Command: "seek -10"},
	{Key: "WHEEL_RIGHT", Command: "seek 10"},
	{Key: "SPACE", Command: "cycle pause"},
	{Key: "p", Command: "cycle pause"},
	{Key: "f", Command: "cycle fullscreen"},
	{Key: "ESC", Command: "set fullscreen no"},
	{Key: "RIGHT", Command: "seek 5"},
	{Key: "LEFT", Command: "seek -5"},
	{Key: "UP", Command: "seek 60"},
	{Key: "DOWN", Command: "seek -60"},
	{Key: "Shift+RIGHT", Command: "no-osd seek 1 exact"},
	{Key: "Shift+LEFT", Command: "no-osd seek -1 exact"},
	{Key: "Shift+UP", Command: "no-osd seek 5 exact"},
	{Key: "Shift+DOWN", Command: "no-osd seek -5 exact"},
	{Key: "Ctrl+LEFT", Command: "no-osd sub-seek -1"},
	{Key: "Ctrl+RIGHT", Command: "no-osd sub-seek 1"},
	{Key: "[", Command: "multiply speed 1/1.1"},
	{Key: "]", Command: "multiply speed 1.1"},
	{Key: "{", Command: "multiply speed 0.5"},
	{Key: "}", Command: "multiply speed 2.0"},
	{Key: "BS", Command: "set speed 1"},
	{Key: ".", Command: "frame-step"},
	{Key: ",", Command: "frame-back-step"},
	{Key: "q", Command: "quit"},
	{Key: "Q", Command: "quit-watch-later"},
	{Key: "ENTER", Command: "playlist-next"},
	{Key: ">", Command: "playlist-next"},
	{Key: "<", Command: "playlist-prev"},
	{Key: "PGUP", Command: "add chapter 1"},
	{Key: "PGDWN", Command: "add chapter -1"},
	{Key: "9", Command: "add volume -2"},
	{Key: "0", Command: "add volume 2"},
	{Key: "/", Command: "add volume -2"},
	{Key: "*", Command: "add volume 2"},
	{Key: "m", Command: "cycle mute"},
	{Key: "v", Command: "cycle sub-visibility"},
	{Key: "j", Command: "cycle sub"},
	{Key: "J", Command: "cycle sub down"},
	{Key: "z", Command: "add sub-delay -0.1"},
	{Key: "Z", Command: "add sub-delay +0.1"},
	{Key: "x", Command: "add sub-delay +0.1"},
	{Key: "SHARP", Command: "cycle audio"},
	{Key: "Ctrl++", Command: "add audio-delay 0.100"},
	{Key: "Ctrl+-", Command: "add audio-delay -0.100"},
	{Key: "s", Command: "screenshot"},
	{Key: "S", Command: "screenshot video"},
	{Key: "Ctrl+s", Command: "screenshot window"},
	{Key: "T", Command: "cycle ontop"},
	{Key: "o", Command: "show-progress"},
	{Key: "O", Command: "no-osd cycle-values osd-level 3 1"},
	{Key: "i", Command: "script-binding stats/display-stats"},
	{Key: "I", Command: "script-binding stats/display-stats-toggle"},
	{Key: "`", Command: "script-binding console/enable"},
	{Key: "l", Command: "ab-loop"},
	{Key: "L", Command: `cycle-values loop-file "inf" "no"`},
	{Key: "d", Command: "cycle deinterlace"},
	{Key: "PLAY", Command: "cycle pause"},
	{Key: "PAUSE", Command: "cycle pause"},
	{Key: "PLAYPAUSE", Command: "cycle pause"},
	{Key: "NEXT", Command: "playlist-next"},
	{Key: "PREV", Command: "playlist-prev"},
	{Key: "VOLUME_UP", Command: "add volume 2"},
	{Key: "VOLUME_DOWN", Command: "add volume -2"},
	{Key: "MUTE", Command: "cycle mute"},
}

// DefaultBuiltInBindingsForOptions returns a fresh map of normalized key token -> mpv built-in
// default binding adjusted for introspected mpv option presence (opts == nil preserves the full
// modern default map).
func DefaultBuiltInBindingsForOptions(opts map[string]bool) map[string]DefaultBinding {
	out := make(map[string]DefaultBinding, len(builtInDefaultBindingsList))
	hasContextMenu := opts == nil || opts["load-context-menu"]
	hasStats := len(opts) == 0 || opts["load-stats-overlay"]
	hasConsole := len(opts) == 0 || opts["load-console"] || opts["load-osd-console"]
	for _, b := range builtInDefaultBindingsList {
		if !hasStats && (b.Command == "script-binding stats/display-stats" || b.Command == "script-binding stats/display-stats-toggle") {
			continue
		}
		if !hasConsole && b.Command == "script-binding console/enable" {
			continue
		}
		if b.Key == "MBTN_RIGHT" && !hasContextMenu {
			b.Command = "cycle pause"
		}
		out[NormalizeKeyToken(b.Key)] = b
	}
	return out
}

// DefaultBuiltInBindings returns a fresh map of normalized key token -> mpv built-in default binding
// for conflict visibility in the Shortcuts manager.
func DefaultBuiltInBindings() map[string]DefaultBinding {
	return DefaultBuiltInBindingsForOptions(nil)
}
