// Package recovery is the Q99 M9「全站恢复」integration slice
// (server/integration/q99/recovery). It proves end-to-end, over two isolated
// synthetic SQLite instances plus a synthetic object store, that the already
// integrated jobs/backup contract (RegisterBackup / RequestRestore /
// BackupJob / RestoreJob) together with the schema/versionledger contract
// converge a full-site recovery from a synthetic backup snapshot into a fresh
// isolated instance:
//
//   - 对象校验和 (object checksum): the snapshot object's sha256 digest matches
//     the registered backup metadata, and a tampered object is rejected at
//     restore time BEFORE any write.
//   - 表约束 (table constraints): the versionledger schema fingerprint and the
//     unique constraints converge between source and fresh target.
//   - 用户余额 / 订单 / 可用页面: the users / orders / pages rows converge.
//     "可用页面" is asserted at the DB level as a page-row convergence proxy;
//     the real SSR/browser render is a separate M9 item.
//   - 任务续跑 (task resume): an interrupted backup is safely re-run to done
//     (RecoverRerun); an interrupted restore is NEVER auto-redone (RecoverFail).
//   - 损坏备份拒绝还原且保留原副本 (corrupted backup rejected, original copy
//     preserved) and 恢复中断不自动重做 (restore interruption not auto-redone).
//
// V/G coverage (docs/reference/raw/trace.tsv, cases.tsv):
//   - V04622 POST /admin/database/backups (register backup) — exercised at the
//     service layer via RegisterBackup + BackupJob.
//   - V04920 POST /admin/database/backups/{id}/restore — exercised at the
//     service layer via RequestRestore + RestoreJob.
//   - TestD16/G04 还原校验和反例 — exercised (request-checksum mismatch and
//     object-level corruption).
//   - TestD16/G07 备份/还原重投分型 — exercised (backup RecoverRerun + restore
//     RecoverFail at the cross-instance level).
//
// Unwired (未接线, outside this slice's write scope — 组件不等于整站):
//   - the real HTTP routes /admin/database/backups and
//     /admin/database/backups/{id}/restore and the database.backup /
//     database.restore Casbin permission points are NOT mounted (this slice is
//     service-level only).
//   - the real RustFS bucket is replaced by the synthetic MemoryObjectStore.
//   - the real mysqldump BackupProducer / import RestoreExecutor are replaced
//     by the synthetic JSON snapshot producer/executor.
//   - the real MySQL and the real Valkey enqueuer are replaced by SQLite and an
//     in-memory enqueuer.
//
// Everything runs with synthetic data only: no network, no real credentials,
// no real RustFS.
package recovery
