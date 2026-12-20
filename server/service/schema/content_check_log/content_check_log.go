// Package contentchecklog implements the D02 schema slice for the single
// `content_check_log` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the structural counterpart of the content_check_log half of
// v11 database/migrations/
// 20261023142301_add_content_check_columns_and_log_table.php.
//
// content_check_log is the 「内容资源检测日志」 append-only log table (v11
// issue #1423, replacing v10's per-node local files under
// `data/content_check_log/*.log` with a cluster-stateless table). Both v11
// writers bind against it but deliberately do not create it:
//
//   - ContentCheckRunService (issue #1456) writes the daily-probe outcome rows
//     (kind = summary/partial/fail/disable) and prunes rows older than
//     LOG_KEEP_DAYS=30 on day rollover;
//   - ContentCheckAdminService (issue #1423) writes the admin
//     enable/disable/recollect rows and serves the admin log list (GET
//     /admin/content-check/logs, the `listLogs`/`meta`/`record`/`enable`/
//     `disable`/`recollectReset` surface) with `date`/`module`/`kind`/`id`/`wd`
//     filters and id-desc pagination.
//
// The Go side has no content_check_log consumer yet (this slice is the schema
// bridge); the table is created here by explicit DDL, structurally identical
// to v11, so the eventual GORM adapter can bind against it without AutoMigrate.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign and themedisplay — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// # v11 facts preserved
//
//   - id is BIGINT UNSIGNED auto-increment (v11 `biginteger` unsigned
//     `identity`). PK (id).
//   - module VARCHAR(16): the v11 create comment lists vod/art/manga (the
//     three modules that carry check_state/check_reason/check_time columns),
//     but the column is a plain varchar and the writers also record
//     actor/role/website (log-only modules with no check_* columns, v11
//     ContentCheckAdminService::LOG_MODULES) — no schema change needed.
//   - kind VARCHAR(32): v11 KIND_ALL =
//     summary/fail/partial/disable/admin_disable/enable/recollect.
//   - result VARCHAR(16): ok/fail (2–4 chars, fits).
//   - msg VARCHAR(500): the writer truncates to 500 chars before insert
//     (mb_substr($msg, 0, 500)).
//   - name VARCHAR(255): the content-name snapshot, truncated to 255 chars.
//   - content_id INT UNSIGNED DEFAULT 0 (the summary rows carry content_id=0).
//   - created_at DATETIME NOT NULL (no default — the writers always stamp it);
//     it is the only NOT NULL timestamp and is the prune / date-filter key.
//   - No soft-delete column (deleted_at/recycled_at): an append-only log whose
//     rows are physically deleted only by the 30-day prune.
//   - No UNIQUE KEY: the three indexes are ordinary —
//     idx_created_at(created_at), idx_module_content(module, content_id,
//     created_at), idx_kind_created(kind, created_at) — matching the v11
//     addIndex calls exactly.
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the check_state / check_reason / check_time columns that this same v11
//     migration adds to vod/art/manga (D02/D03 data-column ALTERs, not this
//     table);
//   - the sibling content_check_run table (v11
//     20261025130001_create_content_check_run_table.php, the separate schema
//     slice server/service/schema/content_check_run);
//   - the write paths (ContentCheckRunService / ContentCheckAdminService), the
//     HTTP/command adapters and the 30-day prune job;
//   - registering this slice into initialize.businessMigrations (serial
//     wiring).
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package contentchecklog

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the content_check_log table, mirroring the
// v11 migration 20261023142301_add_content_check_columns_and_log_table.php for
// cross-reference. Unlike the shared-migration tables (card/art/actor and
// friends, which must use continuation versions because several tables share
// one v11 migration file), content_check_log is the only table created by its
// v11 migration (the other statements in that file are column ALTERs on
// vod/art/manga, not new tables), so the v11 timestamp is unique here and — at
// 2026-10-23 — sorts strictly after the currently wired head (update
// 20260925000104) and before the sibling content_check_run slice
// (20261025130001), leaving no backward gap-fill. The final serial number
// remains the integrator's to assign; the cross-reference to v11 is by table
// shape and migration name as well.
const Version = 20261023142301

// migrationName mirrors the content_check_log half of the v11 migration.
const migrationName = "create_content_check_log_table"

// contentCheckLogUp is the MySQL 8.4 DDL for content_check_log, structurally
// identical to the content_check_log half of v11
// 20261023142301_add_content_check_columns_and_log_table.php:
//
//	PK id (unsigned bigint auto-increment)
//	created_at datetime not null (no default)
//	module varchar(16) not null default ''
//	content_id int unsigned not null default 0
//	name varchar(255) not null default ''
//	kind varchar(32) not null default ''
//	result varchar(16) not null default ''
//	msg varchar(500) not null default ''
//	KEY idx_created_at (created_at)
//	KEY idx_module_content (module, content_id, created_at)
//	KEY idx_kind_created (kind, created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. content_check_log is
// append-only and has no unique key — repeated identical rows (same
// module/content_id/kind at the same second) must all be recordable.
var contentCheckLogUp = []string{
	`CREATE TABLE IF NOT EXISTS content_check_log (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '日志 ID',
  created_at DATETIME NOT NULL COMMENT '写入时间',
  module VARCHAR(16) NOT NULL DEFAULT '' COMMENT 'vod/art/manga（actor/role/website 只写日志无检测列）',
  content_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '内容 ID',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '内容名称快照',
  kind VARCHAR(32) NOT NULL DEFAULT '' COMMENT 'summary/fail/partial/disable/admin_disable/enable/recollect',
  result VARCHAR(16) NOT NULL DEFAULT '' COMMENT 'ok/fail/...',
  msg VARCHAR(500) NOT NULL DEFAULT '' COMMENT '说明',
  PRIMARY KEY (id),
  KEY idx_created_at (created_at),
  KEY idx_module_content (module, content_id, created_at),
  KEY idx_kind_created (kind, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容资源检测日志（替代 v10 本地 log 文件）'`,
}

// contentCheckLogDown undoes the content_check_log table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var contentCheckLogDown = []string{
	`DROP TABLE IF EXISTS content_check_log`,
}

// Migrations returns the D02 content_check_log migration in ascending version
// order (a single version). It is the single, actually-callable registration
// entry for this package: the integrator concatenates the result into its
// serial DDL ordering and applies it with versionledger.Service.Up. The table
// is created by explicit DDL, never by GORM AutoMigrate, and no business data
// is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      contentCheckLogUp,
			Down:    contentCheckLogDown,
		},
	}
}
