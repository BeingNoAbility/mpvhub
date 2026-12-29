English | [简体中文](ext-v1-spec.zh-CN.md)

# `mpvhub` `ext-v1` Runtime Extension Protocol Specification

> **Protocol Version**: `ext-v1` | **UI Schema Version**: `schemaVersion: 1` | **Authoritative JSON Schema**: [`docs/schemas/ext-v1.schema.json`](schemas/ext-v1.schema.json)
>
> `ext-v1` is a zero-dependency, domain-neutral local **HTTP/1.1 + UTF-8 JSON** protocol (with optional Server-Sent Events) that allows extensions written in any language (Go, Python, Rust, Node.js, etc.) to integrate cleanly with both `mpvhub Studio` (desktop Admin control plane) and `Companion` (LAN mobile remote).

---

## 1. Design Principles, Process Model & Single-Source Discovery

1. **Physical separation of `mpv` windows and extension processes**:
   - `role: "mpv"` represents a live `mpv` window (`mpvPid` + `mpvSocket`, no extension RPC server).
   - `role: "extension"` represents an independent L3 extension service process that automatically aggregates into the matching `WindowGroup` via its shared `mpvPid`.
   - **N extensions per window and multi-extension hosting per process**: Studio routes strictly by `(windowId, pluginId)` and injects `X-Mpvhub-Plugin-Id` on every non-health RPC request.
2. **Studio owns core playback controls**: Window playback controls (`/api/companion/instances/{winId}/playback`) and core player state are always driven directly by Studio over `mpvSocket`. Extensions own only their own domain state.
3. **Zero direct disk writes by extensions**: Extensions must never directly write user configuration files under `script-opts/`. Studio owns all disk writes through `POST /ext/v1/admin/validate` -> CAS optimistic locking -> transactional snapshot -> atomic write with `0600` non-downgrade protection.
4. **Transport-only registration file + `/ext/v1/health` single source of truth**:
   - `<runtimeDir>/instances/<instanceId>.json` (`0600` atomic write) stores **transport and identity metadata only** (never `extensions[]`) and follows a strict **write once on startup, remove once on exit** lifecycle.
   - **`GET /ext/v1/health`** is the sole authoritative source for `extensions[]`. Studio's in-memory `RuntimeIndex` validates and caches `extensions[]` per `(instanceId, startedAt)` on first registration; subsequent lightweight background probes verify HTTP `200` and identity match.
5. **Strict wire schema (`additionalProperties: false`)**: Every protocol object defined in [`docs/schemas/ext-v1.schema.json`](schemas/ext-v1.schema.json) enforces `additionalProperties: false` (except free-form key/value payload maps such as `tuneRequest`, `values`, `state`, `patch`, `draftValues`, `normalizedValues`, and `errorEnvelope`). Unknown fields must not be emitted.
6. **Decoupled standalone operation**: Extensions may bind HTTP/Unix sockets natively (typical for Go/Rust) or use the optional cross-language supervisor **`mpvhub ext-serve`**. Even if a user uninstalls `mpvhub`, the extension's core `mpv` playback features continue working standalone in upstream `mpv`.

---

## 2. Transport Security, `mpvhub ext-serve` & Offline `--admin-only` Mode

### 2.1 Transport Security Rules (Enforced by `ValidateRPCTransport`)

| Transport (`rpcNetwork`) | Supported Platforms | Mandatory Security Requirements |
| :--- | :--- | :--- |
| **`"unix"`** | Linux / macOS | Path length **`<= 100` bytes**, normalized strictly inside a `0700` `<runtimeDir>` (no `..` or symlink escape), verified as `ModeSocket` with `0600` permissions; optional `rpcSecret` (`""` or `>= 64` hex chars) |
| **`"tcp"`** | All platforms (cross-language default; mandatory on Windows) | `rpcAddr` **must be a loopback IP literal** (`127.0.0.1:<port>` or `[::1]:<port>`; `localhost` and non-loopback addresses are rejected), and `rpcSecret` **must be `>= 64` hexadecimal characters** (`>= 32` random bytes) |

