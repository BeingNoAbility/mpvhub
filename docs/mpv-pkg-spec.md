# `mpvhub` `mpv-pkg` 插件打包、清单与生态治理规范

> **清单版本**：`schemaVersion: 1` · **权威 JSON Schema**：[`registry/schema/mpv-pkg.schema.json`](../registry/schema/mpv-pkg.schema.json) & [`registry/schema/recipe.schema.json`](../registry/schema/recipe.schema.json)
>
> 本规范同时适用于官方注册表、第三方 Tap 源以及本地开发包（`mpvhub install --local`）。纯 Go 校验器（`pkg/registry/validate.go` 与 `mpvhub-regtool lint`）与 JSON Schema 通过单源自动化契约测试保持 100% 同步。

---

## 1. 唯一标识符与 Namespace 归属规范

全系统（包清单、`lockfile.json`、`runtimehub`、`ext-v1`）共享唯一标识符 **`id`**（`<namespace>/<slug>`）；清单不再重复声明 `namespace` 与 `slug` 字段，由宿主与工具链从 `id` 推导：

| 组成部分 | 正则约束 | 说明 |
| --- | --- | --- |
| `<namespace>` | `^[a-z0-9][a-z0-9-]{0,31}$` | 仅小写字母、数字与连字符 `-` |
| `<slug>` | `^[a-z0-9][a-z0-9_-]{0,63}$` | 允许 `_` 贴合上游脚本名，**严禁 `.`**（根除路径歧义） |
| `id` | `^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$` | L3 插件的 `ext-v1` `pluginId` 必须与 `id` 完全一致 |

### Namespace 归属政策
- **直连上游作者/组织**：`<namespace>` 必须取自上游仓库所有者（如 `tomasklaen/uosc`、`observeroftime/clipshot`、`bloc97/anime4k`、`igv/fsrcnnx`），禁止使用搬运者个人代号。
- **官方保留命名空间**：`mpv-org/*` 仅用于 `mpv-player/mpv` 官方仓库脚本；`mpvhub/*` 保留给 `mpvhub` 核心组件与官方第一方插件。

---

## 2. 包清单 `manifest.yaml` 与开箱配方 `recipe.yaml`（`schemaVersion: 1`）

所有对象均执行 `additionalProperties: false`（`mpvhub-regtool lint` 启用 `DisallowUnknownFields()` 严禁拼写错误与未定义字段；源 `manifest.yaml` **严禁**填写 `riskBadges` 或 `capabilities`，能力声明一律由构建期与安装期静态审计自动生成）：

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
version: 1.2.0            # 严格 SemVer 2.0.0；无 Tag 快照统一 0.0.YYYYMMDD[+<shortsha>]
minMpvVersion: 0.37.0     # 可选：最低 mpv 版本要求
minMpvhubVersion: 0.2.0   # 可选：最低 mpvhub 版本要求
homepage: https://github.com/acme/smart-subs
license: MIT
provides:
  - slot:subtitle-search
requires:
  - po5/thumbfast >=1.0.0 <2.0.0   # 支持完整 SemVer 范围（^/~/>=/<=/>/</=）或抽象虚拟槽 slot:<name>（槽位禁附版本）
conflicts:
  - legacy/old-subs <2.0.0         # 可选：不共享 slot:* 时的点对点互斥约束
recommends:
  - tomasklaen/uosc                # 软推荐：仅在变更计划提示，不强制安装
systemDeps:                        # 可选：外部系统 CLI 依赖（只读探测提醒，不自动安装）
  - python3
scriptOptsName: smart_subs         # 单值配置名（对应 script-opts/smart_subs.conf）
extension:                         # 仅 L3 ext-v1 插件填写（可选）
  protocol: ext-v1
  configFile: script-opts/smart_subs.json
  configMode: "0600"
  adminEntry:                      # 可选：允许 Studio 在未启动 mpv 时按需拉起离线管理界面（严禁声明 args）
    kind: binary                   # 严格枚举：binary（自动匹配 Windows .exe）| python（宿主强制 -I -B）
    path: scripts/smart_subs/smart-subs
mpvConfPatches:
  sub-auto: fuzzy
# 着色器包二选一：简单单链写 shaders，多档位写 shaderPresets（严格互斥，不可同时非空）
shaders:
  - path: ~~/shaders/example.glsl
    stage: luma-upscale            # pre-scale | chroma-upscale | luma-upscale | post-scale | sharpen
    order: 10
    when:                          # 可选：纯 1D 高度区间白名单（禁任意 profile-cond）
      maxHeight: 1080
