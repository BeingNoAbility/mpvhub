# mpvhub

[English](./README.md) | 简体中文

**面向原版 [mpv](https://mpv.io/) 的温馨可视化配置中心、一键插件市场与手机扫码遥控器。**

有了 `mpvhub`，你不用再手敲 `mpv.conf` 参数，也不用满 GitHub 东拼西凑找脚本和滤镜。它完全不修改原版 `mpv`（支持 Linux、Windows 及 macOS Beta），只做外挂式管理——以后 `mpv` 怎么升级，你的配置和插件都能一直稳稳“躺赢”。

<p align="center">
  <img src="docs/assets/studio-store-zh.png" alt="mpvhub 控制中心 — 插件商店与精选开箱套装" width="960" />
</p>

| 可视化 `mpv.conf` + 实时 Diff 与实机校验（深色主题） | 手机扫码副屏遥控器（局域网 Wi-Fi） |
| :---: | :---: |
| <img src="docs/assets/studio-mpvconf-dark.png" alt="可视化 mpv.conf 调参与 Diff 校验预览" width="600" /> | <img src="docs/assets/companion-remote.png" alt="手机扫码副屏遥控界面" width="220" /> |

---

## 为什么用 mpvhub？

- **点点鼠标配好 `mpv`，不再硬啃配置文件**：用滑块和开关调节画质、硬解、音频和字幕，保存前经本机真实 `mpv` 校验并支持随时一键撤销；你以前手写的所有注释和个性化配置都会完整保留。
- **一键插件市场 + 7 套开箱即用套装**：直接浏览 **[32 款即点即装的插件、画质着色器与免费字幕字体](https://beingnoability.github.io/mpvhub-registry/)**，也可以一键套用精选场景配方（官方精选、极简现代、追番弹幕、家庭影院 HDR、外语精听、深夜助眠、笔记本省电）。
- **手机扫码就能当遥控器**：在受信任的家庭 Wi-Fi 下用手机扫一下二维码，就能远程切集、调进度、管理书签，或者操作支持副屏的扩展插件。
- **小白友好向导 + 一键体检**：首次打开提供可跳过的 3 步引导（自动找 `mpv` 或一键安装、检查常见坑点、选择简易/专业模式），平时默认清爽的**简易模式**，需要精调时随时切到**专业模式**。
- **零绑定、随时来去自由**：绝不魔改原版 `mpv`，任何插件都可以一键停用或彻底卸载，网页里也能一键安全退出后台进程。

---

## 常见疑问：`mpvhub` 和现有方案有什么不同？

- **vs. IINA / mpv.net / Celluloid 等魔改套壳播放器**：`mpvhub` 绝不魔改或替换上游 `mpv`，你可以随时享受原版 `mpv` 的最新特性，仅在旁路提供可视化配置、插件商店与手机副屏。
- **vs. 手写 `mpv.conf` / Dotfiles（GNU Stow / Nix / chezmoi）**：只在 `mpv.conf` 中添加一行独立托管引入（自动与你原有的自定义 Profile 隔离），完整保留手写注释、排版与符号链接；保存前经本机真实 `mpv` 校验，并自动留存 30 份回滚快照。
- **vs. 手动去 GitHub 找 `uosc` / `Anime4K` 拼装**：全部 32 款资产均经过加密数字签名与文件校验；画质着色器自动按正确顺序串联，支持多档预设与一键关闭（如 Anime4K 模式 A/B/C/关闭）；同类界面插件自动安全替换互不打架，默认快捷键也经过零冲突校验。
- **vs. Electron 桌面控制面板**：单文件轻量原生程序 + 极简内嵌网页界面（`< 80 KiB` gzip），启动快、内存省，卸载零残留。

---

## 2 分钟快速上手

1. **下载 `mpvhub`**：前往 [GitHub Releases](https://github.com/BeingNoAbility/mpvhub/releases/latest)（每版置顶均有按系统与架构分类的快捷直达下载表）：
   - **Windows**（`x64` / `ARM64`）：解压后直接双击 **`mpvhub.exe`**，浏览器会自动打开控制面板，全程无黑框命令行窗口（同目录的 `mpvhub.com` 仅用于终端命令行）。
     - **首次拦截提示（SmartScreen）**：由于开源构建暂未购买商业代码签名证书，Windows 首次运行可能弹出蓝色 SmartScreen 提示——可先对照 `SHA256SUMS.txt` 核验哈希，再点击「**更多信息 → 仍要运行**」即可放行。
     - **还没装 `mpv`？** 也可直接打开 `mpvhub.exe`，欢迎向导内置一键 `winget` 安装或绿色便携版 `mpv` 路径定位。
     - **国内网络加速提示**：如果下载 `uosc` / 字体包等较大资产较慢，可在左侧「**设置 → 网络与镜像**」填入任意 GitHub 加速镜像——`mpvhub` 会在本地强制完成端到端数字签名与文件哈希验签，镜像源无法篡改包体。
   - **macOS（Beta）**（`Apple Silicon` / `Intel`）：解压后运行 `./mpvhub`。通过浏览器直接下载时，首次在终端执行一次放行命令即可：
     ```bash
     xattr -dr com.apple.quarantine /path/to/mpvhub
     ```
     - **右 Option 键触发 `Alt+...` 快捷键提示**：macOS 上 `mpv` 默认将右 Option 键当作 `AltGr`（用于输入特殊字符），而非 `Alt` 修饰键。如果希望右 Option 键也能与左 Option 键一样触发插件的 `Alt+...` 快捷键，请在 `mpv.conf` 中添加 `input-right-alt-gr=no`。
   - **Linux**（`x64` / `ARM64`）：解压后运行 `./mpvhub`（需安装原版 `mpv >= 0.37` 或 Flatpak 版 `io.mpv.Mpv`）。
2. **跟着浏览器里的 3 步向导走一遍**（支持 **简体中文 / English** 一键切换，自带 **浅色 / 深色** 柔和主题）。
3. **可选：在 `mpv` 里一键呼出**：在页面里点击「接入 mpv」（或终端运行 `mpvhub init`），之后看片时按 `Ctrl+,` 就能直接呼出 `mpvhub` 控制面板。

> 想先看看市场里都有哪些好东西？直接访问在线 **[mpvhub 插件市场](https://beingnoability.github.io/mpvhub-registry/)**。

---

## 7 套精选开箱配方（一键套用）

全部配方均已通过 Linux、Windows 与 macOS（`x64` / `ARM64`）跨平台兼容与默认热键零冲突校验（Linux 与 Windows 已实机验证，macOS 原生构建为公开 **Beta**）：

| 精选套装 | 适合场景 | 实际包含插件与优化 |
| --- | --- | --- |
| **mpvhub 官方精选开箱套装** | 纯官方轻量入门 | `hold-speed` 长按倍速、`night-audio` 深夜护耳人声、`chapter-skip` 跳过片头片尾、`sub-pause` 外语精听、`sharpen-lite` 轻度锐化、`file-remote` 手机选片、`bookmarks` 时间书签 |
| **极简现代（全平台通用）** | 日常零折腾主力 | `uosc` 现代界面、`thumbfast` 缩略图、`autoload` 自动连播、`memo` 观看历史、`hold-speed`、`smart-pause` 最小化暂停、`stream-reload` 断流重连 |
| **二次元追番全家桶** | 动漫番剧爱好者 | `uosc`、`thumbfast`、`autoload`、`Anime4K`（支持 A/B/C/关闭热切）、`uvu-anime`（Bangumi 评论与弹幕）、`hold-speed`、`chapter-skip` + 去色带优化 |
| **电影原盘 HDR 影院** | 4K HDR 电影与大屏 | `uosc`、`thumbfast`、`SSimSuperRes`、`KrigBilateral`、`auto-crop` 21:9 去黑边、`night-audio`、`stream-reload` + HDR 色调映射与大缓冲 |
| **外语精听与影子跟读** | 刷美剧/学外语 | `uosc`、`sub-pause`（逐句暂停/单句复读/盲听偷看）、`bookmarks`（A-B 循环）、`hold-speed` |
| **深夜寝室 / 躺床伴侣** | 睡前看剧听剧 | `ModernZ` 轻巧底栏、`thumbfast`、`night-audio` 护耳不炸耳、`sleep-timer` 渐弱休眠、`file-remote` 躺床手机选片、`smart-pause` |
| **轻薄本低功耗省电** | 移动办公与续航优先 | `ModernZ` 底栏、`thumbfast`、`autoload`、`smart-pause`、`sleep-timer`、`night-audio` + 省电硬解预设 |

---

## 12 款官方第一方插件

所有第一方插件均独立维护在 [`plugins/`](plugins/README.md) 目录，默认快捷键彼此零冲突，开箱即用：

| 插件 | 专属说明 | 解决什么问题 |
| --- | --- | --- |
| **官方插件总览** | [plugins/README.md](plugins/README.md) | 全部 12 款官方插件的中英双语目录与简介 |
| **`uvu-anime`** | [plugins/uvu-anime/README.md](plugins/uvu-anime/README.md) | Bangumi 单集评论与长评（默认直连官方接口，可选切 `cfdanban` 网关备援）、本地 `.xml` 离线弹幕，以及弹弹play 在线弹幕（支持只读开源 `cfdanban` 中转保护 `AppSecret`、自建网关或填写自有凭证；仅传匹配所需 16 MiB 哈希/文件名，无追踪不落库，公共免费额度无 SLA，可一键关闭）与手机副屏控制 |
| **`hold-speed`** | [plugins/hold-speed/README.md](plugins/hold-speed/README.md) | 长按临时 2x/3x 倍速快进，松手瞬间恢复原速 |
| **`smart-pause`** | [plugins/smart-pause/README.md](plugins/smart-pause/README.md) | 窗口最小化自动暂停、切回自动续播（纯听歌时不误打断） |
| **`stream-reload`** | [plugins/stream-reload/README.md](plugins/stream-reload/README.md) | NAS / WebDAV / 在线流卡顿断流后自动退避重连，并回到原进度继续播 |
| **`auto-crop`** | [plugins/auto-crop/README.md](plugins/auto-crop/README.md) | 21:9 电影上下黑边一键自动检测裁剪，支持无损还原 |
| **`night-audio`** | [plugins/night-audio/README.md](plugins/night-audio/README.md) | 深夜护耳响度平衡（防突然炸耳）与清晰人声增强三档切换 |
| **`sleep-timer`** | [plugins/sleep-timer/README.md](plugins/sleep-timer/README.md) | 睡前倒计时 / 播完本集自动停播，结束前 15 秒平滑淡出音量且不强关电脑 |
| **`sub-pause`** | [plugins/sub-pause/README.md](plugins/sub-pause/README.md) | 外语精听学习助手：字幕逐句暂停、单句复读、盲听隐藏字幕与定时偷看 |
| **`chapter-skip`** | [plugins/chapter-skip/README.md](plugins/chapter-skip/README.md) | 自动跳过片头 OP、片尾 ED 与赞助章节，支持一键撤销回到跳过点 |
| **`sharpen-lite`** | [plugins/sharpen-lite/README.md](plugins/sharpen-lite/README.md) | 轻量画面锐化着色器，让清晰度更通透 |
| **`file-remote`** | [plugins/file-remote/README.md](plugins/file-remote/README.md) | 用手机浏览媒体文件夹（默认仅限 `~/Videos` / `~/Movies`）并远程点播 |
| **`bookmarks`** | [plugins/bookmarks/README.md](plugins/bookmarks/README.md) | 记录精彩时间点书签、循环精彩片段，电脑与手机副屏同步可用 |

> 社区精选插件、GLSL 着色器与免费可商用（SIL OFL-1.1）字幕字体包由官方注册表仓库 **[BeingNoAbility/mpvhub-registry](https://github.com/BeingNoAbility/mpvhub-registry)** 统一校验分发。

---

## 技术细节（默认折叠，按需展开）

<details>
<summary><strong>技术架构与安全保障</strong></summary>

### 无损 `mpv.conf` 引擎与 `Config Doctor`
- **首次零写入体检（Config Doctor）**：只读扫描配置目录、已装脚本、外部 CLI 依赖（`systemDeps`）及真实 `mpv` 动态自省能力（按 `(mpvBin, mtime, size)` 缓存解析 `--list-options` / `--vo=help` / `--hwdec=help` / `--audio-device=help`），支持 `mpvhub doctor --redact` 一键脱敏路径方便贴入 Issue。
- **防 Profile 吞噬锚点 + 无损保真**：在用户 `mpv.conf` 仅挂载带 `[default]` 作用域复位头的 `include="~~/.mpvhub/managed.mpv.conf"` 锚点；保留注释、空行、手写 Profile、`uosc` `#menu:` 语法、UTF-8 BOM、CRLF 及 Dotfiles 符号链接（兼容 GNU Stow / Nix / chezmoi）。
- **CAS 乐观锁 + 真实 `mpv` Dry-run + 30 份事务快照**：基于 JS 安全毫秒修订号 + SHA-256 防并发覆盖，落盘前在隔离临时目录执行真实 `mpv` 配置校验并解析日志错误，提交前自动保留 30 份原子回滚快照。
- **双模式热预览**：附着已有 `mpv` 窗口仅开放受 `PropertyGuard` 保护的可热改属性（取消即原子恢复，绝不强杀主播放器）；需重启参数可一键拉起独立沙盒预览实例。

### Ed25519 签名插件市场与供应链安全
- **分离式防回滚 / 防冻结签名**：源码默认内置官方 Ed25519 公钥（`official-2026`），索引与 `index.v1.sig.json` 分离签发（域分离前缀 `mpvhub-index-v1\n`），支持多公钥轮换、流式 `<= 16 MiB` 抗 Gzip 炸弹解压、本地 `maxSerial` 防回滚硬拒绝、90 天 `expiresAt` 防冻结告警、零信任本地签验缓存、代理/镜像源回退与第三方 Tap 源（TOFU 公钥锁定）。
- **确定性打包、静态能力审计与全量溯源**：内置零依赖工具 `mpvhub-regtool`，两次打包 `.tar.gz` 字节级一致；自动审计 5 类系统能力（`native-binary`、`subprocess`、`network`、`fs-write`、`dynamic-code`）并附全量 32 包 `provenance` 溯源元数据；解压强拦截 Zip-Slip 与软硬链接。
- **虚拟槽位、`osOverrides` 与单所有权事务**：通过 `provides: ["slot:*"]` 自动将互斥旧脚本移入 `~~/.mpvhub/disabled/` 并保留用户 `script-opts`；支持跨平台 `osOverrides`、单文件单一所有权与逐文件 SHA-256 魔改保护。
- **5 阶段着色器管线、`shaderPresets` 与 L1/L2/L3 渐进表单**：支持 `pre-scale` → `chroma-upscale` → `luma-upscale` → `post-scale` → `sharpen` 确定性排序及多档预设 + `Off` 切换（`shaderPresets`）、L1 非执行 Lua/MuJS 静态扫描、L2 声明式 `optionsSchema`（含写只 `0600` 密钥与多语言 `l10n`）与 L3 `ext-v1` 运行时扩展（配合 `mpvhub ext-serve` 跨平台托管）。
- **实时语言透传、`script-opts` 热推与托管改键**：通过 `user-data/mpvhub-locale` 向在线 `mpv` 窗口实时同步界面语言，经 IPC 热推非密钥 `script-opts` 变更，将按插件热键覆盖（含 `mode: "hold"`）独立保存于 `~~/.mpvhub/keybindings.json`，并支持配方级 `recipe.scriptOptsDefaults`。

### 双安全平面与核心中立性
- **Admin 控制面（`127.0.0.1:<port>`）**：严格 `Host` 防 DNS Rebinding、一次性 30 秒 `#token=` 引导交换 `HttpOnly` Cookie、`X-CSRF-Token` 双重校验、零 CORS、严格 CSP 及可选空闲自动退出。
- **Opt-in Companion 手机副屏（独立 LAN 端口）**：物理独立 `ServeMux`（任意管理/写盘/安装路由返回 `404`）、纯 Go 内联 SVG 二维码 + 60 秒 6 位配对码（全局失败 5 次即作废）、多窗口切换与 3 正交数据驱动原语（`controls` / `browser` / `feed`）+ 可选 SSE 事件流（*局域网明文 HTTP，请仅在受信任家庭 Wi-Fi 开启，详见 [SECURITY.md](SECURITY.md)*）。
- **100% 插件中立内核**：由编译期与源码门禁 `TestMPVHubPurityGate` 保障；零外部 Go 依赖（`CGO_ENABLED=0` 纯标准库）；内嵌 Preact WebUI 全量 `< 100 KiB` gzip。

</details>

<details>
<summary><strong>CLI 命令行参考</strong></summary>

```bash
# 一键安装内嵌 mpvhub.lua 桥接并写入绝对路径（--no-key 零按键占用）
mpvhub init [--mpv-config-dir=<dir>] [--bind-key="Ctrl+,"] [--no-key]

# 启动可视化控制中心（默认单实例拉起系统浏览器）
mpvhub studio [--mpv-config-dir=<dir>] [--no-browser] [--no-idle-exit]

# 单独启动局域网手机副屏
mpvhub companion [--lan=true] [--addr=0.0.0.0:18765]

# 零写入配置体检（--redact 自动隐藏本机家目录路径与用户名，方便贴入 Issue）
mpvhub doctor [--mpv-config-dir=<dir>] [--json] [--redact]

# 包管理、一键升级与 2KB 配方分享码 CLI
mpvhub list [--mpv-config-dir=<dir>] [--json]
mpvhub install [--recipe=mpvhub-essentials] [--share-code=mpvhub1:...] [namespace/slug ...]
mpvhub install --local [--artifact-meta=pack.json] [--mpv-config-dir=<dir>] <manifest.yaml|json> <archive.tar.gz|zip>
mpvhub upgrade [--mpv-config-dir=<dir>] [--tap=official]
mpvhub share export [--mpv-config-dir=<dir>] [--name="My Setup"]
mpvhub share decode <mpvhub1:...>
mpvhub enable <namespace/slug>
mpvhub disable <namespace/slug>
mpvhub remove <namespace/slug>

# L3 跨平台扩展托管器、ext-v1 契约自检与包工具链
mpvhub ext-serve --mpv-pid=<pid> [--mpv-socket=<ipc>] -- <command> [args...]
mpvhub ext-check [--runtime-dir=<dir>] [--json] [windowId|pluginId]
mpvhub-regtool lint --draft <manifest.yaml|pkg-dir>
mpvhub-regtool pack --src <dir> --out <pkg.tar.gz> [--exclude="tests/*"]
mpvhub-regtool scan <pkg-dir|archive.tar.gz>

# 查看版本与运行时安全目录
mpvhub version
mpvhub print-runtime-dir
```

</details>

<details>
<summary><strong>目录结构、源码构建与测试</strong></summary>

### 目录结构

```text
.
├── go.mod                  # 根 Go 模块（github.com/BeingNoAbility/mpvhub，0 外部依赖）
├── cmd/
│   ├── mpvhub/             # mpvhub 主程序（WebUI Studio / Companion / Doctor / ext-serve / CLI 包管理）
│   └── mpvhub-regtool/     # 确定性可复现打包 + 静态风险扫描 + Ed25519 索引签名工具
├── internal/studio/        # 100% 中立的 Admin + Companion 控制面服务端
├── pkg/                    # 100% 中立基础库（mpvenv / mpvconf / mpvipc / mpvguard / registry / runtimehub / websec 等）
├── lua/mpvhub.lua          # 纯净无抢键 mpv 桥接脚本
├── webui/                  # Preact + TypeScript 双入口前端与 Go embed 封装
├── registry/               # 签名市场 Schema、编译与冲突门禁脚本、32 款生态清单与 7 套开箱配方
├── packaging/homebrew/     # Homebrew Formula 模板（供后续 Tap 使用）
├── docs/                   # 插件开发指南、ext-v1 / mpv-pkg 协议规范、JSON Schema 与实拍截图
├── examples/               # 零依赖 ext-v1 扩展参考示例
├── scripts/                # 原版 mpv 端到端集成测试
└── plugins/                # 12 款第一方独立插件目录（各自含独立 README 与许可证）
```

### 从源码构建

前置条件：**Go 1.22+**（零外部 Go 依赖）、**Node.js 20+**（仅构建内嵌 WebUI 时需要；无 Node 也可纯 Go 退化编译）、**原版 `mpv >= 0.37`**。源码默认已内置官方源 Ed25519 验证公钥。

```bash
# 1. 构建前端资源（输出至 webui/dist/）
cd webui && npm ci && npm run build && cd ..

# 2. 编译带内嵌 WebUI 的生产二进制（省略 -tags embed_webui 可纯 Go 编译）
CGO_ENABLED=0 go build -trimpath -tags embed_webui -ldflags="-s -w" -o mpvhub ./cmd/mpvhub

# 3. （可选）编译注册表打包签名工具
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o mpvhub-regtool ./cmd/mpvhub-regtool
```

### 验证与测试

```bash
# Go 静态检查、编译期/源码中立门禁与全量竞态测试
go vet ./...
go test -count=1 -v -race -tags embed_webui ./...

# 注册表分片 YAML Schema 与跨包/配方热键零冲突校验
python3 registry/scripts/build-index.py --registry-dir registry --validate-schema --draft --out /tmp/mpvhub-index.json

# 前端类型检查与生产构建
cd webui && npm run typecheck && npm run build && cd ..

# 原版 mpv 端到端集成与插件实机测试（需本机安装 mpv 与 ffmpeg）
python3 scripts/test-mpv-integration.py
python3 scripts/test-v1-plugins-e2e.py
```

</details>

<details>
<summary><strong>插件开发文档与协议规范</strong></summary>

| 文档 / 资产 | 路径 | 说明 |
| --- | --- | --- |
| **插件开发总指南** | [docs/plugin-dev-guide.md](docs/plugin-dev-guide.md) | L1/L2/L3 渐进接入指南、`ext-serve`、IPC 与滤镜命名约定及 5 步本地调试闭环（`lint` / `pack` / `scan` / `install --local` / `ext-check`） |
| **`ext-v1` 协议规范** | [docs/ext-v1-spec.md](docs/ext-v1-spec.md) | 运行时扩展协议：`ext-serve`、多插件并发、写只三态 `secret`、非 JSON 写盘、Companion 3 原语（`controls` / `browser` / `feed`）与可选 SSE |
| **`ext-v1` JSON Schema** | [docs/schemas/ext-v1.schema.json](docs/schemas/ext-v1.schema.json) | 语言无关 JSON Schema（Draft 2020-12），供任意语言校验与代码生成 |
| **`mpv-pkg` 打包与清单规范** | [docs/mpv-pkg-spec.md](docs/mpv-pkg-spec.md) | `manifest.yaml`、SemVer 2.0.0、虚拟槽位、5 阶段着色器管线、`shaderPresets`、`osOverrides`、`capabilities` 与 `mpvhub-regtool` 参考 |
| **Python 极简 `ext-v1` 示例** | [examples/minimal-ext-py/](examples/minimal-ext-py/) | 约 165 行覆盖 Admin + Companion 双端的零外部依赖可运行示例（极简单面扩展约 45 行），可直接通过 `mpvhub ext-check` 验证 |

</details>

---

## 安全与赞助支持

- **隐私透明与安全策略**：`mpvhub` 主程序坚持 **0 遥测**，除你主动浏览/安装插件外不发起任何外网请求；可选 `uvu-anime` 在线弹幕中转（开源 `cfdanban`，仅传匹配哈希/文件名、无追踪不落库、可一键关闭）与漏洞上报详见 [SECURITY.md](SECURITY.md) 及 [plugins/uvu-anime/README.md](plugins/uvu-anime/README.md)。
- 如果 `mpvhub` 让你的观影体验更省心愉快，欢迎请作者喝杯咖啡，支持项目持续维护与迭代：
  - **爱发电（Afdian）**：[afdian.com/a/BeingNoAbility](https://afdian.com/a/BeingNoAbility)
  - **Ko-fi**：[ko-fi.com/beingnoability](https://ko-fi.com/beingnoability)

---

## 开源许可

见 [LICENSE](LICENSE) 与 [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt)。
