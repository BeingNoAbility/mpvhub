# Hold to Fast-Forward (`mpvhub/hold-speed`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Press and hold a key for instant 2x–3x playback speed, and release to snap right back.

## Features

- **Tap-safe press-and-hold boost**: Hold the trigger key past a short threshold (`180 ms` by default, or `0` for instant activation) to temporarily speed up playback (`1.25x`–`4.0x`, default `2.0x`), then let go to snap straight back to your exact previous playback speed.
- **Customizable short-press fallback**: Releasing before the hold threshold cancels the boost cleanly and optionally runs a quick-tap action (`Do Nothing`, `Seek Forward 5s`, or `Play / Pause`).
- **Auto-release on focus loss or minimize**: Automatically restores your original playback speed if the `mpv` window loses focus, is minimized, or reaches the end of a file — so switching windows (`Alt+Tab`) while holding the key never leaves playback stuck in fast-forward.
- **Quick speed cycling & optional one-handed toggle**: Cycle through customizable speed presets (`1.5x -> 2.0x -> 2.5x -> 3.0x`) on the fly — even mid-boost — or bind the optional latched toggle command for one-handed fast-forward.
- **Live hot-reload & colored OSD badge**: Shows an optional colored speed indicator while fast-forwarding or cycling, updates live when settings change in `mpvhub` Studio, and follows Studio's language automatically.

## Requirements

- Stock **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`** (recommended for one-click installation, visual Studio settings, managed `mode: hold` keybindings, and live OSD language sync; also works standalone in vanilla `mpv`)

## Installation

- **Plugin Store (Recommended)**: Open **`mpvhub` Studio**, search for **Hold to Fast-Forward**, and click **Install**. Also bundled in the **mpvhub Official Essentials**, **Minimal Modern**, **Anime 4K + Danmaku**, and **Language Listening & Shadowing** Starter Packs.
- **CLI**:
  ```bash
  mpvhub install mpvhub/hold-speed
  ```

For standalone `mpv` without `mpvhub`, see **Manual Installation** in the Technical Details section below.

## Shortcuts & Usage

| Default Key | Action |
| --- | --- |
| `Alt+RIGHT` *(hold)* | Fast-forward while held (default `2.0x`); release to snap back to your previous playback speed |
| `Alt+Shift+RIGHT` | Cycle the hold-speed multiplier through `1.5x -> 2.0x -> 2.5x -> 3.0x` |

> All shortcuts can be customized visually inside **`mpvhub` Studio** without editing `input.conf`.

## Configuration

Edit all settings visually inside **`mpvhub` Studio** (changes take effect live while watching) or directly in `~~/script-opts/hold_speed.conf`:

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `hold_speed` | `1.25`–`4.0` x (step `0.25`) | `2.0` | Temporary playback speed applied while holding the trigger key. |
| `cycle_speeds` | comma-separated speeds (`1.25`–`4.0`) | `1.5,2.0,2.5,3.0` | Speed presets (deduplicated and sorted automatically) cycled by `Alt+Shift+RIGHT`. |
| `hold_threshold_ms` | `0`–`600` ms (step `20`; runtime `0`–`2000` ms) | `180` | Hold duration before fast-forward activates; set to `0` for immediate activation. |
| `short_press_action` | `none` \| `seek_forward` \| `toggle_pause` | `none` | Action executed when the trigger key is tapped and released before `hold_threshold_ms` (`Do Nothing`, `Seek Forward 5s`, or `Play / Pause`). |
| `show_osd` | `yes` \| `no` | `yes` | Display a colored OSD speed badge while fast-forwarding or cycling speeds. |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | On-screen message language (`auto` follows `mpvhub` Studio live via `user-data/mpvhub-locale`, or force Simplified Chinese `zh-CN` / English `en`). |
| `osd_color` | hex color | `#F59E0B` | Hex accent color for the OSD speed badge. |

<details>
<summary><strong>Technical Details & Manual Installation</strong></summary>

### Managed Keybindings & Script Messages

In `mpvhub`, default bindings are managed non-destructively (per-plugin overrides live in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Notes |
| --- | --- | --- |
| `Alt+RIGHT` | `script-binding hold_speed/hold` | `mode: hold` managed binding backed by a `{ complex = true }` key handler (`down`/`up` events) |
| `Alt+Shift+RIGHT` | `script-message mpvhub-hold-speed-cycle` | Cycles through sorted `cycle_speeds` presets (updates active speed immediately if boosting) |
| *(unbound)* | `script-message mpvhub-hold-speed-toggle` | Optional latched fast-forward toggle for one-handed use (pressing the hold key also unlatches) |

### Architecture & Runtime Notes

- Pure Lua L2 script (`scripts/hold_speed.lua`) with zero subprocesses and zero network access.
- Records the exact prior `speed` before activating boost and restores it cleanly on key release, `focused=false`, `window-minimized=true`, or `end-file`; cleans up all timers on `shutdown`.
- All options hot-reload via `mp.options.read_options` without restarting `mpv` (changing `hold_speed` while holding updates playback speed immediately).
- Publishes runtime state properties: `user-data/mpvhub-hold-speed-active`, `user-data/mpvhub-hold-speed-rate`, and `user-data/mpvhub-hold-speed-orig`.

### Manual Installation (Standalone `mpv >= 0.37`)

1. Copy [`scripts/hold_speed.lua`](scripts/hold_speed.lua) to `~~/scripts/hold_speed.lua`.
2. Copy [`script-opts/hold_speed.conf`](script-opts/hold_speed.conf) to `~~/script-opts/hold_speed.conf`.
3. Add the keybindings to `~~/input.conf`:

```ini
Alt+RIGHT script-binding hold_speed/hold
Alt+Shift+RIGHT script-message mpvhub-hold-speed-cycle
# Optional one-handed latched toggle:
# Alt+g script-message mpvhub-hold-speed-toggle
```

</details>

## License

MIT License — see [LICENSE](LICENSE).
