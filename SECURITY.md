English | [简体中文](SECURITY.zh-CN.md)

# Security Policy

## Supported Versions

| Version | Status |
| :--- | :--- |
| `v1.3.x` | Supported (active security fixes) |
| `< v1.3.0` | Unsupported (please upgrade to the latest release) |

---

## Reporting a Vulnerability

Please **do not** open a public GitHub Issue for security vulnerabilities.

- Report vulnerabilities privately through **GitHub Private Vulnerability Reporting** (**Security -> Advisories -> Report a vulnerability**):
  https://github.com/BeingNoAbility/mpvhub/security/advisories/new
- Include your `mpvhub` version (`mpvhub version`), OS and CPU architecture, clear reproduction steps, and expected vs. actual security impact.
- We aim to acknowledge reports within **72 hours** and coordinate responsible disclosure once a fix is released.

---

## Privacy & Safety at a Glance

- **Zero telemetry in `mpvhub` core**: `mpvhub` collects no analytics, usage metrics, or crash telemetry, and performs no outbound network requests unless you explicitly browse the plugin store, install or upgrade packages, or check for updates.
- **Loopback-only Admin Studio**: The desktop Studio control plane listens exclusively on `127.0.0.1` (ephemeral port) and is never exposed to the internet or other hosts on your LAN.
- **Opt-in Phone Companion (trusted home/private Wi-Fi only)**: The LAN Companion remote is disabled by default, requires scanning a short-lived QR code or entering a 6-digit PIN, and has zero permission to edit `mpv.conf`, save plugin configs, or install packages. Because it runs over plaintext HTTP on your local network, enable it **only on trusted home or private Wi-Fi** — never on public or untrusted networks.
- **Signed & verified supply chain**: Every official plugin catalog index is verified with **Ed25519** signatures and anti-rollback/anti-freeze checks, and every downloaded package archive is verified by **SHA-256** and re-scanned statically before files are committed.
- **No OS sandbox for `mpv` plugins**: Just like installing scripts into stock `mpv` manually, Lua/MuJS scripts, subprocesses, and native binary extensions run directly under your OS user account with **no OS sandbox**. Signature checks guarantee package integrity and provenance, not sandboxing — always review capability badges and provenance before installing.
- **Redacted diagnostic report sharing (`Doctor`)**: Config Doctor is strictly read-only, and both `mpvhub doctor --redact` and Studio's redacted report export automatically scrub your home directory path and OS username before you share diagnostic output publicly.
- **Optional `uvu-anime` online danmaku relay (`cfdanban`)**:
  - Bangumi episode comments and reviews connect directly to official Bangumi APIs by default, and local `.xml` danmaku works 100% offline.
  - For optional online Dandanplay danmaku, official release builds may connect to an open-source, read-only `cfdanban` Cloudflare Workers relay strictly to keep the Dandanplay `AppSecret` out of client binaries (zero obfuscation, honest `mpvhub-uvu-anime/<ver>` User-Agent).
  - Only the 16 MiB file-prefix MD5 hash, filename, and file size needed to match an episode are sent — **zero accounts, zero tracking, and zero server-side storage**.
  - The shared relay runs on Cloudflare Workers' free tier (no SLA). You can disable it in one click, supply your own Dandanplay credentials, self-host `cfdanban`, or use offline `.xml` files at any time.

---

## Technical Threat Model & Security Architecture (`v1.3.0`)

`mpvhub` is engineered as a local companion Studio and cryptographically verified package manager for unmodified upstream `mpv`. Its security model rests on seven concrete defense boundaries:

### 1. Dual-Plane Web Isolation (Admin vs. Companion)

