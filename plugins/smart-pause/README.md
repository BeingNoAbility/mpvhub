# Smart Pause on Minimize (`mpvhub/smart-pause`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Automatically pause video playback when minimized and resume when restored, without interrupting audio-only listening.

## Features

- **Automatic pause & resume**: Pauses playback when you minimize the `mpv` window and resumes seamlessly when you restore it, with a brief configurable grace delay (default `150 ms`) so window animations do not cause you to miss frames.
- **Respects manual pauses strictly**: Tracks pause ownership with an internal transition state machine — if you manually pause or unpause a video, the plugin clears ownership immediately and never overrides your intent.
- **Optional pause on window focus loss**: Can also pause when switching to another application (`pause_on_unfocus=no` by default; best kept off on multi-monitor setups). Only observes the `focused` property while enabled.
- **Audio-only and album-art protection**: With `video_only=yes` (default), verifies that an active non-`albumart` video track is present, so music and podcasts (even with embedded cover art) keep playing uninterrupted.
- **Lightweight and 100% local**: Pure Lua script with live option hot-reload, live `mpvhub` locale sync, zero subprocesses, and zero network access.

## Requirements

- Stock **`mpv >= 0.37.0`**.
- **`mpvhub >= 0.2.0`** for Plugin Store installation, visual settings, and managed shortcuts.

## Installation

### mpvhub Plugin Store (Recommended)

Open **`mpvhub` Studio**, search for **Smart Pause on Minimize**, and click **Install**. It is also included in the **Minimal Modern**, **Late-Night Cozy Bedside**, and **Low-Power Laptop** Starter Packs.

### mpvhub CLI

```bash
mpvhub install mpvhub/smart-pause
```

### Manual Installation (Standalone `mpv`)

1. Copy [`scripts/smart_pause.lua`](scripts/smart_pause.lua) to `~~/scripts/smart_pause.lua`.
2. Copy [`script-opts/smart_pause.conf`](script-opts/smart_pause.conf) to `~~/script-opts/smart_pause.conf`.
3. Add the keybinding below to `~~/input.conf`:

```ini
Alt+m script-message mpvhub-smart-pause-toggle
```

## Shortcuts & Usage

In `mpvhub`, default bindings are managed non-destructively and can be rebound visually in Studio (overrides are stored in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Action |
| --- | --- | --- |
| `Alt+m` | `script-message mpvhub-smart-pause-toggle` | Toggle automatic pause and resume on or off (cancels any pending resume timer) |

## Configuration

Edit all options visually in **`mpvhub` Studio** (changes hot-reload live during playback without restarting `mpv`) or edit `~~/script-opts/smart_pause.conf` directly:

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `enabled` | bool (`yes` \| `no`) | `yes` | Master switch for automatic pause and resume |
| `pause_on_minimize` | bool (`yes` \| `no`) | `yes` | Automatically pause when `window-minimized` becomes `true` |
| `pause_on_unfocus` | bool (`yes` \| `no`) | `no` | Also pause when the `mpv` window loses focus |
| `auto_resume` | bool (`yes` \| `no`) | `yes` | Automatically resume playback when restoring a window paused by this plugin |
| `video_only` | bool (`yes` \| `no`) | `yes` | Trigger only when a real video track is selected (ignores audio-only files and `albumart`) |
| `resume_delay_ms` | integer (`0`–`1000` in Studio; clamped `0`–`2000` ms) | `150` | Brief grace delay before unpausing after restoring the window |
| `show_osd` | bool (`yes` \| `no`) | `yes` | Show OSD status notice when toggling with `Alt+m` |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | On-screen message language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd_color` | hex color | `#60A5FA` | Accent color for OSD messages |

### Runtime Properties

Publishes live runtime properties: `user-data/mpvhub-smart-pause-enabled` and `user-data/mpvhub-smart-pause-auto-paused`.

## License

MIT License — see [LICENSE](LICENSE).
