// Package custom_schedule_task implements the D16 schema slice for the
// `custom_schedule_task` table (站长自定义定时任务 / the v10 `timming.php`
// per-action, per-parameter schedule instances): an explicit, versioned DDL
// migration (NOT GORM AutoMigrate) consumed by the shared
// server/service/schema/versionledger service. It is the wiring bridge between
// the F00 version ledger and the D16 custom-schedule task slices
// (server/service/jobs/customschedule), whose GormStore reads and writes this
// table but does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay and sign — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the v11 `custom_schedule_task` final table shape, created by
// database/migrations/20260924000801_create_custom_schedule_task_table.php with
// the later ALTER merged into the single CREATE so it produces the net table:
//
//   - 20261001018001_add_claim_seq_to_custom_schedule_task_table.php adds
//     `claim_seq` (BIGINT UNSIGNED NOT NULL DEFAULT 0, AFTER next_run_at) so
//     the optimistic-concurrency claim UPDATE always changes at least one
//     column even when next_run_at/last_run_at/updated_at are byte-identical
//     within the same second (issue #18). Per 16-jobs.md §H 合并 ALTER the Go
//     CREATE lands claim_seq directly and does not re-do the two-step ALTER.
//
// v11 facts preserved (16-jobs.md §H / CustomScheduleTaskService.php):
//
//   - name VARCHAR(64) is the station-custom task name, unique via uk_name
//     (422 custom_schedule_task_name_duplicate);
//   - param JSON is the action_type-specific parameter, normalized by the
//     action handler's assertParam before persisting — never an arbitrary
//     target-URL style free field;
//   - schedule_type is 'interval' or 'weekly_hourly', mutually exclusive with
//     their dedicated columns (interval_sec vs weeks/hours), enforced at the
//     service layer (no DB CHECK, same as v11);
//   - last_run_at is written at claim/dispatch time (before execution), not at
//     completion — semantics of v10 `runtime`;
//   - next_run_at doubles as the optimistic-concurrency version field, scanned
//     via idx_due (status, next_run_at) for status=1 AND next_run_at<=now();
//   - no execution-history table: only last_run_at/last_status/last_error
//     (recent-one fields) — v11 阶段19 范围外;
//   - no deleted_at soft-delete column (v11 has no soft delete here);
//   - interval_sec range is [1, 2592000] per the v11 service MIN_INTERVAL_SEC
//     (=1, issue #767: values < 60 are legal and simply make the dispatcher's
//     every-minute round observe the task every round). The older migration
//     comment text says "60~2592000" but the real v11 constant is 1.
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
package custom_schedule_task

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the custom_schedule_task table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104) and after the already-allocated themedisplay
// 20260925000105. It does NOT mirror the v11 migration number
// 20260924000801 — that number predates the versions already applied in
// businessMigrations, and versionledger requires a strictly ascending list
// with no backward gap-fill. Cross-reference to v11 is by table shape and
// migration name, not by ledger version number; the integrator owns the final
// serial numbering (编号保留给整合人). A pre-existing sibling slice
// service/jobs/customschedule/migrations.go carries the same table at version
// 20260924000101 and was never wired into businessMigrations (its version now
// sorts below the wired head); the integrator should replace that slice with
// this canonical one when wiring — this package does not modify other paths.
const Version = 20260925000106

// migrationName is a stable name for the ledger version. It records the single
// owned table (the v11 source file names include the create + claim_seq ALTER,
// merged here).
const migrationName = "create_custom_schedule_task_table"

// customScheduleTaskUp is the MySQL 8.4 DDL for `custom_schedule_task`, the
// final shape after merging the claim_seq ALTER (20261001018001). It is a
// single reentrant statement (CREATE TABLE IF NOT EXISTS). Column order
// follows the v11 net shape: id, name, description, action_type, param,
// schedule_type, interval_sec, weeks, hours, status, last_run_at, last_status,
// last_error, next_run_at, claim_seq (AFTER next_run_at), created_by,
// created_at, updated_at.
var customScheduleTaskUp = []string{
	`CREATE TABLE IF NOT EXISTS custom_schedule_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  name VARCHAR(64) NOT NULL COMMENT '站长自定义任务名（唯一，对应 v10 timming.php 的 name）',
  description VARCHAR(255) NOT NULL DEFAULT '' COMMENT '备注',
  action_type VARCHAR(32) NOT NULL COMMENT '白名单动作类型 key，见 CustomScheduleActionRegistry',
  param JSON NOT NULL COMMENT '该 action_type 专属参数，经 assertParam 校验规范化后落库',
  schedule_type VARCHAR(16) NOT NULL COMMENT 'interval（固定间隔）或 weekly_hourly（星期+小时）',
  interval_sec INT UNSIGNED NULL DEFAULT NULL COMMENT 'schedule_type=interval 时必填，1~2592000 秒',
  weeks VARCHAR(20) NULL DEFAULT NULL COMMENT 'schedule_type=weekly_hourly 时必填，CSV 元素 0-6（0=周日）',
  hours VARCHAR(100) NULL DEFAULT NULL COMMENT 'schedule_type=weekly_hourly 时必填，CSV 元素 00-23',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '0=停用 1=启用',
  last_run_at DATETIME NULL DEFAULT NULL COMMENT '最近一次被认领/派发的时间（写在真正执行之前）',
  last_status VARCHAR(16) NULL DEFAULT NULL COMMENT 'null=从未执行/success/failed，队列 Job 执行结束后回写',
  last_error VARCHAR(500) NULL DEFAULT NULL COMMENT '最近一次失败的错误信息，成功时清空为 null',
  next_run_at DATETIME NOT NULL COMMENT '下一次到期时间，兼作乐观并发保护的版本字段',
  claim_seq BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '认领版本号，每次认领 +1，区分同一秒内的多次认领',
  created_by INT UNSIGNED NOT NULL COMMENT '创建该任务的管理员 id',
  created_at DATETIME NOT NULL COMMENT '创建时间',
  updated_at DATETIME NOT NULL COMMENT '最后更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_name (name),
  KEY idx_due (status, next_run_at),
  KEY idx_action_type (action_type)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='站长自定义定时任务（阶段19）'`,
}

// customScheduleTaskDown undoes the custom_schedule_task table (reversible;
// versionledger RollbackLast can remove the head version and this table).
var customScheduleTaskDown = []string{
	`DROP TABLE IF EXISTS custom_schedule_task`,
}

// Migrations returns the D16 custom_schedule_task migration in ascending
// version order. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      customScheduleTaskUp,
			Down:    customScheduleTaskDown,
		},
	}
}
