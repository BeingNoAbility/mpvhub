# mpvhub 插件开发指南

> 本文档面向所有为原版 **`mpv >= 0.37`**（Linux / macOS / Windows）编写 Lua/JS 脚本、GLSL 着色器、字体包或独立进程扩展（Go / Python / Rust / Node.js 等）的开发者。
>
> 完整规范与权威 JSON Schema：
> - [`mpv-pkg` 打包、清单与生态治理规范](mpv-pkg-spec.md) · [`mpv-pkg.schema.json`](../registry/schema/mpv-pkg.schema.json) · [`recipe.schema.json`](../registry/schema/recipe.schema.json)
> - [`ext-v1` 运行时扩展协议规范](ext-v1-spec.md) · [`ext-v1.schema.json`](schemas/ext-v1.schema.json)
> - [~160 行零依赖 Python `ext-serve` 完整双端示例（最小单端仅 ~45 行）](../examples/minimal-ext-py/) · [第一方 Go 参考实现 `uvu-anime`](../plugins/uvu-anime/)

---

## 1. 架构铁律：为什么选择 mpvhub 生态？

1. **绝不魔改 `mpv` 二进制**：全部能力通过原版 `mpv` 的 `scripts/`、`shaders/`、`script-opts/`、JSON IPC 与 `include` 锚点实现，躺赢上游 `mpv` 更新。
2. **去中心化与可脱离运行**：即便用户卸载 `mpvhub`，已安装脚本与扩展的核心播放功能仍可在原版 `mpv` 中独立运行；L3 跨语言扩展可选用 **`mpvhub ext-serve`** 一键托管全平台生命周期，未找到 `mpvhub` 时自动无头降级。
3. **单窗口多插件并发共存**：单窗口支持任意数量 L1/L2 脚本与 L3 扩展，按 `mpvPid` 聚合、按 `(windowId, pluginId)` + `X-Mpvhub-Plugin-Id` 精确路由，互不抢占 IPC 或端口。
4. **插件零写盘 + 诚实安全边界**：L3 扩展永不直接写盘，由 Studio 统一经 `validate -> renderedText`、CAS、快照与 `0600` 兜底落盘；包能力声明由静态扫描器自动审计产出并直白披露「mpv 脚本以当前用户权限无沙箱运行」。

---

## 2. 渐进式三级接入模型（L1 / L2 / L3）

| 层级 | 适用插件 | 你需要做的事 | 用户获得的体验 |
| --- | --- | --- | --- |
| **L1（零改动即接入）** | 上游 Lua/JS 脚本、GLSL 着色器、字体包 | 零代码改动！按目录白名单打包 + 1 份极简 `manifest.yaml`（仅填 `id`、无需手填 `namespace`/`slug`/`riskBadges`） | 一键安装/停用/卸载、5 阶段着色器管线（含多档 `shaderPresets` + `off` 旁路）、静态扫描 `read_options` 自动生成配置表单 |
| **L2（精细化双语表单与热键）** | 需要双语标签、分组、范围滑块、热键录制或密钥保护的脚本 | 在 `manifest.yaml` 补充扁平 `optionsSchema`（9 种统一 `FieldSpec`）+ 可选 `optionGroups`、`inputBindings` 与 `osOverrides` | 与 L3 完全一致的声明序双语表单、`secret` 写只脱敏 + `0600` 落盘、三平台全局热键冲突保护、`script-opts` 免重启热推 |
| **L3（`ext-v1` 动态扩展）** | 带本地守护进程/服务的高级插件（媒体库、字幕检索、歌词、弹幕、笔记、远控等） | 借助 `mpvhub ext-serve` 最小单端仅需 ~45 行纯 HTTP/JSON（完整双端示例约 160 行，或 Go/Rust 原生直连），在 `GET /ext/v1/health` 声明 `extensions[]` 并实现所需端点 | Studio 专属实时调参面板（共享同一 `FormRenderer`，80ms 滑块零抖动）+ 手机副屏 3 正交原语（`controls`/`browser`/`feed`）+ 可选合流 SSE 实时推送 |

---

## 3. 跨平台 `mpv` 集成与运行期约定

### 3.1 唯一 `input-ipc-server` 命名与复用
启动时**必须优先读取并复用**已存在的 `mp.get_property("input-ipc-server")`（经 `expand-path` 展开）；仅当为空时才按规范设置：
- **Linux / macOS**：`<runtimeDir>/m-<mpvPid>.sock`
- **Windows**：`\\.\pipe\mpvhub-<mpvPid>`

