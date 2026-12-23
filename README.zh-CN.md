# mpvhub

[English](./README.md) | 简体中文

**面向原版 [mpv](https://mpv.io/) 的温馨可视化配置中心、一键插件市场与手机扫码遥控器。**

有了 `mpvhub`，你不用再手敲 `mpv.conf` 参数，也不用满 GitHub 东拼西凑找脚本和滤镜。它完全不修改原版 `mpv`（支持 Windows / macOS / Linux），只做外挂式管理——以后 `mpv` 怎么升级，你的配置和插件都能一直稳稳“躺赢”。

---

## 为什么用 mpvhub？

- **点点鼠标配好 `mpv`，不再硬啃配置文件**：用滑块和开关调节画质、硬解、音频和字幕，支持安全预览与随时一键撤销；你以前手写的所有注释和个性化配置都会完整保留。
- **一键插件市场 + 7 套开箱即用套装**：直接浏览 **[32 款即点即装的插件、画质着色器与免费字幕字体](https://beingnoability.github.io/mpvhub-registry/)**，也可以一键套用精选场景配方（追番弹幕、家庭影院、外语精听、深夜助眠、笔记本省电等）。
- **手机扫码就能当遥控器**：在同一局域网下用手机扫一下二维码，就能远程切集、调进度、管理书签，或者操作支持副屏的扩展插件。
- **小白友好向导 + 一键体检**：首次打开提供可跳过的 3 步引导（自动找 `mpv`、检查常见坑点、选择简易/专业模式），平时默认清爽的**简易模式**，需要精调时随时切到**专业模式**。
- **零绑定、随时来去自由**：绝不魔改原版 `mpv`，任何插件都可以一键停用或彻底卸载，网页里也能一键安全退出后台进程。

---

## 2 分钟快速上手

1. **下载 `mpvhub`**：前往 [GitHub Releases](https://github.com/BeingNoAbility/mpvhub/releases/latest) 下载对应系统的压缩包（需本机安装原版 **`mpv >= 0.37`**）。
   - **Windows**：解压后直接双击 `mpvhub.exe`，浏览器会自动打开控制面板，全程无黑框命令行窗口。
   - **macOS**：解压后运行 `mpvhub`（也可通过发布页自带的 Homebrew 配方 `mpvhub.rb` 安装免弹窗；若浏览器直接下载，首次执行一次 `xattr -dr com.apple.quarantine /path/to/mpvhub` 即可放行）。
   - **Linux**：解压后运行 `./mpvhub`。
2. **跟着浏览器里的 3 步向导走一遍**（支持 **简体中文 / English** 一键切换，自带 **浅色 / 深色** 柔和主题）。
3. **可选：在 `mpv` 里一键呼出**：在页面里点击「接入 mpv」（或终端运行 `mpvhub init`），之后看片时按 `Ctrl+,` 就能直接呼出 `mpvhub` 控制面板。

> 想先看看市场里都有哪些好东西？直接访问在线 **[mpvhub 插件市场](https://beingnoability.github.io/mpvhub-registry/)**。

---

## 7 套精选开箱配方（全平台一键套用）

全部配方均已验证支持 Linux / macOS / Windows，且内置热键零冲突：

| 精选套装 | 适合场景 | 包含亮点 |
| --- | --- | --- |
| **mpvhub 全能开箱套装** | 日常通用观影 | 现代界面、缩略图预览、观看历史、长按倍速、最小化自动暂停、时间书签 |
| **追番弹幕套装** | 动漫番剧爱好者 | 实时弹幕 + Bangumi 评论、Anime4K 动漫超分、自动跳过 OP/ED、长按倍速、霞鹜文楷清晰字幕字体 |
| **家庭影院 HDR 套装** | 电影与大屏显示 | 高精度画质增强与轻度锐化、超宽屏自动去黑边、高清无衬线/文楷字幕字体 |
| **外语精听跟读套装** | 刷美剧/学外语 | 字幕逐句自动暂停、单句复读、盲听隐藏与定时偷看、时间书签、长按倍速 |
| **深夜窝床助眠套装** | 睡前看剧听剧 | 定时停播 + 末 15 秒平滑淡出音量、深夜防炸耳/人声增强、最小化自动暂停 |
| **笔记本省电套装** | 移动办公与续航优先 | 轻量现代界面、切后台自动暂停、低功耗播放预设 |
| **极简现代套装** | 干净克制不打扰 | 清爽播放器皮肤、进度条缩略图、自动加载同目录播放列表 |

---

## 12 款官方第一方插件

所有第一方插件均独立维护在 [`plugins/`](plugins/README.md) 目录，默认快捷键彼此零冲突，开箱即用：

| 插件 | 专属说明 | 解决什么问题 |
| --- | --- | --- |
| **官方插件总览** | [plugins/README.md](plugins/README.md) | 全部第一方插件索引与说明 |
| **`uvu-anime`** | [plugins/uvu-anime/README.md](plugins/uvu-anime/README.md) | 实时弹幕 + Bangumi 番剧评论与长评浏览，支持手机副屏控制 |
| **`hold-speed`** | [plugins/hold-speed/README.md](plugins/hold-speed/README.md) | 长按临时 2x/3x 倍速快进，松手瞬间恢复原速 |
| **`smart-pause`** | [plugins/smart-pause/README.md](plugins/smart-pause/README.md) | 窗口最小化自动暂停、切回自动续播（纯听歌时不误打断） |
| **`stream-reload`** | [plugins/stream-reload/README.md](plugins/stream-reload/README.md) | NAS / WebDAV / 在线流卡顿断流后自动退避重连，并回到原进度继续播 |
| **`auto-crop`** | [plugins/auto-crop/README.md](plugins/auto-crop/README.md) | 21:9 电影上下黑边一键自动检测裁剪，支持无损还原 |
| **`night-audio`** | [plugins/night-audio/README.md](plugins/night-audio/README.md) | 深夜护耳响度平衡（防突然炸耳）与清晰人声增强三档切换 |
| **`sleep-timer`** | [plugins/sleep-timer/README.md](plugins/sleep-timer/README.md) | 睡前倒计时 / 播完本集自动停播，结束前 15 秒平滑淡出音量且不强关电脑 |
| **`sub-pause`** | [plugins/sub-pause/README.md](plugins/sub-pause/README.md) | 外语精听学习助手：字幕逐句暂停、单句复读、盲听隐藏字幕与定时偷看 |
| **`chapter-skip`** | [plugins/chapter-skip/README.md](plugins/chapter-skip/README.md) | 自动跳过片头 OP、片尾 ED 与赞助章节，支持一键撤销回到跳过点 |
| **`sharpen-lite`** | [plugins/sharpen-lite/README.md](plugins/sharpen-lite/README.md) | 轻量画面锐化着色器，让清晰度更通透 |
| **`file-remote`** | [plugins/file-remote/README.md](plugins/file-remote/README.md) | 用手机直接浏览本地影视目录并远程点播 |
| **`bookmarks`** | [plugins/bookmarks/README.md](plugins/bookmarks/README.md) | 记录精彩时间点书签、循环精彩片段，电脑与手机副屏同步可用 |

> 社区精选插件、GLSL 着色器与免费可商用（SIL OFL-1.1）字幕字体包由官方注册表仓库 **[BeingNoAbility/mpvhub-registry](https://github.com/BeingNoAbility/mpvhub-registry)** 统一校验分发。

---

## 技术细节（默认折叠，按需展开）

<details>
<summary><strong>技术架构与安全保障</strong></summary>

### 无损 `mpv.conf` 引擎与 `Config Doctor`
- **首次零写入体检（Config Doctor）**：只读扫描配置目录、已装脚本、外部 CLI 依赖（`systemDeps`）及真实 `mpv` 动态自省能力（按 `(mpvBin, mtime, size)` 缓存解析 `--list-options` / `--vo=help` / `--hwdec=help` / `--audio-device=help`），所有修复均经 Diff + Dry-run 确认后落盘。
- **防 Profile 吞噬锚点 + 无损保真**：在用户 `mpv.conf` 仅挂载带 `[default]` 作用域复位头的 `include="~~/.mpvhub/managed.mpv.conf"` 锚点；保留注释、空行、手写 Profile、`uosc` `#menu:` 语法、UTF-8 BOM、CRLF 及 Dotfiles 符号链接（兼容 GNU Stow / Nix / chezmoi）。
- **CAS 乐观锁 + 真实 `mpv` Dry-run + 30 份事务快照**：写前校验文件修订号防并发覆盖，落盘前在隔离临时目录执行真实 `mpv` 配置校验并解析日志错误，提交前自动保留 30 份原子回滚快照。
- **双模式热预览**：附着已有 `mpv` 窗口仅开放受 `PropertyGuard` 保护的可热改属性（取消即原子恢复，绝不强杀主播放器）；需重启参数可一键拉起独立沙盒预览实例。

### Ed25519 签名插件市场与供应链安全
- **分离式防回滚 / 防冻结签名**：索引与 `index.v1.sig.json` 分离签发（域分离前缀 `mpvhub-index-v1\n`），支持多公钥轮换、流式 `<= 16 MiB` 抗 Gzip 炸弹解压、本地 `maxSerial` 防回滚硬拒绝、90 天 `expiresAt` 防冻结告警、零信任本地签验缓存（15 分钟软 TTL + 已装插件 `CacheOnly` 0ms 离线快路径）、代理/镜像源回退与第三方 Tap 源（TOFU 公钥锁定）。
- **确定性打包与静态风险扫描**：内置零依赖工具 `mpvhub-regtool`，两次打包 `.tar.gz` 字节级 SHA-256 一致；客户端与工具链共用同一静态风险扫描器，解压强拦截 Zip-Slip 与软硬链接。
- **虚拟槽位互斥与单所有权事务**：通过 `provides: ["slot:*"]` 自动将互斥旧脚本移入 `~~/.mpvhub/disabled/` 并保留用户 `script-opts`；单文件单一所有权拒绝静默覆盖未纳管磁盘文件，卸载/升级逐文件 SHA-256 魔改保护。
- **5 阶段着色器管线与 L1/L2/L3 渐进配置表单**：支持 `pre-scale` → `chroma-upscale` → `luma-upscale` → `post-scale` → `sharpen` 确定性排序、L1 非执行 Lua/MuJS 静态扫描、L2 声明式 `optionsSchema`（含写只 `0600` 密钥、多语言 `l10n` 与 `options[].l10n`）与 L3 `ext-v1` 运行时扩展协议。
- **实时语言透传、`script-opts` 热推与托管改键**：通过 `user-data/mpvhub-locale` 向在线 `mpv` 窗口实时同步界面语言，经 IPC 热推非密钥 `script-opts` 变更，将按插件热键覆盖（含 `mode: "hold"`）独立保存于 `~~/.mpvhub/keybindings.json`，并支持配方级 `recipe.scriptOptsDefaults` 非破坏预设。

### 双安全平面与核心中立性
- **Admin 控制面（`127.0.0.1:<port>`）**：严格 `Host` 防 DNS Rebinding、一次性 30 秒 `#token=` 引导交换 `HttpOnly` Cookie、`X-CSRF-Token` 双重校验、零 CORS、严格 CSP 及可选空闲自动退出。
- **Opt-in Companion 手机副屏（独立 LAN 端口）**：物理独立 `ServeMux`（任意管理/写盘/安装路由返回 `404`）、纯 Go 内联 SVG 二维码 + 60 秒 6 位配对码（全局失败 5 次即作废）、多窗口切换与纯数据驱动扩展视图。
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

# 零写入配置体检（含已装包外部 CLI 依赖 systemDeps 检测）
mpvhub doctor [--mpv-config-dir=<dir>] [--json]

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

# 运行期 ext-v1 契约自检与包清单检查
mpvhub ext-check [--runtime-dir=<dir>] [--json] [windowId|pluginId]
mpvhub-regtool lint --draft <manifest.yaml|pkg-dir>
mpvhub-regtool pack --src <dir> --out <pkg.tar.gz> [--exclude="tests/*"]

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
│   ├── mpvhub/             # mpvhub 主程序（WebUI Studio / Companion / Doctor / CLI 包管理）
│   └── mpvhub-regtool/     # 确定性可复现打包 + 静态风险扫描 + Ed25519 索引签名工具
├── internal/studio/        # 100% 中立的 Admin + Companion 控制面服务端
├── pkg/                    # 100% 中立基础库（mpvenv / mpvconf / mpvipc / mpvguard / registry / runtimehub / websec 等）
├── lua/mpvhub.lua          # 纯净无抢键 mpv 桥接脚本
├── webui/                  # Preact + TypeScript 双入口前端与 Go embed 封装
├── registry/               # 签名市场 Schema、编译与冲突门禁脚本、32 款生态清单与 7 套开箱配方
├── packaging/homebrew/     # Homebrew Formula 模板（mpvhub.rb）
├── docs/                   # 插件开发指南、ext-v1 / mpv-pkg 协议规范与 JSON Schema
├── examples/               # 零依赖极简 ext-v1 扩展参考示例
├── scripts/                # 原版 mpv 端到端集成测试
└── plugins/                # 12 款第一方独立插件目录（各自含独立 README 与许可证）
```

### 从源码构建

前置条件：**Go 1.22+**（零外部 Go 依赖）、**Node.js 20+**（仅构建内嵌 WebUI 时需要；无 Node 也可纯 Go 退化编译）、**原版 `mpv >= 0.37`**。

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
| **插件开发总指南** | [docs/plugin-dev-guide.md](docs/plugin-dev-guide.md) | L1/L2/L3 渐进接入指南、IPC 与滤镜命名约定及 4 步本地调试闭环 |
| **`ext-v1` 协议规范** | [docs/ext-v1-spec.md](docs/ext-v1-spec.md) | 运行时扩展协议：多插件并发、写只三态 `secret`、非 JSON 写盘与 Companion 原语 |
| **`ext-v1` JSON Schema** | [docs/schemas/ext-v1.schema.json](docs/schemas/ext-v1.schema.json) | 语言无关 JSON Schema（Draft 2020-12），供任意语言校验与代码生成 |
| **`mpv-pkg` 打包与清单规范** | [docs/mpv-pkg-spec.md](docs/mpv-pkg-spec.md) | `manifest.yaml`、SemVer 2.0.0、虚拟槽位词表、5 阶段着色器管线与 `mpvhub-regtool` 参考 |
| **Python 极简 `ext-v1` 示例** | [examples/minimal-ext-py/](examples/minimal-ext-py/) | `<100` 行零外部依赖可运行示例，可直接通过 `mpvhub ext-check` 验证 |

</details>

---

## 赞助支持

如果 `mpvhub` 让你的观影体验更省心愉快，欢迎请作者喝杯咖啡，支持项目持续维护与迭代：

- **爱发电（Afdian）**：[afdian.com/a/BeingNoAbility](https://afdian.com/a/BeingNoAbility)
- **Ko-fi**：[ko-fi.com/beingnoability](https://ko-fi.com/beingnoability)

---

## 开源许可

见 [LICENSE](LICENSE) 与 [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt)。
