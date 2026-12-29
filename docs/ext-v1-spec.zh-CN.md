[English](ext-v1-spec.md) | 简体中文

# `mpvhub` `ext-v1` 运行时扩展协议规范

> **协议版本**：`ext-v1` | **UI Schema 版本**：`schemaVersion: 1` | **权威 JSON Schema**：[`docs/schemas/ext-v1.schema.json`](schemas/ext-v1.schema.json)
>
> `ext-v1` 是零依赖、完全领域中立的本地 **HTTP/1.1 + UTF-8 JSON** 协议（支持可选 SSE 事件流），使任何编程语言（Go、Python、Rust、Node.js 等）编写的扩展都能无缝接入 `mpvhub Studio`（桌面端 Admin 控制面）与 `Companion`（局域网手机副屏）。

---

## 1. 设计原则、进程模型与单一真相发现

1. **窗口与扩展进程物理分离**：
   - `role: "mpv"` 表示一个活跃的 `mpv` 窗口（含 `mpvPid` 与 `mpvSocket`，不含扩展 RPC 服务）。
   - `role: "extension"` 表示一个独立的 L3 扩展服务进程，通过共享的 `mpvPid` 自动聚合到对应的 `WindowGroup` 下。
   - **单窗口支持 N 个扩展，单进程亦支持托管多扩展**：Studio 严格按 `(windowId, pluginId)` 寻址，并在除健康检查外的全部 RPC 请求中透传 `X-Mpvhub-Plugin-Id`。
2. **窗口基础播控归 Studio**：窗口播控（`/api/companion/instances/{winId}/playback`）与基础播放状态始终由 Studio 直连 `mpvSocket` 负责，扩展仅维护自身领域状态。
3. **扩展零直接写盘权**：扩展绝不直接写入用户的 `script-opts/` 配置文件；所有落盘操作由 Studio 经 `POST /ext/v1/admin/validate` -> CAS 乐观锁 -> 事务快照 -> 原子写入（含 `0600` 永不降权保护）统一完成。
4. **纯传输注册文件 + `/ext/v1/health` 单一真相源**：
   - `<runtimeDir>/instances/<instanceId>.json`（`0600` 原子写入）**仅存传输与身份元数据**（不再写入 `extensions[]`），坚持**启动写一次、退出删一次**。
   - **`GET /ext/v1/health`** 是 `extensions[]` 声明的唯一权威来源：Studio 内存 `RuntimeIndex` 在首次按 `(instanceId, startedAt)` 登记时读取、校验并缓存 `extensions[]`，后续后台轻探活仅验 HTTP `200` 与身份一致。
5. **严格线协议校验（`additionalProperties: false`）**：[`docs/schemas/ext-v1.schema.json`](schemas/ext-v1.schema.json) 中的所有协议对象均执行 `additionalProperties: false`（自由键值对象如 `tuneRequest`、`values`、`state`、`patch`、`draftValues`、`normalizedValues` 以及 `errorEnvelope` 除外），扩展不得输出未定义字段。
6. **去中心化与可脱离运行**：扩展可原生监听本地 HTTP/Unix 套接字（Go/Rust 常用），也可选用跨语言托管包装器 **`mpvhub ext-serve`**。即便用户卸载 `mpvhub`，扩展的核心 `mpv` 播放能力仍可在原版 `mpv` 中独立运行。

---

## 2. 传输安全、`mpvhub ext-serve` 与离线 `--admin-only` 模式

### 2.1 传输安全规则（由 `ValidateRPCTransport` 强制执行）

| 传输方式 (`rpcNetwork`) | 支持平台 | 强制安全要求 |
| :--- | :--- | :--- |
| **`"unix"`** | Linux / macOS | 路径长度 **`<= 100` 字节**，规范化后严格位于 `0700` `<runtimeDir>` 内（无 `..` 或符号链接逃逸），连接前校验 `ModeSocket` 且权限为 `0600`；可选 `rpcSecret`（空串或 `>= 64` 位十六进制字符） |
| **`"tcp"`** | 全平台（跨语言首选，Windows 必选） | `rpcAddr` **必须为回环 IP 字面量**（`127.0.0.1:<port>` 或 `[::1]:<port>`，拒绝 `localhost` 与非回环地址），且 `rpcSecret` **必须为 `>= 64` 位十六进制字符串**（`>= 32` 字节随机数） |

