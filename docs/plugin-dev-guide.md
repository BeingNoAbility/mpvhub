# mpvhub 插件开发指南（v1 冻结版）

> 本文档面向所有为原版 **`mpv >= 0.37`**（Linux / macOS / Windows）编写 Lua/JS 脚本、GLSL 着色器、字体包或独立进程扩展（Go / Python / Rust / Node.js 等）的开发者。
>
> 完整协议与清单字段规范见：
> - [`ext-v1` 运行时扩展协议规范](ext-v1-spec.md) · [JSON Schema](schemas/ext-v1.schema.json)
> - [`mpv-pkg` 打包、清单与生态治理规范](mpv-pkg-spec.md) · [JSON Schema](../registry/schema/mpv-pkg.schema.json)
> - [`<100` 行零依赖 Python 极简 `ext-v1` 示例](../examples/minimal-ext-py/) · [第一方 Go 参考实现 `uvu-anime`](../plugins/uvu-anime/)

---

## 1. 架构铁律：为什么选择 mpvhub 生态？

1. **绝不魔改 `mpv` 二进制**：全部能力通过原版 `mpv` 的 `scripts/`、`shaders/`、`script-opts/`、JSON IPC 与 `include` 锚点实现，天然兼容上游 `mpv` 更新。
2. **进程去中心化（无中央 Supervisor）**：L3 扩展由各自的 `mpv` Lua 脚本自行拉起，通过父进程存活监听（`watchdog`）与 `mpv` 同生共死；**即使用户卸载 `mpvhub`，你的插件依然可以独立运行**。
3. **单窗口多插件并发共存**：每个 `mpv` 窗口可同时运行任意数量独立的 L1/L2 脚本与 L3 扩展进程，`mpvhub` 按 `mpvPid` 自动聚合为单一窗口视图，按 `(windowId, pluginId)` 精确路由，互不抢占端口或 IPC。
4. **配置写盘零越权**：L3 插件**绝不直接写用户配置文件**；由 `mpvhub` Studio 负责读取磁盘、向插件请求校验与渲染（支持 JSON / `.conf` / TOML / YAML 任意格式）、CAS 乐观锁、自动快照、`0600` 密钥权限保护与全窗口热重载广播。

---

## 2. 渐进式三级接入模型（L1 / L2 / L3）

根据你的插件形态选择最轻量的层级，无需过度工程化：

| 层级 | 适用插件 | 你需要做的事 | 用户获得的体验 |
| --- | --- | --- | --- |
| **L1（零改动即接入）** | 现有上游 Lua / JS 脚本、GLSL 着色器、字体包 | 无需改任何脚本代码！打包符合目录白名单的压缩包 + 1 份 `manifest.yaml` | 市场一键安装/停用/卸载、着色器管线自动排序、自动静态扫描 `read_options` 与 `script-opts/*.conf` 模板生成可视化配置表单 |
| **L2（精细化配置与安全凭证）** | 希望提供中英文标签、下拉选项、滑块、颜色选择器或 API Key 保护的脚本 | 在 `manifest.yaml` 中补充 `optionsSchema`（7 种控件含 `secret`）与 `l10n` | Studio 渲染中文友好表单；`secret` 密钥自动写只脱敏、`0600` 落盘与 CAS 409 防泄露（离线/本地安装同样生效） |
| **L3（`ext-v1` 动态扩展）** | 带本地守护进程/服务的高级插件（弹幕、歌词、字幕检索、媒体库浏览、SponsorBlock 等） | 启动本地 HTTP/1.1（Unix Socket 或 `127.0.0.1` TCP + 64 hex secret）实现 [`ext-v1`](ext-v1-spec.md) 规范端点并写入运行期注册文件 | Studio 左侧专属实时调参面板（滑块 100ms 节流零写盘预览 + 动作按钮 + 任意格式原子存盘）+ 手机局域网副屏 4 原语热插拔交互 |

---

## 3. 跨平台 `mpv` 集成约定（所有 L3 插件必读）

为避免多个插件在同一个 `mpv` 窗口内互相踩断 IPC 或抢夺快捷键，所有插件必须遵守以下 4 条冻结约定：

