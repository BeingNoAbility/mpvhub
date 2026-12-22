# `mpvhub/bookmarks`（L3 零依赖 Go `ext-v1` 插件）

受 `po5/memo` 与 `occivink/seek-to` 启发、按 `mpvhub` 冻结 `ext-v1` 规范洁净重写的 **零外部依赖 Go** 时间戳书签与 A-B 循环扩展。

## 验证的 v1 规范能力
- **L3 `secret` 写只三态 + `0600` + 409 `secretsRedacted`**：支持 `MPVHUB_BOOKMARKS_SYNC_TOKEN` 环境变量注入（绝不落盘）与磁盘写只保护（留空保原值 / `clearSecrets` 清空）。
- **第三方自定义命名空间槽位**：`provides: ["slot:mpvhub.bookmarks"]`。
- **Companion `browser`（无搜索条 `searchable: false, initialLoad: true` + 中立时间戳 `badge`）+ `controls` 全控件**（`metrics`/`toggles`/`sliders`/`selects`/`steppers`/`actions` + `quickActions`）。
- **单 `mpv` 窗口三 L3 并发实战**：可与 `uvu/uvu-anime`、`mpvhub/file-remote` 同时挂载于同一 `mpv` 窗口。
