// Package annex_tool_execution implements the D16 schema slice for the
// annex_tool_execution table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D16
// attachment-ledger tools (verify/init/scan, server/service/jobs/annextool),
// whose AnnexToolService writes this execution-task table but deliberately does
// not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay and the sibling annex_tool_task slice — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// The table mirrors the `annex_tool_execution` table of v11
// database/migrations/20260923000303_create_annex_task_tables.php (the third
// table of that single migration — the companion tables annex_tool_task and
// annex_tool_task_row are split out into their own schema slices by the sibling
// tasks, mirroring the same v11 file). Column order, types, widths, nullability,
// defaults, primary key, indexes, engine, charset, collation and table comment
// mirror v11 exactly.
//
// Net shape: id BIGINT UNSIGNED AUTO_INCREMENT PK; type VARCHAR(10) NOT NULL
// DEFAULT 空串 (冗余自 annex_tool_task.type，便于不联表直接查看); status TINYINT
// UNSIGNED NOT NULL DEFAULT 0 (0=queued 1=running 2=done 3=failed); task_id
// BIGINT UNSIGNED NOT NULL (依据的预览任务 -> annex_tool_task.id);
// confirm_fingerprint CHAR(64) NOT NULL DEFAULT 空串 (提交时校验通过的确认指纹，
// 留痕供审计 — 与 annex_tool_task.confirm_fingerprint 的可空语义不同，执行表
// 在提交时必须已带指纹，故 NOT NULL); total_candidate_count INT UNSIGNED NOT
// NULL DEFAULT 0; processed_count / skipped_count INT UNSIGNED NULL;
// error_message TEXT NULL; created_by INT UNSIGNED NULL (发起执行的管理员 ->
// admin.id，软引用); created_at / updated_at / started_at / finished_at
// DATETIME NULL; KEY idx_status (status); KEY idx_task (task_id). There are NO
// foreign keys (matching the repository-wide v11 style: the comment in v11
// explicitly states 不加外键) and NO soft-delete column (D16 task/ledger tables
// are hard-deleted, 16-jobs.md 事务边界).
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
package annex_tool_execution

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the annex_tool_execution table. It must be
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
// 20260925000110 and annex_tool_task_row sorts between it and this table, so
// this slice takes 20260925000112 (strictly after both companions). If the
// sibling slices pick colliding versions, the integrator renumbers them to keep
// the strict ascending order without changing this DDL.
const Version = 20260925000112

// migrationName mirrors the v11 migration class name (CreateAnnexTaskTables),
// narrowed to this slice's single table.
const migrationName = "create_annex_tool_execution_table"

// annexToolExecutionUp is the MySQL 8.4 DDL for annex_tool_execution,
// structurally identical to the annex_tool_execution table of v11
// database/migrations/20260923000303_create_annex_task_tables.php:
//
//	PK id (unsigned bigint auto-increment)
//	type varchar(10) not null default ''
//	status tinyint unsigned not null default 0
//	task_id bigint unsigned not null
//	confirm_fingerprint char(64) not null default ''
//	total_candidate_count int unsigned not null default 0
//	processed_count int unsigned null
//	skipped_count int unsigned null
//	error_message text null
//	created_by int unsigned null
//	created_at / updated_at / started_at / finished_at datetime null
//	KEY idx_status (status)
//	KEY idx_task (task_id)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var annexToolExecutionUp = []string{
	`CREATE TABLE IF NOT EXISTS annex_tool_execution (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '执行任务 ID',
  type VARCHAR(10) NOT NULL DEFAULT '' COMMENT '冗余自 annex_tool_task.type，便于不联表直接查看',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务状态 0=queued 1=running 2=done 3=failed',
  task_id BIGINT UNSIGNED NOT NULL COMMENT '依据的预览任务 -> annex_tool_task.id',
  confirm_fingerprint CHAR(64) NOT NULL DEFAULT '' COMMENT '提交时校验通过的确认指纹，留痕供审计',
  total_candidate_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '提交时该次预览的候选行总数',
  processed_count INT UNSIGNED NULL DEFAULT NULL COMMENT '实际发生动作的行数（verify=删除的台账行数 init/scan=补登的台账行数），分块提交后立即累加',
  skipped_count INT UNSIGNED NULL DEFAULT NULL COMMENT '预览到执行之间状态已变化、安全跳过未处理的行数（verify=对象已补回 init/scan=对象已不存在或台账已存在同路径）',
  error_message TEXT NULL DEFAULT NULL COMMENT '失败原因',
  created_by INT UNSIGNED NULL DEFAULT NULL COMMENT '发起该执行的管理员 ID -> admin.id（软引用）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '登记时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  started_at DATETIME NULL DEFAULT NULL COMMENT '开始处理时间',
  finished_at DATETIME NULL DEFAULT NULL COMMENT '结束时间（成功或失败）',
  PRIMARY KEY (id),
  KEY idx_status (status),
  KEY idx_task (task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='附件台账工具执行任务（依据预览任务 id + 确认指纹）'`,
}

// annexToolExecutionDown undoes the annex_tool_execution table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var annexToolExecutionDown = []string{
	`DROP TABLE IF EXISTS annex_tool_execution`,
}

// Migrations returns the D16 annex_tool_execution migration in ascending
// version order. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      annexToolExecutionUp,
			Down:    annexToolExecutionDown,
		},
	}
}
