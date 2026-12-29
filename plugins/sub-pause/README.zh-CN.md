# 外语精听学习助手 (`mpvhub/sub-pause`)

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

支持每句字幕自动暂停、一键复读台词，以及盲听隐藏字幕与临时偷看字幕。

## 功能特性

- **逐句字幕自动暂停**：可在每句字幕结束时自动暂停（`pause-mode=end`，默认），或在新字幕刚出现时自动暂停（`pause-mode=start`），把任何带字幕的视频变成影子跟读与精听练习素材。
- **无缝连贯字幕精准复读上一句**：当两句字幕紧挨出现毫无间隔、且在第 1 句结尾（恰好第 2 句刚出现时）触发自动暂停时，按复读键（`Alt+p`）会精准重播刚播完的**第 1 句**，而不是跳去播放第 2 句。支持配置前置提前量（`replay-padding`，默认 `0.05s`），防止开头音节被吞。
- **极短闪现字幕过滤**：基于真实媒体播放时间（`playback-time` / `time-pos`）而非系统挂钟时间计算字幕时长，即便你在句中手动暂停，也能可靠跳过短于 `min-duration`（默认 `0.25s`）的闪现字幕。
- **盲听模式与定时偷看**：按 `Alt+h` 隐藏字幕的同时继续保持字幕边界追踪与自动暂停生效；听不清时轻按偷看键（`Alt+Shift+h`）即可临时显示字幕（默认 `2.5s`，最长 `30s`），时间到后自动再次隐藏。
- **零依赖原生 MuJS 脚本**：100% 运行在 `mpv` 本地，无外部依赖、无网络访问。在 `mpvhub` 中，插件选项通过 `mp.options.read_options` 自动发现（完整保留用户已有配置），并通过 `mpvhub-script-opts-updated` 实时热重载生效。

## 运行环境

- 原版 **`mpv >= 0.37.0`**（需包含内置 MuJS JavaScript 支持）。
- **`mpvhub >= 0.2.0`**，用于插件商店一键安装、可视化调参与托管快捷键管理。

## 安装方式

### mpvhub 插件商店（推荐）

打开 **`mpvhub` Studio**，搜索 **外语精听学习助手**（`Language Listening Assistant`）并点击**安装**。该插件也包含在 **mpvhub 官方精选开箱套装** 与 **外语精听与影子跟读** 开箱套装中。

### mpvhub 命令行

```bash
mpvhub install mpvhub/sub-pause
```

### 手动安装（独立原版 `mpv`）

1. 将 [`scripts/sub_pause.js`](scripts/sub_pause.js) 复制到 `~/.config/mpv/scripts/sub_pause.js`（Linux/macOS）或 `%APPDATA%\mpv\scripts\sub_pause.js`（Windows）。
2. 按需将 [`script-opts/sub_pause.conf`](script-opts/sub_pause.conf) 复制到 `~~/script-opts/sub_pause.conf`。
3. 在 `~~/input.conf` 中添加以下按键绑定（或在 `sub_pause.conf` 中配置 `toggle-key` / `resume-key` / `replay-key` / `peek-key`）：

```ini
Alt+n script-message mpvhub-sub-pause-toggle
Alt+Shift+n script-message mpvhub-sub-pause-resume
Alt+p script-message mpvhub-sub-pause-replay
Alt+h script-message mpvhub-sub-pause-blind-toggle
Alt+Shift+h script-message mpvhub-sub-pause-peek
```

## 快捷键与使用说明

在 `mpvhub` 中，默认快捷键采用非侵入式托管，可在 Studio 中可视化改键（自定义按键保存在 `~~/.mpvhub/keybindings.json`）。

| 默认快捷键 | 命令 | 功能说明 |
| --- | --- | --- |
| `Alt+n` | `script-message mpvhub-sub-pause-toggle` | 开启或关闭每句字幕边界自动暂停 |
| `Alt+Shift+n` | `script-message mpvhub-sub-pause-resume` | 继续播放至下一句字幕 |
| `Alt+p` | `script-message mpvhub-sub-pause-replay` | 复读当前句或刚结束的上一句台词 |
| `Alt+h` | `script-message mpvhub-sub-pause-blind-toggle` | 开启或关闭盲听模式（隐藏或显示字幕） |
| `Alt+Shift+h` | `script-message mpvhub-sub-pause-peek` | 盲听时临时显示字幕，持续 `peek-duration` 秒后自动隐藏 |

## 配置说明

可在 **`mpvhub` Studio** 中可视化调整任意选项（通过 `script-message mpvhub-script-opts-updated` 实时生效，无需重启 `mpv`），也可直接编辑 `~~/script-opts/sub_pause.conf`：

| 选项键名 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `auto-pause` | 布尔值（`yes` \| `no`） | `no` | 启动时自动开启字幕边界暂停 |
| `pause-mode` | `end` \| `start` | `end` | 在字幕结束时暂停（`end`）或在新字幕出现时暂停（`start`） |
| `min-duration` | 数值（秒） | `0.25` | `end` 模式下触发自动暂停所需的最小字幕播放时长 |
| `osd-language` | `auto` \| `zh-CN` \| `en` | `auto` | 屏幕提示语言（`auto` 实时跟随 `user-data/mpvhub-locale`） |
| `osd-color` | 十六进制颜色值 | `#5FA8FF` | 屏幕 OSD 提示高亮色 |
| `blind-mode` | 布尔值（`yes` \| `no`） | `no` | 启动时默认隐藏字幕，同时保持字幕边界追踪激活 |
| `peek-duration` | 数值（秒，最大 `30`） | `2.5` | 按偷看键临时显示字幕的持续秒数 |
| `replay-padding` | 数值（秒） | `0.05` | 复读台词时在字幕起点前额外提前的缓冲秒数 |
| `toggle-key` | 字符串 | *（留空）* | 可选直绑开关快捷键覆盖（使用托管 `inputBindings` 时保持留空） |
| `resume-key` | 字符串 | *（留空）* | 可选直绑继续播放快捷键覆盖 |
| `replay-key` | 字符串 | *（留空）* | 可选直绑复读快捷键覆盖 |
| `peek-key` | 字符串 | *（留空）* | 可选直绑临时偷看快捷键覆盖 |

### 运行时属性

实时发布运行时属性：`user-data/mpvhub-sub-pause-enabled`、`user-data/mpvhub-sub-pause-mode`、`user-data/mpvhub-sub-pause-blind`、`user-data/mpvhub-sub-pause-peeking`、`user-data/mpvhub-sub-pause-last-trigger` 与 `user-data/mpvhub-sub-pause-last-replay`。

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。洁净室实现，灵感源自 `benjamin-v/sub-pause`。
