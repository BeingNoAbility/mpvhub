English | [简体中文](release-runbook.zh-CN.md)

# Dual-Repo Release Runbook (`mpvhub` + `mpvhub-registry`)

This runbook defines the authoritative, zero-drift release workflow across both repositories:
- **Client & First-Party Plugins**: `BeingNoAbility/mpvhub`
- **Signed Registry, Community Packages & Storefront**: `BeingNoAbility/mpvhub-registry`

---

## 1. Exact 3-Path Version Bump Rule (Official Plugins)

Whenever **any** first-party plugin source changes before cutting a new release tag (`vX.Y.Z` > `v1.3.0`), bump `version:` identically across **ALL THREE** files (**never** create a `<new-ver>` subdirectory — manifests always live directly under `<ns>/<name>/manifest.yaml`):

1. `mpvhub/plugins/<name>/manifest.yaml`
2. `mpvhub/registry/packages/<ns>/<name>/manifest.yaml`
3. `mpvhub-registry/packages/<ns>/<name>/manifest.yaml`

*(For `mpvhub/*` plugins, `<ns>` is `mpvhub`; for `uvu/uvu-anime`, `<ns>/<name>` is `uvu/uvu-anime` and the plugin source directory is `mpvhub/plugins/uvu-anime/`.)*

Also verify dual-repo parity for shared metadata whenever recipes, manifests, or validator logic change:
- **Offline preview metadata**: `mpvhub/pkg/registry/builtin.go`
- **Starter Recipes (100% byte parity)**: `mpvhub/registry/recipes/*.yaml` <-> `mpvhub-registry/recipes/*.yaml`
- **Index compiler & 3-OS hotkey gate (100% byte parity)**: `mpvhub/registry/scripts/build-index.py` <-> `mpvhub-registry/scripts/build-index.py`

> **Why version bumps are deferred until release time**: `mpvhub-registry/scripts/merge-index.py` fails fast if a first-party `packages/<ns>/<name>/manifest.yaml` version differs from the published release tarball's `index.v1.json.gz` version (`ERROR: version drift for first-party ...`). Keep manifest versions aligned with the currently published release until cutting the new release tag.

---

## 2. Mandatory 4-Step Rollout When `scanner.go` Rules Tighten

Because `pkg/registry/installer.go` enforces `CapabilitiesSubset` on install (rejecting any archive where the client's local `scanner.go` finds a capability absent from the signed index's `capabilities[]`), **never** ship a client binary with stricter `scanner.go` rules before updating the published `mpvhub-registry` index:

1. **Audit all 32 published packages (12 first-party + 20 community)** with freshly built `mpvhub-regtool`:
   - Build `mpvhub-regtool` from the candidate commit (`go build -o mpvhub-regtool ./cmd/mpvhub-regtool`).
   - Run `mpvhub-regtool scan` across all 12 first-party plugins and verify community builds via `mpvhub-registry/scripts/build-community.py --regtool ...` and `merge-index.py --regtool ...` to confirm every newly detected capability is expected and non-regressive.
2. **Merge `scanner.go` + `merge-index.py` updates**:
   - Merge the `pkg/registry/scanner.go` changes to `BeingNoAbility/mpvhub` `main`.
   - Ensure `mpvhub-registry/scripts/merge-index.py` re-scans and unions first-party tarballs via `--regtool` (already passed by `publish-registry.yml`).
3. **Publish `mpvhub-registry` index FIRST**:
   - Trigger `BeingNoAbility/mpvhub-registry` workflow `publish-registry.yml` (`workflow_dispatch` with `mpvhub_ref=main`, or push to `mpvhub-registry` `main`).
   - This publishes a newly signed `index.v1.json.gz` containing the **superset** `capabilities[]`. It is 100% backward-compatible with older clients (e.g., `v1.3.0`) because `oldClientScan <= newIndexCapabilities` (subset invariant).
4. **Cut & tag the new `mpvhub` client release (`vX.Y.Z`)**:
   - Only after the updated signed registry index is live on `gh-pages` and `registry-blobs-v1`, push the new `mpvhub` git tag `vX.Y.Z`.

---

## 3. Pre-Release Validation Checklist (Both Repos)

Run these checks locally (and confirm CI green) before tagging:

```bash
# 1. Lint & pack/scan checks with mpvhub-regtool
go build -o /tmp/mpvhub-regtool ./cmd/mpvhub-regtool
/tmp/mpvhub-regtool lint --draft plugins/<name>/manifest.yaml
/tmp/mpvhub-regtool pack --src plugins/<name> --out /tmp/<name>.tar.gz
/tmp/mpvhub-regtool scan /tmp/<name>.tar.gz

# 2. Validate manifests, recipes & 3-OS dual-track zero-hotkey-conflict gate (incl. uvu/uvu-anime)
#    In BeingNoAbility/mpvhub:
python3 registry/scripts/build-index.py --registry-dir registry --validate-schema --draft --out /tmp/mpvhub-raw-index.json
#    In BeingNoAbility/mpvhub-registry:
python3 scripts/build-index.py --registry-dir . --validate-schema --draft --out /tmp/mpvhub-registry-raw-index.json

# 3. Verify recipe & build-index parity between both repos
diff -ru ../mpvhub/registry/recipes recipes
diff -u  ../mpvhub/registry/scripts/build-index.py scripts/build-index.py

# 4. Core Go + WebUI build & tests (in BeingNoAbility/mpvhub)
npm --prefix webui run typecheck
npm --prefix webui run test
npm --prefix webui run build
go vet -tags embed_webui ./...
go test -count=1 -tags embed_webui ./...
```

---

## 4. Tagging, Automated Dispatch & Publishing Flow