### 3.1 唯一 `input-ipc-server` 命名与复用
启动时**必须优先读取并复用**已存在的 `mp.get_property("input-ipc-server")`（经过 `expand-path` 展开）；仅当为空时，才按以下规范路径设置：

- **Linux / macOS**：`<runtimeDir>/m-<mpvPid>.sock`
- **Windows**：`\\.\pipe\mpvhub-<mpvPid>`

```lua
local function ensure_ipc_socket(bin)
    local existing = mp.get_property("input-ipc-server")
    if existing and existing ~= "" then
        local ok, exp = pcall(mp.command_native, { "expand-path", existing })
        return (ok and type(exp) == "string" and exp ~= "") and exp or existing
    end
    local pid = utils.getpid()
    local sock
    if package.config:sub(1, 1) == "\\" then
        sock = string.format("\\\\.\\pipe\\mpvhub-%d", pid)
    else
        local res = mp.command_native({
            name = "subprocess",
            args = { bin, "print-runtime-dir" },
            capture_stdout = true, playback_only = false,
        })
        if not res or res.status ~= 0 then return nil end
        local base = res.stdout:gsub("%s+$", ""):gsub("/+$", "")
        sock = string.format("%s/m-%d.sock", base, pid)
    end
    mp.set_property("input-ipc-server", sock)
    return sock
end
```

### 3.2 跨语言 `runtimeDir` 发现顺序
所有语言（Go / Python / Node / Rust / Lua）统一按此优先级定位安全运行目录（Unix 严格 `0700`）：
1. 环境变量 `MPVHUB_RUNTIME_DIR`（若非空；由测试或高级用户显式覆盖）
2. 执行 `mpvhub print-runtime-dir`（或你的插件二进制自行复用 `pkg/runtimehub.EnsureRuntimeDir()`）
3. 平台回退公式（若未安装 `mpvhub` 二进制）：
   - **Linux**：`$XDG_RUNTIME_DIR/mh`（若无则 `/tmp/mh-<uid>`，权限 `0700`）
   - **macOS**：`$TMPDIR/mh-<uid>`（权限 `0700`；保证 Unix Socket 路径 `<= 100` 字节）
   - **Windows**：`%LOCALAPPDATA%\mpvhub\run`

### 3.3 严禁默认抢占 `Ctrl+,` 与统一拉起 Studio
- 你的插件**严禁**默认绑定 `Ctrl+,` 等全局热键来打开 `mpvhub Studio`（默认键应留空 `""`）。
- 如需提供打开控制中心的动作，请优先检测 `mp.get_property("user-data/mpvhub-ready") == "1"` 并发送 `mp.commandv("script-message", "mpvhub-open")`，未安装 `mpvhub.lua` 时再回退异步执行 `mpvhub studio --mpv-config-dir <dir>`。

### 3.4 窗口基础播控由 Studio 独占
- 播放/暂停、进度跳转、音量与倍速由 Studio 直连 `mpvSocket` 处理，L3 插件**不要**在注册文件里反复刷新剧集标题，也**不要**重复实现 `/state` 或 `/playback`；注册文件坚持**启动写一次、退出删一次**。

---

## 4. 本地开发与验证闭环（4 条命令）

`mpvhub` 提供开箱即用的零依赖开发工具链，助你在 5 分钟内完成开发、校验、本地安装与协议自检：

### 第 1 步：编写与静态检查包目录 / 清单（`mpvhub-regtool lint`）
```bash
# 仅检查清单格式（允许开发期 artifacts: []）
mpvhub-regtool lint --draft path/to/manifest.yaml

# 检查整个插件目录（含目录白名单、L1 Lua/JS 表单扫描预览、静态风险扫描；默认自动跳过 .git）
mpvhub-regtool lint --draft --exclude="tests/*" --exclude="*.md" path/to/plugin-dir
```
> 纯 Go 校验器已启用严格 `DisallowUnknownFields()`，任何字段拼写错误或已废弃旧键都会立即报错。

