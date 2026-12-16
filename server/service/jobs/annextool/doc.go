// Package annextool implements the D16 attachment-ledger tools slice: the
// one-level directory browser (AnnexBrowseService), the batch delete and the
// three ledger tools verify/init/scan (AnnexToolService), and the remote-image
// localizer (LocalizeService). It mirrors v11 app/common/service/upload/
// AnnexBrowseService.php / AnnexToolService.php and
// app/common/service/image/ImageLocalizeService.php, reusing the annex
// package's Store/ObjectStore/Service contracts (server/service/jobs/annex).
//
// The package is self-contained and side-effect free: persistence (the annex
// ledger, the annex_tool_task/_row/_execution and image_localize_task tables,
// and the content tables) and object storage (the isolated RustFS bucket) are
// expressed through small injected interfaces, so the later GORM/S3 adapters
// wire the real tables/bucket without this package changing. Tests run against
// in-memory implementations with synthetic data only; no database, network,
// bucket or real data is involved.
//
// Semantics mirrored from v11:
//
//   - browse: one-level directory listing under upload/ and uploads/ only,
//     capped by maxEntries with a truncated flag, .htm/.html hidden, files
//     annotated with their annex ledger id.
//   - batch delete: whole-batch reference guard — unless force, if any row
//     has a real reference (mid set and not LegacyUpload=37) the entire batch
//     is refused (annex_in_use) and nothing is deleted; once the guard passes
//     each row is deleted object-then-row (v11 deleteRow ordering).
//   - verify/init/scan: a preview (read-only — it writes only its own
//     task/row rows, never the annex/content/storage) followed by a
//     fingerprint-guarded execute that streams candidate rows by id cursor in
//     chunks and re-checks each row before mutating, so a race between preview
//     and execute skips safely.
//   - localize: fetch a remote image through a guarded fetcher, write it into
//     the annex ledger via annex.Service.Create, then conditionally switch the
//     content field from the remote URL to the local path (only when the field
//     still holds the original URL); a fetch failure writes nothing.
//
// Persistence notes for the production adapters (out of this package's write
// scope): annex.hash carries a unique index (uk_hash) and v11 stores NULL for
// init/scan back-filled rows; the annex.Record.Hash field is a plain string,
// so the GORM adapter must map the empty string to SQL NULL when persisting
// (and back to "" on read), otherwise a second back-fill of the same content
// collides on uk_hash.
package annextool
