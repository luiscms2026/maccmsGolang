// Package annex_tool_task implements the D16 schema slice for the
// annex_tool_task table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D16
// attachment-ledger tools (verify/init/scan, server/service/jobs/annextool),
// whose AnnexToolService writes this preview-task table but deliberately does
// not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay and the sibling annex_tool_task_row / annex_tool_execution
// slices — the F00 version ledger owns the full business-table lifecycle
// (apply in ascending version order, record each version in schema_migrations,
// reject duplicate/out-of-order versions, roll back the head). GORM AutoMigrate
// has no version ledger, cannot roll back, and would silently drift the table
// away from the v11 shape.
//
// The table mirrors the `annex_tool_task` table of v11
// database/migrations/20260923000303_create_annex_task_tables.php (the FIRST
// table of that single migration — the companion tables annex_tool_task_row
// and annex_tool_execution are split out into their own schema slices by the
// sibling tasks F01122 / F01120, mirroring the same v11 file). Column order,
// types, widths, nullability, defaults, primary key, indexes, engine, charset,
// collation and table comment mirror v11 exactly.
//
// Net shape: id BIGINT UNSIGNED AUTO_INCREMENT PK; type VARCHAR(10) NOT NULL
// DEFAULT 空串 (verify=核对台账 init=台账重建 scan=扫存储); status TINYINT
// UNSIGNED NOT NULL DEFAULT 0 (0=queued 1=running 2=done 3=failed);
// candidate_count INT UNSIGNED NULL (预览产出的候选行总数); truncated TINYINT
// UNSIGNED NOT NULL DEFAULT 0 (1=候选行数达到单次任务上限，仅 scan 用到);
// confirm_fingerprint CHAR(64) NULL (本次预览结果集的 sha256 确认指纹，done 状态
// 下必填 — 与 annex_tool_execution.confirm_fingerprint 的 NOT NULL 语义不同，
// 预览表在预览完成前尚未有指纹，故 NULL); requested_by INT UNSIGNED NULL
// (发起预览的管理员 -> admin.id，软引用); error_message TEXT NULL; created_at /
// started_at / finished_at DATETIME NULL; KEY idx_type_status (type, status).
// There are NO foreign keys (v11 明示 不加外键) and NO soft-delete column (D16
// task/ledger tables are hard-deleted, 16-jobs.md 事务边界), and NO updated_at
// column (unlike annex_tool_execution — v11 的预览表没有 updated_at，只有
// created_at/started_at/finished_at 三个时间列).
//
// 版本唯一性：v11 迁移文件 20260923000303_create_annex_task_tables.php 同时创建
// annex_tool_task / annex_tool_task_row / annex_tool_execution 三张表。该 v11
// Phinx 编号 20260923000303 早于 businessMigrations 已应用的头版本（update
// 20260925000104），若直接复用会构成向后回填空隙而被 versionledger 拒绝。因此
// 与 collect/schedule/themedisplay/aimemberimage 同款口径，Go 侧使用「续接版本」
// 仅作账本排序，不改变与 v11 的结构对应（结构对应以表形状和迁移名对齐，不以账本
// 版本号对齐）。本包取 20260925000110（姊妹表 annex_tool_task_row 排序在
// 20260925000111、annex_tool_execution 取 20260925000112，均已由姊妹切片预留；
// 若任一姊妹切片撞号，整合人重编号以保持严格升序，无需改本 DDL）。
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
package annex_tool_task

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the annex_tool_task table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104). It does NOT mirror the v11 Phinx number
// 20260923000303 — that number predates the already-applied head and would be
// a backward gap-fill; the Go side uses a continuation version for ordering
// only (same convention as collect/schedule/themedisplay/aimemberimage).
// Cross-reference to v11 is by table shape and migration name, not by ledger
// version number.
//
// The three tables of the one v11 migration are ordered as v11 creates them:
// annex_tool_task (this slice, 20260925000110) < annex_tool_task_row
// (20260925000111) < annex_tool_execution (20260925000112). This reservation is
// also documented by the sibling annex_tool_execution slice.
const Version = 20260925000110

// migrationName mirrors the v11 migration class name (CreateAnnexTaskTables),
// narrowed to this slice's single table.
const migrationName = "create_annex_tool_task_table"

// annexToolTaskUp is the MySQL 8.4 DDL for annex_tool_task, structurally
// identical to the annex_tool_task table of v11
// database/migrations/20260923000303_create_annex_task_tables.php:
//
//	PK id (unsigned bigint auto-increment)
//	type varchar(10) not null default ''
//	status tinyint unsigned not null default 0
//	candidate_count int unsigned null
//	truncated tinyint unsigned not null default 0
//	confirm_fingerprint char(64) null
//	requested_by int unsigned null
//	error_message text null
//	created_at / started_at / finished_at datetime null
//	KEY idx_type_status (type, status)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var annexToolTaskUp = []string{
	`CREATE TABLE IF NOT EXISTS annex_tool_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  type VARCHAR(10) NOT NULL DEFAULT '' COMMENT 'verify=核对台账 init=台账重建 scan=扫存储',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务状态 0=queued 1=running 2=done 3=failed',
  candidate_count INT UNSIGNED NULL DEFAULT NULL COMMENT '预览产出的候选行总数（verify=失效台账行数 init/scan=待补登对象数）',
  truncated TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '1=候选行数达到单次任务上限，结果可能不全（仅 scan 会用到，见 AnnexToolService 类文档）',
  confirm_fingerprint CHAR(64) NULL DEFAULT NULL COMMENT '本次预览结果集的确认指纹（sha256 十六进制），done 状态下必填，供执行接口校验',
  requested_by INT UNSIGNED NULL DEFAULT NULL COMMENT '发起预览的管理员 ID -> admin.id（软引用）',
  error_message TEXT NULL DEFAULT NULL COMMENT '失败原因',
  created_at DATETIME NULL DEFAULT NULL COMMENT '登记时间',
  started_at DATETIME NULL DEFAULT NULL COMMENT '开始处理时间',
  finished_at DATETIME NULL DEFAULT NULL COMMENT '结束时间（成功或失败）',
  PRIMARY KEY (id),
  KEY idx_type_status (type, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='附件台账工具预览任务（verify/init/scan 共用状态机）'`,
}

// annexToolTaskDown undoes the annex_tool_task table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var annexToolTaskDown = []string{
	`DROP TABLE IF EXISTS annex_tool_task`,
}

// Migrations returns the D16 annex_tool_task migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      annexToolTaskUp,
			Down:    annexToolTaskDown,
		},
	}
}