- **恒定时间鉴权**：当 `rpcSecret` 非空时，Studio 对每次 RPC 与 SSE 请求携带 `Authorization: Bearer <rpcSecret>`；扩展须以恒定时间比对校验，缺失或不一致时 fail-closed 返回 `HTTP 401`。
- **禁止重定向**：Studio 的 RPC 与 SSE 客户端强制禁止跟随任何 `3xx` 重定向。
- **内存热索引与连接池**：Studio 通过 `RuntimeIndex`（目录 mtime 检测、后台轻探活、每实例 Keep-Alive 连接池）实现 O(1) 路由，避免扫盘与探活风暴；仅在 OS 确认进程已退出或 JSON 损坏时才清理注册文件。

### 2.2 跨语言托管包装器：`mpvhub ext-serve`

为消除 Python、Node.js、Rust 等开发者在 Windows 命名管道 EOF 监听、Job Object 回收、Unix 进程组清理及 `0600` 原子注册上的跨平台样板代码，`mpvhub` 提供可选托管命令：

```bash
mpvhub ext-serve \
  [--runtime-dir=<dir>] \
  [--ready-timeout=10s] \
  --mpv-pid <pid> \
  --mpv-socket <sock> \
  [--mpv-config-dir <dir>] \
  -- <cmd> [args...]
```

- **二进制发现顺序（解决 Windows 非 `PATH` 场景）**：Studio 启动 `mpv` 时注入 `MPVHUB_BIN` 并在 `~~/.mpvhub/host.json` 写入 `mpvhubBin`。Lua 桥按 **`MPVHUB_BIN` -> `~~/.mpvhub/host.json` -> `PATH("mpvhub")`** 查找 `mpvhub`。若未找到，Lua 桥直接拉起 `<cmd>`（`shutdown` 时用 `mp.abort_async_command` 回收）；子进程检测到 `MPVHUB_EXT_READY_FILE` 为空即进入无头模式运行核心 `mpv` 功能。
- **Python 自动隔离**：当 `<cmd>` 为裸 `python`、`python3` 或 `py` 且目标为 `.py` 脚本时，`ext-serve` 自动定位真实 Python 3 解释器（跳过 WindowsApps 商店占位符）并自动补充 `-I -B` 及 `PYTHONDONTWRITEBYTECODE=1`。
- **零端口竞态 / 零 stdout 污染握手**：
  1. `ext-serve` 生成 64 位十六进制 `rpcSecret` 与就绪文件路径（在 Windows 上绝不预先创建空文件，防止子进程 `os.replace` 触发 `ERROR_ACCESS_DENIED`），并向子进程注入以下环境变量：
     - `MPVHUB_EXT_PROTOCOL=ext-v1`
     - `MPVHUB_EXT_SECRET`
     - `MPVHUB_EXT_READY_FILE`
     - `MPVHUB_INSTANCE_ID`
     - `MPVHUB_STARTED_AT`（Unix 毫秒时间戳）
     - `MPVHUB_RUNTIME_DIR`
     - `MPVHUB_MPV_PID`
     - `MPVHUB_MPV_SOCKET`（Windows 下自动归一化为 `\\.\pipe\...`）
     - `MPVHUB_MPV_CONFIG_DIR`
     - `PYTHONDONTWRITEBYTECODE=1`
  2. 子进程自行绑定 `127.0.0.1:0`（或 `MPVHUB_RUNTIME_DIR` 下的 `0600` Unix 套接字），并将 `readyFilePayload`（`0600` 权限，`additionalProperties: false`）原子写入 `MPVHUB_EXT_READY_FILE`：
     ```json
     {
       "rpcNetwork": "tcp",
       "rpcAddr": "127.0.0.1:45678",
       "startedAt": 1734912000000
     }
     ```
     （`startedAt` 可选；省略时沿用 `MPVHUB_STARTED_AT`，子进程必须在 `GET /ext/v1/health` 中原样回显 `instanceId` 与 `startedAt`。）
  3. `ext-serve` 调用 `GET /ext/v1/health` 验证身份与 `extensions[]` 合法性后，原子写入 `0600` 注册文件 `<runtimeDir>/instances/<instanceId>.json`。
  4. `ext-serve` 内置 5 秒 `mpv` IPC 冷启动重试、长连接 EOF 监听与父进程存活轮询，退出时有序清理（先删注册文件，再关闭专用 `stdin` 管道，最后通过 Linux `Pdeathsig`、Windows Job Object `KILL_ON_JOB_CLOSE` 或 macOS 进程组彻底回收子进程树）。Lua 桥拉起 `ext-serve` 时应传入 `detach = true`，避免 `mpv` 退出时强杀守护器跳过有序反注册。

