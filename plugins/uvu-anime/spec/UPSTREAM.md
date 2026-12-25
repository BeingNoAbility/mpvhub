# Upstream Provenance & Pull-Based Sync Guide

## 1. Origin Snapshot
- **Upstream Repository**: `https://github.com/BeingNoAbility/UvU-Player`
- **Exported Commit**: `8b64dc5` (tagged `archive/desktop-mpv-final` on `UvU-Player`)
- **Governance Model**: **One-way, pull-based maintenance**. `UvU-Player` no longer maintains desktop `mpv` plugins or enforces cross-platform Go parity in its CI. This repository owns all desktop `mpv` plugins independently and selectively pulls upstream improvements whenever they are worth porting.

---

## 2. Upstream Kotlin → Desktop Go Module Map

When inspecting `UvU-Player` releases or commits (look for `feat(anime):`, `fix(anime):`, `spec/fixtures/`, or new plugin modules), use this 1:1 map:

| Capability | Golden Fixture (`spec/fixtures/`) | `UvU-Player` Upstream Reference | This Repo (`internal/`) |
|---|---|---|---|
| Episode / Season / `SxxExx` / Special / `.5` extraction | `episode_extract.json` | `plugin-anime-core/.../domain/EpisodeNumberExtractor.kt` | `internal/extract/extract.go` |
| Structured media identity signals (hierarchy, season, Part/Cour, CJK fold) | `media_identity_signals.json` | `plugin-anime-core/.../domain/MediaIdentitySignals.kt` | `internal/extract/signals.go`, `cjk_fold_table.go` |
| Dandanplay v2 `X-Signature` + 16 MiB prefix MD5 | `dandanplay_signature.json` | `plugin-anime-core/.../danmaku/source/DandanplaySignature.kt` | `internal/dandan/signature.go`, `hash.go` |
| Bilibili XML danmaku parser | `bili_xml.json` | `plugin-anime-core/.../danmaku/source/BiliXmlParser.kt` | `internal/dandan/bili_xml.go` |
| Danmaku filter & 5s anchored duplicate merge | `danmaku_preprocess.json` | `plugin-anime-core/.../danmaku/render/DanmakuPreprocessor.kt` | `internal/danmaku/preprocess.go` |
| Scroll & fixed lane allocation + overtake guard | `danmaku_layout.json` | `plugin-anime-core/.../danmaku/render/DanmakuLayout.kt` | `internal/danmaku/layout.go` |
| Anime disambiguation & episode matching | `danmaku_match_rules.json` | `plugin-anime-core/.../danmaku/source/DanmakuMatcher.kt` | `internal/match/matcher.go` |
| Standalone Bangumi attribution & sequel graph | `bangumi_attribution.json` | `plugin-anime-core/.../bangumi/StandaloneBangumiAttributionResolver.kt` | `internal/bangumi/association.go`, `resolver.go` |
| BBCode AST + safe URL/emoji/spoiler parser | `bbcode_parse.json` | `plugin-anime-core/.../bangumi/comment/BangumiBbCodeParser.kt` | `internal/bangumi/bbcode.go` |
| Canonical settings defaults & bounds | `spec/schemas/settings.schema.json` | `plugin-anime/.../plugin/AnimePluginSettings.kt` | `internal/config/config.go` |

### Recommended Pull-Sync Workflow
1. Check `UvU-Player` GitHub Releases or run against a local clone of `UvU-Player`:
   ```bash
   git log <last-synced-sha>..origin/main --oneline -- spec/fixtures/ plugin-anime-core/
   ```
2. Copy any updated `spec/fixtures/*.json` into this repo's `spec/fixtures/`.
3. Run `go test -count=1 -race ./plugins/uvu-anime/...` to immediately highlight any new test expectations, port the Go logic cleanly, and update the synced commit SHA above.

---

## 3. Data Sources, Pacing & Build-Time Official API Slots

The deprecated legacy third-party gateway has been completely removed:

1. **Direct Official Defaults**: Bangumi episode comments and reviews connect directly to official Bangumi endpoints (`OFFICIAL` preset) out of the box; local `.xml` danmaku sidecars work fully offline.
2. **Optional Build-Time Official API Slots (`internal/security/defaults.go`)**: Empty by default in source builds; release builds may inject approved official Dandanplay proxy or credential variables via `-ldflags` without modifying source code (built-in values are kept strictly in memory and never written to `script-opts/uvu_plugin.json`).
3. **Preserve Pacing & Circuit Breakers (`internal/bangumi/gateway_gate.go`)**: Keep the `275ms` serial request pacing, instant HTTP 429 fast-fail (`Retry-After`), lazy Bangumi attribution when danmaku already matched, and user-configurable self-hosted gateway/proxy rotation (`bangumiGatewayUrl`, `dandanplayProxyUrl`).
