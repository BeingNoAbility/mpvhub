# `mpvhub` `mpv-pkg` 插件打包、清单与生态治理规范

> **清单版本**：`schemaVersion: 1` · **权威 JSON Schema**：[`registry/schema/mpv-pkg.schema.json`](../registry/schema/mpv-pkg.schema.json) & [`registry/schema/recipe.schema.json`](../registry/schema/recipe.schema.json)
>
> 本规范同时适用于官方注册表（`registry/`）、第三方 Tap 源以及本地开发包（`mpvhub install --local`）。纯 Go 校验器（`pkg/registry/validate.go` 与 `mpvhub-regtool lint`）与 JSON Schema 保持 100% 同步。

---

## 1. 标识符与 Namespace 归属规范

全系统（包清单、`lockfile.json`、`runtimehub`、`ext-v1`）共享唯一标识符语法：

| 字段 | 正则约束 | 说明 |
| --- | --- | --- |
| `namespace` | `^[a-z0-9][a-z0-9-]{0,31}$` | 仅小写字母、数字与连字符 `-` |
| `slug` | `^[a-z0-9][a-z0-9_-]{0,63}$` | 允许 `_` 贴合上游脚本名，**严禁 `.`**（根除路径歧义） |
| `id` | `<namespace>/<slug>` | 必须严格等于 `namespace + "/" + slug`；L3 插件的 `ext-v1` `pluginId` 必须与 `id` 完全一致 |

### Namespace 归属政策
- **直连上游作者/组织**：`namespace` 必须取自上游仓库所有者（如 `tomasklaen/uosc`、`observeroftime/clipshot`、`eisa01/smart-copy-paste`、`igv/fsrcnnx`），禁止使用搬运者个人代号。
- **官方保留命名空间**：`mpv-org/*` 仅用于 `mpv-player/mpv` 官方仓库脚本；`mpvhub/*` 保留给 `mpvhub` 核心组件与官方第一方插件。

---

## 2. 包清单 `manifest.yaml` 与开箱配方 `recipe.yaml`（`schemaVersion: 1`）

所有对象均执行 `additionalProperties: false`（`mpvhub-regtool lint` 启用 `DisallowUnknownFields()` 严禁拼写错误与未定义字段）：

```yaml
schemaVersion: 1
id: acme/smart-subs
namespace: acme
slug: smart-subs
name: Smart Subtitles
summary: Automatic subtitle search and dual-language sync for mpv
l10n:
  zh-CN:
    name: 智能字幕检索
    summary: 自动匹配并同步双语外挂字幕
category: script          # ui | script | shader | font | extension
version: 1.2.0            # 严格 SemVer 2.0.0
minMpvVersion: 0.37.0     # 可选：最低 mpv 版本要求
minMpvhubVersion: 0.2.0   # 可选：最低 mpvhub 版本要求
homepage: https://github.com/acme/smart-subs
license: MIT
provides:
  - slot:subtitle-search
requires:
  - po5/thumbfast>=1.0.0  # 支持 <ns>/<slug> 或 <ns>/<slug>>=X.Y.Z
recommends:
  - tomasklaen/uosc       # 软推荐：仅在变更计划提示，不强制安装
systemDeps:               # 可选：声明外部系统 CLI 依赖（安装计划与 mpvhub doctor 均做 PATH 只读探测提醒，绝不自动安装或阻断）
  - python3
scriptOptsName: smart_subs
extension:                # 仅 L3 ext-v1 插件填写（可选）
  protocol: ext-v1
  configFile: script-opts/smart_subs.json
  configMode: "0600"
mpvConfPatches:
  sub-auto: fuzzy
shaders:                  # 仅着色器包填写（可选）
  - path: ~~/shaders/example.glsl
    stage: luma-upscale   # pre-scale | chroma-upscale | luma-upscale | post-scale | sharpen
    order: 10
inputBindings:
  - key: Alt+s
    command: script-message smart-subs-search
    mode: press           # 可选：press（默认）| hold（长按/松手复合键）
    comment: '! Subtitles > Smart Search'   # 以 `!` 或 `menu:` 开头时原样输出 `#!` / `#menu:` 兼容 uosc 菜单协议
    l10n:
      zh-CN:
        comment: 智能检索并同步字幕          # 仅用于 Studio 快捷键面板展示；落盘 input.conf 仍保留原 comment
