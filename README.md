# mpvhub

**mpvhub** 是一个面向原版上游 **`mpv >= 0.37`**（Linux / macOS / Windows）的**跨平台可视化配置中心、配置体检器（Config Doctor）、Ed25519 签名插件市场与局域网手机副屏控制中心**。

不魔改 `mpv` 二进制、零第三方 Go 依赖（`CGO_ENABLED=0` 纯标准库）、单二进制内嵌超轻量 Preact WebUI，做到真正“躺赢” `mpv` 上游迭代。

---

## 快速上手（Quick Start · 3 步即用）

1. **下载预编译归档**：从 [GitHub Releases](https://github.com/BeingNoAbility/mpvhub/releases) 下载对应平台的 `mpvhub-<tag>-<os>-<arch>.{tar.gz,zip}`。
2. **一键接入 `mpv`（推荐）**：
   - 运行 `mpvhub init`（自动将内嵌的 `mpvhub.lua` 写入 `mpv` 的 `scripts/` 目录，并在 `script-opts/mpvhub.conf` 记录本机 `mpvhub` 绝对路径与可选 `Ctrl+,` 快捷键，解决 Windows/macOS 图形启动 `mpv` 丢失 `PATH` 问题；传 `--no-key` 可保持零按键占用）；
   - **macOS 首次放行**（未公证二进制）：`xattr -dr com.apple.quarantine /path/to/mpvhub`。
3. **启动控制中心**：终端直接执行 `mpvhub studio`（或在 `mpv` 内按 `Ctrl+,`），浏览器自动打开安全控制面板（支持简体中文 / English 模块化切换）→ 运行 **Config Doctor 零写入体检**、可视化调校 `mpv.conf`、导入/导出 2KB 配方分享码或一键安装签名插件。

---

## 插件导航（Plugin Navigation）

`mpvhub` 本体保持 **100% 插件中立**（由编译期 + 源码纯净度门禁 `TestMPVHubPurityGate` 强制保障），所有第一方扩展插件均独立维护在 [`plugins/`](plugins/README.md) 目录下，拥有各自独立的文档、构建入口与测试：

| 插件 | 目录与专属文档 | 说明 |
| --- | --- | --- |
| **插件目录总览** | [plugins/README.md](plugins/README.md) | 全部第一方插件索引与 `ext-v1` 扩展协议接入说明 |
| **`uvu-anime`** | [plugins/uvu-anime/README.md](plugins/uvu-anime/README.md) | L3 (Go+Lua)：弹幕三档无损渲染 + Bangumi 评论/长评 OSD 与手机副屏 4 原语扩展 |
| **`hold-speed`** | [plugins/hold-speed/README.md](plugins/hold-speed/README.md) | L2 (Lua)：长按倍速 2x/3x 快进、松手瞬回原倍速 |
| **`smart-pause`** | [plugins/smart-pause/README.md](plugins/smart-pause/README.md) | L2 (Lua)：窗口最小化/失焦自动暂停与还原续播（纯音频不打断） |
| **`stream-reload`** | [plugins/stream-reload/README.md](plugins/stream-reload/README.md) | L2 (Lua)：NAS / WebDAV / 网络流断流自动退避重连续播 |
| **`auto-crop`** | [plugins/auto-crop/README.md](plugins/auto-crop/README.md) | L2 (Lua)：超宽屏一键自动检测去黑边与无损还原 |
| **`night-audio`** | [plugins/night-audio/README.md](plugins/night-audio/README.md) | L2 (Lua)：深夜护耳与清晰人声增强（命名滤镜无损挂卸载） |
| **`sleep-timer`** | [plugins/sleep-timer/README.md](plugins/sleep-timer/README.md) | L2 (Lua)：睡前倒计时与播完本集停播，平滑渐弱音量并自动恢复 |
| **`sub-pause`** | [plugins/sub-pause/README.md](plugins/sub-pause/README.md) | L1 (MuJS `.js`)：外语精听学习助手（逐句暂停 + 复读 + 盲听偷看），零 Schema 自动表单 |
| **`chapter-skip`** | [plugins/chapter-skip/README.md](plugins/chapter-skip/README.md) | L2 (Lua)：MKV 章节自动跳过与一键撤销，完整 `optionsSchema`（含 `0600` 密钥） |
| **`sharpen-lite`** | [plugins/sharpen-lite/README.md](plugins/sharpen-lite/README.md) | Shader (GLSL)：轻度画面锐化滤镜，v1 五阶段着色器管线 `sharpen` 排序 |
| **`file-remote`** | [plugins/file-remote/README.md](plugins/file-remote/README.md) | L3 (Python 3+Lua)：手机远程选片浏览器，非 JSON `.conf` 保注释落盘与 N 级目录浏览 |
| **`bookmarks`** | [plugins/bookmarks/README.md](plugins/bookmarks/README.md) | L3 (Go+Lua)：时间书签与片段循环，写只 `0600` 密钥与副屏 `controls` 全控件 |

> 社区精选插件、GLSL 画质着色器、OFL-1.1 字幕字体包与 7 套开箱配方由官方注册表仓库 [BeingNoAbility/mpvhub-registry](https://github.com/BeingNoAbility/mpvhub-registry) 统一验签分发（32 款 100% 即装即用资产 + 7 套跨平台精选套装）。

---

## 插件开发与规范文档（v1 冻结版）

| 文档 / 资产 | 路径 | 说明 |
| --- | --- | --- |
| **插件开发总指南** | [docs/plugin-dev-guide.md](docs/plugin-dev-guide.md) | L1/L2/L3 渐进接入指南、跨平台 IPC 约定与 4 步本地调试闭环 |
| **`ext-v1` 协议规范** | [docs/ext-v1-spec.md](docs/ext-v1-spec.md) | 冻结运行时扩展协议：多插件并发、固定规范路由、写只三态 `secret`、非 JSON 写盘与 Companion 4 原语 |
| **`ext-v1` JSON Schema** | [docs/schemas/ext-v1.schema.json](docs/schemas/ext-v1.schema.json) | 语言无关 JSON Schema（Draft 2020-12），供任意语言校验与代码生成 |
| **`mpv-pkg` 打包与清单规范** | [docs/mpv-pkg-spec.md](docs/mpv-pkg-spec.md) | `manifest.yaml`、SemVer 2.0.0、虚拟槽位词表、5 阶段着色器管线与 `mpvhub-regtool` 参考 |
| **Python 极简 `ext-v1` 示例** | [examples/minimal-ext-py/](examples/minimal-ext-py/) | `<100` 行零外部依赖可运行示例，可直接通过 `mpvhub ext-check` 验证 |

---

## 核心特性

### 1. 无损 `mpv.conf` 可视化配置与 `Config Doctor`
- **首次零写入体检（Config Doctor）**：只读扫描本地配置目录、已安装脚本与 `mpv` 动态自省能力，输出 `Error / Warning / Info` 三级诊断，支持持久化忽略项；一键修复统一进入 Diff + Dry-run 抽屉确认后再落盘。
- **动态能力自省**：按 `(mpvBin, mtime, size)` 缓存解析真实 `mpv --list-options` / `--vo=help` / `--hwdec=help` / `--audio-device=help`，与中英文高频知识库合并并标注三态来源（`默认` / `用户手写` / `mpvhub 托管`）。
- **防 Profile 吞噬锚点 + 无损保真**：在用户 `mpv.conf` 仅挂载带 `[default]` 作用域复位头的 `include="~~/.mpvhub/managed.mpv.conf"` 锚点；保留锚点外所有注释、空行、手写 Profile、`uosc` `#menu:` 语法、UTF-8 BOM、CRLF 及 Dotfiles 符号链接（兼容 GNU Stow / Nix / chezmoi）。
- **CAS 乐观锁 + 真实 `mpv` Dry-run + 30 份事务快照**：写前校验文件修订号防并发覆盖，落盘前在隔离临时目录执行真实 `mpv` 配置校验并解析日志错误，提交前自动建立快照支持一键原子回滚。
- **双模式热预览**：附着外部已打开的 `mpv` 窗口仅开放受 `PropertyGuard` 保护的可热改属性（取消即原子恢复，绝不强杀主播放器）；需重启参数可一键拉起独立沙盒预览实例，顶部展示 3 指标遥测状态灯。

### 2. 防回滚 / 防冻结 Ed25519 签名插件市场
- **分离式防回滚/防冻结签名**：索引与 `index.v1.sig.json` 分离签发（域分离前缀 `mpvhub-index-v1\n`），支持多公钥平滑轮换、流式 `<= 16 MiB` 抗 Gzip 炸弹解压、本地 `maxSerial` 防回滚硬拒绝、`expiresAt` 防冻结告警、官方镜像回退与第三方 Tap 源（TOFU 公钥锁定或显式允许未签名）。
- **可复现打包与静态风险扫描**：内置零依赖打包签名器 `cmd/mpvhub-regtool`，两次打包 `.tar.gz` 字节级 SHA-256 一致；客户端与工具链共用同一静态风险扫描器（识别子进程/网络调用与原生二进制），解压强拦截 Zip-Slip 与软硬链接。
- **虚拟槽位互斥与单所有权事务**：支持 `provides: ["slot:*"]` 互斥自动停用（移入 `~~/.mpvhub/disabled/` 并保留用户 `script-opts`）、单文件单一所有权（拒绝静默覆盖未纳管磁盘文件）、卸载/升级逐文件 SHA-256 魔改保护、声明式重算 `managed.mpv.conf` 与 `~~/shaders/` 静态存在性校验。
- **L1 / L2 / L3 渐进式配置表单**：支持 `script-opts/*.conf` 模板 + 非执行 Lua `read_options` 静态扫描（L1）、Manifest Schema 合并（L2）以及通用本地 RPC 扩展面板（L3 `ext-v1`）。

### 3. 双安全平面与物理隔离手机副屏
- **Admin 控制面（`127.0.0.1:<port>`）**：严格 `Host` 防 DNS Rebinding、一次性 30 秒 `#token=` 引导交换 `HttpOnly` Cookie、`X-CSRF-Token` 双重校验、零 CORS 与严格 CSP、无活跃连接自动空闲退出。
- **Opt-in Companion 手机副屏（独立 LAN 端口）**：物理独立 `ServeMux`（任意管理/写盘/安装路由返回 `404`）、纯 Go 内联 SVG 二维码 + 60 秒 6 位配对码（全局失败 5 次即作废）、支持多窗口切换、通用播控与纯数据驱动的扩展插件视图。

---

## 目录结构

```text
.
├── go.mod                  # 根 Go 模块（github.com/BeingNoAbility/mpvhub，0 外部依赖）
├── cmd/
│   ├── mpvhub/             # mpvhub 主程序（WebUI Studio / Companion / Doctor / CLI 包管理）
│   └── mpvhub-regtool/     # 确定性可复现打包 + 静态风险扫描 + Ed25519 索引签名工具
├── internal/studio/        # 100% 中立的 Admin + Companion 控制面服务端
├── pkg/                    # 100% 中立基础库（mpvenv / mpvconf / mpvipc / mpvguard / registry / runtimehub / websec / ssehub / singleinst / browser / qrcode / watchdog）
├── lua/mpvhub.lua          # 纯净无抢键 mpv 桥接脚本
├── webui/                  # Preact + TypeScript 双入口前端与 Go embed 封装
├── registry/               # 签名市场 Schema、编译脚本、31 款生态清单与 5 套开箱配方
├── docs/                   # 冻结 v1 插件开发指南、ext-v1 协议规范、mpv-pkg 规范与 JSON Schema
├── examples/               # 零依赖极简 ext-v1 扩展参考示例
├── scripts/                # 原版 mpv 端到端集成测试
└── plugins/                # 第一方独立插件目录（12 款官方插件，各自含独立 README 与源码）
    ├── README.md
    ├── uvu-anime/
    ├── hold-speed/
    ├── smart-pause/
    ├── stream-reload/
    ├── auto-crop/
    ├── night-audio/
    ├── sleep-timer/
    ├── sub-pause/
    ├── chapter-skip/
    ├── sharpen-lite/
    ├── file-remote/
    └── bookmarks/
```

---

## 构建与安装

### 前置条件
- **Go 1.22+**（零外部 Go 依赖，纯标准库）
- **Node.js 20+**（仅构建生产内嵌 WebUI 时需要；无 Node 也可纯 Go 退化编译）
- **原版 `mpv >= 0.37`**

### 1. 构建带内嵌 WebUI 的生产二进制

```bash
# 构建前端资源（输出至 webui/dist/）
cd webui && npm ci && npm run build && cd ..

# 编译 mpvhub 主程序（内嵌完整 Preact WebUI）
CGO_ENABLED=0 go build -trimpath -tags embed_webui -ldflags="-s -w" -o mpvhub ./cmd/mpvhub

# （可选）编译注册表打包签名工具
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o mpvhub-regtool ./cmd/mpvhub-regtool
```

> 无 Node 环境可直接纯 Go 编译（自动回退内建最小引导页）：
> ```bash
> CGO_ENABLED=0 go build -trimpath -o mpvhub ./cmd/mpvhub
> ```

### 2. 安装可选 `mpv` 桥接脚本

将 [`lua/mpvhub.lua`](lua/mpvhub.lua) 放入你的 `mpv` `scripts/` 目录（默认零快捷键占用，不抢任何原版按键），并在 `input.conf` 按需绑定：

```ini
Ctrl+, script-message mpvhub-open
```

---

## CLI 用法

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

---

## 验证与测试

```bash
# 1. Go 静态检查、编译期/源码中立门禁与全量竞态测试
go vet ./...
go test -count=1 -v -race ./...

# 2. 注册表分片 YAML Schema 校验
python3 registry/scripts/build-index.py --registry-dir registry --validate-schema --draft --out /tmp/mpvhub-index.json

# 3. 前端类型检查与生产构建
cd webui && npm run typecheck && npm run build && cd ..

# 4. 原版 mpv 端到端集成测试（需本机安装 mpv 与 ffmpeg）
python3 scripts/test-mpv-integration.py
```

---

## License

见 [LICENSE](LICENSE) 与 [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt)。
