# mpvhub Official Plugins

English | [简体中文](README.zh-CN.md)

[mpvhub](../README.md) · [Online Plugin Store](https://beingnoability.github.io/mpvhub-registry/)

**12 official first-party plugins built for stock [mpv](https://mpv.io/) (`>= 0.37`) — ready for one-click installation inside `mpvhub`.**

Every plugin in this directory runs alongside unmodified `mpv`, installs cleanly without copying files by hand, ships with its own documentation and open-source license, and passes the 3-OS (Linux, macOS, Windows) dual-track zero-hotkey-conflict gate so default shortcuts never clash.

---

## Official Plugin Catalog (`v1.3.0`)

| Plugin | Package ID | Version | Category | Description |
| --- | --- | --- | --- | --- |
| [**Auto Black-Bar Crop**](auto-crop/README.md) | `mpvhub/auto-crop` | `1.0.2` | `script` | One-key black-bar detection and lossless cropping for ultrawide screens, with instant restore. |
| [**Bookmarks & A-B Loop**](bookmarks/README.md) | `mpvhub/bookmarks` | `1.0.3` | `extension` | Save favorite timestamps, jump between bookmarks, and loop A-B clips from `mpv` or Phone Companion. |
| [**Chapter Auto-Skip**](chapter-skip/README.md) | `mpvhub/chapter-skip` | `1.0.2` | `script` | Automatically skip anime openings, endings, and sponsor chapters with one-key undo. |
| [**Remote Media Browser**](file-remote/README.md) | `mpvhub/file-remote` | `1.0.3` | `extension` | Browse local video folders and launch or queue files from your phone over local Wi-Fi. |
| [**Hold to Fast-Forward**](hold-speed/README.md) | `mpvhub/hold-speed` | `1.0.2` | `script` | Hold a shortcut for temporary 2x/3x playback speed and release to snap back to normal speed. |
| [**Night Audio & Clear Voice**](night-audio/README.md) | `mpvhub/night-audio` | `1.0.2` | `script` | Switch between gentle late-night loudness leveling and dialogue clarity boost using an isolated audio filter. |
| [**Sharpen Lite**](sharpen-lite/README.md) | `mpvhub/sharpen-lite` | `1.0.1` | `shader` | Ultra-lightweight contrast sharpening GLSL shader that crisps up soft videos with minimal GPU overhead. |
| [**Sleep Timer & Gentle Fade**](sleep-timer/README.md) | `mpvhub/sleep-timer` | `1.0.2` | `script` | Countdown or end-of-episode sleep timer that smoothly fades volume before pausing and restores it afterward. |
| [**Smart Pause on Minimize**](smart-pause/README.md) | `mpvhub/smart-pause` | `1.0.2` | `script` | Automatically pauses video when minimized and resumes when restored without interrupting audio-only playback. |
| [**Auto Stream Reconnect**](stream-reload/README.md) | `mpvhub/stream-reload` | `1.0.2` | `script` | Automatically reconnects stalled NAS, WebDAV, or HTTP streams with backoff and resumes at the same position. |
| [**Language Listening Assistant**](sub-pause/README.md) | `mpvhub/sub-pause` | `1.1.2` | `script` | Pause automatically after each subtitle line, replay sentences with one key, or hide and peek subtitles. |
| [**UvU Anime**](uvu-anime/README.md) | `uvu/uvu-anime` | `0.2.4` | `extension` | Cross-platform offline/online danmaku, Bangumi episode comments and reviews HUD, and Phone Companion controls. |

> Looking for community scripts (`uosc`, `ModernZ`, `thumbfast`, `autoload`, `memo`), GLSL shaders (`Anime4K`, `RAVU Lite`, `FSRCNNX`, `SSimSuperRes`, `KrigBilateral`), or free SIL OFL-1.1 subtitle font packs? Browse all **32 curated packages** and **7 Starter Recipes** in the **[mpvhub Online Plugin Store](https://beingnoability.github.io/mpvhub-registry/)**.

---

## Installation

### Via mpvhub Studio (Recommended)

1. Open **`mpvhub` Studio** (on Windows, double-click `mpvhub.exe`; on Linux or macOS, run `./mpvhub`).
2. Open the **Store** tab, search for any plugin above, and click **Install** — or apply a curated Starter Recipe such as **mpvhub Official Essentials** in one click.

### Via mpvhub CLI

On Windows, run commands in a terminal using `mpvhub.com` (or `mpvhub` when `mpvhub.com` is on `PATH`). On Linux and macOS, run `mpvhub` directly:

```bash
# Install an individual official plugin
mpvhub install mpvhub/auto-crop

# Install multiple official plugins at once
mpvhub install mpvhub/hold-speed mpvhub/night-audio uvu/uvu-anime

# Or install the all-official starter setup in one command
mpvhub install --recipe=mpvhub-essentials
```

For standalone installation into vanilla `mpv` without `mpvhub`, see each plugin's individual README linked in the table above.

---

<details>
<summary><strong>For Plugin Developers</strong></summary>

### Architecture & One-Way Isolation

Each plugin under `plugins/` is self-contained with its own README, open-source license, `manifest.yaml`, Lua/MuJS/GLSL assets, Go or Python runtime entrypoints, and automated tests. The root [`mpvhub`](../README.md) core stays 100% plugin-neutral, enforced at compile time and source check time by `TestMPVHubPurityGate`: plugins may reuse shared helpers from root `pkg/`, while `mpvhub` core never imports or depends on any code under `plugins/`.

### Technical Tier & Specification Coverage

| Plugin | Tier & Runtime | Protocol & Architecture Highlights |
| --- | --- | --- |
| [**Auto Black-Bar Crop**](auto-crop/README.md) | L2 · Lua | Temporary named filter `@mpvhub_auto_crop_detect` with automatic `hwdec=auto-copy` swap and lossless `video-crop` restore. |
| [**Bookmarks & A-B Loop**](bookmarks/README.md) | L3 · Go + Lua | Zero-dependency Go `ext-v1` extension demonstrating write-only `0600` secrets, Companion `controls`, and multi-plugin concurrency. |
| [**Chapter Auto-Skip**](chapter-skip/README.md) | L2 · Lua | Full L2 declarative `optionsSchema` (including offline write-only `0600` secret field) and managed keybindings. |
| [**Remote Media Browser**](file-remote/README.md) | L3 · Python 3 + Lua | Zero-dependency Python `ext-v1` extension hosted by `mpvhub ext-serve`; comment-preserving `.conf` writes and nested Companion `browser`. |
| [**Hold to Fast-Forward**](hold-speed/README.md) | L2 · Lua | Reference implementation for `mode: "hold"`, `script-binding`, and `{complex=true}` press-and-release hotkeys. |
| [**Night Audio & Clear Voice**](night-audio/README.md) | L2 · Lua | Isolated named audio filter `@mpvhub_night_audio` that leaves existing user `af` filter chains untouched. |
| [**Sharpen Lite**](sharpen-lite/README.md) | Shader · GLSL | Demonstrates the 5-stage deterministic shader pipeline (`sharpen` stage) and declarative `glsl-shaders-append`. |
| [**Sleep Timer & Gentle Fade**](sleep-timer/README.md) | L2 · Lua | Smooth volume fade-out state machine that restores original volume on cancel or resumed playback. |
| [**Smart Pause on Minimize**](smart-pause/README.md) | L2 · Lua | Window minimize/focus state machine with audio-only detection that never overrides an explicit user pause. |
| [**Auto Stream Reconnect**](stream-reload/README.md) | L2 · Lua | Exponential-backoff network reconnect and timestamp resume compatible with `mpv 0.37+` and `keep-open=yes`. |
| [**Language Listening Assistant**](sub-pause/README.md) | L1 · MuJS (`.js`) | Zero-`optionsSchema` reference for L1 static MuJS `read_options` form discovery and `Preexisting` preservation. |
| [**UvU Anime**](uvu-anime/README.md) | L3 · Go + Lua | 3-tier lossless danmaku (`sub-add` / `secondary-sub` / `osd-pos`), local SC/TC conversion, Bangumi OSD, and all 3 Companion primitives (`controls` / `browser` / `feed`). |

### Developer Guides & Protocol Specifications

Plugins written in any language can integrate progressively at L1, L2, or L3:

- **[Plugin Authoring Guide](../docs/plugin-dev-guide.md)** — Progressive L1/L2/L3 authoring, `mpvhub ext-serve` cross-platform supervision, unique `input-ipc-server` naming, live locale & `script-opts` hot-push, and the 5-step local loop (`lint` -> `pack` -> `scan` -> `install --local` -> `ext-check`).
- **[`ext-v1` Runtime Extension Spec](../docs/ext-v1-spec.md)** — Canonical HTTP routes, non-JSON `renderedText` writes, write-only tri-state `secret` handling, Companion 3 orthogonal primitives (`controls` / `browser` / `feed`), and optional SSE · [JSON Schema](../docs/schemas/ext-v1.schema.json).
- **[`mpv-pkg` Package & Manifest Spec](../docs/mpv-pkg-spec.md)** — `manifest.yaml`, SemVer 2.0.0, virtual slots, 5-stage shader pipeline, `shaderPresets`, `osOverrides`, `capabilities` static audit, and `mpvhub-regtool` signing workflow.
- **[Dual-Repo Release Runbook](../docs/release-runbook.md)** — Exact 3-path version bump rules, `scanner.go` rollout order, and automated dual-repo publishing flow.
- **[Minimal Zero-Dependency Python `ext-v1` Example](../examples/minimal-ext-py/README.md)** — Reference Admin + Companion extension hosted by `mpvhub ext-serve` and verified with `mpvhub ext-check`.

### Concise `ext-v1` Quick-Start

1. **Launch via `mpvhub ext-serve`** (recommended — handles cross-platform process-tree cleanup, bearer auth tokens, and `0600` instance registration automatically):
   ```bash
   mpvhub ext-serve --mpv-pid <pid> --mpv-socket <ipc> -- python3 my_ext.py
   ```
2. **Expose a single source of truth at `GET /ext/v1/health`**: return `{ ok, protocolVersion: "ext-v1", instanceId, startedAt, extensions: [...] }` (including `displayName` and `displayNameL10n`; never duplicate `extensions[]` inside `instances/<id>.json`).
3. **Declare Phone Companion UI via `GET /ext/v1/companion/manifest`**: bind state consistently via `key` and compose tabs from the 3 orthogonal primitives (`controls`, `browser`, `feed`). See [`examples/minimal-ext-py/ext_demo.py`](../examples/minimal-ext-py/ext_demo.py) for a complete runnable reference.

</details>
