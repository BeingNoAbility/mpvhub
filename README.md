# UvU Desktop `mpv` Plugin (`uvu_plugin.lua` + `uvu-mpv-daemon`)

A standalone cross-platform Danmaku & Bangumi comments plugin for vanilla upstream **`mpv >= 0.37`** (Linux / macOS / Windows) without modifying `mpv` binaries.

> **Upstream Provenance**: Spun out from [UvU-Player](https://github.com/BeingNoAbility/UvU-Player) at commit `8b64dc5` (archive tag `archive/desktop-mpv-final`) to be maintained independently. See [spec/UPSTREAM.md](spec/UPSTREAM.md) for the upstream module map, pull-based sync guide, and gateway fair-use notes.

## Build Daemon

Requires **Go 1.22+** (zero third-party Go dependencies, pure standard library):

```bash
cd daemon
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ../uvu-mpv-daemon .

# Windows GUI subsystem build (no black console window):
# CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o ../uvu-mpv-daemon.exe .
```

## Install into `mpv`

Download the release archive for your platform and extract the `uvu/` directory into your `mpv` `scripts/` folder (so `scripts/uvu/main.lua` and `scripts/uvu/uvu-mpv-daemon(.exe)` sit side by side):

```bash
# Linux / macOS
mkdir -p ~/.config/mpv/scripts/uvu
cp uvu_plugin.lua ~/.config/mpv/scripts/uvu/main.lua
cp uvu-mpv-daemon ~/.config/mpv/scripts/uvu/uvu-mpv-daemon
# macOS (unsigned release binary): xattr -dr com.apple.quarantine ~/.config/mpv/scripts/uvu/uvu-mpv-daemon

# Windows: %APPDATA%\mpv\scripts\uvu\ (or <mpv_dir>\portable_config\scripts\uvu\)
```

Or mount temporarily from a checkout (single-file `--script` auto-discovers `uvu-mpv-daemon` next to `uvu_plugin.lua`):

```bash
mpv --script=./uvu_plugin.lua /path/to/video.mkv
```

## Keybindings

| Key | Action |
|---|---|
| `Shift+C` (`C`) | Toggle Bangumi episode comments / subject long reviews OSD drawer (lazy Bangumi attribution on first open) |
| `Shift+M` (`M`) | Open IME-free paginated manual match selector (Danmaku & Bangumi) |
| `Shift+D` (`D`) | Toggle Danmaku on/off |
| `Alt+[` / `Alt+]` | Adjust Danmaku time offset `-0.5s` / `+0.5s` (`[-60s, +60s]`) |
| `j` / `J` | Cycle primary subtitle track while automatically skipping the injected `UvU Danmaku` track (configurable via `key_sub_next` / `key_sub_prev`) |
| `Alt+j` / `Alt+J` | Cycle secondary subtitle track on `mpv >= 0.39` while skipping both primary `sid` and `UvU Danmaku` (configurable via `key_sec_sub_next` / `key_sec_sub_prev`) |
| Inside HUD (`C` / `M`) | `↑/↓` or `Mouse Wheel` navigate/scroll, `←/→` switch tab or page, `Tab` toggle tab/target, `PgUp`/`PgDn` paginate, `1-8` page-relative pick, `Backspace` return, `Enter` open full scrollable thread/review detail or confirm, `S` cycle comment sort (默认/热门/最新), `P` toggle spoiler (`[mask]`), `O` open active Bangumi page in browser, `B` jump directly to Bangumi manual match, `K` inline `mp.input` (or native OS dialog via `prefer_external_prompt=yes` / `UVU_PROMPT_CMD`) keyword search, `R` refresh, `Esc` close |

## 3-Tier Rendering Architecture

1. **`sub-add` Mode**: Used when no primary subtitle track is active (`sid == no`) and `sub-visibility` is enabled — renders native libass `\move()` danmaku matched to video aspect ratio (`video-params/aspect`) at monitor refresh rate, saving and restoring `sub-ass-override` automatically.
2. **`secondary-sub` Mode (`mpv >= 0.39`)**: Used when a primary subtitle track is active and `secondary-sid` is free — attaches danmaku via `sub-add <tmp.ass> auto` (never hijacking primary `sid`), routes it to `secondary-sid` with `secondary-sub-ass-override=no` (saving and restoring the user's original override on every exit/preemption/file switch), yielding cleanly if the user selects their own secondary subtitle or toggles `v`.
3. **`osd-pos` Mode (Universal Fallback / `mpv 0.37–0.38`)**: Automatically used when `secondary-sub` is unavailable, `sub-visibility=no`, or the user occupies `secondary-sid` — renders adaptive 60 FPS (idle 4 Hz) fire-and-forget `\pos(x,y)` `osd-overlay("ass-events")` in the configurable subtitle-safe zone (default top 78%) without touching `sid`.

## Configuration & Environment Overrides

Optional JSON settings are loaded automatically from mpv's active config root (`~~/script-opts/uvu_plugin.json`, covering Linux/macOS `~/.config/mpv`, Windows `%APPDATA%\mpv`, and Windows `portable_config`). Key JSON options:

- **Danmaku styling & filters**: `danmakuFontName`, `hudFontName`, `danmakuFontSize`, `danmakuOpacity`, `danmakuDurationSec`, `danmakuMaxLines`, `danmakuAreaRatio` (`0.25..1.0`), `danmakuChConvert` (`0`=orig, `1`=simplified, `2`=traditional), `danmakuBlockedKeywords` (supports `re:<regex>`), `danmakuBlockedSources` (e.g. `["QQ"]`), `danmakuDiskCacheEnabled`, `hashTimeoutMillis`
- **Comments HUD**: `bangumiCommentsEnabled`, `commentsAutoPause`
- **Lua `script-opts/uvu_plugin.conf`**: `prefer_external_prompt=yes` (use native OS dialog for Chinese IME on Linux X11/Wayland), `key_comments`, `key_manual`, `key_danmaku`, `key_offset_minus`, `key_offset_plus`, `key_sub_next`, `key_sub_prev`, `key_sec_sub_next`, `key_sec_sub_prev`
- **Environment overrides**:
  - `UVU_DANMAKU_FONT` / `UVU_HUD_FONT` / `UVU_DANMAKU_CH_CONVERT` / `UVU_DANMAKU_DISK_CACHE` / `UVU_COMMENTS_AUTO_PAUSE`
  - `UVU_NETWORK_PROXY`: Optional `http://host:port` or `socks5://host:port` proxy for Danmaku / Bangumi requests
  - `UVU_BANGUMI_SOURCE_PRESET`: `GATEWAY` (default), `OFFICIAL`, or `CUSTOM`
  - `UVU_BANGUMI_GATEWAY_URL` / `UVU_BANGUMI_GATEWAY_API_KEY`: Optional override for custom Bangumi gateway endpoint & key (rotates away from default shared gateway without recompiling)
  - `UVU_DANDANPLAY_USE_PROXY` / `UVU_DANDANPLAY_PROXY_URL` / `UVU_DANDANPLAY_PROXY_API_KEY`
  - `UVU_DANDANPLAY_BASE_URL` / `UVU_DANDANPLAY_APP_ID` / `UVU_DANDANPLAY_APP_SECRET`
  - `UVU_BANGUMI_BASE_URL` / `UVU_BANGUMI_NEXT_URL` / `UVU_BANGUMI_IMAGE_URL`
  - `UVU_CACHE_DIR`: Override local match, attribution, danmaku payload & folder-binding cache directory
  - `UVU_PROMPT_CMD`: Optional external prompt command fallback for `K` keyword input

## Verification & Tests

```bash
# 1. Go unit, parity fixture & race detector suite
cd daemon && go vet ./... && go test -count=1 -v -race ./...

# 2. Headless vanilla mpv IPC integration suite (supports comma-separated UVU_MPV_BINS for 0.37 + 0.39+ testing)
cd .. && python3 scripts/test-mpv-integration.py
```

## License

Distributed under the **GNU General Public License v3.0 (GPLv3)** — see [LICENSE](LICENSE) and [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt).
