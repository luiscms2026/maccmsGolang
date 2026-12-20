// Package task implements the D18 schema slice for the task table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D18 task models
// (server/service/points/task, server/service/points/taskadmin), whose GORM
// adapters read and write this table but deliberately do not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay, annex, ai_thread and ai_response_feedback — the F00
// version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// The DDL mirrors the `task` block of the v11 migration
// database/migrations/20260910000009_create_points_trade_tables.php (the task
// table definition at :60 of that file). That single v11 file creates the whole
// D18 points/trade family (points_log, sign_log, sign_milestone,
// sign_milestone_log, task, task_log, payment_order, card, cash, coupon,
// coupon_user, seckill, seckill_user, mall_goods, mall_order); this slice owns
// only the `task` table — sign_log / sign_milestone / sign_milestone_log are
// service/schema/sign, task_log is a separate sibling slice, and the trade
// tables (09) belong to their own slices.
//
// The v11 column facts preserved (18-points.md §B):
//
//	PK id (unsigned int auto-increment); UNIQUE KEY uk_action (action) — the
//	action identifier is the business-code dedup key (v11 `action` unique).
//	name varchar(100) not null default ''
//	type tinyint unsigned not null default 1 (1每日 2新手)
//	action varchar(50) not null default ''
//	icon varchar(255) not null default ''
//	description varchar(255) not null default ''
//	points int unsigned not null default 0
//	target int unsigned not null default 1
//	sort int not null default 0 (signed, 排序值越小越靠前)
//	status tinyint unsigned not null default 1 (0禁用 1启用)
//	created_at / updated_at datetime null
//	KEY idx_status_type_sort (status, type, sort) — non-unique
//	No deleted_at (hard delete, no soft delete — 18-points.md §B) and no
//	foreign key (v11 不加外键; task_i18n / task_log reference task.id as a
//	soft id only).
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
package task

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the task table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104, annex 20260925000105, actor_i18n 20260925000106,
// annex_tool_* 20260925000110/11/12, alert_rule 20261010074701, ai_thread
// 20261015117801, ai_response_feedback 20261016118102).
//
// It does NOT mirror the v11 Phinx number 20260910000009 — that number
// predates the already-applied head and would be a backward gap-fill (the same
// convention as sign/annex/ai_response_feedback). Cross-reference to v11 is by
// table shape and migration name, not by a one-to-one ledger version.
//
// This value is head+1 (20261016118103) and is provisional: the sibling
// task_i18n slice (F01245) also provisionally claimed 20261016118103, and the
// task_log slice (F01246) claimed 20260925000131 (a backward gap-fill the
// integrator must renumber). The final serial order must be task → task_i18n →
// task_log (task is the parent table: task_i18n.task_id and task_log.task_id
// reference task.id as soft ids), so the integrator assigns the final unique
// strictly-ascending numbers without changing this DDL.
const Version = 20261016118103

// migrationName mirrors the task block of the v11 migration
// 20260910000009_create_points_trade_tables.php, narrowed to this slice's
// single table.
const migrationName = "create_task_table"

// taskUp is the MySQL 8.4 DDL for task, structurally identical to the v11
// task block of 20260910000009_create_points_trade_tables.php:
//
//	PK id (unsigned int auto-increment)
//	name varchar(100) not null default ''
//	type tinyint unsigned not null default 1 (1每日 2新手)
//	action varchar(50) not null default '', UNIQUE KEY uk_action
//	icon varchar(255) not null default ''
//	description varchar(255) not null default ''
//	points int unsigned not null default 0
//	target int unsigned not null default 1
//	sort int not null default 0 (signed)
//	status tinyint unsigned not null default 1 (0禁用 1启用)
//	created_at datetime null
//	updated_at datetime null
//	KEY idx_status_type_sort (status, type, sort)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var taskUp = []string{
	`CREATE TABLE IF NOT EXISTS task (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '任务名称',
  type TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1每日 2新手',
  action VARCHAR(50) NOT NULL DEFAULT '' COMMENT '任务动作标识，业务代码据此打点',
  icon VARCHAR(255) NOT NULL DEFAULT '' COMMENT '任务图标 URL',
  description VARCHAR(255) NOT NULL DEFAULT '' COMMENT '任务说明',
  points INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '完成奖励积分',
  target INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '达标次数',
  sort INT NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=禁用 1=启用',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_action (action),
  KEY idx_status_type_sort (status, type, sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='任务定义'`,
}

// taskDown undoes the task table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var taskDown = []string{
	`DROP TABLE IF EXISTS task`,
}

// Migrations returns the D18 task migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL,
// never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      taskUp,
			Down:    taskDown,
		},
	}
}
