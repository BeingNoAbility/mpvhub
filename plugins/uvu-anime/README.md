# UvU Anime Plugin for `mpv` (`uvu_plugin.lua` + `uvu-anime`)

> 返回主仓库导航：[`mpvhub` README](../../README.md) · [插件目录总览](../README.md)

一款面向原版上游 **`mpv >= 0.37`**（Linux / macOS / Windows）的独立跨平台弹幕与 Bangumi 评论插件，不魔改 `mpv` 二进制，支持三档无损弹幕渲染、OSD 评论/长评阅读器，并可通过 `ext-v1` 本地协议无缝接入 [`mpvhub`](../../README.md) 的可视化调参面板与手机副屏伴侣。

> **上游溯源**：源自 [UvU-Player](https://github.com/BeingNoAbility/UvU-Player) commit `8b64dc5`（归档标签 `archive/desktop-mpv-final`）。详见 [spec/UPSTREAM.md](spec/UPSTREAM.md)。

---

## 构建守护进程

在仓库根目录执行（需要 **Go 1.22+**，零外部依赖）：

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o uvu-anime ./plugins/uvu-anime/cmd/uvu-anime

# Windows 无黑框 GUI 构建：
# CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o uvu-anime.exe ./plugins/uvu-anime/cmd/uvu-anime
```

## 安装到 `mpv`

下载对应平台的 `uvu-anime-<tag>-<os>-<arch>.{tar.gz,zip}` 发布归档，解压其中的 `uvu/` 目录到 `mpv` 的 `scripts/` 目录（使 `scripts/uvu/main.lua` 与 `scripts/uvu/uvu-anime(.exe)` 同级）：

```bash
# Linux / macOS
mkdir -p ~/.config/mpv/scripts/uvu
cp plugins/uvu-anime/uvu_plugin.lua ~/.config/mpv/scripts/uvu/main.lua
cp uvu-anime ~/.config/mpv/scripts/uvu/uvu-anime
# macOS 未公证二进制首次放行：
# xattr -dr com.apple.quarantine ~/.config/mpv/scripts/uvu/uvu-anime

# Windows: %APPDATA%\mpv\scripts\uvu\（或便携版 <mpv_dir>\portable_config\scripts\uvu\）
```

或者开发期单文件临时挂载（`--script` 会自动发现同目录下的 `uvu-anime`）：

```bash
mpv --script=./plugins/uvu-anime/uvu_plugin.lua /path/to/video.mkv
```

---

## 快捷键

| 快捷键 | 功能 |
| --- | --- |
| `Shift+C` (`C`) | 打开/关闭 Bangumi 单集评论与条目长评 OSD 抽屉（首次打开懒加载归属） |
| `Shift+M` (`M`) | 打开免输入法分页手动匹配选择器（弹幕与 Bangumi 条目） |
| `Shift+D` (`D`) | 开关弹幕显示（默认 `D` 会覆盖 mpv 原生 `cycle deband`，可在 `script-opts/uvu_plugin.conf` 通过 `key_danmaku` 修改或留空禁用） |
| `script-message uvu-open-studio`（可选 `key_studio`） | 唤起 `mpvhub Studio` 可视化调参面板（`key_studio` 默认留空，由 `mpvhub.lua` 统一绑定 `Ctrl+,`；未安装 `mpvhub.lua` 时可在 `script-opts/uvu_plugin.conf` 中设置 `key_studio=Ctrl+,`） |
| `Alt+[` / `Alt+]` | 弹幕时间轴微调 `-0.5s` / `+0.5s`（范围 `[-60s, +60s]`） |
| `j` / `J` | 切换主字幕轨并自动跳过注入的 `UvU Danmaku` 轨（可在 `script-opts/uvu_plugin.conf` 自定义 `key_sub_next` / `key_sub_prev`） |
| `Alt+j` / `Alt+J` | `mpv >= 0.39` 切换次字幕轨并跳过主轨与弹幕轨（`key_sec_sub_next` / `key_sec_sub_prev`） |
| HUD 内按键 (`C` / `M`) | `↑/↓` 或滚轮滚动，`←/→` 切页或切标签，`Tab` 切换目标，`PgUp`/`PgDn` 翻页，`1-8` 当页快选，`Backspace` 返回，`Enter` 查看详情/确认，`S` 切换评论排序（默认/热门/最新），`P` 开关剧透遮罩（`[mask]`），`O` 浏览器打开条目页，`B` 跳转 Bangumi 手动绑定，`K` 关键词搜索（支持 `mp.input` 或原生系统弹窗 `prefer_external_prompt=yes` / `UVU_PROMPT_CMD`），`R` 刷新，`Esc` 关闭 |

---

## 三档无损弹幕渲染架构

1. **`sub-add` 模式**：当前未启用主字幕（`sid == no`）且开启字幕可见性时启用——生成适配视频宽高比（`video-params/aspect`）的原生 libass `\move()` 弹幕轨，自动保存并恢复用户原有的 `sub-ass-override`。
2. **`secondary-sub` 模式（`mpv >= 0.39`）**：已有主字幕且 `secondary-sid` 空闲时启用——通过 `sub-add <tmp.ass> auto` 挂载到次字幕轨并设置 `secondary-sub-ass-override=no`（退出、切换或被用户占用时自动还原），绝不劫持主字幕。
3. **`osd-pos` 模式（全版本兜底 / `mpv 0.37–0.38`）**：次字幕不可用、`sub-visibility=no` 或用户已占用 `secondary-sid` 时自动切换——在字幕安全区（默认顶部 78%）以自适应 60 FPS（暂停 4 Hz）`osd-overlay("ass-events")` 渲染，不触碰任何字幕轨。

---

## 配置与环境变量

JSON 配置默认从 `mpv` 活动配置根目录加载（`~~/script-opts/uvu_plugin.json`）：

- **弹幕外观与过滤**：`danmakuFontName`、`hudFontName`、`danmakuFontSize`、`danmakuOpacity`、`danmakuDurationSec`、`danmakuMaxLines`、`danmakuAreaRatio`（`0.25..1.0`）、`danmakuChConvert`（`0` 原文 / `1` 简体 / `2` 繁体，内置零依赖本地双向繁简转换）、`danmakuBlockedKeywords`（支持 `re:<regex>`）、`danmakuBlockedSources`、`danmakuDiskCacheEnabled`、`hashTimeoutMillis`
- **数据源与隐私透明说明**：
  - **Bangumi 单集评论与条目长评**：默认**直连官方接口（`OFFICIAL`）**，评论图片直连 `lain.bgm.tv`，不经过中转；若直连 `bgm.tv` 网络受限，可在控制中心一键切换为 `GATEWAY` 走官方或自建 `cfdanban` 网关（标准 `/v0/*` + `/p1/*` 路径，异常自动熔断回退官方）。
  - **本地离线弹幕**：支持同目录同名 `.xml`（B站格式）离线加载，全程零联网。
  - **弹弹play 在线弹幕（`cfdanban` 只读签名中转）**：
    1. **架构与目的**：源码不含任何混淆凭证；为满足弹弹play 开放平台对 `AppSecret` 不得硬编码进开源客户端二进制的要求，正式发行版预留了构建期 `cfdanban`（Cloudflare Workers 开源只读签名网关）接入槽位，采用诚实请求头 `mpvhub-uvu-anime/<ver> (+https://github.com/BeingNoAbility/mpvhub)`。
    2. **最小请求载荷与零追踪**：仅在匹配弹幕时发送视频前 16 MiB MD5 哈希、文件名与文件大小；无账号、无设备指纹、无追踪、不记录日志也不落库。
    3. **无 SLA 与主程序零遥测**：公共网关运行于 Cloudflare Workers 免费额度（10 万次/天，无 SLA 保障）；`mpvhub` 主程序本身始终保持 **0 遥测**。
    4. **完全自主可控**：随时可在 `mpvhub` 控制中心一键关闭代理、改填你自己的弹弹play `AppID`/`AppSecret`、仅用本地 `.xml`，或自行部署同款 `cfdanban` 网关（填写 `/dandan` 与 `/bgm` 地址即可）；构建期注入的网关地址与密钥仅驻留内存，绝不落盘，也绝不发送给第三方自定义地址。
- **评论 HUD**：`bangumiCommentsEnabled`、`commentsAutoPause`
- **Lua 选项（`~~/script-opts/uvu_plugin.conf`）**：`osd_language=auto`（自动跟随 `user-data/mpvhub-locale`）、`prefer_external_prompt=yes`、`key_comments`、`key_manual`、`key_danmaku`、`key_studio`、`key_offset_minus`、`key_offset_plus`、`key_sub_next`、`key_sub_prev`、`key_sec_sub_next`、`key_sec_sub_prev`
- **常用环境变量覆盖**：
  - `UVU_DANMAKU_FONT` / `UVU_HUD_FONT` / `UVU_DANMAKU_CH_CONVERT` / `UVU_DANMAKU_DISK_CACHE` / `UVU_COMMENTS_AUTO_PAUSE`
  - `UVU_NETWORK_PROXY`（支持 `http://host:port` / `socks5://host:port`）
  - `UVU_BANGUMI_SOURCE_PRESET`（默认 `OFFICIAL`，可选 `GATEWAY` / `CUSTOM`）与 `UVU_BANGUMI_GATEWAY_URL` / `UVU_BANGUMI_GATEWAY_API_KEY`
  - `UVU_DANDANPLAY_USE_PROXY` / `UVU_DANDANPLAY_PROXY_URL` / `UVU_DANDANPLAY_PROXY_API_KEY`
  - `UVU_DANDANPLAY_BASE_URL` / `UVU_DANDANPLAY_APP_ID` / `UVU_DANDANPLAY_APP_SECRET`
  - `UVU_BANGUMI_BASE_URL` / `UVU_BANGUMI_NEXT_URL` / `UVU_BANGUMI_IMAGE_URL`
  - `UVU_CACHE_DIR` / `UVU_PROMPT_CMD`

---

## 与 `mpvhub` 联动与共存

- **安装共存与包清单**：将 `mpvhub` 二进制放入系统 `PATH` 或 `~~/.mpvhub/bin/`；将 `uvu-anime` 解压至 `~~/scripts/uvu/`（或直接通过 `mpvhub` 与 [manifest.yaml](manifest.yaml) 安装）。二者完全解耦：可仅装 `uvu-anime` 离线使用，也可搭配 `mpvhub` 获得 WebUI 调参与手机副屏（`mpvhub.lua` 默认负责 `Ctrl+,` 唤起 Studio，`uvu_plugin.lua` 默认 `key_studio=""` 避免热键冲突；独立使用时可在 `script-opts/uvu_plugin.conf` 中配置 `key_studio=Ctrl+,`）。
- **桌面端 Studio**：自动通过本机 `runtimehub` 发现运行中的 `uvu-anime` 实例并渲染实时无写盘弹幕调参面板，保存时经 `mpvhub` 完成校验与 CAS 原子写盘；
- **手机端 Companion 副屏**：自动展示「单集评论 / 条目长评 / 搜番改绑 / 弹幕微调」四个数据驱动标签页，无需修改 `mpvhub` 本体代码。

---

## 测试

```bash
# Go 单元测试与全部 9 份算法对齐 Fixture 回归
go test -count=1 -v -race ./plugins/uvu-anime/...

# 校验规范配置 JSON Schema
go run ./plugins/uvu-anime/cmd/uvu-anime --dump-canonical-settings > /tmp/uvu-settings.json
```

---

## 开源许可与致谢

- 本插件主体遵循 **GPL-3.0** 许可协议。
- 内置零依赖双向繁简转换码表（`internal/danmaku/zhconv_table.go`）基于 [OpenCC (Open Chinese Convert)](https://github.com/BYVoid/OpenCC) 标准字表与高频词组数据生成，遵循 **Apache-2.0** 许可协议。
