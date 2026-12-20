// Package coupon_user implements the D18 schema slice for the `coupon_user`
// table (用户优惠券 / a user's claimed coupons): an explicit, versioned DDL
// migration (NOT GORM AutoMigrate) consumed by the shared
// server/service/schema/versionledger service. It is the wiring bridge between
// the F00 version ledger and the D18 coupon claim/mine slices
// (server/service/points/coupon), whose Store reads and writes this table but
// deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay and cash — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the v11 `coupon_user` table — created in
// database/migrations/20260910000009_create_points_trade_tables.php
// (coupon_user block, :158-168) with the later migration merged into the single
// CREATE so it produces the final table shape:
//
//   - 20260918000301_add_seq_to_coupon_seckill_user.php adds `seq`
//     (INT UNSIGNED NOT NULL DEFAULT 1, AFTER user_id) and rewrites the unique
//     key from two columns `uk_coupon_user(coupon_id,user_id)` to three columns
//     `uk_coupon_user(coupon_id,user_id,seq)` so `coupon.per_user > 1` can
//     legally produce more than one row per (coupon_id, user_id). Per
//     domains/18-points.md §B 建议 the Go CREATE lands the three-column unique
//     key directly and does not re-do the two-column → three-column ALTER.
//
// v11 facts preserved (domains/18-points.md §B / §C):
//
//   - coupon_user.status: 0=未使用 / 1=已使用 / 2=已过期. 0 is written on claim,
//     1 by the trade-domain 核销 path, and 2 is derived at query time from
//     coupon.end_at (ListMine) and is never persisted — v11 never writes 2;
//   - the three-column unique key uk_coupon_user(coupon_id,user_id,seq) is the
//     per_user concurrency guarantee: the claim transaction allocates
//     seq = max(used)+1 and inserts, relying on the unique key (not a
//     SELECT COUNT pre-check, which is TOCTOU) to reject the excess claim as
//     coupon_limit_exceeded;
//   - no deleted_at soft-delete column: coupon_user rows are physically
//     deleted, never soft-deleted (v11 has no soft delete here);
//   - order_id / order_code are the redemption-order snapshot, filled by the
//     later trade 核销 path (order_code VARCHAR(30) mirrors v11 string limit 30);
//   - secondary indexes idx_user (user_id) and idx_order_code (order_code),
//     matching v11 addIndex(['user_id']) / addIndex(['order_code']);
//   - id is BIGINT UNSIGNED (v11 biginteger) — not INT like the `coupon` table.
//
// Out of scope by design (owned by other domains / slices): the rest of the v11
// 20260910000009 file — points_log / sign_log / sign_milestone /
// sign_milestone_log / task / task_log / task_i18n (D18) and payment_order /
// card / cash / coupon / seckill / seckill_user / mall_goods / mall_order
// (other D09 / D18 slices) — are not here. The sibling `coupon` table is its
// own slice (task F01146).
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
package coupon_user

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the coupon_user table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104) and after the already-allocated themedisplay
// 20260925000105. It does NOT mirror the v11 migration number
// 20260910000009 — that number predates the versions already applied in
// businessMigrations, and versionledger requires a strictly ascending list
// with no backward gap-fill (same reasoning as service/schema/collect,
// service/jobs/schedule and service/schema/cash, which owns another table from
// this same v11 file). Cross-reference to v11 is by table shape and migration
// name, not by ledger version number; the integrator owns the final serial
// numbering (编号保留给整合人).
const Version = 20260925000106

// migrationName is a stable name for the ledger version. The v11 source file
// is create_points_trade_tables.php, but this slice owns only the coupon_user
// table from it, so the name records the single owned table.
const migrationName = "create_coupon_user_table"

// couponUserUp is the MySQL 8.4 DDL for `coupon_user`, the final shape after
// merging the seq / three-column-unique-key ALTER (20260918000301). It is a
// single reentrant statement (CREATE TABLE IF NOT EXISTS). Column order
// follows the v11 net shape: coupon_id, user_id, seq (AFTER user_id), status,
// order_id, order_code, used_at, created_at.
var couponUserUp = []string{
	`CREATE TABLE IF NOT EXISTS coupon_user (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '用户券 ID',
  coupon_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '优惠券 ID -> coupon.id',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID',
  seq INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '同一用户在该优惠券下的第几张，从 1 起',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '状态 0=未使用 1=已使用 2=已过期',
  order_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '核销订单 -> payment_order.id',
  order_code VARCHAR(30) NOT NULL DEFAULT '' COMMENT '核销订单号快照',
  used_at DATETIME NULL DEFAULT NULL COMMENT '核销时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '领取时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_coupon_user (coupon_id, user_id, seq),
  KEY idx_user (user_id),
  KEY idx_order_code (order_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='用户优惠券'`,
}

// couponUserDown undoes the coupon_user table (reversible; versionledger
// RollbackLast can remove the head version and this table).
var couponUserDown = []string{
	`DROP TABLE IF EXISTS coupon_user`,
}

// Migrations returns the D18 coupon_user migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL,
// never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      couponUserUp,
			Down:    couponUserDown,
		},
	}
}