- **Constant-time authentication**: Whenever `rpcSecret` is non-empty, Studio attaches `Authorization: Bearer <rpcSecret>` to every RPC and SSE request. Extensions must compare using constant-time comparison and fail closed with `HTTP 401` on mismatch or missing secret.
- **Redirects forbidden**: Studio's RPC and SSE clients never follow `3xx` redirects.
- **In-memory hot index & connection pooling**: Studio's `RuntimeIndex` uses directory mtime checks, lightweight background probing, and per-instance Keep-Alive pools for O(1) routing without scan storms, removing stale descriptor files only when the OS confirms the owning PID has exited or the JSON is corrupt.

### 2.2 First-Class Cross-Language Supervisor: `mpvhub ext-serve`

To eliminate cross-platform boilerplate (Windows Named Pipe EOF monitoring, Job Objects, Unix process-group cleanup, and `0600` atomic registration) for Python, Node.js, Rust, and other language runtimes, `mpvhub` ships an optional supervisor command:

```bash
mpvhub ext-serve \
  [--runtime-dir=<dir>] \
  [--ready-timeout=10s] \
  --mpv-pid <pid> \
  --mpv-socket <sock> \
  [--mpv-config-dir <dir>] \
  -- <cmd> [args...]
```

- **Binary discovery order (works on Windows without `PATH`)**: When Studio launches `mpv`, it injects `MPVHUB_BIN` and writes `mpvhubBin` to `~~/.mpvhub/host.json`. Extension Lua bridges locate `mpvhub` in order: **`MPVHUB_BIN` -> `~~/.mpvhub/host.json` -> `PATH("mpvhub")`**. If not found, the Lua bridge launches `<cmd>` directly (cleaning up with `mp.abort_async_command` on `shutdown`); the child detects the absence of `MPVHUB_EXT_READY_FILE` and runs its core `mpv` features headless.
- **Automatic Python isolation**: When `<cmd>` is a bare `python`, `python3`, or `py` command invoking a `.py` script, `ext-serve` resolves a real Python 3 interpreter (skipping WindowsApps store stubs) and automatically injects `-I -B` (unless already provided) plus `PYTHONDONTWRITEBYTECODE=1`.
- **Zero-port-race / zero-stdout-pollution handshake**:
  1. `ext-serve` generates a 64-hex `rpcSecret` and ready-file path (never pre-creating an empty file on Windows to avoid `ERROR_ACCESS_DENIED` during `os.replace`) and injects environment variables:
     - `MPVHUB_EXT_PROTOCOL=ext-v1`
     - `MPVHUB_EXT_SECRET`
     - `MPVHUB_EXT_READY_FILE`
     - `MPVHUB_INSTANCE_ID`
     - `MPVHUB_STARTED_AT` (Unix milliseconds)
     - `MPVHUB_RUNTIME_DIR`
     - `MPVHUB_MPV_PID`
     - `MPVHUB_MPV_SOCKET` (normalized to `\\.\pipe\...` on Windows)
     - `MPVHUB_MPV_CONFIG_DIR`
     - `PYTHONDONTWRITEBYTECODE=1`
  2. The child binds `127.0.0.1:0` (or a `0600` Unix socket under `MPVHUB_RUNTIME_DIR`) and atomically writes `readyFilePayload` (`0600`, `additionalProperties: false`) to `MPVHUB_EXT_READY_FILE`:
     ```json
     {
       "rpcNetwork": "tcp",
       "rpcAddr": "127.0.0.1:45678",
       "startedAt": 1734912000000
     }
     ```
     (`startedAt` is optional; if omitted, `ext-serve` uses the `MPVHUB_STARTED_AT` it passed, which the child must echo verbatim in `GET /ext/v1/health`.)
  3. `ext-serve` probes `GET /ext/v1/health`, verifies `instanceId`, `startedAt`, and `extensions[]`, and atomically writes the `0600` descriptor `<runtimeDir>/instances/<instanceId>.json`.
  4. `ext-serve` runs a 5-second `mpv` IPC cold-start retry loop, monitors IPC EOF and parent PID liveness, and performs ordered teardown (unregister descriptor first, close the dedicated `stdin` EOF pipe, and terminate the child tree via Linux `Pdeathsig`, Windows Job Object `KILL_ON_JOB_CLOSE`, or macOS process-group signaling). Lua bridges should launch `ext-serve` with `detach = true` so `mpv` exit does not `SIGKILL` the supervisor before clean unregistration.

