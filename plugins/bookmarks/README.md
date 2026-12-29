# Bookmarks & A-B Loop (`mpvhub/bookmarks`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Save favorite moments, jump between timestamps, and loop A-B clips directly from `mpv` or your phone.

## Features

- **One-key timestamp bookmarks**: Mark scenes, dialogue lines, or study points in the active video (`Alt+b`) and step back through saved bookmarks (`Alt+Shift+b`) with configurable jump lead-in and optional auto-resume.
- **A-B loop with live Companion timestamps**: Cycle `mpv`'s native A-B loop right from your phone (set start point A, set end point B, or turn off) while seeing live formatted timestamps (`A 01:23.4`, `01:23.4 -> 01:45.0`, or `Off`) in both the Phone Companion and Studio Admin panels.
- **Full Phone Companion controls**: View every bookmark for the active video with timestamp badges, tap to jump immediately, delete bookmarks with confirmation, tap **+Mark** in the header, toggle Auto-Resume, switch sort order, or nudge jump lead-in in `±0.5s` steps.
- **Online & offline Admin settings**: Configure jump lead-in, auto-resume, sort order, and optional sync settings inside **`mpvhub` Studio** even when `mpv` is closed (offline `--admin-only` mode shows saved bookmark totals across files; online mode adds live tuning, active A-B status, and one-click current-file bookmark cleanup).
- **Local-first privacy & `0600` secret protection**: Bookmarks are stored locally per video file with zero accounts, zero cloud requirement, and zero telemetry. Optional WebDAV sync tokens are write-only protected (`0600` file permissions, never echoed back in plain text, with optional environment-variable injection).

## Requirements

- Stock **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`** (provides Studio Admin settings, Phone Companion remote, and prebuilt `mpvhub-bookmarks` binary installation)
- **Go 1.22+** (only needed if building the `mpvhub-bookmarks` binary from source; zero external Go dependencies)

## Installation

- **Plugin Store (Recommended)**: Open **`mpvhub` Studio**, search for **Bookmarks & A-B Loop**, and click **Install**. Also bundled in the **mpvhub Official Essentials** and **Language Listening & Shadowing** Starter Packs.
- **CLI**:
  ```bash
  mpvhub install mpvhub/bookmarks
  ```

For building from source and standalone manual setup, see **Technical Details & Manual Installation** below.

## Shortcuts & Usage

### Keyboard Shortcuts

| Default Key | Action |
| --- | --- |
| `Alt+b` | Save a bookmark at the current playback timestamp |
| `Alt+Shift+b` | Jump back to the previous bookmark in the current video |

> All shortcuts can be customized visually inside **`mpvhub` Studio** without editing `input.conf`.

### Phone Companion Remote

Enable **Phone Companion** in **`mpvhub`** on your trusted home Wi-Fi and scan the QR code to open the **Bookmarks & A-B Loop** panel:

- **Header Quick Action**: Shows the bookmark count for the active video with a **+Mark** button to drop a bookmark at the current timestamp.
- **Bookmarks Tab**: Lists all saved timestamps for the active video. Tap any item to jump straight there (respecting your jump lead-in and auto-resume settings), or delete bookmarks with confirmation.
- **A-B & Controls Tab**: Displays live bookmark count and live A-B loop timestamps, lets you tap **Cycle A-B Loop** or **Add Bookmark Here**, toggle **Auto-Resume**, switch sort order (`Timestamp` / `Recent`), and adjust **Lead-In** via slider or `±0.5s` stepper.

## Configuration

Edit settings visually inside **`mpvhub` Studio** — both live while `mpv` is playing and offline before opening `mpv`. Settings are saved to `~~/script-opts/mpvhub_bookmarks.json` (`0600` permissions), and bookmarks are stored locally at `<UserCacheDir>/mpvhub-bookmarks/bookmarks.json` (`0600`, atomic writes).

| JSON Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `leadInSec` | number (`-5` to `5` s, step `0.5`) | `0.5` | Seconds to jump earlier than a saved bookmark timestamp so dialogue or action is not cut off (negative values land slightly after). |
| `autoResume` | boolean | `true` | Automatically unpause playback after jumping to a bookmark. |
| `sortOrder` | `"time"` \| `"recent"` | `"time"` | Sort bookmarks chronologically by timestamp (`"time"`) or newest created first (`"recent"`). |
| `syncEndpoint` | string (`https://...`) | `""` | Optional HTTPS WebDAV sync URL (validated via **Validate Sync URL** in Studio). |
| `syncToken` | write-only secret | `""` | Optional sync token stored with `0600` permissions; never echoed in plain text. Leave blank to keep the existing disk value, or inject via `MPVHUB_BOOKMARKS_SYNC_TOKEN` (env secrets are never written to disk). |

