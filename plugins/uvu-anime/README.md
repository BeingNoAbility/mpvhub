# UvU Anime (`uvu/uvu-anime`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Cross-platform Danmaku (Dandanplay & local Bilibili XML) + Bangumi episode comments & reviews HUD and Phone Companion for stock `mpv`.

## Features

- **3-tier lossless danmaku rendering** (never breaks primary subtitles):
  1. **`sub-add` mode**: Used when no primary subtitle is active (`sid == no`) and `sub-visibility` is on — generates aspect-aware native libass `\move()` tracks while saving and restoring `sub-ass-override`.
  2. **`secondary-sub` mode (`mpv >= 0.39`)**: Used when a primary subtitle is active and `secondary-sid` is free — mounts danmaku on `secondary-sid` with `secondary-sub-ass-override=no` (auto-restored on exit, track switch, or user claim).
  3. **`osd-pos` mode (universal fallback / `mpv 0.37–0.38`)**: Automatically activates when `secondary-sid` is unavailable/occupied or `sub-visibility=no`, rendering via adaptive 60 FPS (4 Hz paused) `osd-overlay("ass-events")` inside the safe zone (default top 78%).
- **Local `.xml` & online Dandanplay danmaku**:
  - Automatically loads sidecar Bilibili `.xml` / `.danmaku.xml` files next to your video 100% offline with zero network traffic.
  - Matches online Dandanplay danmaku via 16 MiB prefix MD5 hash, filename, and file size, with a 7-day local disk cache.
  - Built-in offline Simplified/Traditional Chinese conversion (zero external dependencies), 5-second duplicate spam merging (`text xN`), cross-script keyword & `re:` regex filtering, source filtering, and scroll/top/bottom/colored toggles.
- **Bangumi episode comments & show reviews**:
  - On-screen OSD drawer (`Shift+c`) for episode discussions and long-form reviews with Default / Hot / Latest sorting, BBCode rich text, spoiler masks, lazy on-demand loading, and optional auto-pause.
  - Connects directly to official Bangumi endpoints (`OFFICIAL`) by default (images direct from `lain.bgm.tv`), with optional `GATEWAY` fallback and a 5-minute `GATEWAY -> OFFICIAL` circuit breaker.
- **Live Phone Companion (via `mpvhub`)**:
  - Scan the QR code in `mpvhub` on your trusted local Wi-Fi to access a header Show/Hide danmaku quick action plus 4 tabs:
    - **Comments**: Read Bangumi episode discussions on your phone, switch Default / Hot / Latest sorting, and tap to reveal spoilers.
    - **Reviews**: Browse and read full Bangumi show reviews.
    - **Match**: Search by title or Bangumi subject ID to rebind Bangumi comments or Dandanplay danmaku.
    - **Tune**: Live session-only controls (zero disk writes) for danmaku toggle, opacity, font size, and `+/-0.5s` timing offset.
- **Offline & live Admin Studio settings**:
  - Configure appearance, filters, data sources, and shortcuts visually in `mpvhub` Studio even when `mpv` is closed (`--admin-only` offline mode), with one-click **Test Connection** (validates unsaved draft values) and **Clear Local Cache**. When `mpv` is running, visual changes preview live.

## Requirements

- Stock **`mpv >= 0.37.0`** (`mpv >= 0.39` recommended for `secondary-sid` rendering alongside primary subtitles).
- **`mpvhub >= 0.2.0`** for Plugin Store installation, Studio visual settings, and Phone Companion.
- **Go 1.26+** only if building the zero-dependency `uvu-anime` daemon binary from source.

## Installation

### mpvhub Plugin Store (Recommended)

Open **`mpvhub` Studio**, search for **UvU Anime**, and click **Install**. It is also included in the **Anime 4K + Danmaku** Starter Pack.

### mpvhub CLI

```bash
mpvhub install uvu/uvu-anime
```

### Building from Source & Manual Installation (Standalone `mpv`)

Build the zero-dependency Go daemon from the repository root:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o uvu-anime ./plugins/uvu-anime/cmd/uvu-anime

# Windows (no console window):
# CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o uvu-anime.exe ./plugins/uvu-anime/cmd/uvu-anime
```

Install into `mpv`'s `scripts/uvu/` folder (keeping `main.lua` and `uvu-anime(.exe)` side-by-side):

```bash
# Linux / macOS
mkdir -p ~/.config/mpv/scripts/uvu
cp plugins/uvu-anime/uvu_plugin.lua ~/.config/mpv/scripts/uvu/main.lua
cp uvu-anime ~/.config/mpv/scripts/uvu/uvu-anime
# macOS unsigned binary quarantine removal:
# xattr -dr com.apple.quarantine ~/.config/mpv/scripts/uvu/uvu-anime

