# Remote Media Browser / 手机远程选片 (`mpvhub/file-remote`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Browse your computer's local movie, anime, and music folders right from your phone or tablet on the same Wi-Fi. Tap any file to play it immediately or add it to your playlist without getting off the couch.

躺在沙发上用手机或平板浏览电脑里的本地影视与音乐文件夹：支持多级目录翻找和文件名筛选，轻点即可立即切播或加入播放队列，再也不用起身碰键盘鼠标。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** (also included in the **mpvhub Official Essentials** and **Late-Night Cozy Bedside** Starter Packs).

> **Small note / 小提示**：This plugin uses **Python 3** already installed on your computer (no extra Python packages needed). On Windows, make sure Python 3 is installed if you haven't already.
>
> 本插件依赖电脑上自带或已安装的 **Python 3**（零第三方依赖，无需额外装包）；Windows 用户如尚未安装 Python 3，安装后即可自动运行。

## How to Use / 日常怎么用

No keyboard shortcuts to memorize — everything happens right on your **Phone Companion remote**!
无需记忆任何电脑快捷键，直接通过 **手机伴侣遥控器** 操作即可：

1. Open **`mpvhub`** on your computer while `mpv` is running, enable the **Phone Companion** remote on your trusted home Wi-Fi, and scan the QR code with your phone.
   打开电脑上的 **`mpvhub`**，在受信任的家庭 Wi-Fi 下开启**手机伴侣**并扫码连接。
2. Open the **File Remote / 手机远程选片** panel on your phone:
   - **Browse / 选片浏览**：Open folders and subfolders as deep as you like, filter filenames in the current folder, tap a file to play immediately, or tap **+Queue / +队列** to queue the next episode.
   - **Controls / 播放控制**：See what's playing, switch playback speed (`0.75x` – `2.0x`), jump to the previous or next item in your playlist, or toggle single-file loop (also pinned as a quick toggle at the top).

## Easy Settings & Privacy Notes / 常用设置与隐私说明

Adjust everything visually inside **`mpvhub`** without editing any config file — even before opening `mpv`:
在 **`mpvhub`** 中可直接可视化修改以下设置（无需先打开 `mpv`，也无需手动改配置文件）：

- **Media root folder / 影视根目录**：Pick which folder your phone can browse, with a one-click **Check Root Folder / 检测根目录** button to verify access.
- **Visible file types / 显示的媒体格式**：Customize which formats show up (supports MKV, MP4, WebM, AVI, MOV, FLAC, MP3, M4A, and Opus by default).
- **Sorting & hidden files / 排序与隐藏文件**：Sort alphabetically by name (default) or newest modified first, and choose whether to show hidden entries.
- **Loop & default speed / 单文件循环与倍速**：Toggle single-file loop and set your preferred playback speed live.

### Privacy & Local Network Safety / 隐私与安全说明

- **Only browses your video library by default / 默认仅限视频库目录**：Out of the box, it **only** opens your system video folder (`~/Videos` on Linux/Windows or `~/Movies` on macOS — or stays empty until you choose a folder). It **never** exposes your entire computer and strictly blocks navigating outside your chosen folder.
- **Use only on trusted home Wi-Fi / 仅建议在受信任的家庭 Wi-Fi 开启**：Phone remote stays strictly on your local network with zero cloud servers and zero telemetry. Turn on Phone Companion only on your own home Wi-Fi, never on public networks.

---

<details>
<summary><strong>Technical Details / 技术细节（配置项、协议架构、手动安装与构建）</strong></summary>

### Architecture & Protocol / 协议与架构

