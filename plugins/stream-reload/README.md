# Auto Stream Reconnect (`mpvhub/stream-reload`)

Automatically recovers stalled or unexpectedly dropped NAS, SMB, WebDAV, HTTP, and RTSP streams with exponential backoff and position resume—without interfering with normal local file completion.

针对 NAS / SMB / WebDAV / HTTP / RTSP 等流媒体场景，自动监听缓冲卡顿超时与异常断流（未播完即 EOF 或网络错误），记录进度并按指数退避重连续播；内置最大重试上限，绝不误触本地文件或正常播完的视频。

## Shortcuts / 快捷键

- `Alt+r`: Manually reload current media at its current timestamp (`script-message mpvhub-stream-reload-now`)
- `Alt+Shift+r`: Toggle automatic stream reconnect on/off (`script-message mpvhub-stream-reload-toggle`)

## Configuration / 配置项 (`script-opts/stream_reload.conf`)

- `enabled`: Master switch (default `yes`)
- `stall_timeout_sec`: Seconds of `paused-for-cache` before reconnecting (default `10`)
- `reload_on_premature_eof`: Reconnect if a network stream ends early or errors out (default `yes`)
- `max_retries`: Maximum consecutive retries before giving up (default `5`)
- `retry_delay_sec`: Base delay before reconnect with exponential backoff up to 30s (default `2`)
- `show_osd` / `osd_color` / `osd_language`: OSD status feedback settings (`osd_language=auto` follows `mpvhub` Studio locale live; all `script-opts` changes apply live without restarting `mpv`)
