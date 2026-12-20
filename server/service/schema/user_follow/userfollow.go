// Package userfollow implements the D11 social schema slice for the
// user_follow table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D11
// follow state machine (server/service/social/follow), whose GORM Store reads
// and writes this table but deliberately does not create it (see
// follow/store.go userFollowRow, which pins TableName to "user_follow").
//
// Why not AutoMigrate: same rationale as service/schema/openapp, access_log and
// actor — the F00 version ledger owns the full business-table lifecycle (apply
// in ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape. The follow Store therefore stays AutoMigrate-free and the
// table is created here by explicit DDL, structurally identical to v11.
//
// # v11 alignment
//
// The DDL mirrors the `user_follow` block of v11
// database/migrations/20260910000008_create_user_tables.php:142-150. There are
// NO later ALTERs touching user_follow (the stage-9e 20260917000003 migration
// adds follow_count/fans_count/pm_allow_stranger to the `user` table and
// creates the separate `user_block` table, but does not touch user_follow), so
// this single CREATE TABLE already produces the final v11 shape.
//
// v11 facts reproduced (composite primary key, no surrogate key — the v10
// proxy key follow_id is dropped):
//
//   - PK (user_id, follow_uid): the follower and the followee, both
//     INT UNSIGNED NOT NULL (v11 `integer` signed=>false).
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 1 (0=已取消 1=正常).
//   - mutual TINYINT UNSIGNED NOT NULL DEFAULT 0 (0=否 1=是) — the denormalized
//     mutual-follow flag that follow/store.go keeps consistent on both
//     directions of a pair (TestD11/G02 关注互关并发).
//   - created_at DATETIME NULL DEFAULT NULL (关注时间).
//   - Two non-unique indexes: idx_follow_uid (follow_uid, status) and
//     idx_created (created_at). The composite PK is the table's only uniqueness
//     guarantee (one row per (follower, followee) pair).
//
// No foreign keys: v11 declares none (the user_id/follow_uid → user.id linkage
// is semantic, checked in application code via FollowService::assertUserExists,
// mirrored by follow.Store.UserExists).
//
// # Version uniqueness
//
// The v11 migration file 20260910000008 creates nine tables (user_group, user,
// user_group_map, user_profile, user_record, user_access_log, user_follow,
// user_pm, visit). This package supplies only the user_follow single table, so
// it must NOT reuse the shared file number 20260910000008 as its ledger
// version; the sibling tables each use their own distinct version (same
// convention as actor vs. actor_i18n from the 20260910000007 file).
// Cross-reference to v11 is by table shape and migration name, not by ledger
// version number (see service/schema/themedisplay). The integrator assigns the
// final serial ordering when wiring businessMigrations().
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
package userfollow

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the user_follow table. It does NOT mirror
// the v11 migration number 20260910000008 (that file creates nine user-domain
// tables, and only one of them may claim the shared file number). It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations().
const Version = 20261016118105

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_user_follow_table"

// userFollowUp is the MySQL 8.4 DDL for user_follow, structurally identical to
// the user_follow block of v11
// database/migrations/20260910000008_create_user_tables.php:142-150:
//
//	PK (user_id, follow_uid)            -- composite, no surrogate key
//	user_id INT UNSIGNED NOT NULL        -- 关注者 (follower)
//	follow_uid INT UNSIGNED NOT NULL     -- 被关注者 (followee)
//	status TINYINT UNSIGNED NOT NULL DEFAULT 1   -- 0=已取消 1=正常
//	mutual TINYINT UNSIGNED NOT NULL DEFAULT 0   -- 0=否 1=是 (互关)
//	created_at DATETIME NULL DEFAULT NULL         -- 关注时间
//	KEY idx_follow_uid (follow_uid, status)
//	KEY idx_created (created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var userFollowUp = []string{
	`CREATE TABLE IF NOT EXISTS user_follow (
  user_id INT UNSIGNED NOT NULL COMMENT '关注者',
  follow_uid INT UNSIGNED NOT NULL COMMENT '被关注者',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=已取消 1=正常',
  mutual TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否互关 0=否 1=是',
  created_at DATETIME NULL DEFAULT NULL COMMENT '关注时间',
  PRIMARY KEY (user_id, follow_uid),
  KEY idx_follow_uid (follow_uid, status),
  KEY idx_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='用户关注关系（v10 代理键 follow_id 去掉）'`,
}

// userFollowDown undoes the user_follow table. It is reversible
// (versionledger.RollbackLast can remove the head version and this table).
var userFollowDown = []string{
	`DROP TABLE IF EXISTS user_follow`,
}

// Migrations returns the D11 user_follow migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userFollowUp,
			Down:    userFollowDown,
		},
	}
}
