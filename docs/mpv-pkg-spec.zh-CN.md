[English](mpv-pkg-spec.md) | 简体中文

# `mpvhub` `mpv-pkg` 插件打包、清单与生态治理规范

> **清单版本**：`schemaVersion: 1` | **权威 JSON Schema**：[`registry/schema/mpv-pkg.schema.json`](../registry/schema/mpv-pkg.schema.json) 与 [`registry/schema/recipe.schema.json`](../registry/schema/recipe.schema.json)
>
> 本规范同时适用于官方 `mpvhub-registry`、第三方 Tap 源以及本地开发包（`mpvhub install --local`）。零依赖 Go 校验器（`pkg/registry/validate.go` 与 `mpvhub-regtool lint`）与 JSON Schema 通过自动化契约测试保持 100% 同步。

---

## 1. 分片注册表布局、包标识符与 Namespace 归属政策

### 1.1 分片目录结构

注册表仓库采用扁平分片布局存放包清单与开箱配方（严禁在版本号子目录下嵌套清单）：

```text
packages/<namespace>/<slug>/manifest.yaml
recipes/<recipe-id>.yaml
```

目录路径 `<namespace>/<slug>` **必须**与清单中的 `id` 字段逐字符一致（`registry/scripts/build-index.py` 遇到不匹配或重复 ID 即快速失败）。

### 1.2 唯一标识符（`id`）

全系统（包清单、`lockfile.json`、`runtimehub`、`ext-v1`）共享唯一标识符 **`id`**（`<namespace>/<slug>`）。源清单**严禁**重复声明 `namespace` 或 `slug` 字段，由宿主与工具链统一从 `id` 推导：

| 组成部分 | 正则约束 | 说明 |
| :--- | :--- | :--- |
| `<namespace>` | `^[a-z0-9][a-z0-9-]{0,31}$` | 仅限小写 ASCII 字母、数字与连字符 `-` |
| `<slug>` | `^[a-z0-9][a-z0-9_-]{0,63}$` | 允许 `_` 贴合上游脚本名；**严禁 `.`** 以消除路径歧义 |
| `id` | `^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$` | L3 扩展的 `ext-v1` `pluginId` 必须与 `id` 完全一致 |

### 1.3 Namespace 归属政策

- **直连上游作者/组织**：`<namespace>` 必须取自上游仓库所有者或组织（如 `tomasklaen/uosc`、`observeroftime/clipshot`、`bloc97/anime4k`、`igv/fsrcnnx`），禁止使用搬运者个人代号。
- **官方保留命名空间**：`mpv-org/*` 仅用于 `mpv-player/mpv` 官方仓库脚本；`mpvhub/*` 保留给 `mpvhub` 核心组件与官方第一方插件。

---

## 2. 包清单（`manifest.yaml`）与开箱配方（`recipes/*.yaml`）

所有 Schema 对象均执行 `additionalProperties: false`（`mpvhub-regtool lint` 开启 `DisallowUnknownFields()` 严禁拼写错误与未定义字段）。**作者源 `manifest.yaml` 严禁填写 `namespace`、`slug`、`riskBadges`、`capabilities` 或 `scanFindings`**——能力集合完全由构建期 `mpvhub-regtool scan` 静态审计自动生成，并在安装期复扫核验。

