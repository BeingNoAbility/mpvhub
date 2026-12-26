# Chapter Auto-Skip / 片头片尾自动跳过 (`mpvhub/chapter-skip`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Automatically skips opening themes, endings, credits, recaps, previews, and sponsor segments in videos with chapter markers (such as MKV anime and TV episodes). If it ever skips a scene you wanted to watch, one tap jumps right back to where it started.

自动识别带章节标记的视频（如 MKV 番剧与剧集）中的片头、片尾、演职员表、前情提要与下集预告并自动跳过；如果哪一集你想看片头或片尾，按一下撤销键就能立刻退回原位置。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** (also included in the **mpvhub Official Essentials** and **Anime 4K + Danmaku** Starter Packs).

在 **`mpvhub` 插件商店** 中一键安装即可生效（也已内置在「官方精选基础包」与「追番 4K + 弹幕」套装中）。

## How to Use / 日常怎么用

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Alt+k` | Turn chapter auto-skip on or off / 开启或关闭章节自动跳过 |
| `Alt+Shift+k` | Skip the current chapter immediately / 立即跳过当前章节 |
| `Alt+u` | Undo the last skip and jump back to that chapter's start / 撤销上次跳过，退回刚才的章节起点 |

> When an ending chapter runs right to the end of an episode, auto-skip moves cleanly to the next file in your playlist. It also works alongside online sponsor-skipping plugins without conflict.
>
> 当片尾章节一直延续到本集结尾时，会自动切到播放列表的下一集；并且与在线赞助跳过类插件和平共存、互不冲突。

## Easy Settings & Privacy Notes / 常用设置与隐私说明

Adjust everything visually inside **`mpvhub`** without editing config files — updates apply right away while watching:
在 **`mpvhub`** 中可直接可视化调整以下设置，无需手动改配置，改完即时生效：

- **Master switch / 总开关**：Enable or pause automatic skipping by default (on by default).
- **Skip or notify only / 自动跳过或仅提醒**：Skip matching chapters automatically (default), or only show an on-screen prompt so you can decide whether to press `Alt+Shift+k`.
- **Safety duration cap / 最长章节保护**：Chapters longer than your limit (4 minutes by default, adjustable from 30 seconds to 10 minutes) are never skipped by mistake.
- **Custom chapter keywords / 自定义章节匹配规则**：Add or edit the chapter title words you want to skip (comes ready for common opening, ending, credits, sponsor, preview, and recap titles).
- **On-screen prompts / 屏幕提示外观**：Customize highlight color and language (follows `mpvhub` automatically).
- **Privacy / 隐私说明**：Reads only the chapter names embedded inside your video file — 100% local with zero internet requests. Any optional sync token you enter is saved privately on your computer with restricted file permissions and is never shown back in plain text.

---

<details>
<summary><strong>Technical Details / 技术细节（配置项、协议架构、手动安装与构建）</strong></summary>

### Architecture / 协议与架构

- **Tier / Runtime**: L2 clean-room Lua plugin for vanilla `mpv >= 0.37` with full manifest `optionsSchema` (`bool`, `select`, `range`, `color`, `string`, `secret` + `l10n["zh-CN"]`), live `script-opts` hot-push from `mpvhub` Studio, and `user-data/mpvhub-locale` sync.
- **Virtual Slot**: Declares `provides: ["slot:mpvhub.chapter-skip"]` (custom namespace, so it never collides with `slot:sponsor-skip` / YouTube SponsorBlock plugins).
- **Secret Protection**: `sync_api_token` uses `type: secret` — enforced via `LockedPackage.OptionsSchema` even offline or after `--local` install, written with `0600` file permissions, write-only 3-state semantics, and CAS 409 `secretsRedacted` protection.

### Managed Shortcuts & Script Messages / 托管按键与消息命令

| Default Key | Command |
| --- | --- |
| `Alt+k` | `script-message mpvhub-chapter-skip-toggle` |
| `Alt+Shift+k` | `script-message mpvhub-chapter-skip-now` |
| `Alt+u` | `script-message mpvhub-chapter-skip-undo` |

### Configuration / 配置文件 (`~~/script-opts/chapter_skip.conf`)

| Option Key | Default | Description |
| --- | --- | --- |
| `enabled` | `yes` | Enable chapter auto-skip |
| `skip_mode` | `auto` | `auto` (skip automatically) or `notify` (show OSD notice only) |
| `max_duration_sec` | `240` | Maximum chapter length in seconds eligible for auto-skip (range `30`–`600`, step `10`) |
| `osd_language` | `auto` | `auto` (follows `mpvhub`), `zh-CN`, or `en` |
| `osd_color` | `#FFB74D` | Hex accent color for OSD messages |
| `custom_patterns` | `opening,^op$,^op%s,^ed$,^ed%s,ending,credits,sponsor,preview,recap` | Comma/semicolon-separated case-insensitive Lua patterns |
| `sync_api_token` | *(empty)* | Optional write-only secret (`0600`) |

### Manual Installation / 手动安装

1. Copy `plugins/chapter-skip/scripts/chapter_skip.lua` to `~/.config/mpv/scripts/` (Linux/macOS) or `%APPDATA%\mpv\scripts\` (Windows).
2. Optionally copy `plugins/chapter-skip/script-opts/chapter_skip.conf` to `~~/script-opts/chapter_skip.conf`.
3. Add the `input.conf` bindings from the table above.

### License / 开源许可

MIT License (see [LICENSE](LICENSE)). Clean-room implementation inspired by `dyphire/chapterskip`.

</details>
