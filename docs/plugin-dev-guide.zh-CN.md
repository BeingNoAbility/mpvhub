[English](plugin-dev-guide.md) | 简体中文

# mpvhub 插件开发指南

> 本文档面向为原版 **`mpv >= 0.37`**（Linux / macOS / Windows）编写 GLSL 着色器、字体包、Lua/MuJS 脚本或独立进程扩展（Go、Python、Rust、Node.js 等）的开发者。
>
> 完整规范与参考实现：
> - [`mpv-pkg` 打包、清单与治理规范](mpv-pkg-spec.zh-CN.md) | [`mpv-pkg.schema.json`](../registry/schema/mpv-pkg.schema.json) | [`recipe.schema.json`](../registry/schema/recipe.schema.json)
> - [`ext-v1` 运行时扩展协议规范](ext-v1-spec.zh-CN.md) | [`ext-v1.schema.json`](schemas/ext-v1.schema.json)
> - [安全策略与威胁模型](../SECURITY.zh-CN.md)
> - [零依赖 Python `ext-v1` 极简参考示例（`example/lyrics-demo`）](../examples/minimal-ext-py/) | [第一方 Go 参考插件（`uvu-anime`）](../plugins/uvu-anime/)

---

## 1. 核心架构保障

1. **绝不魔改 `mpv` 二进制**：全部功能通过原版 `mpv` 的 `scripts/`、`shaders/`、`script-opts/`、`fonts/`、JSON IPC 与 `include` 锚点集成，用户可平滑跟随上游 `mpv` 更新。
2. **去中心化与可脱离运行**：即便用户卸载 `mpvhub`，已安装的脚本与扩展仍可在原版 `mpv` 下继续运行；跨语言 L3 扩展可选用 **`mpvhub ext-serve`** 托管全平台生命周期，未检测到 `mpvhub` 时自动降级至无头模式。
3. **单窗口多插件并发共存**：同一 `mpv` 窗口内可同时运行任意数量的 L0/L1/L2 包与 L3 扩展；L3 服务按 `mpvPid` 自动聚合，并按 `(windowId, pluginId)` 与 `X-Mpvhub-Plugin-Id` 精确路由。
4. **插件零写盘 + 透明安全边界**：L3 扩展永不直接修改用户的 `script-opts/`，而是由 Studio 统一经 `validate -> renderedText`、CAS 乐观锁、快照与 `0600` 权限兜底落盘；包能力清单由静态扫描器（`mpvhub-regtool scan`）自动审计产出并在安装期二次复核。

---

## 2. 渐进式四级接入模型（L0 / L1 / L2 / L3）

选择最契合你插件形态的最小层级，后续可随时平滑升级而不破坏现有用户：

| 层级 | 适用场景 | 开发者需要做的事 | 用户获得的体验 |
| :--- | :--- | :--- | :--- |
| **L0（纯资源 / 免配置包）** | GLSL 着色器、字体包或无配置脚本 | 按允许的目录结构（`shaders/`、`fonts/`、`scripts/`）打包 + 极简 `manifest.yaml`（`id`、`version`、`shaders[]` 或 `shaderPresets[]`） | 一键安装/停用/卸载、确定性 5 阶段着色器管线（含 `shaderPresets` 与 `Off` 旁路）、条件高度区间且完整保留用户自定义着色器 |
| **L1（零改动自动表单脚本）** | 带 `read_options` 的上游 Lua 或 MuJS 脚本 | 零代码改动——直接打包脚本（与可选 `script-opts/*.conf` 模板）并附极简 `manifest.yaml`（无需手写 `optionsSchema`） | Studio 通过非执行静态扫描 + 模板 + 磁盘现值自动生成配置表单（自动保护 `Preexisting` 用户配置），如 `mpvhub/sub-pause` |
| **L2（声明式双语表单与托管热键）** | 需要双语标签、分组、滑块、只写密钥保护或分平台热键的脚本 | 在 `manifest.yaml` 补充扁平 `optionsSchema`（9 种统一 `FieldSpec`）、可选 `optionGroups`、`l10n`、`inputBindings`（`press`/`hold`）与 `osOverrides` | 与 L3 完全一致的双语 Studio 表单、`0600` 只写密钥保护、三平台零热键冲突门禁、免重启 `script-opts` 热推 |
| **L3（`ext-v1` 运行时扩展）** | 带本地状态服务的高级插件（媒体浏览、书签、字幕/歌词、弹幕、远控等） | 提供本地 HTTP/1.1 + JSON 服务（借助 `mpvhub ext-serve` 托管或原生 HTTP/Unix RPC），可选声明 `extension.adminEntry` 支持离线 `--admin-only` 设置 | Studio 实时调参面板（`80ms` 顺滑滑块）、委托配置渲染、可选合流 SSE 推送，以及手机 Companion 三原语界面（`controls` / `browser` / `feed`） |

---

## 3. 跨平台 `mpv` 集成约定

