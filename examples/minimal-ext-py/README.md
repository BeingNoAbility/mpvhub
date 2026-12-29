# Minimal `ext-v1` Extension Example (Zero-Dependency Python + `mpvhub ext-serve`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [Official Plugins](../../plugins/README.md) · [Plugin Authoring Guide](../../docs/plugin-dev-guide.md)

[`ext_demo.py`](ext_demo.py) is a complete, zero-dependency Python 3 reference implementation of the `mpvhub` `ext-v1` runtime extension protocol, hosted via `mpvhub ext-serve` and kept 100% aligned with [`manifest.yaml`](manifest.yaml) (`example/lyrics-demo`, `v0.1.0`, `category: extension`, `license: MIT`).

---

## What This Example Demonstrates

- **Zero OS-specific lifecycle boilerplate**: `mpvhub ext-serve` handles `0600` transport registration (`MPVHUB_EXT_READY_FILE`), bearer secret provisioning (`MPVHUB_EXT_SECRET`), Windows Job Object / Unix process-group child teardown, and `mpv` PID / IPC EOF watching automatically. `ext_demo.py` also demonstrates bounded retry for `os.replace` sharing contention on Windows (`WinError 5` / `WinError 32`).
- **Single-source discovery, authentication & localization**:
  - `GET /ext/v1/health` reports `protocolVersion: "ext-v1"`, `instanceId`, `startedAt`, `pluginId: "example/lyrics-demo"`, `displayName`, and `displayNameL10n` (`en` and `zh-CN`), plus declared capabilities and `allowedCompanionRoutes`.
  - Every route enforces constant-time `Authorization: Bearer <MPVHUB_EXT_SECRET>` verification via `hmac.compare_digest`.
  - Labels and messages adapt dynamically to the `X-Mpvhub-Locale` header.
- **Admin Studio plane**:
  - `GET /ext/v1/admin/schema` exposes flat `fields[]` (`enabled`, `fontSize`, `offsetSec`) grouped under `groups[]` (`main`), along with live `statusItems` and the `reset_offset` action.
  - `POST /ext/v1/admin/tune` enforces strict monotonic `clientSeq` ordering and drops out-of-order slider updates cleanly (`stale: true`).
  - `POST /ext/v1/admin/validate` validates ranges and returns comment- and unknown-key-preserving `script-opts/lyrics_demo.conf` output in `renderedText`.
  - `POST /ext/v1/admin/reload` reads `configPath` from disk after Studio writes the config file and updates in-memory state and revision atomically.
  - `POST /ext/v1/admin/action` handles custom Admin button actions (`reset_offset`) with `refreshSchema: true`.
- **Phone Companion plane**:
  - `GET /ext/v1/companion/manifest` declares a header `quickActions` toggle plus two neutral tabs: `browser` (searchable lyrics lines via `/ext/v1/companion/browse` and `/ext/v1/companion/select`) and `controls` (toggle, slider, and stepper bound consistently via `key`).
  - `GET /ext/v1/companion/state` returns the race-safe `{ revision, state }` envelope, updated across `tune`, `action`, `select`, and `reload`.

---

## Package & Endpoint Overview

| Component | Details |
| --- | --- |
| **Manifest** | [`manifest.yaml`](manifest.yaml) — `id: example/lyrics-demo`, `provides: [slot:lyrics]`, `scriptOptsName: lyrics_demo`, `configFile: script-opts/lyrics_demo.conf` (`0644`), `systemDeps: [python3]` (`python` via `osOverrides.windows`) |
| **Health & Discovery** | `GET /ext/v1/health` |
| **Admin Plane** | `GET /ext/v1/admin/schema`, `POST /ext/v1/admin/tune`, `POST /ext/v1/admin/validate`, `POST /ext/v1/admin/reload`, `POST /ext/v1/admin/action` |
| **Companion Plane** | `GET /ext/v1/companion/manifest`, `GET /ext/v1/companion/state`, `GET /ext/v1/companion/browse`, `POST /ext/v1/companion/select`, `POST /ext/v1/companion/tune`, `POST /ext/v1/companion/action` |

---

## Local Verification

Run the following commands from the root of the `mpvhub` repository after building (or downloading) `mpvhub` and `mpvhub-regtool`.

### Linux / macOS (Bash)

```bash
# 1. Validate manifest.yaml with the strict Go manifest linter
mpvhub-regtool lint --draft examples/minimal-ext-py/manifest.yaml

# 2. Launch the extension under mpvhub ext-serve (pass a real mpv PID and --mpv-socket when attaching to mpv)
mpvhub ext-serve --mpv-pid $$ -- python3 examples/minimal-ext-py/ext_demo.py &
SERVE_PID=$!
sleep 1

# 3. Verify the full ext-v1 runtime contract against the running extension
mpvhub ext-check example/lyrics-demo

# 4. Stop the demo supervisor
kill "$SERVE_PID"
```

### Windows (PowerShell)

Use `mpvhub.com` (the console CLI entry) when running interactively from PowerShell or Command Prompt:

```powershell
# 1. Validate manifest.yaml
mpvhub-regtool.exe lint --draft examples/minimal-ext-py/manifest.yaml

# 2. Start ext-serve in the background watching the current shell PID
$proc = Start-Process -FilePath "mpvhub.com" -ArgumentList "ext-serve", "--mpv-pid", "$PID", "--", "python", "examples/minimal-ext-py/ext_demo.py" -PassThru -NoNewWindow
Start-Sleep -Seconds 1

# 3. Verify the full ext-v1 runtime contract
mpvhub.com ext-check example/lyrics-demo

# 4. Stop the demo supervisor
Stop-Process -Id $proc.Id
```

---

## Related Specifications

- [`ext-v1` Protocol Specification](../../docs/ext-v1-spec.md)
- [`ext-v1` JSON Schema (Draft 2020-12)](../../docs/schemas/ext-v1.schema.json)
- [Plugin Authoring Guide](../../docs/plugin-dev-guide.md)
- [`mpv-pkg` Package & Manifest Specification](../../docs/mpv-pkg-spec.md)
