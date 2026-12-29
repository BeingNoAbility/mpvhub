# UvU 弹幕与 Bangumi 评论 (`uvu/uvu-anime`)

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

面向原版 `mpv` 的跨平台弹幕（弹弹play 与本地 Bilibili XML）、Bangumi 单集评论与长评 OSD 抽屉及手机副屏联动扩展。

## 功能特性

- **三档无损弹幕渲染**（绝不破坏原片主字幕）：
  1. **`sub-add` 模式**：当无主字幕激活（`sid == no`）且 `sub-visibility` 开启时启用，生成适配画面宽高比的原生 libass `\move()` 字幕轨，并自动保存与还原 `sub-ass-override`。
  2. **`secondary-sub` 模式（`mpv >= 0.39`）**：当已有主字幕且 `secondary-sid` 空闲时启用，将弹幕挂载至 `secondary-sid` 并设置 `secondary-sub-ass-override=no`（在退出、切轨或用户手动占用副字幕轨时自动还原）。
  3. **`osd-pos` 模式（通用兜底 / `mpv 0.37–0.38`）**：当 `secondary-sid` 不可用、已被占用或 `sub-visibility=no` 时自动切换，通过自适应 60 FPS（暂停时降频至 4 Hz）的 `osd-overlay("ass-events")` 在安全区域内（默认上方 78%）平滑绘制弹幕。
- **本地 `.xml` 离线弹幕与在线弹弹play 弹幕**：
  - 自动读取视频同目录下的 Bilibili `.xml` / `.danmaku.xml` 旁挂弹幕文件，100% 离线加载、零网络流量。
  - 通过视频前 16 MiB 哈希（MD5）、文件名及文件大小匹配在线弹弹play 弹幕，并附带 7 天本地磁盘缓存。
  - 内置离线简繁实时转换（零外部依赖）、5 秒内重复刷屏弹幕合并（`文本 xN`）、跨简繁关键词及 `re:` 正则屏蔽、来源平台过滤，以及滚动/顶部/底部/彩色弹幕独立开关。
- **Bangumi 单集评论与条目长评**：
  - 播放器内 OSD 抽屉（`Shift+c`）查看单集吐槽与番剧长评，支持默认 / 热门 / 最新排序、BBCode 富文本排版、防剧透遮罩、按需懒加载及可选打开自动暂停。
  - 默认直连 Bangumi 官方接口（`OFFICIAL`，头像与图片直连 `lain.bgm.tv`），同时支持按需切换 `GATEWAY` 备援网关，并内置 5 分钟 `GATEWAY -> OFFICIAL` 自动熔断回退机制。
- **手机副屏实时联动（通过 `mpvhub`）**：
  - 在受信任的局域网 Wi-Fi 下使用手机扫描 `mpvhub` 二维码，顶部自带弹幕显示/隐藏快捷按钮，并提供 4 个功能标签页：
    - **评论（Comments）**：在手机端舒适浏览 Bangumi 单集吐槽、切换默认 / 热门 / 最新排序、点按揭开剧透遮罩。
    - **长评（Reviews）**：浏览并阅读完整的 Bangumi 条目长评。
    - **匹配（Match）**：按番名关键词或 Bangumi 条目 ID 搜索并重新绑定 Bangumi 评论或弹弹play 弹幕。
    - **微调（Tune）**：纯会话级实时调节（不写入磁盘），随时切换弹幕开关、透明度、字号及 `+/-0.5s` 时间偏移。
- **离线与实时双模式 Studio 可视化配置**：
  - 即使未启动 `mpv`，也可在 `mpvhub` Studio 中通过 `--admin-only` 离线模式可视化配置外观、过滤规则、数据源与快捷键，并提供一键**测试连接**（直接校验尚未保存的草稿表单值）与**清理本地缓存**；`mpv` 运行期间修改视觉参数可直接实时预览。

## 运行环境

- 原版 **`mpv >= 0.37.0`**（推荐 **`mpv >= 0.39`**，以在开启主字幕时使用 `secondary-sid` 无损渲染）。
- **`mpvhub >= 0.2.0`**，用于插件商店一键安装、Studio 可视化配置与手机副屏联动。
- 仅在需要从源码自行编译零依赖 `uvu-anime` 守护进程二进制时，才需要 **Go 1.26+**。

## 安装方式

### mpvhub 插件商店（推荐）

