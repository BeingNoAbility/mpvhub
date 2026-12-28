# Bookmarks & A-B Loop / 时间书签与片段循环 (`mpvhub/bookmarks`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Save your favorite scenes, tricky dialogue lines, or study timestamps with one keypress and jump right back to them anytime. You can also manage bookmarks and repeat A-B clips directly from your phone.

一键收藏视频里的精彩画面或外语学习时间点，随时精准回跳；还支持直接在手机上查看书签列表、一键跳转，以及快捷设置 A-B 片段循环复读。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** (also included in the **mpvhub Official Essentials** and **Language Listening & Shadowing** Starter Packs).

在 **`mpvhub` 插件商店** 中一键安装即可直接使用（也已内置在「官方精选基础包」与「外语精听与跟读」套装中）。

## How to Use / 日常怎么用

### Keyboard Shortcuts / 电脑快捷键

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Alt+b` | Save a bookmark at the current timestamp / 在当前播放时间点添加书签 |
| `Alt+Shift+b` | Jump back to the previous bookmark / 跳转到上一个时间书签 |

### Phone Companion Remote / 手机伴侣联动

Scan the QR code in **`mpvhub`** on your trusted home Wi-Fi to control bookmarks and A-B loops from your phone:
在受信任的家庭 Wi-Fi 下扫描 **`mpvhub`** 二维码，手机端会自动出现「时间书签与片段循环」面板：

- **Quick bookmark button / 顶部快捷标点**：Tap **+Mark / +书签** in the header anytime to mark the current moment and see the total bookmark count for this video.
- **Bookmarks / 书签列表**：View every saved timestamp for the current video, tap any item to jump straight there, or delete bookmarks you no longer need.
- **A-B & Controls / A-B 与微调**：Tap **Cycle A-B Loop / 设置/切换 A-B 点** to set start point A, end point B, or turn looping off (with live A-B status), drop a new bookmark, toggle auto-resume, change bookmark order, or nudge the jump lead-in offset (`±0.5s`).

## Easy Settings & Privacy Notes / 常用设置与隐私说明

Customize everything visually inside **`mpvhub`** without editing any config file — even when `mpv` isn't open:
在 **`mpvhub`** 中可直接可视化调节以下设置（无需先打开 `mpv`，也无需手改配置文件）：

- **Jump lead-in / 跳转提前回退**：Automatically land slightly before the saved timestamp (0.5 seconds earlier by default, adjustable from -5s to +5s) so dialogue or action never gets cut off.
- **Auto-resume on jump / 跳转后自动续播**：Automatically start playing as soon as you jump to a bookmark (on by default).
- **Sort order / 书签排序**：List bookmarks chronologically along the video (default) or newest added first.
- **Quick cleanup / 一键清空**：Clear all bookmarks for the current video with one button inside `mpvhub`.
- **Optional sync credentials / 可选同步配置**：Includes optional fields for an encrypted HTTPS sync address and token; any token you enter is stored privately on your machine and never displayed back in plain text.
- **Privacy / 隐私说明**：All bookmarks are saved locally on your computer per video file, with zero accounts, zero cloud requirement, and zero telemetry.

---

<details>
<summary><strong>Technical Details / 技术细节（配置项、协议架构、手动安装与构建）</strong></summary>

### Architecture & Protocol / 协议与架构

- **Tier / Runtime**: L3 zero-dependency Go `ext-v1` extension (`cmd/mpvhub-bookmarks/main.go`) paired with a thin Lua bridge (`scripts/mpvhub_bookmarks/main.lua`), for vanilla `mpv >= 0.37`.
- **Local Transport & Watchdog**: Listens on a `0600` Unix domain socket (Linux/macOS) or loopback TCP `127.0.0.1:0` (Windows) with 64-hex Bearer token auth, registers once in `instances/<id>.json` and unregisters on exit, and exits automatically via parent PID + IPC EOF watchdog. Also supports offline `--admin-only` (`MPVHUB_EXT_MODE=admin-only`) via `extension.adminEntry` so `mpvhub Studio` can edit settings without starting `mpv` (zero `instances/*.json` registration, stdin EOF auto-exit).
- **Virtual Slot & Concurrency**: Declares `provides: ["slot:mpvhub.bookmarks"]`; runs concurrently with `uvu/uvu-anime` and `mpvhub/file-remote` inside the same `mpv` window.
- **Write-Only Secret Handling**: `syncToken` uses `0600` file permissions, 3-state semantics (leave blank to keep disk value, `clearSecrets` to clear, or set via `MPVHUB_BOOKMARKS_SYNC_TOKEN` env var — env secrets are never persisted to disk), and CAS 409 `secretsRedacted`.
- **Companion Primitives**:
  - `browser` tab (`searchable: false`, `initialLoad: true`, timestamp `badge`, `delete_bookmark` item action with confirmation).
  - `controls` tab (`metrics`, `toggles`, `sliders`, `selects`, `steppers` via `lead_in_delta`, `actions` for `add_bookmark` and `toggle_ab_loop`) + header `quickActions`.
  - Allowed Companion routes: `GET /ext/v1/companion/browse`, `POST /ext/v1/companion/select`.

### Managed Shortcuts & Script Messages / 托管按键与消息命令

| Default Key | Command |
| --- | --- |
| `Alt+b` | `script-message mpvhub-bookmarks-add` |
| `Alt+Shift+b` | `script-message mpvhub-bookmarks-prev` |

### Configuration & Storage / 配置与存储路径

- **Settings JSON**: `~~/script-opts/mpvhub_bookmarks.json` (`configMode: "0600"`)
- **Bookmarks Data**: `<UserCacheDir>/mpvhub-bookmarks/bookmarks.json` (`0600`, atomic replace)

| JSON Key | Default | Description |
| --- | --- | --- |
| `leadInSec` | `0.5` | Seconds to jump earlier than bookmark timestamp (`-5` to `5`, step `0.5`) |
| `autoResume` | `true` | Unpause playback automatically after jumping to a bookmark |
| `sortOrder` | `"time"` | `"time"` (ascending timestamp) or `"recent"` (newest created first) |
| `syncEndpoint` | `""` | Optional `https://` WebDAV sync URL |
| `syncToken` | `""` | Optional write-only secret (`0600`; also supports `MPVHUB_BOOKMARKS_SYNC_TOKEN` env var) |

Lua bridge options (`~~/script-opts/mpvhub_bookmarks.conf`): `daemon_path` (or `MPVHUB_BOOKMARKS_BIN`), `config_path`, `cache_dir`, `key_add`, `key_prev` (leave keys empty to use managed `inputBindings`).

### Building from Source & Manual Installation / 从源码构建与手动安装

Requires **Go 1.22+** (zero external dependencies), run from the repository root:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o mpvhub-bookmarks ./plugins/bookmarks/cmd/mpvhub-bookmarks

# Windows (no console window):
# CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o mpvhub-bookmarks.exe ./plugins/bookmarks/cmd/mpvhub-bookmarks
```

Copy `plugins/bookmarks/scripts/mpvhub_bookmarks/main.lua` and `mpvhub-bookmarks` (or `mpvhub-bookmarks.exe`) together into `~~/scripts/mpvhub_bookmarks/`, and add the `input.conf` bindings above.

### License / 开源许可

MIT License (see [LICENSE](LICENSE)). Clean-room implementation inspired by `po5/memo` and `occivink/seek-to`.

</details>
