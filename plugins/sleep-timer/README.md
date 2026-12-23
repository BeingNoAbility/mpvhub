# `mpvhub/sleep-timer` — 睡前定时与渐弱暂停 / Sleep Timer & Gentle Fade

面向睡前看剧、听播客的纯 Lua 定时暂停插件（适用于原版 `mpv >= 0.37`），支持倒计时与播完当前集自动停止，并在到期前平滑渐弱音量。

Pure Lua bedtime timer with smooth volume fade-out for vanilla `mpv >= 0.37`.

## 主要特性 / Features
- **快捷循环倒计时**：按 `Alt+t` 依次切换 `15 → 30 → 45 → 60 分钟 → 取消`（档位与默认 30 分钟均可自定义）。
- **播完当前集自动停止**：按 `Alt+Shift+t` 开启「播完本集自动停」，播放列表不会自动跳到下一集。
- **平滑渐弱与自动恢复音量**：到期前最后 15 秒（可调）平滑降低音量再暂停；若中途手动取消、重新续播或切换下一部影片，自动恢复原来的音量，绝不留成静音。
- **纯播放器内安全动作**：仅执行 mpv 内暂停（默认）或退出播放器（`quit`），**绝不调用任何操作系统关机/休眠命令，零子进程**。

## 快捷键 / Default Shortcuts
| 按键 / Key | 动作 / Action | Script Message |
| --- | --- | --- |
| `Alt+t` | 循环切换 15 / 30 / 45 / 60 分钟或取消 | `script-message mpvhub-sleep-timer-cycle` |
| `Alt+Shift+t` | 开关「播完当前集自动停止」 | `script-message mpvhub-sleep-timer-end-of-file` |
| `Ctrl+Alt+t` | 立即取消定时并恢复音量 | `script-message mpvhub-sleep-timer-cancel` |

## 配置文件 / Configuration
配置路径：`~~/script-opts/sleep_timer.conf`（支持在 `mpvhub` Studio 中可视化编辑并实时热推生效；`osd_language=auto` 自动跟随 `mpvhub` 界面语言）。
