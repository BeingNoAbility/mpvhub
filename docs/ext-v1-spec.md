# `mpvhub` `ext-v1` 运行时扩展协议规范

> **协议版本**：`ext-v1` · **UI Schema 版本**：`schemaVersion: 1` · **配套 JSON Schema**：[`docs/schemas/ext-v1.schema.json`](schemas/ext-v1.schema.json)
>
> 本协议基于零依赖的本地 **HTTP/1.1 + UTF-8 JSON**（可选 SSE 事件流），完全领域中立，支持任何编程语言（Go / Python / Rust / Node.js 等）接入 `mpvhub Studio`（桌面端控制面）与 `Companion`（局域网手机副屏）。

---

## 1. 设计原则、进程模型与单一真相注册

1. **窗口与扩展物理分离**：
   - `role: "mpv"` 表示一个活跃的 `mpv` 窗口（仅含 `mpvPid` + `mpvSocket`）。
   - `role: "extension"` 表示一个独立的 L3 扩展进程，通过相同的 `mpvPid` 自动聚合到对应的 `WindowGroup` 下。
   - **单窗口支持 N 个扩展、单进程亦支持多扩展**：Studio 通过 `(windowId, pluginId)` 精确寻址，且在所有业务 RPC 请求头强制透传 `X-Mpvhub-Plugin-Id`。
2. **窗口播控归 Studio**：窗口播放控制（`/api/companion/instances/{winId}/playback`）与基础播放状态永远由 Studio 直连 `mpvSocket` 负责，插件仅维护自己的领域状态。
3. **插件零磁盘写权**：插件不得直接写入用户的 `script-opts/` 配置文件；落盘由 Studio 统一经 CAS 乐观锁 + 快照 + `0600` 权限兜底完成。
4. **纯传输注册文件 + `/health` 单一真相**：
   - `<runtimeDir>/instances/<instanceId>.json`（`0600` 原子写入）**仅存传输与身份信息**，不再重复写入 `extensions[]`；坚持**启动写一次、退出删一次**。
   - **`GET /ext/v1/health`** 是 `extensions[]` 声明的**唯一真相源**：Studio 内存 `RuntimeIndex` 仅在首次按 `(instanceId, startedAt)` 登记时读取、校验并缓存 `extensions[]`，后续后台轻探活仅验 HTTP `200` 与身份匹配。
5. **去中心化与可脱离运行**：支持两种对等接入方式——原生直连 HTTP（Go/Rust 重插件）或可选托管包装器 **`mpvhub ext-serve`**（跨语言零样板）。即便用户卸载 `mpvhub`，扩展的核心播放能力仍可在原版 `mpv` 下独立运行。

---

## 2. 传输层、安全门禁与 `mpvhub ext-serve`

### 2.1 传输安全铁律（`ValidateRPCTransport` 强制执行）

| 传输 (`rpcNetwork`) | 适用平台 | 强制安全要求 |
| --- | --- | --- |
| **`"unix"`** | Linux / macOS | 路径长度 **`<= 100` 字节**，规范化后严格位于 `0700` `<runtimeDir>` 内（无 `..` / 符号链接逃逸），连接前验证 `ModeSocket` 且权限 `0600`；可选携带 `rpcSecret` |
| **`"tcp"`** | 全平台（跨语言首选，Windows 必选） | `rpcAddr` **必须为回环 IP 字面量**（`127.0.0.1:<port>` 或 `[::1]:<port>`，拒绝 `localhost` / 非回环），且 `rpcSecret` **必填 `>= 64` 位十六进制字符串**（>= 32 字节随机数） |

