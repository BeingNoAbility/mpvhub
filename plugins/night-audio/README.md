# `mpvhub/night-audio` — 深夜护耳与人声增强 / Night Audio & Clear Voice

面向深夜看片与对白偏轻片源的纯 Lua 音频增强插件（适用于原版 `mpv >= 0.37`），基于 mpv 内置 FFmpeg 音频滤镜实现，零外部依赖。

Pure Lua late-night loudness taming and dialogue enhancement for vanilla `mpv >= 0.37`, using mpv's built-in FFmpeg audio filters with zero external dependencies.

## 三档模式 / Sound Modes
1. **关闭（Off）**：卸载本插件命名滤镜，还原原始音轨。
2. **深夜护耳（Night Mode）**：结合 `acompressor` 与 `dynaudnorm` 柔和压缩突发爆炸/打斗巨响并均衡轻声细节，支持轻度 / 均衡 / 强力三档强度。
3. **清晰人声（Clear Voice）**：轻度衰减低频轰鸣（`highpass`）并针对 2.2 kHz 人声清晰度频段柔和提升（`equalizer` + `dynaudnorm`），让电影对白更通透。

## 滤镜链安全保证 / Safe Filter Chain Guarantee
本插件始终通过独立命名滤镜 `@mpvhub_night_audio` 挂载与移除（`af add` / `af remove`），**绝不清空或覆盖你自己在 `mpv.conf` 或其他插件中配置的 `af` 滤镜链**。

## 快捷键 / Default Shortcuts
| 按键 / Key | 动作 / Action | Script Message |
| --- | --- | --- |
| `Alt+a` | 循环切换：关闭 → 深夜护耳 → 清晰人声 | `script-message mpvhub-night-audio-cycle` |
| `Alt+Shift+a` | 一键关闭音效 | `script-message mpvhub-night-audio-off` |

## 配置文件 / Configuration
配置路径：`~~/script-opts/night_audio.conf`（支持在 `mpvhub` Studio 中可视化编辑并实时热推生效；`osd_language=auto` 自动跟随 `mpvhub` 界面语言）。