### 3.2 `mpvhub` 二进制发现与 `ext-serve` 极简拉起（推荐所有非 Go L3 插件）
跨语言 L3 扩展无需手写 Windows Named Pipe 看门狗、Job Object 回收或 `0600` 注册逻辑——直接通过 Lua 桥拉起 `mpvhub ext-serve`：
1. **二进制查找顺序**：`MPVHUB_BIN` 环境变量 → `~~/.mpvhub/host.json` 中的 `mpvhubBin` → `PATH` 中的 `mpvhub`（解决 Windows 双击运行不在 `PATH` 的问题）。
2. **命中时**：使用 `detach = true` 异步启动 `mpvhub ext-serve --mpv-pid <pid> --mpv-socket <sock> --mpv-config-dir <dir> -- <your-cmd> [args...]`（避免 `mpv` 退出时 `SIGKILL` 强杀导致跳过有序反注册；由 `ext-serve` 监听 IPC EOF 与父进程存活并在三平台彻底回收子进程树）。
3. **未命中时（脱离 `mpvhub` 降级）**：直接异步拉起 `<your-cmd>` 并在 `mp.register_event("shutdown", ...)` 中调用 `mp.abort_async_command` 清理；子进程见环境变量 `MPVHUB_EXT_READY_FILE` 为空即以无头模式运行核心播放能力。
4. **子进程仅需 3 步**（完整示例见 [`examples/minimal-ext-py/ext_demo.py`](../examples/minimal-ext-py/ext_demo.py)）：
   - 绑定 `127.0.0.1:0`，将 `{"rpcNetwork":"tcp","rpcAddr":"127.0.0.1:<port>"}` 原子写入 `MPVHUB_EXT_READY_FILE`；
   - 严格 fail-closed 校验 `Authorization: Bearer $MPVHUB_EXT_SECRET`（恒定时间比较，严禁在密钥为空时放行），在 `GET /ext/v1/health` 回显 `MPVHUB_INSTANCE_ID` 与 `MPVHUB_STARTED_AT`，读取 `X-Mpvhub-Plugin-Id` 与 `X-Mpvhub-Locale`；
   - 实现 `GET /ext/v1/health`（返回 `ok: true` 与 `extensions[]`）及声明的 Admin / Companion / SSE 端点。

### 3.3 统一语言透传、命名滤镜与 `script-opts` 热推
- **OSD 语言透传**：使用 `mp.get_property_native("user-data/mpvhub-locale")` 与 `mp.observe_property("user-data/mpvhub-locale", "native", fn)`（**务必用 `"native"`**，避免 `"string"` 附带 JSON 双引号）；L3 扩展通过 HTTP 请求头 `X-Mpvhub-Locale` 获取同一 BCP-47 语言标签。
- **动态滤镜防踩踏**：挂载 `vf`/`af` 必须使用命名标签 `@<ns>_<slug>[_<role>]` 配合 `vf add`/`vf remove`，严禁全量 `mp.set_property("vf"/"af", ...)`。
- **热键规范**：第一方与新建脚本一律声明 `inputBindings`（`mode: "press" | "hold"`，长按复合键配 `script-binding <script>/<name>`）；严禁默认抢占 `Ctrl+,`。
- **`script-opts` 实时热推**：向 `options.read_options(opts, name, on_update)` 传入回调即可在 Studio 保存后免重启生效（`secret` 密钥永不经 IPC 推送）。
- **跨版本 `mpv` 注意事项**：`loadfile` 重连请用 2 参 `mp.commandv("loadfile", path, "replace")` 并在 `file-loaded` 回调中恢复 `time-pos`（兼容 `0.37` 与 `0.38+`）；`keep-open=yes` 异常断流重连后显式恢复先前的 `pause` 状态。

---

## 4. 本地开发与验证闭环（5 条命令）

```bash
# 1. 静态校验包清单与目录（自动读取 .mpvhubignore，输出 5 枚举能力审计与 warnings）
mpvhub-regtool lint --draft ./my-plugin

# 2. 单独查看机器自动审计的 5 项能力（native-binary / subprocess / network / fs-write / dynamic-code）
mpvhub-regtool scan ./my-plugin

# 3. 确定性可复现打包并生成 artifact JSON 片段
mpvhub-regtool pack --src ./my-plugin --out dist/my-plugin-1.0.0.tar.gz --os=any --arch=any > dist/pack.json

# 4. 本地真实 mpv 配置目录联调安装（自动复扫 capabilities 并校验 Dry-run）
mpvhub install --local --artifact-meta dist/pack.json my-plugin/manifest.yaml dist/my-plugin-1.0.0.tar.gz

# 5. L3 扩展运行期契约全项自检（鉴权、/health、locale、clientSeq 单调性、currentDiskText 保留、3 原语 Schema）
mpvhub ext-check [--json] your-ns/your-slug
```

---

## 5. 发布到官方市场或第三方 Tap

1. **包清单极简要求**：仅填写唯一 `id: <namespace>/<slug>`（直连上游作者名，禁止 `.`）、合法 SemVer（无 Tag 快照统一 **`0.0.YYYYMMDD[+<shortsha>]`**，硬拒 `0.0.0+...`）、`artifacts[].format` 必填；**不要**填写 `namespace`、`slug`、`riskBadges` 或 `capabilities`。
2. **多档着色器与跨平台适配**：单链着色器写 `shaders[]`，多档画质包（如 `Anime4K`）写 `shaderPresets[]`（可选 1D 高度区间 `when: { minHeight?, maxHeight? }`）；平台差异化依赖、配置与热键通过 `osOverrides.<linux|darwin|windows>` 声明。
3. **官方 PR 与自建 Tap**：向 `mpvhub-registry` 提交 PR 后，CI 自动运行 Schema 校验、Go `regtool lint/scan`、三平台热键零冲突门禁、自动填充 `capabilities` 与 `provenance` 溯源并 Ed25519 签发 `index.v1.json`。自建 Tap 使用 `mpvhub-regtool keygen` + `build-index` 签发静态站点即可。
