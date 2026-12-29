English | [简体中文](mpv-pkg-spec.zh-CN.md)

# `mpvhub` `mpv-pkg` Packaging, Manifest & Ecosystem Governance Specification

> **Manifest Version**: `schemaVersion: 1` | **Authoritative JSON Schemas**: [`registry/schema/mpv-pkg.schema.json`](../registry/schema/mpv-pkg.schema.json) & [`registry/schema/recipe.schema.json`](../registry/schema/recipe.schema.json)
>
> This specification governs the official `mpvhub-registry`, third-party Tap registries, and local developer packages (`mpvhub install --local`). The zero-dependency Go validator (`pkg/registry/validate.go`, `mpvhub-regtool lint`) and JSON Schemas are kept 100% synchronized via automated contract tests.

---

## 1. Sharded Registry Layout, Package IDs & Namespace Policy

### 1.1 Sharded Directory Layout

Registry repositories store package manifests and curated Starter Recipes in a flat sharded layout (never nested under version subdirectories):

```text
packages/<namespace>/<slug>/manifest.yaml
recipes/<recipe-id>.yaml
```

The directory path `<namespace>/<slug>` **must** match the manifest's `id` field verbatim (`registry/scripts/build-index.py` fails fast on any mismatch or duplicate ID).

### 1.2 Unique Identifier (`id`)

Every subsystem (manifests, `lockfile.json`, `runtimehub`, and `ext-v1`) shares one canonical identifier **`id`** (`<namespace>/<slug>`). Source manifests must **not** declare redundant `namespace` or `slug` keys — the host and toolchain derive both from `id`:

| Component | Regex Constraint | Notes |
| :--- | :--- | :--- |
| `<namespace>` | `^[a-z0-9][a-z0-9-]{0,31}$` | Lowercase ASCII letters, digits, and hyphens `-` |
| `<slug>` | `^[a-z0-9][a-z0-9_-]{0,63}$` | Allows `_` to match upstream script names; **forbids `.`** to eliminate path ambiguity |
| `id` | `^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$` | For L3 extensions, `ext-v1` `pluginId` must equal `id` exactly |

### 1.3 Namespace Ownership Policy

- **Upstream owner first**: `<namespace>` must match the upstream repository owner/organization (e.g., `tomasklaen/uosc`, `observeroftime/clipshot`, `bloc97/anime4k`, `igv/fsrcnnx`), never a repackager's personal handle.
- **Reserved namespaces**: `mpv-org/*` is reserved for scripts from `mpv-player/mpv`; `mpvhub/*` is reserved for core components and official first-party plugins.

---

## 2. Package Manifest (`manifest.yaml`) & Starter Recipes (`recipes/*.yaml`)

All schema objects enforce `additionalProperties: false` (`mpvhub-regtool lint` decodes with `DisallowUnknownFields()`). **Author source manifests must never declare `namespace`, `slug`, `riskBadges`, `capabilities`, or `scanFindings`** — capabilities are computed exclusively by `mpvhub-regtool scan` during index compilation and re-verified on install.

