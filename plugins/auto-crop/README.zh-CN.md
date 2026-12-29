# 超宽屏自动去黑边（`mpvhub/auto-crop`）

[English](README.md) | 简体中文

[mpvhub](../../README.zh-CN.md) · [全部官方插件](../README.zh-CN.md)

一键识别并无损裁掉带鱼屏与超宽屏影片自带的黑边，再按一次即可无损还原原始画面。

## 核心特性

- **一键扫描、裁切与无损还原**：自动识别宽屏及 21:9 电影画面中压制的上下或左右黑边，应用无损 VO 级 `video-crop` 裁切；同时记住之前的裁切状态，再按一次即可干净还原原始画面构图。
- **硬件解码兼容（临时切换 `auto-copy`）**：由于 FFmpeg 的 `cropdetect` 滤镜运行在 CPU 上，在零拷贝硬解（如 `hwdec=auto-safe` 或 `d3d11va`）下无法收到视频帧，本插件会在短暂扫描窗口内自动将 `hwdec` 临时切换为 `auto-copy`，扫描结束或取消后立即恢复原有 `hwdec` 设置。
- **暂停状态安全保护**：在画面处于暂停状态时安全拒绝盲扫，并提示先恢复播放，避免卡住或误裁。
- **非破坏性临时滤镜**：使用独立的命名滤镜（`@mpvhub_auto_crop_detect`），在扫描完成、取消、切换片源或播放器退出时立即移除，不残留任何 CPU 性能开销，也绝不干扰你原有的 `vf` 滤镜链。
- **暗场与媒体安全边界**：跨采样帧计算向外取整的并集包围盒，自动忽略小于 `min_crop_percent` 的微弱噪边，拒绝超过 `max_crop_percent` 的激进暗场裁切，并自动跳过纯音频文件及内嵌封面图（`albumart`）。
- **可选开播自动检测与实时热更新**：默认采用手动一键扫描，也可开启开播延迟自动扫描；所有参数在 **`mpvhub` 控制中心**修改后均实时热生效，无需重启 `mpv`。

## 环境要求

- 原版 **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`**（推荐，用于一键安装、控制中心可视化调参、托管快捷键以及屏幕提示语言实时同步；也可脱离 `mpvhub` 单独用于原版 `mpv`）

## 安装方式

- **插件商店（推荐）**：打开 **`mpvhub` 控制中心**，搜索 **超宽屏自动去黑边** 并点击 **安装**。该插件也已内置在 **电影原盘 HDR 影院** 精选套装中。
- **命令行（CLI）**：
  ```bash
  mpvhub install mpvhub/auto-crop
  ```

如需在未安装 `mpvhub` 的独立原版 `mpv` 中手动部署，请展开下方 **技术细节与手动安装**。

## 快捷键与使用方式

| 默认快捷键 | 功能说明 |
| --- | --- |
| `Alt+c` | 扫描并裁切画面黑边；再次按下可无损还原原始画面（若正在扫描则取消扫描） |
| `Alt+Shift+c` | 立即还原原始未裁切画面 |

> 所有快捷键均可在 **`mpvhub` 控制中心**内可视化自定义，无需手动编辑 `input.conf`。

## 配置选项

所有配置项均可在 **`mpvhub` 控制中心**中可视化调整（观影过程中即时生效），也可直接编辑 `~~/script-opts/auto_crop.conf`：

| 选项键名 | 类型 / 范围 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `auto_detect` | `yes` \| `no` | `no` | 打开新影片（`file-loaded`）后自动短时扫描并去除黑边。 |
| `detect_seconds` | `0.5`–`5` 秒（步进 `0.5`；运行时允许 `0.3`–`10.0` 秒） | `1.5` | 锁定裁切区域前的画面采样时长，扫描结束后立即移除检测滤镜。 |
| `detect_delay_sec` | `0`–`10` 秒（步进 `0.5`；运行时允许 `0`–`15.0` 秒） | `1.0` | 开播自动检测前的延迟等待时间，有助于避开片头黑屏或片名卡。 |
| `black_limit` | `8`–`48`（步进 `2`；运行时允许 `1`–`128`） | `24` | 传给 `cropdetect` 的亮度上限阈值。调高可识别偏灰黑边，调低可防止误裁暗场画面。 |
| `round_pixels` | `2` \| `4` \| `8` \| `16` | `2` | 将裁切后的宽高按所选像素步长取整对齐（从 `2 px` 标准对齐到 `16 px` 宏块对齐）。 |
| `min_crop_percent` | `1`–`15`%（步进 `1`；运行时允许 `0.5`–`30`%） | `2` | 忽略宽度或高度占比小于该百分比的微弱黑边。 |
| `max_crop_percent` | `15`–`55`%（步进 `5`；运行时允许 `10`–`75`%） | `40` | 拒绝裁掉超过该百分比宽或高的画面，防止极暗或全黑镜头被误裁。 |
| `reset_on_file_change` | `yes` \| `no` | `yes` | 加载下一部影片时自动清除裁切设置并还原原始画面。 |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | 屏幕提示（OSD）语言（`auto` 通过 `user-data/mpvhub-locale` 实时跟随 `mpvhub` 界面语言，或固定为简体中文 `zh-CN` / 英文 `en`）。 |
| `osd_color` | 十六进制颜色值 | `#64B5F6` | 屏幕状态提示文字的高亮色。 |

