// Package task_log implements the D18 schema slice for the `task_log` table
// (用户任务进度 / per-user task progress): an explicit, versioned DDL migration
// (NOT GORM AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D18
// task claim/progress services (server/service/points/task and
// server/service/points/taskadmin), whose GORM adapters read and write this
// table but deliberately do not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay and ai_response_feedback — the F00 version ledger owns the
// full business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape.
//
// The DDL mirrors the v11 `task_log` table exactly as created in
// database/migrations/20260910000009_create_points_trade_tables.php:77 (no
// later ALTER touches task_log — unlike cash/coupon_user/seckill_user there is
// no follow-up migration for this table, so the single CREATE is already the
// final v11 shape):
//
//   - PK id (unsigned bigint auto-increment);
//   - user_id / task_id INT UNSIGNED NOT NULL DEFAULT 0 (soft references to
//     user.id and task.id, no foreign key — matching the whole-repo style);
//   - action VARCHAR(50) NOT NULL, empty-string default (任务动作标识快照, a
//     snapshot of task.action at the time progress was first recorded);
//   - progress INT UNSIGNED NOT NULL DEFAULT 0 (当前进度次数);
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 0 — the three-state machine
//     0=进行中 1=待领取 2=已领取, driven entirely by the server
//     (domains/18-points.md §C);
//   - points INT UNSIGNED NOT NULL DEFAULT 0 (已发放积分, written on claim);
//   - log_date DATE NOT NULL (任务归属日期; onboarding tasks use the sentinel
//     1970-01-01 per task.OnboardingLogDate);
//   - claimed_at / created_at DATETIME NULL;
//   - UNIQUE KEY uk_user_task_date (user_id, task_id, log_date) — the
//     one-row-per-(user,task,period) guard that backs the idempotent claim;
//   - KEY idx_status_date (status, log_date);
//   - ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci, comment
//     '用户任务进度'.
//
// v11 facts preserved (domains/18-points.md §B / §C):
//
//   - task_log.status is the 0→1→2 state machine; the claim transition is the
//     single guarded UPDATE `WHERE ... AND status=1` (task.Service.Claim, the
//     concurrency mutex) — this table's uk_user_task_date unique key plus that
//     status guard give exactly-once reward under racing claims.
//   - No soft-delete column: the v11 admin "删除" of task_log rows is a
//     physical DELETE (18-points.md §B 软删除), so there is no deleted_at.
//   - No foreign keys (user_id/task_id soft-reference user.id/task.id).
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
//
// Out of scope by design (owned by other slices): the rest of the v11
// 20260910000009 file — points_log / sign_log / sign_milestone /
// sign_milestone_log / task / payment_order / card / cash / coupon /
// coupon_user / seckill / seckill_user / mall_goods / mall_order — are not
// here. In particular the parent `task` table is a separate slice
// (F01244); task_log references it only by soft id with no FK, so this slice
// can apply independently of task.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package task_log

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the task_log table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (the current head
// is ai_response_feedback 20261016118102).
//
// The v11 migration is 20260910000009 (create_points_trade_tables.php), which
// sorts below the wired head, so — like the sibling service/schema/task_i18n,
// service/schema/actor_i18n and service/schema/ai_response_feedback slices —
// this slice uses a strictly-greater ledger-ordering-only version. It does NOT
// mirror the v11 migration number (that number predates the versions already
// applied in businessMigrations, and versionledger requires a strictly
// ascending list with no backward gap-fill). Cross-reference to v11 is by table
// shape and migration name, not by ledger version number. The integrator owns
// the final serial numbering (编号保留给整合人) and renumbers on collision
// without changing this DDL.
const Version = 20261016118103

// migrationName is a stable name for the ledger version. The v11 source file is
// create_points_trade_tables.php, but this slice owns only the task_log table
// from it, so the name records the single owned table.
const migrationName = "create_task_log_table"

// taskLogUp is the MySQL 8.4 DDL for task_log, structurally identical to the
// task_log block of v11
// database/migrations/20260910000009_create_points_trade_tables.php:77.
// Column order, types, widths, nullability, defaults, primary key, unique key,
// secondary index, engine, charset, collation and table comment mirror v11
// exactly. It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a
// crash mid-apply is self-healed by a later Up re-run.
var taskLogUp = []string{
	`CREATE TABLE IF NOT EXISTS task_log (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '记录 ID',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID',
  task_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务 ID -> task.id',
  action VARCHAR(50) NOT NULL DEFAULT '' COMMENT '任务动作标识快照',
  progress INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前进度次数',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0进行中 1待领取 2已领取',
  points INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已发放积分',
  log_date DATE NOT NULL COMMENT '任务归属日期',
  claimed_at DATETIME NULL DEFAULT NULL COMMENT '领取奖励时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '首次打点时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_user_task_date (user_id, task_id, log_date),
  KEY idx_status_date (status, log_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='用户任务进度'`,
}

// taskLogDown undoes the task_log table (reversible; versionledger RollbackLast
// can remove the head version and this table).
var taskLogDown = []string{
	`DROP TABLE IF EXISTS task_log`,
}

// Migrations returns the D18 task_log migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL,
// never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      taskLogUp,
			Down:    taskLogDown,
		},
	}
}
