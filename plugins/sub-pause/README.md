# Language Listening Assistant (`mpvhub/sub-pause`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Auto-pause at each subtitle line, replay sentences with one key, and practice blind listening with quick subtitle peek.

## Features

- **Per-subtitle auto-pause**: Automatically pauses at the end of every subtitle line (`pause-mode=end`, default) or right as each new line appears (`pause-mode=start`), turning any subtitled video into a shadowing and listening drill.
- **Seamless back-to-back Line 1 replay**: When two subtitles appear back-to-back with no gap and auto-pause triggers at the end of Line 1 (just as Line 2 arrives), pressing Replay (`Alt+p`) replays **Line 1** (the line that just finished) rather than jumping to Line 2. Includes configurable lead-in padding (`replay-padding`, default `0.05s`) so the first syllable is never clipped.
- **Short flash-subtitle filter**: Measures subtitle duration in actual media playback time (`playback-time` / `time-pos`) rather than wall-clock time, skipping brief flashes shorter than `min-duration` (default `0.25s`) even if you manually pause mid-line.
- **Blind-listening & timed peek modes**: Hide subtitles (`Alt+h`) while keeping line tracking and auto-pause fully active, then tap Peek (`Alt+Shift+h`) to reveal subtitles briefly (`2.5s` by default, up to `30s`) before hiding them again automatically.
- **Zero-dependency live MuJS script**: Runs 100% locally inside `mpv` with zero external dependencies and zero network access. In `mpvhub`, options are auto-discovered from `mp.options.read_options` (preserving preexisting user settings) and hot-reloaded live via `mpvhub-script-opts-updated`.

## Requirements

- Stock **`mpv >= 0.37.0`** (with built-in MuJS JavaScript support).
- **`mpvhub >= 0.2.0`** for Plugin Store installation, visual settings, and managed shortcuts.

## Installation

### mpvhub Plugin Store (Recommended)

Open **`mpvhub` Studio**, search for **Language Listening Assistant**, and click **Install**. It is also included in the **mpvhub Official Essentials** and **Language Listening & Shadowing** Starter Packs.

### mpvhub CLI

```bash
mpvhub install mpvhub/sub-pause
```

### Manual Installation (Standalone `mpv`)

1. Copy [`scripts/sub_pause.js`](scripts/sub_pause.js) to `~/.config/mpv/scripts/sub_pause.js` (Linux/macOS) or `%APPDATA%\mpv\scripts\sub_pause.js` (Windows).
2. Optionally copy [`script-opts/sub_pause.conf`](script-opts/sub_pause.conf) to `~~/script-opts/sub_pause.conf`.
3. Add the keybindings below to `~~/input.conf` (or configure `toggle-key` / `resume-key` / `replay-key` / `peek-key` in `sub_pause.conf`):

```ini
Alt+n script-message mpvhub-sub-pause-toggle
Alt+Shift+n script-message mpvhub-sub-pause-resume
Alt+p script-message mpvhub-sub-pause-replay
Alt+h script-message mpvhub-sub-pause-blind-toggle
Alt+Shift+h script-message mpvhub-sub-pause-peek
```

## Shortcuts & Usage

In `mpvhub`, default bindings are managed non-destructively and can be rebound visually in Studio (overrides are stored in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Action |
| --- | --- | --- |
| `Alt+n` | `script-message mpvhub-sub-pause-toggle` | Toggle automatic pause at each subtitle boundary |
| `Alt+Shift+n` | `script-message mpvhub-sub-pause-resume` | Resume playback to the next subtitle line |
| `Alt+p` | `script-message mpvhub-sub-pause-replay` | Replay the current or just-completed subtitle line |
| `Alt+h` | `script-message mpvhub-sub-pause-blind-toggle` | Toggle blind-listening mode (hide or show subtitles) |
| `Alt+Shift+h` | `script-message mpvhub-sub-pause-peek` | Temporarily reveal hidden subtitles for `peek-duration` seconds |

## Configuration

Adjust any option visually in **`mpvhub` Studio** (applied live via `script-message mpvhub-script-opts-updated` without restarting `mpv`) or edit `~~/script-opts/sub_pause.conf` directly:

| Option Key | Type | Default | Description |
| --- | --- | --- | --- |
| `auto-pause` | bool (`yes` \| `no`) | `no` | Enable automatic pause at subtitle boundaries on startup |
| `pause-mode` | `end` \| `start` | `end` | Pause when a subtitle line ends (`end`) or when a new line appears (`start`) |
| `min-duration` | number (seconds) | `0.25` | Minimum media playback duration before auto-pause triggers in `end` mode |
| `osd-language` | `auto` \| `zh-CN` \| `en` | `auto` | On-screen message language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd-color` | hex color | `#5FA8FF` | Hex accent color for OSD messages |
| `blind-mode` | bool (`yes` \| `no`) | `no` | Start with subtitles hidden while keeping subtitle boundary tracking active |
| `peek-duration` | number (seconds, max `30`) | `2.5` | Seconds to temporarily show subtitles when peeking |
| `replay-padding` | number (seconds) | `0.05` | Lead-in seconds before the subtitle start when replaying |
| `toggle-key` | string | *(empty)* | Optional direct toggle key override (leave empty when using managed `inputBindings`) |
| `resume-key` | string | *(empty)* | Optional direct resume key override |
| `replay-key` | string | *(empty)* | Optional direct replay key override |
| `peek-key` | string | *(empty)* | Optional direct peek key override |

### Runtime Properties

Publishes live runtime properties: `user-data/mpvhub-sub-pause-enabled`, `user-data/mpvhub-sub-pause-mode`, `user-data/mpvhub-sub-pause-blind`, `user-data/mpvhub-sub-pause-peeking`, `user-data/mpvhub-sub-pause-last-trigger`, and `user-data/mpvhub-sub-pause-last-replay`.

## License

MIT License — see [LICENSE](LICENSE). Clean-room implementation inspired by `benjamin-v/sub-pause`.