### 2.3 Optional Offline Admin-Only Helper Lifecycle (`--admin-only`)

When a package manifest declares `extension.adminEntry: { kind: "binary" | "python", path: "scripts/..." }` (intentionally with **no `args` field**), Studio can configure the extension even when no `mpv` window is running:

1. **Four pre-exec security gates**: Before launching or reusing an offline helper, Studio verifies:
   - The package exists in `lockfile.json`, has `status == "enabled"`, and declares `extension.adminEntry`.
   - `adminEntry.path` matches an owned file in `lp.Files` (`Executable == true` for `binary`, auto-matching `.exe` on Windows; `.py` suffix for `python`).
   - `filepath.EvalSymlinks` proves the target is a regular file strictly inside `<mpvConfigDir>/scripts/`.
   - For all non-`local-dev` packages, the on-disk SHA-256 matches the lockfile hash.
2. **Isolated launch & handshake**:
   - Studio launches `<binary> --admin-only` or `<python3> -I -B <script.py> --admin-only` with `MPVHUB_EXT_MODE=admin-only`, `MPVHUB_MPV_PID=0`, `MPVHUB_MPV_SOCKET=""`, `MPVHUB_MPV_CONFIG_DIR`, `MPVHUB_EXT_SECRET`, `MPVHUB_EXT_READY_FILE`, `MPVHUB_INSTANCE_ID` (`offline-...`), and `MPVHUB_STARTED_AT`.
   - The helper performs the exact same ready-file and `GET /ext/v1/health` handshake. Studio cross-checks the runtime `configFile` and `configMode` against the signed lockfile (refusing mismatches and preventing `0600` downgrades).
3. **Strict isolation & lifecycle management**:
   - Offline helpers **never** write `<runtimeDir>/instances/<id>.json` and are completely invisible to Companion LAN discovery, `WindowGroup` aggregation, and `mpvhub ext-check`.
   - Studio routes `/api/admin/ext/offline/{ns}/{slug}/{schema,action,save}` to `/ext/v1/admin/{schema,action,validate,reload}` (injecting `offlineMode: true` and `capabilities` into `schema`), physically rejects `/tune` (`HTTP 400 offline_tune_unsupported`), and disables all Companion endpoints.
   - Studio manages offline helpers with a concurrency cap (default 3, LRU eviction of idle entries), idle reaping (default 150s), and immediate pause/teardown before package upgrades, disables, removals, or config-directory changes (preventing Windows file locks).

---

## 3. Registration File & Unified Proxy Headers

### 3.1 Transport-Only Instance Record (`instanceRecord`, `0600`)

Written atomically to `<runtimeDir>/instances/<instanceId>.json` (`additionalProperties: false`):

```json
{
  "instanceId": "a1b2c3d4",
  "role": "extension",
  "pid": 23456,
  "mpvPid": 12345,
  "mpvSocket": "/run/user/1000/mh/m-12345.sock",
  "mpvConfigDir": "/home/user/.config/mpv",
  "rpcNetwork": "tcp",
  "rpcAddr": "127.0.0.1:45678",
  "rpcSecret": "<64+ hex chars>",
  "startedAt": 1734912000000
}
```

- Required fields: `instanceId` (1-64 chars), `role` (`"mpv"` | `"extension"`), `pid` (`>= 1`), `mpvPid` (`>= 1`), `startedAt` (`>= 1`).
- Optional fields: `mpvSocket`, `mpvConfigDir`, `rpcNetwork`, `rpcAddr`, `rpcSecret`, `mediaTitle`, `sanitizedPath`.
- Conditional requirements: `role: "extension"` requires `rpcNetwork` and `rpcAddr`; `rpcNetwork: "tcp"` requires `rpcSecret` matching `^[0-9a-fA-F]{64,}$`; `rpcNetwork: "unix"` enforces `rpcAddr` length `<= 100` and optional `rpcSecret` matching `^(|[0-9a-fA-F]{64,})$`.

### 3.2 Unified Studio -> Extension Request Headers

For every request to `/ext/v1/admin/*`, `/ext/v1/companion/*`, and `/ext/v1/events`, Studio always sends:

- **`X-Mpvhub-Plugin-Id: <pluginId>`**: Authoritative target extension ID (required for multi-extension services).
- **`X-Mpvhub-Locale: <BCP-47>`** (e.g., `en`, `zh-CN`): Active UI locale so the extension can localize labels, descriptions, status items, empty states, and validation errors directly. Studio re-fetches schemas and manifests automatically when the user switches UI language.

---

## 4. Canonical Route Table & Unified Error Envelope

### 4.1 Unified Error Envelope (`errorEnvelope`)

Non-2xx responses and validation errors return JSON with required `error` and optional structured detail:

```json
{
  "code": "validation_failed",
  "error": "Human-readable error summary",
  "fieldErrors": { "proxyUrl": "Must start with http:// or socks5://" },
  "errors": ["Optional detailed error messages"]
}
```

### 4.2 Fixed Canonical Routes

| Method & Path | Required Capability | Plane | Purpose |
| :--- | :--- | :--- | :--- |
| `GET /ext/v1/health` | Required (all extensions) | Health & discovery | Returns `{ ok: true, protocolVersion: "ext-v1", instanceId, startedAt, extensions: [...] }` |
| `GET /ext/v1/events` | `events` (optional) | Push (SSE) | Optional SSE stream (max `16 KiB` per event), multiplexed onto Studio's `/api/events` & `/api/companion/events` |
| `GET /ext/v1/admin/schema` | `adminSchema` | Admin only | Returns flat `fields[]`, optional `groups[]`, `statusItems`, `actions`, non-secret `values`, and `secretState` |
| `POST /ext/v1/admin/tune` | `adminTune` | Admin only | Flat JSON live in-memory tuning with monotonic `clientSeq` drop (never writes disk) |
| `POST /ext/v1/admin/action` | `adminAction` | Admin only | Runs an extension admin action (e.g., test connection, reset offset, clear cache) |
| `POST /ext/v1/admin/validate` | `adminSave` | Admin only | Validates values against `currentDiskText` and returns rendered UTF-8 config text (`renderedText`) |
| `POST /ext/v1/admin/reload` | `adminSave` | Admin only | Broadcast by Studio after atomic disk commit to all active extensions sharing the canonical config path |
| `GET /ext/v1/companion/manifest` | `companionManifest` | Companion | Declares Companion tabs (3 primitives), optional `statusMetric`, and `quickActions` |
| `GET /ext/v1/companion/state` | `companionState` | Companion | Returns `{ revision, state }` (monotonic `revision` prevents stale poll overwrites) |
| `POST /ext/v1/companion/tune` | `companionTune` | Companion | Companion live tuning with monotonic `clientSeq` drop |
| `POST /ext/v1/companion/action` | `companionAction` | Companion | Companion action / quick action / stepper / inline entry action |
| `GET\|POST /ext/v1/companion/<name>` | Exact allowlist match | Companion | Custom data endpoints for `browser` / `feed`, matching `^(GET\|POST) /ext/v1/companion/[a-z0-9][a-z0-9_-]{0,63}$` |

> The Companion proxy physically blocks `/admin/` and `/config/` paths and strips local paths, secrets, `configFile`, `configMode`, and all `admin*` capabilities from LAN discovery responses.

---

## 5. `GET /ext/v1/health` & `GET /ext/v1/events` (Multiplexed SSE)

### 5.1 `GET /ext/v1/health` (`healthResponse` & `extensionDecl`)

```json
{
  "ok": true,
  "protocolVersion": "ext-v1",
  "instanceId": "a1b2c3d4",
  "startedAt": 1734912000000,
  "extensions": [
    {
      "protocolVersion": "ext-v1",
      "pluginId": "acme/my-plugin",
      "displayName": "My Plugin",
      "displayNameL10n": {
        "en": "My Plugin",
        "zh-CN": "My Plugin (Localized)"
      },
      "configFile": "script-opts/my_plugin.json",
      "configMode": "0600",
      "capabilities": {
        "adminSchema": true,
        "adminTune": true,
        "adminSave": true,
        "adminAction": true,
        "companionManifest": true,
        "companionState": true,
        "companionTune": true,
        "companionAction": true,
        "events": true
      },
      "allowedCompanionRoutes": [
        "GET /ext/v1/companion/browse",
        "POST /ext/v1/companion/select"
      ]
    }
  ]
}
```