### 2.3 可选离线管理助手生命周期（`--admin-only`）

若包清单声明了 `extension.adminEntry: { kind: "binary" | "python", path: "scripts/..." }`（刻意**不含 `args` 字段**），即使未启动任何 `mpv` 窗口，用户也可在 Studio 中直接编辑该扩展配置：

1. **4 重预执行安全门禁**：启动或复用离线助手前，Studio 严格核验：
   - 包存在于 `lockfile.json`、状态为 `enabled` 且声明了 `extension.adminEntry`。
   - `adminEntry.path` 精确匹配 `lp.Files` 中的已安装文件（`binary` 要求 `Executable == true`，Windows 自动匹配 `.exe`；`python` 要求 `.py` 后缀）。
   - `filepath.EvalSymlinks` 证明目标为严格位于 `<mpvConfigDir>/scripts/` 内的常规文件。
   - 对所有非 `local-dev` 包，校验当前磁盘 SHA-256 与锁文件记录完全一致。
2. **隔离启动与握手**：
   - Studio 启动 `<binary> --admin-only` 或 `<python3> -I -B <script.py> --admin-only`，传入 `MPVHUB_EXT_MODE=admin-only`、`MPVHUB_MPV_PID=0`、`MPVHUB_MPV_SOCKET=""`、`MPVHUB_MPV_CONFIG_DIR`、`MPVHUB_EXT_SECRET`、`MPVHUB_EXT_READY_FILE`、`MPVHUB_INSTANCE_ID`（`offline-...`）与 `MPVHUB_STARTED_AT`。
   - 助手复用同一套就绪文件与 `GET /ext/v1/health` 握手流程；Studio 会将助手上报的 `configFile` 与 `configMode` 与签名锁文件交叉比对（不一致即拒，防止越权写盘或 `0600` 降权）。
3. **严格隔离与回收策略**：
   - 离线助手**绝不写入** `<runtimeDir>/instances/<id>.json`，对 Companion 局域网发现、`WindowGroup` 聚合及 `mpvhub ext-check` 完全不可见。
   - Studio 将 `/api/admin/ext/offline/{ns}/{slug}/{schema,action,save}` 路由至 `/ext/v1/admin/{schema,action,validate,reload}`（并在 `schema` 响应中注入 `offlineMode: true` 与 `capabilities`），物理拒绝 `/tune`（`HTTP 400 offline_tune_unsupported`）并彻底禁用全部 Companion 路由。
   - Studio 以并发上限（默认 3 个，LRU 淘汰空闲项）与空闲超时（默认 150s）自动回收离线进程，并在插件升级、停用、卸载或切换配置目录前强制暂停并回收（避免 Windows 文件句柄占用）。

---

## 3. 注册文件与统一代理请求头

### 3.1 纯传输实例记录（`instanceRecord`，`0600`）

原子写入 `<runtimeDir>/instances/<instanceId>.json`（`additionalProperties: false`）：

```json
{
  "instanceId": "a1b2c3d4",
  "role": "extension",
  "pid": 23456,
  "mpvPid": 12345,
  "mpvSocket": "/run/user/1000/mh/m-12345.sock",
  "mpvConfigDir": "/home/user/.config/mpv",
  "rpcNetwork": "tcp",
  "rpcAddr": "127.0.0.1:45678",
  "rpcSecret": "<64+ hex chars>",
  "startedAt": 1734912000000
}
```

- 必填字段：`instanceId`（1-64 字符）、`role`（`"mpv"` | `"extension"`）、`pid`（`>= 1`）、`mpvPid`（`>= 1`）、`startedAt`（`>= 1`）。
- 可选字段：`mpvSocket`、`mpvConfigDir`、`rpcNetwork`、`rpcAddr`、`rpcSecret`、`mediaTitle`、`sanitizedPath`。
- 条件约束：`role: "extension"` 必填 `rpcNetwork` 与 `rpcAddr`；`rpcNetwork: "tcp"` 必填 `rpcSecret`（匹配 `^[0-9a-fA-F]{64,}$`）；`rpcNetwork: "unix"` 要求 `rpcAddr` 长度 `<= 100` 且可选 `rpcSecret` 匹配 `^(|[0-9a-fA-F]{64,})$`。

### 3.2 统一 Studio -> Extension 请求头

