// Package cash implements the D09 schema slice for the `cash` table (提现申请
// / withdrawal request): an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D09
// trade cash service (server/service/trade/cash), whose GORM store reads and
// writes this table but deliberately does not create it (its package doc pins
// that "the migration layer owns creating them").
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod
// and themedisplay — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the v11 `cash` table — created in
// database/migrations/20260910000009_create_points_trade_tables.php, with the
// two later migrations merged into the single CREATE so it produces the final
// table shape:
//
//   - 20260918000401_add_audited_by_to_cash.php adds `audited_by`
//     (INT UNSIGNED NOT NULL DEFAULT 0, AFTER audited_at) — the audit admin
//     who approved/rejected the withdrawal, a real audit-completeness column;
//   - 20260925000601_update_cash_status_comment.php only updates the `status`
//     column COMMENT to include `3=已撤销` (the member-cancel state); the
//     column type/length/default/nullability are unchanged.
//
// v11 facts preserved (domains/09-trade.md §B / §C):
//
//   - cash.status: 0=待审核 / 1=已打款 / 2=已驳回 / 3=已撤销. The three
//     post-submit transitions (approve/reject/cancel) all gate on
//     `WHERE status=0`, so they are mutually exclusive at the row level;
//   - money is DECIMAL(12,2) UNSIGNED (金额以分贯穿, 禁 float 参与金额判定);
//     the Go cash service carries it as a fixed two-decimal string;
//   - no deleted_at soft-delete column: the v11 admin "删除" is a physical
//     DELETE, but the state machine deliberately transitions rows through the
//     status field (approve→1/reject→2/cancel→3) rather than deleting them;
//   - audited_by has no index (no "by auditor" query exists yet) and no
//     foreign key (soft reference to admin.id, matching the whole-repo style);
//   - indexes: idx_user (user_id) and idx_status_time (status, created_at),
//     matching v11 addIndex(['user_id']) / addIndex(['status','created_at']).
//
// Out of scope by design (owned by other domains / slices): the rest of the
// v11 20260910000009 file — points_log / sign_log / sign_milestone /
// sign_milestone_log / task / task_log (D18) and payment_order / card /
// coupon / coupon_user / seckill / seckill_user / mall_goods / mall_order
// (other D09 slices) — are not here.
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
package cash

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the cash table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104) and after the already-allocated themedisplay
// 20260925000105. It does NOT mirror the v11 migration number
// 20260910000009 — that number predates the versions already applied in
// businessMigrations, and versionledger requires a strictly ascending list
// with no backward gap-fill (same reasoning as service/schema/collect and
// service/jobs/schedule). Cross-reference to v11 is by table shape and
// migration name, not by ledger version number.
const Version = 20260925000106

// migrationName is a stable name for the ledger version. The v11 source file
// is create_points_trade_tables.php, but this slice owns only the cash table
// from it, so the name records the single owned table.
const migrationName = "create_cash_table"

// cashUp is the MySQL 8.4 DDL for `cash`, the final shape after merging the
// audited_by ALTER (20260918000401) and the status-comment update
// (20260925000601). It is a single reentrant statement (CREATE TABLE IF NOT
// EXISTS). Column order follows the v11 net shape: audited_at, audited_by
// (AFTER audited_at), created_at.
var cashUp = []string{
	`CREATE TABLE IF NOT EXISTS cash (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '提现 ID',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '状态 0=待审核 1=已打款 2=已驳回 3=已撤销',
  points INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '扣除积分数',
  money DECIMAL(12,2) UNSIGNED NOT NULL DEFAULT 0.00 COMMENT '提现金额',
  bank_name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '开户行',
  bank_no VARCHAR(30) NOT NULL DEFAULT '' COMMENT '银行账号',
  payee_name VARCHAR(30) NOT NULL DEFAULT '' COMMENT '收款人姓名',
  audited_at DATETIME NULL DEFAULT NULL COMMENT '审核时间',
  audited_by INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '审核管理员 id -> admin.id，0=未审核',
  created_at DATETIME NULL DEFAULT NULL COMMENT '申请时间',
  PRIMARY KEY (id),
  KEY idx_user (user_id),
  KEY idx_status_time (status, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='提现申请'`,
}

// cashDown undoes the cash table (reversible; versionledger RollbackLast can
// remove the head version and this table).
var cashDown = []string{
	`DROP TABLE IF EXISTS cash`,
}

// Migrations returns the D09 cash migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL,
// never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      cashUp,
			Down:    cashDown,
		},
	}
}
