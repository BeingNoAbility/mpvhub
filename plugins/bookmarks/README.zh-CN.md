# 时间书签与片段循环（`mpvhub/bookmarks`）

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

一键收藏精彩画面时间点、随时回跳，并支持在 `mpv` 或手机副屏上便捷操控 A-B 片段循环。

## 核心特性

- **一键时间点书签**：按 `Alt+b` 随时标记当前视频中的精彩场景、台词对白或外语精听节点，按 `Alt+Shift+b` 逐步回跳已保存的书签；支持自定义跳转提前回退时长与跳转后自动续播。
- **A-B 片段循环与副屏实时时间戳**：可直接在手机端循环切换 `mpv` 原生 A-B 循环（设置起点 A、设置终点 B 或关闭循环），并在手机副屏遥控器与控制中心管理面板中实时查看格式化时间戳（如 `A 01:23.4`、`01:23.4 -> 01:45.0` 或关闭状态）。
- **完整的手机副屏控制体验**：按时间标签展示当前视频的所有书签，轻点即可立即跳转，支持带二次确认的删除操作，页眉提供 **+书签** 快捷按钮，并可切换跳转后续播、书签排序方式或按 `±0.5s` 步进微调提前回退时长。
- **在线与离线双模式设置**：即使未启动 `mpv`，也能在 **`mpvhub` 控制中心**中配置提前回退、自动续播、排序方式与可选同步参数（离线 `--admin-only` 模式会汇总显示所有文件已保存的书签总数；在线模式额外提供实时调参、A-B 循环实时状态及一键清空当前文件书签）。
- **本地优先隐私设计与 `0600` 密钥保护**：书签按视频文件保存在本地，无需账号、无云端依赖、零遥测。可选的 WebDAV 同步密钥采用只写保护（`0600` 文件权限，绝不以明文回显，并支持通过环境变量注入且不落盘）。

## 环境要求

- 原版 **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`**（提供控制中心管理设置、手机副屏遥控器以及预编译 `mpvhub-bookmarks` 二进制文件安装）
- **Go 1.22+**（仅在需要从源码自行编译 `mpvhub-bookmarks` 二进制文件时需要；零外部 Go 依赖）

## 安装方式

- **插件商店（推荐）**：打开 **`mpvhub` 控制中心**，搜索 **时间书签与片段循环** 并点击 **安装**。该插件也已内置在 **mpvhub 官方精选开箱套装** 与 **外语精听与影子跟读** 精选套装中。
- **命令行（CLI）**：
  ```bash
  mpvhub install mpvhub/bookmarks
  ```

如需从源码编译及独立手动部署，请展开下方 **技术细节与手动安装**。

## 快捷键与使用方式

### 键盘快捷键

| 默认快捷键 | 功能说明 |
| --- | --- |
| `Alt+b` | 在当前播放时间点添加一条书签 |
| `Alt+Shift+b` | 跳转回当前视频的上一个书签 |

> 所有快捷键均可在 **`mpvhub` 控制中心**内可视化自定义，无需手动编辑 `input.conf`。

### 手机副屏遥控器

在受信任的家庭 Wi-Fi 下，于 **`mpvhub`** 中开启 **手机副屏** 并扫码打开 **时间书签与片段循环** 面板：

- **顶部快捷操作**：显示当前视频的书签数量，并提供 **+书签** 按钮，随时一键标记当前时间点。
- **书签列表标签页**：列出当前视频已保存的全部时间点。轻点任意条目即可直接跳转（遵循提前回退与自动续播配置），或点击删除（带确认提示）。
- **A-B 与微调标签页**：实时展示当前书签数与 A-B 循环时间戳，支持点击 **设置/切换 A-B 点** 或 **标记当前时间点**、开关 **跳转后续播**、切换排序方式（**按时间轴** / **按最近添加**），以及通过滑块或 `±0.5s` 步进按钮调节 **提前回退**。

## 配置选项

可在 **`mpvhub` 控制中心**中可视化编辑全部设置——无论 `mpv` 正在播放（在线实时生效）还是尚未启动（离线编辑）均支持。配置保存在 `~~/script-opts/mpvhub_bookmarks.json`（`0600` 权限），书签数据保存在本地 `<UserCacheDir>/mpvhub-bookmarks/bookmarks.json`（`0600` 权限，原子写入）。

| JSON 键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `leadInSec` | 数值（`-5` 至 `5` 秒，步进 `0.5`） | `0.5` | 跳转书签时提前回退的秒数，避免切掉句首对白或动作（设为负值则略微延后落点）。 |
| `autoResume` | 布尔值 | `true` | 跳转到书签后自动取消暂停并继续播放。 |
| `sortOrder` | `"time"` \| `"recent"` | `"time"` | 书签排序方式：按时间轴升序（`"time"`）或按最近添加倒序（`"recent"`）。 |
| `syncEndpoint` | 字符串（`https://...`） | `""` | 可选的 HTTPS WebDAV 同步地址（可在控制中心点击 **校验同步地址格式** 进行检查）。 |
| `syncToken` | 只写密钥 | `""` | 可选同步密钥，以 `0600` 权限落盘且绝不回显明文。留空可保留磁盘原值，也可通过环境变量 `MPVHUB_BOOKMARKS_SYNC_TOKEN` 注入（环境变量密钥绝不写入磁盘）。 |

