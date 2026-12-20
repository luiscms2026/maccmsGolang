// Package user_oauth implements the D08 schema slice for the single
// `user_oauth` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// It is the wiring bridge between the F00 version ledger and the member OAuth
// slice (server/service/member/oauth), whose Binding model and Store interface
// read and write the user_oauth table but deliberately do not create it — the
// table lifecycle is owned by the F00 version ledger (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// The DDL mirrors v11 database/migrations/20260919000201_create_user_oauth_table.php
// (the `user_oauth` table block, line 26):
//
//   - PK id (BIGINT UNSIGNED NOT NULL AUTO_INCREMENT);
//   - uid INT UNSIGNED NOT NULL (-> user.id);
//   - provider VARCHAR(20) NOT NULL (-> OAuthProviderRegistry 登记的 key);
//   - openid VARCHAR(128) NOT NULL (第三方平台返回的用户唯一标识);
//   - created_at DATETIME NULL DEFAULT NULL (绑定时间);
//   - UNIQUE KEY uk_provider_openid (provider, openid) — the concurrent
//     first-login "同一 provider 的同一 openid 不得绑定到两个账号" final line of
//     defense (the service-layer OAuthBindingService check is the first line);
//   - KEY idx_uid (uid);
//   - NO updated_at — a binding is immutable once created, only deleted and
//     recreated (created_at is the bind time, sufficient for the unbind-protect
//     decision, see ErrorCode::OauthLastBindingProtected);
//   - NO deleted_at — hard delete, no soft delete.
//
// Column order, types, widths, nullability, defaults, primary key, indexes,
// engine, charset, collation and table comment mirror v11 exactly. The table
// comment is「会员第三方登录绑定（阶段13D）」.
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
package user_oauth

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the user_oauth table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations() (the
// current wired head is ai_response_feedback 20261016118102). It does NOT
// mirror the v11 Phinx number 20260919000201 — that number predates the
// already-applied head and would be a backward gap-fill (the same convention
// as customschedule/themedisplay/annex and the sibling user_* slices).
// Cross-reference to v11 is by table shape and migration name, not by a
// one-to-one ledger version number.
//
// 20261016118106 continues the same 202610161181xx block that the parallel
// wave-13 sibling user_* slices occupy (user_access_log/user_block/user_group/
// user_pm/user_profile/task/task_log/type_clean_backup/static_warm_task …03,
// user_group_map/topic_i18n …04, user_follow …05; wired head ai_response_feedback
// …02). …06 is the next free value strictly greater than every current sibling
// and the wired head. Those siblings are not yet wired and may collide; the
// integrator owns the final serial numbering and may renumber this slice (or
// the siblings) to keep the strict ascending order without changing this DDL.
const Version = 20261016118106

// migrationName mirrors the v11 migration class name (CreateUserOauthTable),
// narrowed to this slice's single table.
const migrationName = "create_user_oauth_table"

// userOauthUp is the MySQL 8.4 DDL for user_oauth, structurally identical to
// the v11 create (database/migrations/20260919000201_create_user_oauth_table.php):
//
//	PK id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT
//	uid INT UNSIGNED NOT NULL
//	provider VARCHAR(20) NOT NULL
//	openid VARCHAR(128) NOT NULL
//	created_at DATETIME NULL DEFAULT NULL
//	UNIQUE KEY uk_provider_openid (provider, openid)
//	KEY idx_uid (uid)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//	无 updated_at（绑定只删不修）、无 deleted_at（硬删除）
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var userOauthUp = []string{
	`CREATE TABLE IF NOT EXISTS user_oauth (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '绑定记录 ID',
  uid INT UNSIGNED NOT NULL COMMENT '会员 ID -> user.id',
  provider VARCHAR(20) NOT NULL COMMENT '第三方平台标识 -> OAuthProviderRegistry 登记的 key',
  openid VARCHAR(128) NOT NULL COMMENT '第三方平台返回的用户唯一标识',
  created_at DATETIME NULL DEFAULT NULL COMMENT '绑定时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_provider_openid (provider, openid),
  KEY idx_uid (uid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='会员第三方登录绑定（阶段13D）'`,
}

// userOauthDown undoes the user_oauth table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var userOauthDown = []string{
	`DROP TABLE IF EXISTS user_oauth`,
}

// Migrations returns the D08 user_oauth migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL,
// never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userOauthUp,
			Down:    userOauthDown,
		},
	}
}
