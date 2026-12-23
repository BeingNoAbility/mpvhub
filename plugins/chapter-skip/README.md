# `mpvhub/chapter-skip`（L2 完整 Schema Lua 插件）

受 `dyphire/chapterskip` 启发、按 `mpvhub` `mpv-pkg` 规范洁净重写的 **L2 Lua 章节自动跳过插件**，自动跳过 MKV 中的片头（OP）、片尾（ED）、赞助与下集预告章节，并支持一键撤销。

## 核心能力与配置特性
- **全套 L2 `optionsSchema` 控件**：`bool`、`select`、`range`（带 `min`/`max`/`step`/`unit`）、`color`、`string` 与 **`secret`** + `l10n["zh-CN"]`，支持 Studio 实时热推生效，且 `osd_language=auto` 自动跟随 `mpvhub` 界面语言。
- **离线 / `--local` L2 `secret` 持久化脱敏**：通过 `LockedPackage.OptionsSchema` 强制 `0600` 落盘、写只三态与 CAS 409 `secretsRedacted`。
- **自定义命名空间虚拟槽位**：声明 `provides: ["slot:mpvhub.chapter-skip"]`（不侵占 `slot:sponsor-skip`，可与 YouTube SponsorBlock 插件并存）。
- **托管快捷键分组与预览**：声明 `inputBindings`（`Alt+k` 开关、`Alt+u` 撤销），在变更计划中预览 `inputConfDiff`。