- **Loopback Admin Plane (`pkg/websec/admin.go`)**:
  - Listens strictly on `127.0.0.1:<ephemeral-port>` (never wildcard addresses).
  - Enforces exact `Host == 127.0.0.1:<port>` validation (rejecting `localhost` and DNS rebinding), zero CORS, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `Cache-Control: no-store` on `/api/*`, and strict CSP (`default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data:; object-src 'none'; frame-ancestors 'none'`).
  - Browser sessions bootstrap via a single-use 256-bit ephemeral token (`30s` TTL) passed only in the URL fragment (`/#token=...`, never sent over the wire or logged in `Referer`) and redeemed via `POST /api/auth/exchange` into a `12h` `HttpOnly; SameSite=Strict` cookie (`mpvhub_admin`) paired with a session-bound `X-CSRF-Token`.
  - All Admin write routes enforce `mpvhub_admin` cookie authentication (strictly rejecting `mpvhub_companion`), `Content-Type: application/json`, constant-time `X-CSRF-Token` verification, and `Origin` / `Sec-Fetch-Site: same-origin` validation.
- **Companion LAN Plane (`pkg/websec/companion.go`, `internal/studio/companion_proxy.go`)**:
  - Runs on a physically separate TCP listener and separate `http.ServeMux` only when explicitly started by the user.
  - Exposes **zero** disk-write, config-save, plugin-install, store-mutation, or arbitrary `mpv` command routes. Extension proxying hard-denies `/admin/` and `/config/` paths, enforces exact `METHOD /ext/v1/companion/<name>` allowlist matching, and strips local IPC paths, secrets, `configFile`/`configMode`, and all `admin*` capabilities from `/api/companion/instances`.
  - Enforces IP-literal `Host` validation, `Origin` / `Sec-Fetch-Site: same-origin` checks, `application/json` + `X-CSRF-Token` on writes, and an isolated `24h` `HttpOnly; SameSite=Strict` cookie (`mpvhub_companion`) that is never accepted by the Admin plane.
  - Pairing uses a single-use `60s` 128-bit QR token or 6-digit PIN with a **5-attempt global lockout** that immediately invalidates the active pairing code (`HTTP 429`).
  - Triggering **Revoke All** (`POST /api/admin/companion/revoke-all`) increments the Companion session epoch, purges all paired sessions and active pairing codes, and immediately invokes `companionSSE.DisconnectAll()` to terminate every live Companion SSE stream.
  - Because LAN Companion runs over plaintext HTTP without TLS, use it **only on trusted home or private Wi-Fi networks**.

### 2. Ed25519 Signed Registry Index, Anti-Rollback & Anti-Freeze

- **Detached Ed25519 signatures (`pkg/registry/verify.go`)**:
  - Every official catalog (`index.v1.json.gz` + `index.v1.sig.json`) is verified against embedded (or Tap-pinned) Ed25519 public keys with multi-key rotation and key revocation support.
  - Signatures cover a domain-separated canonical payload (`mpvhub-index-v1\n`) binding `formatVersion`, canonical uncompressed `indexSha256`, `indexSize`, `serial`, `generatedAt`, and `expiresAt`.
- **Anti-rollback monotonic `serial`**:
  - Clients persist `maxSerialBySource` in both `<mpvConfigDir>/.mpvhub/registry-state.json` and the machine-level user config directory (`registry-state.json`), failing closed if state JSON is corrupted. Any mirror serving an older `serial` is rejected immediately (`ErrIndexRollback`), even across config-directory switches.
- **Anti-freeze & future-clock protection**:
  - Envelopes are hard-capped at a **90-day maximum TTL** (`expiresAt - generatedAt <= 90d`).
  - Envelopes with `generatedAt` more than **`+24h`** ahead of the local clock (`MaxIndexClockSkewSeconds`) are hard-rejected.
  - Expired indices (`now > expiresAt`) trigger an anti-freeze alert and block automatic installs and upgrades until a fresh signed index is fetched.
