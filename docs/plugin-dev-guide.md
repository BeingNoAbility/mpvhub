English | [简体中文](plugin-dev-guide.zh-CN.md)

# mpvhub Plugin Developer Guide

> This guide is for developers building GLSL shaders, font packs, Lua/MuJS scripts, or standalone process extensions (Go, Python, Rust, Node.js, etc.) for unmodified upstream **`mpv >= 0.37`** on Linux, macOS, and Windows.
>
> Specifications & Reference Examples:
> - [`mpv-pkg` Packaging, Manifest & Governance Spec](mpv-pkg-spec.md) | [`mpv-pkg.schema.json`](../registry/schema/mpv-pkg.schema.json) | [`recipe.schema.json`](../registry/schema/recipe.schema.json)
> - [`ext-v1` Runtime Extension Protocol Spec](ext-v1-spec.md) | [`ext-v1.schema.json`](schemas/ext-v1.schema.json)
> - [Security Policy & Threat Model](../SECURITY.md)
> - [Minimal Zero-Dependency Python `ext-v1` Example (`example/lyrics-demo`)](../examples/minimal-ext-py/) | [First-Party Go Reference Plugin (`uvu-anime`)](../plugins/uvu-anime/)

---

## 1. Core Architectural Guarantees

1. **Zero forks of `mpv`**: Everything integrates through upstream `mpv`'s `scripts/`, `shaders/`, `script-opts/`, `fonts/`, JSON IPC, and `include` anchors so users keep receiving stock `mpv` updates cleanly.
2. **Decoupled standalone operation**: Even if a user uninstalls `mpvhub`, installed scripts and extensions keep working in vanilla `mpv`. Cross-language L3 extensions can use **`mpvhub ext-serve`** for managed lifecycle supervision and fall back cleanly to headless mode when `mpvhub` is absent.
3. **Multi-plugin concurrency per window**: Any number of L0/L1/L2 packages and L3 extensions can coexist in the same `mpv` window. L3 services group by `mpvPid` and route cleanly by `(windowId, pluginId)` + `X-Mpvhub-Plugin-Id`.
4. **Zero direct disk writes + transparent security**: L3 extensions never write user `script-opts/` files directly — Studio handles `validate -> renderedText`, CAS locking, snapshots, and `0600` secret protection. Capabilities are derived automatically by static analysis (`mpvhub-regtool scan`) and verified again at install time.

---

## 2. Progressive Four-Tier Integration Model (L0 / L1 / L2 / L3)

Choose the lightest tier that fits your plugin — you can always upgrade later without breaking users:

| Tier | Best Fit | What You Author | What Users Get |
| :--- | :--- | :--- | :--- |
| **L0 (Pure Assets & Config-Free Packs)** | GLSL shaders, font packs, or zero-config scripts | Allowlisted directory layout (`shaders/`, `fonts/`, `scripts/`) + minimal `manifest.yaml` (`id`, `version`, `shaders[]` or `shaderPresets[]`) | One-click install/enable/disable/remove, deterministic 5-stage shader pipeline with `shaderPresets` + `Off` bypass, conditional height tiers that preserve user custom shaders |
| **L1 (Zero-Code Auto-Discovered Script Forms)** | Upstream Lua or MuJS scripts with `read_options` | Zero code changes — pack the script (and optional `script-opts/*.conf` template) with a minimal `manifest.yaml` (no `optionsSchema` required) | Studio automatically discovers options via non-executing static scan + template + disk values (`Preexisting` user configs preserved), e.g., `mpvhub/sub-pause` |
| **L2 (Declarative Bilingual Forms & Managed Keys)** | Scripts needing localized forms, sliders, grouped settings, write-only secrets, or OS-aware hotkeys | Add flat `optionsSchema` (9 unified `FieldSpec` types), optional `optionGroups`, `l10n`, `inputBindings` (`press`/`hold`), and `osOverrides` to `manifest.yaml` | Bilingual Studio forms identical to L3, write-only `0600` secret protection, 3-OS zero-hotkey-conflict gating, and live `script-opts` hot-push without restarting `mpv` |
| **L3 (`ext-v1` Runtime Extensions)** | Stateful daemons/services (media browsers, bookmarks, subtitle/lyric tools, danmaku, remote control) | Local HTTP/1.1 + JSON service (supervised via `mpvhub ext-serve` or native HTTP/Unix RPC), optional `extension.adminEntry` for offline `--admin-only` config | Live Studio tuning panel (`80ms` smooth sliders), delegated config rendering, optional multiplexed SSE push, and 3-primitive Phone Companion UI (`controls`, `browser`, `feed`) |

