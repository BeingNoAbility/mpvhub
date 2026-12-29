# Sharpen Lite (`mpvhub/sharpen-lite`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Ultra-lightweight contrast-adaptive sharpening filter that crisps up soft videos with minimal GPU load.

## Features

- **Subtle, halo-free sharpening**: Uses a lightweight 5-tap contrast-adaptive unsharp mask (`STRENGTH 0.35`, `CLAMP_LIMIT 0.08`) to bring out lines and fine textures on older shows, anime rips, and compressed streams without harsh ringing or artificial outlines.
- **Safe for HDR and superwhite content**: Floors output at zero (`max(sharpened, vec3(0.0))`) without upper-clamping at `1.0`, preserving HDR specular highlights and superwhite headroom.
- **Coexists cleanly with upscalers and custom shaders**: Registered in `mpvhub`'s 5-stage shader pipeline at `stage: sharpen` (`order: 10`) via `glsl-shaders-append`, so it always runs *after* upscalers (such as Anime4K, FSRCNNX, SSimSuperRes, or KrigBilateral) and preserves any custom user shaders.
- **Instant `On` / `Off` preset switching**: Toggle between **`On` (`default`)** and **`Off`** presets live from **mpvhub Studio** or **Phone Companion** to compare before and after without uninstalling or affecting other shaders.
- **Zero overhead and 100% local**: Runs purely on the GPU inside `mpv` with minimal battery or GPU impact, zero background processes, and zero network access.

## Requirements

- Stock **`mpv >= 0.37.0`** using a GPU video output that supports GLSL user shaders (`vo=gpu` or `vo=gpu-next`).
- **`mpvhub >= 0.2.0`** for Plugin Store installation and live `On` / `Off` preset switching.

## Installation

### mpvhub Plugin Store (Recommended)

Open **`mpvhub` Studio**, search for **Sharpen Lite**, and click **Install**. It is also included in the **mpvhub Official Essentials** Starter Pack.

### mpvhub CLI

```bash
mpvhub install mpvhub/sharpen-lite
```

### Manual Installation (Standalone `mpv`)

1. Copy [`shaders/mpvhub_sharpen_lite.glsl`](shaders/mpvhub_sharpen_lite.glsl) to `~/.config/mpv/shaders/` (Linux/macOS) or `%APPDATA%\mpv\shaders\` (Windows).
2. Append the following line to your `mpv.conf` *after* any upscaling shaders:

```ini
glsl-shaders-append="~~/shaders/mpvhub_sharpen_lite.glsl"
```

## Usage

- **Automatic once enabled**: No keyboard shortcut is required. Whenever `Sharpen Lite` is installed and set to `On`, sharpening applies automatically to every video you play.
- **Live toggling**: Switch between **`On`** and **`Off`** presets anytime in **mpvhub Studio** or **Phone Companion** (saved in `~~/.mpvhub/shader-presets.json` so your choice persists across plugin upgrades).

## Configuration

`Sharpen Lite` requires zero configuration files and exposes no `script-opts`.

- **In `mpvhub` Studio / Companion**: Toggle the package preset between **`On`** (`default`) and **`Off`**.
- **Advanced shader tuning (manual installs only)**: Power users running a standalone copy of [`shaders/mpvhub_sharpen_lite.glsl`](shaders/mpvhub_sharpen_lite.glsl) can edit `#define STRENGTH 0.35` and `#define CLAMP_LIMIT 0.08` directly in the GLSL file.
- **Pipeline details**: Hooks `MAIN` (`//!HOOK MAIN`, `//!BIND HOOKED`) at `stage: sharpen`, `order: 10`, executing deterministically after `pre-scale`, `chroma-upscale`, `luma-upscale`, and `post-scale` shaders.

## License

MIT License — see [LICENSE](LICENSE). Clean-room implementation inspired by `igv/adaptive-sharpen`.
