[English](release-runbook.md) | 简体中文

# 双仓库发版操作手册（`mpvhub` + `mpvhub-registry`）

本手册定义横跨两个仓库的权威、零漂移发版流程：
- **客户端与第一方插件**：`BeingNoAbility/mpvhub`
- **签名注册表、社区包与在线商店**：`BeingNoAbility/mpvhub-registry`

---

## 1. 官方插件 3 路径同步升版铁律

在切新版本 Tag（`vX.Y.Z` > `v1.3.0`）前，只要**任意**第一方插件源码发生变更，必须同步将以下**全部三处**文件中的 `version:` 改为完全一致的新版本号（**严禁**新建 `<new-ver>` 子目录——清单始终直接位于 `<ns>/<name>/manifest.yaml`）：

1. `mpvhub/plugins/<name>/manifest.yaml`
2. `mpvhub/registry/packages/<ns>/<name>/manifest.yaml`
3. `mpvhub-registry/packages/<ns>/<name>/manifest.yaml`

*（`mpvhub/*` 插件的 `<ns>` 为 `mpvhub`；`uvu/uvu-anime` 的 `<ns>/<name>` 为 `uvu/uvu-anime`，源码目录为 `mpvhub/plugins/uvu-anime/`。）*

若配方、清单或校验逻辑发生变化，还须确认以下共享元数据的双仓库一致性：
- **离线预览元数据**：`mpvhub/pkg/registry/builtin.go`
- **开箱配方（100% 字节一致）**：`mpvhub/registry/recipes/*.yaml` <-> `mpvhub-registry/recipes/*.yaml`
- **索引编译器与三平台热键门禁（100% 字节一致）**：`mpvhub/registry/scripts/build-index.py` <-> `mpvhub-registry/scripts/build-index.py`

> **为何推迟至发版时刻再升级版本号**：如果第一方 `packages/<ns>/<name>/manifest.yaml` 的版本与已发布 Release 压缩包内 `index.v1.json.gz` 的版本不一致，`mpvhub-registry/scripts/merge-index.py` 会立即快速失败（`ERROR: version drift for first-party ...`）。因此在真正切新 Release Tag 之前，应保持清单版本与当前线上发行版一致。

---

## 2. 收紧 `scanner.go` 规则时的强制 4 步发布顺序

由于 `pkg/registry/installer.go` 在安装期强制执行 `CapabilitiesSubset`（若客户端本地 `scanner.go` 扫描出签名索引 `capabilities[]` 中未声明的能力即直接拒装），**切勿**在更新线上 `mpvhub-registry` 索引之前先发布带更严格扫描规则的客户端：

1. **使用新编译的 `mpvhub-regtool` 全量审计全部 32 个已发布包（12 个第一方 + 20 个社区包）**：
   - 从候选提交编译 `mpvhub-regtool`（`go build -o mpvhub-regtool ./cmd/mpvhub-regtool`）。
   - 对全部 12 个第一方插件运行 `mpvhub-regtool scan`，并通过 `mpvhub-registry/scripts/build-community.py --regtool ...` 与 `merge-index.py --regtool ...` 验证社区包构建，确认每项新增能力均符合预期且无误报回归。
2. **合并 `scanner.go` 与 `merge-index.py` 更新**：
   - 将 `pkg/registry/scanner.go` 改动合并至 `BeingNoAbility/mpvhub` `main`。
   - 确认 `mpvhub-registry/scripts/merge-index.py` 通过 `--regtool` 重新扫描并对第一方产物能力取并集（`publish-registry.yml` 已默认传入）。
3. **优先发布新版 `mpvhub-registry` 索引**：
   - 触发 `BeingNoAbility/mpvhub-registry` 工作流 `publish-registry.yml`（可手动 `workflow_dispatch` 指定 `mpvhub_ref=main`，或推送至 `mpvhub-registry` `main`）。
   - 该步骤发布的签名 `index.v1.json.gz` 包含能力**超集** `capabilities[]`，对旧版客户端（如 `v1.3.0`）100% 向下兼容（因为满足 `oldClientScan <= newIndexCapabilities` 子集不变量）。
