# `mpvhub` `ext-v1` 运行时扩展协议规范（v1.0 Frozen）

> **协议版本**：`ext-v1` · **UI Schema 版本**：`schemaVersion: 1` · **配套 JSON Schema**：[`docs/schemas/ext-v1.schema.json`](schemas/ext-v1.schema.json)
>
> 本协议基于零依赖的本地 **HTTP/1.1 + UTF-8 JSON**，支持任何编程语言（Go / Python / Rust / Node.js / Lua 等）接入 `mpvhub Studio`（桌面端控制面）与 `Companion`（局域网手机副屏）。

---

## 1. 设计原则与进程模型

1. **窗口与扩展物理分离**：
   - `role: "mpv"` 表示一个活跃的 `mpv` 窗口（由 `mpvhub.lua` 或 `mpvhub studio --attach-socket` 注册，仅含 `mpvPid` + `mpvSocket`）。
   - `role: "extension"` 表示一个独立的 L3 插件进程，通过相同的 `mpvPid` 自动聚合到对应的 `WindowGroup` 下。
   - **单窗口支持 N 个并发 L3 扩展**：每个扩展拥有独立进程与独立 `rpcNetwork/rpcAddr/rpcSecret`，Studio 通过 `(windowId, pluginId)` 精确寻址。
2. **窗口级状态归 Studio**：窗口播控（`/api/companion/instances/{winId}/playback`）与窗口基础状态（`paused` / `timePos` / `duration` / `volume` / `speed` / `mediaTitle`）**永远由 Studio 直连 `mpvSocket` 负责**。插件只维护自己的领域状态。
3. **零磁盘写权**：插件不得直接写入用户的 `script-opts/` 配置文件；落盘由 Studio 统一经 CAS 乐观锁 + 快照 + 权限保护（`0600`）完成。
4. **启动写一次、退出删一次**：扩展在启动完成监听后原子写入 `<runtimeDir>/instances/<instanceId>.json`，进程退出时删除该文件与自身 Unix Socket；**切集/切歌时禁止反复重写注册 JSON**。

---

## 2. 传输层与安全门禁

| 传输 (`rpcNetwork`) | 适用平台 | 强制安全要求 |
| --- | --- | --- |
| **`"unix"`** | Linux / macOS | 文件位于 `0700` 的 `<runtimeDir>` 内，Socket 文件权限 `0600`，全路径长度 **`<= 100` 字节**（建议命名 `r-<8hex>.sock`）；可选携带 `rpcSecret` |
| **`"tcp"`** | 全平台（跨语言一等支持，Windows 必选） | `rpcAddr` **必须为回环 IP 字面量**（`127.0.0.1:<port>` 或 `[::1]:<port>`，拒绝 `localhost`/非回环地址），且 `rpcSecret` **必填 `>= 64` 位十六进制字符串（>= 32 字节随机数）** |

- **认证头**：只要注册记录中 `rpcSecret` 非空，Studio 每次 RPC 请求都会携带 `Authorization: Bearer <rpcSecret>`；插件必须使用恒定时间比较校验，未通过返回 `HTTP 401`。
- **禁止重定向**：Studio 的 RPC 客户端强制不跟随任何 HTTP `3xx` 重定向。
- **探活不误删**：Studio 并发调用 `GET /ext/v1/ping`（超时 350ms）验证存活；仅当操作系统确认进程已死亡或 JSON 损坏时才清理注册文件，瞬时超时或调用方取消绝不删除存活插件文件。

---

## 3. 注册文件格式（`<runtimeDir>/instances/<instanceId>.json`）

