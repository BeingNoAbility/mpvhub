# 轻度画面锐化 (`mpvhub/sharpen-lite`)

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

极低显卡占用的对比度自适应锐化滤镜，让偏糊的视频画面线条与细节更清晰自然。

## 功能特性

- **细腻无白边锐化**：采用轻量 5 点对比度自适应非锐化掩模（`STRENGTH 0.35`，`CLAMP_LIMIT 0.08`），有效提升老片、动漫片源及高压缩流媒体的线条与细节纹理，避免生硬振铃和人工描边感。
- **完整保护 HDR 与超白高光**：仅对输出做零值下限截断（`max(sharpened, vec3(0.0))`），不在 `1.0` 处做上限裁剪，完整保留 HDR 镜面高光与超白动态余量。
- **与超分及自定义着色器和平共存**：通过 `glsl-shaders-append` 注册在 `mpvhub` 五阶段着色器管线的 `stage: sharpen`（`order: 10`）阶段，始终在各类超分着色器（如 Anime4K、FSRCNNX、SSimSuperRes、KrigBilateral）*之后*运行，且不会覆盖你原有的自定义着色器。
- **随时一键热切 `On` / `Off` 预设**：可在 **mpvhub Studio** 或**手机副屏**中实时切换 **`On`（默认）**与 **`Off`** 预设，随时对比开关效果，无需卸载也不会干扰其他着色器。
- **零额外负担、100% 本地运行**：纯 GPU 着色器在 `mpv` 内直接运行，对显卡和续航影响极小，无任何后台进程，无任何网络请求。

## 运行环境

- 原版 **`mpv >= 0.37.0`**，并启用支持 GLSL 用户着色器的 GPU 视频输出（`vo=gpu` 或 `vo=gpu-next`）。
- **`mpvhub >= 0.2.0`**，用于插件商店一键安装及 `On` / `Off` 预设实时切换。

## 安装方式

### mpvhub 插件商店（推荐）

打开 **`mpvhub` Studio**，搜索 **轻度画面锐化**（`Sharpen Lite`）并点击**安装**。该插件也包含在 **mpvhub 官方精选开箱套装**中。

### mpvhub 命令行

```bash
mpvhub install mpvhub/sharpen-lite
```

### 手动安装（独立原版 `mpv`）

1. 将 [`shaders/mpvhub_sharpen_lite.glsl`](shaders/mpvhub_sharpen_lite.glsl) 复制到 `~/.config/mpv/shaders/`（Linux/macOS）或 `%APPDATA%\mpv\shaders\`（Windows）。
2. 在 `mpv.conf` 中所有超分着色器*之后*追加以下配置：

```ini
glsl-shaders-append="~~/shaders/mpvhub_sharpen_lite.glsl"
```

## 使用说明

- **启用即自动生效**：无需记忆快捷键。安装并将 **轻度画面锐化** 设为 `On` 后，播放任意视频都会自动启用锐化效果。
- **随时实时开关**：在 **mpvhub Studio** 或**手机副屏**中可随时切换 **`On`** 与 **`Off`** 预设（设置保存在 `~~/.mpvhub/shader-presets.json`，插件升级后也会保留你的选择）。

## 配置说明

**轻度画面锐化**无需额外配置文件，也不包含 `script-opts` 选项。

- **在 `mpvhub` Studio / 手机副屏中**：直接切换该插件包的 **`On`**（默认）与 **`Off`** 预设即可。
- **进阶参数微调（仅限手动安装）**：独立使用 [`shaders/mpvhub_sharpen_lite.glsl`](shaders/mpvhub_sharpen_lite.glsl) 副本的进阶用户，可直接编辑 GLSL 文件中的 `#define STRENGTH 0.35` 与 `#define CLAMP_LIMIT 0.08`。
- **管线详情**：挂接于 `MAIN`（`//!HOOK MAIN`、`//!BIND HOOKED`），位于 `stage: sharpen`、`order: 10`，确定性地在 `pre-scale`、`chroma-upscale`、`luma-upscale` 与 `post-scale` 着色器之后执行。

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。洁净室实现，灵感源自 `igv/adaptive-sharpen`。