<details>
<summary><strong>Technical Details & Manual Installation</strong></summary>

### Architecture & Protocol

- **Tier / Runtime**: L3 zero-dependency Go `ext-v1` extension (`cmd/mpvhub-bookmarks/main.go`) paired with a thin Lua bridge (`scripts/mpvhub_bookmarks/main.lua`) for stock `mpv >= 0.37`.
- **Local Transport & Watchdog**: Connects to `mpv` IPC with cold-start retry (up to 5s exponential backoff), listens on a `0600` Unix domain socket (Linux/macOS) or loopback TCP `127.0.0.1:0` (Windows) with 64-hex Bearer token auth, registers once in `instances/<id>.json` and unregisters on exit, and terminates cleanly via parent PID + IPC EOF watchdog.
- **Offline Admin Mode**: Supports `--admin-only` (`MPVHUB_EXT_MODE=admin-only`) via `extension.adminEntry` (`kind: binary`) so `mpvhub` Studio can inspect saved bookmark totals and edit/validate settings without starting `mpv` (zero `instances/*.json` registration, stdin EOF auto-exit).
- **Virtual Slot & Concurrency**: Declares `provides: ["slot:mpvhub.bookmarks"]` and runs concurrently alongside other `ext-v1` plugins such as `mpvhub/file-remote` and `uvu/uvu-anime` inside the same `mpv` window.
- **Write-Only Secret Semantics**: `syncToken` enforces `0600` permissions, 3-state updates (leave blank to retain disk value, clear via `clearSecrets`, or supply via `MPVHUB_BOOKMARKS_SYNC_TOKEN` without persisting to disk), and preserves unknown JSON keys on save.
- **Companion Primitives & Routes**: Exposes a `browser` tab (`searchable: false`, `initialLoad: true`, timestamp `badge`, `delete_bookmark` item action with confirmation), a `controls` tab (`metrics`, `toggles`, `sliders`, `selects`, `steppers` via `lead_in_delta`, `actions` for `add_bookmark` and `toggle_ab_loop`), and header `quickActions`. Allowed Companion routes: `GET /ext/v1/companion/browse`, `POST /ext/v1/companion/select`.

### Managed Keybindings & Script Messages

| Default Key | Command |
| --- | --- |
| `Alt+b` | `script-message mpvhub-bookmarks-add` |
| `Alt+Shift+b` | `script-message mpvhub-bookmarks-prev` |

### Lua Bridge Options (`~~/script-opts/mpvhub_bookmarks.conf`)

- `daemon_path`: Override the `mpvhub-bookmarks` executable path (also honors `MPVHUB_BOOKMARKS_BIN`).
- `config_path`: Override the settings JSON path (defaults to `~~/script-opts/mpvhub_bookmarks.json`).
- `cache_dir`: Override the bookmarks storage directory (defaults to `<UserCacheDir>/mpvhub-bookmarks`).
- `key_add`, `key_prev`: Optional direct keybindings for standalone use (leave empty when using `mpvhub` managed `inputBindings`).

### Building from Source & Manual Installation

Requires **Go 1.22+** (zero external dependencies), run from the repository root:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o mpvhub-bookmarks ./plugins/bookmarks/cmd/mpvhub-bookmarks

# Windows (no console window):
# CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o mpvhub-bookmarks.exe ./plugins/bookmarks/cmd/mpvhub-bookmarks
```

Copy `plugins/bookmarks/scripts/mpvhub_bookmarks/main.lua` and `mpvhub-bookmarks` (or `mpvhub-bookmarks.exe`) together into `~~/scripts/mpvhub_bookmarks/`, and add the keybindings above to `~~/input.conf`.

</details>

## License

MIT License — see [LICENSE](LICENSE). Clean-room implementation inspired by `po5/memo` and `occivink/seek-to`.
