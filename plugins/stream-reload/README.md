# Auto Stream Reconnect (`mpvhub/stream-reload`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Automatically reconnect and resume playback when NAS, WebDAV, or HTTP streams stall or drop.

## Features

- **Automatic stall & disconnect recovery**: Monitors network streams for sustained buffering stalls (`paused-for-cache`), read errors, and premature disconnects (`eof-reached` / `end-file`), then reloads automatically without touching local files or videos that finish normally.
- **Multi-retry exponential backoff**: Retries up to `max_retries` consecutive times (default `5`) with exponential backoff (`retry_delay_sec * 1.5^(n-1)`, capped at `30s`) so dead links stop cleanly instead of looping forever.
- **Reliable position resume across retries**: Saves the last settled playback timestamp and keeps it intact even if subsequent retries fail before `file-loaded`, reloads via 2-argument `loadfile <path> replace` (compatible with both `mpv 0.37` and `0.38+`), seeks back to `time-pos` when seekable, and resumes playback automatically.
- **Safe against false triggers**: Detects network media via `demuxer-via-network` or URI schemes (`http(s)`, `smb`, `dav(s)`, `webdav(s)`, `ftp(s)`, `sftp`, `rtsp(s)`, `rtmp(s)`, `mms*`, `hls+`, `edl`, `udp`, `tcp`), ignores cache pauses while manually paused, enforces a 5-second end-of-file safety margin (fully compatible with `keep-open=yes`), and resets the retry counter after 3 seconds of healthy playback progress or when switching files.
- **One-key manual reload**: Press `Alt+r` anytime to immediately reload the active stream at the current position and reset the retry counter.

## Requirements

- Stock **`mpv >= 0.37.0`**.
- **`mpvhub >= 0.2.0`** for Plugin Store installation, visual settings, and managed shortcuts.

## Installation

### mpvhub Plugin Store (Recommended)

Open **`mpvhub` Studio**, search for **Auto Stream Reconnect**, and click **Install**. It is also included in the **Minimal Modern** and **Cinema HDR** Starter Packs.

### mpvhub CLI

```bash
mpvhub install mpvhub/stream-reload
```

### Manual Installation (Standalone `mpv`)

1. Copy [`scripts/stream_reload.lua`](scripts/stream_reload.lua) to `~~/scripts/stream_reload.lua`.
2. Copy [`script-opts/stream_reload.conf`](script-opts/stream_reload.conf) to `~~/script-opts/stream_reload.conf`.
3. Add the keybindings below to `~~/input.conf`:

```ini
Alt+r script-message mpvhub-stream-reload-now
Alt+Shift+r script-message mpvhub-stream-reload-toggle
```

## Shortcuts & Usage

In `mpvhub`, default bindings are managed non-destructively and can be rebound visually in Studio (overrides are stored in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Action |
| --- | --- | --- |
| `Alt+r` | `script-message mpvhub-stream-reload-now` | Reset retries and immediately reload the current stream at its current timestamp |
| `Alt+Shift+r` | `script-message mpvhub-stream-reload-toggle` | Toggle automatic stream reconnect on or off (cancels pending stall/retry timers) |

## Configuration

Edit all options visually in **`mpvhub` Studio** (changes hot-reload live during playback without restarting `mpv`) or edit `~~/script-opts/stream_reload.conf` directly:

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `enabled` | bool (`yes` \| `no`) | `yes` | Master switch for automatic stream reconnection |
| `stall_timeout_sec` | integer (`3`–`60` s, step `1`) | `10` | Seconds spent in `paused-for-cache` before triggering a reconnect |
| `reload_on_premature_eof` | bool (`yes` \| `no`) | `yes` | Reconnect when a network stream stops well before `duration` (or when a live stream drops) |
| `max_retries` | integer (`1`–`20`, step `1`) | `5` | Maximum consecutive retry attempts before stopping |
| `retry_delay_sec` | integer (`1`–`15` s, step `1`) | `2` | Initial wait before reconnecting (exponential backoff up to `30s`) |
| `show_osd` | bool (`yes` \| `no`) | `yes` | Show OSD notifications during stalls, retries, and toggles |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | On-screen message language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd_color` | hex color | `#34D399` | Accent color for OSD messages |

### Runtime Properties

Publishes live runtime properties: `user-data/mpvhub-stream-reload-enabled`, `user-data/mpvhub-stream-reload-retries`, and `user-data/mpvhub-stream-reload-status` (`idle`, `stalled`, `reconnecting`, or `exhausted`).

## License

MIT License — see [LICENSE](LICENSE).