```yaml
schemaVersion: 1
id: acme/smart-subs
name: Smart Subtitles
summary: Automatic subtitle search and dual-language sync for mpv
l10n:
  zh-CN:
    name: Smart Subtitles (Localized)
    summary: Localized summary text
category: script          # ui | script | shader | font | extension
version: 1.2.0            # Strict SemVer 2.0.0; tagless snapshots MUST use 0.0.YYYYMMDD[+<shortsha>]
minMpvVersion: 0.37.0     # Optional minimum mpv version
minMpvhubVersion: 1.0.0   # Optional minimum mpvhub version
homepage: https://github.com/acme/smart-subs
license: MIT
provides:
  - slot:subtitle-search
requires:
  - po5/thumbfast >=1.0.0 <2.0.0   # SemVer ranges (^ ~ >= <= > < =) or virtual slot:<name> (no version on slots)
conflicts:
  - legacy/old-subs <2.0.0         # Optional point-to-point mutual exclusion when not sharing slot:*
recommends:
  - tomasklaen/uosc                # Soft recommendation shown in install plan (never forced)
systemDeps:                        # Optional external CLI tools checked read-only via PATH
  - python3
scriptOptsName: smart_subs         # Maps to script-opts/smart_subs.conf
extension:                         # Optional; L3 ext-v1 packages only
  protocol: ext-v1
  configFile: script-opts/smart_subs.json
  configMode: "0600"
  adminEntry:                      # Optional offline --admin-only helper (no args field allowed)
    kind: binary                   # binary (extensionless portable path; Windows .exe matched auto) | python (.py)
    path: scripts/smart_subs/smart-subs
mpvConfPatches:
  sub-auto: fuzzy
# Shader packages declare EITHER shaders[] OR shaderPresets[] (strictly mutually exclusive)
shaders:
  - path: ~~/shaders/example.glsl
    stage: luma-upscale            # pre-scale | chroma-upscale | luma-upscale | post-scale | sharpen
    order: 10
    when:                          # Optional declarative 1D height interval (no arbitrary profile-cond)
      maxHeight: 1080
inputBindings:
  - key: Alt+s
    command: script-message smart-subs-search
    mode: press                    # Optional: press (default) | hold (must use script-binding <script>/<name>)
    comment: '! Subtitles > Smart Search'
    l10n:
      zh-CN:
        comment: Localized action description
osOverrides:                       # Optional: linux | darwin | windows overriding only these 3 fields
  windows:
    systemDeps: ["python"]         # Full replacement ([] clears inherited systemDeps)
  darwin:
    inputBindings:                 # Merged by normalizedCommand (inherits comment/mode/l10n; supports disabled: true)
      - key: Meta+s
        command: script-message smart-subs-search
optionGroups:                      # Optional L2 section metadata (isomorphic with L3 Admin Schema groups[])
  - id: auth
    label: Provider & Credentials
    collapsible: true
    l10n:
      zh-CN:
        label: Localized group label
optionsSchema:                     # L2 flat FieldSpec list (rendered in declaration order; dangling group rejected)
  - key: api_key
    group: auth
    label: Provider API Key
    description: Saved with 0600 permissions; write-only protected
    placeholder: Paste API token
    type: secret                   # bool | number | range | string | secret | color | select | tags | keybinding
  - key: lang
    label: Preferred Language
    type: select
    default: en
    options:
      - value: en
        label: English (en)
      - value: ja
        label: Japanese (ja)
artifacts:
  - os: any                        # any | linux | darwin | windows
    arch: any                      # any | amd64 | arm64
    url: https://example.com/releases/smart-subs-1.2.0.tar.gz
    mirrorPath: blobs/smart-subs-1.2.0.tar.gz
    sha256: "<64 lowercase hex chars>"
    size: 12345
    format: tar.gz                 # Required: tar.gz | tgz | zip
    executables: []                # Relative paths requiring +x permission
    nativeLibs: []                 # Native shared libraries (.so/.dylib/.dll); audited without +x
```

### 2.1 Versioning, Dependencies, `osOverrides` & Unified Forms

- **Strict SemVer 2.0.0 & snapshot rule**: Supports `X.Y.Z`, pre-release tags (`-alpha.1`), and build metadata (`+build`). Upstream repositories without Git tags **must** use a monotonically comparable date version `0.0.YYYYMMDD` (with optional `+<shortsha>` display suffix, e.g., `0.0.20261223+a1b2c3d`). Both JSON Schema and `validate.go` **hard-reject `0.0.0+...`** because SemVer ignores `+build` during precedence comparison.
- **No implicit downgrade & cross-Tap isolation**: Upgrades require new SemVer `>=` installed version, and a package pinned to a `sourceId` in `lockfile.json` cannot be silently hijacked by another Tap.
- **`requires` & `conflicts`**:
  - `requires` accepts `<ns>/<slug>`, compound SemVer range constraints (`>=`, `<=`, `>`, `<`, `=`, `^`, `~` separated by spaces or commas, e.g., `>=1.0.0 <2.0.0`), or a virtual slot `slot:<name>` (version ranges are forbidden on `slot:*`).
  - `conflicts` accepts `<ns>/<slug>` or `<ns>/<slug> <semver-range>`.