- **Network & archive hardening (`pkg/registry/verify.go`, `pkg/registry/archive.go`)**:
  - Production registry, mirror, and artifact downloads require `https://` on public IPs, rejecting private, loopback, link-local, CGNAT, multicast, and non-canonical IPv4 literals (`127.1`, octal/hex/decimal forms) across direct dials, DNS resolution, HTTP/SOCKS5 proxies, and redirects (max 5 redirects, zero HTTPS downgrades).
  - Index decompression is capped at `16 MiB` (`ErrIndexGzipBomb`). Downloaded archives are streamed to disk, verified by **SHA-256** prior to unpacking, capped at `128 MiB` uncompressed and `2048` entries, checked against symlinks, hardlinks, path traversal (`..`), Windows reserved device names, and case-folding collisions, and restricted strictly to the allowlisted layout (`scripts/`, `script-opts/`, `script-modules/`, `shaders/`, `fonts/`, and top-level `LICENSE*` / `THIRD-PARTY-LICENSES*` / `README*`).

### 3. `CapabilitiesSubset` Static Scanner & Plugin Execution Boundary

- **Objective static capability auditing (`pkg/registry/scanner.go`, `pkg/registry/installer.go`)**:
  - Author source manifests are forbidden from self-declaring `capabilities` or `riskBadges`. Instead, `mpvhub-regtool scan` (at registry build time) and `installer.go` (at install time) run the identical string- and comment-aware static analyzer covering ELF/Mach-O/PE binary headers, native libraries, shebang scripts, and `.lua` / `.js` / `.mjs` / `.py` / shell scripts to derive five orthogonal capabilities: `native-binary`, `subprocess`, `network`, `fs-write`, and `dynamic-code`.
  - Before committing any registry package, `installer.go` enforces **`CapabilitiesSubset(scanned, declared)`**: if the unpacked archive exhibits any capability absent from the signed index's `capabilities[]`, installation is aborted and rolled back. Local `--local` developer installs display live scan results explicitly flagged as unverified by an index.
- **Honest execution boundary**:
  - Upstream `mpv` executes installed scripts, subprocesses, and native binary extensions directly under your OS user account with **no OS sandbox**. Capability badges and Ed25519 signatures establish tamper-evident provenance and informed consent, not OS isolation.

### 4. Write-Only `0600` Secret Handling

- **Tri-state write-only secrets (`pkg/registry/forms.go`, `pkg/mpvconf/atomic.go`, `internal/studio/ext_proxy.go`)**:
  - Fields with `type: "secret"` (and sensitive key names such as `secret`, `token`, `password`, `api_key`, `cookie`, `private_key`) are never echoed back to the browser in plaintext; Studio returns only `{ configured, source, maskedHint }`.
  - Blank form submissions preserve existing secrets on disk; explicit `clearSecrets` clears them; non-empty input replaces them. Secrets are never pushed over `mpv` IPC (`script-opts`).
  - Environment-injected and build-time secrets remain strictly in memory and are never persisted to disk.
- **`0600` non-downgrade safeguard & redacted CAS conflicts**:
  - Whenever `configMode == "0600"`, `hasSecrets` is true, `clearSecrets` is non-empty, the schema declares any `secret` field, the existing file already has `0600` permissions, or a sensitive key name is present, Studio writes the config atomically with `0600` permissions (on POSIX) and automatically redacts file contents (`secretsRedacted: true`) in any `HTTP 409` CAS conflict response.

### 5. Local IPC, Win32 Named Pipe & Extension Hardening

- **Win32 Named Pipe impersonation defense (`pkg/mpvipc/dial_windows.go`)**:
  - On Windows, `mpvhub` opens `mpv` Named Pipes with `FILE_FLAG_OVERLAPPED | SECURITY_SQOS_PRESENT | SECURITY_IDENTIFICATION`, capping impersonation level to identification so a pipe server cannot impersonate the client's security token, while coordinating overlapped async I/O teardown with `CancelIoEx` and reference waits to prevent Win32 handle-recycling use-after-free.
- **Local `ext-v1` RPC transport security (`pkg/runtimehub/`)**:
  - Extension services must bind either to a loopback IP literal (`127.0.0.1:<port>` or `[::1]:<port>`, rejecting `localhost` and non-loopback addresses) with a mandatory `>= 64`-hex constant-time Bearer token, or (on Linux/macOS) an owner-only `0600` Unix domain socket (`<= 100` bytes) strictly inside a `0700` `<runtimeDir>`.
  - Runtime instance descriptors (`<runtimeDir>/instances/<id>.json`) are written atomically with `0600` mode, and Studio's RPC clients refuse all `3xx` redirects.