```yaml
schemaVersion: 1
id: acme/smart-subs
name: Smart Subtitles
summary: Automatic subtitle search and dual-language sync for mpv
l10n:
  zh-CN:
    name: 智能字幕检索
    summary: 自动匹配并同步双语外挂字幕
category: script          # ui | script | shader | font | extension
version: 1.2.0            # 严格 SemVer 2.0.0；无 Tag 快照统一采用 0.0.YYYYMMDD[+<shortsha>]
minMpvVersion: 0.37.0     # 可选：最低 mpv 版本要求
minMpvhubVersion: 1.0.0   # 可选：最低 mpvhub 版本要求
homepage: https://github.com/acme/smart-subs
license: MIT
provides:
  - slot:subtitle-search
requires:
  - po5/thumbfast >=1.0.0 <2.0.0   # 完整 SemVer 范围（^ ~ >= <= > < =）或虚拟槽 slot:<name>（槽位禁附版本）
conflicts:
  - legacy/old-subs <2.0.0         # 可选：不共用 slot:* 时的点对点互斥约束
recommends:
  - tomasklaen/uosc                # 软推荐：仅在安装计划中提示，绝不强制安装
systemDeps:                        # 可选：外部系统 CLI 依赖（只读 PATH 探测，不自动安装）
  - python3
scriptOptsName: smart_subs         # 对应 script-opts/smart_subs.conf
extension:                         # 可选：仅 L3 ext-v1 扩展包填写
  protocol: ext-v1
  configFile: script-opts/smart_subs.json
  configMode: "0600"
  adminEntry:                      # 可选：离线 --admin-only 设置助手（严禁声明 args）
    kind: binary                   # binary（无后缀跨平台路径，Windows 自动匹配 .exe）| python（.py 后缀）
    path: scripts/smart_subs/smart-subs
mpvConfPatches:
  sub-auto: fuzzy
# 着色器包二选一：单链写 shaders[]，多档写 shaderPresets[]（严格互斥）
shaders:
  - path: ~~/shaders/example.glsl
    stage: luma-upscale            # pre-scale | chroma-upscale | luma-upscale | post-scale | sharpen
    order: 10
    when:                          # 可选：声明式 1D 高度闭区间（禁止任意 profile-cond）
      maxHeight: 1080
inputBindings:
  - key: Alt+s
    command: script-message smart-subs-search
    mode: press                    # 可选：press（默认）| hold（必须使用 script-binding <script>/<name>）
    comment: '! Subtitles > Smart Search'
    l10n:
      zh-CN:
        comment: 智能检索并同步字幕
osOverrides:                       # 可选：仅允许 linux | darwin | windows 覆盖以下 3 项
  windows:
    systemDeps: ["python"]         # 整表替换（[] 表示清空依赖）
  darwin:
    inputBindings:                 # 按 normalizedCommand 精确合并（继承 comment/mode/l10n，支持 disabled: true）
      - key: Meta+s
        command: script-message smart-subs-search
optionGroups:                      # 可选：L2 表单分组元数据（与 L3 Admin Schema groups[] 同构）
  - id: auth
    label: Provider & Credentials
    collapsible: true
    l10n:
      zh-CN:
        label: 服务与凭证
optionsSchema:                     # L2 扁平 FieldSpec 列表（严格保序渲染，拒绝悬空 group）
  - key: api_key
    group: auth
    label: Provider API Key
    description: Saved with 0600 permissions; write-only protected
    placeholder: Paste API token
    type: secret                   # bool | number | range | string | secret | color | select | tags | keybinding
    l10n:
      zh-CN:
        label: 接口密钥
        description: 以 0600 权限落盘，只写保护不回显明文
        placeholder: 粘贴接口令牌
  - key: lang
    label: Preferred Language
    type: select
    default: zh
    options:
      - value: zh
        label: Simplified Chinese (zh)
        l10n:
          zh-CN:
            label: 简体中文 (zh)
      - value: en
        label: English (en)
artifacts:
  - os: any                        # any | linux | darwin | windows
    arch: any                      # any | amd64 | arm64
    url: https://example.com/releases/smart-subs-1.2.0.tar.gz
    mirrorPath: blobs/smart-subs-1.2.0.tar.gz
    sha256: "<64 lowercase hex chars>"
    size: 12345
    format: tar.gz                 # 必填：tar.gz | tgz | zip
    executables: []                # 需要 +x 权限的相对路径列表
    nativeLibs: []                 # 原生动态库（.so/.dylib/.dll）；纳入审计但不赋予 +x
```

### 2.1 版本、依赖、`osOverrides` 与统一表单规则

- **严格 SemVer 2.0.0 与快照规则**：支持 `X.Y.Z`、预发布标识 `-alpha.1` 与展示元数据 `+build`。上游无 Git Tag 的脚本仓库**强制采用可比较的单调日期版号 `0.0.YYYYMMDD`**（可选附加 `+<shortsha>` 展示后缀，如 `0.0.20261223+a1b2c3d`）。Schema 与 `validate.go` **硬拒绝 `0.0.0+...`**（因 SemVer 排序忽略 `+build`）。
- **禁止隐式降级与跨 Tap 隔离**：升级要求新版本 SemVer `>=` 已装版本；已在 `lockfile.json` 绑定 `sourceId` 的包禁止被其他 Tap 静默接管升级。
- **`requires` 与 `conflicts`**：
  - `requires` 支持 `<ns>/<slug>`、复合 SemVer 范围（`>=`、`<=`、`>`、`<`、`=`、`^`、`~`，空格或逗号分隔，如 `>=1.0.0 <2.0.0`）或虚拟槽 `slot:<name>`（禁止对 `slot:*` 附加版本约束）。
  - `conflicts` 支持 `<ns>/<slug>` 或 `<ns>/<slug> <semver-range>`。