4. **最后再切并推送新版 `mpvhub` 客户端 Tag（`vX.Y.Z`）**：
   - 仅当更新后的签名索引已在 `gh-pages` 与 `registry-blobs-v1` 生效后，才推送 `mpvhub` 的新 Git Tag `vX.Y.Z`。

---

## 3. 发版前本地校验清单（双仓库）

打 Tag 前请在本地跑通以下校验（并确认 CI 全绿）：

```bash
# 1. 使用 mpvhub-regtool 执行清单 lint、打包与能力扫描
go build -o /tmp/mpvhub-regtool ./cmd/mpvhub-regtool
/tmp/mpvhub-regtool lint --draft plugins/<name>/manifest.yaml
/tmp/mpvhub-regtool pack --src plugins/<name> --out /tmp/<name>.tar.gz
/tmp/mpvhub-regtool scan /tmp/<name>.tar.gz

# 2. 校验清单、配方与三平台双轨零热键冲突门禁（含 uvu/uvu-anime）
#    在 BeingNoAbility/mpvhub 中：
python3 registry/scripts/build-index.py --registry-dir registry --validate-schema --draft --out /tmp/mpvhub-raw-index.json
#    在 BeingNoAbility/mpvhub-registry 中：
python3 scripts/build-index.py --registry-dir . --validate-schema --draft --out /tmp/mpvhub-registry-raw-index.json

# 3. 核对双仓库 recipes 与 build-index.py 字节一致
diff -ru ../mpvhub/registry/recipes recipes
diff -u  ../mpvhub/registry/scripts/build-index.py scripts/build-index.py

# 4. 核心 Go 与 WebUI 构建及测试（在 BeingNoAbility/mpvhub 中）
npm --prefix webui run typecheck
npm --prefix webui run test
npm --prefix webui run build
go vet -tags embed_webui ./...
go test -count=1 -tags embed_webui ./...
```

---

## 4. 打 Tag、自动联动派发与发布流程

1. **协调 `mpvhub-registry` `main` 同步顺序**（若本次发版涉及插件版本号或配方变更）：
   - 注意：若在 `BeingNoAbility/mpvhub` 尚未发布 `vX.Y.Z` Tag 之前就把第一方新版本推到 `mpvhub-registry` `main`，会触发 `merge-index.py` 版本漂移保护失败。涉及插件升版时最干净的顺序为：
     1. 合并并推送 `mpvhub` 代码与已升版的清单，推送 Tag `vX.Y.Z`。
     2. 等待 `mpvhub/.github/workflows/release.yml` 完成 GitHub Release 产物发布（`vX.Y.Z`）。
     3. 将匹配的清单升版与配方同步合并到 `mpvhub-registry` `main`（自动触发 `publish-registry.yml`，或手动重跑 `publish-registry.yml`）。
   - 若 `mpvhub-registry` 清单版本已与 `vX.Y.Z` 一致（例如仅客户端更新、插件版本未变），`release.yml` 自动发出的 `repository_dispatch` 即可无人值守完成整套双仓库发布。
2. **在 `BeingNoAbility/mpvhub` 推送发版 Tag**：
   ```bash
   git tag -a vX.Y.Z -m "Release vX.Y.Z"
   git push origin vX.Y.Z
   ```
3. **`mpvhub/.github/workflows/release.yml` 自动执行步骤**：
   - 运行 `build-index.py --validate-schema --draft`、`go vet`、单元测试/安全测试/纯净度测试及 WebUI 构建。
   - 交叉编译 6 目标平台 `mpvhub`、Windows `mpvhub.com`（`-tags "cui_shim embed_webui"`）、`mpvhub-regtool` 以及 Go 原生第一方插件（`uvu-anime`、`mpvhub-bookmarks`）。
   - 使用 `mpvhub-regtool pack` 为全部 12 个第一方插件构建确定性 `.tar.gz` 归档。
   - 计算严格单调递增 `serial`（`> 上一 Release serial`），签发 `index.v1.json.gz` 与 `index.v1.sig.json`（`90d` TTL）并调用 `mpvhub-regtool verify` 验签。
   - 发布 GitHub Release `vX.Y.Z` 及 `SHA256SUMS.txt`。
   - 向 `BeingNoAbility/mpvhub-registry` 派发 `repository_dispatch` 事件 `first-party-release`（携带 `client_payload.tag=vX.Y.Z`）。
