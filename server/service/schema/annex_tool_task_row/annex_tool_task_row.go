// Package annex_tool_task_row implements the D16 schema slice for the
// annex_tool_task_row table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D16
// attachment-ledger tools (verify/init/scan, server/service/jobs/annextool),
// whose AnnexToolService writes this preview-candidate-row table but
// deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay and the sibling annex_tool_task / annex_tool_execution
// slices — the F00 version ledger owns the full business-table lifecycle
// (apply in ascending version order, record each version in schema_migrations,
// reject duplicate/out-of-order versions, roll back the head). GORM AutoMigrate
// has no version ledger, cannot roll back, and would silently drift the table
// away from the v11 shape.
//
// The table mirrors the `annex_tool_task_row` table of v11
// database/migrations/20260923000303_create_annex_task_tables.php (the second
// table of that single migration — the companion tables annex_tool_task and
// annex_tool_execution are split out into their own schema slices by the
// sibling tasks, mirroring the same v11 file). Column order, types, widths,
// nullability, defaults, primary key, indexes, engine, charset, collation and
// table comment mirror v11 exactly.
//
// Net shape: id BIGINT UNSIGNED AUTO_INCREMENT PK; task_id BIGINT UNSIGNED NOT
// NULL (所属预览任务 -> annex_tool_task.id); annex_id INT UNSIGNED NULL (verify
// 专用：待删除的既有台账行 -> annex.id；init/scan 为 NULL 表示尚未登记); disk
// VARCHAR(20) NOT NULL DEFAULT 空串 (存储盘); path VARCHAR(512) NOT NULL DEFAULT
// 空串 (对象键); created_at DATETIME NULL (写入时间); KEY idx_task (task_id).
// There are NO foreign keys (matching the repository-wide v11 style: the
// comment in v11 explicitly states 不加外键) and NO soft-delete column (D16
// task/ledger tables are hard-deleted, 16-jobs.md 事务边界).
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package annex_tool_task_row

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the annex_tool_task_row table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104). It does NOT mirror the v11 Phinx number
// 20260923000303 — that number predates the already-applied head and would be
// a backward gap-fill; the Go side uses a continuation version for ordering
// only (same convention as customschedule/themedisplay/aimemberimage).
// Cross-reference to v11 is by table shape and migration name, not by ledger
// version number.
//
// v11 creates annex_tool_task first, then annex_tool_task_row, then
// annex_tool_execution. The sibling annex_tool_task slice reserves
// 20260925000110 and annex_tool_execution takes 20260925000112, so this slice
// sorts between them at 20260925000111. If the sibling slices pick colliding
// versions, the integrator renumbers them to keep the strict ascending order
// without changing this DDL.
const Version = 20260925000111

// migrationName mirrors the v11 migration class name (CreateAnnexTaskTables),
// narrowed to this slice's single table.
const migrationName = "create_annex_tool_task_row_table"

// annexToolTaskRowUp is the MySQL 8.4 DDL for annex_tool_task_row, structurally
// identical to the annex_tool_task_row table of v11
// database/migrations/20260923000303_create_annex_task_tables.php:
//
//	PK id (unsigned bigint auto-increment)
//	task_id bigint unsigned not null
//	annex_id int unsigned null
//	disk varchar(20) not null default ''
//	path varchar(512) not null default ''
//	created_at datetime null
//	KEY idx_task (task_id)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var annexToolTaskRowUp = []string{
	`CREATE TABLE IF NOT EXISTS annex_tool_task_row (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '候选行 ID',
  task_id BIGINT UNSIGNED NOT NULL COMMENT '所属预览任务 -> annex_tool_task.id',
  annex_id INT UNSIGNED NULL DEFAULT NULL COMMENT 'verify 专用：待删除的既有台账行 -> annex.id；init/scan 为 NULL（尚未登记）',
  disk VARCHAR(20) NOT NULL DEFAULT '' COMMENT '存储盘',
  path VARCHAR(512) NOT NULL DEFAULT '' COMMENT '对象键',
  created_at DATETIME NULL DEFAULT NULL COMMENT '写入时间',
  PRIMARY KEY (id),
  KEY idx_task (task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='附件台账工具预览候选行'`,
}

// annexToolTaskRowDown undoes the annex_tool_task_row table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var annexToolTaskRowDown = []string{
	`DROP TABLE IF EXISTS annex_tool_task_row`,
}

// Migrations returns the D16 annex_tool_task_row migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      annexToolTaskRowUp,
			Down:    annexToolTaskRowDown,
		},
	}
}
