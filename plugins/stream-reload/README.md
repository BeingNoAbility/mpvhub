# Auto Stream Reconnect / 断流自动重连 (`mpvhub/stream-reload`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Watching movies from a home NAS, cloud drive (WebDAV), or online link can freeze or cut off whenever Wi-Fi hiccups. This plugin automatically spots stalled buffering or sudden disconnects, reconnects gently, and resumes right where you left off — while never interfering with local files or videos that finish normally.

用 `mpv` 看家里 NAS、网盘（WebDAV）或在线视频时，网络一波动就容易卡住转圈或直接断流。这款插件会自动发现长时间缓冲卡顿与异常中断，记下当前进度后自动重连续播，绝不打扰本地文件或正常播完的影片。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** by searching **Auto Stream Reconnect** (`断流自动重连`), or get it bundled in the **Minimal Modern** or **Cinema HDR** Starter Packs.

在 **`mpvhub` 插件商店** 搜索 **断流自动重连** 一键安装，或直接选用 **极简现代**、**电影原盘 HDR 影院** 套装自动带入。

## Everyday Shortcuts / 日常快捷键

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Alt+r` | Reload the current stream right now and jump back to the same spot<br>立即重新加载当前媒体流并回到刚才的播放进度 |
| `Alt+Shift+r` | Turn automatic stream reconnecting on or off<br>开启或关闭断流自动重连 |

> Any shortcut can be customized visually inside `mpvhub`. / 所有快捷键都可以在 `mpvhub` 中直接改键。

## Easy Settings / 常用可调选项

Tweak everything visually right inside **`mpvhub`** — no config files to edit, and changes take effect live while watching.  
所有选项都可以在 **`mpvhub`** 中直接可视化调整，无需手动编辑配置文件，边看片边实时生效：

- **Stall wait time / 卡顿超时时间**: Choose how many seconds a frozen buffer waits before reconnecting (default `10` seconds, range `3`–`60`). / 设置持续缓冲多少秒后自动重连（默认 `10` 秒，可调 `3`–`60` 秒）。
- **Recover sudden cut-offs / 异常断流自动续播**: Automatically reload streams that stop before the real end (on by default; ignores local files and normal endings). / 未播完突然断开时自动重连（默认开启，不影响本地文件或正常播完）。
- **Retry limit & spacing / 重试次数与等待节奏**: Cap consecutive retries (default `5`, up to `20`) and tune starting delay (default `2` seconds, gradually increasing so dead links don't loop). / 限制最大连续重试次数（默认 `5` 次）与起始间隔（默认 `2` 秒，逐步放缓不死循环）。
- **On-screen notices / 屏幕提示样式**: Show or hide reconnect notifications, pick a highlight color, and choose English, 简体中文, or auto-follow `mpvhub`. / 开关重连提示、自选高亮颜色，或切换中英文/自动跟随 `mpvhub`。

---

<details>
<summary><strong>Technical Details / 技术细节（配置项键名、命令与手动安装）</strong></summary>

### Configuration / 配置项 (`~~/script-opts/stream_reload.conf`)

All options support live hot-reload via `mp.options.read_options` without restarting `mpv`. Setting `osd_language=auto` follows `mpvhub` Studio's live `user-data/mpvhub-locale` property.

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `enabled` | bool (`yes` \| `no`) | `yes` | Master switch for automatic stream reconnection |
| `stall_timeout_sec` | integer (`3`–`60` s, step `1`) | `10` | Seconds in `paused-for-cache` before triggering reconnect |
| `reload_on_premature_eof` | bool (`yes` \| `no`) | `yes` | Reconnect when a network stream ends well before `duration` (or a live stream drops) |
| `max_retries` | integer (`1`–`20`, step `1`) | `5` | Maximum consecutive retry attempts before stopping |
| `retry_delay_sec` | integer (`1`–`15` s, step `1`) | `2` | Base retry wait time (exponential backoff `base * 1.5^(n-1)`, capped at `30s`) |
| `show_osd` | bool (`yes` \| `no`) | `yes` | Show OSD status notifications |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | OSD language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd_color` | hex color | `#34D399` | OSD highlight color |

### Commands & Managed Keybindings / 命令与托管快捷键

In `mpvhub`, default bindings are managed non-destructively (per-plugin overrides live in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Notes |
| --- | --- | --- |
| `Alt+r` | `script-message mpvhub-stream-reload-now` | Resets retry counter and immediately reloads current media at its current timestamp |
| `Alt+Shift+r` | `script-message mpvhub-stream-reload-toggle` | Toggles `enabled` at runtime and cancels pending stall/retry timers |

### Architecture & Runtime Notes / 技术实现说明

- Pure Lua L2 script (`scripts/stream_reload.lua`), zero subprocesses.
- Identifies network sources via `demuxer-via-network` or URI schemes (`http(s)`, `smb`, `dav(s)`, `webdav(s)`, `ftp(s)`, `sftp`, `rtsp(s)`, `rtmp(s)`, `mms*`, `hls+`, `edl`, `udp`, `tcp`).
- Monitors `paused-for-cache` (ignored while user-paused), `eof-reached` (fully compatible with `keep-open=yes`), and `end-file` (`error` or premature `eof` with a 5-second end-of-file safety margin).
- Reloads via 2-argument `loadfile <path> replace` and seeks `time-pos` on `file-loaded` (when `seekable=yes`), ensuring full compatibility across `mpv 0.37` and `0.38+`.
- Automatically resets the retry counter after 3 seconds of healthy playback progress or when switching files.
- Publishes runtime state properties: `user-data/mpvhub-stream-reload-enabled`, `user-data/mpvhub-stream-reload-retries`, `user-data/mpvhub-stream-reload-status`.

### Manual Installation (Standalone `mpv >= 0.37`) / 原版 mpv 手动安装

1. Copy [`scripts/stream_reload.lua`](scripts/stream_reload.lua) to `~~/scripts/stream_reload.lua`.
2. Copy [`script-opts/stream_reload.conf`](script-opts/stream_reload.conf) to `~~/script-opts/stream_reload.conf`.
3. Add the keybindings to `~~/input.conf`:

```ini
Alt+r script-message mpvhub-stream-reload-now
Alt+Shift+r script-message mpvhub-stream-reload-toggle
```

### License / 许可证

[MIT License](LICENSE)

</details>
