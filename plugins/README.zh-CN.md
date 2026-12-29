# mpvhub 官方插件目录

[English](README.md) | 简体中文

[mpvhub](../README.zh-CN.md) · [在线插件商店](https://beingnoability.github.io/mpvhub-registry/)

**面向原版 [mpv](https://mpv.io/)（`>= 0.37`）打造的 12 款官方第一方插件——可在 `mpvhub` 内一键安全安装。**

本目录中的每款插件均直接配合未修改的原版 `mpv` 运行，免手动复制文件，附带独立的使用说明与开源许可证，并通过 Linux、macOS 与 Windows 3 平台双轨热键零冲突门禁校验，确保默认快捷键彼此零冲突。

---

## 官方插件总览（`v1.3.0`）

| 插件 | 包 ID | 版本 | 分类 | 功能简介 |
| --- | --- | --- | --- | --- |
| [**超宽屏自动去黑边**](auto-crop/README.zh-CN.md) | `mpvhub/auto-crop` | `1.0.2` | `script` | 一键识别并无损裁掉超宽屏影片自带的上下或左右黑边，随时瞬间还原。 |
| [**时间书签与片段循环**](bookmarks/README.zh-CN.md) | `mpvhub/bookmarks` | `1.0.3` | `extension` | 收藏精彩画面时间点、随时回跳，并支持在 `mpv` 或手机副屏设置 A-B 片段循环。 |
| [**片头片尾自动跳过**](chapter-skip/README.zh-CN.md) | `mpvhub/chapter-skip` | `1.0.2` | `script` | 自动识别并跳过番剧片头、片尾与赞助章节，支持一键撤销回到原位置。 |
| [**手机远程选片**](file-remote/README.zh-CN.md) | `mpvhub/file-remote` | `1.0.3` | `extension` | 在局域网 Wi-Fi 下用手机浏览本地视频目录并远程点播或加入播放列表。 |
| [**长按倍速播放**](hold-speed/README.zh-CN.md) | `mpvhub/hold-speed` | `1.0.2` | `script` | 长按快捷键临时开启 2x/3x 倍速快进，松手瞬间恢复原倍速。 |
| [**深夜护耳与人声增强**](night-audio/README.zh-CN.md) | `mpvhub/night-audio` | `1.0.2` | `script` | 采用独立命名音频滤镜，在深夜柔和响度平衡与清晰人声增强之间一键切换。 |
| [**轻度画面锐化**](sharpen-lite/README.zh-CN.md) | `mpvhub/sharpen-lite` | `1.0.1` | `shader` | 超低显卡占用的轻度对比度锐化 GLSL 着色器，让偏糊画面更清晰自然。 |
| [**睡前定时与渐弱暂停**](sleep-timer/README.zh-CN.md) | `mpvhub/sleep-timer` | `1.0.2` | `script` | 支持倒计时或播完当前集自动暂停，到期前平滑淡出音量并在取消或续播时自动恢复。 |
| [**最小化自动暂停**](smart-pause/README.zh-CN.md) | `mpvhub/smart-pause` | `1.0.2` | `script` | 窗口最小化时自动暂停视频、还原后无缝续播，不打断纯音频播放。 |
| [**断流自动重连**](stream-reload/README.zh-CN.md) | `mpvhub/stream-reload` | `1.0.2` | `script` | NAS、WebDAV 或 HTTP 流媒体卡顿断流时按退避策略自动重连并回到原进度继续播放。 |
| [**外语精听学习助手**](sub-pause/README.zh-CN.md) | `mpvhub/sub-pause` | `1.1.2` | `script` | 每句字幕自动暂停、一键复读台词，并支持盲听隐藏字幕与定时偷看。 |
| [**UvU 弹幕与 Bangumi 评论**](uvu-anime/README.zh-CN.md) | `uvu/uvu-anime` | `0.2.4` | `extension` | 跨平台离线/在线弹幕、Bangumi 单集评论与长评 HUD，以及手机副屏联动控制。 |

> 想浏览社区精选脚本（`uosc`、`ModernZ`、`thumbfast`、`autoload`、`memo`）、GLSL 着色器（`Anime4K`、`RAVU Lite`、`FSRCNNX`、`SSimSuperRes`、`KrigBilateral`）或 SIL OFL-1.1 免费字幕字体包？前往 **[mpvhub 在线插件商店](https://beingnoability.github.io/mpvhub-registry/)** 查看全部 **32 款精选包** 与 **7 套开箱配方**。

---

## 安装方式

### 通过 mpvhub Studio 插件商店（推荐）

1. 打开 **`mpvhub` Studio**（Windows 直接双击 `mpvhub.exe`；Linux 或 macOS 运行 `./mpvhub`）。
2. 进入**插件商店**标签页，搜索上述任意插件并点击**安装**——或直接一键套用「**mpvhub 官方精选开箱套装**」等精选开箱配方。

### 通过 mpvhub CLI 命令行

在 Windows 终端中使用 `mpvhub.com`（当 `mpvhub.com` 在 `PATH` 中时可直接运行 `mpvhub`）；在 Linux 与 macOS 上直接运行 `mpvhub`：

```bash
# 安装单个官方插件
mpvhub install mpvhub/auto-crop

# 同时安装多个官方插件
mpvhub install mpvhub/hold-speed mpvhub/night-audio uvu/uvu-anime

# 一键安装纯官方开箱套装
mpvhub install --recipe=mpvhub-essentials
```

如需在未安装 `mpvhub` 的原版 `mpv` 中手动独立安装，请参阅上表中对应插件的专属说明文档。

---

<details>
<summary><strong>面向插件开发者</strong></summary>

### 架构与单向隔离

`plugins/` 下的每款插件均完全自包含，拥有独立说明文档、开源许可证、`manifest.yaml`、Lua/MuJS/GLSL 资产、Go 或 Python 运行时入口以及自动化测试。根目录 [`mpvhub`](../README.zh-CN.md) 内核保持 100% 插件中立，由编译期与源码检查 `TestMPVHubPurityGate` 强制保障：插件可以复用根 `pkg/` 下的通用基础库，但 `mpvhub` 内核绝不反向导入或依赖 `plugins/` 下的任何代码。

### 技术层级与协议覆盖

| 插件 | 层级与运行时 | 协议与架构特性 |
| --- | --- | --- |
| [**超宽屏自动去黑边**](auto-crop/README.zh-CN.md) | L2 · Lua | 临时命名滤镜 `@mpvhub_auto_crop_detect`，自动切换 `hwdec=auto-copy` 采样并无损还原 `video-crop`。 |
| [**时间书签与片段循环**](bookmarks/README.zh-CN.md) | L3 · Go + Lua | 零依赖 Go `ext-v1` 扩展，示范只写 `0600` 密钥、Companion `controls` 与多插件同窗并发。 |
| [**片头片尾自动跳过**](chapter-skip/README.zh-CN.md) | L2 · Lua | 完整 L2 声明式 `optionsSchema`（含离线只写 `0600` 密钥字段）与托管按键。 |
| [**手机远程选片**](file-remote/README.zh-CN.md) | L3 · Python 3 + Lua | 基于 `mpvhub ext-serve` 托管的零依赖 Python `ext-v1` 扩展，示范保注释 `.conf` 写盘与嵌套 Companion `browser`。 |
| [**长按倍速播放**](hold-speed/README.zh-CN.md) | L2 · Lua | `mode: "hold"`、`script-binding` 与 `{complex=true}` 长按/松手复合热键参考实现。 |
| [**深夜护耳与人声增强**](night-audio/README.zh-CN.md) | L2 · Lua | 独立命名音频滤镜 `@mpvhub_night_audio`，绝不覆盖用户原有 `af` 滤镜链。 |
| [**轻度画面锐化**](sharpen-lite/README.zh-CN.md) | Shader · GLSL | 示范 5 阶段确定性着色器管线（`sharpen` 阶段）与声明式 `glsl-shaders-append`。 |
| [**睡前定时与渐弱暂停**](sleep-timer/README.zh-CN.md) | L2 · Lua | 平滑淡出音量状态机，取消或下次续播时自动恢复原音量。 |
| [**最小化自动暂停**](smart-pause/README.zh-CN.md) | L2 · Lua | 窗口最小化/焦点状态机与纯音频检测，绝不覆盖用户手动暂停状态。 |
| [**断流自动重连**](stream-reload/README.zh-CN.md) | L2 · Lua | 指数退避断流重连与时间戳续播，兼容 `mpv 0.37+` 与 `keep-open=yes`。 |
| [**外语精听学习助手**](sub-pause/README.zh-CN.md) | L1 · MuJS (`.js`) | 零 `optionsSchema` 的 L1 MuJS 静态 `read_options` 表单发现与 `Preexisting` 保真参考。 |
| [**UvU 弹幕与 Bangumi 评论**](uvu-anime/README.zh-CN.md) | L3 · Go + Lua | 三档无损弹幕渲染（`sub-add` / `secondary-sub` / `osd-pos`）、本地繁简转换、Bangumi 评论 OSD 与全 3 类 Companion 原语（`controls` / `browser` / `feed`）。 |

### 开发指南与协议规范

任意编程语言编写的插件均可按 L1、L2、L3 渐进接入：

- **[插件开发指南](../docs/plugin-dev-guide.zh-CN.md)** — L1/L2/L3 渐进接入、`mpvhub ext-serve` 跨平台进程托管、唯一 `input-ipc-server` 命名、实时语言与 `script-opts` 热推，以及 5 步本地验证闭环（`lint` -> `pack` -> `scan` -> `install --local` -> `ext-check`）。
- **[`ext-v1` 运行时扩展协议规范](../docs/ext-v1-spec.zh-CN.md)** — 标准 HTTP 路由、非 JSON `renderedText` 写盘、只写三态 `secret` 处理、Companion 3 正交原语（`controls` / `browser` / `feed`）与可选 SSE · [JSON Schema](../docs/schemas/ext-v1.schema.json)。
- **[`mpv-pkg` 打包与清单规范](../docs/mpv-pkg-spec.zh-CN.md)** — `manifest.yaml`、SemVer 2.0.0、虚拟槽位、5 阶段着色器管线、`shaderPresets`、`osOverrides`、`capabilities` 静态审计与 `mpvhub-regtool` 签名流程。
- **[双仓库发布 Runbook](../docs/release-runbook.zh-CN.md)** — 3 路径版本号同步规则、`scanner.go` 灰度升级顺序与双仓库自动发布流程。
- **[Python 极简零依赖 `ext-v1` 示例](../examples/minimal-ext-py/README.zh-CN.md)** — 由 `mpvhub ext-serve` 托管并经 `mpvhub ext-check` 验证的完整 Admin + Companion 参考扩展。

### 极简 `ext-v1` 接入速览

1. **通过 `mpvhub ext-serve` 启动**（推荐——自动处理跨平台子进程树回收、Bearer 鉴权令牌与 `0600` 实例注册）：
   ```bash
   mpvhub ext-serve --mpv-pid <pid> --mpv-socket <ipc> -- python3 my_ext.py
   ```
2. **以 `GET /ext/v1/health` 作为能力唯一真相**：返回 `{ ok, protocolVersion: "ext-v1", instanceId, startedAt, extensions: [...] }`（含 `displayName` 与 `displayNameL10n`；不要在 `instances/<id>.json` 中重复写入 `extensions[]`）。
3. **通过 `GET /ext/v1/companion/manifest` 声明手机副屏界面**：统一使用 `key` 绑定状态，并仅用 3 个正交原语（`controls`、`browser`、`feed`）组合标签页。完整可运行参考见 [`examples/minimal-ext-py/ext_demo.py`](../examples/minimal-ext-py/ext_demo.py)。

</details>
