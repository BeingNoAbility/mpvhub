# Smart Pause on Minimize / 最小化自动暂停 (`mpvhub/smart-pause`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Minimizing your movie to reply to a message shouldn't mean missing the next scene. This plugin automatically pauses video when you minimize the `mpv` window and seamlessly resumes when you bring it back — it **never interrupts music or podcasts** (even audio tracks with cover art) and **never unpauses a video you paused yourself**.

临时把播放器最小化去回消息，最怕回来时剧情已经演过头。这款插件会在你最小化 `mpv` 窗口时自动暂停视频、还原窗口后平滑续播——它**绝不打断听歌或播客**（带专辑封面的音频也能准确识别），也**绝不会误恢复你手动暂停的画面**。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** by searching **Smart Pause on Minimize** (`最小化自动暂停`), or get it bundled in the **Minimal Modern**, **Late-Night Cozy Bedside**, or **Low-Power Laptop** Starter Packs.

在 **`mpvhub` 插件商店** 搜索 **最小化自动暂停** 一键安装，或直接选用 **极简现代**、**深夜寝室 / 躺床伴侣**、**轻薄本低功耗省电** 套装自动带入。

## Everyday Shortcuts / 日常快捷键

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Alt+m` | Turn automatic pause on or off anytime<br>随时开启或关闭最小化自动暂停 |

> Any shortcut can be customized visually inside `mpvhub`. / 快捷键可以在 `mpvhub` 中直接修改。

## Easy Settings / 常用可调选项

Tweak everything visually right inside **`mpvhub`** — no config files to edit, and changes take effect live while watching.  
所有选项都可以在 **`mpvhub`** 中直接可视化调整，无需手动编辑配置文件，边看片边实时生效：

- **When to pause / 触发暂停的时机**: Pause when minimized (on by default), and optionally when switching to another app window (off by default — keep off on dual monitors). / 默认最小化时暂停；也可选切到其他窗口时暂停（多屏看剧建议关闭）。
- **Auto-resume & brief delay / 恢复续播与缓冲延迟**: Auto-resume when returning (on by default) with a short grace delay (default `150 ms`) so window animations don't skip scenes. / 还原窗口后自动续播（默认开启），并可微调缓冲延迟（默认 `150 ms`）避免动画期间漏看。
- **Keep music playing / 听歌不停播**: Limit auto-pause to real videos only (on by default) so music and podcasts never stop. / 仅对真实视频生效（默认开启），听歌与播客不受打断。
- **On-screen indicator / 屏幕提示样式**: Show or hide status notices, pick a highlight color, and choose English, 简体中文, or auto-follow `mpvhub`. / 开关状态提示、自选高亮颜色，或切换中英文/自动跟随 `mpvhub`。

---

<details>
<summary><strong>Technical Details / 技术细节（配置项键名、命令与手动安装）</strong></summary>

### Configuration / 配置项 (`~~/script-opts/smart_pause.conf`)

All options support live hot-reload via `mp.options.read_options` without restarting `mpv`. Setting `osd_language=auto` follows `mpvhub` Studio's live `user-data/mpvhub-locale` property.

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `enabled` | bool (`yes` \| `no`) | `yes` | Master switch for automatic pause and resume |
| `pause_on_minimize` | bool (`yes` \| `no`) | `yes` | Pause when `window-minimized` becomes `true` |
| `pause_on_unfocus` | bool (`yes` \| `no`) | `no` | Also pause when `focused` becomes `false` |
| `auto_resume` | bool (`yes` \| `no`) | `yes` | Automatically unpause when the window is restored |
| `video_only` | bool (`yes` \| `no`) | `yes` | Trigger only when a non-`albumart` video track is selected |
| `resume_delay_ms` | integer (`0`–`1000` in Studio; clamped `0`–`2000` ms) | `150` | Grace delay before unpausing on window restore |
| `show_osd` | bool (`yes` \| `no`) | `yes` | Show OSD feedback when toggling |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | OSD language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd_color` | hex color | `#60A5FA` | OSD highlight color |

### Commands & Managed Keybindings / 命令与托管快捷键

In `mpvhub`, default bindings are managed non-destructively (per-plugin overrides live in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Notes |
| --- | --- | --- |
| `Alt+m` | `script-message mpvhub-smart-pause-toggle` | Toggles `enabled` at runtime and cancels any pending resume timer |

### Architecture & Runtime Notes / 技术实现说明

- Pure Lua L2 script (`scripts/smart_pause.lua`), zero subprocesses, zero network access.
- Strict pause-ownership state machine: tracks internal pause transitions (`auto_paused` + `internal_pause_op`), so any user-initiated pause/unpause, `eof-reached`, `start-file`, or `end-file` immediately clears ownership and prevents overriding manual pauses.
- Video track guard inspects `vid` and `track-list` to skip audio-only files and embedded `albumart` images.
- Subscribes to `focused` dynamically only while `pause_on_unfocus=yes`.
- Publishes runtime state properties: `user-data/mpvhub-smart-pause-enabled`, `user-data/mpvhub-smart-pause-auto-paused`.

### Manual Installation (Standalone `mpv >= 0.37`) / 原版 mpv 手动安装

1. Copy [`scripts/smart_pause.lua`](scripts/smart_pause.lua) to `~~/scripts/smart_pause.lua`.
2. Copy [`script-opts/smart_pause.conf`](script-opts/smart_pause.conf) to `~~/script-opts/smart_pause.conf`.
3. Add the keybinding to `~~/input.conf`:

```ini
Alt+m script-message mpvhub-smart-pause-toggle
```

### License / 许可证

[MIT License](LICENSE)

</details>
