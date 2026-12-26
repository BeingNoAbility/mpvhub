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

## Privacy & Safety at a Glance / 隐私与安全一图看懂

### English

- **Zero telemetry in `mpvhub` core**: `mpvhub` does not collect analytics, usage stats, or crash reports, and makes no network requests unless you explicitly browse the plugin store or check for updates.
- **Local-only control panel**: The main web control panel only runs on your own device and is never exposed to the internet or other computers on your network.
- **Opt-in phone remote (trusted home Wi-Fi only)**: The phone Companion remote is off by default, requires scanning a short-lived QR code / 6-digit PIN, and cannot edit your `mpv.conf` or install plugins. Because it uses plain HTTP over your local Wi-Fi, turn it on **only on trusted home/private Wi-Fi** — never on public or untrusted networks.
- **Signed & verified downloads**: Every official plugin catalog and package download is cryptographically signed and checksum-verified on your machine before anything is unpacked.
- **Plugins run directly in `mpv` (no OS sandbox)**: Just like installing scripts into stock `mpv` by hand, plugins run under your normal user account without an OS sandbox. Signature checks guarantee a package has not been tampered with, not that a script is sandboxed — always check each plugin's capability badges and source info before installing.
- **Optional `uvu-anime` online danmaku relay (`cfdanban`)**:
  - Bangumi episode comments and reviews connect directly to official Bangumi APIs by default, and local `.xml` danmaku works 100% offline.
  - For optional online Dandanplay danmaku, release builds may connect to an open-source, read-only `cfdanban` relay strictly to keep the Dandanplay API secret out of client binaries.
  - Only the 16 MiB file-prefix hash, filename, and file size needed to match an episode are sent — **zero accounts, zero tracking, and zero server-side storage**.
  - The shared relay runs on Cloudflare Workers' free tier (no SLA). You can disable it in one click, supply your own Dandanplay credentials, self-host `cfdanban`, or use offline `.xml` files at any time.

### 简体中文

- **`mpvhub` 主程序坚持 0 遥测**：不收集使用统计、行为分析或崩溃日志；除非你主动浏览插件商店或检查更新，否则绝不发起任何外网请求。
- **控制面板仅限本机访问**：可视化主面板只在本机回环地址运行，绝不会暴露给公网或局域网中的其他设备。
- **手机副屏默认关闭，仅限受信任家庭 Wi-Fi**：手机遥控器需要你主动开启并通过短期有效的二维码 / 6 位配对码连接，且没有任何修改 `mpv.conf` 或安装插件的权限。由于局域网连接使用明文 HTTP，**请仅在受信任的家庭或私有 Wi-Fi 下开启**，切勿在公共或不信任网络中使用。
- **端到端签名与校验和验证**：官方插件索引与所有安装包在解压前都会在本机强制完成数字签名与文件校验，防止下载途中被篡改。
- **插件在 `mpv` 内直接运行（无系统级沙盒）**：与手动向原版 `mpv` 放脚本一致，插件会以你当前的系统用户权限运行，没有操作系统沙盒隔离。验签能确保包体完整与来源可信，但无法替代沙盒——安装插件（尤其是第三方插件）前请留意其能力徽章与来源信息。
- **可选 `uvu-anime` 在线弹幕中转（`cfdanban`）透明说明**：
  - Bangumi 单集评论与长评默认直连官方接口，本地 `.xml` 弹幕完全离线可用。
  - 仅在开启在线弹弹play 弹幕时，正式发行版默认会经由开源、只读的 `cfdanban` 中转接口请求，目的仅仅是避免将弹弹play `AppSecret` 写进客户端程序。
  - 请求仅发送匹配剧集所必需的文件前 16 MiB 哈希、文件名与文件大小——**无需账号、无追踪、不落库存储**。
  - 公共中转运行于 Cloudflare Workers 免费额度（无 SLA 保证）；你随时可以一键关闭，改填自己的弹弹play 凭证、自建 `cfdanban`，或纯用离线 `.xml` 弹幕。

---

<details>
<summary><strong>Technical Threat Model & Security Architecture / 技术安全边界与威胁模型</strong></summary>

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

</details>
