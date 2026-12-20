// Package mall_order implements the D09 schema slice for the mall_order table
// (积分商城订单): an explicit, versioned DDL migration (NOT GORM AutoMigrate)
// consumed by the shared server/service/schema/versionledger service. It is the
// wiring bridge between the F00 version ledger and the D09 mall-order models
// (server/service/trade/mall's GormStore orderRow, server/service/trade/
// malladmin's GormStore orderRow), whose GORM adapters read and write this
// table but deliberately do not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, annex and card — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors the mall_order half of v11
// database/migrations/20260910000009_create_points_trade_tables.php:215. That
// single v11 file creates fifteen tables (points_log, sign_log, sign_milestone,
// sign_milestone_log, task, task_log, payment_order, card, cash, coupon,
// coupon_user, seckill, seckill_user, mall_goods, mall_order) — each an
// independent F slice; this slice owns only mall_order. There is no later ALTER
// touching mall_order (verified: no migration file references mall_order
// beyond the base create), so the single CREATE TABLE produces the final v11
// shape directly.
//
// The v11 column facts reproduced (domains/09-trade.md §B):
//
//   - PK id BIGINT UNSIGNED AUTO_INCREMENT (the only mall table with a bigint
//     id; v11 `biginteger` identity — mall_goods/card/cash use int).
//   - user_id / goods_id INT UNSIGNED NOT NULL DEFAULT 0 (goods_id -> mall_goods.id).
//   - goods_name VARCHAR(100) / goods_type VARCHAR(20) — the order-time
//     snapshot of the goods dictionary row.
//   - points INT UNSIGNED NOT NULL DEFAULT 0 (实际扣除积分, the real deduction).
//   - quantity INT UNSIGNED NOT NULL DEFAULT 1.
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 0 (0=待发放 1=已完成 2=已取消/失败订单).
//   - snapshot / delivery JSON NULL DEFAULT NULL (order-time goods snapshot /
//     fulfillment info: consignee / logistics / card).
//   - remarks VARCHAR(255) NOT NULL DEFAULT "" (失败订单原因, truncated).
//   - completed_at / created_at DATETIME NULL DEFAULT NULL.
//   - NO unique key (无业务 UK — 靠 idx_user_time / idx_status_time 辅助查询);
//     three non-unique indexes: idx_user_time (user_id, created_at),
//     idx_goods (goods_id), idx_status_time (status, created_at).
//   - No deleted_at (hard delete, no soft delete — 09-trade.md §B).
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
package mall_order

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the mall_order table's single migration.
//
// The v11 CREATE migration is 20260910000009, which creates fifteen tables
// (each an independent F slice). Reusing 20260910000009 here would collide
// with the sibling slices, so — like service/schema/card (20260925000110),
// service/schema/cash (20260925000106) and the other un-wired D09 siblings —
// this slice uses a strictly-greater ledger-ordering-only version. It sorts
// after the versions already wired into initialize.businessMigrations()
// (open_app 20260920000101 → update 20260925000104), which versionledger
// requires (no backward gap-fill against the already-applied head), and it
// does not collide with the sibling D09 slices above. It does not change the
// v11 structural correspondence documented above, and the integrator owns the
// final serial numbering (编号保留给整合人): if a sibling slice picks a
// colliding version, the integrator renumbers it to keep the strict ascending
// order without changing this DDL.
const Version = 20260925000130

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_mall_order_table"

// mallOrderUp is the MySQL 8.4 DDL for mall_order, structurally identical to
// the v11 create (database/migrations/20260910000009_create_points_trade_
// tables.php:215):
//
//	PK id (unsigned bigint auto-increment)
//	user_id / goods_id int unsigned not null default 0
//	goods_name varchar(100) / goods_type varchar(20) not null default ""
//	points int unsigned not null default 0
//	quantity int unsigned not null default 1
//	status tinyint unsigned not null default 0 (0/1/2)
//	snapshot / delivery json null
//	remarks varchar(255) not null default ""
//	completed_at / created_at datetime null
//	KEY idx_user_time (user_id, created_at)
//	KEY idx_goods (goods_id)
//	KEY idx_status_time (status, created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. There is deliberately NO
// unique key (v11 无业务 UK): the same user may place multiple orders for the
// same goods across time, and the status=2 failure-order path writes a second
// row for the same exchange, so a duplicate-blocking UK would be wrong.
var mallOrderUp = []string{
	`CREATE TABLE IF NOT EXISTS mall_order (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '订单 ID',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID',
  goods_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '商品 ID -> mall_goods.id',
  goods_name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '下单快照',
  goods_type VARCHAR(20) NOT NULL DEFAULT '' COMMENT '商品类型快照',
  points INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '实际扣除积分',
  quantity INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '兑换数量',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '状态 0=待发放 1=已完成 2=已取消',
  snapshot JSON NULL DEFAULT NULL COMMENT '下单时的商品快照',
  delivery JSON NULL DEFAULT NULL COMMENT '发货信息（收件人/物流/卡密等）',
  remarks VARCHAR(255) NOT NULL DEFAULT '' COMMENT '订单备注',
  completed_at DATETIME NULL DEFAULT NULL COMMENT '完成时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '下单时间',
  PRIMARY KEY (id),
  KEY idx_user_time (user_id, created_at),
  KEY idx_goods (goods_id),
  KEY idx_status_time (status, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='积分商城订单'`,
}

// mallOrderDown undoes the mall_order table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var mallOrderDown = []string{
	`DROP TABLE IF EXISTS mall_order`,
}

// Migrations returns the D09 mall_order migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      mallOrderUp,
			Down:    mallOrderDown,
		},
	}
}