- **`systemDeps`**：声明外部 CLI 工具依赖，由配置体检（规则 11）与商店界面只读检查 `PATH`，`mpvhub` 绝不替用户自动安装系统软件。
- **`osOverrides.<linux|darwin|windows>`**：仅允许覆盖三项：
  1. `systemDeps`：整表替换（显式 `[]` 清空继承依赖）。
  2. `mpvConfPatches`：浅合并，走同一套指令与滤镜安全防线。
  3. `inputBindings`：按 `normalizedCommand`（归一化空白后的命令）精确合并，自动继承顶层 `comment`/`mode`/`l10n`，新命令追加，且支持 `disabled: true` 在指定平台关闭该绑定（顶层绑定禁止设置 `disabled: true`）。
- **L2/L3 统一 `FieldSpec` 与保序渲染**：
  - `optionsSchema` 与 `ext-v1` `/ext/v1/admin/schema` 共享 9 种字段类型：`bool`、`number`、`range`、`string`、`secret`、`color`、`select`、`tags`、`keybinding`。
  - 严格按 `optionsSchema` 数组顺序渲染并按 `optionGroups` 分组（校验器拒绝悬空 `group` ID；未分组字段置于顶部）；额外 L1 静态发现键附后按字母序置于次级区。
  - 遵循 YAML 1.1 引号规则：涉及 `yes`/`no`/`on`/`off` 的默认值与选项值须加引号（如 `'off'`、`'yes'`）。

### 2.2 开箱配方清单（`recipes/*.yaml`）

开箱配方遵循 [`recipe.schema.json`](../registry/schema/recipe.schema.json)（`schemaVersion: 1`，`additionalProperties: false`）：

- **核心字段**：`id`、`name`、`description`、可选 `l10n`、`packages`（至少 1 个包 ID）、`options`（全局托管 `mpv.conf` 选项）与 `osOptions.<linux|darwin|windows>`（均受同一 `mpv.conf` 安全防线约束）。
- **`shaderPresets?: Record<pkgId, presetId | "off">`**（可选）：为 `recipe.packages` 中的着色器包预选初始档位。多档 `shaderPresets[]` 包支持合法预设 ID 或 `"off"`；单链 `shaders[]` 包支持 `"default"` 或 `"off"`。
- **`scriptOptsDefaults?: Record<pkgId, Record<optKey, string>>`**（可选）：为插件预填 `script-opts` 默认值，受三道硬门禁约束：
  1. 目标 `pkgId` 必须在 `recipe.packages` 中且声明了 `scriptOptsName`。
  2. 严禁任何 `type: "secret"` 字段或敏感键名（`secret`、`token`、`password`、`passwd`、`apikey`、`api_key`、`cookie`、`auth_key`、`private_key`）。
  3. 若目标包声明了 `optionsSchema`，`optKey` 必须存在其中。
  应用配方时仅填充缺失或仍等于模板默认值的键，绝不覆盖用户手动修改。

---

## 3. 虚拟槽位词表（`provides` 互斥与抽象依赖）

声明同一虚拟槽位的包同一时间仅允许 1 个处于 `enabled` 状态；安装或启用竞争包时原子停用旧包，同时严格校验 `RequiredBy` 与 `slot:*` 依赖守卫。

### 3.1 官方保留槽位（8 个）

| 虚拟槽位 | 职责范围 |
| :--- | :--- |
| `slot:osc` | 播放器主控制栏 / 界面（如 `uosc`、`ModernZ`） |
| `slot:thumbnailer` | 进度条预览缩略图引擎（如 `thumbfast`） |
| `slot:subtitle-search` | 在线字幕搜索与下载 |
| `slot:danmaku` | 实时弹幕渲染引擎 |
| `slot:playlist` | 播放列表管理界面 |
| `slot:media-browser` | 本地或网络媒体浏览器 |
| `slot:sponsor-skip` | 片头 / 广告片段自动跳过 |
| `slot:lyrics` | 同步歌词显示 |

### 3.2 第三方自定义槽位