optionsSchema:            # L2 表单增强（与 L3 ExtPanel 同构）
  - key: api_key
    label: Provider API Key
    description: Saved with 0600 permissions; write-only protected
    placeholder: Paste API token
    type: secret          # bool | number | range | string | secret | color | select
    l10n:
      zh-CN:
        label: 接口密钥
        description: 以 0600 权限落盘，写只保护不回显明文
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
        l10n:
          zh-CN:
            label: English (en)
artifacts:
  - os: any               # any | linux | darwin | windows
    arch: any             # any | amd64 | arm64
    url: https://example.com/releases/smart-subs-1.2.0.tar.gz
    mirrorPath: blobs/smart-subs-1.2.0.tar.gz
    sha256: "<64 lowercase hex chars>"
    size: 12345
    format: tar.gz        # tar.gz | zip
    executables: []       # 需要 +x 权限的原生可执行文件相对路径
    nativeLibs: []        # 原生动态库 (.so/.dylib/.dll)，声明审核但不加 +x
riskBadges:
  - subprocess-network    # pure-script | subprocess-network | native-binary
```

### 2.1 清单字段、快捷键与本地化规则
- **严格 SemVer 2.0.0**：支持 `X.Y.Z`、预发布 `-alpha.1` 与构建元数据 `+build`；对上游无 Git Tag 的脚本仓库，采用标准约定 **`0.0.0+YYYYMMDD.<shortsha>`**（如 `0.0.0+20261222.a1b2c3d`）。
- **禁止隐式降级**：升级时必须满足新版本 SemVer `>=` 已安装版本，否则求解器硬拒绝。
- **跨 Tap 隔离**：已在 `lockfile.json` 记录 `sourceId` 的包，禁止被其他第三方 Tap 静默劫持升级。
- **`requires` 语法**：仅支持 `<ns>/<slug>` 与可选下界 `<ns>/<slug>>=X.Y.Z`（故意不做复杂版本区间求解与多版本并存）。
- **YAML 1.1 字符串引号**：`optionsSchema[].default` 与 `options[].value` 中涉及 `yes` / `no` / `on` / `off` 时必须使用引号（如 `'off'`），避免被 YAML 1.1 解析器误转为布尔值。
- **`inputBindings[]` 规范**：
  - **`mode?: "press" | "hold"`（默认 `"press"`）**：普通点按动作使用 `script-message <action>`；需要监听按下/松手事件的复合键须声明 `mode: "hold"`，剥离 `mpv` 命令前缀后动词必须为 `script-binding` 且参数为 `<script>/<name>`（禁止 `script-message` 与 `;` 串接命令），并在脚本内以 `mp.add_key_binding(nil, "<binding>", fn, {complex=true})` 注册。
  - **`l10n?: Record<bcp47, { comment: string }>`**：Studio 快捷键面板展示用的本地化说明；落盘 `input.conf` 仍原样输出 `comment` 以兼容 `uosc` `#!` / `#menu:` 语法。
- **`optionsSchema[]` 规范**：
  - 支持顶层及 `l10n.<bcp47>` 下的可选 **`placeholder?: string`**。
  - `options[]` 对象形态支持可选 **`l10n?: Record<bcp47, { label: string }>`**（Studio 与 `ExtPanel` 共享）。

