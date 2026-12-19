// Package pluginpruneversions implements the D07 plugin:prune-versions command
// body: it reclaims the object-storage history of market plugin packages,
// keeping the newest `plugin_market.storage_keep_versions` versions plus the
// currently running version (the `plugin.market_version` pointer, regardless of
// status 0/1/2), and removing upload-interrupted orphan file directories.
//
// v11 references: app/common/command/PluginPruneVersions.php,
// app/common/service/plugin/market/PluginVersionPruner.php,
// app/common/service/plugin/market/PluginPackageKeys.php (issue #22, PLG-5),
// tests/Feature/Plugin/PluginVersionPruneTest.php.
//
// Core facts reproduced from v11:
//
//   - Retention: per slug, versions sort newest-first; keep the newest N (where
//     N = storage_keep_versions clamped to [3,100], default 10) PLUS the
//     current `plugin.market_version` (whatever its status), which does not
//     count against N. Every other version is reclaimed.
//   - Delete order is fixed per version: manifest first (the version becomes
//     un-materializable and un-rollbackable immediately), then the files/
//     prefix, then provenance. A failure at any step aborts that version's
//     remaining steps (matching v11's single try block), is counted once in
//     Failures, and leaves a state that the next pass recovers: a deleted
//     manifest with surviving files is re-collected as an orphan, never a
//     "manifest present but files missing" broken version.
//   - Orphan cleanup: a files/{version}/ directory with no manifest is deleted
//     only when its version timestamp is strictly older than one hour
//     (OrphanGraceSeconds). Uploads write files before the manifest, so an
//     in-flight upload (files present, manifest not yet written) is never
//     swept. A version whose timestamp cannot be parsed is treated as "future"
//     and never swept.
//   - No distributed lock: deletion is idempotent, so two nodes running
//     concurrently only re-delete already-absent objects.
//   - fail-closed: the command layer must map Failures > 0 to a non-zero exit
//     code (v11 `return $result['failures'] > 0 ? 1 : 0`), and a failure to
//     list the top-level slugs is a hard error. This package additionally
//     treats a plugin-table read failure while resolving the current version as
//     a failure for that slug and skips its deletion — a deliberate, documented
//     hardening over v11 (which returns null and proceeds): when the current
//     version pointer cannot be read, deleting "old" versions could destroy the
//     running version, so the command fails visibly instead of reporting
//     success.
//
// The package is self-contained: object storage is expressed through the
// ObjectStore interface (list / delete-file / delete-directory), the plugin row
// through VersionSource, and the retention count through KeepSource, so the
// integrator can plug the real RustFS/S3 adapter, the plugin GORM adapter and
// the plugin_market config reader without editing this package. The slug and
// version validation is reused from the market package (market.ValidSlug /
// market.ValidVersion), the single source of truth for market slug/version
// shapes. Tests run against in-memory doubles with synthetic values only — no
// database, cache, network, real credential or real business data is involved.
//
// Out of scope for this slice (left to the integrator's serial wiring): the
// console command registration (v11 config/console.php), the scheduler entry
// (`plugin_prune_versions`, daily_at 06:30), the schedule_lock back-fill
// migration, the real object-store adapter, the plugin-table GORM adapter, and
// the config reader for `plugin_market.storage_keep_versions`. The
// version-switch success path that also invokes a prune is likewise the market
// slice's concern and calls into this package's exported types.
package pluginpruneversions
