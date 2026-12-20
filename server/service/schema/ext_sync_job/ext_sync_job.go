// Package ext_sync_job implements the D10 schema slice for the single
// `ext_sync_job` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger). It is the wiring bridge between the
// F00 version ledger and the external-source sync-task model
// (server/service/collect/extstore.ExtSyncJobModel and
// server/service/collect/extprovider.SyncJob), whose GORM adapter and queue
// worker read and write this table but deliberately do not create it.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/openapp,
// annex, collect, vod and the sibling collect/cj_*/ext_* per-table slices — the
// F00 version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape. The extstore models only AutoMigrate in local SQLite
// contract tests (store_test.go); production has no DDL for them, which this
// slice supplies.
//
// v11 source: database/migrations/20260910000012_create_collect_tables.php
// (the ext_sync_job block, lines 151-166). No later ALTER migration touches
// this table, so the single CREATE TABLE is already the final v11 shape.
//
// v11 facts preserved (domains/10-collect.md §B):
//
//   - ext_sync_job is a sync-task registry with NO unique key: the same
//     provider may legitimately run several concurrent task types
//     (feed_recent / full_sync / …) distinguished by `type`, so provider_code
//     is a plain (non-unique) KEY, not a unique key.
//   - provider_code references ext_provider.code by convention only — v11
//     declares no foreign key (不加外键).
//   - the two secondary indexes are plain (non-unique): idx_status_next
//     (status, next_run_at) for the dispatch-due optimistic scan, and
//     idx_provider (provider_code) for the per-provider job list.
//   - type is VARCHAR(32) NOT NULL DEFAULT 'feed_recent'; status is TINYINT
//     UNSIGNED NOT NULL DEFAULT 1 (0=停用 1=启用); param is JSON NULL (the
//     client-writable whitelist is {page: positive int}, system-maintained
//     retry/last_run_at/next_run_at are never client-writable).
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package ext_sync_job

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ext_sync_job table. The v11 Phinx
// version (20260910000012) is shared by nine other tables in the same migration
// file (collect, cj_node, cj_content, cj_history, ext_provider,
// ext_search_cache, ext_source_item, ext_source_map, ext_sync_log), so there is
// no unique v11 timestamp for ext_sync_job alone, and that number predates the
// versions already applied in businessMigrations (open_app 20260920000101,
// adminbootstrap 202609210001xx, schedule 20260922000101, buffer_flush_log
// 20260922000102, sign 20260925000101/02/03, update 20260925000104).
// versionledger requires a strictly ascending list with no backward gap-fill,
// so — like service/schema/collect, themedisplay and the sibling cj_node
// (20260925000116) / cj_content (20260925000117) / collect_run
// (20260925000118) / ext_sync_log (20260925000127) per-table slices — the Go
// side uses a continuing ledger-ordering-only version strictly greater than the
// current head. It does not change the v11 structural correspondence documented
// above, and the integrator owns the final serial numbering (编号保留给整合人).
const Version = 20260925000128

// migrationName mirrors the v11 migration class name (CreateCollectTables),
// narrowed to this slice's single table (same convention as annex's
// create_annex_table for the shared CreateAdminTables source).
const migrationName = "create_ext_sync_job_table"

// extSyncJobTableUp is the MySQL 8.4 DDL for `ext_sync_job`, structurally
// identical to v11 database/migrations/20260910000012_create_collect_tables.php
// (lines 151-166):
//
//	PK id (bigint unsigned auto-increment)
//	provider_code varchar(32) not null default '' (no FK, -> ext_provider.code)
//	type varchar(32) not null default 'feed_recent'
//	status tinyint unsigned not null default 1 (0=停用 1=启用)
//	param json null (client whitelist: {page}, system-maintained elsewhere)
//	interval_sec int unsigned not null default 3600
//	retry tinyint unsigned not null default 0 (system-maintained)
//	last_run_at / next_run_at / created_at / updated_at datetime null
//	KEY idx_status_next (status, next_run_at)
//	KEY idx_provider (provider_code)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. No unique key and no foreign
// key, mirroring the v11 sync-task-registry shape.
var extSyncJobTableUp = []string{
	`CREATE TABLE IF NOT EXISTS ext_sync_job (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  provider_code VARCHAR(32) NOT NULL DEFAULT '' COMMENT '数据源标识 -> ext_provider.code',
  type VARCHAR(32) NOT NULL DEFAULT 'feed_recent' COMMENT '任务类型 feed_recent/full_sync 等',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=停用 1=启用',
  param JSON NULL DEFAULT NULL COMMENT '任务参数',
  interval_sec INT UNSIGNED NOT NULL DEFAULT 3600 COMMENT '执行间隔（秒）',
  retry TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '连续失败次数',
  last_run_at DATETIME NULL DEFAULT NULL COMMENT '上次执行时间',
  next_run_at DATETIME NULL DEFAULT NULL COMMENT '下次执行时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  KEY idx_status_next (status, next_run_at),
  KEY idx_provider (provider_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='外部数据源同步任务'`,
}

// extSyncJobTableDown undoes the ext_sync_job table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var extSyncJobTableDown = []string{
	`DROP TABLE IF EXISTS ext_sync_job`,
}

// Migrations returns the D10 ext_sync_job migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      extSyncJobTableUp,
			Down:    extSyncJobTableDown,
		},
	}
}
