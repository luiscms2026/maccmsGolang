// Package ext_sync_log implements the D10 schema slice for the single
// `ext_sync_log` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger). It is the wiring bridge between the
// F00 version ledger and the external-source sync run-log models
// (server/service/collect/extstore.ExtSyncLogModel and
// server/service/collect/extprovider.SyncLog), whose GORM adapter and queue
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
// (the ext_sync_log block, lines 167-181). No later ALTER migration touches
// this table, so the single CREATE TABLE is already the final v11 shape.
//
// v11 facts preserved (domains/10-collect.md §B):
//
//   - ext_sync_log is an append-only run log with NO unique key (unlike
//     ext_provider.uk_code or ext_search_cache.uk_cache_key): the same
//     provider/job may legitimately produce many run-log rows over time.
//   - job_id / provider_code reference ext_sync_job.id / ext_provider.code by
//     convention only — v11 declares no foreign key (不加外键).
//   - the two secondary indexes are plain (non-unique): idx_provider_time
//     (provider_code, created_at) for the per-provider time-series list, and
//     idx_job (job_id) for the per-job run history.
//   - status is TINYINT UNSIGNED NOT NULL DEFAULT 1 (0=失败 1=成功); msg is
//     VARCHAR(1000); total/success are INT UNSIGNED counters.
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
package ext_sync_log

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ext_sync_log table. The v11 Phinx
// version (20260910000012) is shared by nine other tables in the same migration
// file (collect, cj_node, cj_content, cj_history, ext_provider,
// ext_search_cache, ext_source_item, ext_source_map, ext_sync_job), so there is
// no unique v11 timestamp for ext_sync_log alone, and that number predates the
// versions already applied in businessMigrations (open_app 20260920000101,
// adminbootstrap 202609210001xx, schedule 20260922000101, buffer_flush_log
// 20260922000102, sign 20260925000101/02/03, update 20260925000104).
// versionledger requires a strictly ascending list with no backward gap-fill,
// so — like service/schema/collect, themedisplay and the sibling cj_node
// (20260925000116) / cj_content (20260925000117) / collect_run
// (20260925000118) per-table slices — the Go side uses a continuing
// ledger-ordering-only version strictly greater than the current head. It does
// not change the v11 structural correspondence documented above, and the
// integrator owns the final serial numbering (编号保留给整合人).
const Version = 20260925000127

// migrationName mirrors the v11 migration class name (CreateCollectTables),
// narrowed to this slice's single table (same convention as annex's
// create_annex_table for the shared CreateAdminTables source).
const migrationName = "create_ext_sync_log_table"

// extSyncLogTableUp is the MySQL 8.4 DDL for `ext_sync_log`, structurally
// identical to v11 database/migrations/20260910000012_create_collect_tables.php
// (lines 167-181):
//
//	PK id (bigint unsigned auto-increment)
//	job_id bigint unsigned not null default 0 (no FK, -> ext_sync_job.id)
//	provider_code varchar(32) not null default '' (no FK, -> ext_provider.code)
//	status tinyint unsigned not null default 1 (0=失败 1=成功)
//	msg varchar(1000) not null default ''
//	total int unsigned not null default 0
//	success int unsigned not null default 0
//	created_at datetime null
//	KEY idx_provider_time (provider_code, created_at)
//	KEY idx_job (job_id)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. No unique key and no foreign
// key, mirroring the v11 append-only run-log shape.
var extSyncLogTableUp = []string{
	`CREATE TABLE IF NOT EXISTS ext_sync_log (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '日志 ID',
  job_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务 ID -> ext_sync_job.id',
  provider_code VARCHAR(32) NOT NULL DEFAULT '' COMMENT '数据源标识 -> ext_provider.code',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '结果 0=失败 1=成功',
  msg VARCHAR(1000) NOT NULL DEFAULT '' COMMENT '结果说明/错误信息',
  total INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '处理条目总数',
  success INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '成功条目数',
  created_at DATETIME NULL DEFAULT NULL COMMENT '执行时间',
  PRIMARY KEY (id),
  KEY idx_provider_time (provider_code, created_at),
  KEY idx_job (job_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='外部数据源同步日志'`,
}

// extSyncLogTableDown undoes the ext_sync_log table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var extSyncLogTableDown = []string{
	`DROP TABLE IF EXISTS ext_sync_log`,
}

// Migrations returns the D10 ext_sync_log migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      extSyncLogTableUp,
			Down:    extSyncLogTableDown,
		},
	}
}
