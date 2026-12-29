# Remote Media Browser (`mpvhub/file-remote`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Browse local media folders and switch or queue videos right from your phone on the same Wi-Fi.

## Features

- **Phone Companion media browser**: Navigate nested folders and subfolders with breadcrumb drill-down, filter filenames in the current directory, see file sizes and format badges (`DIR`, `MKV`, `MP4`, etc.), tap any file to play immediately, or tap **+Queue** to append it to your playlist.
- **Live `mpv` playback sync**: Automatically syncs the active file, playback speed, and single-file loop state from `mpv` on demand (using native Unix domain sockets on Linux/macOS and overlapped Windows named pipes on Windows) so your phone always reflects changes made inside `mpv`.
- **Windows drive roots & hidden/system filtering**: Safely supports Windows drive roots (such as `C:\` or `D:\`) as your media root without treating the drive root itself as hidden, while filtering out dot-prefixed entries and Windows `HIDDEN`/`SYSTEM` files and folders beneath the root whenever `show_hidden` is off.
- **Strict root directory confinement**: Defaults conservatively to `~/Videos` (Linux/Windows) or `~/Movies` (macOS) if present — or stays unconfigured until you choose a folder. Every browse, play, and queue request resolves paths with `realpath` and strictly blocks traversal (`..`), symlinks escaping the configured root, and disallowed file extensions.
- **Offline & online Admin settings**: Configure your media root folder, allowed extensions, sorting, and defaults inside **`mpvhub` Studio** even before opening `mpv` (with a one-click **Check Root Folder** button and comment-preserving `.conf` saves).
- **Zero third-party Python dependencies**: Powered by Python 3's standard library and supervised by `mpvhub ext-serve` for clean cross-platform startup and shutdown with zero leftover processes.

## Requirements

- Stock **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`** (provides `mpvhub ext-serve`, Studio Admin settings, and the Phone Companion remote)
- **Python 3** (standard library only; no `pip` packages required — uses `python3` on Linux/macOS and `python` on Windows)

## Installation

- **Plugin Store (Recommended)**: Open **`mpvhub` Studio**, search for **Remote Media Browser**, and click **Install**. Also bundled in the **mpvhub Official Essentials** and **Late-Night Cozy Bedside** Starter Packs.
- **CLI**:
  ```bash
  mpvhub install mpvhub/file-remote
  ```

For standalone setup notes, see **Technical Details & Manual Installation** below.

## Usage

No desktop keyboard shortcuts are required — everything works directly from the **`mpvhub` Phone Companion**:

1. Launch `mpv` and open **`mpvhub` Studio** on your computer.
2. Enable **Phone Companion** on your trusted home Wi-Fi and scan the QR code with your phone or tablet.
3. Open the **Remote Media Browser** panel on your phone:
   - **Header**: Shows your current root folder name and a quick toggle (`Loop:On` / `Loop:Off`).
   - **Browse Tab**: Drill down into folders, filter filenames in the current folder, tap any media file to play immediately, or tap **+Queue** to queue the next episode.
   - **Controls Tab**: Shows the currently playing file, toggles **Loop File**, switches playback **Speed** (`0.75x`, `1.0x`, `1.25x`, `1.5x`, `2.0x`), and jumps to the **Prev** or **Next** playlist item.

### Local Network & Security Notes

- **Scoped to your chosen media folder**: Out of the box, Remote Media Browser only exposes your OS video library (`~/Videos` or `~/Movies`, if present) or remains empty until you pick a folder. It never exposes your whole computer, and phones connected over Companion cannot change `root_dir`, `media_exts`, or `show_hidden`.
- **Trusted home Wi-Fi only**: All browsing and playback controls stay strictly on your local network with zero cloud servers and zero telemetry. Only enable Phone Companion on a trusted home network — never on public Wi-Fi.

## Configuration

Edit settings visually inside **`mpvhub` Studio** (works both live while `mpv` is running and offline before launching `mpv`) or directly in `~~/script-opts/mpvhub_file_remote.conf`. Saving from Studio preserves your `#` comments and unknown keys verbatim (`configMode: "0644"`).

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `root_dir` | string (directory path) | *(empty)* | Media root folder accessible from your phone. Falls back to `~/Videos` or `~/Movies` if present; otherwise stays unconfigured until set. |
| `media_exts` | comma-separated alphanumeric extensions | `mkv,mp4,webm,avi,mov,flac,mp3,m4a,opus` | Allowed file extensions displayed and playable through the remote browser. |
| `show_hidden` | `yes` \| `no` | `no` | Include dot-prefixed entries and Windows hidden/system entries beneath `root_dir`. |
| `sort_by` | `name` \| `mtime` | `name` | Sort folders and files alphabetically (`name`) or newest modified first (`mtime`). |
| `loop_file` | `yes` \| `no` | `no` | Loop the currently playing file (`loop-file=inf`). |
| `speed` | `0.5`–`2.0` x (step `0.25` in Studio; runtime `0.25`–`4.0` x) | `1.00` | Playback speed synchronized with `mpv`. |

<details>
<summary><strong>Technical Details & Manual Installation</strong></summary>

### Architecture & Protocol

- **Tier / Runtime**: L3 cross-language zero-dependency Python 3 `ext-v1` extension (`scripts/mpvhub_file_remote/file_remote_server.py`) paired with a thin Lua bridge (`scripts/mpvhub_file_remote/main.lua`) for stock `mpv >= 0.37`.
- **Process Supervision**: Launched via `mpvhub ext-serve --mpv-pid <pid> --mpv-socket <ipc> --mpv-config-dir <dir> -- <python> file_remote_server.py --config <cfg>`. `ext-serve` provides cross-platform anti-zombie parent PID / IPC EOF watching, `0600` ready-file handshakes, 64-hex `MPVHUB_EXT_SECRET` Bearer auth over loopback `127.0.0.1:0`, and `instances/<id>.json` lifecycle management.
- **Offline Admin Mode**: Supports `--admin-only` (`MPVHUB_EXT_MODE=admin-only`) via `extension.adminEntry` (`kind: python`) under isolated `python3 -I -B` so `mpvhub` Studio can configure folders and extensions without launching `mpv` (zero `instances/*.json`, zero `__pycache__`, stdin EOF auto-exit).
- **Security & Path Containment**: All browse, select, and enqueue operations reject control/NUL characters, drive-prefixed or absolute paths, `..` traversal, and symlinks resolving outside `root_dir` via `os.path.realpath` + `os.path.commonpath`. Hidden/system checks skip `root_dir` itself (supporting Windows drive roots such as `C:\`) while enforcing hidden/system filtering on every segment below `root_dir`. Companion tuning (`POST /ext/v1/companion/tune`) allows only `loopFile`, `speed`, `sortBy`, and `clientSeq`.
- **Virtual Slot & Concurrency**: Declares `provides: ["slot:media-browser"]` and runs concurrently alongside `mpvhub/bookmarks` and `uvu/uvu-anime` inside the same `mpv` window.
- **Admin & Companion Capabilities**:
  - Admin panel: `tags` (`mediaExts`), `statusItems`, and `validate_root` action (`passDraftValues` + inline `fieldErrors`), plus comment-preserving `.conf` `renderedText` saves.
  - Companion primitives: `browser` (`initialLoad: true`, `searchable: true`, N-level breadcrumb drill-down, `DIR`/extension `badge`, `enqueue_file` item action) + `controls` (`metrics`, `toggles`, `selects`, `actions`) + header `quickActions`.
  - Allowed Companion routes: `GET /ext/v1/companion/browse`, `POST /ext/v1/companion/select`.

### Lua Bridge-Only Options (`~~/script-opts/mpvhub_file_remote.conf`)

- `python_bin`: Override the Python 3 executable path (falls back to `MPVHUB_PYTHON_BIN`, then `python3` on Linux/macOS or `python` on Windows).
- `config_path`: Optional override path to the `.conf` file.

### Manual Installation

1. Ensure the `mpvhub` binary (discovered via `MPVHUB_BIN` -> `~~/.mpvhub/host.json` -> `~~/.mpvhub/bin/` -> `PATH`) and Python 3 (`python3` on Linux/macOS, `python` on Windows) are available.
2. Copy `plugins/file-remote/scripts/mpvhub_file_remote/` (both `main.lua` and `file_remote_server.py`) to `~~/scripts/mpvhub_file_remote/`.
3. Optionally copy [`script-opts/mpvhub_file_remote.conf`](script-opts/mpvhub_file_remote.conf) to `~~/script-opts/mpvhub_file_remote.conf`.

</details>

## License

MIT License — see [LICENSE](LICENSE). Clean-room implementation inspired by `cogentredtester/file-browser`.