# Windows: copy uvu_plugin.lua as main.lua alongside uvu-anime.exe in
# %APPDATA%\mpv\scripts\uvu\ (or <mpv_dir>\portable_config\scripts\uvu\)
```

Or launch directly during development (`--script` discovers `uvu-anime` in the same directory):

```bash
mpv --script=./plugins/uvu-anime/uvu_plugin.lua /path/to/video.mkv
```

## Shortcuts & Usage

All main shortcuts are configurable in **`mpvhub` Studio** or `~~/script-opts/uvu_plugin.conf` (explicit `Shift+` notation is used by default and remains backward-compatible with legacy uppercase bindings like `C`, `M`, `D`, `J`, `Alt+J`). Set any shortcut to empty to disable it.

| Default Key | Option Key | Action |
| --- | --- | --- |
| `Shift+c` | `key_comments` | Open or close the Bangumi episode comments & reviews OSD drawer |
| `Shift+m` | `key_manual` | Open the manual Danmaku / Bangumi match selector |
| `Shift+d` | `key_danmaku` | Toggle danmaku visibility *(overrides mpv's built-in `Shift+D` deband key; customize or clear anytime)* |
| `Alt+[` / `Alt+]` | `key_offset_minus` / `key_offset_plus` | Shift danmaku timing `-0.5s` earlier or `+0.5s` later |
| `j` / `Shift+j` | `key_sub_next` / `key_sub_prev` | Cycle primary subtitle tracks while automatically skipping the injected UvU danmaku track |
| `Alt+j` / `Alt+Shift+j` | `key_sec_sub_next` / `key_sec_sub_prev` | Cycle secondary subtitle tracks (`mpv >= 0.39`) while skipping the UvU danmaku track |
| *(empty)* | `key_studio` | Optional standalone shortcut to launch `mpvhub` Studio (empty by default because `mpvhub.lua` binds `Ctrl+,`; also exposes `script-message uvu-open-studio`) |

### Inside the Comments & Matcher OSD Drawer

- **Navigate**: `Up`/`Down` or mouse wheel to scroll, `Left`/`Right` to switch tabs or pages, `Tab` to switch match target, `PgUp`/`PgDn` to flip pages, `1`–`8` for quick pick, `Enter` to open/confirm, `Backspace` to go back, `Esc` to close.
- **Actions**: `S` to cycle comment sort (`Default` / `Hot` / `Latest`), `P` to toggle spoiler masks, `O` to open the Bangumi page in your browser, `B` to re-match Bangumi, `K` to search by keyword, `R` to refresh.

## Configuration

`UvU Anime` uses two configuration files, both managed visually inside **`mpvhub` Studio** (both offline and live):

1. **Daemon settings (`~~/script-opts/uvu_plugin.json`, mode `0600`)** — danmaku look & feel, filters, comments, data sources, and credentials.
2. **Lua bridge settings (`~~/script-opts/uvu_plugin.conf`)** — keyboard shortcuts, OSD bridge language, and native search prompt behavior.

### Data Sources, Official vs. Self-Hosted `cfdanban` Relay & Privacy

- **Bangumi Comments & Reviews (`OFFICIAL` by default)**: Connects directly to official Bangumi endpoints (`api.bgm.tv`, `next.bgm.tv/p1`, images from `lain.bgm.tv`) with no middleman. Switch to `GATEWAY` in Studio only if direct access is unstable on your network.
- **Local `.xml` Danmaku (100% Offline)**: Place `<video>.xml` or `<video>.danmaku.xml` beside your video to load danmaku locally with zero network requests.
- **Official Release Builds vs. Source Builds (`cfdanban` Relay)**:
  - Because Dandanplay forbids embedding an `AppSecret` inside open-source client binaries, **official release builds** may inject a read-only **`cfdanban`** relay (`OfficialGatewayBaseURL` deriving `/dandan` and `/bgm`, plus rotatable `OfficialGatewayAPIKey`) at build time via `-ldflags`. Those built-in values stay strictly in memory, are never persisted to disk, and are never sent to user-supplied custom URLs.
  - **Source / local builds** leave built-in relay slots empty (`internal/security/defaults.go`). When enabling `dandanplayUseProxy` or Bangumi `GATEWAY` in a source build, enter your own self-hosted `cfdanban` URL (e.g., `https://api.example.com/dandan` or `https://api.example.com/bgm`), or disable the relay to use your own Dandanplay `AppID`/`AppSecret` or offline `.xml` files.
  - **Minimal payload & zero tracking**: Online danmaku lookups send only the video's first 16 MiB prefix hash, filename, and file size needed to match the episode — no accounts, no tracking, and no server-side logs or storage. The shared public relay runs on Cloudflare Workers' free quota (best-effort, no SLA), while `mpvhub` core always has zero telemetry.
