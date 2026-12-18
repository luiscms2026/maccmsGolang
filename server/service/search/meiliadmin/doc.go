// Package meiliadmin implements the D04 Meili backend-ops slice: the admin
// status/selfcheck/setup/reindex/clear/orphan-indexes operations and the
// cross-process MeiliOperationLock, mirroring the v11
// app/common/service/search/ family:
//
//   - MeiliAdminService (MeiliAdminService.php:76/161/223/339/357) — status,
//     selfcheck, setup, reindex, clear, listOrphanIndexes and
//     deleteOrphanIndexes.
//   - MeiliOperationLock (MeiliOperationLock.php) — a Valkey `SET NX EX` lock
//     with a random token released by a Lua compare-and-delete, TTL 600s. It
//     serializes the three "clear + rebuild the same active index" entry points
//     (HTTP reindex, HTTP clear, CLI meili:reindex). A contended acquire maps
//     to 409 meili_operation_in_progress; a reachable-Meili write that fails
//     maps to 503 meili_unreachable with a fixed localised message that never
//     echoes the configured host/port.
//   - MeiliReindexService (MeiliReindexService.php) — the full reindex: ensure
//     index → push settings → deleteAllDocuments → iterate the seven modules in
//     batches, mapping rows via MeiliDocumentMapper and pushing with
//     addOrUpdateDocuments. A per-module push failure marks that module failed
//     and continues; init failures abort.
//   - MeiliOrphanIndexService (MeiliOrphanIndexService.php) — detects and
//     deletes indices in the site's own naming family
//     `{index_prefix}_content_*` that are not the current active index. It
//     never deletes the active index and re-validates every uid the caller
//     claims is an orphan.
//
// The package is a self-contained component: it expresses persistence through
// narrow boundaries (Client for the Meili transport, ContentSource for the
// content-table row enumeration, LockStore for Valkey) plus the reused
// meilisync naming/mapper/settings building blocks. Tests run against an
// in-memory Meili stand-in and lock store; no real Meili/Valkey/MySQL/network
// is touched. Wiring the production HTTP client, the seven content-table row
// adapter and the real Valkey client (plus the HTTP route/权限 layer) is the
// integrator's job — this package is a component, not the whole site (R07 did
// not wire meiliadmin).
package meiliadmin
