# 断流自动重连 (`mpvhub/stream-reload`)

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

当 NAS、WebDAV 或 HTTP 网络流出现卡顿或意外断流时，自动退避重连并回到原进度恢复播放。

## 功能特性

- **卡顿与断流自动恢复**：持续监测网络流媒体的缓冲卡死（`paused-for-cache`）、读取错误以及异常提前结束（`eof-reached` / `end-file`），触发后自动重载续播，绝不影响本地文件或正常播完的视频。
- **多次重试与指数退避**：最多连续重试 `max_retries` 次（默认 `5` 次），重试间隔采用指数退避策略（`retry_delay_sec * 1.5^(n-1)`，上限 `30s`），确保失效链接干净停止而不会无限死循环。
- **跨重试可靠恢复播放进度**：记录最近一次稳定的播放时间戳，即使后续某次重试在 `file-loaded` 前失败也不会丢失进度；采用兼容 `mpv 0.37` 与 `0.38+` 的双参数 `loadfile <path> replace` 重载，对可拖动媒体自动跳回 `time-pos` 并继续播放。
- **严防误触发**：通过 `demuxer-via-network` 与协议头（`http(s)`、`smb`、`dav(s)`、`webdav(s)`、`ftp(s)`、`sftp`、`rtsp(s)`、`rtmp(s)`、`mms*`、`hls+`、`edl`、`udp`、`tcp`）精准识别网络媒体；手动暂停期间忽略缓冲等待；片尾保留 5 秒安全余量（完全兼容 `keep-open=yes`）；并在恢复正常播放 3 秒后或切换文件时自动清零重试计数。
- **一键手动立即重连**：随时按 `Alt+r` 即可清零重试计数并在当前进度立即重载当前媒体流。

## 运行环境

- 原版 **`mpv >= 0.37.0`**。
- **`mpvhub >= 0.2.0`**，用于插件商店一键安装、可视化调参与托管快捷键管理。

## 安装方式

### mpvhub 插件商店（推荐）

打开 **`mpvhub` Studio**，搜索 **断流自动重连**（`Auto Stream Reconnect`）并点击**安装**。该插件也包含在 **极简现代** 与 **电影原盘 HDR 影院** 开箱套装中。

### mpvhub 命令行

```bash
mpvhub install mpvhub/stream-reload
```

### 手动安装（独立原版 `mpv`）

1. 将 [`scripts/stream_reload.lua`](scripts/stream_reload.lua) 复制到 `~~/scripts/stream_reload.lua`。
2. 将 [`script-opts/stream_reload.conf`](script-opts/stream_reload.conf) 复制到 `~~/script-opts/stream_reload.conf`。
3. 在 `~~/input.conf` 中添加以下按键绑定：

```ini
Alt+r script-message mpvhub-stream-reload-now
Alt+Shift+r script-message mpvhub-stream-reload-toggle
```

## 快捷键与使用说明

在 `mpvhub` 中，默认快捷键采用非侵入式托管，可在 Studio 中可视化改键（自定义按键保存在 `~~/.mpvhub/keybindings.json`）。

| 默认快捷键 | 命令 | 功能说明 |
| --- | --- | --- |
| `Alt+r` | `script-message mpvhub-stream-reload-now` | 重置重试计数并在当前时间戳立即重连当前媒体流 |
| `Alt+Shift+r` | `script-message mpvhub-stream-reload-toggle` | 开启或关闭断流自动重连（同时取消待触发的卡顿/重试计时器） |

## 配置说明

可在 **`mpvhub` Studio** 中可视化调整全部选项（播放期间修改实时热重载，无需重启 `mpv`），也可直接编辑 `~~/script-opts/stream_reload.conf`：

| 选项键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `enabled` | 布尔值（`yes` \| `no`） | `yes` | 断流自动重连总开关 |
| `stall_timeout_sec` | 整数（`3`–`60` 秒，步长 `1`） | `10` | 持续处于 `paused-for-cache` 缓冲状态超过该秒数后触发重连 |
| `reload_on_premature_eof` | 布尔值（`yes` \| `no`） | `yes` | 当网络流远未到达 `duration` 就提前结束（或直播流断开）时自动重连 |
| `max_retries` | 整数（`1`–`20`，步长 `1`） | `5` | 停止重试前的最大连续重试次数 |
| `retry_delay_sec` | 整数（`1`–`15` 秒，步长 `1`） | `2` | 首次重连前的基础等待秒数（后续按指数退避逐步拉长，上限 `30s`） |
| `show_osd` | 布尔值（`yes` \| `no`） | `yes` | 在卡顿检测、重试与开关切换时显示 OSD 提示 |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | 屏幕提示语言（`auto` 实时跟随 `user-data/mpvhub-locale`） |
| `osd_color` | 十六进制颜色值 | `#34D399` | 屏幕 OSD 提示高亮色 |

### 运行时属性

实时发布运行时属性：`user-data/mpvhub-stream-reload-enabled`、`user-data/mpvhub-stream-reload-retries` 与 `user-data/mpvhub-stream-reload-status`（取值为 `idle`、`stalled`、`reconnecting` 或 `exhausted`）。

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。