- `extensions` must contain at least 1 `extensionDecl` (`additionalProperties: false`).
- `pluginId` must match `^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$` and must match the package manifest `id`.
- `displayNameL10n` (optional) maps BCP-47 locale keys (`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$`) to non-empty localized display names so Studio and Companion can render localized extension names immediately at discovery time.
- `configFile` (optional) must match `^script-opts/[A-Za-z0-9._/-]+$` and must not contain `..`.
- `configMode` (optional) must be `"0600"` or `"0644"`.

### 5.2 Optional Server-Sent Events Stream: `GET /ext/v1/events`

- Enabled when `capabilities.events: true`. Responses must use `Content-Type: text/event-stream`, cap each event payload at **`16 KiB`**, and should emit periodic comment keepalives (e.g., `: ping` every ~25s).
- Exactly 3 event names are defined (all payloads enforce `additionalProperties: false`):
  - `event: state.changed` -> `{"pluginId": "acme/my-plugin", "revision": 12, "patch": {"opacity": 0.75}}` (`patch` optional; `revision >= 0`)
  - `event: view.invalidated` -> `{"pluginId": "acme/my-plugin", "viewIds": ["feed_main"]}` (`viewIds` non-empty array of non-empty strings)
  - `event: schema.invalidated` -> `{"pluginId": "acme/my-plugin"}`
- **Host multiplexing onto `GET /api/events` and `GET /api/companion/events`**:
  - Browsers never connect directly to extension sockets. Studio maintains at most **one** upstream `GET /ext/v1/events` stream per live extension only while at least one Admin or Companion frontend SSE subscriber is connected.
  - Studio stamps the authoritative `windowId` and `pluginId` onto every forwarded frame and publishes:
    - `state.changed` -> `ext.state` on **`GET /api/events`** (Admin) and, for Companion-capable extensions only, on **`GET /api/companion/events`** (Companion).
    - `view.invalidated` -> `ext.invalidate` on **`GET /api/events`** and (for Companion-capable extensions) **`GET /api/companion/events`**.
    - `schema.invalidated` -> `ext.schema` strictly on **`GET /api/events`** (never broadcast to Companion LAN clients).
  - Extensions without `capabilities.events` work cleanly with polling plus `refreshView: true` on Companion mutations.

---

## 6. Admin Plane Endpoints (Unified Flat `FieldSpec`)

### 6.1 `GET /ext/v1/admin/schema` (`adminSchemaResponse`)

Uses the exact same flat `fields[]` + optional `groups[]` structure as L2 `optionsSchema` so Studio's `StorePanel` and `ExtPanel` share one `FormRenderer`:

```json
{
  "protocolVersion": "ext-v1",
  "schemaVersion": 1,
  "pluginId": "acme/my-plugin",
  "displayName": "My Plugin",
  "configFile": "script-opts/my_plugin.json",
  "configMode": "0600",
  "statusItems": [{ "label": "Status", "value": "Connected" }],
  "actions": [
    {
      "id": "test_conn",
      "label": "Test Connection",
      "description": "Verify remote credentials",
      "variant": "default",
      "passDraftValues": true
    }
  ],
  "values": { "enabled": true, "opacity": 0.85, "apiKey": "" },
  "secretState": {
    "apiKey": { "configured": true, "source": "file", "maskedHint": "****1234" }
  },
  "groups": [
    { "id": "general", "label": "General" },
    { "id": "auth", "label": "Credentials", "collapsible": true }
  ],
  "fields": [
    { "key": "enabled", "group": "general", "label": "Enabled", "type": "bool", "default": true, "live": true },
    { "key": "opacity", "group": "general", "label": "Opacity", "type": "range", "min": 0.1, "max": 1.0, "step": 0.05, "live": true },
    { "key": "apiKey", "group": "auth", "label": "API Key", "type": "secret", "description": "Saved with 0600; leave blank to keep existing" }
  ]
}
```

