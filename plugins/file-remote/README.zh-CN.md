# 手机远程选片（`mpvhub/file-remote`）

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

在同一局域网 Wi-Fi 下，直接用手机浏览电脑中的本地影视文件夹，一键点播、切集或加入播放列表。

## 核心特性

- **手机副屏本地选片浏览器**：支持多级子目录面包屑钻取与当前目录文件名筛选，清晰展示文件体积与格式徽章（`DIR`、`MKV`、`MP4` 等）；轻点文件立即播放，或点击 **+队列** 追加到播放列表。
- **与 `mpv` 播放状态实时同步**：按需直接从 `mpv` 同步当前播放文件、播放倍速与单文件循环状态（Linux/macOS 使用原生 Unix 域套接字，Windows 使用异步重叠 I/O 命名管道），确保手机界面始终反映 `mpv` 内的最新状态。
- **兼容 Windows 磁盘根目录与隐藏/系统项过滤**：支持直接将 Windows 磁盘根目录（如 `C:\` 或 `D:\`）设为浏览根目录而不会把盘符本身误判为隐藏目录；当 `show_hidden` 关闭时，会严格过滤根目录下所有以 `.` 开头的条目以及带有 Windows `HIDDEN`/`SYSTEM` 属性的文件与文件夹。
- **严格的根目录访问边界限制**：默认保守回落到系统视频目录（Linux/Windows 为 `~/Videos`，macOS 为 `~/Movies`；若不存在则保持未配置直至手动指定）。每次浏览、播放与入队请求均通过 `realpath` 解析真实路径，严格拦截 `..` 路径穿越、逃逸根目录的符号链接以及未在白名单中的文件扩展名。
- **在线与离线双模式设置**：即使尚未打开 `mpv`，也能在 **`mpvhub` 控制中心**中配置媒体根目录、允许的扩展名、排序方式与默认参数（内置一键 **检测根目录** 按钮，且保存 `.conf` 时完整保留原有注释）。
- **零第三方 Python 依赖**：仅依赖 Python 3 标准库，由 `mpvhub ext-serve` 跨平台统一托管启停与清理，绝不残留僵尸进程。

## 环境要求

- 原版 **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`**（提供 `mpvhub ext-serve` 进程托管、控制中心管理面板以及手机副屏遥控器）
- **Python 3**（仅需标准库，无需 `pip` 安装任何第三方包；Linux/macOS 使用 `python3`，Windows 使用 `python`）

## 安装方式

- **插件商店（推荐）**：打开 **`mpvhub` 控制中心**，搜索 **手机远程选片** 并点击 **安装**。该插件也已内置在 **mpvhub 官方精选开箱套装** 与 **深夜寝室 / 躺床伴侣** 精选套装中。
- **命令行（CLI）**：
  ```bash
  mpvhub install mpvhub/file-remote
  ```

如需独立手动部署，请展开下方 **技术细节与手动安装**。

## 使用方式

无需记忆任何电脑快捷键——全部操作均可直接通过 **`mpvhub` 手机副屏** 完成：

1. 在电脑上启动 `mpv` 并打开 **`mpvhub` 控制中心**。
2. 在受信任的家庭 Wi-Fi 下启用 **手机副屏**，用手机或平板扫描二维码。
3. 在手机端打开 **手机远程选片** 面板：
   - **顶部页眉**：显示当前媒体根目录名称以及单文件循环快捷切换（**循环:开** / **循环:关**）。
   - **选片浏览标签页**：逐层浏览目录、筛选当前目录文件名，点击任意媒体文件立即播放，或点击 **+队列** 将下一集加入播放队列。
   - **播放控制标签页**：显示当前正在播放的文件，开关 **单文件循环**，切换播放 **倍速**（`0.75x`、`1.0x`、`1.25x`、`1.5x`、`2.0x`），以及点击 **上一项** / **下一项** 切换播放列表条目。

### 局域网与安全说明

- **仅限你指定的媒体目录**：默认仅开放系统视频目录（存在时的 `~/Videos` 或 `~/Movies`），若不存在则保持空白直至手动指定；绝不暴露整台电脑的文件系统，且手机副屏端无权修改 `root_dir`、`media_exts` 或 `show_hidden`。
- **仅限受信任的家庭 Wi-Fi**：所有目录浏览与播放控制均严格局限在本地局域网内，零云端服务器、零遥测。请仅在受信任的家庭网络中启用手机副屏，切勿在公共 Wi-Fi 下开启。

## 配置选项

可在 **`mpvhub` 控制中心**中可视化编辑全部设置（`mpv` 运行时可实时生效，未启动时也可离线编辑），也可直接编辑 `~~/script-opts/mpvhub_file_remote.conf`。通过控制中心保存会原样保留你的 `#` 注释与未知配置项（`configMode: "0644"`）。