<details>
<summary><strong>技术细节与手动安装</strong></summary>

### 托管快捷键与脚本消息

在 `mpvhub` 中，默认键位以非破坏性方式托管（单插件自定义覆盖保存在 `~~/.mpvhub/keybindings.json`）。

| 默认快捷键 | 命令 | 备注 |
| --- | --- | --- |
| `Alt+c` | `script-message mpvhub-auto-crop-toggle` | 在扫描、裁切与还原之间切换；扫描进行中再次按下则取消扫描 |
| `Alt+Shift+c` | `script-message mpvhub-auto-crop-reset` | 还原到之前或未裁切的 `video-crop` 状态 |
| *（默认未绑定）* | `script-message mpvhub-auto-crop-scan` | 即使当前已处于裁切状态，也强制重新扫描黑边 |

### 架构与滤镜实现说明

- 纯 Lua L2 脚本（`scripts/auto_crop.lua`），零外部子进程、零网络访问；声明虚拟槽位 `slot:mpvhub.auto-crop`。
- 通过 `vf add` 挂载 `@mpvhub_auto_crop_detect:lavfi=[cropdetect=limit=<black_limit>:round=<round_pixels>:reset=0]`，每隔 `0.15s` 轮询 `vf-metadata/mpvhub_auto_crop_detect` 计算跨帧并集包围盒，并在扫描完成、取消、`start-file`、`end-file` 或 `shutdown` 时立即通过 `vf remove` 移除 `@mpvhub_auto_crop_detect`。
- 当检测到零拷贝硬件解码处于激活状态（`hwdec-current` 已启用且不以 `-copy` 结尾）时，自动将 `hwdec` 临时切换为 `auto-copy`（同时将扫描窗口延长 `0.45s`），并在采样完成或中止后立即恢复原始 `hwdec` 配置。
- 所有配置项均通过 `mp.options.read_options` 支持实时热重载（在扫描过程中修改 `black_limit`、`round_pixels` 或 `detect_seconds` 会自动重启当前扫描）。
- 对外发布运行时状态属性：`user-data/mpvhub-auto-crop-state`（`idle` \| `scanning` \| `cropped`）与 `user-data/mpvhub-auto-crop-geometry`。

### 手动安装（独立原版 `mpv >= 0.37`）

1. 将 [`scripts/auto_crop.lua`](scripts/auto_crop.lua) 复制到 `~~/scripts/auto_crop.lua`。
2. 将 [`script-opts/auto_crop.conf`](script-opts/auto_crop.conf) 复制到 `~~/script-opts/auto_crop.conf`。
3. 在 `~~/input.conf` 中添加以下键位绑定：

```ini
Alt+c script-message mpvhub-auto-crop-toggle
Alt+Shift+c script-message mpvhub-auto-crop-reset
# 可选的强制重扫快捷键：
# Ctrl+Alt+c script-message mpvhub-auto-crop-scan
```

</details>

## 开源许可

MIT 许可证 — 详见 [LICENSE](LICENSE)。
