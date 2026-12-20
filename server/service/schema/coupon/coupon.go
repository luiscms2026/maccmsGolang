// Package coupon implements the D18 schema slice for the `coupon` table
// (优惠券定义 / a claimable coupon): an explicit, versioned DDL migration (NOT
// GORM AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D18
// coupon slices (server/service/points/coupon: validity window, usage
// threshold, claim, mine), whose Store reads and writes this table but
// deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay, sign and coupon_user — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape.
//
// The DDL mirrors the v11 `coupon` table created in
// database/migrations/20260910000009_create_points_trade_tables.php
// (coupon block, :139-157). Unlike its sibling `coupon_user`, the `coupon`
// table has NO later ALTER — the 20260918000301 migration only touches
// coupon_user / seckill_user, not coupon — so a single CREATE produces the
// final v11 shape directly.
//
// v11 facts preserved (domains/18-points.md §B / §C):
//
//   - id is INT UNSIGNED (v11 `integer` identity) — NOT BIGINT like coupon_user
//     (v11 `biginteger`), matching the v11 column type choice per table;
//   - value / min_price are DECIMAL(10,2) UNSIGNED NOT NULL DEFAULT 0.00; the
//     Go service reads them as their decimal string form ("50.00", "0.90") and
//     interprets them as whole points (scene=vip) or a pay ratio (type=discount);
//   - type ∈ {amount(满减), discount(折扣)}; scene ∈ {all, recharge, vip} — the
//     enforced values come from v11 CouponService.php:1023
//     (in_array($scene, ['all','recharge','vip'])); the v11 migration COMMENT
//     'all=全场 vip/mall 等' is a stale label kept verbatim in the DDL for
//     structural fidelity, the "mall" token was superseded by "recharge";
//   - target is JSON NULL (scene=recharge → pay_type list, scene=vip →
//     {"groups":[...],"longs":[...]}, all → unused);
//   - total / received / used / per_user are the inventory + limit columns
//     (total=0 不限); `used` is maintained by the trade 核销 path and is carried
//     here even though the coupon service's minimal Coupon view omits it;
//   - status: 0=停用 / 1=启用, default 1; the claim path gates on status=1 plus
//     the [start_at, end_at] window (both ends nullable = open);
//   - no updated_at and no deleted_at: v11 coupon has neither a soft-delete
//     column nor an updated_at column (rows are physically deleted);
//   - secondary index idx_status_time (status, start_at, end_at), matching v11
//     addIndex(['status','start_at','end_at']).
//
// Out of scope by design (owned by other domains / slices): the rest of the v11
// 20260910000009 file — points_log / sign_log / sign_milestone /
// sign_milestone_log / task / task_log / task_i18n (D18) and payment_order /
// card / cash / coupon_user / seckill / seckill_user / mall_goods / mall_order
// (other D09 / D18 slices) — are not here. The sibling `coupon_user` table is
// its own slice (task F01147).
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
package coupon

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the coupon table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104) and after the already-allocated themedisplay
// 20260925000105. It does NOT mirror the v11 migration number
// 20260910000009 — that number predates the versions already applied in
// businessMigrations, and versionledger requires a strictly ascending list
// with no backward gap-fill (same reasoning as service/schema/collect and
// service/jobs/schedule, whose packages own other tables from earlier v11
// files). Cross-reference to v11 is by table shape and migration name, not by
// ledger version number; the integrator owns the final serial numbering
// (编号保留给整合人). Note the sibling coupon_user slice (F01147) and
// custom_schedule_task (F01148) also allocate 20260925000106 in their own
// worktrees at a shared base; the integrator renumbers the final concatenation
// and must order `coupon` before `coupon_user` (coupon_user references
// coupon.id).
const Version = 20260925000106

// migrationName is a stable name for the ledger version. The v11 source file
// is create_points_trade_tables.php, but this slice owns only the coupon table
// from it, so the name records the single owned table.
const migrationName = "create_coupon_table"

// couponUp is the MySQL 8.4 DDL for `coupon`, structurally identical to the v11
// coupon block (20260910000009_create_points_trade_tables.php:139-157). It is a
// single reentrant statement (CREATE TABLE IF NOT EXISTS). Column order follows
// the v11 shape: id, name, type, value, min_price, scene, target, total,
// received, used, per_user, start_at, end_at, status, created_at.
var couponUp = []string{
	`CREATE TABLE IF NOT EXISTS coupon (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '优惠券 ID',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '优惠券名称',
  type VARCHAR(20) NOT NULL DEFAULT 'amount' COMMENT '类型 amount=满减 discount=折扣',
  value DECIMAL(10,2) UNSIGNED NOT NULL DEFAULT 0.00 COMMENT '面值：金额或折扣率',
  min_price DECIMAL(10,2) UNSIGNED NOT NULL DEFAULT 0.00 COMMENT '最低使用金额',
  scene VARCHAR(20) NOT NULL DEFAULT 'all' COMMENT '适用场景 all=全场 vip/mall 等',
  target JSON NULL DEFAULT NULL COMMENT '适用目标 ID 列表（随 scene 解释）',
  total INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '发行总量，0=不限',
  received INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已领取数量',
  used INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已核销数量',
  per_user INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '每人限领张数',
  start_at DATETIME NULL DEFAULT NULL COMMENT '生效时间',
  end_at DATETIME NULL DEFAULT NULL COMMENT '失效时间',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=停用 1=启用',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  PRIMARY KEY (id),
  KEY idx_status_time (status, start_at, end_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='优惠券'`,
}

// couponDown undoes the coupon table (reversible; versionledger RollbackLast
// can remove the head version and this table).
var couponDown = []string{
	`DROP TABLE IF EXISTS coupon`,
}

// Migrations returns the D18 coupon migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      couponUp,
			Down:    couponDown,
		},
	}
}