| 选项键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `root_dir` | 字符串（目录路径） | *（空）* | 允许手机端浏览的媒体根目录。留空时若存在 `~/Videos` 或 `~/Movies` 则自动回落，否则保持未配置状态。 |
| `media_exts` | 英文逗号分隔的字母数字扩展名 | `mkv,mp4,webm,avi,mov,flac,mp3,m4a,opus` | 允许在手机远程浏览器中显示并播放的媒体文件扩展名列表。 |
| `show_hidden` | `yes` \| `no` | `no` | 是否显示 `root_dir` 下以 `.` 开头的隐藏条目以及 Windows 隐藏/系统条目。 |
| `sort_by` | `name` \| `mtime` | `name` | 文件夹与文件的排序方式：按文件名排序（`name`）或按修改时间倒序（`mtime`）。 |
| `loop_file` | `yes` \| `no` | `no` | 是否循环播放当前文件（`loop-file=inf`）。 |
| `speed` | `0.5`–`2.0`x（控制中心步进 `0.25`；运行时允许 `0.25`–`4.0`x） | `1.00` | 与 `mpv` 保持同步的播放倍速。 |

<details>
<summary><strong>技术细节与手动安装</strong></summary>

### 架构与协议说明

- **层级与运行时**：L3 跨语言零依赖 Python 3 `ext-v1` 扩展（`scripts/mpvhub_file_remote/file_remote_server.py`），搭配轻量 Lua 桥接脚本（`scripts/mpvhub_file_remote/main.lua`），面向原版 `mpv >= 0.37`。
- **进程托管**：通过 `mpvhub ext-serve --mpv-pid <pid> --mpv-socket <ipc> --mpv-config-dir <dir> -- <python> file_remote_server.py --config <cfg>` 拉起。由 `ext-serve` 统一处理跨平台防僵尸父进程 PID / IPC EOF 监控、`0600` 就绪文件握手、回环地址 `127.0.0.1:0` 上的 64 位十六进制 `MPVHUB_EXT_SECRET` Bearer 鉴权，以及 `instances/<id>.json` 生命周期管理。
- **离线管理模式**：通过 `extension.adminEntry`（`kind: python`）在隔离环境 `python3 -I -B` 下支持 `--admin-only`（`MPVHUB_EXT_MODE=admin-only`），使 `mpvhub` 控制中心无需启动 `mpv` 即可配置目录与扩展名（不生成 `instances/*.json` 与 `__pycache__`，标准输入 EOF 时自动退出）。
- **安全与路径隔离**：所有浏览、点播与入队请求均拒绝控制字符/NUL 字符、带盘符或绝对路径、`..` 路径穿越，并通过 `os.path.realpath` 与 `os.path.commonpath` 拦截解析后逃逸出 `root_dir` 的符号链接。隐藏/系统属性检查跳过 `root_dir` 本身（以支持 `C:\` 等 Windows 磁盘根目录），同时对 `root_dir` 下每一级路径段严格执行隐藏/系统过滤。副屏调参接口（`POST /ext/v1/companion/tune`）仅放行 `loopFile`、`speed`、`sortBy` 与 `clientSeq`。
- **虚拟槽位与多插件并发**：声明 `provides: ["slot:media-browser"]`，可在同一 `mpv` 窗口中与 `mpvhub/bookmarks`、`uvu/uvu-anime` 等扩展并发运行。
- **管理端与副屏能力**：
  - 管理面板：支持 `tags`（`mediaExts`）、`statusItems`、`validate_root` 校验动作（`passDraftValues` 与行内 `fieldErrors`）以及保注释的 `.conf` `renderedText` 写盘。
  - 副屏原语：`browser`（`initialLoad: true`、`searchable: true`、N 级目录面包屑钻取、`DIR`/扩展名 `badge`、`enqueue_file` 条目操作）+ `controls`（`metrics`、`toggles`、`selects`、`actions`）+ 页眉 `quickActions`。
  - 副屏白名单路由：`GET /ext/v1/companion/browse`、`POST /ext/v1/companion/select`。

### 仅限 Lua 桥接脚本的选项（`~~/script-opts/mpvhub_file_remote.conf`）

- `python_bin`：自定义 Python 3 可执行文件路径（回落顺序：`MPVHUB_PYTHON_BIN` -> Linux/macOS 的 `python3` 或 Windows 的 `python`）。
- `config_path`：可选，覆盖 `.conf` 配置文件路径。

### 手动安装

1. 确保系统已安装 `mpvhub` 可执行文件（自动查找顺序：`MPVHUB_BIN` -> `~~/.mpvhub/host.json` -> `~~/.mpvhub/bin/` -> `PATH`）以及 Python 3（Linux/macOS 为 `python3`，Windows 为 `python`）。
2. 将 `plugins/file-remote/scripts/mpvhub_file_remote/` 目录（包含 `main.lua` 与 `file_remote_server.py`）复制到 `~~/scripts/mpvhub_file_remote/`。
3. 可选：将 [`script-opts/mpvhub_file_remote.conf`](script-opts/mpvhub_file_remote.conf) 复制到 `~~/script-opts/mpvhub_file_remote.conf`。

</details>

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。洁净室实现，灵感源自 `cogentredtester/file-browser`。
