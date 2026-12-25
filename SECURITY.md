# Security Policy / 安全策略

## Supported Versions / 支持版本

| Version | Supported |
| :--- | :--- |
| `v1.2.x` | :white_check_mark: Active security fixes |
| `< v1.2.0` | :x: Please upgrade to the latest release |

---

## Reporting a Vulnerability / 漏洞上报

Please **do not** open a public GitHub Issue for security vulnerabilities.

- Use **GitHub Private Vulnerability Reporting** via the repository's **Security → Advisories → Report a vulnerability** page:
  https://github.com/BeingNoAbility/mpvhub/security/advisories/new
- Include affected `mpvhub` version (`mpvhub version`), OS/architecture, reproduction steps, and expected vs. actual impact.
- We aim to acknowledge reports within **72 hours** and coordinate disclosure once a fix is released.

> **中文摘要**：如发现安全漏洞，请勿直接提交公开 Issue，请通过 GitHub **Security → Report a vulnerability** 私密通道上报，我们将在 72 小时内响应并协同修复披露。

---

## Security & Threat Model / 安全边界与威胁模型

`mpvhub` is designed as a local companion control center and signed package manager for upstream `mpv`:

1. **Dual-Plane Web Isolation (Admin vs. Companion)**
   - **Admin Plane**: Listens exclusively on `127.0.0.1:<ephemeral-port>`. Protected by `Host` header validation (DNS rebinding defense), single-use `#token` URL fragment redemption into an `HttpOnly; SameSite=Strict` cookie, double-submit CSRF tokens, and strict CSP (`default-src 'self'`).
   - **Companion LAN Plane**: Runs on a physically separate `http.ServeMux` when explicitly enabled by the user. It has **zero disk-write / config-save / plugin-install permissions**, uses a 60-second 6-digit pairing PIN with a 5-attempt global circuit breaker, and **serves plaintext HTTP on your local network** — enable it **only on trusted home/private Wi-Fi**, never on public or untrusted networks.
2. **Plugin Execution Boundary (No OS Sandbox)**
   - Upstream `mpv` executes Lua/JavaScript scripts, external subprocesses, and native binary extensions (`native-binary` capability badge) directly under your OS user account with **no sandbox**.
   - `mpvhub` verifies every official registry index with **Ed25519** (monotonic `serial` rollback protection + 90-day signature TTL) and verifies every downloaded archive with **SHA-256** before unpacking, with traversal/symlink/size-bomb guards. However, signature verification guarantees package integrity and provenance—not sandboxing. Review plugin capability badges and provenance before installing.
3. **Secret Handling (`0600` Write-Only Tri-State)**
   - Secret fields in plugin configs are never echoed back to the browser in plaintext, never pushed over `mpv` IPC (`script-opts`), and never overwritten with blank form submissions. Files containing secrets are written atomically with `0600` permissions (on POSIX).
   - Environment-injected and build-time secrets are kept strictly in memory and never persisted to disk.
4. **Local Extension IPC (`ext-v1` / `ext-serve`)**
   - Local `ext-v1` endpoints bind to `127.0.0.1` only and authenticate requests using per-instance constant-time Bearer tokens stored in `0600` runtime instance descriptors.
5. **Zero Core Telemetry & Optional `uvu-anime` Read-Only Relay (`cfdanban`)**
   - `mpvhub` core performs **zero telemetry** and makes no outbound network requests beyond user-initiated plugin store / update checks.
   - The optional first-party plugin `uvu-anime` connects directly to official Bangumi APIs (`OFFICIAL` preset) and `lain.bgm.tv` images by default, and supports fully offline `.xml` danmaku. For online Dandanplay danmaku, release builds may connect to an open-source read-only `cfdanban` Cloudflare Workers relay strictly to keep the Dandanplay `AppSecret` out of client binaries (zero obfuscation, honest `mpvhub-uvu-anime/<ver>` UA). Only the 16 MiB prefix MD5 hash, filename, and file size needed for episode matching are transmitted—no accounts, tracking, or server-side storage. The shared relay runs on Cloudflare Workers free quota (no SLA); users can disable it in one click, supply their own Dandanplay credentials, use local `.xml`, or self-host `cfdanban` at any time.
