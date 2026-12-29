# 长按倍速播放（`mpvhub/hold-speed`）

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

长按快捷键即可临时开启 2x–3x 倍速快进，松手瞬间平滑恢复原有播放倍速。

## 核心特性

- **防误触长按倍速**：按住触发键超过短阈值（默认 `180 ms`，设为 `0` 则按下立即生效）即可临时加速播放（`1.25x`–`4.0x`，默认 `2.0x`），松开按键即刻精准恢复到按住前的原倍速。
- **可自定义短按回退动作**：在达到长按阈值前松开按键会干净取消加速，并可选执行一项轻按动作（**无动作**、**快进 5 秒** 或 **播放 / 暂停**）。
- **窗口失焦或最小化自动复位**：如果 `mpv` 窗口失去焦点、被最小化或播放到文件结尾，插件会自动恢复原倍速——即使按住快进时切窗（`Alt+Tab`）也绝不会卡死在倍速状态。
- **随时切档与可选单手锁定**：支持随时循环切换自定义倍速档位（`1.5x -> 2.0x -> 2.5x -> 3.0x`，即使在长按快进过程中也能即时生效），并提供可选的锁定切换命令方便单手操作。
- **实时热更新与柔彩 OSD 徽章**：快进或切换倍率时可在画面显示可选的彩色倍速提示，在 **`mpvhub` 控制中心** 修改配置后即时热生效，提示语言自动跟随控制中心。

## 环境要求

- 原版 **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`**（推荐，用于一键安装、控制中心可视化调参、`mode: hold` 托管快捷键以及屏幕提示语言实时同步；也可脱离 `mpvhub` 单独用于原版 `mpv`）

## 安装方式

- **插件商店（推荐）**：打开 **`mpvhub` 控制中心**，搜索 **长按倍速播放** 并点击 **安装**。该插件也已内置在 **mpvhub 官方精选开箱套装**、**极简现代（全平台通用）**、**二次元追番全家桶** 与 **外语精听与影子跟读** 精选套装中。
- **命令行（CLI）**：
  ```bash
  mpvhub install mpvhub/hold-speed
  ```

如需在未安装 `mpvhub` 的独立原版 `mpv` 中手动部署，请展开下方 **技术细节与手动安装**。

## 快捷键与使用方式

| 默认快捷键 | 功能说明 |
| --- | --- |
| `Alt+RIGHT` *（长按）* | 按住期间临时倍速快进（默认 `2.0x`）；松手立即恢复之前的播放倍速 |
| `Alt+Shift+RIGHT` | 按 `1.5x -> 2.0x -> 2.5x -> 3.0x` 循环切换长按倍速倍率 |

> 所有快捷键均可在 **`mpvhub` 控制中心**内可视化自定义，无需手动编辑 `input.conf`。

## 配置选项

所有配置项均可在 **`mpvhub` 控制中心**中可视化调整（观影过程中即时生效），也可直接编辑 `~~/script-opts/hold_speed.conf`：

| 选项键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `hold_speed` | `1.25`–`4.0`x（步进 `0.25`） | `2.0` | 长按触发键时临时应用的播放倍速。 |
| `cycle_speeds` | 英文逗号分隔的倍速值（`1.25`–`4.0`） | `1.5,2.0,2.5,3.0` | 按 `Alt+Shift+RIGHT` 时依次循环切换的倍速档位列表（自动去重并排序）。 |
| `hold_threshold_ms` | `0`–`600` 毫秒（步进 `20`；运行时允许 `0`–`2000` 毫秒） | `180` | 触发长按倍速前需按住的毫秒数；设为 `0` 则按下立即激活。 |
| `short_press_action` | `none` \| `seek_forward` \| `toggle_pause` | `none` | 轻按触发键并在 `hold_threshold_ms` 之前松开时执行的动作（**无动作**、**快进 5 秒** 或 **播放 / 暂停**）。 |
| `show_osd` | `yes` \| `no` | `yes` | 在长按快进或切换倍率时显示彩色 OSD 倍速徽章。 |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | 屏幕提示（OSD）语言（`auto` 通过 `user-data/mpvhub-locale` 实时跟随 `mpvhub` 界面语言，或固定为简体中文 `zh-CN` / 英文 `en`）。 |
| `osd_color` | 十六进制颜色值 | `#F59E0B` | OSD 倍速徽章的十六进制高亮色。 |

<details>
<summary><strong>技术细节与手动安装</strong></summary>

### 托管快捷键与脚本消息

在 `mpvhub` 中，默认键位以非破坏性方式托管（单插件自定义覆盖保存在 `~~/.mpvhub/keybindings.json`）。

| 默认快捷键 | 命令 | 备注 |
| --- | --- | --- |
| `Alt+RIGHT` | `script-binding hold_speed/hold` | 由 `{ complex = true }` 按键处理器（`down`/`up` 事件）驱动的 `mode: hold` 托管键位 |
| `Alt+Shift+RIGHT` | `script-message mpvhub-hold-speed-cycle` | 按排序后的 `cycle_speeds` 档位循环切换（若当前正在加速则实时更新倍速） |
| *（默认未绑定）* | `script-message mpvhub-hold-speed-toggle` | 可选的锁定式倍速开关，适合单手使用（再次按长按触发键也可解除锁定） |

### 架构与运行时说明

- 纯 Lua L2 脚本（`scripts/hold_speed.lua`），零外部子进程、零网络访问。
- 激活加速前精确记录原 `speed`，并在松开按键、`focused=false`、`window-minimized=true` 或 `end-file` 时干净复位；在 `shutdown` 时清理所有定时器。
- 所有配置项均通过 `mp.options.read_options` 支持免重启热重载（长按过程中调整 `hold_speed` 会立即更新当前播放倍速）。
- 对外发布运行时状态属性：`user-data/mpvhub-hold-speed-active`、`user-data/mpvhub-hold-speed-rate` 与 `user-data/mpvhub-hold-speed-orig`。

### 手动安装（独立原版 `mpv >= 0.37`）

1. 将 [`scripts/hold_speed.lua`](scripts/hold_speed.lua) 复制到 `~~/scripts/hold_speed.lua`。
2. 将 [`script-opts/hold_speed.conf`](script-opts/hold_speed.conf) 复制到 `~~/script-opts/hold_speed.conf`。
3. 在 `~~/input.conf` 中添加以下键位绑定：

```ini
Alt+RIGHT script-binding hold_speed/hold
Alt+Shift+RIGHT script-message mpvhub-hold-speed-cycle
# 可选的单手锁定式倍速开关：
# Alt+g script-message mpvhub-hold-speed-toggle
```

</details>

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。