- **9 unified `fieldSpec.type` values**: `bool`, `number`, `range`, `string`, `secret`, `color`, `select`, `tags`, `keybinding`.
- `fieldSpec` optional properties: `group` (must reference a declared `groups[].id`), `description`, `placeholder`, `default`, `min`, `max`, `step`, `unit`, `live`, `readonly`, `options` (array of strings or `{ "value": string|number, "label": string }`).
- `secretState[key]` (`secretFieldState`): `{ "configured": bool, "source"?: "file" | "env", "maskedHint"?: string }`. Plaintext secrets must **never** appear in `values`.
- Studio's Admin proxy injects `fileRevision` and `resolvedConfigPath` (and `offlineMode: true` + `capabilities` in offline mode) before returning the response to the browser.

### 6.2 `POST /ext/v1/admin/tune` & `POST /ext/v1/companion/tune`

- Request (`tuneRequest`): flat JSON patch with optional monotonic integer `clientSeq >= 1`, e.g. `{"opacity": 0.65, "clientSeq": 14}`.
- **Strict monotonic drop rule**: The extension tracks `lastAppliedSeq`. If `clientSeq > 0 && clientSeq <= lastAppliedSeq`, the extension **must not mutate state** and must return `HTTP 200` with `tuneResponse` (`additionalProperties: false`):
  ```json
  { "ok": true, "stale": true, "clientSeq": 14, "revision": 8, "state": { "opacity": 0.65 } }
  ```
- Otherwise apply the patch in memory (never touching disk), advance `lastAppliedSeq` and `revision`, and return `stale: false`.

### 6.3 `POST /ext/v1/admin/action`

- Request (`adminActionRequest`): `{ "actionId": "<id>", "draftValues"?: { ... } }`.
- Response (`adminActionResponse`): `{ "ok": true, "message": "...", "fieldErrors"?: { ... }, "refreshSchema"?: true }`.

### 6.4 `POST /ext/v1/admin/validate` & `POST /ext/v1/admin/reload`

