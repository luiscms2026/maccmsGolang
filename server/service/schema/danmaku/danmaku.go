// Package danmaku implements the D11 schema slice for the `danmaku` table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D11 danmaku service
// (server/service/social/danmaku), whose Repository adapter reads and writes
// this table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod
// and themedisplay — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape. The danmaku Repository
// therefore stays AutoMigrate-free and the table is created here by explicit
// DDL, structurally identical to v11.
//
// The DDL mirrors v11 database/migrations/20260910000011_create_social_tables.php
// (the `danmaku` block only; the comment/chat_message/dynamic/… tables from the
// same file are other slices' responsibility). There are no later ALTERs to
// merge: v11 alters the danmaku table exactly once, in the create migration
// itself. The net shape is:
//
//	id BIGINT UNSIGNED auto-increment PK
//	vod_id INT UNSIGNED / sid TINYINT UNSIGNED / nid SMALLINT UNSIGNED
//	user_id INT UNSIGNED / user_name VARCHAR(30)
//	play_time FLOAT UNSIGNED / type TINYINT UNSIGNED / color VARCHAR(10)
//	text VARCHAR(200) / ip VARCHAR(45) / status TINYINT UNSIGNED
//	report MEDIUMINT UNSIGNED / created_at DATETIME NULL
//	KEY idx_episode (vod_id, sid, nid, status), KEY idx_user_time (user_id, created_at)
//	no deleted_at (v11 two-state status column, no soft delete)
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
package danmaku

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the danmaku table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104) and after the not-yet-wired themedisplay slice
// (20260925000105). It does NOT mirror the v11 migration number
// 20260910000011 — cross-reference to v11 is by table shape and migration
// name, not by ledger version number. The 20260926 block is the next free
// date after the 20260925 block (D18 sign / D16 update / D06 themedisplay).
const Version = 20260926000101

// migrationName mirrors the v11 migration class name.
const migrationName = "create_danmaku_table"

// danmakuUp is the MySQL 8.4 DDL for `danmaku`, structurally identical to the
// v11 block in database/migrations/20260910000011_create_social_tables.php.
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS). Column order
// follows the v11 create order exactly.
var danmakuUp = []string{
	`CREATE TABLE IF NOT EXISTS danmaku (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '弹幕 ID',
  vod_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '影片 ID -> vod.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '播放线路序号',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '集序号',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID，0=游客',
  user_name VARCHAR(30) NOT NULL DEFAULT '' COMMENT '昵称快照',
  play_time FLOAT UNSIGNED NOT NULL DEFAULT 0 COMMENT '出现的影片时间点(秒)',
  type TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0滚动 1顶部 2底部',
  color VARCHAR(10) NOT NULL DEFAULT '#FFFFFF' COMMENT '字体颜色（含 #）',
  text VARCHAR(200) NOT NULL DEFAULT '' COMMENT '弹幕内容',
  ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '来源 IP（IPv4/IPv6）',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=屏蔽 1=正常',
  report MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '被举报次数',
  created_at DATETIME NULL DEFAULT NULL COMMENT '发送时间',
  PRIMARY KEY (id),
  KEY idx_episode (vod_id, sid, nid, status),
  KEY idx_user_time (user_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='弹幕'`,
}

// danmakuDown undoes the danmaku table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var danmakuDown = []string{
	`DROP TABLE IF EXISTS danmaku`,
}

// Migrations returns the D11 danmaku migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate. This slice does not wire itself into
// initialize.businessMigrations.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      danmakuUp,
			Down:    danmakuDown,
		},
	}
}