必须使用命名空间格式 **`slot:<namespace>.<name>`**（正则 `^slot:[a-z0-9][a-z0-9-]{0,31}\.[a-z0-9][a-z0-9-]{0,31}$`）。

---

## 4. 配置优先级、5 阶段着色器管线、三平台热键门禁与安全防线

### 4.1 `managed.mpv.conf` 确定性优先级与独立状态文件

`RenderManagedMpvConf`（`pkg/mpvconf/mpvconf.go`）每次从头确定性生成 `~~/.mpvhub/managed.mpv.conf`，严格遵循不可颠倒的 4 段顺序：

1. `# --- Plugin: <id> ---`：按当前 OS 合并后的已启用插件 `mpvConfPatches`（按 `pluginId` 排序）。
2. `# --- Shader Pipeline ---`：跨插件 5 阶段排序后的无条件基线着色器，随后输出互不重叠的条件高度区间 Profile（`[mpvhub-shaders-tier-N]`）；只要输出过条件区间，紧随其后强制补 `[default]` 重置作用域。
3. `# --- Global Managed Options ---`：用户在 Studio 设置的全局托管项（永远位于 `[default]` 作用域，永远优先于插件基线）。
4. `[profile]` 块：仅限用户级条件 Profile（插件严禁注入任意 `[profile]` 或 `profile-cond`）；只要出现过用户 Profile，文件末尾强制补 `[default]`，避免吞噬 `mpv.conf` 锚点之后的用户行。

用户偏好独立于 `lockfile.json` 持久化，升级/停启用保留、卸载清理、并自动纳入快照：
- `~~/.mpvhub/keybindings.json`：按 `(pkgId, normalizedCommand)` 锚定的用户热键覆盖。
- `~~/.mpvhub/shader-presets.json`：按 `pkgId -> presetId | "off"` 记录的当前着色器档位，支持经 `mpv` IPC 实时热切换 `glsl-shaders`。

### 4.2 5 阶段确定性着色器管线与条件高度区间（保护用户自定义着色器）

- **`shaders` 与 `shaderPresets` 严格互斥**：单链包声明 `shaders[]`；多档包（如 `bloc97/anime4k`）声明 `shaderPresets[]`，要求**有且仅有 1 个** `default: true`，且禁止使用保留 ID `"off"`。宿主自动为全部着色器包提供内置 `"off"` 旁路态。
- **声明式 1D 高度区间 `when: { minHeight?, maxHeight? }`**（正整数闭区间 `minHeight <= maxHeight`）：可同时声明在 `ShaderPreset` 与单个 `ShaderEntry` 上，二者取交集，空交集在 `validate.go` 与 `build-index.py` 阶段硬拒绝。
- **5 阶段规范排序键**（`stage rank -> order -> pluginId -> path`）：

| 阶段 (`stage`) | 顺序权重 | 典型用途 |
| :--- | :--- | :--- |
| `pre-scale` | `10` | 降噪、去色带、去模糊、预处理 |
| `chroma-upscale` | `20` | 色度升采样（如 `KrigBilateral`） |
| `luma-upscale` | `30` | 亮度超分 / 神经网络放大（如 `FSRCNNX`、`RAVU`、`Anime4K`） |
| `post-scale` | `40` | 超分后重建 / 降采样修复（如 `SSimSuperRes`） |
| `sharpen` | `50` | 末端锐化（如 `adaptive-sharpen`） |

- **条件高度区间通过 `glsl-shaders-remove` 保护用户自定义着色器**：
  当任一启用着色器带有 `when` 条件时，`RenderManagedMpvConf` 将正整数高度轴切分为严格互不重叠的离散区间，并为与无条件基线不同的区间生成 `[mpvhub-shaders-tier-N]`（配 `profile-cond=...` 与 `profile-restore=copy`）。
  **关键保证：生成的条件 Profile 绝不输出裸 `glsl-shaders=""` 或 `glsl-shaders=...`**，否则会清空用户在 `mpv.conf` 中手写的 `glsl-shaders-append` 自定义着色器。相反，每个区间先对受影响的无条件托管着色器输出精确的 `glsl-shaders-remove`，再按完整 5 阶段顺序输出 `glsl-shaders-append`：
  ```ini
  [mpvhub-shaders-tier-1]
  profile-cond=height > 0 and height <= 1080
  profile-restore=copy
  # shader: igv/fsrcnnx [luma-upscale:10]
  glsl-shaders-append=~~/shaders/FSRCNNX_x2_8-0-4-1.glsl
  # shader: mpvhub/sharpen-lite [sharpen:10]
  glsl-shaders-remove=~~/shaders/mpvhub_sharpen_lite.glsl
  glsl-shaders-append=~~/shaders/mpvhub_sharpen_lite.glsl

  [default]
  ```
  借此在进出高度区间（`profile-restore=copy`）时，用户自定义着色器完整保留，无条件托管着色器绝不重复叠加，且 5 阶段执行序丝毫不乱。

