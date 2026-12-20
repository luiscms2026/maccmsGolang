// Package user_block implements the D11 social schema slice for the user_block
// table (阶段 9 任务包 9E 私信拉黑关系): an explicit, versioned DDL migration
// (NOT GORM AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D11
// PM adapter (server/service/social/pm/store.go userBlockRow), whose GORM Store
// reads and writes this table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay and ai_response_feedback — the F00 version ledger owns the
// full business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape.
//
// The DDL mirrors the user_block half of the v11 migration
// database/migrations/20260917000003_add_stage9e_social_columns.php:38 (that
// single v11 file also adds deleted_by_from/deleted_by_to to user_pm and
// follow_count/fans_count/pm_allow_stranger to user; those are separate
// slices/tasks — this slice owns only the user_block CREATE). The v11 column
// facts preserved (11-social.md §B, PmService.php:319):
//
//   - Composite primary key (blocker_id, blocked_id) with NO surrogate id
//     (v11 `'id' => false, 'primary_key' => ['blocker_id', 'blocked_id']`).
//     This composite PK is the idempotency mechanism for v11's block write —
//     `duplicate(['created_at'])->insert` (PmService.php:319) — so a repeated
//     block is a no-op row-wise (created_at refreshed) rather than a duplicate.
//   - blocker_id / blocked_id are INT UNSIGNED (v11 `integer` signed=false),
//     matching the v11 user.id type (integer unsigned).
//   - created_at DATETIME NULL DEFAULT NULL (拉黑时间).
//   - Secondary non-unique index idx_blocked (blocked_id) for reverse lookups.
//   - No deleted_at / no soft delete — unblock is a hard DELETE
//     (PmService.php:340, idempotent when absent).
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
package user_block

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the user_block table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations(). The
// current wired head is ai_response_feedback 20261016118102; the v11 file
// number 20260917000003 sorts far below that head (a backward gap-fill, which
// versionledger rejects), so this slice takes the next independent value
// 20261016118103. Cross-reference to v11 is by table shape and migration name,
// not by a one-to-one ledger version (same convention as themedisplay).
const Version = 20261016118103

// migrationName identifies this migration in the ledger. It mirrors the
// user_block CREATE of the v11 migration
// 20260917000003_add_stage9e_social_columns.php.
const migrationName = "create_user_block_table"

// userBlockUp is the MySQL 8.4 DDL for user_block, structurally identical to
// the v11 create (20260917000003_add_stage9e_social_columns.php:38). It is a
// single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// can be self-healed by a later Up re-run.
var userBlockUp = []string{
	`CREATE TABLE IF NOT EXISTS user_block (
  blocker_id INT UNSIGNED NOT NULL COMMENT '拉黑发起人 -> user.id',
  blocked_id INT UNSIGNED NOT NULL COMMENT '被拉黑者 -> user.id',
  created_at DATETIME NULL DEFAULT NULL COMMENT '拉黑时间',
  PRIMARY KEY (blocker_id, blocked_id),
  KEY idx_blocked (blocked_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='会员拉黑关系（阶段 9 任务包 9E，私信防骚扰）'`,
}

// userBlockDown undoes the user_block table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var userBlockDown = []string{
	`DROP TABLE IF EXISTS user_block`,
}

// Migrations returns the D11 user_block migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userBlockUp,
			Down:    userBlockDown,
		},
	}
}
