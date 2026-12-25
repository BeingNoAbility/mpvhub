# mpvhub First-Party Plugins

本目录集中存放由本仓库维护的 12 款第一方 `mpv` 独立扩展插件。每个插件均自包含自己的文档、许可证、Lua/MuJS 脚本、Go/Python 入口与测试，与根目录中立的 [`mpvhub`](../README.md) 保持严格的编译期与运行期单向隔离（插件可复用根 `pkg/` 通用基础设施，`mpvhub` 本体绝不反向依赖 `plugins/` 下任何代码）。

## 插件列表

| 插件 | 层级 / 语言 | 文档 | 核心能力与规范覆盖 |
| --- | --- | --- | --- |
| **`uvu-anime`** | L3 · Go + Lua | [uvu-anime/README.md](uvu-anime/README.md) | 弹幕三档无损渲染（`sub-add` / `secondary-sub` / `osd-pos`，本地 `.xml` 离线可用、在线弹弹play 支持官方凭证或自建代理）+ 本地繁简转换 + Bangumi 官方直连单集评论与长评 OSD + 手机副屏 3 原语（`controls`/`browser`/`feed`）联动 |
| **`hold-speed`** | L2 · Lua | [hold-speed/README.md](hold-speed/README.md) | 长按快捷键临时开启 2x/3x 倍速、松手瞬回原倍速（示范 `mode: hold`、`script-binding` 与 `{complex=true}` 复合按住/松手键） |
| **`smart-pause`** | L2 · Lua | [smart-pause/README.md](smart-pause/README.md) | 窗口最小化/失焦自动暂停、还原无缝续播；纯音频不打断且绝不误恢复手动暂停画面 |
| **`stream-reload`** | L2 · Lua | [stream-reload/README.md](stream-reload/README.md) | NAS / WebDAV / HTTP 流媒体断流卡死自动退避重连续播（兼容 `mpv 0.37/0.38+` 与 `keep-open=yes`） |
| **`auto-crop`** | L2 · Lua | [auto-crop/README.md](auto-crop/README.md) | 超宽屏一键 `cropdetect` 自动去黑边与无损还原（独立命名滤镜 `@mpvhub_auto_crop_detect`） |
| **`night-audio`** | L2 · Lua | [night-audio/README.md](night-audio/README.md) | 深夜护耳（柔和动态压缩）与清晰人声三档切换（独立命名滤镜 `@mpvhub_night_audio`，不覆盖原有 `af`） |
| **`sleep-timer`** | L2 · Lua | [sleep-timer/README.md](sleep-timer/README.md) | 15/30/45/60 分钟睡前定时与播完本集停播，到期前平滑渐弱音量并支持取消/续播自动恢复原音量 |
| **`sub-pause`** | L1 · MuJS (`.js`) | [sub-pause/README.md](sub-pause/README.md) | 外语精听学习助手（逐句暂停 + 一键复读 + 盲听偷看）；零 `optionsSchema` 示范 MuJS 自动扫描表单与 `Preexisting` 保真 |
| **`chapter-skip`** | L2 · Lua | [chapter-skip/README.md](chapter-skip/README.md) | MKV 片头/片尾/赞助章节正则自动跳过与一键撤销；示范完整 L2 `optionsSchema`（含离线 `secret` 写只 `0600`）与托管按键 |
| **`sharpen-lite`** | Shader · GLSL | [sharpen-lite/README.md](sharpen-lite/README.md) | 超低开销对比度自适应末端锐化着色器；示范五阶段着色器管线 `sharpen` 阶段排序与声明式 `glsl-shaders-append` |
| **`file-remote`** | L3 · Python 3 + Lua | [file-remote/README.md](file-remote/README.md) | 基于 `mpvhub ext-serve` 托管的跨语言零依赖 Python 远程选片浏览器；默认仅限系统视频目录（`~/Videos` / `~/Movies`），示范非 JSON `.conf` 保注释写盘与手机副屏 N 级目录浏览 |
| **`bookmarks`** | L3 · Go + Lua | [bookmarks/README.md](bookmarks/README.md) | 零依赖 Go 时间戳书签与 A-B 循环扩展；示范 L3 写只 `0600` 密钥三态、`controls` 全控件与多插件同窗并发 |

## 开发新插件

任何语言编写的插件均可按 L1 / L2 / L3 渐进接入 `mpvhub`：

- **[插件开发总指南](../docs/plugin-dev-guide.md)** — L1/L2/L3 接入路径、`mpvhub ext-serve` 跨平台托管、`input-ipc-server` 唯一命名约定、语言透传与 `script-opts` 热推、5 步本地验证闭环（`lint` -> `pack` -> `scan` -> `install --local` -> `ext-check`）
- **[`ext-v1` 运行时扩展协议规范](../docs/ext-v1-spec.md)** — 完整固定规范路由、非 JSON `renderedText` 写盘、`secret` 写只三态、Companion 3 正交原语（`controls` / `browser` / `feed`）与可选 SSE 事件流 · [JSON Schema](../docs/schemas/ext-v1.schema.json)
- **[`mpv-pkg` 打包与清单规范](../docs/mpv-pkg-spec.md)** — `manifest.yaml`、SemVer 2.0.0、虚拟槽位、5 阶段着色器管线、`shaderPresets`、`osOverrides`、`capabilities` 静态审计与 Ed25519 签名工具链
- **[零依赖 Python `ext-v1` 参考示例](../examples/minimal-ext-py/)** — 约 165 行覆盖 Admin + Companion 双端、由 `mpvhub ext-serve` 托管的可运行示例（极简单面扩展仅需约 45 行），可直接通过 `mpvhub ext-check` 验证

### 极简 `ext-v1` 接入速览

1. **由 `mpvhub ext-serve` 托管启动（推荐，自动处理跨平台防僵尸监控、鉴权密钥与 `instances/<id>.json` 注册）**：
   ```bash
   mpvhub ext-serve --mpv-pid <pid> --mpv-socket <ipc> -- python3 my_ext.py
   ```
2. **唯一能力真相源 `GET /ext/v1/health`**（返回 `{ ok, protocolVersion: "ext-v1", instanceId, startedAt, extensions: [...] }`；不要将 `extensions[]` 写入 `instances/<id>.json`）。
3. **`GET /ext/v1/companion/manifest`**：全线统一使用 `key` 字段绑定状态键，标签页仅使用 3 个通用正交原语 `controls`、`browser`、`feed`。完整字段契约请直接查阅 **[`docs/ext-v1-spec.md`](../docs/ext-v1-spec.md)** 与 **[`examples/minimal-ext-py/ext_demo.py`](../examples/minimal-ext-py/ext_demo.py)**。
