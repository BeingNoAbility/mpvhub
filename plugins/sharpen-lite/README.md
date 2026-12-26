# Sharpen Lite / 轻度画面锐化 (`mpvhub/sharpen-lite`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Gently sharpens soft or slightly blurry videos — like older shows, anime rips, or compressed cloud-drive streams — so lines and textures look crisp without harsh outlines, while using almost no graphics card power.

用极低的显卡开销为画面做柔和锐化，让偏糊的老片、番剧或高压缩网盘视频线条更清晰自然，同时避免生硬的白边与过锐感，轻薄本也能轻松开启。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** (also included in the **mpvhub Official Essentials** Starter Pack).

在 **`mpvhub` 插件商店** 中一键安装即可自动启用（也已内置在「官方精选基础包」中）。

## How to Use / 日常怎么用

- **Works automatically — no keyboard shortcut needed / 安装即自动生效，无需记快捷键**：Once installed and enabled in `mpvhub`, every video gets subtle, low-overhead sharpening right away.
- **Plays nicely with upscalers / 与超分插件完美兼容**：Automatically runs at the final sharpening step, so it pairs cleanly with upscalers like **Anime4K** or **FSRCNNX** without interfering with them.
- **Toggle anytime / 随时开关**：Turn it on or off in one click from `mpvhub` whenever you want to compare the difference.

## Easy Settings & Privacy Notes / 常用设置与隐私说明

- **Zero setup required / 零配置开箱即用**：Tuned for a subtle, natural look out of the box — no config files to edit, just enable or disable in `mpvhub`.
- **Privacy & performance / 隐私与性能说明**：Runs 100% locally on your graphics card during playback, with zero network access, zero background processes, and minimal battery or GPU impact.

---

<details>
<summary><strong>Technical Details / 技术细节（配置项、协议架构、手动安装与构建）</strong></summary>

### Shader Pipeline & Algorithm / 着色器管线与实现

- **Shader File**: `shaders/mpvhub_sharpen_lite.glsl` (`//!HOOK MAIN`, `//!BIND HOOKED`, vanilla `mpv >= 0.37`).
- **5-Stage Pipeline Ordering**: Declared in `manifest.yaml` with `stage: sharpen, order: 10` (`path: ~~/shaders/mpvhub_sharpen_lite.glsl`) and applied declaratively via `glsl-shaders-append`, guaranteeing deterministic execution *after* `pre-scale`, `chroma-upscale`, `luma-upscale` (such as Anime4K or FSRCNNX), and `post-scale` shaders.
- **Filter Parameters**: Lightweight 5-tap contrast-adaptive unsharp mask with `#define STRENGTH 0.35` and `#define CLAMP_LIMIT 0.08` (clamped detail boost to prevent halos/overshoot). Power users doing manual installs can adjust those two constants in their local shader copy.

### Manual Installation / 手动安装

1. Copy `plugins/sharpen-lite/shaders/mpvhub_sharpen_lite.glsl` to `~/.config/mpv/shaders/` (Linux/macOS) or `%APPDATA%\mpv\shaders\` (Windows).
2. Append the following line to `mpv.conf` (placed *after* any upscaling shaders):
   ```ini
   glsl-shaders-append="~~/shaders/mpvhub_sharpen_lite.glsl"
   ```

### License / 开源许可

MIT License (see [LICENSE](LICENSE)). Clean-room implementation inspired by `igv/adaptive-sharpen`.

</details>
