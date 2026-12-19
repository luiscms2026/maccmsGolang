// Package card implements the D09 trade schema slice for the single `card`
// (充值卡密) table: an explicit, versioned DDL migration (NOT GORM AutoMigrate)
// consumed by the shared server/service/schema/versionledger service.
//
// card is the 卡密 table written and read by the D09 trade card service
// (server/service/trade/cards: redeem via Service + GormStore, admin
// batch-create/list/export/delete via AdminService). That service's GormStore
// binds against this table (cardRow: id/no/password/money/points/use_status/
// sale_status/user_id/used_at/created_at) but deliberately does not create it:
// the F00 version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp and
// service/schema/sign — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// v11 source and the merged ALTER:
//
//   - database/migrations/20260910000009_create_points_trade_tables.php:108-126
//     creates the base `card` table (id/no/password/money/points/use_status/
//     sale_status/user_id/used_at/created_at + uk_no/idx_user/idx_use_status).
//   - database/migrations/20260918000101_add_card_password_hash_and_content_unlock.php
//     changes `password` from VARCHAR(32) 明文 to CHAR(64) sha256 hex (v11
//     阶段 11C「储值订单 + 支付方式 + 卡密」: 口令只存 hash('sha256',$password),
//     64 位十六进制). This ALTER is merged into the create statement, so a
//     single CREATE TABLE produces the final table shape — the Go consumer's
//     cardRow.Password is the sha256 hex (HashPassword → 64 chars), so the
//     column must be CHAR(64).
//
// Deferred (NOT merged, documented for the integrator):
//
//   - database/migrations/20261009184501_add_card_encrypted_password_and_app_secret.php
//     adds `encrypted_password` VARCHAR(255) NULL (AES-256-GCM 密文, 密钥
//     app_secret.card) for the mall card_mode=assign transfer (issue #729).
//     That cipher is consumed only by the mall assign delivery path, which is a
//     separate slice with no Go consumer yet — server/service/trade/cards/
//     admin.go explicitly documents "this adapter writes no encrypted_password
//     column; the base migration has no such column", and the mall adapter
//     (server/service/trade/mall/gorm_store.go) treats card issuance/assignment
//     as not wired. Following the service/schema/vod and art_i18n convention
//     (later ALTERs with no Go consumer stay out of the create statement until a
//     consumer lands), encrypted_password is not in this DDL. domains/09-trade.md
//     §B lists card as no/password(sha256 哈希)/money/points/use_status/
//     sale_status/user_id/used_at — no encrypted_password.
//
// v11 facts preserved (domains/09-trade.md §B, ledger.md §二):
//
//   - id is INT UNSIGNED (v11 `integer` unsigned auto-increment), not the
//     BIGINT used by payment_order/mall_order — card.id stays INT like the v11
//     migration declares it.
//   - no VARCHAR(32) with UNIQUE KEY uk_no; the `_ci` collation makes card-number
//     lookup case-insensitive (the GormStore reproduces it with LOWER(no)=LOWER(?)).
//   - money DECIMAL(12,2) UNSIGNED is the face-value reference; points INT
//     UNSIGNED is the value actually credited on redeem. The two are independent.
//   - use_status/sale_status TINYINT UNSIGNED 0/1; redeem sets both to 1 in one
//     conditional update WHERE no=? AND use_status=0.
//   - No soft-delete column: this domain physically deletes (Card::destroyBatch),
//     no deleted_at / recycled_at.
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
package card

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the card table's single migration.
//
// The v11 CREATE migration is 20260910000009, which creates fifteen tables
// (points_log, sign_log, sign_milestone, sign_milestone_log, task, task_log,
// payment_order, card, cash, coupon, coupon_user, seckill, seckill_user,
// mall_goods, mall_order) — each an independent F slice. Reusing 20260910000009
// here would collide with the sibling slices; the two ALTERs touching card
// (20260918000101 password hash, 20261009184501 encrypted_password) are likewise
// shared (content_unlock / app_secret). There is therefore no unique v11
// timestamp for card alone, so — like service/schema/collect's continuing
// versions and service/schema/actor_i18n — this slice uses a strictly-greater
// ledger-ordering-only version. It does not change the v11 structural
// correspondence documented above, and the integrator owns the final serial
// numbering (编号保留给整合人).
const Version = 20260925000110

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_card_table"

// cardUp is the MySQL 8.4 DDL for card, the final v11 shape after merging the
// 20260918000101 password CHAR(64) ALTER:
//
//	PK id (unsigned int auto-increment)
//	no varchar(32) not null default ''
//	password char(64) not null default '' (sha256 hex; 20260918000101 merged)
//	money decimal(12,2) unsigned not null default 0.00
//	points int unsigned not null default 0
//	use_status / sale_status tinyint unsigned not null default 0
//	user_id int unsigned not null default 0
//	used_at / created_at datetime null
//	UNIQUE KEY uk_no (no)
//	KEY idx_user (user_id), KEY idx_use_status (use_status)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// encrypted_password (20261009184501) is deliberately absent: no Go consumer
// yet (see the package comment). A later slice that wires the mall assign
// transfer must add it as a separate versioned ALTER migration, exactly as v11
// did.
var cardUp = []string{
	`CREATE TABLE IF NOT EXISTS card (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '卡密 ID',
  no VARCHAR(32) NOT NULL DEFAULT '' COMMENT '卡号',
  password CHAR(64) NOT NULL DEFAULT '' COMMENT '卡密口令哈希 hash(sha256)，64 位十六进制（20260918000101 ALTER 合并，原 VARCHAR(32) 明文）',
  money DECIMAL(12,2) UNSIGNED NOT NULL DEFAULT 0.00 COMMENT '面值金额（参考，核销不按它入账）',
  points INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '可兑换积分（核销时 >0 才入账）',
  use_status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '使用状态 0=未使用 1=已使用',
  sale_status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '销售状态 0=未售出 1=已售出',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '使用者 -> user.id，0=未使用',
  used_at DATETIME NULL DEFAULT NULL COMMENT '使用时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '生成时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_no (no),
  KEY idx_user (user_id),
  KEY idx_use_status (use_status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='充值卡密'`,
}

// cardDown undoes the card table. It is reversible (versionledger RollbackLast
// can remove the head version and this table).
var cardDown = []string{
	`DROP TABLE IF EXISTS card`,
}

// Migrations returns the D09 card migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      cardUp,
			Down:    cardDown,
		},
	}
}
