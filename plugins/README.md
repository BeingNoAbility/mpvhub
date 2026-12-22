# mpvhub First-Party Plugins

本目录集中存放由本仓库维护的第一方 `mpv` 独立扩展插件。每个插件均自包含自己的文档、Lua 脚本、Go 入口、规格说明与测试，与根目录中立的 [`mpvhub`](../README.md) 保持严格的编译期与运行期单向隔离（插件可复用根 `pkg/` 通用基础设施，`mpvhub` 本体绝不反向依赖 `plugins/` 下任何代码）。

## 插件列表

| 插件 | 层级 / 语言 | 文档 | 核心能力与规范覆盖 |
| --- | --- | --- | --- |
| **`uvu-anime`** | L3 · Go + Lua | [uvu-anime/README.md](uvu-anime/README.md) | 弹弹play 弹幕三档无损渲染（`sub-add` / `secondary-sub` / `osd-pos`）+ Bangumi 单集评论与条目长评 OSD + 手机副屏 4 原语联动 |
| **`sub-pause`** | L1 · MuJS (`.js`) | [sub-pause/README.md](sub-pause/README.md) | 逐句字幕边界自动暂停（外语精听跟读）；零 `optionsSchema` 示范 MuJS 自动扫描表单、`Preexisting` 保真与模板 4 层合并 |
| **`chapter-skip`** | L2 · Lua | [chapter-skip/README.md](chapter-skip/README.md) | MKV 片头/片尾/赞助章节正则自动跳过与一键撤销；示范完整 L2 `optionsSchema`（含离线 `secret` 写只 `0600`）、`l10n`、`slot:mpvhub.chapter-skip` 与托管按键 |
| **`sharpen-lite`** | Shader · GLSL | [sharpen-lite/README.md](sharpen-lite/README.md) | 超低开销对比度自适应末端锐化着色器；示范 v1 五阶段着色器管线 `sharpen` 阶段排序与声明式 `glsl-shaders-append` |
| **`file-remote`** | L3 · Python 3 + Lua | [file-remote/README.md](file-remote/README.md) | 跨语言零依赖 Python 远程选片浏览器；示范 TCP loopback + 64-hex 密钥、非 JSON `.conf` 保注释 `renderedText` 写盘、`slot:media-browser` 与手机副屏 N 级目录钻取 |
| **`bookmarks`** | L3 · Go + Lua | [bookmarks/README.md](bookmarks/README.md) | 零依赖 Go 时间戳书签与 A-B 循环扩展；示范 L3 写只 `0600` 密钥三态（`env` 绝不落盘）、`controls` 全控件与多插件同窗并发 |

## 开发新插件（v1 冻结规范）

任何语言编写的插件均可按 L1 / L2 / L3 渐进接入 `mpvhub`：

- **[插件开发总指南（v1）](../docs/plugin-dev-guide.md)** — L1/L2/L3 接入路径、`input-ipc-server` 唯一命名约定、本地开发与验证闭环（`lint` -> `pack` -> `install --local` -> `ext-check`）
- **[`ext-v1` 运行时扩展协议规范](../docs/ext-v1-spec.md)** — 完整固定规范路由、非 JSON `renderedText` 写盘、`secret` 写只三态、Companion 4 原语线缆协议 · [JSON Schema](../docs/schemas/ext-v1.schema.json)
- **[`mpv-pkg` 打包与清单规范](../docs/mpv-pkg-spec.md)** — `manifest.yaml`、SemVer 2.0.0、虚拟槽位、5 阶段着色器管线与 Ed25519 签名工具链
- **[`<100` 行零依赖 Python 极简示例](../examples/minimal-ext-py/)** — 开箱可运行的 `ext-v1` 参考实现，可直接用 `mpvhub ext-check` 验证

### 最小 `ext-v1` 注册与清单速览

1. **向 `<runtimeDir>/instances/<instanceId>.json` 写入的 `role: "extension"` 注册记录（启动写一次，退出删一次）**：
```json
{
  "instanceId": "a1b2c3d4",
  "role": "extension",
  "pid": 23456,
  "mpvPid": 12345,
  "rpcNetwork": "tcp",
  "rpcAddr": "127.0.0.1:45678",
  "rpcSecret": "<64+ hex chars>",
  "startedAt": 1734912000000,
  "extensions": [
    {
      "protocolVersion": "ext-v1",
      "pluginId": "acme/my-plugin",
      "displayName": "My Plugin",
      "configFile": "script-opts/my_plugin.conf",
      "configMode": "0644",
      "capabilities": {
        "adminSchema": true,
        "adminTune": true,
        "adminSave": true,
        "adminAction": true,
        "companionManifest": true,
        "companionState": true,
        "companionTune": true,
        "companionAction": true
      },
      "allowedCompanionRoutes": [
        "GET /ext/v1/companion/browse",
        "POST /ext/v1/companion/select"
      ]
    }
  ]
}
```

2. **`GET /ext/v1/companion/manifest` 响应示例**：
```json
{
  "protocolVersion": "ext-v1",
  "schemaVersion": 1,
  "pluginId": "acme/my-plugin",
  "displayName": "My Plugin",
  "quickActions": [{ "actionId": "toggle", "stateKey": "enabled", "onLabel": "关", "offLabel": "开" }],
  "tabs": [
    {
      "id": "items",
      "label": "浏览",
      "primitive": "browser",
      "searchable": true,
      "initialLoad": true,
      "browseEndpoint": "/ext/v1/companion/browse",
      "selectEndpoint": "/ext/v1/companion/select"
    },
    {
      "id": "tune",
      "label": "微调",
      "primitive": "controls",
      "toggles": [{ "key": "enabled", "onLabel": "开", "offLabel": "关" }],
      "sliders": [{ "key": "opacity", "label": "透明度", "min": 0.1, "max": 1.0, "step": 0.05, "format": "percent" }],
      "steppers": [{ "label": "偏移", "stateKey": "offsetSec", "actionId": "offset_delta", "step": 0.5, "unit": "s" }]
    }
  ]
}
```