发往 `/ext/v1/admin/*`、`/ext/v1/companion/*` 与 `/ext/v1/events` 的所有请求均强制携带：

- **`X-Mpvhub-Plugin-Id: <pluginId>`**：权威目标扩展标识（单进程托管多扩展时用于路由）。
- **`X-Mpvhub-Locale: <BCP-47>`**（如 `zh-CN`、`en`）：当前界面语言标签，供扩展直接返回本地化文案；用户在 WebUI 切换语言时 Studio 自动刷新 Schema 与 Manifest。

---

## 4. 固定规范路由总表与错误信封

### 4.1 统一错误信封（`errorEnvelope`）

非 2xx 响应及参数校验失败返回含必填 `error` 字段的 JSON 对象：

```json
{
  "code": "validation_failed",
  "error": "人类可读错误摘要",
  "fieldErrors": { "proxyUrl": "必须以 http:// 或 socks5:// 开头" },
  "errors": ["可选详细错误列表"]
}
```

### 4.2 固定规范路由总表

| 方法与固定路径 | 所需能力开关 | 所属平面 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET /ext/v1/health` | 必填（全部扩展） | 探活与发现 | 返回 `{ ok: true, protocolVersion: "ext-v1", instanceId, startedAt, extensions: [...] }` |
| `GET /ext/v1/events` | `events`（可选） | 事件推送（SSE） | 可选 SSE 流（单事件上限 `16 KiB`），由 Studio 合流至 `/api/events` 与 `/api/companion/events` |
| `GET /ext/v1/admin/schema` | `adminSchema` | 仅 Admin | 返回扁平 `fields[]`、可选 `groups[]`、`statusItems`、`actions`、非敏感 `values` 与 `secretState` |
| `POST /ext/v1/admin/tune` | `adminTune` | 仅 Admin | 扁平 JSON 内存实时调参，严格 `clientSeq` 单调丢弃（绝不写盘） |
| `POST /ext/v1/admin/action` | `adminAction` | 仅 Admin | 执行扩展管理动作（如测试连接、重置偏移、清理缓存） |
| `POST /ext/v1/admin/validate` | `adminSave` | 仅 Admin | 基于 `currentDiskText` 校验并渲染完整 UTF-8 配置文本 `renderedText` |
| `POST /ext/v1/admin/reload` | `adminSave` | 仅 Admin | Studio 原子落盘后向所有共享同一规范配置路径的活跃扩展广播热重载 |
| `GET /ext/v1/companion/manifest` | `companionManifest` | Companion | 声明副屏 3 原语标签页、可选 `statusMetric` 与 `quickActions` |
| `GET /ext/v1/companion/state` | `companionState` | Companion | 返回 `{ revision, state }`（单调 `revision` 防止慢轮询回写） |
| `POST /ext/v1/companion/tune` | `companionTune` | Companion | 副屏实时调参（严格 `clientSeq` 单调丢弃） |
| `POST /ext/v1/companion/action` | `companionAction` | Companion | 副屏动作、快捷操作、步进器或列表行内动作触发 |
| `GET\|POST /ext/v1/companion/<name>` | 白名单精确匹配 | Companion | 供 `browser` / `feed` 使用的数据端点，精确匹配 `^(GET\|POST) /ext/v1/companion/[a-z0-9][a-z0-9_-]{0,63}$` |

> Companion 代理层物理拒绝 `/admin/` 与 `/config/` 路径，并在局域网发现响应中自动剥离本地路径、密钥、`configFile`、`configMode` 与全部 `admin*` 能力。

---

## 5. `GET /ext/v1/health` 与 `GET /ext/v1/events`（合流 SSE）

### 5.1 `GET /ext/v1/health`（`healthResponse` 与 `extensionDecl`）

```json
{
  "ok": true,
  "protocolVersion": "ext-v1",
  "instanceId": "a1b2c3d4",
  "startedAt": 1734912000000,
  "extensions": [
    {
      "protocolVersion": "ext-v1",
      "pluginId": "acme/my-plugin",
      "displayName": "My Plugin",
      "displayNameL10n": {
        "en": "My Plugin",
        "zh-CN": "我的插件"
      },
      "configFile": "script-opts/my_plugin.json",
      "configMode": "0600",
      "capabilities": {
        "adminSchema": true,
        "adminTune": true,
        "adminSave": true,
        "adminAction": true,
        "companionManifest": true,
        "companionState": true,
        "companionTune": true,
        "companionAction": true,
        "events": true
      },
      "allowedCompanionRoutes": [
        "GET /ext/v1/companion/browse",
        "POST /ext/v1/companion/select"
      ]
    }
  ]
}
```

- `extensions` 至少包含 1 个 `extensionDecl`（`additionalProperties: false`）。
- `pluginId` 须匹配 `^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$` 并与包清单 `id` 完全一致。
- `displayNameL10n`（可选）将 BCP-47 语言标签（`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$`）映射为非空本地化名称，便于 Studio 与 Companion 在发现阶段即直接展示本地化插件名。
- `configFile`（可选）须匹配 `^script-opts/[A-Za-z0-9._/-]+$` 且严禁包含 `..`；`configMode`（可选）仅允许 `"0600"` 或 `"0644"`。

### 5.2 可选事件流 `GET /ext/v1/events`（SSE）

- 声明 `capabilities.events: true` 时启用；响应须设置 `Content-Type: text/event-stream`，单条事件载荷上限 **`16 KiB`**，建议约 25 秒发送 `: ping` 心跳注释。
- 严格限定 3 种轻量通知事件（所有载荷均执行 `additionalProperties: false`）：
  - `event: state.changed` -> `{"pluginId": "acme/my-plugin", "revision": 12, "patch": {"opacity": 0.75}}`（`patch` 可选，`revision >= 0`）
  - `event: view.invalidated` -> `{"pluginId": "acme/my-plugin", "viewIds": ["feed_main"]}`（`viewIds` 为非空字符串数组）
  - `event: schema.invalidated` -> `{"pluginId": "acme/my-plugin"}`
- **宿主合流至 `GET /api/events` 与 `GET /api/companion/events`**：
  - 浏览器绝不直连扩展套接字。仅当存在至少 1 个活跃 Admin 或 Companion 前端 SSE 订阅者时，Studio 才按需为每个扩展维持最多 **1 条** 上游 `GET /ext/v1/events` 连接。
  - Studio 对每条转发帧覆盖写入权威 `windowId` 与 `pluginId` 后发布：
    - `state.changed` -> 转发为 `ext.state` 到 **`GET /api/events`**（Admin），以及（仅当扩展具备 Companion 能力时）到 **`GET /api/companion/events`**（Companion）。
    - `view.invalidated` -> 转发为 `ext.invalidate` 到 **`GET /api/events`** 及（具备 Companion 能力时）**`GET /api/companion/events`**。
    - `schema.invalidated` -> 仅转发为 `ext.schema` 到 **`GET /api/events`**（绝不广播至 Companion 局域网客户端）。
  - 未启用 `capabilities.events` 的简单扩展可零成本依赖轮询与变更响应中的 `refreshView: true`。

---

## 6. Admin 平面端点详述（L2/L3 统一扁平 `FieldSpec`）

### 6.1 `GET /ext/v1/admin/schema`（`adminSchemaResponse`）

采用与 L2 `optionsSchema` 完全同构的扁平 `fields[]` + 可选 `groups[]`，使前端 `StorePanel` 与 `ExtPanel` 共享同一套 `FormRenderer`：

```json
{
  "protocolVersion": "ext-v1",
  "schemaVersion": 1,
  "pluginId": "acme/my-plugin",
  "displayName": "我的插件",
  "configFile": "script-opts/my_plugin.json",
  "configMode": "0600",
  "statusItems": [{ "label": "状态", "value": "已连接" }],
  "actions": [
    {
      "id": "test_conn",
      "label": "测试连接",
      "description": "验证远程服务凭证",
      "variant": "default",
      "passDraftValues": true
    }
  ],
  "values": { "enabled": true, "opacity": 0.85, "apiKey": "" },
  "secretState": {
    "apiKey": { "configured": true, "source": "file", "maskedHint": "****1234" }
  },
  "groups": [
    { "id": "general", "label": "常规" },
    { "id": "auth", "label": "服务凭证", "collapsible": true }
  ],
  "fields": [
    { "key": "enabled", "group": "general", "label": "启用", "type": "bool", "default": true, "live": true },
    { "key": "opacity", "group": "general", "label": "不透明度", "type": "range", "min": 0.1, "max": 1.0, "step": 0.05, "live": true },
    { "key": "apiKey", "group": "auth", "label": "API 密钥", "type": "secret", "description": "以 0600 权限保存；留空则保留现有密钥" }
  ]
}
```

- **9 种统一控件类型**：`bool`、`number`、`range`、`string`、`secret`、`color`、`select`、`tags`、`keybinding`。
- `fieldSpec` 可选属性：`group`（必须引用已声明的 `groups[].id`）、`description`、`placeholder`、`default`、`min`、`max`、`step`、`unit`、`live`、`readonly`、`options`（字符串或 `{ "value": string|number, "label": string }` 数组）。
- `secretState[key]`（`secretFieldState`）：`{ "configured": bool, "source"?: "file" | "env", "maskedHint"?: string }`。严禁在 `values` 中返回任何明文密钥。
- Studio Admin 代理层自动注入 `fileRevision` 与 `resolvedConfigPath`（离线模式下另行注入 `offlineMode: true` 与 `capabilities`）。

### 6.2 `POST /ext/v1/admin/tune` 与 `POST /ext/v1/companion/tune`

- 请求体（`tuneRequest`）：扁平 JSON 补丁，可附带单调递增整数 `clientSeq >= 1`（如 `{"opacity": 0.65, "clientSeq": 14}`）。
- **严格单调丢弃铁律**：扩展维护 `lastAppliedSeq`。若收到 `clientSeq > 0 && clientSeq <= lastAppliedSeq`，**严禁修改内存状态**，并返回 `HTTP 200` 与 `tuneResponse`（`additionalProperties: false`）：
  ```json
  { "ok": true, "stale": true, "clientSeq": 14, "revision": 8, "state": { "opacity": 0.65 } }
  ```
- 否则仅更新内存状态（绝不写盘），推进 `lastAppliedSeq` 与 `revision`，返回 `stale: false`。

### 6.3 `POST /ext/v1/admin/action`

- 请求（`adminActionRequest`）：`{ "actionId": "<id>", "draftValues"?: { ... } }`。
- 响应（`adminActionResponse`）：`{ "ok": true, "message": "...", "fieldErrors"?: { ... }, "refreshSchema"?: true }`。

### 6.4 `POST /ext/v1/admin/validate` 与 `POST /ext/v1/admin/reload`

- **`POST /ext/v1/admin/validate`**（零写盘委托渲染 + 只写三态密钥）：
  - 请求（`adminValidateRequest`）：`{ "values": { ... }, "currentDiskText": "<磁盘 UTF-8 原文>", "clearSecrets"?: ["apiKey"] }`。
  - Studio 在全局写锁之外读取 `currentDiskText` 及其 CAS 版本，避免慢插件长时间占锁。
  - 扩展校验 `values`，以 `currentDiskText` 为基线保留全部未暴露高级字段与注释，对 `secret` 字段执行三态处理（`clearSecrets` 清空 / 非空覆写 / 空串保留原盘值，严禁将环境变量密钥写入磁盘），并返回 `adminValidateResponse`：
    ```json
    { "valid": true, "renderedText": "...", "hasSecrets": true, "normalizedValues": { ... } }
    ```
  - **`0600` 永不降权兜底**：只要命中 `configMode == "0600"`、`hasSecrets`、`clearSecrets` 非空、Schema 含 `secret` 字段、现有文件已为 `0600` 或请求包含敏感键名之一，Studio 均以 `0600` 权限（POSIX）原子写入并开启 CAS `409` 自动脱敏。
- **`POST /ext/v1/admin/reload`**（规范路径全量广播与零密钥铁律）：
  - 请求（`adminReloadRequest`）：`{ "configPath": "<解析后路径>" }`。
  - 落盘成功后，Studio 向所有 `configFile` 规范路径（`EvalSymlinks`）与目标文件一致的活跃扩展广播（不限 `pluginId`）；若经离线助手保存，亦同步向该离线助手发送重载。
  - 响应（`adminReloadResponse`，`additionalProperties: false`）：必填 `{ "ok": true }`，可选 `"message"`（字符串）、`"revision"`（`>= 0` 整数）与 `"state"`（JSON 对象）：
    ```json
    { "ok": true, "message": "已重载配置", "revision": 9, "state": { "enabled": true } }
    ```
  - **强制零密钥铁律**：可选 `"state"` 对象**严禁包含任何明文密钥、API Key、令牌或敏感凭据**；同时 Studio 代理层绝不向浏览器透传 `/ext/v1/admin/reload` 响应体。

---

## 7. Companion 手机副屏协议与三大正交中立原语

### 7.1 共享契约与防竞态状态

1. **统一状态键 `key`**：`statusMetric`、`quickActions` 及全部 `controls.*` 控件统一通过 `key` 引用 `state[key]`（禁用旧版 `stateKey`）。
2. **防竞态状态信封**：`GET /ext/v1/companion/state`（`companionStateResponse`）必须返回 `{ "revision": <int >= 0>, "state": { ... } }`，与 `state.changed` SSE 共享单调 `revision`，前端自动丢弃更旧版本。
3. **副屏变更请求与响应**：
   - `POST /ext/v1/companion/action`（`companionActionRequest`）：`{ "actionId": "<id>", "value"?: <any>, "itemId"?: "<id>", "target"?: "<id>" }`。
   - `POST <selectEndpoint>`（`companionSelectRequest`）：`{ "id": "<id>", "target"?: "...", "parentId"?: "...", "parentTitle"?: "...", "title"?: "...", "badge"?: "..." }`。
   - 二者均返回 `companionMutationResponse`：`{ "ok": true, "message"?: "...", "refreshView"?: true, "revision"?: <int >= 0>, "state"?: { ... } }`。
4. **共享空态 `emptyState`**（`browser` 与 `feed` 共用）：
   ```json
   {
     "kind": "empty",
     "title": "可选标题",
     "message": "暂无匹配内容。",
     "action": { "label": "去选择", "switchToTabId": "browse", "targetId": "remote" }
   }
   ```
   - `kind`：`"empty" | "unlinked" | "ambiguous"`。
   - `action` 使用 `oneOf`：仅允许 `switchToTabId`（可选 `targetId`）或 `actionId`，**严禁包含任意 URL**。
5. **类型化小写富文本 `richText`**（零 `dangerouslySetInnerHTML`）：
   - `{ "nodes": RichTextNode[] }`，每个节点 `kind` 为以下四种之一：
     - `"text"`：`{ "kind": "text", "text": "..." }`
     - `"link"`：`{ "kind": "link", "url": "https://...", "text"?: "...", "children"?: [...] }`（`url` 须匹配 `^https?://`，渲染强加 `rel="noopener noreferrer"`）
     - `"image"`：`{ "kind": "image", "url": "https://...", "alt"?: "..." }`（`url` 须匹配 `^https?://`，渲染强加 `referrerPolicy="no-referrer"`）
     - `"styled"`：`{ "kind": "styled", "style": "bold"|"italic"|"underline"|"strike"|"code"|"quote"|"masked"|"muted"|"color"|"size", "value"?: "...", "children": [...] }`（仅允许安全 hex/具名色，`size` 限 `10..32`）