- **`systemDeps`**: Declares optional external CLI dependencies checked read-only against `PATH` by Config Doctor (Rule 11) and Store UI; `mpvhub` never installs OS packages automatically.
- **`osOverrides.<linux|darwin|windows>`**: May override only:
  1. `systemDeps`: full replacement (an explicit `[]` clears inherited dependencies).
  2. `mpvConfPatches`: shallow merge validated through the same directive/filter security guard.
  3. `inputBindings`: merged by `normalizedCommand` (whitespace-collapsed command), inheriting top-level `comment`, `mode`, and `l10n`, appending new commands, or disabling a binding on that OS via `disabled: true` (top-level bindings may not set `disabled: true`).
- **Unified L2/L3 `FieldSpec` & declaration ordering**:
  - `optionsSchema` shares the exact 9 field types of `ext-v1` `/ext/v1/admin/schema`: `bool`, `number`, `range`, `string`, `secret`, `color`, `select`, `tags`, `keybinding`.
  - Fields render in declared array order grouped by `optionGroups` (dangling `group` IDs are rejected by `lint` and `build-index.py`; ungrouped fields appear at the top). Extra L1 auto-discovered keys append alphabetically in a secondary section.
  - Because YAML 1.1 treats unquoted `yes`/`no`/`on`/`off` as booleans, quote string defaults and select values (e.g., `'off'`, `'yes'`).

### 2.2 Curated Starter Recipes (`recipes/*.yaml`)

Starter Recipes follow [`recipe.schema.json`](../registry/schema/recipe.schema.json) (`schemaVersion: 1`, `additionalProperties: false`):

- **Core fields**: `id`, `name`, `description`, optional `l10n`, `packages` (`>= 1` package ID), `options` (global managed `mpv.conf` options), and `osOptions.<linux|darwin|windows>` (all validated by the same `mpv.conf` security guard).
- **`shaderPresets?: Record<pkgId, presetId | "off">`**: Pre-selects a shader preset for a package in `recipe.packages`. Multi-preset `shaderPresets[]` packages accept any declared preset ID or `"off"`; single-chain `shaders[]` packages accept `"default"` or `"off"`.
- **`scriptOptsDefaults?: Record<pkgId, Record<optKey, string>>`**: Seeds default `script-opts` values subject to three hard gates:
  1. Target `pkgId` must be listed in `recipe.packages` and declare `scriptOptsName`.
  2. Refuses any `type: "secret"` field or secret-like key name (`secret`, `token`, `password`, `passwd`, `apikey`, `api_key`, `cookie`, `auth_key`, `private_key`).
  3. If the package declares `optionsSchema`, `optKey` must exist in `optionsSchema`.
  On application, only missing or template-default keys are populated — existing user edits are never overwritten.

---

## 3. Virtual Slots (`provides` Mutual Exclusion & Abstract Dependencies)

At most one package providing a given virtual slot may be `enabled` at a time. Installing or enabling a competing package atomically disables the previous holder while honoring `RequiredBy` and `slot:*` dependency guards.

### 3.1 Official Reserved Slots (8)

| Virtual Slot | Responsibility |
| :--- | :--- |
| `slot:osc` | Main on-screen controller / UI (e.g., `uosc`, `ModernZ`) |
| `slot:thumbnailer` | Seekbar preview thumbnail engine (e.g., `thumbfast`) |
| `slot:subtitle-search` | Online subtitle search and download |
| `slot:danmaku` | Real-time danmaku overlay renderer |
| `slot:playlist` | Playlist management interface |
| `slot:media-browser` | Local or network media browser |
| `slot:sponsor-skip` | Intro / sponsor segment auto-skip |
| `slot:lyrics` | Synchronized lyrics display |

### 3.2 Third-Party Custom Slots