打开 **`mpvhub` Studio**，搜索 **UvU 弹幕与 Bangumi 评论**（`UvU Anime`）并点击**安装**。该插件也包含在 **二次元追番全家桶** 开箱套装中。

### mpvhub 命令行

```bash
mpvhub install uvu/uvu-anime
```

### 从源码构建与手动安装（独立原版 `mpv`）

在仓库根目录编译零依赖 Go 守护进程：

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o uvu-anime ./plugins/uvu-anime/cmd/uvu-anime

# Windows（无控制台黑窗）：
# CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o uvu-anime.exe ./plugins/uvu-anime/cmd/uvu-anime
```

安装至 `mpv` 的 `scripts/uvu/` 目录（保持 `main.lua` 与 `uvu-anime(.exe)` 位于同一目录）：

```bash
# Linux / macOS
mkdir -p ~/.config/mpv/scripts/uvu
cp plugins/uvu-anime/uvu_plugin.lua ~/.config/mpv/scripts/uvu/main.lua
cp uvu-anime ~/.config/mpv/scripts/uvu/uvu-anime
# macOS 移除未签名二进制隔离属性：
# xattr -dr com.apple.quarantine ~/.config/mpv/scripts/uvu/uvu-anime

# Windows：将 uvu_plugin.lua 重命名为 main.lua，与 uvu-anime.exe 一起复制到
# %APPDATA%\mpv\scripts\uvu\（或便携版 <mpv_dir>\portable_config\scripts\uvu\）
```

开发调试期间也可直接通过 `--script` 启动（脚本会自动发现同目录下的 `uvu-anime`）：

```bash
mpv --script=./plugins/uvu-anime/uvu_plugin.lua /path/to/video.mkv
```

## 快捷键与使用说明

全部主要快捷键均可在 **`mpvhub` Studio** 或 `~~/script-opts/uvu_plugin.conf` 中自定义（默认采用显式 `Shift+` 写法，同时向后兼容旧版大写写法如 `C`、`M`、`D`、`J`、`Alt+J`）。将任意快捷键留空即可禁用。

| 默认快捷键 | 选项键名 | 功能说明 |
| --- | --- | --- |
| `Shift+c` | `key_comments` | 打开或关闭 Bangumi 单集评论与条目长评 OSD 抽屉 |
| `Shift+m` | `key_manual` | 打开弹幕 / Bangumi 手动匹配选择器 |
| `Shift+d` | `key_danmaku` | 开关弹幕显示*（会覆盖 `mpv` 原生 `Shift+D` 去色带快捷键，可随时修改或留空）* |
| `Alt+[` / `Alt+]` | `key_offset_minus` / `key_offset_plus` | 将弹幕时间轴提前 `-0.5s` 或延后 `+0.5s` |
| `j` / `Shift+j` | `key_sub_next` / `key_sub_prev` | 切换主字幕轨并自动跳过 UvU 注入的弹幕轨 |
| `Alt+j` / `Alt+Shift+j` | `key_sec_sub_next` / `key_sec_sub_prev` | 切换副字幕轨（`mpv >= 0.39`）并自动跳过 UvU 注入的弹幕轨 |
| *（留空）* | `key_studio` | 独立安装时可选绑定的 `mpvhub` Studio 唤起热键（默认留空，因 `mpvhub.lua` 已统一绑定 `Ctrl+,`；同时提供 `script-message uvu-open-studio`） |

### 评论与手动匹配 OSD 抽屉内操作

- **浏览与导航**：`Up`/`Down` 或鼠标滚轮滚动，`Left`/`Right` 切换标签页或翻页，`Tab` 切换匹配目标，`PgUp`/`PgDn` 翻页，`1`–`8` 数字快捷选择，`Enter` 打开/确认，`Backspace` 返回上级，`Esc` 关闭抽屉。
- **快捷操作**：`S` 循环切换评论排序（默认 / 热门 / 最新），`P` 开关防剧透遮罩，`O` 在浏览器中打开对应 Bangumi 页面，`B` 重新匹配 Bangumi 条目，`K` 输入关键词搜索，`R` 刷新数据。

## 配置说明

**UvU 弹幕与 Bangumi 评论**使用两份配置文件，两者均可在 **`mpvhub` Studio** 中可视化管理（支持离线与播放期间实时生效）：

1. **守护进程配置（`~~/script-opts/uvu_plugin.json`，文件权限 `0600`）** — 弹幕外观、屏蔽过滤、评论、数据源与密钥凭证。
2. **Lua 桥接配置（`~~/script-opts/uvu_plugin.conf`）** — 快捷键绑定、Lua 桥接 OSD 语言及原生搜索框行为。

### 数据源、官方中转 vs. 自建 `cfdanban` 网关与隐私说明

- **Bangumi 评论与长评（默认 `OFFICIAL` 直连）**：默认直接访问 Bangumi 官方接口（`api.bgm.tv`、`next.bgm.tv/p1`，图片直连 `lain.bgm.tv`），不经过任何中间服务器。仅当你所在网络直连不稳定时，才需在 Studio 中切换至 `GATEWAY`。
- **本地 `.xml` 离线弹幕（100% 离线）**：将 `<视频名>.xml` 或 `<视频名>.danmaku.xml` 放在视频同目录下即可本地加载弹幕，全程零网络请求。
- **官方预编译发布版 vs. 源码自编译版（`cfdanban` 中转）**：
  - 由于弹弹play 开放平台禁止在开源客户端二进制中硬编码 `AppSecret`，**官方发布构建**可能在编译期通过 `-ldflags` 注入只读 **`cfdanban`** 中转地址（`OfficialGatewayBaseURL` 派生 `/dandan` 与 `/bgm` 路径，以及可轮换的 `OfficialGatewayAPIKey`）。这些内置值仅驻留内存，绝不写入磁盘，也绝不会发送给用户自定义的第三方地址。
  - **源码 / 本地自行编译构建**默认将内置中转槽位留空（见 `internal/security/defaults.go`）。在源码构建中启用 `dandanplayUseProxy` 或 Bangumi `GATEWAY` 时，请填写你自建的 `cfdanban` 地址（如 `https://api.example.com/dandan` 或 `https://api.example.com/bgm`），或关闭中转以使用自己的弹弹play `AppID`/`AppSecret` 或离线 `.xml` 文件。
  - **最小化请求数据与零追踪**：在线匹配弹幕仅发送匹配剧集所需的视频前 16 MiB 哈希、文件名与文件大小——无账号体系、无行为追踪、服务端不落库不留日志。公共共享中转运行在 Cloudflare Workers 免费额度之上（尽力而为，无 SLA 承诺），且 `mpvhub` 核心本体始终保持零遥测。
