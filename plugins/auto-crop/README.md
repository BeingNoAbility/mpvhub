# Auto Black-Bar Crop (`mpvhub/auto-crop`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

One-key black bar detection and lossless cropping for ultrawide screens, with instant restore to your original picture.

## Features

- **One-key scan, crop, and lossless restore**: Detects baked-in top, bottom, or side black bars on widescreen and 21:9 movies and applies lossless VO-level `video-crop`, remembering any prior crop so one keypress restores your original framing cleanly.
- **Hardware-decoding safe (`auto-copy` swap)**: Because FFmpeg's `cropdetect` filter runs on the CPU and receives zero frames under zero-copy hardware decoding (such as `hwdec=auto-safe` or `d3d11va`), the plugin automatically swaps `hwdec` to `auto-copy` for the brief scan window and immediately restores your original `hwdec` setting afterward.
- **Paused-playback guard**: Safely refuses to start a blind scan while playback is paused and prompts you to resume first instead of stalling or miscropping.
- **Non-destructive temporary filter**: Uses a dedicated named filter (`@mpvhub_auto_crop_detect`) that is removed immediately on completion, cancellation, file change, or shutdown — leaving zero lingering CPU overhead and never touching your existing `vf` filter chain.
- **Dark-scene & media safety limits**: Computes the outward-rounded union bounding box across sampled frames, ignores tiny borders below `min_crop_percent`, aborts aggressive dark-scene crops above `max_crop_percent`, and skips audio-only files and embedded `albumart`.
- **Optional auto-detect & live settings**: Keep manual one-key scanning (default) or enable automatic scanning after a configurable startup delay; all options hot-reload live without restarting `mpv`.

## Requirements

- Stock **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`** (recommended for one-click installation, visual Studio settings, managed shortcuts, and live OSD language sync; also works standalone in vanilla `mpv`)

## Installation

- **Plugin Store (Recommended)**: Open **`mpvhub` Studio**, search for **Auto Black-Bar Crop**, and click **Install**. Also bundled in the **Cinema HDR** Starter Pack.
- **CLI**:
  ```bash
  mpvhub install mpvhub/auto-crop
  ```

For standalone `mpv` without `mpvhub`, see **Manual Installation** in the Technical Details section below.

## Shortcuts & Usage

| Default Key | Action |
| --- | --- |
| `Alt+c` | Scan and crop black bars; press again to restore the original picture (or cancel a scan in progress) |
| `Alt+Shift+c` | Immediately restore the original, uncropped picture |

> All shortcuts can be customized visually inside **`mpvhub` Studio** without editing `input.conf`.

## Configuration

Edit all settings visually inside **`mpvhub` Studio** (changes take effect live while watching) or directly in `~~/script-opts/auto_crop.conf`:

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `auto_detect` | `yes` \| `no` | `no` | Automatically scan for black bars shortly after opening a new video (`file-loaded`). |
| `detect_seconds` | `0.5`–`5` s (step `0.5`; runtime `0.3`–`10.0` s) | `1.5` | Duration to sample frames before locking the crop area; the detect filter is removed immediately after. |
| `detect_delay_sec` | `0`–`10` s (step `0.5`; runtime `0`–`15.0` s) | `1.0` | Startup delay before automatic scanning starts, helping avoid dark title cards. |
| `black_limit` | `8`–`48` (step `2`; runtime `1`–`128`) | `24` | Luminance ceiling passed to `cropdetect`. Higher values catch grayish bars; lower values protect dark scenes. |
| `round_pixels` | `2` \| `4` \| `8` \| `16` | `2` | Round cropped width and height to multiples of this pixel step (`2 px` Standard to `16 px` Macroblock). |
| `min_crop_percent` | `1`–`15`% (step `1`; runtime `0.5`–`30`%) | `2` | Ignore borders narrower than this percentage of frame width or height. |
| `max_crop_percent` | `15`–`55`% (step `5`; runtime `10`–`75`%) | `40` | Refuse crops removing more than this percentage of frame width or height to protect dark scenes. |
| `reset_on_file_change` | `yes` \| `no` | `yes` | Automatically restore uncropped framing when loading the next file. |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | On-screen message language (`auto` follows `mpvhub` Studio live via `user-data/mpvhub-locale`, or force Simplified Chinese `zh-CN` / English `en`). |
| `osd_color` | hex color | `#64B5F6` | Accent color used for on-screen status notices. |

<details>
<summary><strong>Technical Details & Manual Installation</strong></summary>

### Managed Keybindings & Script Messages

In `mpvhub`, default bindings are managed non-destructively (per-plugin overrides live in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Notes |
| --- | --- | --- |
| `Alt+c` | `script-message mpvhub-auto-crop-toggle` | Toggles scan, crop, and restore; cancels an active scan if pressed again |
| `Alt+Shift+c` | `script-message mpvhub-auto-crop-reset` | Restores the previous/uncropped `video-crop` |
| *(unbound)* | `script-message mpvhub-auto-crop-scan` | Forces a fresh black-bar scan even when a crop is already active |

### Architecture & Filter Notes

- Pure Lua L2 script (`scripts/auto_crop.lua`) with zero subprocesses and zero network access; declares virtual slot `slot:mpvhub.auto-crop`.
- Adds `@mpvhub_auto_crop_detect:lavfi=[cropdetect=limit=<black_limit>:round=<round_pixels>:reset=0]` via `vf add`, samples `vf-metadata/mpvhub_auto_crop_detect` every `0.15s` to compute the union bounding box across frames, and removes `@mpvhub_auto_crop_detect` via `vf remove` immediately on completion, cancellation, `start-file`, `end-file`, or `shutdown`.
- When zero-copy hardware decoding is active (`hwdec-current` enabled and not ending in `-copy`), temporarily switches `hwdec` to `auto-copy` (extending the scan window by `0.45s`) and restores the original `hwdec` immediately once sampling finishes or aborts.
- All options hot-reload via `mp.options.read_options` (updating `black_limit`, `round_pixels`, or `detect_seconds` mid-scan restarts the active scan).
- Publishes runtime state properties: `user-data/mpvhub-auto-crop-state` (`idle` | `scanning` | `cropped`) and `user-data/mpvhub-auto-crop-geometry`.

### Manual Installation (Standalone `mpv >= 0.37`)

1. Copy [`scripts/auto_crop.lua`](scripts/auto_crop.lua) to `~~/scripts/auto_crop.lua`.
2. Copy [`script-opts/auto_crop.conf`](script-opts/auto_crop.conf) to `~~/script-opts/auto_crop.conf`.
3. Add the keybindings to `~~/input.conf`:

```ini
Alt+c script-message mpvhub-auto-crop-toggle
Alt+Shift+c script-message mpvhub-auto-crop-reset
# Optional force-rescan key:
# Ctrl+Alt+c script-message mpvhub-auto-crop-scan
```

</details>

## License

MIT License — see [LICENSE](LICENSE).