### 2.2 开箱配方清单（`recipes/*.yaml`）
开箱配方遵循 [`recipe.schema.json`](../registry/schema/recipe.schema.json)（`schemaVersion: 1`）：
- **核心字段**：`id`、`name`、`description`、`l10n`、`packages`（至少 1 个包 ID）、`options`（全局 `mpv.conf` 托管选项）、`osOptions`（按 `linux` / `darwin` / `windows` 分发的平台选项）。
- **`scriptOptsDefaults?: Record<pkgId, Record<optKey, string>>`**：可选按包预设 `script-opts` 默认值，并受三道门禁严格约束：
  1. `pkgId` 必须存在于 `recipe.packages` 中且目标包声明了 `scriptOptsName`；
  2. 严禁包含任何 `type: "secret"` 字段或敏感词键名（如 `token` / `secret` / `password` / `api_key` 等）；
  3. 若目标包声明了 `optionsSchema`，则 `optKey` 必须存在于其中。应用配方时仅写入目标文件中缺失或仍等于包默认模板值的键，用户已手改项自动保留并在 `ChangePlan` Diff 中显式标注。

---

## 3. 虚拟槽位词表（`provides` 互斥机制）

声明相同槽位的包同一时间仅允许 1 个处于 `enabled` 状态；安装或启用竞争包时，`mpvhub` 会原子停用旧包（同时校验 `RequiredBy` 依赖守卫，若旧包正被其他已启用包依赖则拒绝静默停用）。

### 3.1 官方保留槽位（8 个）
| 槽位 | 职责 |
| --- | --- |
| `slot:osc` | 播放器主控制栏 / OSC 界面（如 `uosc`、`ModernZ`） |
| `slot:thumbnailer` | 进度条预览缩略图引擎（如 `thumbfast`） |
| `slot:subtitle-search` | 在线字幕搜索与下载插件 |
| `slot:danmaku` | 实时弹幕渲染引擎 |
| `slot:playlist` | 播放列表管理界面 |
| `slot:media-browser` | 本地/网络文件浏览器 |
| `slot:sponsor-skip` | 片头/广告自动跳过插件 |
| `slot:lyrics` | 同步歌词显示插件 |

### 3.2 第三方自定义槽位
第三方生态可自由声明带命名空间前缀的槽位，格式为 **`slot:<namespace>.<name>`**（正则 `^slot:[a-z0-9][a-z0-9-]{0,31}\.[a-z0-9][a-z0-9-]{0,31}$`），避免与官方词表冲突。

---

## 4. 配置优先级、着色器管线与安全红线

### 4.1 `managed.mpv.conf` 与托管快捷键渲染优先级
`mpvhub` 按以下**不可颠倒的顺序**生成 `~~/.mpvhub/managed.mpv.conf`：
1. `# --- Plugin: <id> ---`（插件提供的基线 `mpvConfPatches`）
2. `# --- Shader Pipeline ---`（跨包统一阶段排序后的 `glsl-shaders-append`）
3. `# --- Global Managed Options ---`（用户自己在 Studio 配置的全局托管项，**永远覆盖插件基线**）
4. `[profile]` 块（仅用户级条件 Profile，插件不可注入任意 `[profile]`）

- **用户热键覆盖（`~~/.mpvhub/keybindings.json`）**：用户在 Studio 针对单个插件进行的改键与禁用状态独立落盘于 `~~/.mpvhub/keybindings.json`，按 `(pkgId, normalizedCommand)` 锚定——插件升级或停用/启用均不丢失用户自定义热键，卸载时自动清理。
- **跨包冲突检测与零冲突门禁**：多插件存在相同 `mpvConfPatches` 键或与已有 `input.conf` / 其他插件 `inputBindings` 冲突时，`ChangePlan` 会显式生成 `Warnings` 并同步展示 **`managedDiff`** 与 **`inputConfDiff`**。此外，`build-index.py` 在编译官方索引时强制校验所有 `mpvhub/*` 官方包之间、以及同一 `recipe` 内所有包含包之间声明的默认 `inputBindings[].key`（大小写与修饰键顺序归一化后）不得冲突。