Third-party slots must be namespaced as **`slot:<namespace>.<name>`** (`^slot:[a-z0-9][a-z0-9-]{0,31}\.[a-z0-9][a-z0-9-]{0,31}$`).

---

## 4. Config Precedence, 5-Stage Shader Pipeline, 3-OS Hotkey Gate & Security Guards

### 4.1 Deterministic `managed.mpv.conf` Precedence & Separate State Files

`RenderManagedMpvConf` (`pkg/mpvconf/mpvconf.go`) regenerates `~~/.mpvhub/managed.mpv.conf` from scratch in strict, fixed precedence order:

1. `# --- Plugin: <id> ---`: OS-merged `mpvConfPatches` from enabled plugins (sorted by `pluginId`).
2. `# --- Shader Pipeline ---`: Unconditional baseline shaders sorted across all enabled plugins in 5-stage order, followed by any disjoint conditional height-tier profiles (`[mpvhub-shaders-tier-N]`) and — whenever conditional tiers are emitted — an immediate `[default]` scope reset.
3. `# --- Global Managed Options ---`: User-configured Studio global options (always in `[default]` scope, always winning over plugin baselines).
4. `[profile]` blocks: User-defined conditional profiles only (plugins cannot inject arbitrary `[profile]` or `profile-cond`), followed by a trailing `[default]` reset whenever any user profile is emitted so lines after the `mpv.conf` include anchor are never swallowed.

User-owned preference files live outside `lockfile.json`, survive upgrades/toggles, clean up on package removal, and are included in snapshots:
- `~~/.mpvhub/keybindings.json`: User keybinding overrides keyed by `(pkgId, normalizedCommand)`.
- `~~/.mpvhub/shader-presets.json`: Active shader preset per package (`pkgId -> presetId | "off"`), supporting live `glsl-shaders` hot-switching over `mpv` IPC.

### 4.2 5-Stage Deterministic Shader Pipeline & Conditional Height Tiers

- **`shaders` XOR `shaderPresets`**: Single-chain shader packages declare `shaders[]`; multi-tier packs (e.g., `bloc97/anime4k`) declare `shaderPresets[]` with **exactly one** `default: true` and no preset ID equal to reserved `"off"`. Every shader package automatically gets a built-in `"off"` bypass state.
- **Declarative 1D height intervals (`when: { minHeight?, maxHeight? }`)**: Closed positive integer intervals (`minHeight <= maxHeight`) may be placed on `ShaderPreset` and/or individual `ShaderEntry` items. Both bounds are intersected, and empty intersections are hard-rejected by `validate.go` and `build-index.py`.
- **Canonical 5-stage sort order** (`stage rank -> order -> pluginId -> path`):

| Stage (`stage`) | Rank | Typical Role |
| :--- | :--- | :--- |
| `pre-scale` | `10` | Denoise, deband, deblur, pre-processing |
| `chroma-upscale` | `20` | Chroma upscaling (e.g., `KrigBilateral`) |
| `luma-upscale` | `30` | Luma super-resolution / neural upscaling (e.g., `FSRCNNX`, `RAVU`, `Anime4K`) |
| `post-scale` | `40` | Post-upscale refinement / downscale restoration (e.g., `SSimSuperRes`) |
| `sharpen` | `50` | Final sharpening pass (e.g., `adaptive-sharpen`) |

- **User-custom-shader preservation in conditional height tiers**:
  When any enabled shader carries a `when` guard, `RenderManagedMpvConf` partitions the positive height axis into strictly disjoint contiguous intervals and emits `[mpvhub-shaders-tier-N]` profiles (`profile-cond=...`, `profile-restore=copy`) for intervals differing from the unconditional baseline.
  **Crucially, generated tier profiles never emit bare `glsl-shaders=""` or `glsl-shaders=...`**, which would wipe custom `glsl-shaders-append` entries from a user's `mpv.conf`. Instead, each tier emits targeted `glsl-shaders-remove` directives for baseline unconditional managed shaders and `glsl-shaders-append` directives in exact 5-stage order:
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
  Entering and leaving height tiers via `profile-restore=copy` therefore preserves all user custom shaders cleanly without duplicating unconditional managed shaders or breaking 5-stage ordering.