- **Offline `--admin-only` helper 4-gate pre-exec verification (`internal/studio/offline_ext.go`)**:
  - Before launching an optional offline extension settings helper (`extension.adminEntry`, which carries no `args` field), Studio verifies four gates: (1) the package is installed and `enabled` in `lockfile.json`; (2) the target matches an owned file in `lp.Files` (`Executable == true` for `binary`, `.py` for `python`); (3) `EvalSymlinks` resolves to a regular file strictly inside `<mpvConfigDir>/scripts/`; and (4) the on-disk SHA-256 matches `lockfile.json` (for all non-`local-dev` packages). Python helpers are always launched with `-I -B`, offline helpers never write `instances/*.json`, `/tune` and all Companion routes are disabled, and runtime `configFile`/`configMode` are cross-checked against the signed lockfile.

### 6. Strict `mpv.conf` & `input.conf` Directive & Filter Guards

- **Declarative `mpv.conf` guards (`pkg/registry/validate.go`, `pkg/mpvconf/mpvconf.go`)**:
  - Package `mpvConfPatches`, `osOverrides.*.mpvConfPatches`, and recipe `options`/`osOptions` enforce strict option key syntax (`^[a-z0-9][a-z0-9-]*$`), reject control characters (`\r`, `\n`, NUL), block execution, path-redirection, TLS-override, shader-bypass, and file-recording directives (`include`, `script`/`scripts*`, `load-scripts`, `profile-cond`, `input-conf`, `input-commands`, `input-file`, `input-ipc-*`, `glsl-shader*`, `tls-*`, `ytdl-raw-options*`, `ytdl-path`, `config`, `config-dir`, `log-file`, `watch-later-dir*`, `cookies-file`, `http-proxy`, `http-header-fields`, `load-unsafe-playlists`, `dump-stats`, `stream-dump`, `stream-record`, `record-file`, `ao-pcm-file`, `vo-image-outdir`, `screenshot-dir*`, `demuxer-lavf-o*`, `stream-lavf-o*`, `o`/`of`/`ovc`/`oac`/`*opts*`, `external-file*`/`audio-file*`/`sub-file*`, including all list-operator suffix forms such as `-append`/`-set`/`-add`), and explicitly ban `vapoursynth` filters in `vf*` options.
  - Conditional shader profiles accept only declarative 1D integer height intervals (`minHeight`/`maxHeight`) inside `~~/shaders/` — never arbitrary `profile-cond` Lua expressions.
- **Managed `input.conf` guards (`pkg/registry/validate.go`, `pkg/mpvconf/inputconf.go`)**:
  - Managed `inputBindings` validate safe key tokens (no control characters, whitespace, `#`, or `;`), forbid arbitrary command execution and file-writing commands (`run`, `subprocess`, `load-script`, `load-config-file`, `load-input-conf`, `keybind`, `define-section`, `dump-cache`, `ab-loop-dump-cache`, `screenshot-to-file`), reject `vapoursynth` filters in `vf*` commands or property assignments, and block mutating any disallowed option via `set`, `change-list`, `cycle`, `cycle-values`, `add`, or `multiply` (including `options/` and `file-local-options/` prefixes).

### 7. Read-Only Config Doctor & Redacted Report Sharing

- `mpvhub doctor` and Studio's Config Doctor perform 100% read-only diagnostics and never modify user configuration files.
- Running `mpvhub doctor --redact` or requesting `GET /api/admin/doctor?redact=1` passes the report through `RedactDoctorReport` (`pkg/mpvconf/doctor.go`), which produces a deep copy replacing the user's home directory (both `/` and `\` separators, case-insensitively) and OS profile username prefixes (`/home/<user>`, `/Users/<user>`, `X:\Users\<user>`) with `~` across `configDir`, all findings, fix metadata, and dry-run logs so diagnostic reports can be shared safely in public bug reports.