- **Write-Only `0600` Credential Storage**:
  - `script-opts/uvu_plugin.json` is written atomically with **`0600`** permissions (owner read/write only).
  - Secret fields (`dandanplayAppSecret`, `dandanplayProxyApiKey`, `bangumiGatewayApiKey`) use a write-only 3-state policy: leave blank to keep the existing disk value, type a new value to update, or explicitly clear it. Plaintext secrets are never returned over RPC (only a masked tail hint is shown), and secrets supplied via environment variables are never written to disk.

### Daemon JSON Settings (`~~/script-opts/uvu_plugin.json`, `0600`)

#### Danmaku Look & Feel

| Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `danmakuEnabled` | bool | `true` | Automatically load and display danmaku on playback |
| `danmakuOpacity` | number (`0.1`–`1.0`) | `0.88` | Danmaku opacity (`1.0` = fully opaque) |
| `danmakuFontSize` | number (`16`–`72` px in Studio; `12`–`96` valid) | `38` | Font size scaled to a 1080p reference canvas |
| `danmakuDurationSec` | number (`3`–`16` s in Studio; `2`–`20` valid) | `8.0` | Seconds for a scrolling comment to cross the screen |
| `danmakuAreaRatio` | number (`0.25`–`1.0`) | `0.78` | Top screen coverage ratio (`0.78` avoids bottom subtitles) |
| `danmakuMaxLines` | integer (`2`–`24` in Studio; `1`–`30` valid) | `12` | Maximum simultaneous danmaku rows on screen |
| `danmakuChConvert` | `0` \| `1` \| `2` | `1` | Offline Chinese conversion: `0` original, `1` Simplified (default), `2` Traditional |
| `danmakuStrokeWidth` | number (`0`–`6` px in Studio; `0`–`8` valid) | `2.2` | Dark text outline thickness |
| `danmakuBold` | bool | `true` | Render danmaku text in bold |
| `danmakuFontName` | string | OS default | Font family (`Microsoft YaHei UI` on Windows, `PingFang SC` on macOS, `sans-serif` on Linux) |
| `hudFontName` | string | follows `danmakuFontName` | Font family for the comments and matcher OSD drawer |
| `danmakuOffsetSec` | number (`-30`..`+30` s in Studio; `-60`..`+60` valid) | `0.0` | Default danmaku time offset (positive delays, negative advances) |

#### Filters & Comments

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `danmakuMergeDuplicates` | bool | `true` | Collapse identical comments within 5 seconds into `"text xN"` |
| `danmakuShowScroll` | bool | `true` | Show scrolling danmaku |
| `danmakuShowTop` | bool | `true` | Show top-pinned danmaku |
| `danmakuShowBottom` | bool | `true` | Show bottom-pinned danmaku |
| `danmakuShowColored` | bool | `true` | Show non-white colored danmaku |
| `danmakuBlockedKeywords` | string array | `[]` | Blocked keywords (matches across Simplified/Traditional; prefix `re:` for regex) |
| `danmakuBlockedSources` | string array | `[]` | Blocked source platform tags (e.g., `BiliBili`, `AcFun`, `Gamer`) |
| `bangumiCommentsEnabled` | bool | `true` | Enable lazy on-demand Bangumi episode comments and reviews |
| `commentsAutoPause` | bool | `false` | Pause playback when opening the comments HUD and resume on close |

#### Data Sources, Relay, Credentials & Cache

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `dandanplayUseProxy` | bool | `true` (release with built-in relay) / `false` (source build) | Route Dandanplay requests through a read-only `cfdanban` relay |
| `dandanplayProxyUrl` | string | `""` | Self-hosted `cfdanban` Dandanplay endpoint (required when relay is enabled without a built-in relay) |
| `dandanplayProxyApiKey` | secret *(write-only `0600`)* | `""` | Optional API key for a self-hosted `cfdanban` relay |
| `dandanplayAppId` | string | `""` | Your own Dandanplay AppID (only when relay is disabled for direct official API) |
| `dandanplayAppSecret` | secret *(write-only `0600`)* | `""` | Your own Dandanplay AppSecret |
| `bangumiSourcePreset` | `OFFICIAL` \| `GATEWAY` \| `CUSTOM` | `OFFICIAL` | Bangumi comments source preset |
| `bangumiGatewayUrl` | string | `""` | Self-hosted `cfdanban` Bangumi endpoint (required for `GATEWAY` without a built-in relay) |
| `bangumiGatewayApiKey` | secret *(write-only `0600`)* | `""` | Optional API key for a self-hosted Bangumi gateway |
| `networkProxyUrl` | string | `""` | Optional plugin-scoped proxy (`http://host:port` or `socks5://host:port`, no embedded credentials) |
| `localBiliXmlSidecar` | bool | `true` | Automatically load local `<video>.xml` or `<video>.danmaku.xml` files |
| `danmakuDiskCacheEnabled` | bool | `true` | Cache fetched danmaku locally for 7 days |
| `danmakuAllowInsecureHttpFallback` | bool | `false` | Allow plain HTTP for non-loopback self-hosted LAN relays (defaults to HTTPS & loopback only) |

