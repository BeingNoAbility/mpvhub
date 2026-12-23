# `mpvhub/auto-crop` — 超宽屏自动去黑边 / Auto Black-Bar Crop

面向 21:9 带鱼屏、超宽屏及 16:9 显示器观看硬压黑边影片的纯 Lua 插件（适用于原版 `mpv >= 0.37`）。

One-key black bar detection and lossless `video-crop` for ultrawide monitors and letterboxed movies on vanilla `mpv >= 0.37`.

## 主要特性 / Features
- **短扫即停、零残余开销**：按 `Alt+c` 挂载命名滤镜 `@mpvhub_auto_crop_detect`（`lavfi=[cropdetect=...]`）短时采样多帧并取最大安全包络框，扫描结束后立即卸载滤镜，不干扰硬解或着色器，也绝不改动你已有的其他 `vf` 滤镜。
- **无损裁切与一键还原**：通过 mpv 原生 `video-crop` 应用画面裁切；再次按 `Alt+c` 或按 `Alt+Shift+c` 瞬间还原完整画面。
- **暗场防误裁**：内置最小黑边占比与最大安全裁切比例保护，跳过纯音频与专辑封面，并在切换片源时自动重置。
- **可选开播自动检测**：可在配置面板中开启 `auto_detect=yes` 并设置开播延迟秒数，跳过片头黑屏自动去黑边。

## 快捷键 / Default Shortcuts
| 按键 / Key | 动作 / Action | Script Message |
| --- | --- | --- |
| `Alt+c` | 扫描去黑边 / 再按一键还原（Toggle scan / restore） | `script-message mpvhub-auto-crop-toggle` |
| `Alt+Shift+c` | 强制还原无损画面（Reset crop） | `script-message mpvhub-auto-crop-reset` |

## 配置文件 / Configuration
配置路径：`~~/script-opts/auto_crop.conf`（支持在 `mpvhub` Studio 中可视化编辑并实时热推生效；`osd_language=auto` 自动跟随 `mpvhub` 界面语言）。
