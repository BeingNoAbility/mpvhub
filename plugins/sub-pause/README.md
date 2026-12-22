# `mpvhub/sub-pause`（L1 纯 MuJS `.js` 插件）

受 `benjamin-v/sub-pause` 启发、按 `mpvhub` v1 规范洁净重写的 **L1 纯 JavaScript (MuJS)** 逐句字幕暂停插件，适用于外语精听与影子跟读练习。

## 验证的 v1 规范能力
- **零 `optionsSchema` 自动可视化表单**：`mpvhub` 通过非执行静态扫描 `scripts/sub_pause.js`（含 `"kebab-key"` 与 `#5FA8FF` 颜色推断）+ `script-opts/sub_pause.conf` 默认模板自动生成 L1 表单。
- **已有配置 `Preexisting` 保护 + `.mpvhub/templates/` 4 层合并**。
- **`pure-script` 零子进程绿标** 与 `LICENSE` / `README.md` 自动归档至 `~~/.mpvhub/docs/`。

## 快捷键与用法
- `n`：开关逐句字幕暂停（`script-message mpvhub-sub-pause-toggle`）
- `Alt+n`：恢复播放并跳过当前暂停边界（`script-message mpvhub-sub-pause-resume`）