inputBindings:
  - key: Alt+s
    command: script-message smart-subs-search
    mode: press                    # 可选：press（默认）| hold（长按/松手复合键）
    comment: '! Subtitles > Smart Search'
    l10n:
      zh-CN:
        comment: 智能检索并同步字幕
osOverrides:                       # 可选：仅允许 linux | darwin | windows 覆盖以下 3 项
  windows:
    systemDeps: ["python"]         # 整表替换（[] 表示无依赖）
  darwin:
    inputBindings:                 # 按 normalizedCommand 精确合并（继承 comment/mode/l10n，支持 disabled: true）
      - key: Meta+s
        command: script-message smart-subs-search
optionGroups:                      # 可选：L2 表单分组元数据（与 L3 Admin Schema 同构）
  - id: auth
    label: Provider & Credentials
    l10n:
      zh-CN:
        label: 服务与凭证
optionsSchema:                     # L2 扁平字段列表（严格按声明顺序渲染，禁止悬空 group）
  - key: api_key
    group: auth
    label: Provider API Key
    description: Saved with 0600 permissions; write-only protected
    placeholder: Paste API token
    type: secret                   # bool | number | range | string | secret | color | select | tags | keybinding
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
artifacts:
  - os: any                        # any | linux | darwin | windows
    arch: any                      # any | amd64 | arm64
    url: https://example.com/releases/smart-subs-1.2.0.tar.gz
    mirrorPath: blobs/smart-subs-1.2.0.tar.gz
    sha256: "<64 lowercase hex chars>"
    size: 12345
    format: tar.gz                 # 必填：tar.gz | tgz | zip
    executables: []                # 需要 +x 权限的原生可执行文件相对路径
    nativeLibs: []                 # 原生动态库 (.so/.dylib/.dll)，声明审核但不加 +x