### 4.3 三平台双轨零热键冲突门禁

`registry/scripts/build-index.py` 在 `linux`、`darwin`、`windows` 三个平台分别独立执行零热键冲突 CI 门禁，同时覆盖**双轨热键来源**：

- **轨道 A（`inputBindings`）**：顶层 `inputBindings` 与 `osOverrides[os].inputBindings` 按 `normalizedCommand` 合并后的生效绑定（尊重 `disabled: true`）。
- **轨道 B（`optionsSchema`）**：任意 `type: "keybinding"` 且 `default` 非空的选项字段（覆盖按键位于 `script-opts` 的上游脚本）。

按键归一化规则在 Go（`NormalizeKeyToken`）与 Python（`norm_key`）中完全一致：修饰键小写并排序，单个大写 ASCII 字母 `A-Z` 等价于 `shift+<小写>`。每个平台上均强制满足三项不变量：
1. **单包内零冲突**：单个包在轨道 A 与轨道 B 中不得存在两个冲突的默认热键。
2. **全部第一方插件零冲突**：所有 `mpvhub/*` 插件与 **`uvu/uvu-anime`** 之间在任意平台均零默认热键冲突。
3. **每个开箱配方零冲突**：同一 Starter Recipe 内的全部包在任意平台均零默认热键冲突。

此外，`mode: "hold"` 绑定必须为单条 `script-binding <script>/<name>` 命令（允许 `no-osd` 等 `mpv` 命令前缀，禁止 `;` 串接多命令）。

### 4.4 `mpvConfPatches` 与 `inputBindings` 安全防线

在包清单、`osOverrides` 与开箱配方中统一强制执行（`pkg/registry/validate.go`）：

- **`mpvConfPatches` / `options` / `osOptions` 约束**：
  - 键名匹配 `^[a-z0-9][a-z0-9-]*$`；键值严禁含 ASCII 控制字符（`< 0x20` 或 `0x7f`）。
  - 严禁写入执行、路径/配置重定向、着色器旁路、网络 TLS 与写盘录制类选项（自动剥离 `--`、`no-`、下划线归一化及 `-set`/`-append`/`-add`/`-pre`/`-clr`/`-del`/`-remove`/`-toggle` 列表后缀后统一拦截）：
    - 脚本与配置加载：`script`、`scripts*`、`script-*`、`load-scripts`、`include`、`config`、`config-dir`、`profile-cond`
    - 输入 / IPC / 着色器 / TLS：`input-conf`、`input-commands`、`input-file`、`input-ipc-*`、`glsl-shader*`、`tls-*`
    - yt-dlp 与网络：`ytdl-raw-options*`、`ytdl-path`、`http-proxy`、`http-header-fields`、`cookies-file`、`load-unsafe-playlists`
    - 输出 / 状态 / 外挂媒体注入：`log-file`、`watch-later-dir*`、`dump-stats`、`stream-dump`、`stream-record`、`record-file`、`ao-pcm-file`、`vo-image-outdir`、`demuxer-cache-dir`、`cache-dir`、`gpu-shader-cache-dir`、`icc-cache-dir`、`screenshot-dir*`、`demuxer-lavf-o*`、`stream-lavf-o*`、`o`、`of`、`ovc`、`oac`、`ofopts*`、`ovcopts*`、`oacopts*`、`external-file*`、`audio-file*`（`audio-file-auto` 除外）、`sub-file*`
  - 明确拒绝在 `vf*` 选项值中加载 `vapoursynth` 滤镜。
- **`inputBindings` 约束**：
  - 按键令牌须合法（1-48 字符，禁止控制字符、空白、`#` 与 `;`）。
  - 严禁高危命令（含前缀及 `;` 分隔子命令）：`run`、`subprocess`、`load-script`、`load-config-file`、`load-input-conf`、`keybind`、`define-section`、`dump-cache`、`ab-loop-dump-cache`、`screenshot-to-file`。
  - 禁止通过 `vf` / `vf-*` 命令或 `vf` 属性修改注入 `vapoursynth` 滤镜。
  - 禁止通过 `set`、`change-list`、`cycle`、`cycle-values`、`add`、`multiply`（剥离 `options/` 与 `file-local-options/` 前缀后）修改任何禁用选项。