---

## 3. Cross-Platform `mpv` Integration Conventions

### 3.1 Reusing `input-ipc-server`

On startup, scripts **must** read and reuse an existing `mp.get_property("input-ipc-server")` (expanded via `expand-path`). Only assign a new path if it is empty:
- **Linux / macOS**: `<runtimeDir>/m-<mpvPid>.sock`
- **Windows**: `\\.\pipe\mpvhub-<mpvPid>`

### 3.2 Discovering `mpvhub` & Supervising L3 Extensions with `mpvhub ext-serve`

Non-Go L3 extensions should avoid re-implementing Windows Named Pipe watchdogs, Job Objects, or `0600` registration files by launching through `mpvhub ext-serve`:

1. **Locate `mpvhub`** in order: `MPVHUB_BIN` env var -> `mpvhubBin` in `~~/.mpvhub/host.json` -> `mpvhub` on `PATH` (ensuring Windows users who double-click `mpvhub.exe` without modifying `PATH` are handled seamlessly).
2. **When found**: Launch with `detach = true` so `mpv` shutdown does not `SIGKILL` the supervisor before clean unregistration:
   ```bash
   mpvhub ext-serve \
     --mpv-pid <pid> \
     --mpv-socket <sock> \
     --mpv-config-dir <dir> \
     -- <your-cmd> [args...]
   ```
   For bare `python` / `python3` / `py` commands targeting a `.py` file, `ext-serve` automatically locates a real Python 3 interpreter (skipping WindowsApps store stubs) and adds `-I -B`.
3. **When not found (standalone fallback)**: Launch `<your-cmd>` directly and abort it in `mp.register_event("shutdown", ...)` via `mp.abort_async_command`. When `MPVHUB_EXT_READY_FILE` is empty, the child runs headless or exits cleanly if it is Studio-only.

### 3.3 Walkthrough of `examples/minimal-ext-py/`

See [`examples/minimal-ext-py/ext_demo.py`](../examples/minimal-ext-py/ext_demo.py) and [`examples/minimal-ext-py/manifest.yaml`](../examples/minimal-ext-py/manifest.yaml) (`example/lyrics-demo`) for a complete zero-dependency Python 3 reference implementation covering:

1. **Startup & ready-file handshake**: Binds `127.0.0.1:0`, loads existing `script-opts/lyrics_demo.conf` if present, and atomically writes `{"rpcNetwork": "tcp", "rpcAddr": "127.0.0.1:<port>", "startedAt": <ms>}` (`0600`, with Windows `PermissionError` retry) to `MPVHUB_EXT_READY_FILE`.
2. **Fail-closed Bearer auth**: Verifies `Authorization: Bearer $MPVHUB_EXT_SECRET` via `hmac.compare_digest` on every endpoint and returns `HTTP 401` if missing, empty, or mismatched.
3. **Discovery & localization**: Serves `GET /ext/v1/health` echoing `MPVHUB_INSTANCE_ID` and `MPVHUB_STARTED_AT` with `displayName` + `displayNameL10n`, and adapts Admin/Companion UI text to `X-Mpvhub-Locale`.
4. **Admin form, live tuning & comment-preserving save**:
   - `GET /ext/v1/admin/schema` exposes flat `fields[]` + `groups[]`.
   - `POST /ext/v1/admin/tune` and `/ext/v1/companion/tune` enforce monotonic `clientSeq` (returning `stale: true` on out-of-order requests).
   - `POST /ext/v1/admin/validate` merges validated updates into `currentDiskText` while preserving comments and unknown keys.
   - `POST /ext/v1/admin/reload` reloads from `configPath` and returns `{ ok: true, revision, state }` (strictly zero secrets).
5. **Companion UI**: Declares a `browser` tab (`GET /ext/v1/companion/browse`, `POST /ext/v1/companion/select`), a `controls` tab (toggle, slider, stepper), `quickActions`, and `{ revision, state }` at `GET /ext/v1/companion/state`.