### 4.3 3-OS Dual-Track Zero-Hotkey-Conflict Gate

`registry/scripts/build-index.py` enforces a strict zero-hotkey-conflict CI gate independently across all three operating systems (`linux`, `darwin`, `windows`) covering **both hotkey tracks**:

- **Track A (`inputBindings`)**: Root `inputBindings` merged with `osOverrides[os].inputBindings` by `normalizedCommand` (honoring `disabled: true`).
- **Track B (`optionsSchema`)**: Any `optionsSchema` field with `type: "keybinding"` and a non-empty `default` (for upstream scripts whose keys live in `script-opts`).

Key tokens are canonicalized identically in Go (`NormalizeKeyToken`) and Python (`norm_key`): modifiers are lowercased and sorted, and a single uppercase ASCII letter `A-Z` implies `shift+<lower>`. On every OS, three invariants must hold:
1. **Intra-package**: No single package may declare two colliding default hotkeys across Track A and Track B.
2. **All first-party packages**: Every `mpvhub/*` package **and** `uvu/uvu-anime` must have zero default hotkey collisions with one another.
3. **Every Starter Recipe**: All packages within the same Starter Recipe must have zero default hotkey collisions with one another.

Additionally, `mode: "hold"` bindings must invoke a single `script-binding <script>/<name>` command (optional `mpv` command prefixes like `no-osd` are allowed; `;` chaining is rejected).

### 4.4 `mpvConfPatches` & `inputBindings` Security Guards

Enforced identically across manifests, `osOverrides`, and recipes (`pkg/registry/validate.go`):

- **`mpvConfPatches` / `options` / `osOptions` rules**:
  - Keys must match `^[a-z0-9][a-z0-9-]*$`; values and keys must contain no ASCII control characters (`< 0x20` or `0x7f`).
  - Hard-rejects execution, path/config redirection, shader-bypass, network/TLS, and recording directives (including `--`, `no-`, `_`-normalized, and list-operator suffix forms `-set`, `-append`, `-add`, `-pre`, `-clr`, `-del`, `-remove`, `-toggle`):
    - Script/config loading: `script`, `scripts*`, `script-*`, `load-scripts`, `include`, `config`, `config-dir`, `profile-cond`
    - Input/IPC/shaders/TLS: `input-conf`, `input-commands`, `input-file`, `input-ipc-*`, `glsl-shader*`, `tls-*`
    - yt-dlp & network: `ytdl-raw-options*`, `ytdl-path`, `http-proxy`, `http-header-fields`, `cookies-file`, `load-unsafe-playlists`
    - Output/state/media injection: `log-file`, `watch-later-dir*`, `dump-stats`, `stream-dump`, `stream-record`, `record-file`, `ao-pcm-file`, `vo-image-outdir`, `demuxer-cache-dir`, `cache-dir`, `gpu-shader-cache-dir`, `icc-cache-dir`, `screenshot-dir*`, `demuxer-lavf-o*`, `stream-lavf-o*`, `o`, `of`, `ovc`, `oac`, `ofopts*`, `ovcopts*`, `oacopts*`, `external-file*`, `audio-file*` (except `audio-file-auto`), `sub-file*`
  - Explicitly rejects `vapoursynth` filters inside `vf*` values.
- **`inputBindings` rules**:
  - Safe key tokens only (1-48 chars, no control characters, whitespace, `#`, or `;`).
  - Hard-rejects dangerous commands (even after `mpv` command prefixes or `;` chaining): `run`, `subprocess`, `load-script`, `load-config-file`, `load-input-conf`, `keybind`, `define-section`, `dump-cache`, `ab-loop-dump-cache`, `screenshot-to-file`.
  - Rejects `vapoursynth` filters in `vf` / `vf-*` commands or `vf` property mutations.
  - Blocks mutating any disallowed `mpv.conf` option via `set`, `change-list`, `cycle`, `cycle-values`, `add`, or `multiply` (stripping `options/` and `file-local-options/` prefixes).