---

## 5. 归档白名单、所有权、`LockedPackage` 与 L1/L2 表单

### 5.1 允许的归档路径白名单（`IsAllowedPackageInstallPath`）

归档内每个相对路径必须落在以下白名单内（禁止隐藏点路径段、符号链接、硬链接、`..`、Windows 保留设备名及大小写折叠冲突）：

| 归档内路径 | 安装落点 | 停用（`disable`）行为 |
| :--- | :--- | :--- |
| `scripts/**` | `~~/scripts/**` | 移入 `~~/.mpvhub/disabled/<ns>__<slug>/` |
| `script-modules/**` | `~~/script-modules/**` | 移入 `disabled/` |
| `fonts/**` | `~~/fonts/**` | 移入 `disabled/` |
| `shaders/**` | `~~/shaders/**` | 保留文件，仅从 `managed.mpv.conf` 移出 |
| `script-opts/**` | `~~/script-opts/**` + 模板存档至 `~~/.mpvhub/templates/<ns>__<slug>/` | 永久保留用户配置 |
| 顶层 `LICENSE*`、`THIRD-PARTY-LICENSES*`、`README*` | 归档至 `~~/.mpvhub/docs/<ns>__<slug>/` | 保留直至卸载 |

- **已有用户 `script-opts` 保护（`Preexisting`）**：首次安装若磁盘已存在同名 `.conf`，不报错不覆盖，保留原文件并标记 `preexisting: true`，同时将默认模板归档至 `.mpvhub/templates/`。
- **`script-modules/` 单所有权规则**：严禁两个包写入同一 `script-modules/<lib>.lua`，公共模块须拆分为独立库包经 `requires` 引用或放进 `scripts/<pkg>/`。

### 5.2 `LockedPackage` 锁文件治理状态（`~~/.mpvhub/lockfile.json`）

每个已安装包记录（`pkg/registry/types.go` 中的 `LockedPackage`）持久化完整的离线治理元数据：

- **身份与多语言显示**：`id`、`name`、`l10n`（确保离线状态或 Companion 副屏无需在线索引即可正确展示本地化名称）、`version`、`sourceId`、`status`（`enabled` | `disabled`）、`installReason`（`explicit` | `dependency` | `recipe`）、`installedAt`。
- **依赖与平台状态**：`provides`、`requires`（持久化以保障离线环境下的依赖图、停用/卸载守卫与 `requiredBy` 维护准确无误）、`requiredBy`、`conflicts`、`systemDeps`（按当前 OS 解析的结果，供配置体检规则 11 使用）、`capabilities`。
- **文件与目录所有权**：`files[]`（含 `path`、`sha256`、`kind`、`executable`、`preexisting`）、`disabledDir`、`templateDir`、`docsDir`。
- **托管配置与表单元数据**：按当前 OS 合并后的 `mpvConfPatches` 与 `inputBindings`、`shaders`、`shaderPresets`、`scriptOptsName`、`optionGroups`、`optionsSchema`（确保离线或 `--local` 安装包永不丢失 `0600` 只写密钥保护）以及 `extension`。

### 5.3 L1 + L2 四层配置表单合并优先级

在 Studio 中打开脚本配置表单时，按以下从高到低的优先级合并元数据，并严格保持 `optionsSchema` 声明顺序（额外 L1 键按字母序附后）：

1. **L2 `optionsSchema` / `optionGroups`**（权威标签、分组、`l10n`、字段类型、上下限、`placeholder`、`secret` 保护）。
2. **包默认模板**（`~~/.mpvhub/templates/<ns>__<slug>/script-opts/*.conf`）。
3. **非执行静态扫描** `.lua` / `.js` / `.mjs` 中的 `read_options` 默认表。
4. **磁盘现值**（`~~/script-opts/<name>.conf`），完整保留用户修改。

---

## 6. 机器自动能力扫描（`capabilities`）、`provenance` 与 `mpvhub-regtool`

### 6.1 五项客观能力枚举与 `CapabilitiesSubset` 门禁

