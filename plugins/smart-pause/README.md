# Smart Pause on Minimize (`mpvhub/smart-pause`)

Automatically pauses video playback when you minimize (or optionally unfocus) the `mpv` window, and resumes seamlessly when you come back—while leaving audio-only music untouched and never overriding a manual pause.

窗口最小化（或可选失去焦点）时自动暂停视频、还原窗口后平滑续播；自动识别纯音频与专辑封面不打断听歌，并内置严格状态机防止误恢复手动暂停的画面。

## Shortcuts / 快捷键

- `Alt+m`: Toggle smart auto-pause on/off (`script-message mpvhub-smart-pause-toggle`)

## Configuration / 配置项 (`script-opts/smart_pause.conf`)

- `enabled`: Master switch (default `yes`)
- `pause_on_minimize`: Pause when `window-minimized` becomes true (default `yes`)
- `pause_on_unfocus`: Also pause when `focused` becomes false (default `no`)
- `auto_resume`: Auto-resume when window returns (default `yes`)
- `video_only`: Only act when a non-albumart video track is active (default `yes`)
- `resume_delay_ms`: Delay in milliseconds before resuming (default `150`)
- `show_osd` / `osd_color` / `osd_language`: OSD status feedback settings (`osd_language=auto` follows `mpvhub` Studio locale live; all `script-opts` changes apply live without restarting `mpv`)
