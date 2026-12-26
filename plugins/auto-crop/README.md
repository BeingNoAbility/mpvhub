# Auto Black-Bar Crop / 超宽屏自动去黑边 (`mpvhub/auto-crop`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Watching widescreen movies on an ultrawide monitor often leaves thick black bars baked around the picture. One keystroke scans and trims away those top, bottom, or side black bars cleanly (with built-in protection so dark scenes aren't cut by mistake), and **one keystroke immediately restores your original, untouched picture**.

在 21:9 带鱼屏或超宽屏上看硬压黑边的电影，画面常常被四周黑边挤在中间。按一下快捷键即可自动识别并裁掉多余的上下或左右黑边（自带暗场防误裁保护），**再按一次立刻无损还原原始画面**。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** by searching **Auto Black-Bar Crop** (`超宽屏自动去黑边`), or get it bundled in the **Cinema HDR** Starter Pack.

在 **`mpvhub` 插件商店** 搜索 **超宽屏自动去黑边** 一键安装，或直接选用 **电影原盘 HDR 影院** 套装自动带入。

## Everyday Shortcuts / 日常快捷键

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Alt+c` | Scan and crop black bars; press again to restore the original picture (or cancel a scan in progress)<br>扫描并去除黑边；再按一次立即还原原画面（扫描中按下可取消） |
| `Alt+Shift+c` | Immediately restore the original, uncropped picture<br>立即还原原始完整画面 |

> Any shortcut can be customized visually inside `mpvhub`. / 所有快捷键都可以在 `mpvhub` 中直接改键。

## Easy Settings / 常用可调选项

Tweak everything visually right inside **`mpvhub`** — no config files to edit, and changes take effect live while watching.  
所有选项都可以在 **`mpvhub`** 中直接可视化调整，无需手动编辑配置文件，边看片边实时生效：

- **Auto-scan on start / 开播自动检测**: Keep manual one-key scanning (default) or scan automatically after a new video opens, with a startup delay (default `1` second) to skip dark title cards. / 默认手动一键扫描；也可开启开播自动检测，并设置延迟（默认 `1` 秒）避开片头黑屏。
- **Scan length & black sensitivity / 扫描时长与黑边敏感度**: Adjust sampling duration (default `1.5` seconds) and black threshold — raise for grayish bars, lower to protect dark scenes. / 调节采样时长（默认 `1.5` 秒）与黑边亮度阈值，兼顾偏灰黑边与暗场细节。
- **Dark-scene safety limits / 暗场防误裁保护**: Tune minimum bar size (default `2%`), maximum safe crop limit (default `40%`), and pixel alignment (`2 / 4 / 8 / 16 px`). / 自定义最小触发黑边比例（默认 `2%`）、最大安全裁切上限（默认 `40%`）与像素对齐。
- **Auto-reset & screen notice / 换片还原与提示样式**: Reset automatically when switching videos (on by default), plus pick the notice language and highlight color. / 切换影片自动还原原画面（默认开启），并可自定义提示语言与高亮色。

---

<details>
<summary><strong>Technical Details / 技术细节（配置项键名、命令与手动安装）</strong></summary>

### Configuration / 配置项 (`~~/script-opts/auto_crop.conf`)

All options support live hot-reload via `mp.options.read_options` without restarting `mpv`. Setting `osd_language=auto` follows `mpvhub` Studio's live `user-data/mpvhub-locale` property.

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `auto_detect` | bool (`yes` \| `no`) | `no` | Automatically scan for black bars after `file-loaded` |
| `detect_seconds` | number (`0.5`–`5` s in Studio; clamped `0.3`–`10.0`) | `1.5` | Duration to sample frames before removing the detect filter |
| `detect_delay_sec` | number (`0`–`10` s in Studio; clamped `0`–`15.0`) | `1.0` | Startup delay before automatic scanning begins |
| `black_limit` | integer (`8`–`48` in Studio; clamped `1`–`128`) | `24` | Luminance ceiling passed to `cropdetect=limit=...` |
| `round_pixels` | `2` \| `4` \| `8` \| `16` | `2` | Pixel multiple alignment for cropped width/height |
| `min_crop_percent` | number (`1`–`15`% in Studio; clamped `0.5`–`30`) | `2` | Ignore borders narrower than this % of frame width/height |
| `max_crop_percent` | number (`15`–`55`% in Studio; clamped `10`–`75`) | `40` | Abort crop if either axis would lose more than this % |
| `reset_on_file_change` | bool (`yes` \| `no`) | `yes` | Clear applied `video-crop` automatically on `start-file` |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | OSD language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd_color` | hex color | `#64B5F6` | OSD highlight color |

### Commands & Managed Keybindings / 命令与托管快捷键

In `mpvhub`, default bindings are managed non-destructively (per-plugin overrides live in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Notes |
| --- | --- | --- |
| `Alt+c` | `script-message mpvhub-auto-crop-toggle` | Toggles scan/crop/restore; cancels scan if pressed while scanning |
| `Alt+Shift+c` | `script-message mpvhub-auto-crop-reset` | Restores prior/uncropped `video-crop` |
| *(unbound)* | `script-message mpvhub-auto-crop-scan` | Forces a fresh black-bar scan even when already cropped |

### Architecture & Filter Notes / 技术实现与滤镜说明

- Pure Lua L2 script (`scripts/auto_crop.lua`), zero subprocesses, zero network access; provides virtual slot `slot:mpvhub.auto-crop`.
- **Dedicated temporary filter (`@mpvhub_auto_crop_detect`)**: Adds `@mpvhub_auto_crop_detect:lavfi=[cropdetect=limit=<black_limit>:round=<round_pixels>:reset=0]` via `vf add`, samples `vf-metadata/mpvhub_auto_crop_detect` every `0.15s` to compute the union bounding box across frames, and removes `@mpvhub_auto_crop_detect` immediately via `vf remove` on completion, cancel, `end-file`, or `shutdown` — zero lingering performance cost and never modifies your existing `vf` chain.
- Applies lossless VO-level `video-crop` (`WxH+X+Y`), remembers any prior `video-crop` value to restore cleanly, and skips audio-only files and embedded `albumart`.
- Publishes runtime state properties: `user-data/mpvhub-auto-crop-state`, `user-data/mpvhub-auto-crop-geometry`.

### Manual Installation (Standalone `mpv >= 0.37`) / 原版 mpv 手动安装

1. Copy [`scripts/auto_crop.lua`](scripts/auto_crop.lua) to `~~/scripts/auto_crop.lua`.
2. Copy [`script-opts/auto_crop.conf`](script-opts/auto_crop.conf) to `~~/script-opts/auto_crop.conf`.
3. Add the keybindings to `~~/input.conf`:

```ini
Alt+c script-message mpvhub-auto-crop-toggle
Alt+Shift+c script-message mpvhub-auto-crop-reset
# Optional force-rescan key:
# Ctrl+Alt+c script-message mpvhub-auto-crop-scan
```

### License / 许可证

[MIT License](LICENSE)

</details>