`mpvhub-regtool scan` 与客户端 `installer.go` 共用同一份 `pkg/registry/scanner.go`（支持 ELF/Mach-O/PE 魔数头、原生动态库扩展名、shell/shebang 脚本以及词法去注释的 `.lua`/`.js`/`.mjs`/`.py`/shell 扫描）：

| 能力枚举 | 客观判定依据 |
| :--- | :--- |
| `native-binary` | ELF / Mach-O / 真 PE（`e_lfanew` -> `PE\0\0`）可执行文件、`.so`/`.dylib`/`.dll` 动态库，或 FFI/动态库加载调用（`ffi.load`、`ffi.cdef`、`package.loadlib`、`ctypes.CDLL`/`WinDLL`/`OleDLL`） |
| `subprocess` | 启动外部进程（`os.execute`、`io.popen`、`mp` `subprocess`/`run`、Python `subprocess`/`os.system`/`os.popen`、JS `child_process`），或包含 `.sh`/`.ps1`/`.bat`/`.cmd`/`#!` 脚本 |
| `network` | 仅按**真实出网**特征判定（`curl`、`wget`、`Invoke-WebRequest`、Lua `socket`/`ssl.https`、JS `fetch`/`XMLHttpRequest`、Python `urllib.request`/`http.client`/`requests`/`httpx`/`aiohttp`/`socket.create_connection`）。**本地回环 `ext-v1` HTTP 服务本身不计入 `network`。** |
| `fs-write` | 磁盘文件写删改名（`io.open` 写/追加/读写模式、`os.remove`/`rename`、`mp.utils.write_file`、Python 写模式 `open`/`.write_text`/`.write_bytes`/`os.remove`/`os.replace`/`os.makedirs`/`shutil`） |
| `dynamic-code` | 运行期动态求值或加载代码（`load`、`loadstring`、`dofile`、`loadfile`、`eval`、`new Function`、`exec`、`__import__`、`importlib`） |

- `scanner.go` 还会输出非致命 `warnings`（例如脚本调用 `mp.set_property("vf"/"af", ...)` 而非命名 `@<ns>_<slug>` 滤镜时的 `direct-vf-af-set` 提醒）。
- **安装期强制复扫**：`installer.go` 强制校验 `CapabilitiesSubset(scanned, index.capabilities)`，实扫超出索引声明即硬拒绝安装。
- **CI `provenance` 溯源**：构建流水线自动将 `{ sourceRepo, sourceCommit, sourceTag?, builtBy, attestationUrl? }` 写入 `index.v1.json`。客户端遇到 `formatVersion > 1` 直接硬拒并提示升级。

### 6.2 `mpvhub-regtool` 工具链命令参考

```bash
# 1. 生成 Ed25519 签名密钥对（私钥自动设为 0600 权限）
mpvhub-regtool keygen --key-id tap-2026 --out-dir ./keys

# 2. 严格校验单个清单或插件目录（白名单检查 + L1 预览 + 5 项能力扫描）
mpvhub-regtool lint --draft [--prefix=scripts] [--exclude="tests/*"] <manifest.yaml|manifest.json|pkg-dir>

# 3. 独立输出目录或压缩包（.tar.gz / .tgz / .zip）的机器可读能力扫描报告
mpvhub-regtool scan [--prefix=scripts] [--exclude="tests/*"] <pkg-dir|archive.tar.gz|archive.zip>

# 4. 构建字节级可复现 .tar.gz 归档并输出 artifact JSON 片段
#    （自动读取 .mpvhubignore 并默认排除 .git、manifest.*、__pycache__、*.pyc）
mpvhub-regtool pack --src <dir> --out <pkg.tar.gz> [--prefix=scripts] [--os=any] [--arch=any] [--exclude=...] > pack.json

# 5. 在真实 mpv 配置目录中进行本地联调安装（自动复扫 capabilities 并标注 local-dev）
mpvhub install --local [--artifact-meta pack.json] <manifest.yaml> <pkg.tar.gz>

# 6. 构建并签发 index.v1.json.gz + index.v1.sig.json（formatVersion: 1；支持多 --key 平滑轮换）
mpvhub-regtool build-index --input raw-index.json --out-dir ./dist/v1 --serial 1 --ttl-days 90 --key tap-2026:./keys/tap-2026.key.hex

# 7. 离线验证索引签名（含 --min-serial 单调防回滚校验）
mpvhub-regtool verify --dir ./dist/v1 --min-serial 1 --pubkey ./keys/tap-2026.pub.json
```
