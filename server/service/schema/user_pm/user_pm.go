// Package user_pm implements the D11 social schema slice for the user_pm
// (私信) table: an explicit, versioned DDL migration (NOT GORM AutoMigrate)
// consumed by the shared server/service/schema/versionledger service. It is
// the wiring bridge between the F00 version ledger and the D11 private-message
// adapter (server/service/social/pm/store.go userPMRow), whose GORM Store
// reads and writes this table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay, access_log and the sibling wave-13 table slices — the F00
// version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// The DDL mirrors the user_pm block of v11
// database/migrations/20260910000008_create_user_tables.php:152 with the later
// stage-9E ALTER merged in, so the single CREATE TABLE produces the final v11
// shape:
//
//   - 20260917000003_add_stage9e_social_columns.php adds `deleted_by_from` /
//     `deleted_by_to` (tinyint unsigned, default 0, 单方软删除标记). The
//     existing `status` column is 正常/管理员屏蔽 and cannot express the
//     "delete my side only" semantics, so these two per-side flags are appended
//     at the end (same merge convention as access_log merging admin_authenticated
//     and annex merging hash/remote_url).
//
// The v11 column facts preserved (domains/11-social.md §B, PmService.php):
//
//   - PK id BIGINT UNSIGNED AUTO_INCREMENT (私信 ID).
//   - from_uid / to_uid INT UNSIGNED NOT NULL DEFAULT 0 (-> user.id, 发信人 /
//     收信人).
//   - content VARCHAR(500) NOT NULL（默认空串；v10 UserPm::saveData 截断 500，
//     也是 user_pm.content 列宽）.
//   - ip VARCHAR(45) NOT NULL（默认空串；来源 IP，IPv4/IPv6）.
//   - is_read TINYINT UNSIGNED NOT NULL DEFAULT 0 (0=未读 1=已读).
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 1 (0=已删除/屏蔽 1=正常；会员
//     只看得到 status=1，issue #812).
//   - deleted_by_from / deleted_by_to TINYINT UNSIGNED NOT NULL DEFAULT 0
//     (单方软删除，仅对发信人/收信人生效，20260917000003 合并).
//   - created_at DATETIME NULL DEFAULT NULL (发送时间).
//   - Two non-unique indexes: idx_to_read_time (to_uid, is_read, created_at)
//     and idx_from_time (from_uid, created_at).
//   - NO unique key (append-only 私信：同 from/to/content 可重复记录).
//   - NO deleted_at (soft delete is the two per-side flags; admin status=0 屏蔽
//     is a separate column).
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
package user_pm

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the user_pm table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations(). The current
// wired head is ai_response_feedback 20261016118102; the v11 file number
// 20260910000008 sorts far below that head (a backward gap-fill, which
// versionledger rejects), so this slice takes the next independent value
// 20261016118103 (head + 1). Because the wave-13 table slices are developed in
// parallel, a sibling slice may pick a colliding version, and the integrator
// renumbers to keep the strict ascending order without changing this DDL.
// Cross-reference to v11 is by table shape and migration name, not by a
// one-to-one ledger version (same convention as user_access_log / user_block /
// user_profile).
const Version = 20261016118103

// migrationName identifies this migration in the ledger. It mirrors the
// user_pm block of the v11 migration
// 20260910000008_create_user_tables.php, narrowed to this slice's single table.
const migrationName = "create_user_pm_table"

// userPMUp is the MySQL 8.4 DDL for user_pm, structurally identical to the v11
// create block (database/migrations/20260910000008_create_user_tables.php:152)
// with the 20260917000003 deleted_by_from/deleted_by_to ALTER merged in (the
// two columns sit at the end, matching the v11 ALTER-adds-at-the-end position):
//
//	PK id (unsigned bigint auto-increment)
//	from_uid / to_uid int unsigned not null default 0
//	content varchar(500) not null default ''
//	ip varchar(45) not null default ''
//	is_read tinyint unsigned not null default 0
//	status tinyint unsigned not null default 1
//	created_at datetime null
//	deleted_by_from tinyint unsigned not null default 0 (20260917000003 合并)
//	deleted_by_to tinyint unsigned not null default 0   (20260917000003 合并)
//	KEY idx_to_read_time (to_uid, is_read, created_at)
//	KEY idx_from_time (from_uid, created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. user_pm is append-only and has
// no unique key — identical messages must all be recordable.
var userPMUp = []string{
	`CREATE TABLE IF NOT EXISTS user_pm (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '私信 ID',
  from_uid INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '发信人 -> user.id',
  to_uid INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '收信人 -> user.id',
  content VARCHAR(500) NOT NULL DEFAULT '' COMMENT '私信正文',
  ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '来源 IP（IPv4/IPv6）',
  is_read TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否已读 0=未读 1=已读',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=已删除/屏蔽 1=正常',
  created_at DATETIME NULL DEFAULT NULL COMMENT '发送时间',
  deleted_by_from TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '发信人是否已删除本条（软删除，仅对发信人生效）0=否 1=是',
  deleted_by_to TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '收信人是否已删除本条（软删除，仅对收信人生效）0=否 1=是',
  PRIMARY KEY (id),
  KEY idx_to_read_time (to_uid, is_read, created_at),
  KEY idx_from_time (from_uid, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='用户私信'`,
}

// userPMDown undoes the user_pm table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var userPMDown = []string{
	`DROP TABLE IF EXISTS user_pm`,
}

// Migrations returns the D11 user_pm migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userPMUp,
			Down:    userPMDown,
		},
	}
}
