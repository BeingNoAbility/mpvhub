<p align="center">
  <img src="assets/logo.svg" alt="mpvhub 标志" width="84" height="84" />
</p>

# mpvhub

[English](README.md) | 简体中文

**面向原版 [mpv](https://mpv.io/) 的友好可视化控制中心、签名插件商店与手机扫码遥控器。**

有了 `mpvhub`，你不用再手改配置文件，也不用满 GitHub 东拼西凑找脚本和滤镜。它直接配合官方原版 `mpv >= 0.37` 运行，支持 Linux（原生与 Flatpak）、Windows 及 macOS（Beta）——无论 `mpv` 以后怎么升级，你的配置与插件都能持续平滑工作。

<p align="center">
  <img src="docs/assets/studio-store-zh.png" alt="mpvhub 控制中心 — 插件商店与精选开箱配方" width="960" />
</p>

| 可视化 `mpv.conf` + 实时 Diff 与实机校验（深色主题） | 手机扫码副屏遥控器（局域网 Wi-Fi） |
| :---: | :---: |
| <img src="docs/assets/studio-mpvconf-dark.png" alt="可视化 mpv.conf 调参与 Diff 校验预览" width="600" /> | <img src="docs/assets/companion-remote.png" alt="手机扫码副屏遥控界面" width="220" /> |

---

## 为什么用 mpvhub？

- **可视化调参与语言预设，告别手写 `mpv.conf`**：用清爽的滑块、开关与 6 套一键 `slang`/`alang` 音轨与字幕语言预设（如追番日语原声 + 简中/繁中/英文字幕）调节画质、硬解、音频和字幕，保存前由本机真实 `mpv` 执行 Dry-run 校验，并随时支持撤销回滚。原有的注释、自定义 Profile、手写着色器与个性化调整都会完好保留。
- **统一 `input.conf` 快捷键管理器**：通过符合 WCAG 2.1 AA 无障碍标准的按键录制器与鼠标/滚轮快捷标签轻松定制常用操作与插件热键，提供 4 来源冲突与优先级分析（用户 `input.conf`、托管插件、弱 `script-opts`/桥接与 `mpv` 默认值）、真实 `mpv` 语法 Dry-run 校验、高风险系统命令二次确认、安全热键实时 IPC 热生效、运行中 `input-bindings` 实时检查器以及快照回滚。
- **12 款官方插件、32 款精选包与 7 套开箱配方**：直接浏览 **[32 款经数字签名与哈希校验的插件、GLSL 着色器与免费字幕字体](https://beingnoability.github.io/mpvhub-registry/)**（12 款官方第一方插件 + 20 款社区精选包），也可一键套用精选开箱配方。
- **局域网手机副屏遥控器**：在受信任的家庭 Wi-Fi 下扫描二维码或输入 6 位配对码，即可通过紧凑的双行顶栏在多个 `mpv` 窗口间切换，随时拖动进度条、调节音量、一键热切本地化着色器预设（`Mode A/B/C` / 默认 / 关闭），并操控 L3 运行时扩展（如 `file-remote`、`bookmarks`、`uvu-anime`）。
- **新手向导、配置体检与无障碍界面**：首次启动提供可跳过的 3 步引导（默认**简易模式**，随时可切**专业模式**），内置零写入 **Config Doctor** 体检（支持在网页内一键复制脱敏诊断报告用于提 Issue），并在浅色/深色主题下全面支持 WCAG 2.1 AA 键盘与屏幕阅读器无障碍体验。
- **零绑定，只服务原版 `mpv`**：绝不魔改或分叉 `mpv`。任何插件都可以随时停用或干净卸载，也可以在网页内一键退出或在终端执行 `mpvhub stop` 停止后台服务。

---

## 常见疑问：`mpvhub` 和现有方案有什么不同？

- **vs. IINA / mpv.net / Celluloid 等魔改套壳播放器**：`mpvhub` 绝不魔改或替换上游 `mpv`。你继续使用原版 `mpv` 并第一时间获取新版更新，同时在旁路享有可视化控制中心、签名插件市场和手机遥控器。
- **vs. 手写 `mpv.conf` 与 Dotfiles（GNU Stow / Nix / chezmoi）**：`mpvhub` 仅在你的 `mpv.conf` 中添加一行带 `[default]` 作用域复位头的托管 `include`，完整保留注释、格式、自定义着色器和符号链接；落盘前用真实 `mpv` 校验，并自动保留 30 份回滚快照。
- **vs. 手动拼装 `uosc` / `Anime4K` / 脚本**：每次下载都会执行 Ed25519 数字签名与 SHA-256 校验；着色器按 5 阶段确定性顺序自动串联并支持一键切换预设；互斥界面插件通过虚拟槽位安全替换；默认快捷键通过 3 平台双轨零冲突门禁。
- **vs. Electron 桌面套壳面板**：单文件轻量原生程序（`CGO_ENABLED=0`，零外部 Go 依赖）+ 极简内嵌 Preact WebUI（全量约 `103 KiB` gzip，手机副屏约 `30 KiB`），瞬间启动、极低占用、卸载零残留。

---

## 2 分钟快速上手

1. **下载 `mpvhub`**：前往 [GitHub Releases](https://github.com/BeingNoAbility/mpvhub/releases/latest)（每版置顶均有按操作系统与架构分类的快捷下载表）：
   - **Windows**（`x64` / `ARM64`）：解压后直接双击 **`mpvhub.exe`**，浏览器会自动打开控制面板，全程无黑框闪烁。同目录的 **`mpvhub.com`** 提供原生终端 CLI 体验（`mpvhub doctor`、`mpvhub install`、`mpvhub stop` 等），并在交互式运行 `mpvhub studio` 时自动转交给 `mpvhub.exe`（加 `--no-browser` 可留在当前终端前台运行）。
     - *SmartScreen 提示*：由于目前为未购买商业证书的开源构建，Windows Defender SmartScreen 首次运行可能提示拦截——可先对照 `SHA256SUMS.txt` 校验哈希，再点击「**更多信息 -> 仍要运行**」放行。
     - *还没安装 `mpv`？* 可先直接运行 `mpvhub.exe`，欢迎向导内置一键 `winget` 安装与绿色便携版 `mpv` 文件夹选择器。
   - **Linux**（`x64` / `ARM64`）：解压后运行 `./mpvhub`。同时支持系统原生 `mpv >= 0.37` 与 Flatpak 版 `io.mpv.Mpv`——内嵌的 `mpvhub.lua` 桥接脚本会自动识别 Flatpak 沙盒（`/.flatpak-info`），通过 `flatpak-spawn --host` 调用宿主机二进制（若将 `mpvhub` 放在沙盒配置目录内也可自动平滑回退）。
   - **macOS（Beta）**（`Apple Silicon` / `Intel`）：解压后运行 `./mpvhub`。若通过浏览器下载，首次启动前请先执行一次放行命令：
     ```bash
     xattr -dr com.apple.quarantine /path/to/mpvhub
     ```
     - *图形后端*：精选开箱配方在 macOS 上会自动采用 `gpu-api=auto`，以兼容原版构建的图形后端自动选择。
     - *右 Option 键（`Alt+...`）快捷键*：macOS 上的 `mpv` 默认将右 Option 键视作 `AltGr`（用于输入特殊字符），而非 `Alt` 修饰键。若希望右 Option 键像左 Option 键一样触发插件的 `Alt+...` 快捷键，请在 `mpv.conf` 中添加 `input-right-alt-gr=no`。
   - *需要国内 GitHub 镜像加速？* 可在控制面板「**设置 -> 网络与镜像**」填入任意镜像或代理——`mpvhub` 始终在本地强制完成 Ed25519 验签与 SHA-256 校验，镜像源无法篡改任何包体。
2. **跟随浏览器内的 3 步欢迎向导**（可随时切换**简体中文 / English**、**浅色 / 深色**主题，以及**简易 / 专业**模式）。
3. **可选：在 `mpv` 内一键呼出**：在控制面板点击「接入 mpv」（或运行 `mpvhub init`），之后在任意 `mpv` 窗口中按 `Ctrl+,` 即可随时唤起 `mpvhub`。

> 想先浏览插件再决定是否安装？直接访问在线 **[mpvhub 插件商店](https://beingnoability.github.io/mpvhub-registry/)**。

---

## 7 套精选开箱配方

一键套用完整且默认热键零冲突的观影方案。全部配方均已通过 Linux（`gpu-api=vulkan`）、Windows（`gpu-api=d3d11`）与 macOS（`gpu-api=auto`）在 `x64` 与 `ARM64` 上的跨平台与零冲突校验（Linux 与 Windows 已实机验证，macOS 原生构建为公开 **Beta**）：

| 精选配方 | 适合场景 | 包含包与亮点 |
| --- | --- | --- |
| **mpvhub 官方精选开箱套装** | 纯官方轻量入门 | `hold-speed`、`night-audio`、`chapter-skip`、`sub-pause`、`sharpen-lite`、`file-remote`、`bookmarks`（仅含官方插件） |
| **极简现代（全平台通用）** | 清爽全能主力 | `uosc` 现代界面、`thumbfast` 缩略图、`autoload`、`memo` 历史记录、`hold-speed`、`smart-pause`、`stream-reload` |
| **二次元追番全家桶** | 动漫番剧爱好者 | `uosc`、`thumbfast`、`autoload`、`Anime4K`（多档预设热切）、`uvu-anime`（Bangumi 评论 + 弹幕）、`hold-speed`、`chapter-skip` + 去色带 |
| **电影原盘 HDR 影院** | 4K HDR 电影与大屏 | `uosc`、`thumbfast`、`SSimSuperRes`、`KrigBilateral`、`auto-crop`（21:9 去黑边）、`night-audio`、`stream-reload` + HDR 色调映射与大缓冲 |
| **外语精听与影子跟读** | 看剧学外语 | `uosc`、`sub-pause`（逐句暂停 / 复读 / 盲听偷看）、`bookmarks`（A-B 循环）、`hold-speed` |
| **深夜寝室 / 躺床伴侣** | 睡前追剧听剧 | `ModernZ` 轻巧底栏、`thumbfast`、`night-audio`、`sleep-timer`（平滑淡出）、`file-remote`、`smart-pause` |
| **轻薄本低功耗省电** | 移动续航优先 | `ModernZ` 底栏、`thumbfast`、`autoload`、`smart-pause`、`sleep-timer`、`night-audio` + 低功耗硬解默认项 |

---

## 12 款官方插件（`v1.3.0`）

全部 12 款第一方插件均独立维护在 [`plugins/`](plugins/README.zh-CN.md) 目录，各自配备独立的说明文档与开源许可证，且默认快捷键彼此零冲突：

| 插件 | 包 ID 与版本 | 专属文档 | 功能简介 |
| --- | --- | --- | --- |
| **官方插件总览** | 共 12 款官方包 | [plugins/README.zh-CN.md](plugins/README.zh-CN.md) | 全部官方插件的版本、分类、CLI 安装与开发者目录 |
| **超宽屏自动去黑边** | `mpvhub/auto-crop` `1.0.2` | [auto-crop](plugins/auto-crop/README.zh-CN.md) | 一键检测并裁掉 21:9 上下或左右黑边，随时无损还原 |
| **时间书签与片段循环** | `mpvhub/bookmarks` `1.0.3` | [bookmarks](plugins/bookmarks/README.zh-CN.md) | 收藏时间书签、设置 A-B 片段循环，支持桌面端与手机副屏回跳 |
| **片头片尾自动跳过** | `mpvhub/chapter-skip` `1.0.2` | [chapter-skip](plugins/chapter-skip/README.zh-CN.md) | 自动跳过片头、片尾与赞助章节，支持一键撤销 |
| **手机远程选片** | `mpvhub/file-remote` `1.0.3` | [file-remote](plugins/file-remote/README.zh-CN.md) | 用手机浏览电脑本地视频目录（默认 `~/Videos` / `~/Movies`）并远程点播 |
| **长按倍速播放** | `mpvhub/hold-speed` `1.0.2` | [hold-speed](plugins/hold-speed/README.zh-CN.md) | 长按快捷键临时开启 2x/3x 倍速快进，松手瞬间恢复原速 |
| **深夜护耳与人声增强** | `mpvhub/night-audio` `1.0.2` | [night-audio](plugins/night-audio/README.zh-CN.md) | 深夜护耳响度平衡（防突然炸耳）与清晰人声增强三档切换 |
| **轻度画面锐化** | `mpvhub/sharpen-lite` `1.0.1` | [sharpen-lite](plugins/sharpen-lite/README.zh-CN.md) | 超低占用的轻度对比度锐化 GLSL 着色器 |
| **睡前定时与渐弱暂停** | `mpvhub/sleep-timer` `1.0.2` | [sleep-timer](plugins/sleep-timer/README.zh-CN.md) | 倒计时或播完本集自动停播，到期前 15 秒平滑淡出音量 |
| **最小化自动暂停** | `mpvhub/smart-pause` `1.0.2` | [smart-pause](plugins/smart-pause/README.zh-CN.md) | 窗口最小化自动暂停、恢复后无缝续播（纯听歌不误打断） |
| **断流自动重连** | `mpvhub/stream-reload` `1.0.2` | [stream-reload](plugins/stream-reload/README.zh-CN.md) | NAS、WebDAV 或在线流卡顿断流后自动退避重连并回到原进度 |
| **外语精听学习助手** | `mpvhub/sub-pause` `1.1.2` | [sub-pause](plugins/sub-pause/README.zh-CN.md) | 字幕逐句自动暂停、一键单句复读、盲听隐藏字幕与定时偷看 |
| **UvU 弹幕与 Bangumi 评论** | `uvu/uvu-anime` `0.2.4` | [uvu-anime](plugins/uvu-anime/README.zh-CN.md) | Bangumi 单集评论与长评（默认直连官方接口，可选 `cfdanban` 网关备援）、本地 `.xml` 离线弹幕及可选弹弹play 在线弹幕（只读 `cfdanban` 中转、自建网关或自有凭证；零追踪不落库、免费公共中转无 SLA），支持手机副屏联动 |

> 其余 20 款精选社区包（18 款脚本/界面/着色器 + 2 款 SIL OFL-1.1 免费字幕字体包）由 **[BeingNoAbility/mpvhub-registry](https://github.com/BeingNoAbility/mpvhub-registry)** 统一校验与分发。

---

## 技术细节（默认折叠，按需展开）

<details>
<summary><strong>技术架构、无障碍与安全保障</strong></summary>

### 无损 `mpv.conf` 引擎与 `Config Doctor`
- **零写入首次体检与脱敏报告（Config Doctor）**：只读检查本机 `mpv` 配置目录、已装脚本、外部 CLI 依赖（`systemDeps`）及真实 `mpv` 能力（`--list-options` / `--vo=help` / `--hwdec=help` / `--audio-device=help`，按 `(mpvBin, mtime, size)` 缓存）。可在 Studio 网页内一键复制脱敏诊断报告（或在终端运行 `mpvhub doctor --redact`），自动隐藏家目录路径与用户名以便安全贴入 Issue。
- **无损 `[default]` 锚点与自定义着色器保留**：在用户 `mpv.conf` 中仅挂载一行带 `[default]` 作用域复位头的 `include="~~/.mpvhub/managed.mpv.conf"` 锚点，避免用户 Profile 吞噬托管配置；跨层级完整保留注释、空行、自定义 Profile、手写条件/无条件着色器、`uosc` `#menu:` 标注、UTF-8 BOM、CRLF 及 Dotfiles 符号链接（GNU Stow / Nix / chezmoi）。
- **CAS 乐观锁 + 真实 `mpv` Dry-run + 30 份快照**：采用 JS 安全毫秒修订号 + SHA-256 防止并发覆盖，写盘前在隔离临时目录中调用真实 `mpv` 校验配置，并保留 30 份原子回滚快照。
- **双模式热预览**：附着运行中的 `mpv` 窗口时仅修改受 `PropertyGuard` 保护的可热改属性（取消即原子还原）；需重启生效的参数可拉起独立沙盒预览窗口。
- **统一 `input.conf` 引擎与 `slang`/`alang` 语言预设**：逐字节保留原有注释、`uosc` `#!`/`#menu:` 标注及只读 `# >>> mpvhub-managed` 托管锚点块，并在文件末尾追加用户覆盖项；落盘前执行真实 `mpv` 语法 Dry-run（原有未改动报错自动降级为 `[pre-existing]` 警告）；对涉及外部命令执行的高风险按键强制触发 `HTTP 422` 显式确认门禁且绝不通过 IPC 实时推送；仅向使用默认配置的运行中窗口安全热推 `default` 分区绑定（自动跳过自定义 `--input-conf` 窗口），并提供实时 `input-bindings` 检查器与限定 `input.conf` 的快照回滚。音轨/字幕提供 6 套 BCP-47 + 字幕组标签预设、服务端合法性校验与一键还原默认。

### Ed25519 签名市场与供应链安全
- **分离式防回滚 / 防冻结签名**：内置官方 Ed25519 公钥（`official-2026`）、分离签发的 `index.v1.sig.json`（域前缀 `mpvhub-index-v1\n`）、多公钥轮换、流式 `<= 16 MiB` 抗 Gzip 炸弹解压、本地单调递增 `maxSerial` 硬校验、90 天 `expiresAt` 防冻结提醒、零信任本地签验缓存、镜像/代理回退及可选第三方 Tap 源（TOFU 公钥锁定）。
- **确定性打包、静态能力审计与全量溯源**：`mpvhub-regtool` 可生成字节级一致的 `.tar.gz` 包，在打包与安装阶段自动审计 5 类能力标识（`native-binary`、`subprocess`、`network`、`fs-write`、`dynamic-code`），并为全部 32 款包记录完整 `provenance`（`sourceRepo` / `sourceCommit` / `builtBy`）。解压时严格拦截 Zip-Slip 与软硬链接。
- **虚拟槽位、`osOverrides`、3 平台热键门禁与单所有权**：通过 `provides: ["slot:*"]` 自动将互斥旧脚本安全移入 `~~/.mpvhub/disabled/` 并保留用户 `script-opts`；支持按系统 `osOverrides`，拒绝静默覆盖未托管文件，通过逐文件 SHA-256 保护用户魔改，并对全部包与配方执行 3 平台双轨热键零冲突校验。
- **5 阶段 GLSL 着色器管线、`shaderPresets` 与 L1/L2/L3 渐进表单**：按确定性顺序串联着色器（`pre-scale` -> `chroma-upscale` -> `luma-upscale` -> `post-scale` -> `sharpen`）并支持多档预设与关闭切换（`shaderPresets`）；支持 L1 静态 Lua/MuJS `read_options` 扫描、L2 声明式 `optionsSchema`（含只写 `0600` 密钥与 `l10n`）与 L3 `ext-v1` 运行时扩展（由 `mpvhub ext-serve` 托管）。
- **实时语言透传、`script-opts` IPC 热推与托管改键**：通过 `user-data/mpvhub-locale` 向在线 `mpv` 窗口实时同步语言，经 IPC 热推非密钥 `script-opts` 更新，将按插件按键覆盖（含 `mode: "hold"`）隔离保存在 `~~/.mpvhub/keybindings.json`，并支持非破坏性的 `recipe.scriptOptsDefaults`。

### 双安全平面、无障碍与核心中立性
- **Admin 控制面（`127.0.0.1:<port>`）**：严格 `Host` 校验（防 DNS Rebinding）、一次性 30 秒 `#token=` 引导换取 `HttpOnly` Cookie、`X-CSRF-Token` 双重校验、零 CORS、严格 CSP 及可选空闲自动退出。
- **Opt-in Companion 手机副屏（独立 LAN 端口）**：物理隔离的 `ServeMux`（全部管理/写盘/安装路由均返回 `404`）、纯 Go 内联 SVG 二维码 + 60 秒 6 位配对码（失败 5 次即作废）、紧凑双行移动端多窗口切换栏、实时进度条与音量控制、本地化着色器预设热切，以及 3 正交数据驱动 L3 扩展原语（`controls` / `browser` / `feed`）+ 可选 SSE 事件流（*局域网明文 HTTP，请仅在受信任家庭 Wi-Fi 开启，详见 [SECURITY.zh-CN.md](SECURITY.zh-CN.md)*）。
- **WCAG 2.1 AA WebUI 无障碍**：在 Studio 与 Companion 全界面提供完整 ARIA 地标、实时状态播报、标签页与弹窗键盘焦点导航，以及高对比度浅色/深色主题。
- **100% 插件中立内核**：由 `TestMPVHubPurityGate` 强制保障；零外部 Go 依赖（`CGO_ENABLED=0` 纯标准库）；内嵌 Preact WebUI 全量约 `103 KiB` gzip、手机副屏约 `30 KiB`（CI 预算分别 `<= 150 KiB` / `<= 40 KiB`）。

</details>

<details>
<summary><strong>CLI 命令行参考</strong></summary>

在 Windows 终端中请使用 `mpvhub.com`（若 `mpvhub.com` 已加入 `PATH` 也可直接输入 `mpvhub`）；在 Linux 与 macOS 上直接运行 `mpvhub`：

```bash
# 将 mpvhub 接入 mpv（写入内嵌 mpvhub.lua 与绝对路径；--no-key 零热键占用）
mpvhub init [--mpv-config-dir=<dir>] [--bind-key="Ctrl+,"] [--no-key]

# 启动或停止可视化 Studio 控制中心（默认单实例并自动打开浏览器）
mpvhub studio [--mpv-config-dir=<dir>] [--no-browser] [--no-idle-exit]
mpvhub stop

# 独立启动局域网手机副屏 Companion
mpvhub companion [--lan=true] [--addr=0.0.0.0:18765]

# 零写入配置与依赖体检（--redact 自动脱敏家目录路径与用户名）
mpvhub doctor [--mpv-config-dir=<dir>] [--json] [--redact]

# 包管理、一键升级与 2 KiB 配方分享码
mpvhub list [--mpv-config-dir=<dir>] [--json]
mpvhub install [--recipe=mpvhub-essentials] [--share-code=mpvhub1:...] [namespace/slug ...]
mpvhub install --local [--artifact-meta=pack.json] [--mpv-config-dir=<dir>] <manifest.yaml|json> <archive.tar.gz|zip>
mpvhub upgrade [--mpv-config-dir=<dir>] [--tap=official]
mpvhub share export [--mpv-config-dir=<dir>] [--name="My Setup"]
mpvhub share decode <mpvhub1:...>
mpvhub enable <namespace/slug>
mpvhub disable <namespace/slug>
mpvhub remove <namespace/slug>

# L3 扩展托管器、ext-v1 契约校验与包工具链
mpvhub ext-serve --mpv-pid=<pid> [--mpv-socket=<ipc>] -- <command> [args...]
mpvhub ext-check [--runtime-dir=<dir>] [--json] [windowId|pluginId]
mpvhub-regtool lint --draft <manifest.yaml|pkg-dir>
mpvhub-regtool pack --src <dir> --out <pkg.tar.gz> [--exclude="tests/*"]
mpvhub-regtool scan <pkg-dir|archive.tar.gz>

# 版本与运行时目录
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
│   ├── mpvhub/             # 主程序（Studio / Companion / Doctor / ext-serve / CLI 包管理）
│   └── mpvhub-regtool/     # 确定性打包、静态风险扫描与 Ed25519 索引签名工具
├── internal/studio/        # 100% 插件中立的 Admin + Companion HTTP/SSE 服务端
├── pkg/                    # 核心标准库包（mpvenv、mpvconf、inputconf、mpvipc、mpvguard、registry、runtimehub、websec 等）
├── lua/mpvhub.lua          # 轻量零抢键 mpv 桥接脚本（含 Flatpak 宿主机桥接）
├── webui/                  # Preact + TypeScript 双入口前端与 Go embed 封装
├── registry/               # JSON Schema、校验与构建脚本、32 份清单与 7 套开箱配方
├── packaging/homebrew/     # Homebrew Formula 模板（供后续 Tap 使用）
├── docs/                   # 插件开发指南、ext-v1 / mpv-pkg 协议规范、发布 Runbook、JSON Schema 与截图
├── examples/               # 零依赖 Python ext-v1 参考扩展
├── scripts/                # 原版 mpv 端到端集成测试套件
└── plugins/                # 12 款独立官方第一方插件（各自含独立 README 与许可证）
```

### 从源码构建

前置条件：**Go 1.26+**（零外部 Go 依赖）、**Node.js 20+**（可选，仅构建完整内嵌 WebUI 时需要）、**原版 `mpv >= 0.37`**。官方注册表 Ed25519 验证公钥已默认内置。

```bash
# 1. 构建内嵌 Preact WebUI（输出至 webui/dist/）
cd webui && npm ci && npm run build && cd ..

# 2. 编译带内嵌 WebUI 的 mpvhub（省略 `-tags embed_webui` 可纯 Go 回退编译）
CGO_ENABLED=0 go build -trimpath -tags embed_webui -ldflags="-s -w" -o mpvhub ./cmd/mpvhub

# 3. （可选）编译 Windows 控制台 CLI 入口（mpvhub.com）
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -tags "cui_shim embed_webui" -ldflags="-s -w" -o mpvhub.com ./cmd/mpvhub

# 4. （可选）编译注册表打包与签名工具
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o mpvhub-regtool ./cmd/mpvhub-regtool
```

### 验证与测试

```bash
# Go 静态检查、插件中立门禁与竞态测试
go vet -tags embed_webui ./...
go test -count=1 -v -race -tags embed_webui ./...

# 注册表清单、开箱配方与 3 平台双轨热键零冲突门禁
python3 registry/scripts/build-index.py --registry-dir registry --validate-schema --draft --out /tmp/mpvhub-index.json

# 前端类型检查、单元测试与生产构建
cd webui && npm run typecheck && npm run test && npm run build && cd ..

# 原版 mpv 端到端集成、v1.4.0 快捷键/语言预设与插件实机测试（需安装 mpv 与 ffmpeg）
python3 scripts/test-mpv-integration.py
python3 scripts/e2e_inputconf_and_lang.py
python3 scripts/test-v1-plugins-e2e.py
```

</details>

<details>
<summary><strong>插件开发文档与协议规范</strong></summary>

| 文档 / 资产 | 路径 | 说明 |
| --- | --- | --- |
| **插件开发总指南** | [docs/plugin-dev-guide.zh-CN.md](docs/plugin-dev-guide.zh-CN.md) | 渐进式 L1/L2/L3 开发指南、`ext-serve`、IPC 与滤镜约定及 5 步本地验证闭环（`lint` / `pack` / `scan` / `install --local` / `ext-check`） |
| **`ext-v1` 协议规范** | [docs/ext-v1-spec.zh-CN.md](docs/ext-v1-spec.zh-CN.md) | 运行时扩展协议：`ext-serve`、多插件并发、只写三态 `secret`、Companion 3 原语（`controls` / `browser` / `feed`）与可选 SSE |
| **`ext-v1` JSON Schema** | [docs/schemas/ext-v1.schema.json](docs/schemas/ext-v1.schema.json) | 语言无关的 JSON Schema（Draft 2020-12），用于校验与代码生成 |
| **`mpv-pkg` 打包与清单规范** | [docs/mpv-pkg-spec.zh-CN.md](docs/mpv-pkg-spec.zh-CN.md) | `manifest.yaml`、SemVer 2.0.0、虚拟槽位、5 阶段着色器管线、`shaderPresets`、`osOverrides`、`capabilities` 与 `mpvhub-regtool` 参考 |
| **双仓库发布 Runbook** | [docs/release-runbook.zh-CN.md](docs/release-runbook.zh-CN.md) | 权威双仓库版本号同步、`scanner.go` 灰度升级、签名与自动发布流程 |
| **Python 极简 `ext-v1` 示例** | [examples/minimal-ext-py/README.zh-CN.md](examples/minimal-ext-py/README.zh-CN.md) | 零依赖 Python 3 Admin + Companion 双端参考扩展（`example/lyrics-demo`），由 `mpvhub ext-serve` 托管并可直接通过 `mpvhub ext-check` 校验 |

</details>

---

## 安全与赞助支持

- **隐私与安全策略**：`mpvhub` 主程序坚持 **零遥测**，除你主动浏览或安装插件外不发起任何网络请求。可选 `uvu-anime` 在线弹幕中转说明（开源 `cfdanban`、零追踪不落库、可一键关闭）与私密漏洞上报渠道见 [SECURITY.zh-CN.md](SECURITY.zh-CN.md) 与 [plugins/uvu-anime/README.zh-CN.md](plugins/uvu-anime/README.zh-CN.md)。
- 如果 `mpvhub` 让你的 `mpv` 观影体验更省心愉快，欢迎请作者喝杯咖啡，支持项目持续维护：
  - **爱发电（Afdian）**：[afdian.com/a/BeingNoAbility](https://afdian.com/a/BeingNoAbility)
  - **Ko-fi**：[ko-fi.com/beingnoability](https://ko-fi.com/beingnoability)

---

## 开源许可

见 [LICENSE](LICENSE) 与 [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt)。
