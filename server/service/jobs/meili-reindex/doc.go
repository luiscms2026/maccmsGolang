// Package meilireindex implements the D04 `meili:reindex` command (v11
// app/common/command/MeiliReindex.php): clear the active content index and
// re-ingest the seven content modules (vod/art/topic/actor/role/website/manga)
// in visible-row batches (`status=1 AND recycled_at IS NULL`), sharing the same
// reindex core as the HTTP `POST /admin/meili/reindex` endpoint.
//
// The package is a thin command wrapper over two already-delivered meiliadmin
// building blocks and does NOT re-create a second reindex loop:
//
//   - meiliadmin.ReindexService — the full reindex (ensure index → push
//     settings → deleteAllDocuments → iterate the seven modules in batches,
//     mapping rows via MeiliDocumentMapper and pushing with
//     addOrUpdateDocuments). Init failures abort; a per-module push failure
//     marks that module failed and continues (v11 MeiliReindexService::run).
//   - meiliadmin.MeiliOperationLock — the Valkey `SET NX EX` lock with a random
//     token released by a Lua compare-and-delete (TTL 600s). It serializes the
//     three "clear + rebuild the same active index" entry points (HTTP reindex,
//     HTTP clear, CLI meili:reindex).
//
// The command adds the CLI-specific semantics on top: `--batch-size` validation
// (integer in [1, 5000]), lock acquisition (contention → fail-closed), and the
// v11 exit-code mapping (0 complete / 1 invalid arg, lock contention or init
// failure / 130 interrupted). It is fail-closed throughout: it never reports
// success when the index was not actually rebuilt (unreachable Meili, contended
// lock, invalid batch size, missing reindex wiring all return a non-nil error).
//
// Wiring the production Meili client, the seven content-table row source, the
// real Valkey lock store and the command dispatch (schedule/CLI registry) is
// the integrator's job — this package is a component, not the whole site.
package meilireindex
