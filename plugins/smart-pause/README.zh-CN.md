# 最小化自动暂停 (`mpvhub/smart-pause`)

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

窗口最小化时自动暂停视频播放、还原窗口后无缝续播，同时绝不打断纯音频听歌。

## 功能特性

- **自动暂停与无缝续播**：将 `mpv` 窗口最小化时自动暂停视频，恢复窗口时自动续播，并带有可配置的短暂缓冲延迟（默认 `150 ms`），避免窗口还原动画期间漏看画面。
- **严格尊重手动暂停**：内置暂停归属状态机——只要你手动暂停或恢复播放，插件会立即清除自动暂停标记，绝不违背你的操作意图误恢复画面。
- **可选窗口失焦自动暂停**：支持切换到其他应用窗口时自动暂停（默认关闭 `pause_on_unfocus=no`，多显示器观影建议保持关闭），且仅在启用时才监听 `focused` 属性。
- **纯音频与专辑封面保护**：在默认的 `video_only=yes` 下，会检测当前是否处于真实非 `albumart` 视频轨，因此听音乐或播客（即便音频内嵌了封面图）都会保持连续播放不被打断。
- **轻量且 100% 本地运行**：纯 Lua 脚本，支持选项实时热重载与 `mpvhub` 界面语言实时同步，无子进程、无网络访问。

## 运行环境

- 原版 **`mpv >= 0.37.0`**。
- **`mpvhub >= 0.2.0`**，用于插件商店一键安装、可视化调参与托管快捷键管理。

## 安装方式

### mpvhub 插件商店（推荐）

打开 **`mpvhub` Studio**，搜索 **最小化自动暂停**（`Smart Pause on Minimize`）并点击**安装**。该插件也包含在 **极简现代**、**深夜寝室 / 躺床伴侣** 与 **轻薄本低功耗省电** 开箱套装中。

### mpvhub 命令行

```bash
mpvhub install mpvhub/smart-pause
```

### 手动安装（独立原版 `mpv`）

1. 将 [`scripts/smart_pause.lua`](scripts/smart_pause.lua) 复制到 `~~/scripts/smart_pause.lua`。
2. 将 [`script-opts/smart_pause.conf`](script-opts/smart_pause.conf) 复制到 `~~/script-opts/smart_pause.conf`。
3. 在 `~~/input.conf` 中添加以下按键绑定：

```ini
Alt+m script-message mpvhub-smart-pause-toggle
```

## 快捷键与使用说明

在 `mpvhub` 中，默认快捷键采用非侵入式托管，可在 Studio 中可视化改键（自定义按键保存在 `~~/.mpvhub/keybindings.json`）。

| 默认快捷键 | 命令 | 功能说明 |
| --- | --- | --- |
| `Alt+m` | `script-message mpvhub-smart-pause-toggle` | 开启或关闭最小化自动暂停与续播（同时取消待触发的续播计时器） |

## 配置说明

可在 **`mpvhub` Studio** 中可视化调整全部选项（播放期间修改实时热重载，无需重启 `mpv`），也可直接编辑 `~~/script-opts/smart_pause.conf`：

| 选项键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `enabled` | 布尔值（`yes` \| `no`） | `yes` | 自动暂停与还原续播总开关 |
| `pause_on_minimize` | 布尔值（`yes` \| `no`） | `yes` | 当 `window-minimized` 变为 `true` 时自动暂停 |
| `pause_on_unfocus` | 布尔值（`yes` \| `no`） | `no` | 当 `mpv` 窗口失去焦点时同时自动暂停 |
| `auto_resume` | 布尔值（`yes` \| `no`） | `yes` | 还原由本插件暂停的窗口时自动恢复播放 |
| `video_only` | 布尔值（`yes` \| `no`） | `yes` | 仅在选中真实视频轨时触发（忽略纯音频文件与 `albumart` 封面） |
| `resume_delay_ms` | 整数（Studio 内 `0`–`1000`；实际限幅 `0`–`2000` ms） | `150` | 恢复窗口后取消暂停前的短暂缓冲延迟 |
| `show_osd` | 布尔值（`yes` \| `no`） | `yes` | 按 `Alt+m` 切换开关时显示 OSD 状态提示 |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | 屏幕提示语言（`auto` 实时跟随 `user-data/mpvhub-locale`） |
| `osd_color` | 十六进制颜色值 | `#60A5FA` | 屏幕 OSD 提示高亮色 |

### 运行时属性

实时发布运行时属性：`user-data/mpvhub-smart-pause-enabled` 与 `user-data/mpvhub-smart-pause-auto-paused`。

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。
