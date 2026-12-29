[English](SECURITY.md) | 简体中文

# 安全策略

## 支持版本

| 版本 | 支持状态 |
| :--- | :--- |
| `v1.3.x` | 支持（持续提供安全修复） |
| `< v1.3.0` | 不再支持（请升级至最新版本） |

---

## 漏洞上报

如发现安全漏洞，请**勿**直接提交公开 GitHub Issue。

- 请通过 **GitHub 私密漏洞上报通道**（仓库页面 **Security -> Advisories -> Report a vulnerability**）提交：
  https://github.com/BeingNoAbility/mpvhub/security/advisories/new
- 请附上受影响的 `mpvhub` 版本（`mpvhub version`）、操作系统与 CPU 架构、清晰的复现步骤，以及预期与实际安全影响。
- 我们力争在 **72 小时内** 确认响应，并在修复发布后协同进行负责任的漏洞披露。

---

## 隐私与安全概览

- **`mpvhub` 主程序坚持零遥测**：不收集使用统计、行为分析或崩溃日志；除非你主动浏览插件商店、安装/升级插件或检查更新，否则绝不发起任何外网请求。
- **桌面控制面仅限本机回环访问**：Studio 主面板仅监听 `127.0.0.1` 随机端口，绝不会暴露给公网或局域网中的其他设备。
- **手机副屏默认关闭，仅限受信任家庭/私有 Wi-Fi**：Companion 局域网遥控器需手动开启并通过短期有效的二维码或 6 位配对码连接，且没有任何修改 `mpv.conf`、保存插件配置或安装插件的权限。由于局域网连接使用明文 HTTP，**请仅在受信任的家庭或私有 Wi-Fi 下启用**，切勿在公共或不信任网络中使用。
- **端到端签名与校验供应链**：官方插件索引采用 **Ed25519** 数字签名并叠加防回滚与防冻结保护；每个安装包在落盘前都会在本机强制完成 **SHA-256** 校验与静态能力复扫。
- **插件在 `mpv` 内直接运行（无操作系统级沙盒）**：与手动向原版 `mpv` 放入脚本一致，Lua/MuJS 脚本、子进程与原生二进制扩展均以你当前的系统用户权限运行，**没有操作系统沙盒隔离**。验签用于保证包体完整性与来源可信，而非提供沙盒隔离——安装前请务必审阅插件的能力徽章与溯源信息。
- **诊断报告脱敏分享（配置体检 Doctor）**：配置体检全程只读，通过 `mpvhub doctor --redact` 或 Studio 内的脱敏导出功能，可自动抹除本机用户主目录路径与系统用户名，便于安全地分享排查报告。
- **可选 `uvu-anime` 在线弹幕中转（`cfdanban`）说明**：
  - Bangumi 单集评论与长评默认直连官方接口，本地 `.xml` 弹幕完全离线可用。
  - 仅在启用在线弹弹play 弹幕时，官方发行版可能连接开源、只读的 `cfdanban` Cloudflare Workers 中转接口，目的仅仅是避免将弹弹play `AppSecret` 写进客户端二进制（零混淆，使用诚实的 `mpvhub-uvu-anime/<ver>` User-Agent）。
  - 请求仅发送匹配剧集所需的文件前 16 MiB MD5 哈希、文件名与文件大小——**无需账号、无追踪、不落库存储**。
  - 公共中转运行于 Cloudflare Workers 免费额度（无 SLA 保证）；你随时可以一键关闭，改填自己的弹弹play 凭证、自建 `cfdanban`，或纯用离线 `.xml` 弹幕。

---

## 技术威胁模型与安全架构（`v1.3.0`）

`mpvhub` 定位为原版 `mpv` 的本地配套控制中心与经密码学验证的包管理器，核心安全边界由以下七道防线构成：

### 1. 双平面 Web 物理隔离（Admin 与 Companion）