- **恒定时间鉴权**：`rpcSecret` 非空时，Studio 每次请求均携带 `Authorization: Bearer <rpcSecret>`；插件须以恒定时间比较校验，失败返回 `HTTP 401`。
- **禁止重定向**：Studio RPC 客户端强制禁止跟随任何 `3xx` 重定向。
- **内存热索引与 Keep-Alive**：Studio 通过 `RuntimeIndex`（目录 mtime + 2s 后台轻探活 + 每实例 Keep-Alive 连接池）提供 O(1) 内存路由，请求路径零全量扫盘与 Ping 风暴；仅在 OS 确认进程已死亡或 JSON 损坏时才清理注册文件。

### 2.2 一等可选跨语言托管器：`mpvhub ext-serve`
为消除 Python / Node.js / Rust 开发者在 Windows Named Pipe、进程看门狗与 `0600` 原子注册上的跨平台样板负担，宿主提供可选包装命令：

```bash
mpvhub ext-serve \
  --mpv-pid <pid> \
  --mpv-socket <sock> \
  --mpv-config-dir <dir> \
  -- <cmd> [args...]
```

- **二进制发现顺序（解决 Windows 非 `PATH` 场景）**：Studio 启动 `mpv` 时注入环境变量 `MPVHUB_BIN`，并在 `~~/.mpvhub/host.json` 写入 `mpvhub` 二进制绝对路径；Lua 桥按 **`MPVHUB_BIN` → `~~/.mpvhub/host.json` → `PATH("mpvhub")`** 查找 `mpvhub`。若未命中（用户未装或已卸载 `mpvhub`），Lua 桥直接拉起 `<cmd>`（`shutdown` 时以 `mp.abort_async_command` 回收）；子进程检测到无 `MPVHUB_EXT_READY_FILE` 即以无头模式运行核心播放功能（仅 Studio 专有扩展弹出一次性双语 OSD 提示）。
- **零端口竞态 / 零 stdout 污染握手**：
  1. `ext-serve` 生成 64-hex `rpcSecret` 与 `0600` 临时就绪文件，向子进程注入环境变量：
     `MPVHUB_EXT_PROTOCOL=ext-v1`、`MPVHUB_EXT_SECRET`、`MPVHUB_EXT_READY_FILE`、`MPVHUB_INSTANCE_ID`、`MPVHUB_STARTED_AT`（Unix 毫秒时间戳）、`MPVHUB_RUNTIME_DIR`、`MPVHUB_MPV_PID`、`MPVHUB_MPV_SOCKET`（已归一化 Windows `\\.\pipe\`）、`MPVHUB_MPV_CONFIG_DIR`。子进程须在 `GET /ext/v1/health` 中原样回显 `MPVHUB_INSTANCE_ID` 与 `MPVHUB_STARTED_AT`（若自生成启动时间戳，须一并写入就绪文件的可选 `startedAt` 字段）。
  2. 子进程自行 `bind 127.0.0.1:0`，随后向 `MPVHUB_EXT_READY_FILE` 原子写入：
     ```json
     { "rpcNetwork": "tcp", "rpcAddr": "127.0.0.1:45678" }
     ```
     （可选附带 `"startedAt": <unix-ms>` 覆盖宿主生成的 `MPVHUB_STARTED_AT`）。
  3. `ext-serve` 调用 `GET /ext/v1/health` 验证身份（`instanceId`、`startedAt`）与 `extensions[]` 合法后，原子落盘 `0600` 注册文件 `<runtimeDir>/instances/<instanceId>.json`。
- **离线管理模式（`MPVHUB_EXT_MODE=admin-only`，可选）**：若包清单声明了 `extension.adminEntry: { kind: "binary" | "python", path: "scripts/..." }`（无 `args`），用户未启动 `mpv` 而在 Studio 点击该插件设置时，Studio 经 4 重安全校验（已启用、归属 `lp.Files`、`EvalSymlinks` 位于 `scripts/` 内、非 `local-dev` 校验 SHA-256）后按需拉起子进程并传入 `MPVHUB_EXT_MODE=admin-only` 与 `--admin-only`（Python 强制 `-I -B`）。离线模式复用同一套 `MPVHUB_EXT_SECRET` + `MPVHUB_EXT_READY_FILE` 握手与 `/ext/v1/health` + `/ext/v1/admin/{schema,validate,reload,action}` 路由，**绝不写入 `instances/<id>.json`**、物理禁用 `/tune` 与全部 Companion 路由、由宿主按 LRU 上限与空闲时间自动回收，并在升级/停用/卸载或切换配置目录前强制回收。
  4. `ext-serve` 统一托管跨平台 **`mpv` IPC 冷启动重试（5s）+ 长连接 EOF 监听 + 父进程存活兜底**；Lua 桥拉起 `ext-serve` 时应使用 `detach = true`（让 `mpv` 退出时不强杀守护器，由 `ext-serve` 有序删注册文件并回收子进程树）；即便遭遇强杀，Linux 通过 `Pdeathsig: SIGTERM`、Windows 通过 Job Object（`KILL_ON_JOB_CLOSE`）、macOS 通过进程组与 `stdin` 管道 EOF 彻底杜绝僵尸进程。

---

## 3. 注册文件与统一代理请求头

### 3.1 纯传输注册文件（`<runtimeDir>/instances/<instanceId>.json`，`0600`）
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

### 3.2 统一代理请求头（Studio → Extension）
除 `GET /ext/v1/health`（服务级）外，Studio 向扩展发起的全部 `/ext/v1/admin/*`、`/ext/v1/companion/*` 与 `/ext/v1/events` 请求均强制携带：
- **`X-Mpvhub-Plugin-Id: <pluginId>`**：单进程托管多扩展时的权威路由标识；
- **`X-Mpvhub-Locale: <BCP-47>`**（如 `zh-CN` / `en`）：扩展据此直接返回本地化文案；Studio 缓存键自动包含 locale，用户在 WebUI 切换语言时自动刷新。

---

## 4. 固定规范路由总表与错误信封

### 4.1 统一错误信封（非 2xx 或校验失败）
```json
{
  "code": "validation_failed",
  "error": "人类可读错误摘要",
  "fieldErrors": { "proxyUrl": "必须为 http:// 或 socks5:// 地址" },
  "errors": ["可选详细错误列表"]
}
```

### 4.2 固定规范路由总表

| 方法与固定路径 | 所需 Capability | 所属平面 | 说明 |
| --- | --- | --- | --- |
| `GET /ext/v1/health` | 必填（全部扩展） | 探活与发现 | 返回 `{ ok: true, protocolVersion: "ext-v1", instanceId, startedAt, extensions: [...] }` |
| `GET /ext/v1/events` | `events`（可选） | 双向推送 | 可选 SSE 事件流（单事件 `<= 16 KiB`），由 Studio 合流进单一前端总线 |
| `GET /ext/v1/admin/schema` | `adminSchema` | 仅 Admin | 返回扁平 `fields[]` + 可选 `groups[]`、实时状态项、动作按钮、非敏感值与 `secretState` |
| `POST /ext/v1/admin/tune` | `adminTune` | 仅 Admin | 扁平 JSON 内存调参，严格 `clientSeq` 单调丢弃（绝不写盘） |
| `POST /ext/v1/admin/action` | `adminAction` | 仅 Admin | 执行扩展动作（如测试连接、清理缓存） |
| `POST /ext/v1/admin/validate` | `adminSave` | 仅 Admin | 接收 `currentDiskText` 校验并渲染任意 UTF-8 配置全文 `renderedText` |
| `POST /ext/v1/admin/reload` | `adminSave` | 仅 Admin | Studio 落盘后向同规范路径（`EvalSymlinks`）全部活跃扩展广播热重载 |
| `GET /ext/v1/companion/manifest` | `companionManifest` | Companion | 声明副屏 3 原语 Tab、状态指标与快捷动作 |
| `GET /ext/v1/companion/state` | `companionState` | Companion | 返回 `{ revision, state }`（单调 `revision` 防慢轮询回写） |
| `POST /ext/v1/companion/tune` | `companionTune` | Companion | 副屏调参（严格 `clientSeq` 单调丢弃） |
| `POST /ext/v1/companion/action` | `companionAction` | Companion | 副屏动作/步进器/行内动作触发 |
| `GET\|POST /ext/v1/companion/<name>` | 白名单精确匹配 | Companion | 供 `browser` / `feed` 使用的数据端点（精确匹配 `^(GET\|POST) /ext/v1/companion/[a-z0-9][a-z0-9_-]{0,63}$`） |

> Companion 代理层物理拒绝 `/admin/` 与 `/config/`，并在 LAN 发现响应中自动剥离本地路径、密钥与 `admin*` 能力。

---

## 5. `GET /ext/v1/health` 与 `GET /ext/v1/events`（反向推送）

### 5.1 `GET /ext/v1/health`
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
      "configFile": "script-opts/my_plugin.json",
      "configMode": "0600",
      "capabilities": {
        "adminSchema": true, "adminTune": true, "adminSave": true, "adminAction": true,
        "companionManifest": true, "companionState": true, "companionTune": true,
        "companionAction": true, "events": true
      },
      "allowedCompanionRoutes": [
        "GET /ext/v1/companion/browse",
        "POST /ext/v1/companion/select"
      ]
    }
  ]
}
```
- `configFile` 须匹配 `^script-opts/[A-Za-z0-9._/-]+$` 且严禁包含 `..`。

### 5.2 可选反向事件流 `GET /ext/v1/events`（SSE）
- 声明 `capabilities.events: true` 时启用；`Content-Type: text/event-stream`，单事件载荷上限 `16 KiB`，建议 25s 发送 `: ping` 心跳。
- 仅允许 3 种轻量通知事件：
  - `event: state.changed` → `{"pluginId":"acme/my-plugin","revision":12,"patch":{"opacity":0.75}}`
  - `event: view.invalidated` → `{"pluginId":"acme/my-plugin","viewIds":["feed_main"]}`
  - `event: schema.invalidated` → `{"pluginId":"acme/my-plugin"}`
- **宿主合流架构**：Studio 仅在存在活跃前端订阅时按需为每个扩展维持 **1 条**上游 SSE，并合流转推至现有单条 `/api/admin/events` 与 `/api/companion/events` 总线，绝不让浏览器直连扩展；未启用 `events` 的简单扩展零成本回退轮询 + `refreshView: true`。

---

## 6. Admin 端点详述（L2/L3 统一扁平 `FieldSpec`）

### 6.1 `GET /ext/v1/admin/schema`
采用与 L2 `optionsSchema` **完全同构的扁平 `fields[]` + 可选 `groups[]`**（前端 `StorePanel` 与 `ExtPanel` 共享同一 `FormRenderer`）：
```json
{
  "protocolVersion": "ext-v1",
  "schemaVersion": 1,
  "pluginId": "acme/my-plugin",
  "displayName": "My Plugin",
  "configFile": "script-opts/my_plugin.json",
  "configMode": "0600",
  "statusItems": [{ "label": "Status", "value": "Connected" }],
  "actions": [
    { "id": "test_conn", "label": "Test Connection", "variant": "default", "passDraftValues": true }
  ],
  "values": { "enabled": true, "opacity": 0.85, "apiKey": "" },
  "secretState": {
    "apiKey": { "configured": true, "source": "file", "maskedHint": "••••1234" }
  },
  "groups": [
    { "id": "general", "label": "General" },
    { "id": "auth", "label": "Credentials", "collapsible": true }
  ],
  "fields": [
    { "key": "enabled", "group": "general", "label": "Enabled", "type": "bool", "default": true, "live": true },
    { "key": "opacity", "group": "general", "label": "Opacity", "type": "range", "min": 0.1, "max": 1.0, "step": 0.05, "live": true },
    { "key": "apiKey", "group": "auth", "label": "API Key", "type": "secret", "description": "Saved with 0600; leave blank to keep existing" }
  ]
}
```
- **9 种统一控件类型**：`bool`、`number`、`range`、`string`、`secret`、`color`、`select`、`tags`、`keybinding`。
- Studio Admin 代理层自动注入 `fileRevision` 与 `resolvedConfigPath` 供前端 CAS 保存使用。

### 6.2 `POST /ext/v1/admin/tune` & `POST /ext/v1/companion/tune`（严格 `clientSeq` 单调丢弃）
- 请求体为扁平 JSON，可携带单调递增整数 `clientSeq >= 1`：`{ "opacity": 0.65, "clientSeq": 14 }`。
- **单调防乱序铁律**：插件维护 `lastAppliedSeq`；若收到 `clientSeq > 0 && clientSeq <= lastAppliedSeq`，**严禁修改运行状态**，返回 `HTTP 200 {"ok":true,"stale":true,"clientSeq":<lastAppliedSeq>,"revision":<rev>,"state":{...}}`。

### 6.3 `POST /ext/v1/admin/validate`、`reload` 与 `action`
- **`validate`（零写盘委托渲染 + `secret` 写只三态）**：Studio 锁外读取磁盘原文 `currentDiskText` 随 `{ values, currentDiskText, clearSecrets? }` 发往插件；插件以 `currentDiskText` 为基线保留全部未暴露高级字段与注释，对 `secret` 执行三态（`clearSecrets` 清空 / 非空覆写 / 空串保留原盘值，严禁落盘环境变量密钥），返回 `{ valid: true, renderedText, hasSecrets }`。
- **`0600` 永不降权兜底**：只要命中 `configMode == "0600"`、`hasSecrets`、`clearSecrets` 非空、Schema 含 `secret` 字段、原磁盘文件已是 `0600` 或敏感键名之一，Studio 强制以 `0600` 原子落盘且 CAS 409 自动脱敏。
- **`reload` 全量广播**：落盘后 Studio 向所有规范路径（`EvalSymlinks`）匹配同一配置文件的活跃扩展（不限 `pluginId`）广播 `{ "configPath": "..." }`。扩展返回 `{ "ok": true }`，并可附带可选字段 `"message"`（字符串）、`"revision"`（`>= 0` 的单调整数）与 `"state"`（对象）；**强制安全铁律：可选的 `"state"` 对象严禁包含任何明文密钥或敏感凭据（零密钥原则，且 Studio 代理层绝不向浏览器透传 `/admin/reload` 响应体）**。

---

## 7. Companion 手机副屏协议与 3 个正交中立原语

### 7.1 共享底座与防竞态契约
1. **统一状态键 `key`**：`statusMetric`、`quickActions`、`controls.*` 全线统一使用 `key` 指向 `state[key]`。
2. **防竞态状态信封**：`GET /ext/v1/companion/state` 必须返回 `{ "revision": 12, "state": { ... } }`，`revision` 与 `state.changed` SSE 事件同单调序，前端自动丢弃更旧 `revision`。
3. **动态 `EmptyState`**（`browser` 与 `feed` 共享）：
   ```json
   {
     "kind": "empty | unlinked | ambiguous",
     "title": "可选标题",
     "message": "提示文案",
     "action": { "label": "去选择", "switchToTabId": "browse", "targetId": "remote" }
   }
   ```
   `action` 仅允许 `switchToTabId`（可选 `targetId`）或 `actionId`，**严禁包含任意 URL**。
4. **类型化小写 `RichText`**（零 `dangerouslySetInnerHTML`）：
   - `nodes`: `kind` 为 `"text"` | `"link"`（`url` 必须 `^https?://`，渲染强加 `rel="noopener noreferrer"`）| `"image"`（`url` 必须 `^https?://`，`referrerPolicy="no-referrer"`）| `"styled"`（`style` 仅允许小写 `"bold" | "italic" | "underline" | "strike" | "code" | "quote" | "masked" | "muted" | "color" | "size"`；`color` 仅允许 hex/安全具名色，`size` 限 `10–32`）。
5. **未知原语降级**：遇到超出 3 原语的 `primitive` 时，前端渲染「请升级 Studio」占位卡，绝不白屏。

### 7.2 三大正交原语（冻结 3 原语，永不开 WebView）

#### 原语 1：`controls`（实时状态仪与调参面板）
- 全部可选数组均使用统一 `key`：`metrics`（`{ key, label, unit? }`）、`toggles`（`{ key, label?, onLabel, offLabel }`）、`sliders`（`{ key, label, min, max, step, format?: "percent"|"number", unit? }`）、`selects`（`{ key, label, options }`）、`steppers`（`{ key, label, actionId, step, unit? }`）、`actions`（`{ actionId, label, value?, variant? }`）。

#### 原语 2：`browser`（可搜索、可分页、可钻取的通用树与列表）
- Tab 配置：`browseEndpoint`、`selectEndpoint`、可选 `targets[]`（或顶层 `searchable`/`initialLoad`/`placeholder`/`switchToTabId`）。
- 拉取：`GET <browseEndpoint>?target=<t>&q=<kw>&parentId=<id>&cursor=<c>` → `{ status: "loading|ready|empty|error", header?, nextCursor?, emptyState?, error?, items: BrowseNode[] }`。
- `BrowseNode`：`{ id, title, subtitle?, badge?, expandable?, active?, actions?: EntryAction[] }`（每行最多 2 个动作）。
- 选中叶子触发 `POST <selectEndpoint>`；行内动作触发 `POST /ext/v1/companion/action`。

#### 原语 3：`feed`（富文本信息流 + 可选主从详情阅读器）
统一承载评论/讨论、长文/Show Notes、时间戳笔记、歌词批注、动态流等全部富文本场景：
- Tab 配置：`endpoint`、可选 `detailEndpoint`（声明即开启主从详情抽屉与离线只读保活）、可选 `sortOptions[]`、可选 `maskedToggle?: boolean`（控制 `styled(style="masked")` 遮罩全局显隐）。
- 列表响应（`GET <endpoint>?sort=...&cursor=...&refresh=1`）：
  `{ status: "loading|ready|empty|error", header?, sortMode?, total?, nextCursor?, emptyState?, error?, items: FeedEntry[] }`
- `FeedEntry`：
  ```json
  {
    "id": "entry-1",
    "title": "可选标题（长文/笔记）",
    "subtitle": "可选元信息（作者/来源）",
    "timestamp": 1734912000,
    "badge": "00:45",
    "metrics": ["♥ 42", "12 replies"],
    "summary": "列表态纯文本摘要",
    "body": { "nodes": [{ "kind": "text", "text": "..." }] },
    "hasDetail": true,
    "children": [
      { "id": "child-1", "subtitle": "回复者", "timestamp": 1734912010, "body": { "nodes": [] } }
    ],
    "actions": [{ "actionId": "jump", "label": "跳转", "variant": "default" }]
  }
  ```
  - `children` 为非递归 `FeedChildEntry[]`（Schema 严格限深 `<= 1`）。
- 详情响应（`GET <detailEndpoint>?id=<stringId>`）：`{ status: "ready|error", entry?: FeedEntry, error?: string }`。

---

## 8. 契约合规自检（`mpvhub ext-check`）

运行 `mpvhub ext-check [--runtime-dir=<dir>] [--json] [windowId|pluginId]` 一键校验：`0600` 传输注册文件、无鉴权 `401`、`GET /ext/v1/health` 扩展声明、`X-Mpvhub-Plugin-Id`/`X-Mpvhub-Locale` 响应、扁平 `AdminSchema`、`clientSeq` 乱序回 `stale: true`、`validate` 保留 `currentDiskText` 未知键、`{revision, state}` 与 3 原语 Schema 合规性。