### 第 2 步：确定性打包并生成 `artifact` 片段（`mpvhub-regtool pack`）
```bash
mpvhub-regtool pack \
  --src path/to/plugin-dir \
  --out dist/my-plugin-1.0.0.tar.gz \
  --exclude=".git" --exclude="tests/*" \
  --os=any --arch=any
```
工具会按固定 mtime/uid/gid 生成**字节级可复现** `.tar.gz`，同步完成目录白名单检查与排除同步后的静态风险扫描，并直接输出可直接粘贴进 `manifest.yaml` 的 `artifact` JSON 片段（含 `sha256`、`size`、`executables` 与 `nativeLibs`）。

### 第 3 步：本地联调安装（`mpvhub install --local`）
无需搭建远程 HTTP 索引或 Ed25519 密钥，直接在真实 `mpv` 配置目录运行完整安装流水线（含路径沙箱、单所有权检查、冲突检测与真实 `mpv` Dry-run）：
```bash
# 纯脚本 / 着色器包（mpvhub-regtool pack/lint 自动读取插件根目录 .mpvhubignore 并默认排除 .git 与顶层 manifest.yaml）
mpvhub-regtool pack --src ./my-plugin --out dist/my-plugin-1.0.0.tar.gz > dist/pack.json
mpvhub install --local --mpv-config-dir=/tmp/test-mpv-cfg \
  my-plugin/manifest.yaml \
  dist/my-plugin-1.0.0.tar.gz

# 含原生二进制的草稿包（artifacts: []）：传入 --artifact-meta 即可自动复用 pack.json 探测到的 executables/nativeLibs
mpvhub install --local --mpv-config-dir=/tmp/test-mpv-cfg \
  --artifact-meta dist/pack.json \
  my-plugin/manifest.yaml \
  dist/my-plugin-1.0.0.tar.gz
```

### 跨平台非 Go L3 扩展实战要点（IPC / Windows Named Pipe / 退出清理）
1. **退出清理顺序**：先删除 `<runtimeDir>/instances/<id>.json`（及 Unix Socket），再短超时关闭 HTTP；写入临时注册文件必须一步 `os.open(..., 0o600)` 避免 `rpcSecret` 泄露窗口。
2. **冷启动 IPC 重试与 EOF 监听**：连接 `mpv` IPC 时须做 3–5 秒退避重试（避免多 L3 插件并发抢建 `input-ipc-server` 误退出），连上后常驻读流监听 EOF，同时保留 `parentPid` 轮询兜底。
3. **Windows Named Pipe 零依赖 Python 示例**（读写 `\\.\pipe\mpvhub-<pid>`）：
```python
def mpv_ipc_windows(pipe_path: str, cmd: list) -> dict:
    payload = (json.dumps({"command": cmd, "request_id": 1}) + "\n").encode("utf-8")
    deadline = time.time() + 2.0
    while True:
        try:
            with open(pipe_path, "r+b", buffering=0) as fh:
                fh.write(payload)
                while line := fh.readline():
                    obj = json.loads(line.decode("utf-8", errors="replace"))
                    if obj.get("request_id") == 1:
                        return obj
            raise RuntimeError("pipe EOF")
        except OSError as exc:
            if getattr(exc, "winerror", None) == 231 and time.time() < deadline:  # ERROR_PIPE_BUSY
                time.sleep(0.05)
                continue
            raise
```
（完整跨平台参考见 [`plugins/file-remote/scripts/mpvhub_file_remote/file_remote_server.py`](../plugins/file-remote/scripts/mpvhub_file_remote/file_remote_server.py) 与 [`plugins/bookmarks/cmd/mpvhub-bookmarks/main.go`](../plugins/bookmarks/cmd/mpvhub-bookmarks/main.go)。）

### 第 4 步：L3 运行期协议自检（`mpvhub ext-check`）
启动你的 L3 扩展进程（或打开真实 `mpv` 加载插件）后，运行：
```bash
# 人类可读逐项诊断（只读扫描 instances/*.json，即使配置有误也会精准报告 [FAIL] 原因）
mpvhub ext-check your-ns/your-slug

# 机器可读 JSON（可用于插件仓库的 GitHub Actions CI）
mpvhub ext-check --json your-ns/your-slug
```
可先用仓库自带的 `<100` 行零依赖 Python 示例一键体验完整流程：见 [`examples/minimal-ext-py/README.md`](../examples/minimal-ext-py/README.md)。

