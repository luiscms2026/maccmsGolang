// Package content_unlock implements the D09 schema slice for the
// content_unlock table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D09
// content-unlock write path (server/service/trade/unlock), whose GORM adapter
// reads and writes this table but deliberately does not create it.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/openapp
// and service/schema/vod — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the two v11 migrations that together define the final
// content_unlock shape, merged into one CREATE TABLE:
//
//   - database/migrations/20260918000101_add_card_password_hash_and_content_unlock.php
//     (the content_unlock block: id / user_id / mid / dimension / target_id /
//     points / created_at + the 4-column uk_user_content unique key). The
//     card.password change from the same file is D09 `card` scope (F01126) and
//     stays out of this slice.
//   - database/migrations/20261001010001_add_episode_coordinates_to_content_unlock.php
//     (adds sid tinyint unsigned / nid smallint unsigned AFTER target_id, and
//     replaces uk_user_content with the 6-column
//     (user_id, mid, dimension, target_id, sid, nid) unique key).
//
// v11 facts preserved:
//   - purchase records are permanent (not the TTL Valkey evidence used by
//     password unlock): content_unlock is a persistent table keyed by
//     (user_id, mid, dimension, target_id, sid, nid), the uk_user_content
//     unique key that guards against duplicate purchase / concurrent double
//     deduction (see server/service/trade/unlock's Store contract).
//   - whole-content records carry sid/nid = (0,0); per-episode/page/chapter
//     records carry 1-based coordinates, with column widths matching v10's
//     ulog_sid (tinyint unsigned) / ulog_nid (smallint unsigned).
//   - points is the paid-points snapshot (INT UNSIGNED), not the live price.
//   - no deleted_at (soft delete), no foreign keys, no updated_at.
//
// Ledger version: the v11 timestamps (20260918000101 / 20261001010001) predate
// the versions already applied in initialize.businessMigrations() (head is
// update 20260925000104) and versionledger requires a strictly ascending list
// with no backward gap-fill. Like service/jobs/schedule and the other
// wave-13 schema slices, the Go side therefore uses a continuing version
// strictly greater than the current head — ledger-ordering only, final serial
// numbering reserved for the integrator, and it does not change the v11
// structural correspondence documented above.
//
// Reentrancy: MySQL DDL is not transactional, so the single CREATE TABLE IF
// NOT EXISTS statement is reentrant and a crash mid-apply self-heals on a
// later Up re-run, matching versionledger.GormStore's crash-consistency
// strategy. Down is a reentrant DROP TABLE IF EXISTS (reversible).
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package content_unlock

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the content_unlock table. It is a
// continuation number strictly greater than the current businessMigrations head
// (update 20260925000104) and the already-assigned unwired themedisplay slice
// (20260925000105); the v11 structural sources are the two migrations above.
// It must be unique within the integrator's serial migration ordering, which
// performs the final renumbering.
const Version = 20260925000106

// migrationName mirrors the v11 migration class name (the content_unlock half
// of AddCardPasswordHashAndContentUnlock).
const migrationName = "create_content_unlock_table"

// contentUnlockUp is the MySQL 8.4 DDL for content_unlock, the final shape
// after merging the base 20260918000101 migration and the 20261001010001
// episode-coordinates ALTER:
//
//	PK id BIGINT UNSIGNED AUTO_INCREMENT
//	user_id INT UNSIGNED NOT NULL DEFAULT 0
//	mid VARCHAR(10) NOT NULL DEFAULT ''
//	dimension VARCHAR(10) NOT NULL DEFAULT ''
//	target_id INT UNSIGNED NOT NULL DEFAULT 0
//	sid TINYINT UNSIGNED NOT NULL DEFAULT 0
//	nid SMALLINT UNSIGNED NOT NULL DEFAULT 0
//	points INT UNSIGNED NOT NULL DEFAULT 0
//	created_at DATETIME NULL
//	UNIQUE KEY uk_user_content (user_id, mid, dimension, target_id, sid, nid)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var contentUnlockUp = []string{
	`CREATE TABLE IF NOT EXISTS content_unlock (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '记录 ID',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID -> user.id',
  mid VARCHAR(10) NOT NULL DEFAULT '' COMMENT '内容模型 vod/art/manga',
  dimension VARCHAR(10) NOT NULL DEFAULT '' COMMENT '解锁维度 view/play/down',
  target_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '内容 ID，随 mid 解释',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '坐标一：vod 线路序号/art 页码/manga 来源序号（1 起），整片整篇整部为 0',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '坐标二：vod 集序号/manga 章节序号（1 起），art 与整片整篇整部为 0',
  points INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '实付积分快照',
  created_at DATETIME NULL DEFAULT NULL COMMENT '购买时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_user_content (user_id, mid, dimension, target_id, sid, nid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容权限购买记录（积分解锁）'`,
}

// contentUnlockDown undoes the content_unlock table (reversible).
var contentUnlockDown = []string{
	`DROP TABLE IF EXISTS content_unlock`,
}

// Migrations returns the D09 content_unlock migration. It is the single,
// actually-callable registration entry for this package: the integrator
// concatenates the result into its serial DDL ordering and applies it with
// versionledger.Service.Up. The table is created by explicit DDL, never by
// GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      contentUnlockUp,
			Down:    contentUnlockDown,
		},
	}
}
