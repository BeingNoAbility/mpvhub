# mpvhub First-Party Plugins

本目录集中存放由本仓库维护的第一方 `mpv` 独立扩展插件。每个插件均自包含自己的文档、Lua 脚本、Go 入口、规格说明与测试，与根目录中立的 [`mpvhub`](../README.md) 保持严格的编译期与运行期单向隔离（插件可复用根 `pkg/` 通用基础设施，`mpvhub` 本体绝不反向依赖 `plugins/` 下任何代码）。

## 插件列表

| 插件 | 文档 | 核心能力 | `ext-v1` Studio / 副屏联动 |
| --- | --- | --- | --- |
| **`uvu-anime`** | [uvu-anime/README.md](uvu-anime/README.md) | 弹弹play 弹幕三档无损渲染（`sub-add` / `secondary-sub` / `osd-pos`）+ Bangumi 单集评论与条目长评 OSD | 支持（实时无写盘弹幕微调、搜索改绑、手机副屏评论/长评阅读） |

## 编写新插件

任何希望接入 `mpvhub` Studio 面板或手机副屏的插件，只需通过 `pkg/runtimehub` 注册实例并实现中立的本地 `ext-v1` HTTP RPC 契约即可：

- **Admin 调参扩展**：实现 `GET /v1/extension/schema`、`POST /v1/config/validate`、`POST /v1/config/reload` 及内存级调参接口（零磁盘写权限，落盘由 `mpvhub` 经 CAS 原子写入完成）。
- **手机副屏扩展**：实现 `GET /v1/companion/manifest` 声明数据驱动的标签原语（`thread-list`、`article-list`、`search-picker`、`quick-sliders`）与路由白名单，无需修改 `mpvhub` 前端即可热插拔展示。