*(Optional)* To let users edit L3 extension settings in Studio even when `mpv` is not running, declare `extension.adminEntry: { kind: "binary" | "python", path: "scripts/..." }` in `manifest.yaml` and handle the `--admin-only` flag (`MPVHUB_EXT_MODE=admin-only`). See [Section 2.3 of `ext-v1-spec.md`](ext-v1-spec.md#23-optional-offline-admin-only-helper-lifecycle---admin-only).

### 3.4 Runtime Best Practices (`mpv` Scripts)

- **OSD locale propagation**: Read `mp.get_property_native("user-data/mpvhub-locale")` and observe with `mp.observe_property("user-data/mpvhub-locale", "native", fn)` — always use `"native"` rather than `"string"` so values are not wrapped in JSON quotes. L3 extensions read the `X-Mpvhub-Locale` HTTP header.
- **Named video/audio filters**: Always add and remove `vf`/`af` filters using named labels (`@<ns>_<slug>[_<role>]`) via `vf add` / `vf remove` (`af add` / `af remove`). Never overwrite the entire filter chain with `mp.set_property("vf", ...)` (flagged as a warning by `mpvhub-regtool scan`).
- **Managed hotkeys**: Declare shortcuts in `inputBindings` (`mode: "press"` or `mode: "hold"` using `script-binding <script>/<name>` with `{ complex = true }`), and never steal `Ctrl+,` (reserved for opening Studio).
- **Live `script-opts` hot-push**: Pass an `on_update` callback to `options.read_options(opts, name, on_update)` so Studio saves apply immediately without restarting `mpv` (secrets are never pushed over IPC).
- **Cross-version `mpv` compatibility (`0.37` / `0.38+`)**: Use the 2-argument form `mp.commandv("loadfile", path, "replace")` and restore `time-pos` in a `file-loaded` handler; restore prior `pause` state after reconnecting when `keep-open=yes`.

---

## 4. Local Development & Verification Loop (5 Commands)

```bash
# 1. Lint manifest, directory allowlist, L1 preview, and capability scan
mpvhub-regtool lint --draft ./my-plugin

# 2. Inspect machine-audited capabilities (native-binary, subprocess, network, fs-write, dynamic-code)
mpvhub-regtool scan ./my-plugin

# 3. Pack a deterministic .tar.gz archive and emit the artifact JSON snippet
mpvhub-regtool pack --src ./my-plugin --out dist/my-plugin-1.0.0.tar.gz --os=any --arch=any > dist/pack.json

# 4. Install locally into your real mpv config directory (runs live capability scan + dry-run checks)
mpvhub install --local --artifact-meta dist/pack.json ./my-plugin/manifest.yaml dist/my-plugin-1.0.0.tar.gz

# 5. For L3 extensions: verify live protocol compliance (auth, /health, locale, clientSeq, validate/reload, 3 primitives)
mpvhub ext-check [--json] your-ns/your-slug
```

During active L3 development without launching `mpv`, you can also test your server directly with `mpvhub ext-serve --mpv-pid 0 --mpv-socket "" -- python3 ./examples/minimal-ext-py/ext_demo.py` and run `mpvhub ext-check example/lyrics-demo` in another terminal.

---

## 5. Publishing to `mpvhub-registry` or Hosting a Custom Tap

### 5.1 Submitting to `BeingNoAbility/mpvhub-registry`

1. Place your package manifest at **`packages/<namespace>/<slug>/manifest.yaml`** (matching `id: <namespace>/<slug>`, using the upstream owner namespace and no `.` in `<slug>`).
2. Follow strict manifest rules:
   - Use strict SemVer 2.0.0 (or `0.0.YYYYMMDD[+<shortsha>]` for tagless upstream repos; `0.0.0+...` is rejected).
   - Always specify `artifacts[].format` (`tar.gz`, `tgz`, or `zip`).
   - **Never** include `namespace`, `slug`, `riskBadges`, `capabilities`, or `scanFindings` in your source `manifest.yaml`.
   - Use `shaders[]` OR `shaderPresets[]` (never both) with optional 1D height `when: { minHeight?, maxHeight? }`, and use `osOverrides.<linux|darwin|windows>` for OS-specific `systemDeps`, `mpvConfPatches`, or `inputBindings`.
3. Open a pull request against `BeingNoAbility/mpvhub-registry`. CI automatically runs JSON Schema validation, `mpvhub-regtool lint` and `scan`, the 3-OS dual-track zero-hotkey-conflict gate, automatic `capabilities` and `provenance` population, and Ed25519 index signing.

### 5.2 Hosting a Third-Party Signed Tap

Organizations or power users can host a static HTTPS Tap using `mpvhub-regtool`:

1. Generate a signing keypair with `mpvhub-regtool keygen --key-id my-tap-2026 --out-dir ./keys`.
2. Compile manifests with `registry/scripts/build-index.py --validate-schema --out raw-index.json` (plus `mpvhub-regtool scan` capabilities on each package).
3. Sign and publish `index.v1.json.gz` + `index.v1.sig.json` with `mpvhub-regtool build-index --input raw-index.json --out-dir ./dist/v1 --serial 1 --ttl-days 30 --key my-tap-2026:./keys/my-tap-2026.key.hex`, and verify offline with `mpvhub-regtool verify`.