6. **未知原语安全降级**：遇到超出 3 原语范围的 `primitive` 时，Companion 渲染「请升级 Studio」占位卡片，绝不白屏崩溃。

### 7.2 Companion 清单与三大冻结原语

`GET /ext/v1/companion/manifest`（`companionManifestResponse`）返回：
- 必填：`protocolVersion: "ext-v1"`、`schemaVersion: 1`、`pluginId`、`displayName`、`tabs[]`。
- 可选：`statusMetric`（`{ key, label, unit? }`）、`quickActions[]`（`{ actionId, key?, value?, onLabel, offLabel? }`）。

`tabs[]` 中每个标签页（`companionTab`）声明 `id`、`label` 及三大正交原语之一（永不开放任意 WebView）：

#### 原语 1：`controls`（实时状态仪与调参面板）
可选控件数组（均以 `key` 绑定状态）：
- `metrics[]`：`{ key, label, unit? }`
- `toggles[]`：`{ key, label?, onLabel, offLabel }`
- `sliders[]`：`{ key, label, min, max, step (> 0), format?: "percent"|"number", unit? }`
- `selects[]`：`{ key, label, options: optionChoice[] }`
- `steppers[]`：`{ key, label, actionId, step (> 0), unit? }`
- `actions[]`：`{ actionId, label, value?, variant?: "default"|"primary"|"danger" }`