- **Tier / Runtime**: L3 cross-language zero-dependency Python 3 `ext-v1` extension (`scripts/mpvhub_file_remote/file_remote_server.py`) paired with a thin Lua bridge (`scripts/mpvhub_file_remote/main.lua`), for vanilla `mpv >= 0.37`.
- **Process Supervision**: Launched via `mpvhub ext-serve --mpv-pid <pid> --mpv-socket <ipc> --mpv-config-dir <dir> -- python3 file_remote_server.py --config <cfg>`. `ext-serve` handles cross-platform anti-zombie parent PID / IPC EOF watching, `0600` ready-file handshake, 64-hex `MPVHUB_EXT_SECRET` Bearer auth over loopback `127.0.0.1:0`, and `instances/<id>.json` lifecycle. Also supports offline `--admin-only` (`MPVHUB_EXT_MODE=admin-only`) via `extension.adminEntry` under isolated `python3 -I -B` so `mpvhub Studio` can configure folders and extensions without launching `mpv` (zero `instances/*.json`, zero `__pycache__`, stdin EOF auto-exit).
- **Path Containment**: All browse/select/enqueue requests resolve paths with `os.path.realpath` and reject any path escaping `root_dir` (including symlinks).
- **Virtual Slot & Concurrency**: Declares `provides: ["slot:media-browser"]`; runs concurrently alongside `uvu/uvu-anime` and `mpvhub/bookmarks` in the same `mpv` window.
- **Comment-Preserving `.conf` Saves**: `POST /ext/v1/admin/validate` accepts `currentDiskText` and returns `renderedText` preserving `#` comments and unexposed keys verbatim (`configMode: "0644"`).
- **Admin & Companion Capabilities**:
  - Admin `ExtPanel`: `tags` (`mediaExts`), `statusItems`, and `validate_root` action with `passDraftValues` + inline `fieldErrors`.
  - Companion primitives: `browser` (`initialLoad: true`, `searchable: true`, N-level breadcrumb drill-down, `DIR`/extension `badge`, `enqueue_file` item action) + `controls` (`metrics`, `toggles`, `selects`, `actions`) + header `quickActions`.
  - Allowed Companion routes: `GET /ext/v1/companion/browse`, `POST /ext/v1/companion/select`.

### Configuration / 配置文件 (`~~/script-opts/mpvhub_file_remote.conf`)

| Option Key | Default | Description |
| --- | --- | --- |
| `root_dir` | *(empty)* | Media browse root (falls back to `~/Videos` or `~/Movies` if present; otherwise unconfigured) |
| `media_exts` | `mkv,mp4,webm,avi,mov,flac,mp3,m4a,opus` | Comma-separated allowed file extensions |
| `show_hidden` | `no` | Include dot-prefixed hidden files/folders (`yes` / `no`) |
| `sort_by` | `name` | `name` (alphabetical) or `mtime` (newest modified first) |
| `loop_file` | `no` | Loop current file (`yes` / `no`) |
| `speed` | `1.00` | Playback speed (`0.25`–`4.0`, Studio range slider `0.5`–`2.0` step `0.25`) |
| `python_bin` *(Lua only)* | *(empty)* | Override Python binary (falls back to `MPVHUB_PYTHON_BIN`, then `python3` / Windows `python`) |
| `config_path` *(Lua only)* | *(empty)* | Optional override path to `.conf` file |

### System Dependencies & Manual Installation / 系统依赖与手动安装

- **Dependencies**: `mpvhub` binary (discovered via `MPVHUB_BIN` → `~~/.mpvhub/host.json` → `~~/.mpvhub/bin/` → `PATH`) and Python 3 (`python3` on Linux/macOS; `python` on Windows via `osOverrides`).
- **Manual Install**: Copy `plugins/file-remote/scripts/mpvhub_file_remote/` (both `main.lua` and `file_remote_server.py`) to `~~/scripts/mpvhub_file_remote/`, and optionally copy `plugins/file-remote/script-opts/mpvhub_file_remote.conf` to `~~/script-opts/mpvhub_file_remote.conf`.

### License / 开源许可

MIT License (see [LICENSE](LICENSE)). Clean-room implementation inspired by `cogentredtester/file-browser`.

</details>