### 4.2 5 阶段着色器管线（`shaders[]`）
跨包着色器按 `stage rank -> order -> pluginId -> path` 确定性排序，彻底杜绝按字典序导致锐化排在超分之前毁画质的问题：

| 阶段 (`stage`) | 顺序权重 | 典型用途 |
| --- | --- | --- |
| `pre-scale` | `10` | 降噪、去色带、去模糊、预处理 |
| `chroma-upscale` | `20` | 色度升采样（如 `KrigBilateral`） |
| `luma-upscale` | `30` | 亮度超分 / 神经网络放大（如 `FSRCNNX`、`RAVU`、`Anime4K`） |
| `post-scale` | `40` | 超分后重建 / 降采样修复（如 `SSimSuperRes`） |
| `sharpen` | `50` | 末端锐化（如 `adaptive-sharpen`） |

### 4.3 禁止注入的高危指令（硬拒绝）
- `mpvConfPatches` 与配方 `options` / `osOptions` 严禁写入 `include`、`scripts*`、`load-scripts`、`input-conf`、`input-commands`、`ytdl-raw-options`、`log-file`、`watch-later-directory` 等执行/路径重定向类选项，且所有键值严禁含换行与控制字符。
- `inputBindings` 严禁包含 `run`、`subprocess` 或通过 `set`/`change-list` 修改上述禁用选项。

---

## 5. 归档目录白名单、所有权与 L1/L2 配置闭环

### 5.1 允许的归档文件路径白名单
压缩包内每个相对路径必须落在以下白名单内（禁止任何符号链接、硬链接、Zip-Slip `..` 与大小写冲突重复项）：

| 归档内路径 | 安装落点 | 停用 (`disable`) 行为 |
| --- | --- | --- |
| `scripts/**` | `~~/scripts/**` | 移入 `~~/.mpvhub/disabled/<ns>__<slug>/` |
| `script-modules/**` | `~~/script-modules/**` | 同步移入 `disabled/` 彻底隔离 |
| `fonts/**` | `~~/fonts/**` | 同步移入 `disabled/` 彻底隔离 |
| `shaders/**` | `~~/shaders/**` | 保留文件但从 `managed.mpv.conf` 移出 |
| `script-opts/**` | `~~/script-opts/**` + 模板持久化至 `~~/.mpvhub/templates/<ns>__<slug>/` | **永久保留用户配置** |
| 顶层 `LICENSE*` / `THIRD-PARTY-LICENSES*` / `README*` | 归档至 `~~/.mpvhub/docs/<ns>__<slug>/` | 保留直至卸载 |

- **已有用户 `script-opts` 保护（`Preexisting`）**：首次安装若磁盘已存在同名 `script-opts/*.conf`，不报错也不覆盖，保留用户文件并标记 `preexisting: true`（同时将包默认模板存档至 `.mpvhub/templates/`），后续升级与卸载均恒保护用户原文件不被覆写或误删。
- **`script-modules/` 共享库单所有权规则**：严禁两款不同包同时打包并写入同一个 `script-modules/<lib>.lua`（如 `scroll-list.lua`、`user-input-module.lua`），否则单所有权校验会硬拦截。社区通用共享库须按以下二选一方式打包：
  1. **推荐（独立库包）**：将共享库发布为独立包（如 `cogentredtester/scroll-list`），业务插件通过 `requires` 引用；
  2. **私有副本**：若需携带修改版或零依赖分发，放入插件私有目录 `scripts/<pkg>/` 并在脚本内从自身目录加载，绝不写入顶层 `script-modules/`。
