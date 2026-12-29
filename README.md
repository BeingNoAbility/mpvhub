<p align="center">
  <img src="assets/logo.svg" alt="mpvhub logo" width="84" height="84" />
</p>

# mpvhub

English | [简体中文](README.zh-CN.md)

**A friendly visual control center, signed plugin store, and phone remote for stock [mpv](https://mpv.io/).**

`mpvhub` makes `mpv` effortless to configure and extend without hand-editing config files or hunting for scripts across GitHub. It works alongside official, unmodified `mpv >= 0.37` on Linux (native & Flatpak), Windows, and macOS (Beta) — so whenever `mpv` updates, your setup keeps working seamlessly.

<p align="center">
  <img src="docs/assets/studio-store-en.png" alt="mpvhub Studio — Plugin Store & Curated Starter Recipes" width="960" />
</p>

| Visual `mpv.conf` + Live Diff & Dry-Run (Dark Theme) | Phone Companion Remote (Local Wi-Fi) |
| :---: | :---: |
| <img src="docs/assets/studio-mpvconf-dark.png" alt="Visual mpv.conf editor with live Diff and Dry-run preview" width="600" /> | <img src="docs/assets/companion-remote.png" alt="Phone Companion remote UI" width="220" /> |

---

## Why mpvhub?

- **Visual settings & language presets instead of hand-editing `mpv.conf`**: Tune video quality, hardware decoding, audio, and subtitles with clean sliders, switches, and 6 one-click `slang`/`alang` audio & subtitle language presets (such as Anime JP Audio + Chinese/English Subs), validate changes safely with real `mpv` Dry-run, and roll back any time. Existing comments, custom profiles, custom shaders, and hand-written tweaks stay intact.
- **Unified `input.conf` Keybindings Manager**: Customize everyday shortcuts, mouse/wheel actions, and plugin hotkeys with a WCAG 2.1 AA key recorder, 4-source conflict & precedence resolution (`input.conf`, managed plugins, weak `script-opts`/bridge, and `mpv` defaults), real-`mpv` syntax Dry-run, explicit security confirmation for high-risk OS-exec bindings, safe live IPC hot-apply, a live `input-bindings` inspector, and snapshot rollback.
- **12 Official Plugins, 32 Curated Packages & 7 Starter Recipes**: Browse **[32 signed, checksum-verified plugins, GLSL shaders, and free subtitle fonts](https://beingnoability.github.io/mpvhub-registry/)** (12 official first-party plugins + 20 community packages), or apply a curated Starter Recipe in one click.
- **Phone Companion remote over local Wi-Fi**: Scan a QR code or enter a 6-digit PIN on your trusted home network to switch between active `mpv` windows from a compact 2-row header, scrub playback and adjust volume, hot-switch localized shader presets (`Mode A/B/C` / `Default` / `Off`), and drive L3 runtime extensions (`file-remote`, `bookmarks`, `uvu-anime`).
- **Guided setup, Config Doctor & accessible UI**: Start in **Simple Mode** with a skippable 3-step welcome wizard, diagnose common pitfalls with zero-write **Config Doctor** (including one-click privacy-redacted report copy for bug reports), switch to **Pro Mode** anytime, and navigate comfortably with WCAG 2.1 AA keyboard and screen-reader support in Light or Dark themes.
- **Zero lock-in, works with stock `mpv`**: `mpvhub` never forks or patches `mpv`. Pause, disable, or remove any plugin cleanly, or stop the background server from the web panel or via `mpvhub stop`.

---

## Quick FAQ: How Is `mpvhub` Different?

- **vs. IINA / mpv.net / Celluloid (mpv wrappers & forks)**: `mpvhub` never forks or replaces `mpv`. You keep stock upstream `mpv` (and every new release) while getting a visual control center, signed plugin marketplace, and phone remote on the side.
- **vs. Hand-written `mpv.conf` & Dotfiles (GNU Stow / Nix / chezmoi)**: `mpvhub` appends just one managed `include` line with a `[default]` scope reset to your `mpv.conf`, preserves comments, formatting, custom shaders, and symlinks, validates changes with real `mpv` before saving, and keeps 30 automatic rollback snapshots.
- **vs. Manually installing `uosc` / `Anime4K` / scripts**: Every download is Ed25519-signed and SHA-256 verified, shaders stack in deterministic 5-stage order with one-click preset switching, conflicting UI bars swap cleanly via virtual slots, and default hotkeys pass a 3-OS dual-track zero-conflict gate.
- **vs. Electron desktop wrappers**: `mpvhub` is a single lightweight native binary (`CGO_ENABLED=0`, zero external Go dependencies) with a tiny embedded Preact WebUI (`~103 KiB` gzip total, `~30 KiB` Companion) — instant startup, minimal footprint, and zero leftover files when removed.

---

## Get Started in 2 Minutes

1. **Download `mpvhub`** for your platform from [GitHub Releases](https://github.com/BeingNoAbility/mpvhub/releases/latest) (each release includes a quick OS & architecture download table at the top):
   - **Windows** (`x64` / `ARM64`): Unzip and double-click **`mpvhub.exe`** — your browser opens directly with zero black console window flicker. The sibling **`mpvhub.com`** executable provides a native terminal CLI experience (`mpvhub doctor`, `mpvhub install`, `mpvhub stop`, etc.) and automatically delegates interactive `mpvhub studio` launches to `mpvhub.exe` (use `--no-browser` to stay inline in the terminal).
     - *SmartScreen note*: Because binaries are currently unsigned open-source builds, Windows Defender SmartScreen may prompt on first launch — verify the archive against `SHA256SUMS.txt` if desired, then click **More info -> Run anyway**.
     - *No `mpv` installed yet?* Launch `mpvhub.exe` first — the welcome wizard includes a one-click `winget` installer and a portable `mpv` folder picker.
   - **Linux** (`x64` / `ARM64`): Extract the tarball and run `./mpvhub`. Works with both native upstream `mpv >= 0.37` and Flatpak (`io.mpv.Mpv`) — the embedded `mpvhub.lua` bridge automatically detects Flatpak (`/.flatpak-info`) and invokes the host binary via `flatpak-spawn --host` (falling back gracefully if `mpvhub` is placed inside the sandboxed config directory).
   - **macOS (Beta)** (`Apple Silicon` / `Intel`): Extract the archive and run `./mpvhub`. If downloaded via a browser, clear macOS quarantine once before first launch:
     ```bash
     xattr -dr com.apple.quarantine /path/to/mpvhub
     ```
     - *Graphics backend*: Starter Recipes automatically configure `gpu-api=auto` on macOS for smooth compatibility across stock builds.
     - *Right Option (`Alt+...`) shortcuts*: By default, `mpv` on macOS treats the Right Option key as `AltGr` (for typing special characters) rather than an `Alt` modifier. If you want Right Option to trigger `Alt+...` plugin shortcuts just like Left Option, add `input-right-alt-gr=no` to your `mpv.conf`.
   - *Need a faster GitHub mirror?* Configure any mirror or proxy under **Settings -> Network & Mirrors** — `mpvhub` always enforces local Ed25519 signature and SHA-256 verification so mirrors remain untrusted transports.
2. **Follow the 3-step welcome wizard** in your browser (switch freely between **English** and **Simplified Chinese**, **Light** and **Dark** themes, and **Simple** or **Pro** mode).
3. **Optional shortcut inside `mpv`**: Click **Connect to mpv** in Studio (or run `mpvhub init`) so you can press `Ctrl+,` inside any `mpv` window to open `mpvhub` anytime.

> Prefer browsing plugins before installing? Visit the live **[mpvhub Plugin Store](https://beingnoability.github.io/mpvhub-registry/)**.

---

## 7 Curated Starter Recipes

Apply a complete, hotkey-conflict-free setup in one click. Every Starter Recipe is verified across Linux (`gpu-api=vulkan`), Windows (`gpu-api=d3d11`), and macOS (`gpu-api=auto`) on both `x64` and `ARM64` (runtime-verified on Linux & Windows; native macOS builds in public **Beta**):

| Starter Recipe | Best For | Included Packages & Highlights |
| --- | --- | --- |
| **mpvhub Official Essentials** | Everyday first-party starter | `hold-speed`, `night-audio`, `chapter-skip`, `sub-pause`, `sharpen-lite`, `file-remote`, `bookmarks` (official plugins only) |
| **Minimal Modern** | Clean, all-purpose upgrade | `uosc` modern UI, `thumbfast` thumbnails, `autoload`, `memo` watch history, `hold-speed`, `smart-pause`, `stream-reload` |
| **Anime 4K + Danmaku** | Anime fans | `uosc`, `thumbfast`, `autoload`, `Anime4K` (preset switching), `uvu-anime` (Bangumi comments + danmaku), `hold-speed`, `chapter-skip` + debanding |
| **Cinema HDR** | 4K HDR movies & big screens | `uosc`, `thumbfast`, `SSimSuperRes`, `KrigBilateral`, `auto-crop` (21:9), `night-audio`, `stream-reload` + HDR tone mapping & large cache |
| **Language Listening & Shadowing** | Studying with subtitles | `uosc`, `sub-pause` (auto-pause / replay / blind peek), `bookmarks` (A-B loop), `hold-speed` |
| **Late-Night Cozy Bedside** | Dorms & bedtime viewing | `ModernZ` bar, `thumbfast`, `night-audio`, `sleep-timer` (gentle fade-out), `file-remote`, `smart-pause` |
| **Low-Power Laptop** | Battery-first on the go | `ModernZ` bar, `thumbfast`, `autoload`, `smart-pause`, `sleep-timer`, `night-audio` + low-power hardware decoding defaults |

---

## 12 Official Plugins (`v1.3.0`)

All 12 first-party plugins are maintained independently under [`plugins/`](plugins/README.md), each with its own guide, open-source license, and zero default hotkey conflicts:

| Plugin | Package ID & Version | Guide | What It Does |
| --- | --- | --- | --- |
| **All Official Plugins** | 12 official packages | [plugins/README.md](plugins/README.md) | Complete catalog with versions, categories, CLI installs, and developer notes |
| **Auto Black-Bar Crop** | `mpvhub/auto-crop` `1.0.2` | [auto-crop](plugins/auto-crop/README.md) | Detects and crops 21:9 letterbox black bars with one keystroke and restores cleanly |
| **Bookmarks & A-B Loop** | `mpvhub/bookmarks` `1.0.3` | [bookmarks](plugins/bookmarks/README.md) | Save timestamp bookmarks, loop favorite A-B clips, and jump from desktop or phone |
| **Chapter Auto-Skip** | `mpvhub/chapter-skip` `1.0.2` | [chapter-skip](plugins/chapter-skip/README.md) | Automatically skips openings, endings, and sponsor chapters with instant undo |
| **Remote Media Browser** | `mpvhub/file-remote` `1.0.3` | [file-remote](plugins/file-remote/README.md) | Browse local video folders (`~/Videos` / `~/Movies` by default) and launch videos from your phone |
| **Hold to Fast-Forward** | `mpvhub/hold-speed` `1.0.2` | [hold-speed](plugins/hold-speed/README.md) | Hold a key for temporary 2x/3x fast-forward and release to snap back to normal speed |
| **Night Audio & Clear Voice** | `mpvhub/night-audio` `1.0.2` | [night-audio](plugins/night-audio/README.md) | Late-night loudness leveling (no sudden explosions) and clear dialogue boost |
| **Sharpen Lite** | `mpvhub/sharpen-lite` `1.0.1` | [sharpen-lite](plugins/sharpen-lite/README.md) | Ultra-lightweight contrast sharpening GLSL shader |
| **Sleep Timer & Gentle Fade** | `mpvhub/sleep-timer` `1.0.2` | [sleep-timer](plugins/sleep-timer/README.md) | Countdown or end-of-episode sleep timer with smooth 15-second volume fade-out |
| **Smart Pause on Minimize** | `mpvhub/smart-pause` `1.0.2` | [smart-pause](plugins/smart-pause/README.md) | Automatically pauses video when minimized and resumes when restored (skips audio-only playback) |
| **Auto Stream Reconnect** | `mpvhub/stream-reload` `1.0.2` | [stream-reload](plugins/stream-reload/README.md) | Automatically reconnects stalled NAS, WebDAV, or HTTP streams and resumes at the same spot |
| **Language Listening Assistant** | `mpvhub/sub-pause` `1.1.2` | [sub-pause](plugins/sub-pause/README.md) | Pause at every subtitle line, replay sentences, or hide and peek subtitles while studying |
| **UvU Anime** | `uvu/uvu-anime` `0.2.4` | [uvu-anime](plugins/uvu-anime/README.md) | Bangumi episode comments & reviews (direct official API by default, optional `cfdanban` gateway fallback), offline `.xml` danmaku, and optional online Dandanplay danmaku (read-only `cfdanban` relay, self-hosted gateway, or own API credentials; zero tracking/storage, no SLA on shared free tier) with Phone Companion controls |

> The 20 curated community packages (18 scripts/UIs/shaders + 2 SIL OFL-1.1 subtitle font packs) are verified and published in **[BeingNoAbility/mpvhub-registry](https://github.com/BeingNoAbility/mpvhub-registry)**.

---

## Technical Details

<details>
<summary><strong>Architecture, Accessibility & Security Guarantees</strong></summary>

### Lossless `mpv.conf` Engine & Config Doctor
- **Zero-write first scan & redacted reports (Config Doctor)**: Inspects your local `mpv` config directory, installed scripts, external CLI dependencies (`systemDeps`), and live `mpv` capabilities (`--list-options`, `--vo=help`, `--hwdec=help`, `--audio-device=help`, cached by `(mpvBin, mtime, size)`). Copy a privacy-safe diagnostic report in one click inside the Studio WebUI (or run `mpvhub doctor --redact`) with home directory paths and usernames stripped automatically.
- **Lossless `[default]` anchor & custom shader preservation**: Mounts a single `include="~~/.mpvhub/managed.mpv.conf"` anchor with a `[default]` scope reset so user profiles never swallow managed settings. Preserves comments, blank lines, custom profiles, hand-written conditional/unconditional shaders across tiers, `uosc` `#menu:` annotations, UTF-8 BOM, CRLF, and dotfiles symlinks (GNU Stow / Nix / chezmoi).
- **CAS optimistic locking + real-mpv Dry-run + 30 snapshots**: Uses JS-safe millisecond revision + SHA-256 matching to prevent concurrent overwrites, validates configs in an isolated temporary directory with real `mpv` before saving, and keeps 30 atomic rollback snapshots.
- **Dual-mode live preview**: Attaching to a running `mpv` window only touches `PropertyGuard`-protected hot-reloadable properties (atomically restored on cancel); restart-required options launch an isolated sandbox preview window.
- **Unified `input.conf` manager & `slang`/`alang` language presets**: Preserves comments, `uosc` `#!`/`#menu:` annotations, and read-only `# >>> mpvhub-managed` blocks byte-for-byte while appending user overrides at EOF; validates edits with real `mpv` Dry-run (downgrading untouched errors to `[pre-existing]` warnings); gates high-risk OS-exec bindings behind explicit confirmation (`HTTP 422`) and never live-pushes them via IPC; hot-applies safe `default`-section bindings via `keybind` while automatically skipping windows launched with a custom `--input-conf`; provides a live `input-bindings` inspector and `input.conf`-scoped snapshot rollback. Track 2 offers 6 curated BCP-47 + fansub `slang`/`alang` presets with server-side tag validation and one-click reset.

### Signed Marketplace & Supply-Chain Security
- **Detached Ed25519 signatures with anti-rollback & anti-freeze**: Built-in official public key (`official-2026`), signed `index.v1.sig.json` (domain prefix `mpvhub-index-v1\n`), multi-key rotation, streaming `<= 16 MiB` anti-gzip-bomb decompression, local monotonic `maxSerial` enforcement, 90-day `expiresAt` anti-freeze warning, zero-trust signed disk cache, mirror/proxy fallback, and optional third-party Taps (TOFU key pinning).
- **Deterministic packaging, static capability auditing & provenance**: `mpvhub-regtool` produces byte-identical `.tar.gz` archives, audits 5 capability flags (`native-binary`, `subprocess`, `network`, `fs-write`, `dynamic-code`) automatically during packaging and install, and records full `provenance` (`sourceRepo` / `sourceCommit` / `builtBy`) for all 32 packages. Extraction strictly blocks Zip-Slip and symlinks/hardlinks.
- **Virtual slots, `osOverrides`, 3-OS hotkey gate & single-file ownership**: Mutual exclusion via `provides: ["slot:*"]` moves displaced scripts safely to `~~/.mpvhub/disabled/` while keeping user `script-opts`. Supports per-OS `osOverrides`, rejects silent overwrites of unmanaged files, protects user-modified files via per-file SHA-256 tracking, and validates all packages and recipes against a 3-OS dual-track zero-hotkey-conflict gate.
- **5-stage GLSL shader pipeline, `shaderPresets` & progressive L1/L2/L3 forms**: Deterministic shader ordering (`pre-scale` -> `chroma-upscale` -> `luma-upscale` -> `post-scale` -> `sharpen`) with one-click preset + `Off` switching (`shaderPresets`), L1 static Lua/MuJS `read_options` form discovery, L2 manifest `optionsSchema` (including write-only `0600` secrets & `l10n`), and L3 `ext-v1` live extensions managed by `mpvhub ext-serve`.
- **Live locale, `script-opts` IPC & managed keybindings**: Syncs `user-data/mpvhub-locale` live to active `mpv` windows, hot-pushes non-secret `script-opts` updates via IPC, isolates per-plugin keybinding overrides (including `mode: "hold"`) in `~~/.mpvhub/keybindings.json`, and supports non-destructive `recipe.scriptOptsDefaults`.

### Dual Security Planes, Accessibility & Core Neutrality
- **Admin Plane (`127.0.0.1:<port>`)**: Strict `Host` validation (anti-DNS-rebinding), one-time 30s `#token=` bootstrap to `HttpOnly` cookie, `X-CSRF-Token`, zero CORS, strict CSP, and optional auto-idle exit.
- **Opt-in Companion Plane (separate LAN port)**: Physically isolated `ServeMux` (all admin/write/install routes return `404`), pure-Go inline SVG QR code + 60s 6-digit pairing PIN (invalidated after 5 failed attempts), compact 2-row mobile header with multi-window switcher, live seek & volume controls, localized shader preset switching, and 3 orthogonal data-driven L3 extension primitives (`controls`, `browser`, `feed`) + optional SSE event stream. *(Plaintext HTTP on local Wi-Fi — see [SECURITY.md](SECURITY.md).)*
- **WCAG 2.1 AA WebUI Accessibility**: Complete ARIA landmarks, live status announcements, roving keyboard navigation for tabs and dialogs, and high-contrast Light & Dark themes across Studio and Companion.
- **100% plugin-neutral core**: Enforced by `TestMPVHubPurityGate`; zero external Go dependencies (`CGO_ENABLED=0` pure stdlib); embedded Preact WebUI `~103 KiB` gzip total / `~30 KiB` Companion (CI budget `<= 150 KiB` total / `<= 40 KiB` Companion).

</details>

<details>
<summary><strong>CLI Reference</strong></summary>

On Windows terminals, run `mpvhub.com` (or `mpvhub` when `mpvhub.com` is on `PATH`). On Linux and macOS, run `mpvhub`:

```bash
# Connect mpvhub to mpv (writes embedded mpvhub.lua & absolute binary path; --no-key for zero hotkeys)
mpvhub init [--mpv-config-dir=<dir>] [--bind-key="Ctrl+,"] [--no-key]

# Launch or stop the visual Studio control center (single-instance; opens browser by default)
mpvhub studio [--mpv-config-dir=<dir>] [--no-browser] [--no-idle-exit]
mpvhub stop

# Launch LAN phone Companion standalone
mpvhub companion [--lan=true] [--addr=0.0.0.0:18765]

# Zero-write configuration & dependency health check (--redact strips home path & username)
mpvhub doctor [--mpv-config-dir=<dir>] [--json] [--redact]

# Package management, upgrades & 2 KiB recipe share codes
mpvhub list [--mpv-config-dir=<dir>] [--json]
mpvhub install [--recipe=mpvhub-essentials] [--share-code=mpvhub1:...] [namespace/slug ...]
mpvhub install --local [--artifact-meta=pack.json] [--mpv-config-dir=<dir>] <manifest.yaml|json> <archive.tar.gz|zip>
mpvhub upgrade [--mpv-config-dir=<dir>] [--tap=official]
mpvhub share export [--mpv-config-dir=<dir>] [--name="My Setup"]
mpvhub share decode <mpvhub1:...>
mpvhub enable <namespace/slug>
mpvhub disable <namespace/slug>
mpvhub remove <namespace/slug>

# L3 extension supervisor, ext-v1 runtime verification & package toolchain
mpvhub ext-serve --mpv-pid=<pid> [--mpv-socket=<ipc>] -- <command> [args...]
mpvhub ext-check [--runtime-dir=<dir>] [--json] [windowId|pluginId]
mpvhub-regtool lint --draft <manifest.yaml|pkg-dir>
mpvhub-regtool pack --src <dir> --out <pkg.tar.gz> [--exclude="tests/*"]
mpvhub-regtool scan <pkg-dir|archive.tar.gz>

# Version & runtime directory
mpvhub version
mpvhub print-runtime-dir
```

</details>

<details>
<summary><strong>Repository Layout, Building from Source & Testing</strong></summary>

### Directory Structure

```text
.
├── go.mod                  # Root Go module (github.com/BeingNoAbility/mpvhub, 0 external deps)
├── cmd/
│   ├── mpvhub/             # Main binary (Studio / Companion / Doctor / ext-serve / CLI package manager)
│   └── mpvhub-regtool/     # Deterministic packager, static risk scanner & Ed25519 index signer
├── internal/studio/        # 100% plugin-neutral Admin + Companion HTTP/SSE server
├── pkg/                    # Core stdlib packages (mpvenv, mpvconf, inputconf, mpvipc, mpvguard, registry, runtimehub, websec, ...)
├── lua/mpvhub.lua          # Lightweight zero-hijack mpv bridge script (incl. Flatpak host bridging)
├── webui/                  # Preact + TypeScript dual-entry frontend & Go embed bridge
├── registry/               # JSON Schemas, build/validation scripts, 32 manifests & 7 starter recipes
├── packaging/homebrew/     # Homebrew Formula template (for upcoming tap)
├── docs/                   # Plugin authoring guide, ext-v1 & mpv-pkg specs, release runbook, JSON Schemas, screenshots
├── examples/               # Zero-dependency Python ext-v1 reference extension
├── scripts/                # Real vanilla mpv end-to-end integration test suites
└── plugins/                # 12 independent first-party plugins (each with its own README & license)
```

### Build from Source

Prerequisites: **Go 1.26+** (zero external Go deps), **Node.js 20+** (optional; only needed for full embedded WebUI), and **stock `mpv >= 0.37`**. The official registry Ed25519 public key is embedded by default.

```bash
# 1. Build embedded Preact WebUI (outputs to webui/dist/)
cd webui && npm ci && npm run build && cd ..

# 2. Build mpvhub with embedded WebUI (or omit `-tags embed_webui` for pure-Go fallback)
CGO_ENABLED=0 go build -trimpath -tags embed_webui -ldflags="-s -w" -o mpvhub ./cmd/mpvhub

# 3. (Optional) Build Windows console CLI shim (mpvhub.com)
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -tags "cui_shim embed_webui" -ldflags="-s -w" -o mpvhub.com ./cmd/mpvhub

# 4. (Optional) Build registry packaging & signing tool
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o mpvhub-regtool ./cmd/mpvhub-regtool
```

### Verification & Tests

```bash
# Go vet, purity gate & race tests
go vet -tags embed_webui ./...
go test -count=1 -v -race -tags embed_webui ./...

# Registry manifests, recipes & 3-OS dual-track zero-conflict hotkey gate
python3 registry/scripts/build-index.py --registry-dir registry --validate-schema --draft --out /tmp/mpvhub-index.json

# Frontend typecheck, unit tests & production build
cd webui && npm run typecheck && npm run test && npm run build && cd ..

# Real vanilla mpv integration, v1.4.0 input.conf/lang & plugin E2E suites (requires mpv + ffmpeg)
python3 scripts/test-mpv-integration.py
python3 scripts/e2e_inputconf_and_lang.py
python3 scripts/test-v1-plugins-e2e.py
```

</details>

<details>
<summary><strong>Plugin Developer Docs & Protocol Specifications</strong></summary>

| Document / Asset | Path | Description |
| --- | --- | --- |
| **Plugin Authoring Guide** | [docs/plugin-dev-guide.md](docs/plugin-dev-guide.md) | Progressive L1/L2/L3 authoring guide, `ext-serve`, IPC & filter conventions, and 5-step local test loop (`lint` / `pack` / `scan` / `install --local` / `ext-check`) |
| **`ext-v1` Protocol Spec** | [docs/ext-v1-spec.md](docs/ext-v1-spec.md) | Runtime extension protocol: `ext-serve`, multi-plugin concurrency, write-only `secret` fields, 3 Companion primitives (`controls` / `browser` / `feed`), optional SSE |
| **`ext-v1` JSON Schema** | [docs/schemas/ext-v1.schema.json](docs/schemas/ext-v1.schema.json) | Language-agnostic JSON Schema (Draft 2020-12) for validation & code generation |
| **`mpv-pkg` Package Spec** | [docs/mpv-pkg-spec.md](docs/mpv-pkg-spec.md) | `manifest.yaml`, SemVer 2.0.0, virtual slots, 5-stage shader pipeline, `shaderPresets`, `osOverrides`, `capabilities` & `mpvhub-regtool` reference |
| **Dual-Repo Release Runbook** | [docs/release-runbook.md](docs/release-runbook.md) | Authoritative dual-repo version-bump, `scanner.go` rollout, signing, and publishing workflow |
| **Minimal Python `ext-v1` Example** | [examples/minimal-ext-py/README.md](examples/minimal-ext-py/README.md) | Zero-dependency Python 3 Admin + Companion reference extension (`example/lyrics-demo`) hosted by `mpvhub ext-serve` and verified with `mpvhub ext-check` |

</details>

---

## Security & Support

- **Privacy & Security Policy**: `mpvhub` core performs **zero telemetry** and makes no network requests unless you browse or install plugins. Optional `uvu-anime` online danmaku relay details (`cfdanban`, zero tracking/storage, one-click disable) and private vulnerability reporting are documented in [SECURITY.md](SECURITY.md) and [plugins/uvu-anime/README.md](plugins/uvu-anime/README.md).
- If `mpvhub` makes watching with `mpv` more enjoyable, consider buying me a coffee or supporting ongoing maintenance:
  - **Ko-fi**: [ko-fi.com/beingnoability](https://ko-fi.com/beingnoability)
  - **Afdian**: [afdian.com/a/BeingNoAbility](https://afdian.com/a/BeingNoAbility)

---

## License

See [LICENSE](LICENSE) and [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt).