- **`POST /ext/v1/admin/validate`** (zero-disk-write delegated rendering + write-only tri-state secrets):
  - Request (`adminValidateRequest`): `{ "values": { ... }, "currentDiskText": "<raw UTF-8 file text>", "clearSecrets"?: ["apiKey"] }`.
  - Studio reads `currentDiskText` and its CAS revision before invoking `/validate` (avoiding holding Studio's write lock during RPC).
  - The extension validates `values`, merges changes onto `currentDiskText` while preserving all unexposed keys and comments, applies tri-state secret rules (`clearSecrets` clears; non-empty overwrites; empty string keeps the existing disk secret; environment-injected secrets are never written to disk), and returns `adminValidateResponse`:
    ```json
    { "valid": true, "renderedText": "...", "hasSecrets": true, "normalizedValues": { ... } }
    ```
    (On failure, return `{ "valid": false, "code": "validation_failed", "error": "...", "fieldErrors": { ... }, "errors": [...] }` with HTTP 400 or 200.)
  - **`0600` non-downgrade safeguard**: Studio commits `renderedText` atomically with `0600` permissions (on POSIX) and automatic CAS `409` redaction if **any** signal triggers (`configMode == "0600"`, `hasSecrets`, non-empty `clearSecrets`, schema contains a `secret` field, existing file is `0600`, or `values` contains a sensitive key name).
- **`POST /ext/v1/admin/reload`** (canonical-path broadcast & zero-secrets mandate):
  - Request (`adminReloadRequest`): `{ "configPath": "<resolved path>" }`.
  - After atomic commit, Studio broadcasts `POST /ext/v1/admin/reload` to **all** live extensions whose resolved `configFile` matches the committed file's canonical `EvalSymlinks` path (regardless of `pluginId`), and also reloads the active offline helper when saved in offline mode.
  - Response (`adminReloadResponse`, `additionalProperties: false`): requires `{ "ok": true }` and allows optional `"message"` (string), `"revision"` (integer `>= 0`), and `"state"` (JSON object):
    ```json
    { "ok": true, "message": "Reloaded", "revision": 9, "state": { "enabled": true } }
    ```
  - **Mandatory zero-secrets rule**: The optional `"state"` object **must never contain any plaintext secret, API key, token, or credential** (zero-secrets mandate). Studio's proxy also never forwards `/ext/v1/admin/reload` response bodies to browsers.

---

## 7. Companion Protocol & Three Orthogonal Neutral Primitives

### 7.1 Shared Contracts & Race-Free State

1. **Uniform state key `key`**: `statusMetric`, `quickActions`, and all `controls.*` widgets reference `state[key]` via `key` (never legacy `stateKey`).
2. **Race-free state envelope**: `GET /ext/v1/companion/state` (`companionStateResponse`) must return `{ "revision": <int >= 0>, "state": { ... } }`. `revision` shares the same monotonic sequence as `state.changed` SSE events so the UI discards stale poll responses.
3. **Companion mutations**:
   - `POST /ext/v1/companion/action` (`companionActionRequest`): `{ "actionId": "<id>", "value"?: <any>, "itemId"?: "<id>", "target"?: "<id>" }`.
   - `POST <selectEndpoint>` (`companionSelectRequest`): `{ "id": "<id>", "target"?: "...", "parentId"?: "...", "parentTitle"?: "...", "title"?: "...", "badge"?: "..." }`.
   - Both return `companionMutationResponse`: `{ "ok": true, "message"?: "...", "refreshView"?: true, "revision"?: <int >= 0>, "state"?: { ... } }`.
4. **Shared `emptyState`** (used by `browser` and `feed`):
   ```json
   {
     "kind": "empty",
     "title": "Optional title",
     "message": "Nothing matched yet.",
     "action": { "label": "Browse", "switchToTabId": "browse", "targetId": "remote" }
   }
   ```
   - `kind`: `"empty" | "unlinked" | "ambiguous"`.
   - `action` uses `oneOf`: either `switchToTabId` (with optional `targetId`) or `actionId` — **arbitrary URLs are forbidden**.
5. **Typed lowercase `richText`** (zero `dangerouslySetInnerHTML`):
   - `{ "nodes": RichTextNode[] }` where each node's `kind` is one of:
     - `"text"`: `{ "kind": "text", "text": "..." }`
     - `"link"`: `{ "kind": "link", "url": "https://...", "text"?: "...", "children"?: [...] }` (`url` must match `^https?://`; rendered with `rel="noopener noreferrer"`)
     - `"image"`: `{ "kind": "image", "url": "https://...", "alt"?: "..." }` (`url` must match `^https?://`; rendered with `referrerPolicy="no-referrer"`)
     - `"styled"`: `{ "kind": "styled", "style": "bold"|"italic"|"underline"|"strike"|"code"|"quote"|"masked"|"muted"|"color"|"size", "value"?: "...", "children": [...] }` (safe hex/named colors only; `size` clamped to `10..32`)
6. **Unknown primitive fallback**: If an extension returns a `primitive` outside the 3 frozen primitives, Companion renders a graceful "Upgrade Studio" placeholder card instead of crashing.

### 7.2 Companion Manifest & The Three Frozen Primitives

`GET /ext/v1/companion/manifest` (`companionManifestResponse`) returns:
- Required: `protocolVersion: "ext-v1"`, `schemaVersion: 1`, `pluginId`, `displayName`, `tabs[]`.
- Optional: `statusMetric` (`{ key, label, unit? }`), `quickActions[]` (`{ actionId, key?, value?, onLabel, offLabel? }`).

Each tab in `tabs[]` (`companionTab`) declares `id`, `label`, and one of 3 orthogonal primitives (no arbitrary WebView):

#### Primitive 1: `controls` (Live Status & Tuning Panel)
Optional widget arrays (all bound by `key`):
- `metrics[]`: `{ key, label, unit? }`
- `toggles[]`: `{ key, label?, onLabel, offLabel }`
- `sliders[]`: `{ key, label, min, max, step (> 0), format?: "percent"|"number", unit? }`
- `selects[]`: `{ key, label, options: optionChoice[] }`
- `steppers[]`: `{ key, label, actionId, step (> 0), unit? }`
- `actions[]`: `{ actionId, label, value?, variant?: "default"|"primary"|"danger" }`

#### Primitive 2: `browser` (Searchable, Paginated, Drill-Down Tree & List)
- Tab fields: `browseEndpoint`, `selectEndpoint`, optional `targets[]` (`{ id, label, searchable?, initialLoad?, placeholder?, switchToTabId? }`), or top-level `title`, `searchable`, `initialLoad`, `placeholder`, `switchToTabId`.
- Fetch: `GET <browseEndpoint>?target=<t>&q=<kw>&parentId=<id>&cursor=<c>` returns `browseResponse`:
  `{ status: "loading"|"ready"|"empty"|"error", header?, nextCursor?, emptyState?, error?, items: BrowseNode[] }`.
- `BrowseNode`: `{ id, title, subtitle?, badge?, expandable?, active?, actions?: EntryAction[] }` (`actions` max 2 items; each `EntryAction` has `{ actionId, label, variant?, confirmText? }`).
- Selecting a leaf posts `companionSelectRequest` to `selectEndpoint`; clicking an inline row action posts `companionActionRequest` (with `itemId`) to `/ext/v1/companion/action`.

#### Primitive 3: `feed` (Rich-Text Stream + Optional Master-Detail Reader)
Handles comments, long-form articles/show notes, timestamped notes, lyric annotations, and activity streams:
- Tab fields: `endpoint`, optional `detailEndpoint` (enables master-detail reader drawer), optional `sortOptions[]` (`{ value, label }`), optional `maskedToggle?: boolean` (toggles global visibility of `styled(style="masked")` spans).
- List fetch (`GET <endpoint>?sort=...&cursor=...&refresh=1`) returns `feedResponse`:
  `{ status: "loading"|"ready"|"empty"|"error", header?, sortMode?, total?, nextCursor?, emptyState?, error?, items: FeedEntry[] }`.
- `FeedEntry`:
  ```json
  {
    "id": "entry-1",
    "title": "Optional title",
    "subtitle": "Optional author / source",
    "timestamp": 1734912000,
    "badge": "00:45",
    "metrics": ["42 likes", "12 replies"],
    "summary": "Plain-text preview snippet",
    "body": { "nodes": [{ "kind": "text", "text": "..." }] },
    "hasDetail": true,
    "children": [
      { "id": "child-1", "subtitle": "Reply author", "timestamp": 1734912010, "body": { "nodes": [] } }
    ],
    "actions": [{ "actionId": "jump", "label": "Jump", "variant": "default" }]
  }
  ```
  - `children` uses non-recursive `FeedChildEntry[]` (strictly depth `<= 1`); `actions` max 2 items on both parent and child entries.
- Detail fetch (`GET <detailEndpoint>?id=<id>`) returns `feedDetailResponse`:
  `{ status: "ready"|"error", entry?: FeedEntry, error?: string }`.

---

## 8. Contract Verification (`mpvhub ext-check`)

Run `mpvhub ext-check` against any live extension (strictly read-only; never deletes runtime descriptors):

```bash
mpvhub ext-check [--runtime-dir=<dir>] [--json] [windowId|pluginId|serviceId]
```

`ext-check` automatically verifies:
1. `<runtimeDir>/instances/<id>.json` is transport-only (no legacy `extensions[]`) with `0600` permissions (on POSIX).
2. `ValidateRPCTransport` security invariants pass.
3. Unauthenticated `GET /ext/v1/health` returns `HTTP 401` when `rpcSecret` is configured.
4. `GET /ext/v1/health` returns valid `protocolVersion: "ext-v1"`, matching `instanceId`/`startedAt`, `extensions[]`, and valid BCP-47 `displayNameL10n` entries.
5. `GET /ext/v1/admin/schema` returns flat `fields[]` (rejecting legacy nested `groups[].fields[]`), valid unified field types, non-dangling `group` references, and accepts `X-Mpvhub-Locale: zh-CN`.
6. `POST /ext/v1/admin/tune` returns `HTTP 200` with `stale: true` when given a duplicate/out-of-order `clientSeq`.
7. `POST /ext/v1/admin/validate` preserves an injected unknown sentinel key from `currentDiskText` in `renderedText`.
8. `POST /ext/v1/admin/reload` returns `HTTP 200` conforming strictly to `adminReloadResponse` (`ok` boolean, optional `message`/`revision`/`state`, zero unexpected fields).
9. `GET /ext/v1/companion/manifest` uses only the 3 neutral primitives (`controls`, `browser`, `feed`) and contains no legacy keys (`stateKey`, `spoilerToggle`, `hasSpoiler`, `thread-list`, `article-list`).
10. `GET /ext/v1/companion/state` returns `{ revision, state }`.
11. `GET /ext/v1/events` returns `HTTP 200` with `Content-Type: text/event-stream` when `capabilities.events` is true.
