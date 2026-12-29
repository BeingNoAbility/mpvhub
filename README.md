# mpvhub

English | [简体中文](./README.zh-CN.md)

**A friendly visual control center, one-click plugin store, and phone remote for stock [mpv](https://mpv.io/).**

`mpvhub` makes `mpv` easy to enjoy without editing config files by hand or hunting down scripts across GitHub. It works alongside official, unmodified `mpv` (Linux, Windows, and macOS Beta) — so whenever `mpv` updates, everything keeps working seamlessly.

<p align="center">
  <img src="docs/assets/studio-store-en.png" alt="mpvhub Studio — Plugin Store & Curated Starter Packs" width="960" />
</p>

| Visual `mpv.conf` + Live Diff & Dry-Run (Dark Theme) | Phone Companion Remote (Local Wi-Fi) |
| :---: | :---: |
| <img src="docs/assets/studio-mpvconf-dark.png" alt="Visual mpv.conf editor with live Diff and Dry-run preview" width="600" /> | <img src="docs/assets/companion-remote.png" alt="Phone Companion remote UI" width="220" /> |

---

## Why mpvhub?

- **Visual settings instead of editing `mpv.conf`**: Tune video quality, hardware decoding, audio, and subtitles with clean sliders and switches, preview changes safely with real `mpv` Dry-run, and undo any time. Your existing `mpv.conf` comments and hand-written tweaks stay untouched.
- **One-click Plugin Store & 7 Starter Packs**: Browse **[32 ready-to-install plugins, shaders, and free subtitle fonts](https://beingnoability.github.io/mpvhub-registry/)**, or apply a curated Starter Pack in one click (Essentials, Minimal Modern, Anime & Danmaku, Cinema HDR, Language Learning, Bedtime Cozy, Laptop Battery).
- **Phone remote via QR code**: Scan a QR code on your trusted home Wi-Fi to control playback, switch episodes, manage bookmarks, or adjust plugins right from your phone or tablet.
- **Gentle guided setup & health check**: Start in **Simple Mode** with a skippable 3-step wizard that helps locate or install `mpv`, checks for common configuration issues, and lets you switch to **Pro Mode** whenever you want full control.
- **Zero lock-in, works with stock `mpv`**: `mpvhub` never forks or patches `mpv`. You can pause, disable, or uninstall any plugin cleanly, or exit `mpvhub` with one click from the web panel.

---

## Quick FAQ: How Is `mpvhub` Different?

- **vs. IINA / mpv.net / Celluloid (mpv wrappers & forks)**: `mpvhub` never forks or replaces `mpv`. You keep stock upstream `mpv` (and all its latest releases) while getting a visual control center, signed plugin marketplace, and phone remote on the side.
- **vs. Hand-written `mpv.conf` & Dotfiles (GNU Stow / Nix / chezmoi)**: `mpvhub` adds just one managed include line to your `mpv.conf` (safely isolated from your custom profiles), preserves comments, formatting, and symlinks, tests changes with real `mpv` before saving, and keeps 30 automatic rollback snapshots.
- **vs. Manually installing `uosc` / `Anime4K` / scripts**: Every download is cryptographically signed and checksum-verified, shaders are stacked in the right order automatically with one-click preset switching (`Mode A/B/C` + `Off`), conflicting UI bars swap cleanly without clashing, and default hotkeys are checked automatically for zero conflicts.
- **vs. Electron desktop wrappers**: `mpvhub` is a single lightweight native binary with a tiny built-in web UI (`< 80 KiB` gzip) — instant startup, minimal footprint, and zero leftover files when removed.

---

## Get Started in 2 Minutes

1. **Download `mpvhub`** for your system from [GitHub Releases](https://github.com/BeingNoAbility/mpvhub/releases/latest) (each release includes a quick platform & architecture table at the top):
   - **Windows** (`x64` / `ARM64`): Unzip and double-click **`mpvhub.exe`** — your browser opens directly with no black console window (`mpvhub.com` in the same folder is only for terminal CLI use).
     - *SmartScreen note*: Because binaries are currently unsigned open-source builds, Windows Defender SmartScreen may show a warning on first run — verify the archive against `SHA256SUMS.txt` if desired, then click **More info → Run anyway**.
     - *No `mpv` installed yet?* You can still launch `mpvhub.exe` first — the welcome wizard includes a one-click `winget` installer and a portable `mpv` folder picker.
   - **macOS (Beta)** (`Apple Silicon` / `Intel`): Unzip and run `./mpvhub`. If downloaded via browser, clear macOS quarantine once before launching:
     ```bash
     xattr -dr com.apple.quarantine /path/to/mpvhub
     ```
     - *Right-Option (`Alt+...`) shortcuts*: By default, `mpv` on macOS treats the Right Option key as `AltGr` (for typing special characters) rather than an `Alt` modifier. If you want Right Option to trigger `Alt+...` plugin shortcuts just like Left Option, add `input-right-alt-gr=no` to your `mpv.conf`.
   - **Linux** (`x64` / `ARM64`): Extract the tarball and run `./mpvhub` (requires upstream `mpv >= 0.37` or Flatpak `io.mpv.Mpv`).
2. **Follow the 3-step welcome wizard** in your browser (switches freely between **English** and **简体中文**, **Light** and **Dark** themes).
3. **Optional shortcut inside `mpv`**: Click **Connect to mpv** in the panel (or run `mpvhub init`) so you can press `Ctrl+,` inside any `mpv` window to pop open `mpvhub` anytime.

> Prefer browsing plugins before installing? Visit the live **[mpvhub Plugin Store](https://beingnoability.github.io/mpvhub-registry/)**.

---

## Curated Starter Packs

Apply a complete, hotkey-conflict-free setup in one click (checked for compatibility and zero hotkey conflicts across Linux, Windows, and macOS on `x64` & `ARM64`; runtime-verified on Linux & Windows, with native macOS builds in **Beta**):

| Starter Pack | Best For | Included Plugins & Highlights |
| --- | --- | --- |
| **mpvhub Official Essentials** | Everyday first-party starter | `hold-speed`, `night-audio`, `chapter-skip`, `sub-pause`, `sharpen-lite`, `file-remote`, `bookmarks` (official plugins only) |
| **Minimal Modern** | Clean, all-purpose upgrade | `uosc` modern UI, `thumbfast` thumbnails, `autoload`, `memo` watch history, `hold-speed`, `smart-pause`, `stream-reload` |
| **Anime 4K + Danmaku** | Anime fans | `uosc`, `thumbfast`, `autoload`, `Anime4K` (preset switching), `uvu-anime` (Bangumi comments + danmaku), `hold-speed`, `chapter-skip` + debanding |
| **Cinema HDR** | 4K HDR movies & big screens | `uosc`, `thumbfast`, `SSimSuperRes`, `KrigBilateral`, `auto-crop` (21:9), `night-audio`, `stream-reload` + HDR tone mapping & large cache |
| **Language Listening & Shadowing** | Studying with subtitles | `uosc`, `sub-pause` (auto-pause / replay / blind peek), `bookmarks` (A-B loop), `hold-speed` |
| **Late-Night Cozy Bedside** | Dorms & bedtime viewing | `ModernZ` bar, `thumbfast`, `night-audio`, `sleep-timer` (gentle fade-out), `file-remote`, `smart-pause` |
| **Low-Power Laptop** | Battery-first on the go | `ModernZ` bar, `thumbfast`, `autoload`, `smart-pause`, `sleep-timer`, `night-audio` + low-power hardware decoding defaults |

---

## Official Plugins

All 12 first-party plugins are maintained independently under [`plugins/`](plugins/README.md), each with its own guide, license, and zero default hotkey conflicts:

| Plugin | Guide | What It Does |
| --- | --- | --- |
| **All Official Plugins** | [plugins/README.md](plugins/README.md) | Full bilingual directory of all 12 official plugins |
| **`uvu-anime`** | [plugins/uvu-anime/README.md](plugins/uvu-anime/README.md) | Bangumi episode comments & reviews (direct official API by default, optional `cfdanban` gateway fallback), offline `.xml` danmaku, and Dandanplay online danmaku (via read-only `cfdanban` relay, self-hosted gateway, or your own API credentials; no tracking/storage, no SLA on shared free tier) with phone remote controls |
| **`hold-speed`** | [plugins/hold-speed/README.md](plugins/hold-speed/README.md) | Hold a key for temporary 2×/3× fast-forward, release to return to normal speed |
| **`smart-pause`** | [plugins/smart-pause/README.md](plugins/smart-pause/README.md) | Automatically pauses when minimized and resumes when restored (skips audio-only playback) |
| **`stream-reload`** | [plugins/stream-reload/README.md](plugins/stream-reload/README.md) | Automatically reconnects stalled NAS / WebDAV / online streams and resumes at the same spot |
| **`auto-crop`** | [plugins/auto-crop/README.md](plugins/auto-crop/README.md) | Detects and crops 21:9 letterbox black bars with one keystroke and restores cleanly |
| **`night-audio`** | [plugins/night-audio/README.md](plugins/night-audio/README.md) | Late-night loudness leveling (no sudden explosions) and clear dialogue boost |
| **`sleep-timer`** | [plugins/sleep-timer/README.md](plugins/sleep-timer/README.md) | Countdown or end-of-episode sleep timer with smooth 15-second volume fade-out |
| **`sub-pause`** | [plugins/sub-pause/README.md](plugins/sub-pause/README.md) | Language learning assistant: pause at every subtitle, replay sentences, or hide & peek subtitles |
| **`chapter-skip`** | [plugins/chapter-skip/README.md](plugins/chapter-skip/README.md) | Automatically skips openings, endings, and sponsor chapters with instant undo |
| **`sharpen-lite`** | [plugins/sharpen-lite/README.md](plugins/sharpen-lite/README.md) | Lightweight picture sharpening shader |
| **`file-remote`** | [plugins/file-remote/README.md](plugins/file-remote/README.md) | Browse your media folder (`~/Videos` / `~/Movies` by default) and launch videos from your phone |
| **`bookmarks`** | [plugins/bookmarks/README.md](plugins/bookmarks/README.md) | Save timestamp bookmarks, loop favorite clips, and jump from desktop or phone |

> Community scripts, GLSL shaders, and SIL OFL-1.1 subtitle font packs are curated and verified in **[BeingNoAbility/mpvhub-registry](https://github.com/BeingNoAbility/mpvhub-registry)**.

---

## Technical Details

<details>
<summary><strong>Architecture & Security Guarantees</strong></summary>

### Lossless `mpv.conf` Engine & Config Doctor
- **Zero-write first scan (Config Doctor)**: Inspects your local mpv config directory, installed scripts, external CLI dependencies (`systemDeps`), and live `mpv` capabilities (`--list-options`, `--vo=help`, `--hwdec=help`, `--audio-device=help`, cached by `(mpvBin, mtime, size)`). Supports `mpvhub doctor --redact` for privacy-safe bug reports.
- **Lossless `[default]` anchor**: Mounts a single `include="~~/.mpvhub/managed.mpv.conf"` anchor with a `[default]` scope reset so user profiles never swallow managed settings. Preserves comments, blank lines, custom profiles, `uosc` `#menu:` annotations, UTF-8 BOM, CRLF, and dotfiles symlinks (GNU Stow / Nix / chezmoi).
- **CAS optimistic locking + real-mpv Dry-run + 30 snapshots**: Uses JS-safe millisecond revision + SHA-256 matching to prevent concurrent overwrites, validates configs in an isolated temporary directory with real `mpv` before saving, and keeps 30 atomic rollback snapshots.
- **Dual-mode live preview**: Attaching to a running `mpv` window only touches `PropertyGuard`-protected hot-reloadable properties (atomically restored on cancel); restart-required options launch an isolated sandbox preview window.

### Signed Marketplace & Supply-Chain Security
- **Detached Ed25519 signatures with anti-rollback & anti-freeze**: Built-in official public key (`official-2026`), signed `index.v1.sig.json` (domain prefix `mpvhub-index-v1\n`), multi-key rotation, streaming `<= 16 MiB` anti-gzip-bomb decompression, local monotonic `maxSerial` enforcement, 90-day `expiresAt` anti-freeze warning, zero-trust signed disk cache, mirror/proxy fallback, and optional third-party Taps (TOFU key pinning).
- **Deterministic packaging, static capability auditing & provenance**: `mpvhub-regtool` produces byte-identical `.tar.gz` archives, audits 5 capability flags (`native-binary`, `subprocess`, `network`, `fs-write`, `dynamic-code`) automatically during packaging and install, and records full `provenance` (`sourceRepo` / `sourceCommit` / `builtBy`) for all 32 packages. Extraction strictly blocks Zip-Slip and symlinks/hardlinks.
- **Virtual slots, `osOverrides` & single-file ownership**: Mutual exclusion via `provides: ["slot:*"]` moves displaced scripts safely to `~~/.mpvhub/disabled/` while keeping user `script-opts`. Supports per-OS `osOverrides`, rejects silent overwrites of unmanaged files, and protects user-modified files via per-file SHA-256 tracking.
- **5-stage GLSL shader pipeline, `shaderPresets` & progressive L1/L2/L3 forms**: Deterministic shader ordering (`pre-scale` → `chroma-upscale` → `luma-upscale` → `post-scale` → `sharpen`) with one-click preset + `Off` switching (`shaderPresets`), L1 static Lua/MuJS `read_options` form discovery, L2 manifest `optionsSchema` (including write-only `0600` secrets & `l10n`), and L3 `ext-v1` live extensions managed by `mpvhub ext-serve`.
- **Live locale, `script-opts` IPC & managed keybindings**: Syncs `user-data/mpvhub-locale` live to active `mpv` windows, hot-pushes non-secret `script-opts` updates via IPC, isolates per-plugin keybinding overrides (including `mode: "hold"`) in `~~/.mpvhub/keybindings.json`, and supports non-destructive `recipe.scriptOptsDefaults`.

### Dual Security Planes & Core Neutrality
- **Admin Plane (`127.0.0.1:<port>`)**: Strict `Host` validation (anti-DNS-rebinding), one-time 30s `#token=` bootstrap to `HttpOnly` cookie, `X-CSRF-Token`, zero CORS, strict CSP, and optional auto-idle exit.
- **Opt-in Companion Plane (separate LAN port)**: Physically isolated `ServeMux` (all admin/write/install routes return `404`), pure-Go inline SVG QR code + 60s 6-digit pairing PIN (invalidated after 5 failed attempts), multi-window switcher, and 3 orthogonal data-driven extension primitives (`controls`, `browser`, `feed`) + optional SSE event stream. *(Plaintext HTTP on local Wi-Fi — see [SECURITY.md](SECURITY.md).)*
- **100% plugin-neutral core**: Enforced by `TestMPVHubPurityGate`; zero external Go dependencies (`CGO_ENABLED=0` pure stdlib); embedded Preact WebUI `< 100 KiB` gzip.

</details>

<details>
<summary><strong>CLI Reference</strong></summary>

```bash
# Connect mpvhub to mpv (writes embedded mpvhub.lua & absolute binary path; --no-key for zero hotkeys)
mpvhub init [--mpv-config-dir=<dir>] [--bind-key="Ctrl+,"] [--no-key]

# Launch visual Studio control center (single-instance, opens browser by default)
mpvhub studio [--mpv-config-dir=<dir>] [--no-browser] [--no-idle-exit]

# Launch LAN phone Companion standalone
mpvhub companion [--lan=true] [--addr=0.0.0.0:18765]

# Zero-write configuration & dependency health check (--redact strips home path/username for issues)
mpvhub doctor [--mpv-config-dir=<dir>] [--json] [--redact]

# Package management, upgrades & 2KB recipe share codes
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
├── pkg/                    # Core stdlib packages (mpvenv, mpvconf, mpvipc, mpvguard, registry, runtimehub, websec, ...)
├── lua/mpvhub.lua          # Lightweight zero-hijack mpv bridge script
├── webui/                  # Preact + TypeScript dual-entry frontend & Go embed bridge
├── registry/               # JSON Schemas, build/validation scripts, 32 manifests & 7 starter recipes
├── packaging/homebrew/     # Homebrew Formula template (for upcoming tap)
├── docs/                   # Plugin authoring guide, ext-v1 & mpv-pkg specs, JSON Schemas, screenshots
├── examples/               # Zero-dependency ext-v1 Python reference extension
├── scripts/                # Real vanilla mpv end-to-end integration test suites
└── plugins/                # 12 independent first-party plugins (each with its own README & license)
```

### Build from Source

Prerequisites: **Go 1.22+** (zero external Go deps), **Node.js 20+** (optional; only needed for full embedded WebUI), and **stock `mpv >= 0.37`**. The official registry Ed25519 public key is embedded by default.

```bash
# 1. Build embedded Preact WebUI (outputs to webui/dist/)
cd webui && npm ci && npm run build && cd ..

# 2. Build mpvhub with embedded WebUI (or omit `-tags embed_webui` for pure-Go fallback)
CGO_ENABLED=0 go build -trimpath -tags embed_webui -ldflags="-s -w" -o mpvhub ./cmd/mpvhub

# 3. (Optional) Build registry packaging & signing tool
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o mpvhub-regtool ./cmd/mpvhub-regtool
```

### Verification & Tests

```bash
# Go vet, purity gate & race tests
go vet ./...
go test -count=1 -v -race -tags embed_webui ./...

# Registry manifests, recipes & zero-conflict default hotkey gate
python3 registry/scripts/build-index.py --registry-dir registry --validate-schema --draft --out /tmp/mpvhub-index.json

# Frontend typecheck & production build
cd webui && npm run typecheck && npm run build && cd ..

# Real vanilla mpv integration & plugin E2E proof suites (requires mpv + ffmpeg)
python3 scripts/test-mpv-integration.py
python3 scripts/test-v1-plugins-e2e.py
```

</details>

<details>
<summary><strong>Plugin Developer Docs & Protocol Specifications</strong></summary>

| Document / Asset | Path | Description |
| --- | --- | --- |
| **Plugin Authoring Guide** | [docs/plugin-dev-guide.md](docs/plugin-dev-guide.md) *(Chinese)* | Progressive L1/L2/L3 authoring guide, `ext-serve`, IPC & filter conventions, and 5-step local test loop (`lint` / `pack` / `scan` / `install --local` / `ext-check`) |
| **`ext-v1` Protocol Spec** | [docs/ext-v1-spec.md](docs/ext-v1-spec.md) *(Chinese)* | Runtime extension protocol: `ext-serve`, multi-plugin concurrency, write-only `secret` fields, 3 Companion primitives (`controls` / `browser` / `feed`), optional SSE |
| **`ext-v1` JSON Schema** | [docs/schemas/ext-v1.schema.json](docs/schemas/ext-v1.schema.json) | Language-agnostic JSON Schema (Draft 2020-12) for validation & code generation |
| **`mpv-pkg` Package Spec** | [docs/mpv-pkg-spec.md](docs/mpv-pkg-spec.md) *(Chinese)* | `manifest.yaml`, SemVer 2.0.0, virtual slots, 5-stage shader pipeline, `shaderPresets`, `osOverrides`, `capabilities` & `mpvhub-regtool` reference |
| **Minimal Python `ext-v1` Example** | [examples/minimal-ext-py/](examples/minimal-ext-py/) | ~165-line full Admin + Companion zero-dependency example (minimal single-plane ~45 lines) verified with `mpvhub ext-check` |

</details>

---

## Security & Support

- **Privacy & Security Policy**: `mpvhub` core performs **zero telemetry** and makes no network requests unless you browse/install plugins. Optional `uvu-anime` online danmaku relay details (`cfdanban`, zero tracking/storage, one-click disable) and private vulnerability reporting are documented in [SECURITY.md](SECURITY.md) and [plugins/uvu-anime/README.md](plugins/uvu-anime/README.md).
- If `mpvhub` makes watching with `mpv` more enjoyable, consider buying me a coffee or supporting ongoing maintenance:
  - **Ko-fi**: [ko-fi.com/beingnoability](https://ko-fi.com/beingnoability)
  - **爱发电 (Afdian)**: [afdian.com/a/BeingNoAbility](https://afdian.com/a/BeingNoAbility)

---

## License

See [LICENSE](LICENSE) and [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt).