- **只写 `0600` 凭证安全存储**：
  - `script-opts/uvu_plugin.json` 以原子写入方式落盘并强制设为 **`0600`** 权限（仅文件所有者可读写）。
  - 敏感密钥字段（`dandanplayAppSecret`、`dandanplayProxyApiKey`、`bangumiGatewayApiKey`）采用只写三态策略：留空则保持磁盘原值不变、输入新值则覆盖更新、显式清除则移除。RPC 接口绝不返回明文密钥（仅返回掩码尾号提示），通过环境变量传入的密钥也绝不会写入磁盘。

### 守护进程 JSON 配置（`~~/script-opts/uvu_plugin.json`，权限 `0600`）

#### 弹幕外观与排版

| 键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `danmakuEnabled` | 布尔值 | `true` | 播放视频时自动加载并显示弹幕 |
| `danmakuOpacity` | 数值（`0.1`–`1.0`） | `0.88` | 弹幕不透明度（`1.0` 为完全不透明） |
| `danmakuFontSize` | 数值（Studio 内 `16`–`72` px；有效范围 `12`–`96`） | `38` | 按 1080p 基准画布缩放的弹幕字号 |
| `danmakuDurationSec` | 数值（Studio 内 `3`–`16` 秒；有效范围 `2`–`20`） | `8.0` | 滚动弹幕横跨屏幕所需秒数 |
| `danmakuAreaRatio` | 数值（`0.25`–`1.0`） | `0.78` | 弹幕占屏幕顶部区域的比例（`0.78` 可避开底部字幕） |
| `danmakuMaxLines` | 整数（Studio 内 `2`–`24`；有效范围 `1`–`30`） | `12` | 同屏同时显示的最大弹幕行数 |
| `danmakuChConvert` | `0` \| `1` \| `2` | `1` | 离线繁简转换：`0` 保持原文、`1` 转为简体（默认）、`2` 转为繁体 |
| `danmakuStrokeWidth` | 数值（Studio 内 `0`–`6` px；有效范围 `0`–`8`） | `2.2` | 弹幕深色描边宽度 |
| `danmakuBold` | 布尔值 | `true` | 以粗体渲染弹幕文字 |
| `danmakuFontName` | 字符串 | 系统默认 | 弹幕字体名称（Windows 默认 `Microsoft YaHei UI`，macOS 默认 `PingFang SC`，Linux 默认 `sans-serif`） |
| `hudFontName` | 字符串 | 跟随 `danmakuFontName` | 评论与匹配 OSD 抽屉使用的字体名称 |
| `danmakuOffsetSec` | 数值（Studio 内 `-30`..`+30` 秒；有效范围 `-60`..`+60`） | `0.0` | 默认弹幕时间轴偏移（正数延后、负数提前） |