<details>
<summary><strong>技术细节与手动安装</strong></summary>

### 架构与协议说明

- **层级与运行时**：L3 零外部依赖 Go `ext-v1` 扩展（`cmd/mpvhub-bookmarks/main.go`），搭配轻量 Lua 桥接脚本（`scripts/mpvhub_bookmarks/main.lua`），面向原版 `mpv >= 0.37`。
- **本地通信与守护机制**：连接 `mpv` IPC 时内置冷启动指数退避重试（最长 5 秒）；在 Linux/macOS 上监听 `0600` Unix 域套接字，在 Windows 上监听回环 TCP `127.0.0.1:0` 并启用 64 位十六进制 Bearer 令牌鉴权；启动时向 `instances/<id>.json` 注册一次并在退出时注销，结合父进程 PID 与 IPC EOF 看门狗确保无残留退出。
- **离线管理模式**：通过 `extension.adminEntry`（`kind: binary`）支持 `--admin-only`（`MPVHUB_EXT_MODE=admin-only`），使 `mpvhub` 控制中心无需启动 `mpv` 即可查看书签统计并编辑/校验设置（不注册 `instances/*.json`，标准输入 EOF 时自动退出）。
- **虚拟槽位与多插件并发**：声明 `provides: ["slot:mpvhub.bookmarks"]`，可在同一个 `mpv` 窗口内与 `mpvhub/file-remote`、`uvu/uvu-anime` 等其他 `ext-v1` 扩展并行运行。
- **只写密钥语义**：`syncToken` 强制使用 `0600` 权限与三态更新语义（留空保留磁盘原值、通过 `clearSecrets` 显式清除，或通过 `MPVHUB_BOOKMARKS_SYNC_TOKEN` 注入且不落盘），保存时完整保留未知 JSON 键。
- **副屏原语与路由**：提供 `browser` 标签页（`searchable: false`、`initialLoad: true`、时间戳 `badge`、带确认的 `delete_bookmark` 条目操作）、`controls` 标签页（`metrics`、`toggles`、`sliders`、`selects`、基于 `lead_in_delta` 的 `steppers`、`add_bookmark` 与 `toggle_ab_loop` 动作按钮）以及顶部 `quickActions`。副屏白名单路由：`GET /ext/v1/companion/browse`、`POST /ext/v1/companion/select`。

### 托管快捷键与脚本消息

| 默认快捷键 | 命令 |
| --- | --- |
| `Alt+b` | `script-message mpvhub-bookmarks-add` |
| `Alt+Shift+b` | `script-message mpvhub-bookmarks-prev` |

### Lua 桥接脚本选项（`~~/script-opts/mpvhub_bookmarks.conf`）

- `daemon_path`：自定义 `mpvhub-bookmarks` 可执行文件路径（亦读取环境变量 `MPVHUB_BOOKMARKS_BIN`）。
- `config_path`：自定义配置 JSON 文件路径（默认为 `~~/script-opts/mpvhub_bookmarks.json`）。
- `cache_dir`：自定义书签存储目录（默认为 `<UserCacheDir>/mpvhub-bookmarks`）。
- `key_add`、`key_prev`：独立运行时的可选直绑快捷键（使用 `mpvhub` 托管 `inputBindings` 时保持为空即可）。

### 从源码编译与手动安装

需要 **Go 1.22+**（零外部依赖），在仓库根目录执行：

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o mpvhub-bookmarks ./plugins/bookmarks/cmd/mpvhub-bookmarks

# Windows（无控制台黑窗）：
# CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o mpvhub-bookmarks.exe ./plugins/bookmarks/cmd/mpvhub-bookmarks
```

将 `plugins/bookmarks/scripts/mpvhub_bookmarks/main.lua` 与编译产物 `mpvhub-bookmarks`（或 `mpvhub-bookmarks.exe`）一并复制到 `~~/scripts/mpvhub_bookmarks/`，并在 `~~/input.conf` 中添加上方键位绑定即可。

</details>

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。洁净室实现，灵感源自 `po5/memo` 与 `occivink/seek-to`。
