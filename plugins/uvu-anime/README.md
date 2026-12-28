# UvU Anime — Danmaku & Bangumi Comments / UvU 弹幕与 Bangumi 评论 (`uvu/uvu-anime`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Watch anime in stock `mpv` with smooth scrolling danmaku (offline `.xml` files or online Dandanplay), built-in Simplified/Traditional Chinese conversion, and Bangumi episode discussions & reviews right on screen or on your phone — without ever breaking your subtitles.

在原版 `mpv` 中流畅看番：支持本地 `.xml` 离线弹幕与弹弹play 在线弹幕、内置离线繁简转换、以及 Bangumi 单集讨论与条目长评阅读，全程不破坏你原有的内挂或外挂字幕，并可与手机副屏无缝联动。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** (also included in the **Anime 4K + Danmaku** Starter Pack).

在 **`mpvhub` 插件商店** 中一键安装即可开箱使用（也已内置在「追番 4K + 弹幕」一键套装中）。

## How to Use / 日常怎么用

### Keyboard Shortcuts / 电脑快捷键

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Shift+C` (`Shift+c`) | Open or close the on-screen Bangumi episode comments & reviews drawer / 打开或关闭 Bangumi 单集评论与条目长评抽屉 |
| `Shift+M` (`Shift+m`) | Open the manual matcher to pick the right anime or episode / 打开手动匹配选择器（切换弹幕或 Bangumi 对应番剧） |
| `Shift+D` (`Shift+d`) | Show or hide danmaku *(replaces mpv's built-in `Shift+D` deband key; customizable anytime in `mpvhub`)* / 开启或关闭弹幕显示 *（默认覆盖 mpv 原生 `Shift+D` 去色带键，可在 `mpvhub` 随时改键或留空）* |
| `Alt+[` / `Alt+]` | Shift danmaku timing `-0.5s` earlier or `+0.5s` later / 微调弹幕时间轴提前 `-0.5s` 或延后 `+0.5s` |
| `j` / `Shift+J` (`Shift+j`) | Switch primary subtitle tracks while automatically skipping the danmaku layer / 切换主字幕轨并自动跳过弹幕层 |
| `Alt+j` / `Alt+Shift+J` (`Alt+Shift+j`) | Switch secondary subtitle tracks while skipping the danmaku layer *(mpv 0.39+)* / 切换副字幕轨并跳过弹幕层 *（需 mpv 0.39+）* |

**Inside the comments / matcher drawer / 评论与匹配抽屉内操作**：Use `↑`/`↓` or mouse wheel to scroll, `←`/`→` to switch tabs or pages, `Tab` to switch match target, `PgUp`/`PgDn` to flip pages, `1`–`8` for quick pick, `Enter` to open/confirm, `Backspace` to go back, `S` to sort comments (Default / Hot / Latest), `P` to toggle spoiler masks, `O` to open the Bangumi page in your browser, `B` to re-match Bangumi, `K` to search by keyword, `R` to refresh, and `Esc` to close.

### Phone Companion Remote / 手机副屏联动

Scan the QR code in **`mpvhub`** on your trusted home Wi-Fi to turn your phone into a second screen for anime watching (plus a quick Show/Hide danmaku toggle at the top):
在受信任的家庭 Wi-Fi 下扫描 **`mpvhub`** 二维码，手机秒变追番副屏（顶部还自带弹幕一键开关）：

- **Comments / 单集评论**：Read Bangumi episode discussions comfortably on your phone without covering the video, switch between Default / Hot / Latest sorting, and tap to reveal spoilers.
- **Reviews / 条目长评**：Browse and read full Bangumi show reviews while watching or after an episode ends.
- **Match / 搜番改绑**：Search by title or Bangumi ID to fix a wrong match for either Bangumi comments or Dandanplay danmaku.
- **Tune / 弹幕微调**：Toggle danmaku, drag sliders for opacity and font size, and tap `±0.5s` buttons to sync timing live (takes effect immediately without changing your saved defaults).

## Easy Settings & Privacy Notes / 常用设置与隐私说明

Tweak appearance, filters, shortcuts, and data sources visually inside **`mpvhub` Studio** — **even without opening `mpv` first** (offline detailed settings work right from the Plugin Store, and live preview activates automatically while playing):
在 **`mpvhub` 控制中心** 中可直接可视化调整外观、屏蔽词、快捷键与数据源，**无需先打开 `mpv` 播放视频**（未播放时即可离线修改详细设置、一键测试连通性与清理缓存；打开 `mpv` 后则自动切换为实时预览调参）：

- **Look & feel / 弹幕外观与繁简转换**：Opacity, font size, font family, outline width, bold text, scroll speed, maximum lines, screen area coverage, offline Simplified/Traditional Chinese conversion, and time offset (live preview while playing).
- **Filters & comments / 屏蔽防剧透与评论习惯**：Toggle scrolling, top, bottom, and colored danmaku; merge duplicate spam; block keywords (including cross-script Simplified/Traditional & `re:` regex) or sources; enable/disable Bangumi comments or auto-pause when opening the drawer.
- **Shortcuts & diagnostics / 快捷键与诊断**：Rebind any shortcut (explicit `Shift+` notation, 100% compatible with existing uppercase configs), enable a native system search box for CJK input methods, test unsaved data-source settings in one click, or clear local caches.

### Data Sources & Privacy Transparency / 数据源与隐私透明说明

We believe you should know exactly where your requests go — with full control at all times:
我们希望你清楚了解每一条网络请求的去向，并且随时拥有完全控制权：

1. **Bangumi Comments & Reviews (Direct Official by Default / 默认直连官方)**：Connects directly to official Bangumi (`OFFICIAL`) out of the box, with images loaded straight from `lain.bgm.tv` and no middleman. If direct access is unstable on your network, you can switch to the optional gateway fallback (`GATEWAY`) in `mpvhub` with one click.
2. **Local `.xml` Danmaku (100% Offline / 本地离线零联网)**：Place a matching `.xml` danmaku file beside your video and it loads completely offline with zero network traffic.
3. **Online Dandanplay Danmaku & `cfdanban` Relay (Minimal Data, Zero Tracking / 最小载荷、零追踪)**：Because Dandanplay requires that its `AppSecret` never be shipped inside open-source app binaries, release builds can route online danmaku lookups through the open-source, read-only **`cfdanban`** relay. It sends **only** the video's first 16 MiB prefix hash, filename, and file size needed to match the episode — no accounts, no tracking, and no server-side logs or storage.
4. **Shared Relay Quota & Zero Core Telemetry / 公共网关额度与主程序零遥测**：The shared public relay runs on Cloudflare Workers' free quota (100k requests/day, best-effort with no SLA). Meanwhile, **`mpvhub` core always has 0 telemetry**.
5. **Full User Control / 完全自主可控**：At any time in `mpvhub`, you can disable the relay in one click, enter your own Dandanplay credentials, use offline `.xml` files only, or self-host your own `cfdanban` relay.

---

<details>
<summary><strong>Technical Details / 技术细节（配置项、协议架构、手动安装与构建）</strong></summary>

### 3-Tier Lossless Danmaku Rendering Architecture / 三档无损弹幕渲染架构

1. **`sub-add` mode**: Used when no primary subtitle is active (`sid == no`) and `sub-visibility` is on — generates video-aspect-aware (`video-params/aspect`) native libass `\move()` tracks while saving and restoring the user's `sub-ass-override`.
2. **`secondary-sub` mode (`mpv >= 0.39`)**: Used when a primary subtitle is active and `secondary-sid` is free — mounts via `sub-add <tmp.ass> auto` onto `secondary-sid` with `secondary-sub-ass-override=no` (auto-restored on exit, switch, or user claim), never hijacking primary subtitles.
3. **`osd-pos` mode (universal fallback / `mpv 0.37–0.38`)**: Automatically engaged when `secondary-sid` is unavailable/occupied or `sub-visibility=no` — renders via adaptive 60 FPS (4 Hz paused) `osd-overlay("ass-events")` inside the safe zone (default top 78%) without touching any subtitle track.

### `ext-v1` Protocol & `mpvhub` Integration / 协议与共存机制

- **Tier / Runtime**: L3 zero-dependency Go daemon (`uvu-anime`) + thin Lua bridge (`uvu_plugin.lua`) for vanilla `mpv >= 0.37`; declares `provides: ["slot:danmaku"]`.
- **Local RPC & Security**: `ext-v1` over `0600` Unix socket (Linux/macOS) or loopback TCP `127.0.0.1:0` (Windows) with 64-hex Bearer secret, SSE `/ext/v1/events`, CAS atomic saves (`configMode: "0600"`), and write-only 3-state secrets. Also supports Studio offline management via `extension.adminEntry` (`--admin-only` / `MPVHUB_EXT_MODE=admin-only`), binding loopback TCP with `MPVHUB_EXT_READY_FILE` handshake, stdin-EOF graceful shutdown, zero `instances/*.json` pollution, and disabled `/tune` & Companion routes.
- **Studio Invocation**: Exposes `script-message uvu-open-studio`. `key_studio` defaults to empty so `mpvhub.lua` owns `Ctrl+,` without hotkey conflicts; standalone users without `mpvhub.lua` can set `key_studio=Ctrl+,` in `script-opts/uvu_plugin.conf`.
- **Companion Primitives**: Exposes 4 data-driven tabs across all 3 orthogonal primitives — `feed` (`comments`, `reviews`), `browser` (`match` for `bangumi` & `danmaku`), and `controls` (`tune`), plus header `quickActions`.
- **Gateway Architecture**: Source builds leave built-in gateway slots empty (`internal/security/defaults.go`). Release builds inject `OfficialGatewayBaseURL` (deriving `/dandan` and `/bgm`) and `OfficialGatewayAPIKey` via `-ldflags` strictly in memory (never persisted to disk and never sent to custom user URLs), using honest User-Agent `mpvhub-uvu-anime/<ver> (+https://github.com/BeingNoAbility/mpvhub)` and a 5-minute `GATEWAY -> OFFICIAL` circuit breaker.

### JSON Configuration / JSON 配置文件 (`~~/script-opts/uvu_plugin.json`, `0600`)

- **Appearance & Layout**: `danmakuEnabled` (`true`), `danmakuOpacity` (`0.88`), `danmakuFontName` (OS CJK sans-serif default), `hudFontName`, `danmakuFontSize` (`38`), `danmakuStrokeWidth` (`2.2`), `danmakuBold` (`true`), `danmakuDurationSec` (`8.0`), `danmakuMaxLines` (`12`), `danmakuAreaRatio` (`0.78`, `0.25..1.0`), `danmakuOffsetSec` (`0.0`, `[-60, +60]`).
- **Filtering & Caching**: `danmakuShowScroll` (`true`), `danmakuShowTop` (`true`), `danmakuShowBottom` (`true`), `danmakuShowColored` (`true`), `danmakuMergeDuplicates` (`true`), `danmakuChConvert` (`0` original / `1` Simplified [default] / `2` Traditional — zero-dep local converter), `danmakuBlockedKeywords` (supports `re:<regex>`), `danmakuBlockedSources`, `danmakuDiskCacheEnabled` (`true`), `hashTimeoutMillis` (`4000`), `localBiliXmlSidecar` (`true`).
- **Comments HUD**: `bangumiCommentsEnabled` (`true`), `commentsAutoPause` (`false`).
- **Data Sources & Network**: `bangumiSourcePreset` (`OFFICIAL` [default] / `GATEWAY` / `CUSTOM`), `bangumiGatewayUrl`, `bangumiGatewayApiKey` *(secret)*, `bangumiOfficialBaseUrl`, `bangumiNextBaseUrl`, `bangumiImageBaseUrl`, `dandanplayUseProxy`, `dandanplayProxyUrl`, `dandanplayProxyApiKey` *(secret)*, `dandanplayBaseUrl`, `dandanplayAppId`, `dandanplayAppSecret` *(secret)*, `networkProxyUrl` (`http://host:port` or `socks5://host:port`), `danmakuAllowInsecureHttpFallback` (`false`), `customPromptCommand`, `cacheDir`, `requestTimeoutMillis` (`12000`).

### Lua Bridge Options / Lua 配置项 (`~~/script-opts/uvu_plugin.conf`)

| Option Key | Default | Description |
| --- | --- | --- |
| `osd_language` | `auto` | Follows `user-data/mpvhub-locale`, or force `zh-CN` / `en` |
| `prefer_external_prompt` | `no` | Set `yes` to prefer native OS dialog (`zenity`/`kdialog`/`PowerShell`/`osascript`) over `mp.input` |
| `key_comments` | `Shift+c` | Toggle Bangumi comments & reviews HUD (compatible with legacy `C`) |
| `key_manual` | `Shift+m` | Toggle manual matcher HUD (compatible with legacy `M`) |
| `key_danmaku` | `Shift+d` | Toggle danmaku visibility (compatible with legacy `D`) |
| `key_studio` | *(empty)* | Optional standalone shortcut to launch `mpvhub` Studio (e.g. `Ctrl+,`) |
| `key_offset_minus` | `Alt+[` | Shift danmaku offset `-0.5s` |
| `key_offset_plus` | `Alt+]` | Shift danmaku offset `+0.5s` |
| `key_sub_next` / `key_sub_prev` | `j` / `Shift+j` | Cycle primary subtitle skipping injected danmaku track (compatible with legacy `J`) |
| `key_sec_sub_next` / `key_sec_sub_prev` | `Alt+j` / `Alt+Shift+j` | Cycle secondary subtitle (`mpv >= 0.39`) skipping danmaku track (compatible with legacy `Alt+J`) |
| `daemon_path` / `config_path` / `cache_dir` / `debug_state` | *(empty / `no`)* | Optional runtime overrides |

### Environment Variables / 环境变量覆盖

- **Runtime & Paths**: `UVU_PLUGIN_CONFIG`, `UVU_ANIME_BIN`, `UVU_CACHE_DIR`, `UVU_PROMPT_CMD`
- **Appearance & Behavior**: `UVU_DANMAKU_FONT`, `UVU_HUD_FONT`, `UVU_DANMAKU_CH_CONVERT`, `UVU_DANMAKU_DISK_CACHE`, `UVU_COMMENTS_AUTO_PAUSE`
- **Network & Proxy**: `UVU_NETWORK_PROXY` (`http://host:port` or `socks5://host:port`)
- **Bangumi**: `UVU_BANGUMI_SOURCE_PRESET` (`OFFICIAL` / `GATEWAY` / `CUSTOM`), `UVU_BANGUMI_GATEWAY_URL`, `UVU_BANGUMI_GATEWAY_API_KEY`, `UVU_BANGUMI_BASE_URL`, `UVU_BANGUMI_NEXT_URL`, `UVU_BANGUMI_IMAGE_URL`
- **Dandanplay**: `UVU_DANDANPLAY_USE_PROXY`, `UVU_DANDANPLAY_PROXY_URL`, `UVU_DANDANPLAY_PROXY_API_KEY`, `UVU_DANDANPLAY_BASE_URL`, `UVU_DANDANPLAY_APP_ID`, `UVU_DANDANPLAY_APP_SECRET`

### Building from Source & Manual Installation / 从源码构建与手动安装

Requires **Go 1.22+** (zero external dependencies), run from the repository root:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o uvu-anime ./plugins/uvu-anime/cmd/uvu-anime

# Windows (no console window):
# CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o uvu-anime.exe ./plugins/uvu-anime/cmd/uvu-anime
```

Install into `mpv`'s `scripts/uvu/` directory (keeping `main.lua` and `uvu-anime(.exe)` side-by-side):

```bash
# Linux / macOS
mkdir -p ~/.config/mpv/scripts/uvu
cp plugins/uvu-anime/uvu_plugin.lua ~/.config/mpv/scripts/uvu/main.lua
cp uvu-anime ~/.config/mpv/scripts/uvu/uvu-anime
# macOS first-run quarantine removal for unsigned builds:
# xattr -dr com.apple.quarantine ~/.config/mpv/scripts/uvu/uvu-anime

# Windows: %APPDATA%\mpv\scripts\uvu\ (or <mpv_dir>\portable_config\scripts\uvu\)
```

Or run directly during development (`--script` discovers `uvu-anime` in the same folder):

```bash
mpv --script=./plugins/uvu-anime/uvu_plugin.lua /path/to/video.mkv
```

### Tests / 单元测试与校验

```bash
# Unit tests & all 9 upstream parity fixtures
go test -count=1 -v -race ./plugins/uvu-anime/...

# Dump canonical settings JSON for schema validation
go run ./plugins/uvu-anime/cmd/uvu-anime --dump-canonical-settings > /tmp/uvu-settings.json
```

### Upstream Provenance / 上游溯源

Maintained independently here from [UvU-Player](https://github.com/BeingNoAbility/UvU-Player) commit `8b64dc5` (archive tag `archive/desktop-mpv-final`). See [spec/UPSTREAM.md](spec/UPSTREAM.md) for the module map and pull-sync guide.

### License & Attribution / 开源许可与致谢

- Main plugin code is licensed under **GPL-3.0** (see [LICENSE](LICENSE)).
- Built-in zero-dependency Simplified/Traditional Chinese conversion tables (`internal/danmaku/zhconv_table.go`) are generated from [OpenCC (Open Chinese Convert)](https://github.com/BYVoid/OpenCC) under the **Apache-2.0** license.

</details>