- **回环 Admin 控制平面（`pkg/websec/admin.go`）**：
  - 严格绑定 `127.0.0.1:<随机端口>`（永不监听通配地址）。
  - 强制校验 `Host == 127.0.0.1:<port>`（拒绝 `localhost` 与 DNS Rebinding）、零 CORS、附加 `X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、对 `/api/*` 附加 `Cache-Control: no-store`，并启用严格 CSP（`default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data:; object-src 'none'; frame-ancestors 'none'`）。
  - 浏览器会话通过 URL 片段（`/#token=...`，永不经网络发送或泄露至 `Referer`）传递一次性 256 位引导令牌（`30s` 有效期），经 `POST /api/auth/exchange` 兑换为 `12h` 有效的 `HttpOnly; SameSite=Strict` Cookie（`mpvhub_admin`）及会话绑定的 `X-CSRF-Token`。
  - 全部 Admin 写路由强制校验 `mpvhub_admin` Cookie（严禁接受 `mpvhub_companion`）、`Content-Type: application/json`、恒定时间 `X-CSRF-Token` 比对以及 `Origin` / `Sec-Fetch-Site: same-origin`。
- **Companion 局域网平面（`pkg/websec/companion.go`、`internal/studio/companion_proxy.go`）**：
  - 仅在用户主动开启时，运行于物理独立的 TCP 监听器与独立的 `http.ServeMux`。
  - **零写盘、零配置保存、零插件安装、零商店变更、零任意 `mpv` 命令路由**。扩展代理层物理拒绝 `/admin/` 与 `/config/` 路径，强制精确匹配 `METHOD /ext/v1/companion/<name>` 白名单，并在 `/api/companion/instances` 响应中彻底剥离本地 IPC 路径、密钥、`configFile`/`configMode` 及所有 `admin*` 能力。
  - 强制校验 IP 字面量 `Host`、`Origin` / `Sec-Fetch-Site: same-origin`、写路由 `application/json` + `X-CSRF-Token`，并使用与 Admin 严格隔离的 `24h` `HttpOnly; SameSite=Strict` Cookie（`mpvhub_companion`）。
  - 配对采用一次性 `60s` 有效的 128 位二维码令牌或 6 位数字配对码，并设 **全局 5 次失败熔断**（触发后立即作废当前配对码并返回 `HTTP 429`）。
  - 触发 **一键吊销全部设备**（`POST /api/admin/companion/revoke-all`）会递增会话纪元（epoch）、清空所有已配对会话与有效配对码，并立即调用 `companionSSE.DisconnectAll()` 断开全部在线 Companion SSE 长连接。
  - 由于局域网 Companion 使用明文 HTTP，请**仅在受信任的家庭或私有 Wi-Fi 网络中开启**。

### 2. Ed25519 签名插件索引、防回滚与防冻结保护

- **分离式 Ed25519 签名（`pkg/registry/verify.go`）**：
  - 官方索引（`index.v1.json.gz` + `index.v1.sig.json`）使用内置（或第三方 Tap 固定）Ed25519 公钥验证，支持多密钥并行轮换与密钥吊销。
  - 签名覆盖带域分离前缀（`mpvhub-index-v1\n`）的规范载荷，绑定 `formatVersion`、规范未压缩 `indexSha256`、`indexSize`、`serial`、`generatedAt` 与 `expiresAt`。
- **单调 `serial` 防回滚**：
  - 客户端在 `<mpvConfigDir>/.mpvhub/registry-state.json` 与机器级用户配置目录（`registry-state.json`）双处持久化 `maxSerialBySource`；状态文件损坏时采取 fail-closed 策略绝不归零。任何镜像若返回更旧的 `serial` 均会被立即拒绝（`ErrIndexRollback`），切换配置目录也无法绕过。
- **防冻结与未来时钟偏移保护**：
  - 强制限制签名信封最大有效期为 **90 天**（`expiresAt - generatedAt <= 90d`）。
  - 若信封的 `generatedAt` 超前本机时钟 **`+24h`** 以上（`MaxIndexClockSkewSeconds`），直接硬拒绝。
  - 索引过期（`now > expiresAt`）时触发防冻结告警，禁止自动安装与升级，直至获取最新有效签名索引。
- **网络与归档安全加固（`pkg/registry/verify.go`、`pkg/registry/archive.go`）**：
  - 生产环境索引、镜像与产物下载强制要求公网 `https://`，在直连、DNS 解析、HTTP/SOCKS5 代理及重定向（最多 5 跳、禁止降级为 HTTP）全链路拦截私网、回环、链路本地、CGNAT、组播与非规范 IPv4 字面量（如 `127.1`、八进制/十六进制/十进制整数形式）。
  - 索引解压硬上限 `16 MiB`（防 gzip 炸弹 `ErrIndexGzipBomb`）。归档下载流式落盘并在解压前完成 **SHA-256** 校验，解压硬上限 `128 MiB` / `2048` 条目，拦截符号链接、硬链接、`..` 路径穿越、Windows 保留设备名及大小写折叠冲突，且所有文件必须严格落入路径白名单（`scripts/`、`script-opts/`、`script-modules/`、`shaders/`、`fonts/` 及顶层 `LICENSE*` / `THIRD-PARTY-LICENSES*` / `README*`）。

### 3. `CapabilitiesSubset` 静态扫描器与插件执行边界

- **客观静态能力审计（`pkg/registry/scanner.go`、`pkg/registry/installer.go`）**：
  - 禁止作者在源 `manifest.yaml` 中自填 `capabilities` 或 `riskBadges`。索引构建期的 `mpvhub-regtool scan` 与安装期的 `installer.go` 共用同一份支持字符串与注释词法解析的静态分析器，检查 ELF/Mach-O/PE 二进制头、原生动态库、shebang 脚本以及 `.lua` / `.js` / `.mjs` / `.py` / shell 脚本，客观推导 5 项正交能力：`native-binary`、`subprocess`、`network`、`fs-write` 与 `dynamic-code`。
  - 在将索引包提交到用户目录前，`installer.go` 强制执行 **`CapabilitiesSubset(scanned, declared)`**：若解压包实扫出任何未在签名索引 `capabilities[]` 中声明的能力，安装将被硬拒绝并回滚。本地 `--local` 开发安装会直接展示实扫报告并显式标注未经索引校验。
- **诚实披露执行边界**：
  - 原版 `mpv` 以当前操作系统用户权限直接运行已安装的脚本、子进程和原生二进制扩展，**不存在操作系统沙盒**。能力徽章与 Ed25519 签名提供防篡改溯源与知情授权，而非进程沙盒隔离。

### 4. `0600` 只写三态密钥保护

- **只写三态策略（`pkg/registry/forms.go`、`pkg/mpvconf/atomic.go`、`internal/studio/ext_proxy.go`）**：
  - `type: "secret"` 字段（以及包含 `secret`、`token`、`password`、`api_key`、`cookie`、`private_key` 等敏感键名的项）永不向浏览器回显明文，仅返回 `{ configured, source, maskedHint }`。
  - 空表单提交自动保留磁盘原密钥，显式传入 `clearSecrets` 才清空，非空值则覆写；密钥永不经 `mpv` IPC（`script-opts`）推送。
  - 环境变量与编译期注入密钥仅驻留内存，绝不持久化落盘。
- **`0600` 永不降权兜底与 CAS 冲突脱敏**：
  - 只要命中 `configMode == "0600"`、`hasSecrets` 为真、`clearSecrets` 非空、Schema 含 `secret` 字段、现有磁盘文件已为 `0600` 或存在敏感键名中的任意一项，Studio 均强制以 `0600` 权限（POSIX）原子写入，并在 `HTTP 409` CAS 冲突响应中自动脱敏文件内容（`secretsRedacted: true`）。

### 5. 本地 IPC、Win32 命名管道与扩展隔离加固

- **Win32 命名管道防令牌模拟（`pkg/mpvipc/dial_windows.go`）**：
  - 在 Windows 上，`mpvhub` 使用 `FILE_FLAG_OVERLAPPED | SECURITY_SQOS_PRESENT | SECURITY_IDENTIFICATION` 打开 `mpv` 命名管道，将服务端模拟级别锁定在 Identification 级别以防止恶意管道服务端模拟客户端安全令牌；同时结合 `CancelIoEx` 与引用等待协调异步 I/O 关闭，彻底避免 Win32 句柄复用导致的悬垂访问问题。
- **本地 `ext-v1` RPC 传输安全（`pkg/runtimehub/`）**：
  - 扩展服务只能绑定回环 IP 字面量（`127.0.0.1:<port>` 或 `[::1]:<port>`，拒绝 `localhost` 及非回环地址）并强制携带 `>= 64` 位十六进制恒定时间 Bearer 令牌，或在 Linux/macOS 上绑定位于 `0700` `<runtimeDir>` 内、路径 `<= 100` 字节且权限严格为 `0600` 的 Unix 域套接字。
  - 实例注册文件（`<runtimeDir>/instances/<id>.json`）以 `0600` 权限原子写入；Studio RPC 客户端禁止跟随任何 `3xx` 重定向。
- **离线 `--admin-only` 助手 4 重预执行门禁（`internal/studio/offline_ext.go`）**：
  - 拉起可选离线设置助手（`extension.adminEntry`，刻意不含 `args` 字段）前，Studio 依次执行 4 重校验：（1）包在 `lockfile.json` 中存在且为 `enabled` 状态；（2）路径严格匹配 `lp.Files` 中的已安装文件（`binary` 要求 `Executable == true`，`python` 要求 `.py` 后缀）；（3）经 `EvalSymlinks` 证明为严格位于 `<mpvConfigDir>/scripts/` 内的常规文件；（4）非 `local-dev` 包的磁盘 SHA-256 与锁文件完全一致。Python 助手强制附加 `-I -B`，绝不写入 `instances/*.json`，禁用 `/tune` 及全部 Companion 路由，并对运行时上报的 `configFile`/`configMode` 与签名锁文件交叉核验。

### 6. 严格的 `mpv.conf` 与 `input.conf` 指令与滤镜防线

- **声明式 `mpv.conf` 守卫（`pkg/registry/validate.go`、`pkg/mpvconf/mpvconf.go`）**：
  - 插件 `mpvConfPatches`、`osOverrides.*.mpvConfPatches` 及配方 `options`/`osOptions` 强制校验键名格式（`^[a-z0-9][a-z0-9-]*$`），禁止控制字符（`\r`、`\n`、NUL），拦截执行、路径重定向、TLS 篡改、绕过着色器管线及写盘录制类选项（`include`、`script`/`scripts*`、`load-scripts`、`profile-cond`、`input-conf`、`input-commands`、`input-file`、`input-ipc-*`、`glsl-shader*`、`tls-*`、`ytdl-raw-options*`、`ytdl-path`、`config`、`config-dir`、`log-file`、`watch-later-dir*`、`cookies-file`、`http-proxy`、`http-header-fields`、`load-unsafe-playlists`、`dump-stats`、`stream-dump`、`stream-record`、`record-file`、`ao-pcm-file`、`vo-image-outdir`、`screenshot-dir*`、`demuxer-lavf-o*`、`stream-lavf-o*`、`o`/`of`/`ovc`/`oac`/`*opts*`、`external-file*`/`audio-file*`/`sub-file*`，覆盖 `-append`/`-set`/`-add` 等全部列表后缀变体），并明确禁止在 `vf*` 中注入 `vapoursynth` 滤镜。
  - 条件着色器 Profile 仅允许 `~~/shaders/` 路径与声明式 1D 整数高度区间（`minHeight`/`maxHeight`），严禁任意 `profile-cond` Lua 表达式。
- **托管 `input.conf` 守卫（`pkg/registry/validate.go`、`pkg/mpvconf/inputconf.go`）**：
  - 托管 `inputBindings` 校验安全按键语法（禁止控制字符、空白、`#`、`;`），禁止执行外部命令与写文件命令（`run`、`subprocess`、`load-script`、`load-config-file`、`load-input-conf`、`keybind`、`define-section`、`dump-cache`、`ab-loop-dump-cache`、`screenshot-to-file`），禁止通过 `vf*` 命令或属性赋值加载 `vapoursynth` 滤镜，并阻止经由 `set`、`change-list`、`cycle`、`cycle-values`、`add`、`multiply`（含 `options/` 与 `file-local-options/` 前缀）修改任何禁用选项。

### 7. 只读配置体检（Doctor）与脱敏报告分享

- `mpvhub doctor` 与 Studio 配置体检全程 100% 只读，诊断期间绝不修改任何用户配置文件。
- 运行 `mpvhub doctor --redact` 或请求 `GET /api/admin/doctor?redact=1` 时，系统调用 `RedactDoctorReport`（`pkg/mpvconf/doctor.go`）生成深拷贝，不区分大小写地将正斜杠与反斜杠形式的用户主目录路径以及标准系统用户名路径前缀（`/home/<user>`、`/Users/<user>`、`X:\Users\<user>`）统一替换为 `~`，覆盖 `configDir`、所有检查项、修复元数据与 Dry-run 日志，确保诊断报告可安全地粘贴到公开 Issue 中。
