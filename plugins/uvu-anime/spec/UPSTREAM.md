# Upstream Provenance, Pull-Based Sync Guide & Gateway Fair-Use Note

## 1. Origin Snapshot
- **Upstream Repository**: `https://github.com/BeingNoAbility/UvU-Player`
- **Exported Commit**: `8b64dc5` (tagged `archive/desktop-mpv-final` on `UvU-Player`)
- **Governance Model**: **One-way, pull-based maintenance**. `UvU-Player` no longer maintains desktop `mpv` plugins or enforces cross-platform Go parity in its CI. This repository owns all desktop `mpv` plugins independently and selectively pulls upstream improvements whenever they are worth porting.

---

## 2. Upstream Kotlin → Desktop Go Module Map

When inspecting `UvU-Player` releases or commits (look for `feat(anime):`, `fix(anime):`, `spec/fixtures/`, or new plugin modules), use this 1:1 map:

| Capability | Golden Fixture (`spec/fixtures/`) | `UvU-Player` Upstream Reference | This Repo (`daemon/`) |
|---|---|---|---|
| Episode / Season / `SxxExx` / Special / `.5` extraction | `episode_extract.json` | `plugin-anime-core/.../domain/EpisodeNumberExtractor.kt` | `daemon/extract/extract.go` |
| Structured media identity signals (hierarchy, season, Part/Cour, CJK fold) | `media_identity_signals.json` | `plugin-anime-core/.../domain/MediaIdentitySignals.kt` | `daemon/extract/signals.go`, `cjk_fold_table.go` |
| Dandanplay v2 `X-Signature` + 16 MiB prefix MD5 | `dandanplay_signature.json` | `plugin-anime-core/.../danmaku/source/DandanplaySignature.kt` | `daemon/dandan/signature.go`, `hash.go` |
| Bilibili XML danmaku parser | `bili_xml.json` | `plugin-anime-core/.../danmaku/source/BiliXmlParser.kt` | `daemon/dandan/bili_xml.go` |
| Danmaku filter & 5s anchored duplicate merge | `danmaku_preprocess.json` | `plugin-anime-core/.../danmaku/render/DanmakuPreprocessor.kt` | `daemon/danmaku/preprocess.go` |
| Scroll & fixed lane allocation + overtake guard | `danmaku_layout.json` | `plugin-anime-core/.../danmaku/render/DanmakuLayout.kt` | `daemon/danmaku/layout.go` |
| Anime disambiguation & episode matching | `danmaku_match_rules.json` | `plugin-anime-core/.../danmaku/source/DanmakuMatcher.kt` | `daemon/match/matcher.go` |
| Standalone Bangumi attribution & sequel graph | `bangumi_attribution.json` | `plugin-anime-core/.../bangumi/StandaloneBangumiAttributionResolver.kt` | `daemon/bangumi/association.go`, `resolver.go` |
| BBCode AST + safe URL/emoji/spoiler parser | `bbcode_parse.json` | `plugin-anime-core/.../bangumi/comment/BangumiBbCodeParser.kt` | `daemon/bangumi/bbcode.go` |
| Canonical settings defaults & bounds | `spec/schemas/settings.schema.json` | `plugin-anime/.../plugin/AnimePluginSettings.kt` | `daemon/config/config.go` |

### Recommended Pull-Sync Workflow
1. Check `UvU-Player` GitHub Releases or run against a local clone of `UvU-Player`:
   ```bash
   git log <last-synced-sha>..origin/main --oneline -- spec/fixtures/ plugin-anime-core/
   ```
2. Copy any updated `spec/fixtures/*.json` into this repo's `spec/fixtures/`.
3. Run `cd daemon && go test -count=1 -race ./...` to immediately highlight any new test expectations, port the Go logic cleanly, and update the synced commit SHA above.

---

## 3. Authorized Shared Gateway Fair-Use & Rotation Note (Option A)

During handoff, `daemon/security/obfuscated.go` retains the authorized built-in `UnU-Gateway` configuration so existing desktop users transition smoothly without broken defaults. Please observe these fair-use invariants while sharing the gateway:

1. **Preserve Pacing & Circuit Breakers (`daemon/bangumi/gateway_gate.go`)**: Keep the `275ms` serial request pacing, instant HTTP 429 fast-fail (`Retry-After`), and dual 5-minute circuit breakers (`GATEWAY -> OFFICIAL` failover + `officialBridgeCooldownUntil`).
2. **Never Batch-Scrape**: Do not add background multi-folder / library-wide scraping loops against the shared gateway.
3. **Preserve Lazy Attribution (`daemon/app/media_pipeline.go`)**: Keep Bangumi attribution lazy when Danmaku already matched and the Comments HUD is closed.
4. **Easy Self-Hosted Rotation**: Users or downstream builds can rotate away from the shared gateway at any time via `bangumiGatewayUrl` / `bangumiGatewayApiKey` (`UVU_BANGUMI_GATEWAY_URL` / `UVU_BANGUMI_GATEWAY_API_KEY`) and `dandanplayProxyUrl` / `dandanplayProxyApiKey` (`UVU_DANDANPLAY_PROXY_URL` / `UVU_DANDANPLAY_PROXY_API_KEY`) without modifying code.