```

### 2.1 版本、依赖、分平台覆盖与表单规则
- **严格 SemVer 2.0.0 与快照规则**：支持 `X.Y.Z`、预发布 `-alpha.1` 与展示元数据 `+build`；对上游无 Git Tag 的脚本仓库，**强制采用可比较的单调版号 `0.0.YYYYMMDD`**（可选附加 `+<shortsha>` 仅作展示，如 `0.0.20261223+a1b2c3d`）。校验器与 Schema **硬拒绝 `0.0.0+...`**（因 SemVer 忽略 `+build` 排序）。
- **禁止隐式降级 & 跨 Tap 隔离**：升级时新版本 SemVer 必须 `>=` 已安装版本；已在 `lockfile.json` 记录 `sourceId` 的包禁止被其他 Tap 静默劫持升级。
- **`requires` 与 `conflicts`**：
  - `requires` 支持 `<ns>/<slug>`、完整 SemVer 比较范围（`>=` / `>` / `<=` / `<` / `=` / `^` / `~`，空格或逗号分隔多条件，如 `>=1.0.0 <2.0.0`）以及抽象虚拟槽 `slot:<name>`（**禁止**对 `slot:*` 附加版本号）。
  - `conflicts` 支持 `<ns>/<slug>` 或 `<ns>/<slug> <semver-range>`，用于不共用 `slot:*` 时的点对点互斥。
- **`osOverrides.<linux|darwin|windows>`**：仅允许覆盖 `systemDeps`（整表替换）、`mpvConfPatches`（浅合并并走同一黑名单校验）与 `inputBindings`（按 `normalizedCommand` 精确合并，自动继承顶层 `comment`/`mode`/`l10n`，支持 `disabled: true` 在特定 OS 关闭该绑定，新命令追加）；服务端完成合并，CI 对三平台分别跑零热键冲突门禁。
- **统一 `FieldSpec` 与保序表单（L2/L3 同构）**：
  - `optionsSchema` 与 L3 `ext-v1` `/admin/schema` 共享同一扁平 `FieldSpec` 词汇：`bool | number | range | string | secret | color | select | tags | keybinding`。
  - 严格按 `optionsSchema` 数组声明顺序渲染（按 `optionGroups` 分组，校验器与 CI 拒绝悬空 `group` ID；未分组字段置于顶部默认区）；L1 额外发现键附后按字母序置于折叠区。
  - **热键双轨统一**：所有第一方与新建脚本强制走 `inputBindings`（`mode: "press" | "hold"`）；无法改源码的上游 `script-opts` 脚本可将热键项声明为 `type: "keybinding"`，由 Studio 复用统一 `KeyRecorder` 并双向纳入 `/api/admin/keybindings` 与三平台 CI 冲突门禁。
  - **YAML 1.1 字符串引号**：涉及 `yes` / `no` / `on` / `off` 的默认值与选项值须加引号（如 `'off'`）。

### 2.2 开箱配方清单（`recipes/*.yaml`）
开箱配方遵循 [`recipe.schema.json`](../registry/schema/recipe.schema.json)（`schemaVersion: 1`）：
- **核心字段**：`id`、`name`、`description`、`l10n`、`packages`（至少 1 个包 ID）、`options`（全局 `mpv.conf` 托管项）、`osOptions.<linux|darwin|windows>`。
- **`shaderPresets?: Record<pkgId, presetId | "off">`**（可选）：按包预设初始着色器档位（含 `"off"` 旁路态）；目标 `pkgId` 必须在 `recipe.packages` 中且预设 ID 必须合法。
- **`scriptOptsDefaults?: Record<pkgId, Record<optKey, string>>`**（可选）：按包预设 `script-opts` 默认值，受三道门禁约束：(1) 目标包在 `recipe.packages` 中且声明了 `scriptOptsName`；(2) 严禁任何 `type: "secret"` 字段或敏感词键名；(3) 若有 `optionsSchema`，`optKey` 必须存在其中。应用时仅写入缺失或等于默认模板值的键，用户手改项自动保留。

---

## 3. 虚拟槽位词表（`provides` 互斥与抽象依赖）

声明相同槽位的包同一时间仅允许 1 个处于 `enabled` 状态；安装或启用竞争包时原子停用旧包（同时校验 `RequiredBy` 与 `slot:*` 依赖守卫）。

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
格式为 **`slot:<namespace>.<name>`**（正则 `^slot:[a-z0-9][a-z0-9-]{0,31}\.[a-z0-9][a-z0-9-]{0,31}$`）。

---

## 4. 配置优先级、着色器多档预设管线与安全红线

### 4.1 `managed.mpv.conf` 与独立持久化状态
`mpvhub` 按以下**不可颠倒的顺序**生成 `~~/.mpvhub/managed.mpv.conf`：
1. `# --- Plugin: <id> ---`（按当前 OS 合并后的插件 `mpvConfPatches`）
2. `# --- Shader Pipeline ---`（跨包统一 5 阶段排序后的全局基线着色器与离散高度区间 `[mpvhub-shaders-tier-N]`；若输出过条件区间 Profile，紧随其后强制重置 `[default]` 作用域）
3. `# --- Global Managed Options ---`（用户在 Studio 配置的全局托管项，**永远处于 `[default]` 作用域并覆盖插件基线**）
4. `[profile]` 块（仅用户级条件 Profile；插件不可注入任意 `[profile]` 或 `profile-cond`；只要文件内出现过任意 `[profile]`，末尾强制补 `[default]` 以免吞噬 `mpv.conf` 锚点之后的用户选项）

- **用户热键覆盖（`~~/.mpvhub/keybindings.json`）**：按 `(pkgId, normalizedCommand)` 锚定，升级/停启用保留，卸载清理，纳入快照。
- **用户着色器预设（`~~/.mpvhub/shader-presets.json`）**：按 `pkgId -> presetId | "off"` 持久化（与 `keybindings.json` 同构：升级保留、卸载清理、纳入快照、不污染 `lockfile.json`），支持 mpv IPC 实时热切 `glsl-shaders`。

### 4.2 5 阶段确定性着色器管线（`shaders` XOR `shaderPresets`）
- **严格互斥**：单模式着色器包声明 `shaders[]`；多档位包（如 `bloc97/anime4k`）声明 `shaderPresets[]`（校验有且仅有 1 个 `default: true`，`id` 禁止保留字 `"off"`）。宿主为所有着色器包统一提供内置 `"off"` 旁路态（看真人电影一键关闭无需卸载）。
- **纯 1D 高度区间守卫 `when: { minHeight?, maxHeight? }`**（闭区间 `minHeight <= maxHeight`，正整数）：可同时声明在 `ShaderPreset` 与 `ShaderEntry` 上（二者取交集，空交集在 `lint` 阶段硬拒绝）。
- **离散区间编译保证**：`mpvconf.go` 收集所有启用着色器的高度断点切分为互不重叠的离散区间，每个与全局基线不同的区间生成 1 个安全固定 Profile：
  ```ini
  [mpvhub-shaders-tier-1]
  profile-cond=height > 0 and height <= 1080
  profile-restore=copy
  glsl-shaders=~~/shaders/...:~~/shaders/...
  ```
  每个区间内部均按 `stage rank -> order -> pluginId -> path` 全量重排，数学保证**零重叠、零顺序错乱、零 Lua 注入**：

| 阶段 (`stage`) | 顺序权重 | 典型用途 |
| --- | --- | --- |
| `pre-scale` | `10` | 降噪、去色带、去模糊、预处理 |
| `chroma-upscale` | `20` | 色度升采样（如 `KrigBilateral`） |
| `luma-upscale` | `30` | 亮度超分 / 神经网络放大（如 `FSRCNNX`、`RAVU`、`Anime4K`） |
| `post-scale` | `40` | 超分后重建 / 降采样修复（如 `SSimSuperRes`） |
| `sharpen` | `50` | 末端锐化（如 `adaptive-sharpen`） |

### 4.3 禁止注入的高危指令（硬拒绝）
- `mpvConfPatches`、`osOverrides.*.mpvConfPatches` 与配方 `options`/`osOptions` 严禁写入 `include`、`scripts*`、`load-scripts`、`input-conf`、`input-commands`、`input-ipc-*`、`ytdl-raw-options`、`log-file`、`watch-later-directory` 等执行/路径重定向类选项，且所有键值严禁含换行与控制字符。
- `inputBindings` 严禁包含 `run`、`subprocess` 或通过 `set`/`change-list` 修改上述禁用选项。

---

## 5. 归档目录白名单、所有权与 L1/L2 配置闭环

### 5.1 允许的归档文件路径白名单
压缩包内每个相对路径必须落在以下白名单内（禁止符号链接、硬链接、Zip-Slip `..` 与大小写冲突）：

| 归档内路径 | 安装落点 | 停用 (`disable`) 行为 |
| --- | --- | --- |
| `scripts/**` | `~~/scripts/**` | 移入 `~~/.mpvhub/disabled/<ns>__<slug>/` |
| `script-modules/**` | `~~/script-modules/**` | 同步移入 `disabled/` 彻底隔离 |
| `fonts/**` | `~~/fonts/**` | 同步移入 `disabled/` 彻底隔离 |
| `shaders/**` | `~~/shaders/**` | 保留文件但从 `managed.mpv.conf` 移出 |
| `script-opts/**` | `~~/script-opts/**` + 模板存档至 `~~/.mpvhub/templates/<ns>__<slug>/` | **永久保留用户配置** |
| 顶层 `LICENSE*` / `THIRD-PARTY-LICENSES*` / `README*` | 归档至 `~~/.mpvhub/docs/<ns>__<slug>/` | 保留直至卸载 |

- **已有用户 `script-opts` 保护（`Preexisting`）**：首次安装若磁盘已有同名 `.conf`，不报错不覆盖，保留原文件并标记 `preexisting: true`（同步归档模板至 `.mpvhub/templates/`）。
- **`script-modules/` 单所有权规则**：严禁两个包写入同一 `script-modules/<lib>.lua`，须拆为独立库包由 `requires` 引用，或置入插件私有目录 `scripts/<pkg>/`。
- **离线 / 本地 L2 `secret` 保护**：`optionsSchema` 持久化至 `lockfile.json`，任何情况下均保障写只脱敏、`0600` 落盘与 CAS 409 脱敏。

### 5.2 L1 + L2 四层配置表单合并优先级（代码与文档严格一致）
打开「插件配置」时，按优先级从高到低覆盖元数据，渲染顺序严格保留 `optionsSchema` 声明顺序（L1 额外键附后按字母序）：
1. **L2 `optionsSchema` / `optionGroups`**（权威标签、分组、多语言 `l10n`、类型、范围、`placeholder`、`secret` 脱敏）；
2. **包默认模板** `~~/.mpvhub/templates/<ns>__<slug>/script-opts/*.conf`（默认注释与键值顺序）；
3. **非执行静态扫描** 插件 `.lua` / `.js` / `.mjs` 中的 `read_options` 默认表；
4. **磁盘现值** `~~/script-opts/<name>.conf`（用户当前生效值，永远保留用户修改）。

---

## 6. 机器自动安全审计（`capabilities`）、`provenance` 与工具链

### 6.1 诚实安全边界与 5 项客观能力枚举
- **安全边界透明披露**：`mpv` 的 Lua/MuJS 脚本与外部进程均以**当前操作系统用户权限无沙箱运行**；`mpvhub` 的配置黑名单防护声明式配置注入，`0600` 权限防护密钥跨用户与意外泄露，但**不提供也不宣称脚本 OS 沙箱**。安装确认弹窗须直白告知该边界（Simple Mode 1 行声明 + 能力徽章；Pro Mode 可展开静态扫描文件/行号明细）。
- **废除作者手填 `riskBadges`**：作者源 `manifest.yaml` 禁止包含 `riskBadges` 或 `capabilities`。`mpvhub-regtool scan`（覆盖 `.lua`/`.js`/`.mjs`/`.py`/`.sh`/`.ps1`/`.bat` 并过滤块注释）在构建 `index.v1.json` 时自动产出 5 项正交客观能力到 `packages[].capabilities`（全空即展示「纯脚本/纯资源」）：

| 能力枚举 | 客观判定依据 |
| --- | --- |
| `native-binary` | 含 ELF / Mach-O / PE 魔数文件、`.so`/`.dylib`/`.dll`，或脚本调用 `ffi.load`/`ctypes.CDLL` |
| `subprocess` | 调用 `os.execute`/`io.popen`/`mp.command("run")`/`subprocess`/`child_process`，或携带 `.sh`/`.ps1`/`.bat`/`.cmd` |
| `network` | 仅按**真实出网**特征判定（`curl`/`wget`/`Invoke-WebRequest`/`urllib`/`http.client`/`socket`/`requests`/`fetch` 等；**本地回环 `ext-v1` 服务本身不计入 `network`**） |
| `fs-write` | 写/删/重命名磁盘文件接口（`io.open` 写模式、`os.remove`/`rename`、`mp.utils.write_file`、Python 写删接口） |
| `dynamic-code` | `load`/`loadstring`/`dofile`/`eval`/`exec`/`Function`/`__import__` |

- **安装期强制复扫门禁**：`installer.go` 解压暂存目录后运行同一份 `scanner.go`；若实扫结果超出索引声明（`scanned ⊄ index.capabilities`），**硬拒绝安装**。本地 `--local` 安装直接展示实扫结果并标注「未经索引校验」。
- **自动化 `provenance` 溯源**：CI 从锁文件与发布上下文自动写入 `{ sourceRepo, sourceCommit, sourceTag?, builtBy, attestationUrl? }` 至 `index.v1.json`（不强制社区脚本作者管理个人签名密钥），配合 Tap Ed25519 分离签名、单调 `serial` 与 SHA-256 校验形成完整供应链审计链。客户端遇到 `formatVersion > 1` 直接硬拒并提示升级。

### 6.2 `mpvhub-regtool` 工具链命令参考
```bash
# 1. 生成 Ed25519 密钥对（私钥 0600）
mpvhub-regtool keygen --key-id tap-2026 --out-dir ./keys

# 2. 校验单个清单或插件目录（纯 Go 严格校验 + 白名单 + L1 预览 + 5 枚举能力扫描 + warnings）
mpvhub-regtool lint --draft [--prefix=scripts] [--exclude="tests/*"] <manifest.yaml|pkg-dir>

# 3. 独立输出机器可读能力扫描报告（供 CI 注入 index.v1.json）
mpvhub-regtool scan [--prefix=scripts] [--exclude="tests/*"] <pkg-dir|archive.tar.gz>

# 4. 确定性可复现打包 + 输出 artifact 片段（自动读取 .mpvhubignore 并排除 .git/manifest.*）
mpvhub-regtool pack --src <dir> --out <pkg.tar.gz> [--prefix=scripts] [--os=any] [--arch=any] > pack.json

# 5. 本地开发安装（自动复扫 capabilities 并标注未经索引校验）
mpvhub install --local [--artifact-meta pack.json] <manifest.yaml> <pkg.tar.gz>

# 6. 构建并签发 Ed25519 分离签名索引（formatVersion: 1，支持多 --key 平滑轮换）
mpvhub-regtool build-index --input raw-index.json --out-dir ./dist/v1 --serial 1 --ttl-days 14 --key tap-2026:./keys/tap-2026.key.hex

# 7. 离线验签（含防回滚 min-serial 检查）
mpvhub-regtool verify --dir ./dist/v1 --min-serial 1 --pubkey ./keys/tap-2026.pub.json
```
