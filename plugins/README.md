# mpvhub Official Plugins / mpvhub 官方插件

**12 official plugins built for stock [mpv](https://mpv.io/) — install any of them with one click inside [mpvhub](../README.md).**

Every plugin in this folder works alongside unmodified `mpv`, installs cleanly without copying files by hand, and is checked so default shortcuts never clash with each other. Each plugin comes with its own guide and open-source license.

**12 款面向原版 [mpv](https://mpv.io/) 打造的官方第一方插件——在 [mpvhub](../README.zh-CN.md) 插件商店里即可一键安装。**

这里的所有插件均直接配合原版 `mpv` 使用，无需手动复制脚本，默认快捷键彼此零冲突，且每款插件都附带独立的使用说明与开源许可证。

---

## All 12 Official Plugins / 全部 12 款官方插件

| Plugin / 插件 | Guide / 说明 | What It Does / 功能简介 |
| --- | --- | --- |
| **`uvu-anime`** | [Guide / 说明](uvu-anime/README.md) | **Anime comments & danmaku**: Browse Bangumi episode comments and reviews right in `mpv`, play local `.xml` danmaku offline, or enable optional online Dandanplay danmaku, with matching phone remote controls.<br>**追番评论与弹幕**：在 `mpv` 里直接看 Bangumi 单集评论与长评，支持本地 `.xml` 离线弹幕与可选在线弹弹play 弹幕，并可与手机副屏遥控联动。 |
| **`hold-speed`** | [Guide / 说明](hold-speed/README.md) | **Hold to fast-forward**: Press and hold a shortcut for temporary 2×/3× speed; let go to snap right back to your previous speed.<br>**长按临时倍速**：长按快捷键临时开启 2×/3× 快进，松手瞬间恢复原本倍速。 |
| **`smart-pause`** | [Guide / 说明](smart-pause/README.md) | **Auto-pause on minimize**: Pauses video when you minimize or switch away and resumes seamlessly when you return — never interrupts music-only playback or overrides a manual pause.<br>**最小化自动暂停**：窗口最小化或切走时自动暂停，切回后无缝续播；纯听歌不打断，也绝不误恢复手动暂停的画面。 |
| **`stream-reload`** | [Guide / 说明](stream-reload/README.md) | **Auto-reconnect streams**: Automatically reconnects stalled NAS, WebDAV, or online streams and resumes right where playback left off.<br>**断流自动重连**：NAS、WebDAV 或在线流媒体卡顿断流后自动重连，并无缝回到原进度继续播放。 |
| **`auto-crop`** | [Guide / 说明](auto-crop/README.md) | **One-key black-bar crop**: Automatically detects and trims 21:9 letterbox black bars on ultrawide movies, and restores the original frame cleanly anytime.<br>**一键自动去黑边**：自动检测并裁掉超宽屏电影的上下黑边，随时一键无损还原原画面。 |
| **`night-audio`** | [Guide / 说明](night-audio/README.md) | **Late-night audio & clear voice**: Switch between gentle loudness leveling (no sudden explosions waking the room) and clearer dialogue in three easy modes.<br>**深夜护耳与清晰人声**：柔和平衡响度（不怕突然炸耳）与人声增强三档轻松切换，不破坏你原有的音频设置。 |
| **`sleep-timer`** | [Guide / 说明](sleep-timer/README.md) | **Bedtime countdown**: Set a 15/30/45/60-minute timer or stop at the end of the current episode, with a gentle volume fade-out that restores your original volume next time.<br>**睡前定时休眠**：支持 15/30/45/60 分钟倒计时或播完本集停播，结束前平滑渐弱音量，取消或下次续播自动恢复原音量。 |
| **`sub-pause`** | [Guide / 说明](sub-pause/README.md) | **Language-learning helper**: Pause automatically after every subtitle line, replay a sentence with one key, or hide subtitles for blind listening and peek when needed.<br>**外语精听学习助手**：字幕逐句自动暂停、一键单句复读、盲听隐藏字幕并可定时偷看。 |
| **`chapter-skip`** | [Guide / 说明](chapter-skip/README.md) | **Auto-skip openings & endings**: Automatically jumps past OP, ED, and sponsor chapters in videos, with one-key undo whenever you want to watch them.<br>**自动跳过片头片尾**：自动跳过影片中的片头、片尾与赞助章节，支持一键撤销回到跳过点。 |
| **`sharpen-lite`** | [Guide / 说明](sharpen-lite/README.md) | **Lightweight picture sharpening**: Adds crisp detail with minimal GPU overhead.<br>**轻量画面锐化**：超低开销的画面锐化效果，让细节更通透且不拖慢设备。 |
| **`file-remote`** | [Guide / 说明](file-remote/README.md) | **Phone media browser**: Browse your local video folder (`~/Videos` / `~/Movies` by default) from your phone and start playing on your screen from the couch or bed.<br>**手机远程选片**：躺在沙发或床上用手机浏览电脑里的视频文件夹（默认仅限系统视频目录），直接点播。 |
| **`bookmarks`** | [Guide / 说明](bookmarks/README.md) | **Timestamp bookmarks & A–B loops**: Save favorite moments, loop scenes on repeat, and jump directly to bookmarks from your desktop or phone.<br>**时间书签与片段循环**：收藏精彩时间点、设置 A-B 循环片段，电脑与手机副屏都能随时一键跳转。 |

> Looking for community scripts, shaders like Anime4K, or free subtitle fonts? Browse the full **[mpvhub Plugin Store](https://beingnoability.github.io/mpvhub-registry/)** (32 ready-to-install packages & 7 Starter Packs).
>
> 还想找社区精选脚本（如 `uosc`、`Anime4K`）或免费字幕字体？欢迎直接浏览 **[mpvhub 在线插件商店](https://beingnoability.github.io/mpvhub-registry/)**（含 32 款可一键安装资产与 7 套开箱配方）。

---

<details>
<summary><strong>For Plugin Developers / 插件开发者技术细节与规范导航</strong></summary>

### Architecture & Isolation / 架构隔离说明

Each plugin under `plugins/` is self-contained with its own documentation, license, Lua/MuJS scripts, Go/Python entrypoints, and tests. It maintains strict compile-time and runtime one-way isolation from the plugin-neutral root [`mpvhub`](../README.md): plugins may reuse shared root `pkg/` helpers, while `mpvhub` core never imports or depends on any code under `plugins/`.

本目录下每个插件均自包含文档、许可证、Lua/MuJS 脚本、Go/Python 入口与测试，与根目录 100% 插件中立的 [`mpvhub`](../README.zh-CN.md) 保持严格的编译期与运行期单向隔离（插件可复用根 `pkg/` 通用基础设施，`mpvhub` 本体绝不反向依赖 `plugins/` 下任何代码）。

### Technical Tier & Specification Coverage / 插件技术层级与规范覆盖

| Plugin | Tier / Language | Technical & Protocol Coverage |
| --- | --- | --- |
| **`uvu-anime`** | L3 · Go + Lua | 三档无损弹幕渲染（`sub-add` / `secondary-sub` / `osd-pos`，本地 `.xml` 离线可用，在线弹弹play 支持官方凭证或自建代理）+ 本地繁简转换 + Bangumi 官方直连单集评论与长评 OSD + Companion 3 原语（`controls` / `browser` / `feed`）联动 |
| **`hold-speed`** | L2 · Lua | 示范 `mode: hold`、`script-binding` 与 `{complex=true}` 复合按住/松手热键 |
| **`smart-pause`** | L2 · Lua | 窗口最小化/失焦状态机与纯音频检测，绝不误恢复手动暂停状态 |
| **`stream-reload`** | L2 · Lua | 指数退避断流重连与断点恢复（兼容 `mpv 0.37/0.38+` 与 `keep-open=yes`） |
| **`auto-crop`** | L2 · Lua | `cropdetect` 自动裁边，使用独立命名滤镜 `@mpvhub_auto_crop_detect` 避免覆盖用户现有滤镜链 |
| **`night-audio`** | L2 · Lua | 独立命名音频滤镜 `@mpvhub_night_audio`，不覆盖原有 `af` 配置 |
| **`sleep-timer`** | L2 · Lua | 渐弱音量状态机，支持取消或续播时自动恢复原音量 |
| **`sub-pause`** | L1 · MuJS (`.js`) | 零 `optionsSchema` 示范 L1 MuJS 静态自动扫描表单与 `Preexisting` 保真 |
| **`chapter-skip`** | L2 · Lua | 示范完整 L2 `optionsSchema`（含离线 `secret` 写只 `0600`）与托管按键 |
| **`sharpen-lite`** | Shader · GLSL | 示范五阶段着色器管线 `sharpen` 阶段排序与声明式 `glsl-shaders-append` |
| **`file-remote`** | L3 · Python 3 + Lua | 基于 `mpvhub ext-serve` 托管的跨语言零依赖 Python 扩展；示范非 JSON `.conf` 保注释写盘与 Companion N 级目录浏览（`browser`） |
| **`bookmarks`** | L3 · Go + Lua | 零依赖 Go 扩展；示范 L3 写只 `0600` 密钥三态、`controls` 全控件与多插件同窗并发 |

### Developer Guides & Protocol Specs / 开发新插件与规范文档

Plugins written in any language can integrate progressively at L1, L2, or L3:

- **[Plugin Authoring Guide / 插件开发总指南](../docs/plugin-dev-guide.md)** — L1/L2/L3 onboarding, `mpvhub ext-serve` cross-platform supervision, unique `input-ipc-server` naming, live locale & `script-opts` hot-push, and the 5-step local verification loop (`lint` → `pack` → `scan` → `install --local` → `ext-check`)
- **[`ext-v1` Runtime Extension Spec / 运行时扩展协议规范](../docs/ext-v1-spec.md)** — Canonical HTTP routes, non-JSON `renderedText` writes, write-only tri-state `secret` handling, Companion 3 orthogonal primitives (`controls` / `browser` / `feed`), and optional SSE · [JSON Schema](../docs/schemas/ext-v1.schema.json)
- **[`mpv-pkg` Packaging & Manifest Spec / 打包与清单规范](../docs/mpv-pkg-spec.md)** — `manifest.yaml`, SemVer 2.0.0, virtual slots, 5-stage shader pipeline, `shaderPresets`, `osOverrides`, `capabilities` static audit, and Ed25519 signing toolchain
- **[Minimal Zero-Dependency Python `ext-v1` Example / Python 极简示例](../examples/minimal-ext-py/)** — ~165-line full Admin + Companion reference managed by `mpvhub ext-serve` (~45 lines for single-plane), verified via `mpvhub ext-check`

### Concise `ext-v1` Quick-Start / 极简 `ext-v1` 接入速览

1. **Launch via `mpvhub ext-serve` (recommended — handles cross-platform orphan cleanup, auth tokens, and `instances/<id>.json` registration automatically)**:
   ```bash
   mpvhub ext-serve --mpv-pid <pid> --mpv-socket <ipc> -- python3 my_ext.py
   ```
2. **Single source of truth for capabilities — `GET /ext/v1/health`**: return `{ ok, protocolVersion: "ext-v1", instanceId, startedAt, extensions: [...] }` (do not write `extensions[]` into `instances/<id>.json`).
3. **`GET /ext/v1/companion/manifest`**: bind state uniformly via `key` and declare tabs using only the 3 orthogonal primitives `controls`, `browser`, and `feed`. See **[`docs/ext-v1-spec.md`](../docs/ext-v1-spec.md)** and **[`examples/minimal-ext-py/ext_demo.py`](../examples/minimal-ext-py/ext_demo.py)** for the full contract.

</details>
