# Hold to Fast-Forward / 长按倍速播放 (`mpvhub/hold-speed`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Want to breeze through a slow recap or filler scene without fiddling with speed keys? Press and hold a shortcut to fast-forward at `2×` (or up to `4×`), then simply let go to snap right back to your previous speed — just like modern streaming apps.

追剧刷番想快速略过铺垫或片头，又不想反复按加减速？按住快捷键即可临时开启 `2×`（最高 `4×`）倍速快进，松手瞬间回到原来的播放速度，手感就像主流视频 App 一样顺手。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** by searching **Hold to Fast-Forward** (`长按倍速播放`), or get it bundled in the **mpvhub Official Essentials**, **Minimal Modern**, **Anime 4K + Danmaku**, or **Language Listening & Shadowing** Starter Packs.

在 **`mpvhub` 插件商店** 搜索 **长按倍速播放** 一键安装，或直接选用 **mpvhub 官方精选开箱套装**、**极简现代**、**二次元追番全家桶**、**外语精听与影子跟读** 套装自动带入。

## Everyday Shortcuts / 日常快捷键

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Alt+RIGHT` *(hold / 长按)* | Fast-forward while held (default `2×`); let go to snap right back to your previous speed<br>按住临时倍速快进（默认 `2×`），松手瞬间恢复原倍速 |
| `Alt+Shift+RIGHT` | Cycle your hold speed through `1.5× → 2.0× → 2.5× → 3.0×`<br>循环切换长按倍速档位（`1.5× → 2.0× → 2.5× → 3.0×`） |

> Any shortcut can be customized visually inside `mpvhub`. / 所有快捷键都可以在 `mpvhub` 中直接改键。

## Easy Settings / 常用可调选项

Tweak everything visually right inside **`mpvhub`** — no config files to edit, and changes take effect live while watching.  
所有选项都可以在 **`mpvhub`** 中直接可视化调整，无需手动编辑配置文件，边看片边实时生效：

- **Fast-forward speed & quick list / 快进倍率与循环档位**: Pick your default hold speed (`1.25×`–`4×`, default `2×`) and customize the cycle list. / 自定义默认长按倍速（`1.25×`–`4×`，默认 `2×`）与循环档位。
- **Hold sensitivity / 长按判定时长**: Adjust how long to hold before fast-forward kicks in (default `180 ms`, or `0` for instant speed-up). / 调整按住多久后触发倍速（默认 `180 ms`，设为 `0` 按下即生效）。
- **Quick-tap action / 短按顺手动作**: Choose what a quick tap does — nothing (default), skip ahead 5 seconds, or play/pause. / 可选短按轻点时的动作：无动作（默认）、快进 5 秒或播放/暂停。
- **On-screen indicator / 屏幕提示样式**: Toggle the speed badge, pick a highlight color, and choose English, 简体中文, or auto-follow `mpvhub`. / 开关倍速提示条、自选高亮颜色，或切换中英文/自动跟随 `mpvhub`。

---

<details>
<summary><strong>Technical Details / 技术细节（配置项键名、命令与手动安装）</strong></summary>

### Configuration / 配置项 (`~~/script-opts/hold_speed.conf`)

All options support live hot-reload via `mp.options.read_options` without restarting `mpv`. Setting `osd_language=auto` follows `mpvhub` Studio's live `user-data/mpvhub-locale` property.

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `hold_speed` | number (`1.25`–`4.0`, step `0.25`) | `2.0` | Temporary playback speed while holding the trigger key |
| `cycle_speeds` | comma-separated speeds (`1.25`–`4.0`) | `1.5,2.0,2.5,3.0` | Sorted speed presets cycled by `mpvhub-hold-speed-cycle` |
| `hold_threshold_ms` | integer (`0`–`600` in Studio; clamped `0`–`2000` ms) | `180` | Hold delay before activating boost (`0` = immediate) |
| `short_press_action` | `none` \| `seek_forward` \| `toggle_pause` | `none` | Action executed when released before `hold_threshold_ms` |
| `show_osd` | bool (`yes` \| `no`) | `yes` | Show colored OSD speed badge while boosting or cycling |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | OSD language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd_color` | hex color | `#F59E0B` | OSD highlight color |

### Commands & Managed Keybindings / 命令与托管快捷键

In `mpvhub`, default bindings are managed non-destructively (per-plugin overrides live in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Notes |
| --- | --- | --- |
| `Alt+RIGHT` | `script-binding hold_speed/hold` | `mode: hold` managed binding; backed by `{ complex = true }` key handler (`down`/`up` events) |
| `Alt+Shift+RIGHT` | `script-message mpvhub-hold-speed-cycle` | Cycles through `cycle_speeds` presets |
| *(unbound)* | `script-message mpvhub-hold-speed-toggle` | Optional latched fast-forward toggle for one-handed use (pressing the hold key also unlatches) |

### Architecture & Runtime Notes / 技术实现说明

- Pure Lua L2 script (`scripts/hold_speed.lua`), zero subprocesses, zero network access.
- Restores the exact previous `speed` on release or `end-file`, and updates live speed immediately if `hold_speed` changes during an active boost.
- Publishes runtime state properties: `user-data/mpvhub-hold-speed-active`, `user-data/mpvhub-hold-speed-rate`, `user-data/mpvhub-hold-speed-orig`.

### Manual Installation (Standalone `mpv >= 0.37`) / 原版 mpv 手动安装

1. Copy [`scripts/hold_speed.lua`](scripts/hold_speed.lua) to `~~/scripts/hold_speed.lua`.
2. Copy [`script-opts/hold_speed.conf`](script-opts/hold_speed.conf) to `~~/script-opts/hold_speed.conf`.
3. Add the keybindings to `~~/input.conf`:

```ini
Alt+RIGHT script-binding hold_speed/hold
Alt+Shift+RIGHT script-message mpvhub-hold-speed-cycle
# Optional one-handed latched toggle:
# Alt+g script-message mpvhub-hold-speed-toggle
```

### License / 许可证

[MIT License](LICENSE)

</details>
