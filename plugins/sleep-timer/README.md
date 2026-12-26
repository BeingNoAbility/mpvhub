# Sleep Timer & Gentle Fade / 睡前定时与渐弱暂停 (`mpvhub/sleep-timer`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Love winding down to a show or podcast without worrying it will keep playing all night? Set a quick `15 / 30 / 45 / 60` minute countdown or stop automatically after the current episode — volume gently fades down before stopping, snaps back automatically if you cancel or press play again, and **only pauses or closes `mpv` (it never shuts down or sleeps your computer)**.

喜欢睡前听播客、刷剧助眠，又不想睡着后放一整晚？按一下即可开启 `15 / 30 / 45 / 60` 分钟倒计时或「播完当前集自动停止」，到期前音量会平滑渐弱，取消或重新播放会自动恢复原音量——而且它**只在 `mpv` 内部暂停或退出播放器，绝不会关机或让电脑休眠**。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** by searching **Sleep Timer & Gentle Fade** (`睡前定时与渐弱暂停`), or get it bundled in the **Late-Night Cozy Bedside** or **Low-Power Laptop** Starter Packs.

在 **`mpvhub` 插件商店** 搜索 **睡前定时与渐弱暂停** 一键安装，或直接选用 **深夜寝室 / 躺床伴侣**、**轻薄本低功耗省电** 套装自动带入。

## Everyday Shortcuts / 日常快捷键

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Alt+t` | Cycle bedtime countdowns: **15 → 30 → 45 → 60 min → Cancel**<br>循环切换睡前倒计时：**15 → 30 → 45 → 60 分钟 → 取消** |
| `Alt+Shift+t` | Toggle **Stop after current episode** (keeps playlist from jumping to the next episode)<br>开关「播完当前集后自动停止」（不会自动连播下一集） |
| `Ctrl+Alt+t` | Cancel the timer right away and restore your original volume<br>立即取消定时并恢复原来的音量 |

> Any shortcut can be customized visually inside `mpvhub`. / 所有快捷键都可以在 `mpvhub` 中直接改键。

## Easy Settings / 常用可调选项

Tweak everything visually right inside **`mpvhub`** — no config files to edit, and changes take effect live while watching.  
所有选项都可以在 **`mpvhub`** 中直接可视化调整，无需手动编辑配置文件，边看片边实时生效：

- **Countdown presets & default length / 快捷档位与默认时长**: Customize the quick-cycle minute list (default `15, 30, 45, 60`) and default countdown (`30` min, range `5`–`180`). / 自定义快捷循环分钟档位（默认 `15, 30, 45, 60`）与默认倒计时（`30` 分钟，可调 `5`–`180` 分钟）。
- **Gentle volume fade-out / 到期前音量渐弱**: Choose how many seconds volume fades smoothly before stopping (default `15` seconds, range `0`–`60`; `0` disables fade). / 设置到期前最后几秒平滑降低音量（默认 `15` 秒，可调 `0`–`60` 秒，设为 `0` 关闭）。
- **Action when time is up / 到期后动作**: Choose **Pause playback** (default) or **Close `mpv`** — safe in-player actions only, never system shutdown. / 可选 **暂停播放**（默认）或 **退出 `mpv`**，仅限播放器内动作，绝不关机或休眠。
- **Gentle reminders & notice style / 温和提醒与提示样式**: Toggle the 1-minute and fade-out notices (on by default), pick a highlight color, and choose English, 简体中文, or auto-follow `mpvhub`. / 开关剩余 1 分钟与渐弱提醒（默认开启），并可自选提示语言与高亮色。

---

<details>
<summary><strong>Technical Details / 技术细节（配置项键名、命令与手动安装）</strong></summary>

### Configuration / 配置项 (`~~/script-opts/sleep_timer.conf`)

All options support live hot-reload via `mp.options.read_options` without restarting `mpv`. Setting `osd_language=auto` follows `mpvhub` Studio's live `user-data/mpvhub-locale` property.

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `default_minutes` | integer (`5`–`180` min in Studio; clamped `1`–`720`) | `30` | Default duration when invoked via `mpvhub-sleep-timer-start` without arguments |
| `presets_minutes` | comma-separated positive minutes | `15,30,45,60` | Countdown steps cycled by `mpvhub-sleep-timer-cycle` |
| `fade_seconds` | integer (`0`–`60` s, step `5`) | `15` | Volume fade-out window before finishing (`0` disables fade) |
| `finish_action` | `pause` \| `quit` | `pause` | In-mpv action when timer finishes (never invokes OS power commands) |
| `show_countdown_osd` | bool (`yes` \| `no`) | `yes` | Show OSD notices at ~1 minute remaining and when fade-out starts |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | OSD language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd_color` | hex color | `#B39DDB` | OSD highlight color |

### Commands & Managed Keybindings / 命令与托管快捷键

In `mpvhub`, default bindings are managed non-destructively (per-plugin overrides live in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Notes |
| --- | --- | --- |
| `Alt+t` | `script-message mpvhub-sleep-timer-cycle` | Cycles `presets_minutes` then cancels |
| `Alt+Shift+t` | `script-message mpvhub-sleep-timer-end-of-file` | Toggles end-of-episode stop mode |
| `Ctrl+Alt+t` | `script-message mpvhub-sleep-timer-cancel` | Cancels active timer and restores saved volume |
| *(unbound)* | `script-message mpvhub-sleep-timer-status` | Shows current mode or remaining time on OSD |
| *(unbound)* | `script-message mpvhub-sleep-timer-start [minutes\|eof\|off\|cancel]` | Starts `default_minutes` (if omitted), custom minutes, `eof`, or cancels |

### Architecture & Safety Notes / 技术实现与安全说明

- Pure Lua L2 script (`scripts/sleep_timer.lua`), zero subprocesses, zero network access; provides virtual slot `slot:mpvhub.sleep-timer`.
- **In-player safety guarantee**: Only sets `pause=true` or executes `quit` inside `mpv`; never spawns shell commands or OS shutdown/sleep calls.
- **Volume & `keep-open` restoration**: Polls every `0.25s` using monotonic `mp.get_time()` (countdown) or `playtime-remaining`/`time-remaining` (end-of-episode, using `file-local-options/keep-open=always` so playlists do not advance). Automatically restores the original volume if cancelled, if you seek backward out of the fade window, when unpausing after a faded pause, on `start-file`, or on `quit`/`shutdown`.
- Publishes runtime state properties: `user-data/mpvhub-sleep-timer-mode`, `user-data/mpvhub-sleep-timer-remaining`, `user-data/mpvhub-sleep-timer-fading`, `user-data/mpvhub-sleep-timer-saved-volume`.

### Manual Installation (Standalone `mpv >= 0.37`) / 原版 mpv 手动安装

1. Copy [`scripts/sleep_timer.lua`](scripts/sleep_timer.lua) to `~~/scripts/sleep_timer.lua`.
2. Copy [`script-opts/sleep_timer.conf`](script-opts/sleep_timer.conf) to `~~/script-opts/sleep_timer.conf`.
3. Add the keybindings to `~~/input.conf`:

```ini
Alt+t script-message mpvhub-sleep-timer-cycle
Alt+Shift+t script-message mpvhub-sleep-timer-end-of-file
Ctrl+Alt+t script-message mpvhub-sleep-timer-cancel
# Optional commands:
# Alt+i script-message mpvhub-sleep-timer-status
# Alt+y script-message mpvhub-sleep-timer-start 45
```

### License / 许可证

[MIT License](LICENSE)

</details>