1. **Sync `mpvhub-registry` `main` first (if manifest versions or recipes changed for this release)** OR stage the PR ready to merge right alongside the release tag.
   - Note: Pushing a new first-party version to `mpvhub-registry` `main` *before* `BeingNoAbility/mpvhub` publishes that tag will trigger `merge-index.py` version-drift fail-fast until `vX.Y.Z` is published. The cleanest order for a normal plugin version bump is:
     1. Merge & push the `mpvhub` code + bumped manifests, and push tag `vX.Y.Z`.
     2. Wait for `mpvhub/.github/workflows/release.yml` to publish the GitHub Release assets (`vX.Y.Z`).
     3. Merge the matching manifest version bump + recipe sync to `mpvhub-registry` `main` (which runs `publish-registry.yml` automatically, or re-run `publish-registry.yml`).
   - When `mpvhub-registry` manifests already match `vX.Y.Z` (e.g., client-only release with unchanged plugin versions), `release.yml`'s automatic `repository_dispatch` completes the entire dual-repo publish hands-free.
2. **Push release tag on `BeingNoAbility/mpvhub`**:
   ```bash
   git tag -a vX.Y.Z -m "Release vX.Y.Z"
   git push origin vX.Y.Z
   ```
3. **What `mpvhub/.github/workflows/release.yml` does automatically**:
   - Runs `build-index.py --validate-schema --draft`, `go vet`, unit/security/purity tests, and WebUI build.
   - Cross-compiles `mpvhub` (6 targets), Windows `mpvhub.com` (`-tags "cui_shim embed_webui"`), `mpvhub-regtool`, and native Go first-party plugins (`uvu-anime`, `mpvhub-bookmarks`).
   - Packs deterministic `.tar.gz` archives for all 12 first-party plugins via `mpvhub-regtool pack`.
   - Computes monotonic `serial` (`> previous release serial`), signs `index.v1.json.gz` + `index.v1.sig.json` (`90d` TTL), and verifies them with `mpvhub-regtool verify`.
   - Publishes GitHub Release `vX.Y.Z` with `SHA256SUMS.txt`.
   - Dispatches `repository_dispatch` event `first-party-release` with `client_payload.tag=vX.Y.Z` to `BeingNoAbility/mpvhub-registry`.
4. **What `mpvhub-registry/.github/workflows/publish-registry.yml` does automatically**:
   - Compiles `mpvhub-regtool` from `BeingNoAbility/mpvhub` (`main` by default, or `inputs.mpvhub_ref`).
   - Builds & SHA-256 verifies all 20 pinned community packages (`build-community.py`).
   - Honors `github.event.client_payload.tag` (strict semver regex check, avoiding GitHub API latest-release race) when triggered via `repository_dispatch`, falling back to `gh release view` on manual/push/cron runs.
   - Computes a strictly monotonic `serial = max(gh-pages, registry-blobs-v1, mpvhub-release, MPVHUB_REGISTRY_SERIAL) + 1`.
   - Runs `scripts/merge-index.py --regtool /tmp/mpvhub-regtool --require-all-recipes` (fail-fast on version drift, re-scans & unions first-party tarballs, mirrors lightweight `<= 2 MiB` pure Lua/GLSL `any/any` blobs to `v1/blobs/`, verifies all 7 starter recipes across all 6 OS/Arch targets).
   - Signs `v1/index.v1.json.gz` + `v1/index.v1.sig.json` (`90d` TTL) via `mpvhub-regtool build-index` and verifies via `mpvhub-regtool verify`.
   - Generates static storefront (`generate-site.py`), updates rolling release `registry-blobs-v1` + `SHA256SUMS.txt`, deploys `gh-pages`.
   - Triggers **non-fatal best-effort jsDelivr edge cache purge** for:
     - `https://purge.jsdelivr.net/gh/BeingNoAbility/mpvhub-registry@gh-pages/v1/index.v1.json.gz`
     - `https://purge.jsdelivr.net/gh/BeingNoAbility/mpvhub-registry@gh-pages/v1/index.v1.sig.json`
     - `https://purge.jsdelivr.net/gh/BeingNoAbility/mpvhub-registry@gh-pages/v1/catalog.json`
   - Optionally mirrors `index.v1.json.gz` + `index.v1.sig.json` to `BeingNoAbility/mpvhub@vX.Y.Z` for legacy `v1.0.0` clients when `MPVHUB_RELEASE_SYNC_TOKEN` is configured.

---

## 5. Post-Release Verification & Anti-Freeze Notes

1. **Verify live signed index & monotonic `serial`**:
   ```bash
   curl -fsSL https://beingnoability.github.io/mpvhub-registry/v1/index.v1.sig.json
   ```
   Confirm `serial` incremented monotonically, `keyId` matches `official-2026`, and `expiresAt` is ~90 days in the future.
2. **Verify cache-free fallback & CDN consistency**:
   - Primary endpoint (`GitHub Pages`) and fallback mirror (`https://github.com/BeingNoAbility/mpvhub-registry/releases/download/registry-blobs-v1/index.v1.sig.json`) update immediately with zero CDN staleness.
   - If jsDelivr still serves an older `serial` after purge, re-hit the three `https://purge.jsdelivr.net/gh/...` URLs; `mpvhub` clients reject rollback automatically via local `maxSerial` and fall through to healthy mirrors.
3. **Anti-Freeze Maintenance**:
   - `publish-registry.yml` runs on a monthly cron (`0 4 1 * *`) to re-sign the index well before the 90-day `expiresAt` anti-freeze window expires.
4. **Emergency Bypass (Last Resort Only)**:
   - Only if an urgent registry rebuild must run while a first-party tag is intentionally mid-flight, `merge-index.py` supports `--allow-first-party-version-skew` (never enable by default in CI).