### 3.1 复用 `input-ipc-server`

脚本启动时**必须优先读取并复用**已有的 `mp.get_property("input-ipc-server")`（经 `expand-path` 展开），仅在为空时按统一命名规则设置：
- **Linux / macOS**：`<runtimeDir>/m-<mpvPid>.sock`
- **Windows**：`\\.\pipe\mpvhub-<mpvPid>`

### 3.2 发现 `mpvhub` 并通过 `mpvhub ext-serve` 托管 L3 扩展

非 Go 语言编写的 L3 扩展无需自行编写 Windows 命名管道看门狗、Job Object 或 `0600` 注册逻辑，直接通过 Lua 桥拉起 `mpvhub ext-serve` 即可：

1. **按顺序定位 `mpvhub`**：`MPVHUB_BIN` 环境变量 -> `~~/.mpvhub/host.json` 中的 `mpvhubBin` -> `PATH` 中的 `mpvhub`（解决 Windows 双击运行 `mpvhub.exe` 未加入 `PATH` 的场景）。
2. **定位成功时**：使用 `detach = true` 启动，避免 `mpv` 退出时强杀守护进程导致来不及有序反注册：
   ```bash
   mpvhub ext-serve \
     --mpv-pid <pid> \
     --mpv-socket <sock> \
     --mpv-config-dir <dir> \
     -- <your-cmd> [args...]
   ```
   当命令为裸 `python` / `python3` / `py` 且运行 `.py` 脚本时，`ext-serve` 会自动解析真实 Python 3 解释器（跳过 WindowsApps 商店占位符）并注入 `-I -B`。
3. **未找到时（独立降级）**：直接异步拉起 `<your-cmd>`，并在 `mp.register_event("shutdown", ...)` 中通过 `mp.abort_async_command` 清理。子进程检测到 `MPVHUB_EXT_READY_FILE` 为空时进入无头模式（纯 Studio 扩展则干净退出）。

### 3.3 `examples/minimal-ext-py/` 实战参考

[`examples/minimal-ext-py/ext_demo.py`](../examples/minimal-ext-py/ext_demo.py) 与 [`examples/minimal-ext-py/manifest.yaml`](../examples/minimal-ext-py/manifest.yaml)（`example/lyrics-demo`）提供了一个完整的零依赖 Python 3 参考实现，演示了以下全链路：

1. **启动与就绪文件握手**：绑定 `127.0.0.1:0`，若存在则加载 `script-opts/lyrics_demo.conf`，并以 `0600` 权限（含 Windows `PermissionError` 重试）将 `{"rpcNetwork": "tcp", "rpcAddr": "127.0.0.1:<port>", "startedAt": <ms>}` 原子写入 `MPVHUB_EXT_READY_FILE`。
2. **Fail-Closed Bearer 鉴权**：在全部端点用 `hmac.compare_digest` 校验 `Authorization: Bearer $MPVHUB_EXT_SECRET`，缺失、为空或不匹配一律返回 `HTTP 401`。
3. **单一真相发现与本地化**：`GET /ext/v1/health` 原样回显 `MPVHUB_INSTANCE_ID` 与 `MPVHUB_STARTED_AT` 并提供 `displayName` + `displayNameL10n`；其余端点依据 `X-Mpvhub-Locale` 动态返回中/英文文案。
4. **管理表单、实时调参与保注释落盘**：
   - `GET /ext/v1/admin/schema` 返回扁平 `fields[]` 与 `groups[]`。
   - `POST /ext/v1/admin/tune` 与 `/ext/v1/companion/tune` 执行单调 `clientSeq` 校验（乱序返回 `stale: true`）。
   - `POST /ext/v1/admin/validate` 将合法更新合入 `currentDiskText`，保留用户原有注释与未暴露键。
   - `POST /ext/v1/admin/reload` 从 `configPath` 重载并返回 `{ ok: true, revision, state }`（严格不含任何密钥）。
5. **Companion 副屏界面**：声明 `browser` 标签页（`GET /ext/v1/companion/browse`、`POST /ext/v1/companion/select`）、`controls` 标签页（开关、滑块、步进器）、`quickActions` 以及 `GET /ext/v1/companion/state`（返回 `{ revision, state }`）。

*（可选）* 如需支持在未运行 `mpv` 时通过 Studio 编辑 L3 扩展设置，只需在 `manifest.yaml` 声明 `extension.adminEntry: { kind: "binary" | "python", path: "scripts/..." }` 并响应 `--admin-only`（`MPVHUB_EXT_MODE=admin-only`）。详见 [`ext-v1-spec.zh-CN.md`](ext-v1-spec.zh-CN.md) 第 2.3 节。

### 3.4 `mpv` 脚本运行期最佳实践