#### 原语 2：`browser`（可搜索、可分页、可钻取的树与列表）
- 标签页配置：`browseEndpoint`、`selectEndpoint`，可选 `targets[]`（`{ id, label, searchable?, initialLoad?, placeholder?, switchToTabId? }`），或顶层 `title`、`searchable`、`initialLoad`、`placeholder`、`switchToTabId`。
- 拉取：`GET <browseEndpoint>?target=<t>&q=<kw>&parentId=<id>&cursor=<c>` 返回 `browseResponse`：
  `{ status: "loading"|"ready"|"empty"|"error", header?, nextCursor?, emptyState?, error?, items: BrowseNode[] }`。
- `BrowseNode`：`{ id, title, subtitle?, badge?, expandable?, active?, actions?: EntryAction[] }`（每行最多 2 个动作；`EntryAction` 含 `{ actionId, label, variant?, confirmText? }`）。
- 选中叶子节点向 `selectEndpoint` 提交 `companionSelectRequest`；点击行内动作向 `/ext/v1/companion/action` 提交带 `itemId` 的 `companionActionRequest`。

#### 原语 3：`feed`（富文本信息流 + 可选主从详情阅读器）
统一承载评论讨论、长评/Show Notes、时间戳笔记、歌词批注与动态流：
- 标签页配置：`endpoint`、可选 `detailEndpoint`（声明即开启主从详情抽屉）、可选 `sortOptions[]`（`{ value, label }`）、可选 `maskedToggle?: boolean`（全局控制 `styled(style="masked")` 剧透/遮罩显隐）。
- 列表拉取（`GET <endpoint>?sort=...&cursor=...&refresh=1`）返回 `feedResponse`：
  `{ status: "loading"|"ready"|"empty"|"error", header?, sortMode?, total?, nextCursor?, emptyState?, error?, items: FeedEntry[] }`。
