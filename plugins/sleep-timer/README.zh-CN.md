# 睡前定时与渐弱暂停 (`mpvhub/sleep-timer`)

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

设置睡前倒计时或在当前集播完后自动停止，到期前平滑渐弱音量再暂停播放。

## 功能特性

- **定时倒计时与播完当前集双模式**：支持快捷循环切换倒计时档位（`15 -> 30 -> 45 -> 60 分钟 -> 取消`），也可开启**播完当前集后自动停止**，防止播放列表自动切到下一集。
- **平滑音量渐弱**：在到期前的最后几秒轻柔降低音量（默认 `15s`，可在 `0`–`60s` 之间调节），避免声音戛然而止。
- **无痕恢复 `keep-open` 与原始音量**：
  - 当你取消定时（`Alt+x`）、回拖进度条离开渐弱区间、渐弱暂停后继续播放、加载新文件或退出 `mpv` 时，插件会自动恢复原始音量（且不会覆盖你手动调整过的音量）。
  - 播完当前集模式启用期间会设置 `file-local-options/keep-open=always`，在触发停止、取消或继续播放时完整还原你原有的 `keep-open` 设置。
- **仅限播放器内操作，安全可控**：倒计时结束时仅暂停播放（`pause`，默认）或关闭 `mpv`（`quit`），绝不触发系统关机、休眠或执行操作系统电源命令。
- **轻柔 OSD 提醒与实时语言同步**：可选在剩余约 1 分钟及开始音量渐弱时在屏幕轻柔提示，实时跟随 `mpvhub` Studio 界面语言。纯 Lua 实现，无子进程、无联网请求。

## 运行环境

- 原版 **`mpv >= 0.37.0`**。
- **`mpvhub >= 0.2.0`**，用于插件商店一键安装、可视化调参与托管快捷键管理。

## 安装方式

### mpvhub 插件商店（推荐）

打开 **`mpvhub` Studio**，搜索 **睡前定时与渐弱暂停**（`Sleep Timer & Gentle Fade`）并点击**安装**。该插件也包含在 **深夜寝室 / 躺床伴侣** 与 **轻薄本低功耗省电** 开箱套装中。

### mpvhub 命令行

```bash
mpvhub install mpvhub/sleep-timer
```

### 手动安装（独立原版 `mpv`）

1. 将 [`scripts/sleep_timer.lua`](scripts/sleep_timer.lua) 复制到 `~~/scripts/sleep_timer.lua`。
2. 将 [`script-opts/sleep_timer.conf`](script-opts/sleep_timer.conf) 复制到 `~~/script-opts/sleep_timer.conf`。
3. 在 `~~/input.conf` 中添加以下按键绑定：

```ini
Alt+t script-message mpvhub-sleep-timer-cycle
Alt+Shift+t script-message mpvhub-sleep-timer-end-of-file
Alt+x script-message mpvhub-sleep-timer-cancel
# 可选命令：
# Alt+i script-message mpvhub-sleep-timer-status
# Alt+y script-message mpvhub-sleep-timer-start 45
```

## 快捷键与使用说明

在 `mpvhub` 中，默认快捷键采用非侵入式托管，可在 Studio 中可视化改键（自定义按键保存在 `~~/.mpvhub/keybindings.json`）。

| 默认快捷键 | 命令 | 功能说明 |
| --- | --- | --- |
| `Alt+t` | `script-message mpvhub-sleep-timer-cycle` | 循环切换睡前定时档位（`15 -> 30 -> 45 -> 60 分钟 -> 取消`） |
| `Alt+Shift+t` | `script-message mpvhub-sleep-timer-end-of-file` | 开启或关闭“播完当前集后自动停止” |
| `Alt+x` | `script-message mpvhub-sleep-timer-cancel` | 取消当前睡前定时并恢复原始音量 |
| *（未绑定）* | `script-message mpvhub-sleep-timer-status` | 在屏幕上显示当前定时模式或剩余时间 |
| *（未绑定）* | `script-message mpvhub-sleep-timer-start [minutes\|eof\|off\|cancel]` | 启动默认时长 `default_minutes`（省略参数时）、自定义分钟数、`eof` 或取消定时 |

## 配置说明

可在 **`mpvhub` Studio** 中可视化调整全部选项（播放期间修改实时热重载，无需重启 `mpv`），也可直接编辑 `~~/script-opts/sleep_timer.conf`：

| 选项键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `default_minutes` | 整数（Studio 内 `5`–`180`；实际限幅 `1`–`720` 分钟） | `30` | 不带参数调用 `mpvhub-sleep-timer-start` 时的默认倒计时分钟数 |
| `presets_minutes` | 字符串（英文逗号分隔的正整数分钟数） | `15,30,45,60` | 按 `Alt+t` 时依次循环切换的倒计时档位列表 |
| `fade_seconds` | 整数（`0`–`60` 秒，步长 `5`） | `15` | 到期前的音量渐弱持续时间（设为 `0` 关闭渐弱） |
| `finish_action` | `pause` \| `quit` | `pause` | 倒计时结束时的播放器内动作（`pause` 暂停播放，或 `quit` 退出 `mpv`） |
| `show_countdown_osd` | 布尔值（`yes` \| `no`） | `yes` | 在剩余约 1 分钟和开始音量渐弱时显示 OSD 提示 |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | 屏幕提示语言（`auto` 实时跟随 `user-data/mpvhub-locale`） |
| `osd_color` | 十六进制颜色值 | `#B39DDB` | 屏幕 OSD 提示高亮色 |

### 运行时属性与虚拟槽位

- 提供虚拟槽位 `slot:mpvhub.sleep-timer`。
- 实时发布运行时属性：`user-data/mpvhub-sleep-timer-mode`、`user-data/mpvhub-sleep-timer-remaining`、`user-data/mpvhub-sleep-timer-fading` 与 `user-data/mpvhub-sleep-timer-saved-volume`。

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。