- **OSD 语言透传**：使用 `mp.get_property_native("user-data/mpvhub-locale")` 与 `mp.observe_property("user-data/mpvhub-locale", "native", fn)`——**务必使用 `"native"`** 而非 `"string"`，避免附带 JSON 引号。L3 扩展则读取 `X-Mpvhub-Locale` HTTP 请求头。
- **命名音视频滤镜**：挂载和移除 `vf`/`af` 滤镜必须使用 `@<ns>_<slug>[_<role>]` 命名标签配合 `vf add`/`vf remove`（`af add`/`af remove`），严禁使用 `mp.set_property("vf", ...)` 覆盖整条滤镜链（`mpvhub-regtool scan` 会对此发出告警）。
- **托管快捷键**：一律在 `inputBindings` 中声明热键（`mode: "press"` 或配合 `script-binding <script>/<name>` 与 `{ complex = true }` 的 `mode: "hold"`），且切勿默认占用 `Ctrl+,`（保留给打开 Studio）。
- **`script-opts` 实时热推**：向 `options.read_options(opts, name, on_update)` 传入回调即可在 Studio 保存后免重启生效（`secret` 密钥绝不经 IPC 推送）。
- **跨版本 `mpv` 兼容（`0.37` / `0.38+`）**：断流重连请使用 2 参数形式 `mp.commandv("loadfile", path, "replace")` 并在 `file-loaded` 回调中恢复 `time-pos`；开启 `keep-open=yes` 时重连后显式恢复先前的 `pause` 状态。

---

## 4. 本地开发与验证闭环（5 条命令）

```bash
# 1. 静态校验清单、目录白名单、L1 预览与能力扫描
mpvhub-regtool lint --draft ./my-plugin

# 2. 单独查看机器自动审计的 5 项能力（native-binary / subprocess / network / fs-write / dynamic-code）
mpvhub-regtool scan ./my-plugin

# 3. 确定性打包 .tar.gz 并生成 artifact JSON 片段
mpvhub-regtool pack --src ./my-plugin --out dist/my-plugin-1.0.0.tar.gz --os=any --arch=any > dist/pack.json

# 4. 本地安装至真实 mpv 配置目录联调（执行实扫能力校验与配置 Dry-run）
mpvhub install --local --artifact-meta dist/pack.json ./my-plugin/manifest.yaml dist/my-plugin-1.0.0.tar.gz

# 5. 对运行中的 L3 扩展执行全项协议契约自检（鉴权、/health、locale、clientSeq、validate/reload、3 原语）
mpvhub ext-check [--json] your-ns/your-slug
```

开发 L3 扩展时若不想启动 `mpv`，也可直接运行 `mpvhub ext-serve --mpv-pid 0 --mpv-socket "" -- python3 ./examples/minimal-ext-py/ext_demo.py`，随后在另一终端运行 `mpvhub ext-check example/lyrics-demo` 快速验证协议合规性。

---

## 5. 提交至 `mpvhub-registry` 或自建签名 Tap

### 5.1 提交到官方市场（`BeingNoAbility/mpvhub-registry`）

1. 将清单放于 **`packages/<namespace>/<slug>/manifest.yaml`**（与 `id: <namespace>/<slug>` 完全匹配，命名空间取上游作者/组织名，`<slug>` 禁止包含 `.`）。
2. 遵循清单核心规则：
   - 采用严格 SemVer 2.0.0（无 Tag 上游仓库采用 `0.0.YYYYMMDD[+<shortsha>]`，硬拒绝 `0.0.0+...`）。
   - 必填 `artifacts[].format`（`tar.gz`、`tgz` 或 `zip`）。
   - 源 `manifest.yaml` 中**严禁**填写 `namespace`、`slug`、`riskBadges`、`capabilities` 或 `scanFindings`。
   - 着色器包在 `shaders[]` 与 `shaderPresets[]` 中二选一（可配 1D 高度区间 `when: { minHeight?, maxHeight? }`）；平台差异化依赖、配置补丁与热键通过 `osOverrides.<linux|darwin|windows>` 声明。
3. 向 `BeingNoAbility/mpvhub-registry` 提交 PR。CI 将自动运行 JSON Schema 校验、`mpvhub-regtool lint` 与 `scan`、三平台双轨零热键冲突门禁、自动填充 `capabilities` 与 `provenance` 溯源并完成 Ed25519 签名发布。

### 5.2 自建第三方签名 Tap 源

团队或进阶用户可使用 `mpvhub-regtool` 自建静态 HTTPS Tap 源：

1. 使用 `mpvhub-regtool keygen --key-id my-tap-2026 --out-dir ./keys` 生成签名密钥对。
2. 运行 `registry/scripts/build-index.py --validate-schema --out raw-index.json` 编译清单（并结合 `mpvhub-regtool scan` 注入能力字段）。
3. 使用 `mpvhub-regtool build-index --input raw-index.json --out-dir ./dist/v1 --serial 1 --ttl-days 30 --key my-tap-2026:./keys/my-tap-2026.key.hex` 签发 `index.v1.json.gz` 与 `index.v1.sig.json`，并通过 `mpvhub-regtool verify` 完成离线验签。