- `FeedEntry`：
  ```json
  {
    "id": "entry-1",
    "title": "可选标题",
    "subtitle": "可选作者 / 来源",
    "timestamp": 1734912000,
    "badge": "00:45",
    "metrics": ["42 赞", "12 条回复"],
    "summary": "列表态纯文本摘要",
    "body": { "nodes": [{ "kind": "text", "text": "..." }] },
    "hasDetail": true,
    "children": [
      { "id": "child-1", "subtitle": "回复者", "timestamp": 1734912010, "body": { "nodes": [] } }
    ],
    "actions": [{ "actionId": "jump", "label": "跳转", "variant": "default" }]
  }
  ```
  - `children` 采用非递归 `FeedChildEntry[]`（严格限深 `<= 1`）；父级与子级每项最多 2 个 `actions`。
- 详情拉取（`GET <detailEndpoint>?id=<id>`）返回 `feedDetailResponse`：
  `{ status: "ready"|"error", entry?: FeedEntry, error?: string }`。

---

## 8. 契约合规自检（`mpvhub ext-check`）

对任意运行中的扩展执行一键只读契约自检（绝不删除运行态注册文件）：

```bash
mpvhub ext-check [--runtime-dir=<dir>] [--json] [windowId|pluginId|serviceId]
```

`ext-check` 自动校验以下 11 项：
1. `<runtimeDir>/instances/<id>.json` 为纯传输记录（不含旧版 `extensions[]`）且权限为 `0600`（POSIX）。
2. `ValidateRPCTransport` 传输安全规则全部通过。
3. 配置了 `rpcSecret` 时，无鉴权访问 `GET /ext/v1/health` 返回 `HTTP 401`。
4. `GET /ext/v1/health` 返回合法的 `protocolVersion: "ext-v1"`、匹配的 `instanceId`/`startedAt`、`extensions[]` 及合法的 BCP-47 `displayNameL10n`。
5. `GET /ext/v1/admin/schema` 返回扁平 `fields[]`（拒绝旧版嵌套 `groups[].fields[]`）、合法字段类型、无悬空 `group` 引用，并正确响应 `X-Mpvhub-Locale: zh-CN`。
6. `POST /ext/v1/admin/tune` 在重复/乱序 `clientSeq` 下返回 `HTTP 200` 且 `stale: true`。
7. `POST /ext/v1/admin/validate` 在 `renderedText` 中保留注入 `currentDiskText` 的未知哨兵键。
8. `POST /ext/v1/admin/reload` 返回 `HTTP 200` 且严格符合 `adminReloadResponse`（必填布尔 `ok`，可选 `message`/`revision`/`state`，拒绝任何未定义字段）。
9. `GET /ext/v1/companion/manifest` 仅使用 3 个中立原语（`controls`、`browser`、`feed`）且不含禁用旧字段（`stateKey`、`spoilerToggle`、`hasSpoiler`、`thread-list`、`article-list`）。
10. `GET /ext/v1/companion/state` 返回 `{ revision, state }` 信封。
11. 当 `capabilities.events` 为 true 时，`GET /ext/v1/events` 返回 `HTTP 200` 与 `Content-Type: text/event-stream`。
