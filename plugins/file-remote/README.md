# `mpvhub/file-remote`（L3 跨语言 Python 零依赖 `ext-v1` 插件）

受 `cogentredtester/file-browser` 启发、按 `mpvhub` 冻结 `ext-v1` 协议洁净重写的 **零外部依赖 Python 3** 手机副屏 N 级本地媒体目录浏览与一键切播扩展。

## 验证的 v1 规范能力
- **跨语言零 SDK 接入**：纯 Python 3 标准库实现回环 TCP `127.0.0.1:0` + 64-hex `rpcSecret` + 父进程 `watchdog` + 启动写一次/退出删一次。
- **非 JSON `.conf` `renderedText` 保注释落盘**：`POST /ext/v1/admin/validate` 接收 `currentDiskText` 并原样保留 `#` 注释与未暴露键。
- **Admin `ExtPanel` 全功能**：`tags`（扩展名列表）、`statusItems` 与带 `passDraftValues` 的 `validate_root` 动作（返回 `fieldErrors`）。
- **Companion 单模式 `browser` + `controls`**：`initialLoad: true`、`searchable: true`、N 级目录面包屑钻取、含中文/空格路径的 `string` ID Query 传参、中立 `badge`（`DIR`/`MKV`/`MP4`）。
- **官方槽位**：`provides: ["slot:media-browser"]`，并可与 `uvu/uvu-anime`、`mpvhub/bookmarks` 在同一 `mpv` 窗口并发运行。