#### 弹幕过滤与评论

| 键名 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `danmakuMergeDuplicates` | 布尔值 | `true` | 将 5 秒内完全相同的弹幕合并显示为 `"文本 xN"` |
| `danmakuShowScroll` | 布尔值 | `true` | 显示滚动弹幕 |
| `danmakuShowTop` | 布尔值 | `true` | 显示顶部固定弹幕 |
| `danmakuShowBottom` | 布尔值 | `true` | 显示底部固定弹幕 |
| `danmakuShowColored` | 布尔值 | `true` | 显示非白色彩色弹幕 |
| `danmakuBlockedKeywords` | 字符串数组 | `[]` | 屏蔽关键词列表（跨简繁自动匹配；以 `re:` 开头支持正则表达式） |
| `danmakuBlockedSources` | 字符串数组 | `[]` | 屏蔽弹幕来源平台标签（如 `BiliBili`、`AcFun`、`Gamer`） |
| `bangumiCommentsEnabled` | 布尔值 | `true` | 启用按需懒加载的 Bangumi 单集评论与条目长评 |
| `commentsAutoPause` | 布尔值 | `false` | 打开评论抽屉时自动暂停播放，关闭后自动恢复 |

#### 数据源、中转、凭证与缓存

| 键名 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `dandanplayUseProxy` | 布尔值 | `true`（含内置中转的发布版）/ `false`（源码构建） | 通过只读 `cfdanban` 中转转发弹弹play 请求 |
| `dandanplayProxyUrl` | 字符串 | `""` | 自建 `cfdanban` 弹弹play 接口地址（无内置中转且开启中转时必填） |
| `dandanplayProxyApiKey` | 密钥*（只写 `0600`）* | `""` | 自建 `cfdanban` 中转的可选访问 API 密钥 |
| `dandanplayAppId` | 字符串 | `""` | 你自己的弹弹play `AppID`（仅在关闭中转直连官方接口时需要） |
| `dandanplayAppSecret` | 密钥*（只写 `0600`）* | `""` | 你自己的弹弹play `AppSecret` |
| `bangumiSourcePreset` | `OFFICIAL` \| `GATEWAY` \| `CUSTOM` | `OFFICIAL` | Bangumi 评论数据源预设 |
| `bangumiGatewayUrl` | 字符串 | `""` | 自建 `cfdanban` Bangumi 接口地址（无内置中转且选用 `GATEWAY` 时必填） |
| `bangumiGatewayApiKey` | 密钥*（只写 `0600`）* | `""` | 自建 Bangumi 网关的可选访问 API 密钥 |
| `networkProxyUrl` | 字符串 | `""` | 可选的插件级网络代理（`http://host:port` 或 `socks5://host:port`，不支持 URL 内嵌账号密码） |
| `localBiliXmlSidecar` | 布尔值 | `true` | 自动加载同目录 `<视频名>.xml` 或 `<视频名>.danmaku.xml` 离线弹幕 |
| `danmakuDiskCacheEnabled` | 布尔值 | `true` | 将已获取的弹幕在本地磁盘缓存 7 天 |
| `danmakuAllowInsecureHttpFallback` | 布尔值 | `false` | 允许非本机回环地址的自建局域网中转使用明文 HTTP（默认仅允许 HTTPS 与本机回环） |

*（Studio 表单之外另有以下进阶 JSON 字段会原样保留在磁盘配置中：`dandanplayBaseUrl`、`bangumiOfficialBaseUrl`、`bangumiNextBaseUrl`、`bangumiImageBaseUrl`、`hashTimeoutMillis` [`4000`]、`requestTimeoutMillis` [`12000`] 与 `cacheDir`。）*