---

## 5. Archive Allowlist, Ownership, `LockedPackage` & L1/L2 Forms

### 5.1 Allowed Archive Path Allowlist (`IsAllowedPackageInstallPath`)

Every archive entry must fall inside the allowlist below (hidden dot-segments, symlinks, hardlinks, `..`, Windows reserved device names, and case-folding collisions are rejected):

| Archive Path | Installed Destination | Behavior on `disable` |
| :--- | :--- | :--- |
| `scripts/**` | `~~/scripts/**` | Moved to `~~/.mpvhub/disabled/<ns>__<slug>/` |
| `script-modules/**` | `~~/script-modules/**` | Moved to `disabled/` |
| `fonts/**` | `~~/fonts/**` | Moved to `disabled/` |
| `shaders/**` | `~~/shaders/**` | Files kept; removed from `managed.mpv.conf` |
| `script-opts/**` | `~~/script-opts/**` + template copy in `~~/.mpvhub/templates/<ns>__<slug>/` | User config preserved permanently |
| Top-level `LICENSE*`, `THIRD-PARTY-LICENSES*`, `README*` | Archived to `~~/.mpvhub/docs/<ns>__<slug>/` | Kept until package removal |

- **Preexisting `script-opts` protection**: If a user already has a matching `.conf` in `~~/script-opts/` on first install, `mpvhub` keeps the user file intact, marks the `OwnedFile` as `preexisting: true`, and archives the package's default template under `.mpvhub/templates/`.
- **Single ownership in `script-modules/`**: Two packages may never write the same `script-modules/<lib>.lua`; shared modules must be split into a library package referenced via `requires` or scoped inside `scripts/<pkg>/`.

### 5.2 `LockedPackage` Governance State (`~~/.mpvhub/lockfile.json`)

Each installed package record (`LockedPackage` in `pkg/registry/types.go`) persists full offline-capable governance metadata:

- **Identity & localized display**: `id`, `name`, `l10n` (enables localized names in Studio and Companion even offline or without a live index), `version`, `sourceId`, `status` (`enabled` | `disabled`), `installReason` (`explicit` | `dependency` | `recipe`), `installedAt`.
- **Dependency & platform state**: `provides`, `requires` (persisted so dependency graphs, disable/remove guards, and `requiredBy` tracking stay consistent offline), `requiredBy`, `conflicts`, `systemDeps` (OS-resolved list used by Doctor Rule 11), `capabilities`.
- **Owned files & directories**: `files[]` (`path`, `sha256`, `kind`, `executable`, `preexisting`), `disabledDir`, `templateDir`, `docsDir`.
- **Managed declarative config & UI metadata**: OS-resolved `mpvConfPatches` and `inputBindings`, `shaders`, `shaderPresets`, `scriptOptsName`, `optionGroups`, `optionsSchema` (preserving write-only `0600` secret protection even offline or for `--local` packages), and `extension`.

### 5.3 Four-Layer L1 + L2 Config Form Merge Precedence

When opening a script's configuration form in Studio, metadata merges from highest to lowest priority while preserving `optionsSchema` declaration order (extra L1 keys follow alphabetically):

1. **L2 `optionsSchema` / `optionGroups`** (authoritative labels, grouping, `l10n`, field types, bounds, placeholders, `secret` protection).
2. **Packaged default template** (`~~/.mpvhub/templates/<ns>__<slug>/script-opts/*.conf`).
3. **Non-executing static scan** of `read_options` default tables in `.lua` / `.js` / `.mjs` scripts.
4. **Live on-disk values** (`~~/script-opts/<name>.conf`), preserving all user customizations.

---

## 6. Automated Capability Scanning (`capabilities`), `provenance` & `mpvhub-regtool`

### 6.1 Five Objective Capabilities & `CapabilitiesSubset` Gate

`mpvhub-regtool scan` and client-side `installer.go` run the exact same `pkg/registry/scanner.go` (covering ELF/Mach-O/PE magic headers, native library extensions, shell/shebang scripts, and string-/comment-aware `.lua`/`.js`/`.mjs`/`.py`/shell scanning):