- **L3 配置分离建议**：L3 `ext-v1` 插件推荐将 Lua 桥接脚本配置（`script-opts/<name>.conf`）与守护进程主配置（`extension.configFile`，如 `script-opts/<name>.json`）物理分文件。若确需共用同一 `.conf`，`ExtPanel` 为权威编辑入口，清单无需重复编写残缺 `optionsSchema`；Lua 侧须在 `read_options` 表中声明全部键以避免 `mpv` 打印 `unknown key` 警告（从 Store 表单保存共享 `.conf` 时 Studio 也会自动广播 `/ext/v1/admin/reload`）。
- **离线 / 本地 L2 `secret` 保护**：`optionsSchema` 会随安装持久化至 `lockfile.json`，因此即使离线、切换 Tap 或使用 `mpvhub install --local`，`type: "secret"` 字段依然强制写只脱敏、`0600` 落盘与 CAS 409 `secretsRedacted`。

### 5.2 L1 + L2 四层配置表单合并顺序
打开「插件配置」时，Studio 按优先级从低到高无损合并 4 层元数据：
1. `~~/.mpvhub/templates/<ns>__<slug>/script-opts/*.conf` 包默认模板与注释；
2. 静态非执行扫描插件 `.lua` / `.js` / `.mjs` 中的 `read_options` 默认表（支持 Lua `["kebab-key"]` 与 `#RRGGBB` 颜色识别）；
3. 磁盘 `~~/script-opts/<name>.conf` 用户当前值；
4. 清单（或 `lockfile`）中的 L2 `optionsSchema`（标签、多语言 `l10n`、类型、`options`、`options[].l10n`、`placeholder`、`min/max/step/unit` 与 `secret` 脱敏）。

---

## 6. `mpvhub-regtool` 工具链命令参考

```bash
# 1. 生成 Ed25519 密钥对（私钥 0600）
mpvhub-regtool keygen --key-id tap-2026 --out-dir ./keys

# 2. 校验单个清单或插件目录（纯 Go 严格校验 + 白名单 + L1 表单预览 + 风险扫描；自动读取根目录 .mpvhubignore 并跳过 .git/manifest.*）
mpvhub-regtool lint --draft [--prefix=scripts] [--exclude="tests/*"] <manifest.yaml|pkg-dir>

# 3. 确定性可复现打包 + 同步排除扫描 + 输出 artifact 片段（自动读取根目录 .mpvhubignore 并排除 .git/manifest.*）
mpvhub-regtool pack --src <dir> --out <pkg.tar.gz> [--prefix=scripts] [--exclude="cmd"] [--os=any] [--arch=any] > pack.json

# 3b. 本地开发安装（对含原生二进制的草稿包，直接传入 pack.json 复用 executables/nativeLibs，无需手改 manifest.yaml）
mpvhub install --local --artifact-meta pack.json <manifest.yaml> <pkg.tar.gz>

# 4. 构建并签发 Ed25519 分离签名索引（支持多 --key 平滑轮换）
mpvhub-regtool build-index --input raw-index.json --out-dir ./dist/v1 --serial 1 --ttl-days 14 --key tap-2026:./keys/tap-2026.key.hex

# 5. 离线验签（含防回滚 min-serial 检查）
mpvhub-regtool verify --dir ./dist/v1 --min-serial 1 --pubkey ./keys/tap-2026.pub.json
```

### 静态风险扫描与非阻断警告（`riskReport`）
- **二进制声明校验**：可执行文件（ELF / Mach-O / 完整 PE 头 `e_lfanew` + `PE\0\0`）须列入 `artifacts[].executables` 才会赋予 `+x`；动态库（`.so` / `.dylib` / `.dll`）归入 `artifacts[].nativeLibs` 且不加 `+x`；未在清单声明的二进制文件会在安装期被硬拦截。
- **非阻断安全提醒（`riskReport.warnings[]`）**：`mpvhub-regtool lint` 静态扫描除产出阻断性错误外，还会输出非阻断的 `riskReport.warnings[]` 提示（例如检测到脚本直接调用 `mp.set_property("vf"/"af", ...)` 全量覆盖滤镜链时，提示改用 `@<ns>_<slug>` 命名滤镜配合 `vf add`/`af add`）。
