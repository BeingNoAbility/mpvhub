# 极简 `ext-v1` 扩展参考示例（零依赖 Python + `mpvhub ext-serve`）

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [官方插件](../../plugins/README.zh-CN.md) · [插件开发指南](../../docs/plugin-dev-guide.zh-CN.md)

[`ext_demo.py`](ext_demo.py) 是一个零第三方依赖（纯 Python 3 标准库）的完整 `mpvhub` `ext-v1` 运行时扩展参考实现，通过 `mpvhub ext-serve` 托管，并与同目录 [`manifest.yaml`](manifest.yaml)（`example/lyrics-demo`、`v0.1.0`、`category: extension`、`license: MIT`）保持 100% 字段与命名对齐。

---

## 本示例涵盖的核心能力

- **零跨平台生命周期样板**：`mpvhub ext-serve` 自动负责 `0600` 传输就绪文件注册（`MPVHUB_EXT_READY_FILE`）、Bearer 密钥注入（`MPVHUB_EXT_SECRET`）、Windows Job Object / Unix 进程组子进程树回收以及 `mpv` PID / IPC EOF 看门狗。`ext_demo.py` 同时示范了针对 Windows `os.replace` 文件共享冲突（`WinError 5` / `WinError 32`）的有界退避重试。
- **单一真相发现、鉴权与本地化**：
  - `GET /ext/v1/health` 返回 `protocolVersion: "ext-v1"`、`instanceId`、`startedAt`、`pluginId: "example/lyrics-demo"`、`displayName` 与 `displayNameL10n`（`en` 与 `zh-CN`），以及声明的能力集与 `allowedCompanionRoutes`。
  - 全部接口均使用 `hmac.compare_digest` 对 `Authorization: Bearer <MPVHUB_EXT_SECRET>` 进行恒定时间校验。
  - 标签与提示消息根据 `X-Mpvhub-Locale` 请求头实时适配语言。
- **Admin 控制面**：
  - `GET /ext/v1/admin/schema` 暴露归属于 `groups[]`（`main`）的扁平 `fields[]`（`enabled`、`fontSize`、`offsetSec`），以及实时 `statusItems` 与 `reset_offset` 动作按钮。
  - `POST /ext/v1/admin/tune` 强制校验严格单调递增的 `clientSeq`，干净丢弃乱序滑块请求（返回 `stale: true`）。
  - `POST /ext/v1/admin/validate` 执行字段范围校验，并在 `renderedText` 中生成保留原有注释与未知键的 `script-opts/lyrics_demo.conf` 内容。
  - `POST /ext/v1/admin/reload` 在 Studio 写盘后从磁盘读取 `configPath` 并原子更新内存状态与修订号。
  - `POST /ext/v1/admin/action` 处理自定义管理动作（`reset_offset`）并返回 `refreshSchema: true`。
- **Companion 手机副屏面**：
  - `GET /ext/v1/companion/manifest` 声明顶栏 `quickActions` 开关和两个中立标签页：`browser`（通过 `/ext/v1/companion/browse` 与 `/ext/v1/companion/select` 提供可搜索歌词行）以及 `controls`（统一使用 `key` 绑定的开关、滑块与步进器）。
  - `GET /ext/v1/companion/state` 返回防竞态 `{ revision, state }` 信封，并在 `tune`、`action`、`select` 与 `reload` 时递增修订号。

---

## 清单与接口一览

| 模块 | 说明 |
| --- | --- |
| **清单** | [`manifest.yaml`](manifest.yaml) — `id: example/lyrics-demo`、`provides: [slot:lyrics]`、`scriptOptsName: lyrics_demo`、`configFile: script-opts/lyrics_demo.conf`（`0644`）、`systemDeps: [python3]`（`osOverrides.windows` 下为 `python`） |
| **健康检查与发现** | `GET /ext/v1/health` |
| **Admin 控制面** | `GET /ext/v1/admin/schema`、`POST /ext/v1/admin/tune`、`POST /ext/v1/admin/validate`、`POST /ext/v1/admin/reload`、`POST /ext/v1/admin/action` |
| **Companion 副屏面** | `GET /ext/v1/companion/manifest`、`GET /ext/v1/companion/state`、`GET /ext/v1/companion/browse`、`POST /ext/v1/companion/select`、`POST /ext/v1/companion/tune`、`POST /ext/v1/companion/action` |

---

## 本地验证

构建（或下载）`mpvhub` 与 `mpvhub-regtool` 后，在 `mpvhub` 仓库根目录运行以下命令。

### Linux / macOS（Bash）

```bash
# 1. 使用纯 Go 严格校验器检查 manifest.yaml
mpvhub-regtool lint --draft examples/minimal-ext-py/manifest.yaml

# 2. 通过 mpvhub ext-serve 启动扩展（接入真实 mpv 时可传入真实 PID 与 --mpv-socket）
mpvhub ext-serve --mpv-pid $$ -- python3 examples/minimal-ext-py/ext_demo.py &
SERVE_PID=$!
sleep 1

# 3. 对运行中的扩展执行完整 ext-v1 运行时契约校验
mpvhub ext-check example/lyrics-demo

# 4. 停止演示托管进程
kill "$SERVE_PID"
```

### Windows（PowerShell）

在 PowerShell 或命令提示符中交互运行时，请使用控制台 CLI 入口 `mpvhub.com`：

```powershell
# 1. 校验 manifest.yaml
mpvhub-regtool.exe lint --draft examples/minimal-ext-py/manifest.yaml

# 2. 在后台启动 ext-serve 并监听当前终端进程 PID
$proc = Start-Process -FilePath "mpvhub.com" -ArgumentList "ext-serve", "--mpv-pid", "$PID", "--", "python", "examples/minimal-ext-py/ext_demo.py" -PassThru -NoNewWindow
Start-Sleep -Seconds 1

# 3. 执行完整 ext-v1 运行时契约校验
mpvhub.com ext-check example/lyrics-demo

# 4. 停止演示托管进程
Stop-Process -Id $proc.Id
```

---

## 相关规范文档

- [`ext-v1` 运行时扩展协议规范](../../docs/ext-v1-spec.zh-CN.md)
- [`ext-v1` JSON Schema（Draft 2020-12）](../../docs/schemas/ext-v1.schema.json)
- [插件开发指南](../../docs/plugin-dev-guide.zh-CN.md)
- [`mpv-pkg` 打包与清单规范](../../docs/mpv-pkg-spec.zh-CN.md)
