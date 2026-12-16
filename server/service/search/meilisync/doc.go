// Package meilisync implements the D04 Meili sync slice: the incremental
// content→Meili document pipeline that runs after every content write
// (D02/03 bumpDomain, D10 collect callback), plus the shared building blocks
// the admin/reindex path (N047 meiliadmin) reuses — document mapping, index
// naming and index settings.
//
// It mirrors the v11 `app/common/service/search/` family:
//
//   - MeiliSyncService::syncMany (MeiliSyncService.php:64) — best-effort
//     incremental sync. It reads config.meili, and when enabled fetches the
//     affected rows from the master table, re-derives their visibility
//     (`status=1 AND recycled_at IS NULL`), upserts the visible ones and deletes
//     the rest. Every failure — config read, row fetch, document mapping, HTTP
//     add/delete — is caught inside, logged at error level and swallowed, so
//     SyncMany never returns an error and never panics. The caller's content
//     write transaction is already committed; a search-side failure must never
//     make it look half-failed.
//   - MeiliDocumentMapper (MeiliDocumentMapper.php:154) — maps one content row
//     into a Meili document: the seven-type envelope, per-type fields, the
//     simplified/traditional variants (issue #250) and the pinyin search fields
//     (issue #519).
//   - MeiliIndexNaming (MeiliIndexNaming.php:38) — the content index uid
//     `{index_prefix}content_{default_lang}` with lowercase cleaning and the
//     `meili.index_uid` override.
//   - MeiliIndexSettings (MeiliIndexSettings.php) — the searchable/filterable/
//     sortable/rankingRules/typoTolerance settings payload.
//
// The package is pure logic plus small boundaries (ConfigProvider, RowReader,
// Client, TaxonomyReader, PersonReader, VariantsFunc, PinyinFunc) and a Logger.
// Tests use in-memory fakes; no real Meili/MySQL/Valkey/network is touched.
// Wiring the production HTTP client, the seven content-table row adapter, the
// taxonomy/vod_person adapters and the real ChineseVariants/pinyin tables is
// the integrator's job — this package is a component, not the whole site.
package meilisync