| Capability | Objective Detection Criteria |
| :--- | :--- |
| `native-binary` | ELF / Mach-O / true PE (`e_lfanew` -> `PE\0\0`) binaries, `.so`/`.dylib`/`.dll` libraries, or FFI/shared-lib loading (`ffi.load`, `ffi.cdef`, `package.loadlib`, `ctypes.CDLL`/`WinDLL`/`OleDLL`) |
| `subprocess` | External process spawning (`os.execute`, `io.popen`, `mp` `subprocess`/`run`, Python `subprocess`/`os.system`/`os.popen`, JS `child_process`) or bundled shell/shebang scripts (`.sh`, `.ps1`, `.bat`, `.cmd`, `#!`) |
| `network` | Real outbound network clients (`curl`, `wget`, `Invoke-WebRequest`, Lua `socket`/`ssl.https`, JS `fetch`/`XMLHttpRequest`, Python `urllib.request`/`http.client`/`requests`/`httpx`/`aiohttp`/`socket.create_connection`). **Local loopback `ext-v1` HTTP servers are not flagged.** |
| `fs-write` | File mutation or deletion (`io.open` write/append/read-write modes, `os.remove`/`rename`, `mp.utils.write_file`, Python write `open`/`.write_text`/`.write_bytes`/`os.remove`/`os.replace`/`os.makedirs`/`shutil`) |
| `dynamic-code` | Runtime code evaluation/loading (`load`, `loadstring`, `dofile`, `loadfile`, `eval`, `new Function`, `exec`, `__import__`, `importlib`) |

- Additionally, `scanner.go` emits non-fatal `warnings` (such as `direct-vf-af-set` when a script calls `mp.set_property("vf"/"af", ...)` instead of named `@<ns>_<slug>` filters).
- **Install-time verification**: `installer.go` enforces `CapabilitiesSubset(scanned, index.capabilities)` and hard-rejects any archive exhibiting undeclared capabilities.
- **CI `provenance`**: Registry builds automatically record `{ sourceRepo, sourceCommit, sourceTag?, builtBy, attestationUrl? }` in `index.v1.json`. Clients reject any `formatVersion > 1` with an upgrade prompt.

### 6.2 `mpvhub-regtool` Toolchain Reference

```bash
# 1. Generate an Ed25519 signing keypair (private key written with 0600)
mpvhub-regtool keygen --key-id tap-2026 --out-dir ./keys

# 2. Strictly validate a manifest or package directory (layout allowlist + L1 preview + 5-capability scan)
mpvhub-regtool lint --draft [--prefix=scripts] [--exclude="tests/*"] <manifest.yaml|manifest.json|pkg-dir>

# 3. Run standalone machine-readable capability scan on a directory or archive (.tar.gz / .tgz / .zip)
mpvhub-regtool scan [--prefix=scripts] [--exclude="tests/*"] <pkg-dir|archive.tar.gz|archive.zip>

# 4. Build a byte-for-byte reproducible .tar.gz archive + emit artifact JSON snippet
#    (honors .mpvhubignore and excludes .git, manifest.*, __pycache__, *.pyc by default)
mpvhub-regtool pack --src <dir> --out <pkg.tar.gz> [--prefix=scripts] [--os=any] [--arch=any] [--exclude=...] > pack.json

# 5. Test locally in a real mpv config directory (re-scans capabilities; marks as local-dev)
mpvhub install --local [--artifact-meta pack.json] <manifest.yaml> <pkg.tar.gz>

# 6. Build and sign index.v1.json.gz + index.v1.sig.json (formatVersion: 1; repeatable --key for rotation)
mpvhub-regtool build-index --input raw-index.json --out-dir ./dist/v1 --serial 1 --ttl-days 90 --key tap-2026:./keys/tap-2026.key.hex

# 7. Verify signed index offline (with monotonic --min-serial anti-rollback check)
mpvhub-regtool verify --dir ./dist/v1 --min-serial 1 --pubkey ./keys/tap-2026.pub.json
```