---

## 5. 发布到官方市场或自建第三方 Tap

1. **命名规范**：ID 严格遵循 `<namespace>/<slug>`（`namespace`: `^[a-z0-9][a-z0-9-]{0,31}$`，`slug`: `^[a-z0-9][a-z0-9_-]{0,63}$`，**严禁包含 `.`**），`namespace` 须对应上游作者/组织名（详见 [`mpv-pkg-spec.md`](mpv-pkg-spec.md#2-标识符与-namespace-归属规范)）。
2. **提交官方市场**：向 `registry/packages/<namespace>/<slug>/manifest.yaml` 提交 PR，CI 会自动执行 JSON Schema 校验、纯 Go `regtool lint`、产物 SHA-256 核验与静态风险扫描。
3. **自建第三方 Tap**：使用 `mpvhub-regtool keygen` + `mpvhub-regtool build-index` 签发带 Ed25519 分离签名（防回滚 `serial` + 防冻结 `expiresAt`）的静态站点，用户在 Studio「软件源 Taps」粘贴 HTTPS URL 与公钥即可 TOFU 接入。

---

## 6. 进阶阅读

- [`docs/ext-v1-spec.md`](ext-v1-spec.md) — L3 运行时扩展协议完整线缆规范（含 Admin 8 控件、写只三态 `secret`、Companion 4 原语）
- [`docs/mpv-pkg-spec.md`](mpv-pkg-spec.md) — `mpv-pkg` 清单、SemVer、虚拟槽位、5 阶段着色器管线与打包规范
- [`docs/schemas/ext-v1.schema.json`](schemas/ext-v1.schema.json) — 语言无关 `ext-v1` JSON Schema（Draft 2020-12）
- [`registry/schema/mpv-pkg.schema.json`](../registry/schema/mpv-pkg.schema.json) — `mpv-pkg` 清单 JSON Schema


---

## 实战规范与避坑指南（第一方插件实战沉淀）

1. **点按动作 vs 长按/松手复合键**：
   - 普通触发动作一律使用 `script-message <plugin-action>`；
   - 需要监听按下/松手事件的复合键（如长按倍速）必须通过 `mp.add_key_binding(nil, "<binding>", fn, {complex=true})` 注册，并在 `manifest.yaml` 的 `inputBindings` 中声明 `command: script-binding <script_name>/<binding>`（`script_name` 对应脚本文件名去掉 `.lua` 扩展名）。
2. **动态 `vf` / `af` 命名滤镜铁律**：
   - 脚本挂载视频/音频滤镜时，必须使用命名标签 `@<ns>_<slug>[_<role>]`（如 `@mpvhub_night_audio`、`@mpvhub_auto_crop_detect`），并仅通过 `vf add`/`vf remove` 或 `af add`/`af remove` 增删自身标签；**严禁** `mp.set_property("vf", ...)` / `mp.set_property("af", ...)` 全量覆盖用户已有滤镜链。
3. **只读运行态属性命名惯例**：
   - 纯脚本对外暴露只读状态供 E2E 校验或跨脚本联动时，统一使用 `user-data/<ns>-<slug>-<state>`（如 `user-data/mpvhub-sleep-timer-active`）。
4. **`mpv 0.37` vs `0.38+` 跨版本避坑**：
   - `loadfile` 命令在 `0.37` 为 3 参（`url flags options`），在 `0.38+` 插入 `index` 变为 4 参；重连类脚本请改用 2 参 `mp.commandv("loadfile", path, "replace")` + `file-loaded` 回调中恢复 `time-pos`。
   - 开启 `keep-open=yes` 时，流媒体异常 `eof-reached` 会自动置 `pause=yes`，重连后须按先前播放状态显式恢复 `pause=no`。
5. **YAML 1.1 引号陷阱与草稿校验**：
   - PyYAML 遵循 YAML 1.1，未加引号的 `yes`、`no`、`on`、`off` 会被解析为布尔值触发 Schema 字符串校验失败，在 `manifest.yaml` 中须一律写作 `'yes'` / `'no'` / `'off'`。
   - 发布 Schema（`mpv-pkg.schema.json`）强制 `artifacts` 至少包含 1 项制品；本地开发草稿请使用 `mpvhub-regtool lint --draft` 或 `build-index.py --validate-schema --draft`。
6. **L1 vs L2 选型边界**：
   - **L1（零 `optionsSchema`）**：适合零改动快速适配社区上游脚本（自动扫描 `read_options` 与 `.conf`）；
   - **L2（完整双语 `optionsSchema`）**：第一方与精品消费级插件首选，自动在 Studio 渲染滑动开关、分段胶囊、范围滑块与中英文说明；并推荐在脚本中传入 `options.read_options(opts, name, on_update)` 回调为热重载做好准备。

---

## v1.1 向后兼容演进能力（零破坏增量）

所有 v1.1 能力均保持 `schemaVersion: 1`，对现网 `v1.0.x` 客户端 100% 前向兼容；仅使用以下可选字段的插件**无需抬高 `minMpvhubVersion`**：

1. **统一语言透传（`user-data/mpvhub-locale`）**：
   - `lua/mpvhub.lua` 在启动时将用户语言（优先级：`script-opts/mpvhub.conf` `locale` → `MPVHUB_LOCALE` → `LC_ALL/LANG` → `en`）写入 `user-data/mpvhub-locale`；用户在 Studio 切换界面语言时，后端通过 IPC 实时更新所有在线 `mpv` 窗口的该属性。
   - 插件可在 `osd_language` 设为 `auto`（默认推荐）时优先读取 **`mp.get_property_native("user-data/mpvhub-locale")`**，并监听 **`mp.observe_property("user-data/mpvhub-locale", "native", ...)`** 跟随 Studio 热切中英文 OSD（注意：`user-data/*` 在 mpv 中以 `"string"` 格式读取会带 JSON 双引号如 `"\"zh-CN\""`，务必使用 `"native"`！）。
2. **选项与热键本地化（`l10n`）**：
   - `optionsSchema[].options[]` 对象支持可选 `l10n: { "zh-CN": { label: "..." } }`；
   - `optionsSchema[].l10n` 支持可选 `placeholder`；
   - `inputBindings[]` 支持可选 `l10n: { "zh-CN": { comment: "..." } }`（仅用于 Studio UI 展示，落盘 `input.conf` 仍保持原 `comment` 以兼容 `uosc` `#!` / `#menu:` 语法）。
3. **L1/L2 `script-opts` IPC 实时热推**：
   - 在 Studio 保存 `script-opts/<name>.conf` 后，后端向同配置目录在线 `mpv` 窗口自动发送 `change-list script-opts append <name>-<key>=<val>` 与 `script-message mpvhub-script-opts-updated <name>`（**严禁推送任何 `type: "secret"` 密钥**）。
   - Lua 脚本传入 `options.read_options(opts, name, on_update)` 即可在单次合批回调中实时生效，无需重启 `mpv`。
4. **Studio 托管按插件热键改键与 `mode: "hold"`**：
   - `inputBindings[]` 支持可选 `mode: "press" | "hold"`（默认 `"press"`）。声明 `mode: "hold"` 时，`mpvhub-regtool lint` / `build-index.py` / `ValidatePackageManifest` 强制校验其 `command` 必须为 `script-binding <script>/<name>`。
   - 用户改键与禁用状态独立落盘于 `~~/.mpvhub/keybindings.json`（按 `(pkgId, normalizedCommand)` 锚定，升级/停启用不丢失，卸载自动清理）。
5. **配方插件默认值预设（`recipe.scriptOptsDefaults`）**：
   - `recipes/*.yaml` 可选声明 `scriptOptsDefaults: { "<pkgId>": { "<key>": "<value>" } }`，仅在键缺失或仍等于包默认模板值时写入，已手改项自动保留并在 ChangePlan Diff 中显式标注；三道门禁严禁包含任何 `secret` 键。