文件权限须为 `0600`，通过同目录 `.tmp` + `rename` 原子写入：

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
  "startedAt": 1734912000000,
  "extensions": [
    {
      "protocolVersion": "ext-v1",
      "pluginId": "acme/my-plugin",
      "displayName": "My Plugin",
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
        "companionAction": true
      },
      "allowedCompanionRoutes": [
        "GET /ext/v1/companion/browse",
        "POST /ext/v1/companion/select"
      ]
    }
  ]
}
```

### 强校验规则
- `protocolVersion`：必填 `"ext-v1"`。
- `pluginId`：必填且必须匹配 `^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$`（严禁包含 `.`，上架市场时必须与包清单 `id` 严格一致）。
- `configFile`：可选，若提供必须位于 `script-opts/` 内且无路径穿越。
- `configMode`：可选，仅允许 `"0600"` 或 `"0644"`；含敏感字段的配置应声明 `"0600"`。
- `allowedCompanionRoutes`：仅声明自定义只读/写数据路由，**每条必须精确匹配 `^(GET|POST) /ext/v1/companion/[a-z0-9][a-z0-9_-]{0,63}$`**（严禁 `/*` 通配、严禁 `/admin/`、严禁路径参数拼接）。内置 4 个 Companion 规范路由由 `capabilities` 自动放行，无需重复列举。
- **LAN 脱敏**：Studio 向局域网 Companion 暴露实例列表时，自动裁剪 `configFile`、`configMode`、`capabilities.admin*` 与一切本地路径/密钥。

---

## 4. 统一错误信封与固定规范路由总表

### 4.1 统一错误信封（非 2xx 或校验失败）
```json
{
  "code": "validation_failed",
  "error": "人类可读错误摘要",
  "fieldErrors": {
    "networkProxyUrl": "代理地址必须为 http://host:port 或 socks5://host:port"
  },
  "errors": ["可选详细错误列表"]
}
```

### 4.2 固定规范路由总表（零自由路径配置）

| 方法与固定路径 | 所需 Capability | 所属平面 | 说明 |
| --- | --- | --- | --- |
| `GET /ext/v1/ping` | 必填（全部插件） | 内部探活 | 返回 `{ protocolVersion: "ext-v1", instanceId, startedAt, pluginId? }` |
| `GET /ext/v1/admin/schema` | `adminSchema` | 仅 Admin | 返回表单定义、实时状态项、动作按钮、非敏感值与 `secretState` |
| `POST /ext/v1/admin/tune` | `adminTune` | 仅 Admin | 单次 RPC 扁平 JSON 内存实时调参（绝不写盘） |
| `POST /ext/v1/admin/action` | `adminAction` | 仅 Admin | 执行插件动作（如测试连通性、清理缓存） |
| `POST /ext/v1/admin/validate` | `adminSave` | 仅 Admin | 校验并渲染任意 UTF-8 配置全文 `renderedText` |
| `POST /ext/v1/admin/reload` | `adminSave` | 仅 Admin | Studio 原子落盘后通知同规范路径全部实例热重载 |
| `GET /ext/v1/companion/manifest` | `companionManifest` | Companion | 声明副屏 Tab 原语、状态指标与快捷按钮 |
| `GET /ext/v1/companion/state` | `companionState` | Companion | 返回插件私有状态（不含 mpv 窗口播控字段） |
| `POST /ext/v1/companion/tune` | `companionTune` | Companion | 副屏滑块/开关/下拉实时调参（扁平 JSON） |
| `POST /ext/v1/companion/action` | `companionAction` | Companion | 副屏快捷按钮 / 步进器 / 动作按钮触发 |
| `GET\|POST /ext/v1/companion/<name>` | 白名单精确匹配 | Companion | 供 `browser` / `thread-list` / `article-list` 使用的数据端点 |

> Companion 代理层物理拒绝任何包含 `/admin/` 或 `/config/` 的路径，且严格校验 `isSafeRPCEndpoint`（禁止 `%`、`..`、`\`、`#`、`?` 出现在路径段中；参数一律走 Query String 或 POST Body）。

---

## 5. Admin 端点详述

### 5.1 `GET /ext/v1/admin/schema`
```json
{
  "protocolVersion": "ext-v1",
  "schemaVersion": 1,
  "pluginId": "acme/my-plugin",
  "displayName": "My Plugin",
  "configFile": "script-opts/my_plugin.json",
  "configMode": "0600",
  "statusItems": [
    { "label": "状态", "value": "已连接" }
  ],
  "actions": [
    {
      "id": "test_connection",
      "label": "测试连通性",
      "description": "校验当前草稿中的代理与密钥",
      "variant": "default",
      "passDraftValues": true
    }
  ],
  "values": {
    "enabled": true,
    "opacity": 0.85,
    "apiKey": ""
  },
  "secretState": {
    "apiKey": { "configured": true, "source": "file", "maskedHint": "••••1234" }
  },
  "groups": [
    {
      "id": "general",
      "title": "常规设置",
      "fields": [
        { "key": "enabled", "label": "启用", "type": "bool", "default": true, "live": true },
        { "key": "opacity", "label": "不透明度", "type": "range", "min": 0.1, "max": 1.0, "step": 0.05, "live": true },
        { "key": "apiKey", "label": "API Key", "type": "secret", "description": "0600 落盘，留空保留原值" }
      ]
    }
  ]
}
```

#### 冻结 8 种同构控件（与 L2 `optionsSchema` 共享字段定义）
- `bool`、`number`、`range`、`string`、`secret`、`color`（`#RRGGBB`/`#RRGGBBAA`）、`select`（`options: (string | { value, label })[]`）、`tags`（`string[]`，L3 专有）。
- 字段通用元数据：`key`, `label`, `description?`, `placeholder?`, `type`, `default?`, `min?`, `max?`, `step?`, `unit?`, `options?`, `live?`, `readonly?`。
  > 提示：`live: true` 仅用于安全可高频节流（100ms）的即时视觉/播控项（如透明度、倍速、开关）；自由路径、URL、正则类文本字段请勿标 `live: true`，避免输入半截时覆盖运行态。
- **插件 RPC 响应 vs Studio 代理注入字段**：插件 `GET /ext/v1/admin/schema` 仅需返回协议字段（含顶层 `secretState[key]`）；Studio Admin 代理层会额外注入 `fileRevision` 与 `resolvedConfigPath` 供前端 CAS 保存使用，插件无需自行构造。
- **向前兼容降级**：前端遇未知 `type` 自动以只读文本降级显示而不崩溃；遇 `schemaVersion > 1` 提示升级同时继续渲染已知字段。

### 5.2 `POST /ext/v1/admin/tune`
- 请求体为**扁平 JSON**（无需 `{ patch: ... }` 包装），可附带单调递增的 `clientSeq` 供客户端防乱序：
  ```json
  { "opacity": 0.65, "clientSeq": 14 }
  ```
- 插件仅更新内存态并立即刷新渲染，**严禁写盘**。

### 5.3 `POST /ext/v1/admin/action`
- 请求体：`{ "actionId": "test_connection", "draftValues": { ... } }`（仅当动作声明 `passDraftValues: true` 时传入 `draftValues`）。
- 响应体：`{ "ok": true, "message": "连接成功 (42ms)", "fieldErrors": {}, "refreshSchema": false }`。

### 5.4 `POST /ext/v1/admin/validate`（任意格式落盘 + `secret` 写只三态）
Studio 在持锁写盘前先读取目标文件 `currentDiskText` 并传给插件，插件**绝不自行读/写磁盘**（消除 CAS TOCTOU）：
- 请求体：
  ```json
  {
    "values": { "enabled": true, "opacity": 0.65, "apiKey": "" },
    "currentDiskText": "...",
    "clearSecrets": ["otherApiKey"]
  }
  ```
- **合并与安全铁律**：
  1. 以 `currentDiskText` 为基线解析并保留所有未暴露在表单中的高级字段（切勿用环境变量值回填基线）；
  2. 对 `type: "secret"` 字段严格执行**写只三态**：
     - 键在 `clearSecrets` 中 → 清空为空字符串；
     - `values[key]` 为非空字符串 → 写入新密钥；
     - `values[key]` 为空或省略 → 保留 `currentDiskText` 原磁盘值；
     - **环境变量注入的密钥绝不可写入磁盘**。
  3. 成功返回 `HTTP 200`：
     ```json
     {
       "valid": true,
       "renderedText": "<任意格式 UTF-8 完整文本，如 JSON / .conf / TOML / YAML>",
       "hasSecrets": true
     }
     ```
  4. 失败返回 `HTTP 400` + 统一错误信封（`valid: false`, `code`, `error`, `fieldErrors`, `errors`）。
- **落盘与 409 脱敏**：当 `configMode == "0600"` 或 `hasSecrets == true` 或 `clearSecrets` 非空时，Studio 强制以 `0600` 落盘，且 CAS `409 Conflict` 自动设置 `secretsRedacted: true` 隐藏磁盘原文与 Diff（前端复制草稿 JSON 亦自动剔除所有 `secret` 键）。

### 5.5 `POST /ext/v1/admin/reload`
- 请求体：`{ "configPath": "/abs/path/to/script-opts/my_plugin.json" }`。
- Studio 通过 `ListWindows` 匹配所有**规范路径（`EvalSymlinks`）相同**的活跃实例并逐一广播，汇总返回 `reloadedCount` 与 `reloadErrors`（若用户从 Store `script-opts` 表单修改了与 L3 扩展共享的同一个 `.conf`，Studio 亦自动触发同路径广播）。

### 5.6 守护进程安全注册与退出生命周期铁律（防 `detach=false` 脏残留与冷启动竞态）
1. **原子 `0600` 创建注册文件**：写入 `<runtimeDir>/instances/<instanceId>.<rand>.tmp` 时必须直接在创建时指定 `0600` 权限（如 Python `os.open(..., 0o600)`、Go `os.WriteFile(..., 0o600)`），再原子替换至 `<instanceId>.json`，严禁先 `0644` 写入再 `chmod` 泄露 `rpcSecret`。
2. **`mpv` IPC 冷启动重试（3–5 秒）+ EOF 退出监听**：多个 L3 脚本并发初始化 `input-ipc-server` 时存在毫秒级竞态，守护进程连接 `mpv` IPC 必须具备 3–5 秒退避重试；连上后保持长连接监听 EOF（`mpv` 退出或崩溃瞬间 `<5ms` 触发），并辅以 `parentPid` 轮询兜底。
3. **先 `Unregister` 再 `Shutdown`**：收到退出信号或 IPC EOF 时，第一动作必须立刻删除注册文件与 Unix Socket，再以短超时（`<=200ms`）关闭 HTTP 服务，防止 `mpv` 强杀导致脏文件（即便遭 `SIGKILL`，`runtimehub.ListLive()` 亦会在下次发现时按 PID 确认自动清理）。

---

## 6. Companion 手机副屏协议与 4 正交原语

### 6.1 强制规则
1. **实体 ID 全部使用 `string`**（禁止数字强类型假设），所有详情与子级钻取**一律通过 Query 参数（`?id=...`）或 POST JSON Body 传递**，严禁路径拼接。
2. **状态隔离与视图刷新**：窗口播控由 Studio 负责；插件仅通过 `GET /ext/v1/companion/state`、`POST /ext/v1/companion/tune`、`POST /ext/v1/companion/action`（`{ actionId, value? }`）维护自身状态。`POST /ext/v1/companion/action` 与 `selectEndpoint` 均可返回可选 **`refreshView: true`**，触发副屏自动按当前面包屑/筛选条件重拉当前 `browser`/`thread-list`/`article-list`（例如新增书签或切播更新 `active` 高亮）。
3. **未知原语降级**：若 `tab.primitive` 不在冻结 4 原语内，前端优雅展示升级提示。

### 6.2 `GET /ext/v1/companion/manifest`
顶层字段：`protocolVersion: "ext-v1"`、`schemaVersion: 1`、`pluginId`、`displayName`、`statusMetric?: { label, stateKey, unit? }`、`quickActions?: [{ actionId, stateKey?, value?, onLabel, offLabel? }]`、`tabs: Tab[]`。

### 6.3 四大正交原语（线缆契约）

#### 原语 1：`browser`（通用检索、列表选择与 N 级目录钻取）
适用场景：番剧/电影搜绑、字幕候选列表、Emby/SMB 目录浏览、SponsorBlock 片段跳转、歌词行定位。
- **Tab 配置**：`browseEndpoint`、`selectEndpoint`；可选多目标 `targets?: [{ id, label, searchable?, initialLoad?, placeholder?, switchToTabId? }]`；单模式插件可省略 `targets` 直接在 Tab 顶层配置 `searchable` / `initialLoad` / `placeholder` / `switchToTabId`。
- **拉取节点**：`GET <browseEndpoint>?target=<t>&q=<kw>&parentId=<id>`（`initialLoad: true` 时自动空词加载）
  ```json
  {
    "parentTitle": "可选父节点标题",
    "message": "可选提示文案",
    "items": [
      {
        "id": "node-1",
        "title": "主标题",
        "subtitle": "副标题",
        "badge": "4K HDR",
        "expandable": true,
        "active": false,
        "actions": [
          { "actionId": "enqueue_file", "label": "+队列", "variant": "default" }
        ]
      }
    ]
  }
  ```
  - `expandable: true` 时前端自动压入面包屑栈并继续钻取 `?parentId=<id>`（支持 1/2/N 级任意深度）；
  - 叶子节点点击触发 `POST <selectEndpoint>`：`{ target, id, parentId?, parentTitle?, title?, badge? }` → 响应 `{ ok, message?, refreshView?, state? }`（前端展示 `message`、同步更新 `extState`，当 `refreshView: true` 时自动重拉当前层级列表）；
  - 可选行内二级操作 `actions`（每行最多 **2 个**，`{ actionId, label, variant?: "default"|"primary"|"danger", confirmText? }`）：点击（若含 `confirmText` 先弹确认框）触发 `POST /ext/v1/companion/action` 并传入 `{ actionId, itemId: node.id, target? }`，支持同样返回 `refreshView: true` 立即回刷列表（例如单条删除书签、文件加入播放队列）。

#### 原语 2：`controls`（通用实时面板）
适用场景：弹幕微调、字幕样式/同步调节、音频均衡/增益、播放器插件开关与状态仪表。
- **Tab 配置**（全部可选）：
  - `metrics`: `[{ label, stateKey, unit? }]`（读取 `extState` 展示只读状态徽标）
  - `toggles`: `[{ key, onLabel, offLabel }]`（走 `POST /ext/v1/companion/tune`）
  - `sliders`: `[{ key, label, min, max, step, format?: "percent"|"number", unit? }]`（100ms 节流 + 800ms 拖拽防抖走 `/tune`）
  - `selects`: `[{ key, label, options: (string|{value,label})[] }]`（走 `/tune`）
  - `steppers`: `[{ label, stateKey, actionId, step, unit? }]`（走 `POST /ext/v1/companion/action`，`value: ±step`）
  - `actions`: `[{ actionId, label, value?, variant?: "default"|"primary"|"danger" }]`（走 `/action`）

#### 原语 3：`thread-list`（讨论流 / 评论 / 弹幕时间轴）
- **Tab 配置**：`endpoint`、可选 `sortOptions?: [{ value, label }]`、可选 `spoilerToggle?: boolean`、可选 `emptyMessage` / `conflictMessage` / `emptyActionLabel` / `emptyActionTabId` / `emptyActionTarget`。
- **响应**（`GET <endpoint>?sort=...&refresh=1`）：
  ```json
  {
    "status": "loading | ready | unmatched | conflict | error",
    "error": "",
    "metaLabel": "可选元信息",
    "total": 42,
    "items": [
      {
        "id": "1001",
        "author": "可选作者",
        "createdAt": 1700000000,
        "content": { "nodes": [{ "kind": "text", "text": "..." }], "hasSpoiler": false },
        "replies": [{ "id": "1002", "author": "回复者", "createdAt": 1700000010, "content": { "nodes": [], "hasSpoiler": false } }]
      }
    ]
  }
  ```
  > 富文本严格使用类型化 `RichText` AST（`text | styled | link | image | emoji`），前端零 `dangerouslySetInnerHTML`，杜绝 XSS。

#### 原语 4：`article-list`（长文列表 + 详情阅读器，支持离线只读留存）
- **Tab 配置**：`endpoint`、可选 `detailEndpoint`（详情通过 `GET <detailEndpoint>?id=<stringId>` 拉取）。
- **列表响应**（`GET <endpoint>?cursor=<opaque>` — **无状态游标分页**，多台手机同时浏览互不干扰）：
  ```json
  {
    "status": "ready",
    "metaLabel": "可选标题",
    "total": 35,
    "nextCursor": "20",
    "items": [
      { "id": "888", "title": "文章标题", "summary": "可选摘要", "author": "可选作者", "replies": 12, "updatedAt": 1700000000 }
    ]
  }
  ```
- **详情响应**（`GET <detailEndpoint>?id=888`）：
  `{ "id": "888", "title": "...", "author": "...", "content": RichText, "comments": Reply[] }`。

---

## 7. 合规自检

使用 `mpvhub ext-check [--runtime-dir=<dir>] [--json] [windowId|pluginId]` 验证全部契约项；自动化校验器与语言无关 JSON Schema 见 [`docs/schemas/ext-v1.schema.json`](schemas/ext-v1.schema.json)。