### Lua 桥接配置（`~~/script-opts/uvu_plugin.conf`）

| 选项键名 | 默认值 | 说明 |
| --- | --- | --- |
| `osd_language` | `auto` | Lua 桥接层 OSD 提示语言：`auto`（实时跟随 `user-data/mpvhub-locale`）、`zh-CN` 或 `en` |
| `prefer_external_prompt` | `no` | 设为 `yes` 时，按 `K` 关键词搜索优先调用系统原生对话框（`zenity`/`kdialog`/`PowerShell`/`osascript`）而非 `mp.input` |
| `key_comments` / `key_manual` / `key_danmaku` | `Shift+c` / `Shift+m` / `Shift+d` | 评论抽屉、手动匹配与弹幕显示开关主快捷键 |
| `key_studio` | *（留空）* | 独立安装时可选绑定的 `mpvhub` Studio 唤起快捷键（例如 `Ctrl+,`） |
| `key_offset_minus` / `key_offset_plus` | `Alt+[` / `Alt+]` | 将弹幕时间偏移调整 `-0.5s` / `+0.5s` |
| `key_sub_next` / `key_sub_prev` | `j` / `Shift+j` | 切换主字幕轨并跳过 UvU 弹幕轨 |
| `key_sec_sub_next` / `key_sec_sub_prev` | `Alt+j` / `Alt+Shift+j` | 切换副字幕轨（`mpv >= 0.39`）并跳过 UvU 弹幕轨 |
| `daemon_path` / `config_path` / `cache_dir` / `debug_state` | *（留空 / `no`）* | 可选运行时路径与调试覆盖项 |

### 环境变量覆盖

- **运行与路径**：`UVU_PLUGIN_CONFIG`、`UVU_ANIME_BIN`、`UVU_CACHE_DIR`、`UVU_PROMPT_CMD`
- **外观与行为**：`UVU_DANMAKU_FONT`、`UVU_HUD_FONT`、`UVU_DANMAKU_CH_CONVERT`、`UVU_DANMAKU_DISK_CACHE`、`UVU_COMMENTS_AUTO_PAUSE`
- **网络与代理**：`UVU_NETWORK_PROXY`（`http://host:port` 或 `socks5://host:port`）
- **Bangumi**：`UVU_BANGUMI_SOURCE_PRESET`、`UVU_BANGUMI_GATEWAY_URL`、`UVU_BANGUMI_GATEWAY_API_KEY`、`UVU_BANGUMI_BASE_URL`、`UVU_BANGUMI_NEXT_URL`、`UVU_BANGUMI_IMAGE_URL`
- **弹弹play**：`UVU_DANDANPLAY_USE_PROXY`、`UVU_DANDANPLAY_PROXY_URL`、`UVU_DANDANPLAY_PROXY_API_KEY`、`UVU_DANDANPLAY_BASE_URL`、`UVU_DANDANPLAY_APP_ID`、`UVU_DANDANPLAY_APP_SECRET`

### 扩展协议、测试与上游溯源

- **扩展协议**：声明提供 `provides: ["slot:danmaku"]`，基于 `0600` 权限 Unix 套接字（Linux/macOS）或本机回环 TCP `127.0.0.1:0`（Windows）实现 `ext-v1` 协议，支持 64 位十六进制 Bearer 鉴权、SSE `/ext/v1/events`、CAS 原子保存及 `--admin-only` 离线配置模式（`MPVHUB_EXT_MODE=admin-only`）。
- **验证命令**：
  ```bash
  go test -count=1 -v -race ./plugins/uvu-anime/...
  go run ./plugins/uvu-anime/cmd/uvu-anime --dump-canonical-settings
  ```
- **上游溯源**：自 [UvU-Player](https://github.com/BeingNoAbility/UvU-Player) 提交 `8b64dc5`（`archive/desktop-mpv-final`）起独立维护。模块映射与拉取同步指南详见 [spec/UPSTREAM.md](spec/UPSTREAM.md)。

## 开源许可

- 插件主体代码采用 **GNU 通用公共许可证 v3.0（GPL-3.0）** 开源 — 详见 [LICENSE](LICENSE)。
- 内置零依赖简繁转换词表（`internal/danmaku/zhconv_table.go`）由 [OpenCC (Open Chinese Convert)](https://github.com/BYVoid/OpenCC) 生成，遵循 **Apache-2.0** 许可证。
