# Sleep Timer & Gentle Fade (`mpvhub/sleep-timer`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Set a bedtime countdown or stop after the current episode, smoothly fading out volume before pausing.

## Features

- **Timed countdown & end-of-episode modes**: Cycle quick countdown presets (`15 -> 30 -> 45 -> 60 min -> Cancel`) or arm **Stop after current episode** so playlists do not advance into the next video.
- **Smooth volume fade-out**: Gently lowers volume over the final seconds before finishing (default `15s`, configurable from `0` to `60s`) so audio never cuts off abruptly.
- **Clean `keep-open` and volume restoration**:
  - Original volume is restored automatically if you cancel (`Alt+x`), seek backward out of the fade window, unpause after a faded pause, load a new file, or quit `mpv` (without overriding manual volume edits).
  - End-of-episode mode sets `file-local-options/keep-open=always` while armed and cleanly restores your previous `keep-open` setting when finished, cancelled, or resumed.
- **In-player safety only**: When time expires, the plugin only pauses playback (`pause`, default) or closes `mpv` (`quit`). It never shuts down, sleeps, or runs OS power commands on your computer.
- **Gentle OSD reminders & live locale sync**: Optional on-screen notices at ~1 minute remaining and when fade-out begins, following `mpvhub` Studio's language live. Pure Lua with zero subprocesses and zero network access.

## Requirements

- Stock **`mpv >= 0.37.0`**.
- **`mpvhub >= 0.2.0`** for Plugin Store installation, visual settings, and managed shortcuts.

## Installation

### mpvhub Plugin Store (Recommended)

Open **`mpvhub` Studio**, search for **Sleep Timer & Gentle Fade**, and click **Install**. It is also included in the **Late-Night Cozy Bedside** and **Low-Power Laptop** Starter Packs.

### mpvhub CLI

```bash
mpvhub install mpvhub/sleep-timer
```

### Manual Installation (Standalone `mpv`)

1. Copy [`scripts/sleep_timer.lua`](scripts/sleep_timer.lua) to `~~/scripts/sleep_timer.lua`.
2. Copy [`script-opts/sleep_timer.conf`](script-opts/sleep_timer.conf) to `~~/script-opts/sleep_timer.conf`.
3. Add the keybindings below to `~~/input.conf`:

```ini
Alt+t script-message mpvhub-sleep-timer-cycle
Alt+Shift+t script-message mpvhub-sleep-timer-end-of-file
Alt+x script-message mpvhub-sleep-timer-cancel
# Optional commands:
# Alt+i script-message mpvhub-sleep-timer-status
# Alt+y script-message mpvhub-sleep-timer-start 45
```

## Shortcuts & Usage

In `mpvhub`, default bindings are managed non-destructively and can be rebound visually in Studio (overrides are stored in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Action |
| --- | --- | --- |
| `Alt+t` | `script-message mpvhub-sleep-timer-cycle` | Cycle countdown presets (`15 -> 30 -> 45 -> 60 min -> Cancel`) |
| `Alt+Shift+t` | `script-message mpvhub-sleep-timer-end-of-file` | Toggle stop after the current episode |
| `Alt+x` | `script-message mpvhub-sleep-timer-cancel` | Cancel the active timer and restore original volume |
| *(unbound)* | `script-message mpvhub-sleep-timer-status` | Show current timer mode or remaining time on OSD |
| *(unbound)* | `script-message mpvhub-sleep-timer-start [minutes\|eof\|off\|cancel]` | Start `default_minutes` (if omitted), custom minutes, `eof`, or cancel |

## Configuration

Edit all options visually in **`mpvhub` Studio** (changes hot-reload live during playback without restarting `mpv`) or edit `~~/script-opts/sleep_timer.conf` directly:

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `default_minutes` | integer (`5`–`180` in Studio; clamped `1`–`720` min) | `30` | Default countdown length when started via `mpvhub-sleep-timer-start` without arguments |
| `presets_minutes` | string (comma-separated positive minutes) | `15,30,45,60` | Countdown steps cycled by `Alt+t` |
| `fade_seconds` | integer (`0`–`60` s, step `5`) | `15` | Volume fade-out window before finishing (`0` disables fading) |
| `finish_action` | `pause` \| `quit` | `pause` | In-player action when the timer ends (`pause` playback or `quit` mpv) |
| `show_countdown_osd` | bool (`yes` \| `no`) | `yes` | Show OSD notices at ~1 minute remaining and when fade-out starts |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | On-screen message language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd_color` | hex color | `#B39DDB` | Accent color for OSD messages |

### Runtime Properties & Slot

- Provides virtual slot `slot:mpvhub.sleep-timer`.
- Publishes live runtime properties: `user-data/mpvhub-sleep-timer-mode`, `user-data/mpvhub-sleep-timer-remaining`, `user-data/mpvhub-sleep-timer-fading`, and `user-data/mpvhub-sleep-timer-saved-volume`.

## License

MIT License — see [LICENSE](LICENSE).
