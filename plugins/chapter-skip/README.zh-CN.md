# 片头片尾自动跳过（`mpvhub/chapter-skip`）

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

自动识别并跳过番剧与影片中的片头、片尾、演职员表及赞助章节，并支持一键撤销回到原位置。

## 核心特性

- **自动跳过与仅提示双模式**：默认采用自动跳过模式（`auto`），每个匹配章节自动跳过一次；也可切换为仅提示模式（`notify`），仅在屏幕弹出提示，由你决定是否按 `Alt+Shift+k` 手动跳过。
- **一键撤销回跳**：临时想听一遍 OP 或 ED？按下 `Alt+u` 即可立刻跳回刚刚被跳过章节的起始位置。
- **末尾章节自动连播下一集**：当匹配的片尾或演职员表章节一直持续到文件末尾（或手动跳过最后一个章节）时，自动平滑切换到播放列表中的下一项。
- **单章节时长安全上限**：绝不自动跳过时长超过 `max_duration_sec`（默认 `240` 秒）的章节，防止正片内容或标注有误的长章节被误跳过。
- **可自定义 Lua 匹配规则且零插件冲突**：开箱即内置常见 `opening`、`OP`、`ED`、`ending`、`credits`、`sponsor`、`preview` 与 `recap` 标题匹配规则，支持自定义不区分大小写的 Lua 匹配表达式；声明独立虚拟槽位（`slot:mpvhub.chapter-skip`），可与在线 SponsorBlock 类插件共存而互不冲突。
- **100% 本地检测、隐私安全**：仅检查视频文件内嵌的章节标题，不发起任何联网请求；可选的 `sync_api_token` 受 `0600` 文件权限与只写密钥语义保护。

## 环境要求

- 原版 **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`**（推荐，用于一键安装、控制中心可视化调参、托管快捷键以及屏幕提示语言实时同步；也可脱离 `mpvhub` 单独用于原版 `mpv`）

## 安装方式

- **插件商店（推荐）**：打开 **`mpvhub` 控制中心**，搜索 **片头片尾自动跳过** 并点击 **安装**。该插件也已内置在 **mpvhub 官方精选开箱套装** 与 **二次元追番全家桶** 精选套装中。
- **命令行（CLI）**：
  ```bash
  mpvhub install mpvhub/chapter-skip
  ```

如需在未安装 `mpvhub` 的独立原版 `mpv` 中手动部署，请展开下方 **技术细节与手动安装**。

## 快捷键与使用方式

| 默认快捷键 | 功能说明 |
| --- | --- |
| `Alt+k` | 开启或关闭章节自动跳过 |
| `Alt+Shift+k` | 立即跳过当前章节（若为最后一个章节则自动切到播放列表下一项） |
| `Alt+u` | 撤销上次章节跳过，返回该章节起始位置 |

> 所有快捷键均可在 **`mpvhub` 控制中心**内可视化自定义，无需手动编辑 `input.conf`。

## 配置选项

所有配置项均可在 **`mpvhub` 控制中心**中可视化调整（观影过程中即时生效），也可直接编辑 `~~/script-opts/chapter_skip.conf`：

| 选项键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `enabled` | `yes` \| `no` | `yes` | 默认启用章节自动跳过。 |
| `skip_mode` | `auto` \| `notify` | `auto` | `auto` 为自动跳过匹配章节；`notify` 为仅在屏幕显示 OSD 提示。 |
| `max_duration_sec` | `30`–`600` 秒（步进 `10`） | `240` | 超过该秒数的章节不会被自动跳过。 |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | 屏幕提示（OSD）语言（`auto` 通过 `user-data/mpvhub-locale` 实时跟随 `mpvhub` 界面语言，或固定为简体中文 `zh-CN` / 英文 `en`）。 |
| `osd_color` | 十六进制颜色值 | `#FFB74D` | 屏幕状态提示文字的十六进制高亮色。 |
| `custom_patterns` | 字符串 | `opening,^op$,^op%s,^ed$,^ed%s,ending,credits,sponsor,preview,recap` | 以英文逗号（或分号）分隔的不区分大小写 Lua 模式表达式，用于匹配章节标题。 |
| `sync_api_token` | 只写密钥 | *（空）* | 可选规则同步 API 密钥，强制 `0600` 权限落盘；即便离线或 `--local` 本地安装也持续受只写保护。 |

<details>
<summary><strong>技术细节与手动安装</strong></summary>

### 架构与运行时说明

- 面向原版 `mpv >= 0.37` 的纯 Lua L2 脚本（`scripts/chapter_skip.lua`），完整示范清单 `optionsSchema`（覆盖 `bool`、`select`、`range`、`color`、`string`、`secret`），支持经由 `mp.options.read_options` 热重载 `script-opts` 以及 `user-data/mpvhub-locale` 实时语言同步。
- 声明 `provides: ["slot:mpvhub.chapter-skip"]`，因此不会与 `slot:sponsor-skip` 或在线 SponsorBlock 插件冲突。
- 按文件记录已跳过与已提示的章节索引（在 `start-file` 时干净重置），通过 `pcall` 安全执行模式匹配，在 OSD 输出前对章节标题中的 ASS 控制字符进行转义；当片尾章节距离文件总时长不足 `0.5s` 时触发 `playlist-next weak`。
- `sync_api_token` 使用清单 `type: secret`，即使在离线状态或 `--local` 安装后仍由 `LockedPackage.OptionsSchema` 强制执行，写入 `0600` 文件权限，遵循三态只写语义与 CAS 409 `secretsRedacted` 保护。
- 对外发布运行时状态属性：`user-data/mpvhub-chapter-skip-enabled`、`user-data/mpvhub-chapter-skip-mode` 与 `user-data/mpvhub-chapter-skip-last`。

### 托管快捷键与脚本消息

| 默认快捷键 | 命令 |
| --- | --- |
| `Alt+k` | `script-message mpvhub-chapter-skip-toggle` |
| `Alt+Shift+k` | `script-message mpvhub-chapter-skip-now` |
| `Alt+u` | `script-message mpvhub-chapter-skip-undo` |

### 手动安装（独立原版 `mpv >= 0.37`）

1. 将 [`scripts/chapter_skip.lua`](scripts/chapter_skip.lua) 复制到 `~~/scripts/chapter_skip.lua`（Linux/macOS 为 `~/.config/mpv/scripts/`，Windows 为 `%APPDATA%\mpv\scripts\`）。
2. 可选：将 [`script-opts/chapter_skip.conf`](script-opts/chapter_skip.conf) 复制到 `~~/script-opts/chapter_skip.conf`。
3. 在 `~~/input.conf` 中添加以下键位绑定：

```ini
Alt+k script-message mpvhub-chapter-skip-toggle
Alt+Shift+k script-message mpvhub-chapter-skip-now
Alt+u script-message mpvhub-chapter-skip-undo
```

</details>

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。洁净室实现，灵感源自 `dyphire/chapterskip`。