*(Additional advanced JSON fields preserved on disk outside Studio forms: `dandanplayBaseUrl`, `bangumiOfficialBaseUrl`, `bangumiNextBaseUrl`, `bangumiImageBaseUrl`, `hashTimeoutMillis` [`4000`], `requestTimeoutMillis` [`12000`], and `cacheDir`.)*

### Lua Bridge Settings (`~~/script-opts/uvu_plugin.conf`)

| Option Key | Default | Description |
| --- | --- | --- |
| `osd_language` | `auto` | Bridge OSD language: `auto` (follows `user-data/mpvhub-locale`), `zh-CN`, or `en` |
| `prefer_external_prompt` | `no` | Set `yes` to prefer native OS dialog (`zenity`/`kdialog`/`PowerShell`/`osascript`) over `mp.input` for keyword search |
| `key_comments` / `key_manual` / `key_danmaku` | `Shift+c` / `Shift+m` / `Shift+d` | Primary HUD and danmaku toggle keybindings |
| `key_studio` | *(empty)* | Optional standalone shortcut to launch `mpvhub` Studio (e.g., `Ctrl+,`) |
| `key_offset_minus` / `key_offset_plus` | `Alt+[` / `Alt+]` | Shift danmaku offset by `-0.5s` / `+0.5s` |
| `key_sub_next` / `key_sub_prev` | `j` / `Shift+j` | Cycle primary subtitles while skipping the UvU danmaku track |
| `key_sec_sub_next` / `key_sec_sub_prev` | `Alt+j` / `Alt+Shift+j` | Cycle secondary subtitles (`mpv >= 0.39`) while skipping the UvU danmaku track |
| `daemon_path` / `config_path` / `cache_dir` / `debug_state` | *(empty / `no`)* | Optional runtime overrides |

### Environment Variable Overrides

- **Runtime & paths**: `UVU_PLUGIN_CONFIG`, `UVU_ANIME_BIN`, `UVU_CACHE_DIR`, `UVU_PROMPT_CMD`
- **Appearance & behavior**: `UVU_DANMAKU_FONT`, `UVU_HUD_FONT`, `UVU_DANMAKU_CH_CONVERT`, `UVU_DANMAKU_DISK_CACHE`, `UVU_COMMENTS_AUTO_PAUSE`
- **Network & proxy**: `UVU_NETWORK_PROXY` (`http://host:port` or `socks5://host:port`)
- **Bangumi**: `UVU_BANGUMI_SOURCE_PRESET`, `UVU_BANGUMI_GATEWAY_URL`, `UVU_BANGUMI_GATEWAY_API_KEY`, `UVU_BANGUMI_BASE_URL`, `UVU_BANGUMI_NEXT_URL`, `UVU_BANGUMI_IMAGE_URL`
- **Dandanplay**: `UVU_DANDANPLAY_USE_PROXY`, `UVU_DANDANPLAY_PROXY_URL`, `UVU_DANDANPLAY_PROXY_API_KEY`, `UVU_DANDANPLAY_BASE_URL`, `UVU_DANDANPLAY_APP_ID`, `UVU_DANDANPLAY_APP_SECRET`

### Protocol, Tests & Upstream Provenance

- **Extension protocol**: Declares `provides: ["slot:danmaku"]` and implements `ext-v1` over `0600` Unix sockets (Linux/macOS) or loopback TCP `127.0.0.1:0` (Windows) with 64-hex Bearer auth, SSE `/ext/v1/events`, CAS atomic saves, and `--admin-only` offline settings support (`MPVHUB_EXT_MODE=admin-only`).
- **Verification commands**:
  ```bash
  go test -count=1 -v -race ./plugins/uvu-anime/...
  go run ./plugins/uvu-anime/cmd/uvu-anime --dump-canonical-settings
  ```
- **Upstream provenance**: Maintained independently from [UvU-Player](https://github.com/BeingNoAbility/UvU-Player) commit `8b64dc5` (`archive/desktop-mpv-final`). See [spec/UPSTREAM.md](spec/UPSTREAM.md) for the module map and pull-sync guide.

## License

- Main plugin code is licensed under the **GNU General Public License v3.0 (GPL-3.0)** — see [LICENSE](LICENSE).
- Built-in zero-dependency Simplified/Traditional Chinese conversion tables (`internal/danmaku/zhconv_table.go`) are generated from [OpenCC (Open Chinese Convert)](https://github.com/BYVoid/OpenCC) under the **Apache-2.0** license.
