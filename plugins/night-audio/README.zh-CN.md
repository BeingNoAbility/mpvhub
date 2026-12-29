# 深夜护耳与人声增强（`mpvhub/night-audio`）

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

深夜观影柔和压制突发爆炸巨响，或一键增强对白清晰度，同时完全保留你原有的其他音频滤镜。

## 核心特性

- **深夜护耳（动态响度压制）**：柔和压低突发爆炸声与剧烈音量起伏，提供三档可选压缩强度（**轻度柔化**、**均衡护耳**、**强力压限**），深夜看大片不再需要频繁抓着音量键。
- **清晰人声（对白增强）**：滤除 `85 Hz` 以下低频轰鸣，精准提升核心人声频段（`2.2 kHz`，可在 `+1 dB` 至 `+9 dB` 之间自由调节），配合柔和响度均衡，让人物对白更清晰易懂。
- **保留原有音频滤镜链**：仅通过 `af add` 与 `af remove` 管理自身独立的命名滤镜（`@mpvhub_night_audio`），绝不覆盖或干扰你原有的 `af` 滤镜链，并在播放器退出时自动清理。
- **跨集记住当前档位**：支持在切换下一集或新影片时记住你手动选好的音效档位（`remember_across_files=yes`），也可设为开机静默应用你偏好的 `default_mode`。
- **零外部依赖与实时热生效**：纯 Lua 脚本，直接调用 `mpv` 内置 FFmpeg `lavfi` 音频滤镜，零子进程、零网络请求；观影时调整 `night_strength` 或 `voice_boost_db` 会即时更新当前生效的音频滤镜。

## 环境要求

- 原版 **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`**（推荐，用于一键安装、控制中心可视化调参、托管快捷键以及屏幕提示语言实时同步；也可脱离 `mpvhub` 单独用于原版 `mpv`）

## 安装方式

- **插件商店（推荐）**：打开 **`mpvhub` 控制中心**，搜索 **深夜护耳与人声增强** 并点击 **安装**。该插件也已内置在 **mpvhub 官方精选开箱套装**、**电影原盘 HDR 影院**、**深夜寝室 / 躺床伴侣** 与 **轻薄本低功耗省电** 精选套装中。
- **命令行（CLI）**：
  ```bash
  mpvhub install mpvhub/night-audio
  ```

如需在未安装 `mpvhub` 的独立原版 `mpv` 中手动部署，请展开下方 **技术细节与手动安装**。

## 快捷键与使用方式

| 默认快捷键 | 功能说明 |
| --- | --- |
| `Alt+a` | 循环切换音效档位：**关闭（原声）-> 深夜护耳 -> 清晰人声** |
| `Alt+Shift+a` | 立即关闭深夜护耳 / 清晰人声，恢复原始声音 |

> 所有快捷键均可在 **`mpvhub` 控制中心**内可视化自定义，无需手动编辑 `input.conf`。

## 配置选项

所有配置项均可在 **`mpvhub` 控制中心**中可视化调整（观影过程中即时生效），也可直接编辑 `~~/script-opts/night_audio.conf`：

| 选项键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `default_mode` | `off` \| `night` \| `voice` | `off` | 启动 `mpv` 时自动启用的默认音效档位（**关闭（原声）**、**深夜护耳（防爆炸震耳）** 或 **清晰人声（提升对白）**）。 |
| `night_strength` | `gentle` \| `medium` \| `strong` | `medium` | 深夜护耳模式下对突发巨响的压低强度（**轻度柔化**、**均衡护耳** 或 **强力压限**）。 |
| `voice_boost_db` | `1`–`9` dB（步进 `1`） | `4` | 清晰人声模式下对中频（`2.2 kHz`）人声清晰度频段的增益幅度。 |
| `remember_across_files` | `yes` \| `no` | `yes` | 切换到下一部影片时保留当前选中的音效档位（设为 `no` 则在 `start-file` 时重置为 `default_mode`）。 |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | 屏幕提示（OSD）语言（`auto` 通过 `user-data/mpvhub-locale` 实时跟随 `mpvhub` 界面语言，或固定为简体中文 `zh-CN` / 英文 `en`）。 |
| `osd_color` | 十六进制颜色值 | `#81C784` | 屏幕状态提示文字的十六进制高亮色。 |

<details>
<summary><strong>技术细节与手动安装</strong></summary>

### 托管快捷键与脚本消息

在 `mpvhub` 中，默认键位以非破坏性方式托管（单插件自定义覆盖保存在 `~~/.mpvhub/keybindings.json`）。

| 默认快捷键 | 命令 | 备注 |
| --- | --- | --- |
| `Alt+a` | `script-message mpvhub-night-audio-cycle` | 依次循环切换 `off` -> `night` -> `voice` |
| `Alt+Shift+a` | `script-message mpvhub-night-audio-off` | 直接切回 `off` 原声状态 |
| *（默认未绑定）* | `script-message mpvhub-night-audio-set <off\|night\|voice>` | 直接切换到指定音效模式 |

### 架构与音频滤镜图说明

- 纯 Lua L2 脚本（`scripts/night_audio.lua`），零子进程、零网络访问、零外部依赖；声明虚拟槽位 `slot:mpvhub.night-audio`。
- 仅通过 `af add` / `af remove` 挂载与移除 `@mpvhub_night_audio`，严格保留用户或第三方插件原有的 `af` 滤镜链，并在 `shutdown` 时清理该滤镜。
- 通过 `mp.options.read_options` 支持参数热重载（在 `night` 模式下修改 `night_strength` 或在 `voice` 模式下修改 `voice_boost_db` 均会立即重建并更新生效滤镜）。
- **FFmpeg `lavfi` 滤镜图**：
  - `night`（`gentle`）：`lavfi=[acompressor=threshold=-16dB:ratio=3:attack=20:release=250:makeup=2,dynaudnorm=f=150:g=15:p=0.9:m=6]`
  - `night`（`medium`）：`lavfi=[acompressor=threshold=-20dB:ratio=4:attack=15:release=250:makeup=3,dynaudnorm=f=150:g=15:p=0.9:m=10]`
  - `night`（`strong`）：`lavfi=[acompressor=threshold=-24dB:ratio=6:attack=10:release=300:makeup=4,dynaudnorm=f=100:g=11:p=0.9:m=14]`
  - `voice`：`lavfi=[highpass=f=85,equalizer=f=2200:t=q:w=1.0:g=<voice_boost_db>,dynaudnorm=f=200:g=15:p=0.9:m=6]`
- 对外发布运行时状态属性：`user-data/mpvhub-night-audio-mode` 与 `user-data/mpvhub-night-audio-filter`。

### 手动安装（独立原版 `mpv >= 0.37`）

1. 将 [`scripts/night_audio.lua`](scripts/night_audio.lua) 复制到 `~~/scripts/night_audio.lua`。
2. 将 [`script-opts/night_audio.conf`](script-opts/night_audio.conf) 复制到 `~~/script-opts/night_audio.conf`。
3. 在 `~~/input.conf` 中添加以下键位绑定：

```ini
Alt+a script-message mpvhub-night-audio-cycle
Alt+Shift+a script-message mpvhub-night-audio-off
# 可选的直达模式快捷键（off | night | voice）：
# Ctrl+Alt+a script-message mpvhub-night-audio-set night
```

</details>

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。