4. **`mpvhub-registry/.github/workflows/publish-registry.yml` 自动执行步骤**：
   - 从 `BeingNoAbility/mpvhub`（默认 `main`，或 `inputs.mpvhub_ref`）编译 `mpvhub-regtool`。
   - 构建并 SHA-256 校验全部 20 个锁定的社区包（`build-community.py`）。
   - 通过 `repository_dispatch` 触发时优先采用 `github.event.client_payload.tag`（经严格 SemVer 正则校验，避免 GitHub API latest-release 竞态），手动/push/定时任务触发时回退至 `gh release view`。
   - 计算严格单调递增的 `serial = max(gh-pages, registry-blobs-v1, mpvhub-release, MPVHUB_REGISTRY_SERIAL) + 1`。
   - 运行 `scripts/merge-index.py --regtool /tmp/mpvhub-regtool --require-all-recipes`（版本漂移快速失败、复扫并合并第一方产物能力、将 `<= 2 MiB` 的纯 Lua/GLSL `any/any` 包镜像至 `v1/blobs/`、在全部 6 个 OS/Arch 目标下校验全部 7 套开箱配方）。
   - 通过 `mpvhub-regtool build-index` 签发 `v1/index.v1.json.gz` 与 `v1/index.v1.sig.json`（`90d` TTL），并通过 `mpvhub-regtool verify` 校验。
   - 生成静态商店页面（`generate-site.py`），更新滚动 Release `registry-blobs-v1` 及 `SHA256SUMS.txt`，部署 `gh-pages`。
   - 对以下 3 个 jsDelivr 边缘缓存地址触发**非致命尽力清理（purge）**：
     - `https://purge.jsdelivr.net/gh/BeingNoAbility/mpvhub-registry@gh-pages/v1/index.v1.json.gz`
     - `https://purge.jsdelivr.net/gh/BeingNoAbility/mpvhub-registry@gh-pages/v1/index.v1.sig.json`
     - `https://purge.jsdelivr.net/gh/BeingNoAbility/mpvhub-registry@gh-pages/v1/catalog.json`
   - 若配置了 `MPVHUB_RELEASE_SYNC_TOKEN`，可选将 `index.v1.json.gz` 与 `index.v1.sig.json` 同步镜像到 `BeingNoAbility/mpvhub@vX.Y.Z` 以兼容早期 `v1.0.0` 客户端。

---

## 5. 发版后验证与防冻结维护说明

1. **验证线上签名索引与单调 `serial`**：
   ```bash
   curl -fsSL https://beingnoability.github.io/mpvhub-registry/v1/index.v1.sig.json
   ```
   确认 `serial` 单调递增、`keyId` 为 `official-2026`，且 `expiresAt` 位于约 90 天之后。
2. **验证无缓存回退镜像与 CDN 一致性**：
   - 主源（`GitHub Pages`）与回退镜像（`https://github.com/BeingNoAbility/mpvhub-registry/releases/download/registry-blobs-v1/index.v1.sig.json`）实时生效，无 CDN 缓存陈旧问题。
   - 若 purge 后 jsDelivr 仍短暂返回旧 `serial`，可再次请求上述 3 个 `https://purge.jsdelivr.net/gh/...` 地址；`mpvhub` 客户端会依据本地 `maxSerial` 自动拒绝回滚并切换至健康镜像。
3. **防冻结续签维护**：
   - `publish-registry.yml` 配有每月定时任务（`0 4 1 * *`），会在 90 天 `expiresAt` 防冻结窗口到期前自动重新签发索引。
4. **紧急旁路（仅限最后手段）**：
   - 仅当第一方 Tag 有意处于发布中途且必须紧急重建注册表时，`merge-index.py` 提供 `--allow-first-party-version-skew` 参数（严禁在默认 CI 中启用）。
