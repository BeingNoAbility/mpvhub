# Language Listening Assistant / 外语精听学习助手 (`mpvhub/sub-pause`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Turn any subtitled video into a language-learning tool. It automatically pauses after each line so you can repeat aloud, lets you replay the current or previous sentence with one tap, and offers a blind-listening mode that hides subtitles until you briefly peek.

把任何带字幕的视频变成外语精听与影子跟读练习工具：支持每句字幕结束自动暂停、一键复读当前或上一句台词，还可以在「盲听模式」下先隐藏字幕、听不清时临时偷看几秒。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** (no manual setup needed; also included in the **Language Listening & Shadowing** Starter Pack).

在 **`mpvhub` 插件商店** 中一键安装即可直接使用，无需手动配置（也已内置在「外语精听与跟读」一键套装中）。

## How to Use / 日常怎么用

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Alt+n` | Turn automatic pause on each subtitle line on or off / 开启或关闭「每句字幕自动暂停」 |
| `Alt+Shift+n` | Continue playing to the next subtitle line / 继续播放到下一句字幕 |
| `Alt+p` | Replay the current or previous sentence / 一键复读当前或上一句台词 |
| `Alt+h` | Turn blind-listening mode on or off (hide or show subtitles) / 开启或关闭盲听模式（隐藏或恢复字幕） |
| `Alt+Shift+h` | Peek at hidden subtitles for a couple of seconds / 盲听时临时偷看几秒字幕 |

## Easy Settings & Privacy Notes / 常用设置与隐私说明

Tweak any option visually inside **`mpvhub`** without editing config files — changes take effect immediately while playing:
在 **`mpvhub`** 中可直接可视化调节以下设置，无需手改配置文件，改完立即生效：

- **Auto-pause on startup / 开播自动开启逐句暂停**：Choose whether line-by-line pausing starts enabled automatically (off by default).
- **Pause timing / 暂停时机**：Pause when a line finishes (default) or right when a new line appears.
- **Ignore quick flashes / 忽略极短字幕**：Skip auto-pausing on very brief subtitles (under 0.25 seconds by default).
- **Blind-listening & peek length / 盲听与偷看时长**：Optionally start with subtitles hidden, and choose how many seconds peeking shows them (2.5 seconds by default).
- **Replay lead-in / 复读微调提前量**：Jump slightly before the start of a line so the first word is never clipped.
- **On-screen prompts / 屏幕提示外观**：Customize highlight color and language (follows your `mpvhub` language automatically).
- **Privacy / 隐私说明**：Runs 100% locally inside `mpv` with zero internet access and zero background processes.

---

<details>
<summary><strong>Technical Details / 技术细节（配置项、协议架构、手动安装与构建）</strong></summary>

### Architecture / 协议与架构

- **Tier / Runtime**: L1 clean-room MuJS (`.js`) script for vanilla `mpv >= 0.37` (zero external dependencies, zero `optionsSchema` needed — `mpvhub` discovers `mp.options.read_options` keys automatically and preserves preexisting user values).
- **Live Sync**: Watches `user-data/mpvhub-locale` for automatic language switching and listens to `script-message mpvhub-script-opts-updated` to apply non-secret `script-opts` changes live without restarting `mpv`.

### Managed Shortcuts & Script Messages / 托管按键与消息命令

| Default Key | Command |
| --- | --- |
| `Alt+n` | `script-message mpvhub-sub-pause-toggle` |
| `Alt+Shift+n` | `script-message mpvhub-sub-pause-resume` |
| `Alt+p` | `script-message mpvhub-sub-pause-replay` |
| `Alt+h` | `script-message mpvhub-sub-pause-blind-toggle` |
| `Alt+Shift+h` | `script-message mpvhub-sub-pause-peek` |

### Configuration / 配置文件 (`~~/script-opts/sub_pause.conf`)

| Option Key | Default | Description |
| --- | --- | --- |
| `auto-pause` | `no` | Enable automatic pause at subtitle boundaries on startup |
| `pause-mode` | `end` | `end` (pause when a line ends) or `start` (pause when a new line appears) |
| `min-duration` | `0.25` | Minimum subtitle duration (seconds) before auto-pause triggers |
| `osd-language` | `auto` | `auto` (follows `mpvhub`), `zh-CN`, or `en` |
| `osd-color` | `#5FA8FF` | Hex accent color for OSD messages |
| `blind-mode` | `no` | Hide subtitles on startup while keeping line tracking active |
| `peek-duration` | `2.5` | Seconds to temporarily show subtitles on peek (capped at `30`) |
| `replay-padding` | `0.05` | Lead-in seconds before line start when replaying |
| `toggle-key` | *(empty)* | Optional direct key override (leave empty to use managed `inputBindings`) |
| `resume-key` | *(empty)* | Optional direct resume key override |
| `replay-key` | *(empty)* | Optional direct replay key override |
| `peek-key` | *(empty)* | Optional direct peek key override |

### Manual Installation / 手动安装

1. Copy `plugins/sub-pause/scripts/sub_pause.js` to `~/.config/mpv/scripts/` (Linux/macOS) or `%APPDATA%\mpv\scripts\` (Windows).
2. Optionally copy `plugins/sub-pause/script-opts/sub_pause.conf` to `~~/script-opts/sub_pause.conf`.
3. Add the `input.conf` bindings from the table above (or fill in `toggle-key` / `resume-key` / `replay-key` / `peek-key`).

### License / 开源许可

MIT License (see [LICENSE](LICENSE)). Clean-room implementation inspired by `benjamin-v/sub-pause`.

</details>
