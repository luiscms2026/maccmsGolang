// Package user_group implements the D08 schema slice for the `user_group` table
// (会员组 / v10 mac_group): an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D08
// member-group slices (server/service/member/groups, server/service/member/access,
// server/service/member/admin), whose GORM adapters read and write this table
// but deliberately do not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// access_log and coupon_user — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back,
// and would silently drift the table away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors v11 database/migrations/20260910000008_create_user_tables.php
// (user_group block, :15-33) with the later
// 20260924002201_add_points_exempt_to_user_group_table.php ALTER merged in, so
// the single CREATE TABLE produces the final v11 shape. Merging the ALTER
// follows the vod/access_log package convention ("subsequent ALTERs merged into
// the create statement so each CREATE TABLE produces the final table shape").
//
// The points_exempt column is emitted as Phinx `boolean`, which MysqlAdapter
// maps to a signed `tinyint(1)` (PHINX_TYPE_BOOLEAN => tinyint, limit 1; the
// `unsigned` suffix is only appended when the column is declared
// `signed => false`, and points_exempt is not) — the same signed-boolean shape
// documented in service/schema/access_log for is_admin/admin_authenticated.
//
// # v11 facts reproduced
//
//   - PK id SMALLINT UNSIGNED AUTO_INCREMENT (v11 smallinteger unsigned identity;
//     the group id is a small range 1..65535 by design).
//   - name VARCHAR(30) NOT NULL (empty-string default) — no unique constraint
//     on name in v11 (the three factory groups and admin-created groups are
//     identified by id, not name).
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 1 (0=停用 1=启用).
//   - type_rules / popedom JSON NULL — the v10 group_type / group_popedom
//     carried into v11 as JSON columns; `*` is the wildcard that matches all
//     classifications / permission items (UserAccessService).
//   - points_exempt TINYINT(1) NOT NULL DEFAULT 0 — v10 `group_id>=3 天然免积分`
//     re-expressed as a per-group boolean (19N 返工).
//   - points_day/week/month/year INT UNSIGNED NOT NULL DEFAULT 0 (购卡积分价),
//     points_free TINYINT UNSIGNED NOT NULL DEFAULT 0 (是否免费组).
//   - activity_points / activity_start_at / activity_end_at JSON NULL — the
//     {day,week,month,year} promotion price and its start/end windows.
//   - created_at / updated_at DATETIME NULL.
//   - One non-unique index idx_status(status). user_group has NO unique key
//     besides the primary key.
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the default seed (id=1 游客 / 2 默认会员 / 3 VIP, v11 migration
//     20260913000002_seed_default_user_groups.php) — data, not DDL;
//   - the user / user_group_map / user_profile / user_record / user_access_log /
//     user_follow / user_pm / visit tables (their own slices);
//   - registering this slice into initialize.businessMigrations (serial wiring,
//     and the final ledger version numbering, is the integrator's job).
package user_group

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the user_group table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations() at this
// base (…, sign 20260925000101/02/03, update 20260925000104, annex
// 20260925000105, actor_i18n 20260925000106, annex_tool_* 20260925000110/11/12,
// alert_rule 20261010074701, ai_thread 20261015117801, ai_response_feedback
// 20261016118102). It does NOT mirror the v11 migration number
// 20260910000008 — that timestamp predates the versions already applied in
// businessMigrations, and versionledger requires a strictly ascending list with
// no backward gap-fill (same reasoning as service/schema/coupon_user and the
// ai_member_* slices). Cross-reference to v11 is by table shape and migration
// name, not by ledger version number; the integrator owns the final serial
// numbering (编号保留给整合人).
const Version = 20261016118103

// migrationName is a stable name for the ledger version. The v11 source file is
// create_user_tables.php, but this slice owns only the user_group table from it,
// so the name records the single owned table.
const migrationName = "create_user_group_table"

// userGroupUp is the MySQL 8.4 DDL for `user_group`, structurally identical to
// the user_group block of v11
// database/migrations/20260910000008_create_user_tables.php with the
// 20260924002201 points_exempt ALTER merged in (the column sits right after
// popedom, matching the v11 `after popedom` clause):
//
//	PK id (unsigned smallint auto-increment)
//	name varchar(30) not null default ''
//	status tinyint unsigned not null default 1
//	type_rules json null
//	popedom json null
//	points_exempt tinyint(1) not null default 0          (v11 Phinx boolean, signed)
//	points_day / points_week / points_month / points_year int unsigned not null default 0
//	points_free tinyint unsigned not null default 0
//	activity_points / activity_start_at / activity_end_at json null
//	created_at / updated_at datetime null
//	KEY idx_status(status)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the
// versionledger GormStore's MySQL crash-consistency strategy.
var userGroupUp = []string{
	`CREATE TABLE IF NOT EXISTS user_group (
  id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '会员组 ID',
  name VARCHAR(30) NOT NULL DEFAULT '' COMMENT '会员组名称',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=停用 1=启用',
  type_rules JSON NULL DEFAULT NULL COMMENT 'v10 group_type：可见分类规则',
  popedom JSON NULL DEFAULT NULL COMMENT 'v10 group_popedom：权限项',
  points_exempt TINYINT(1) NOT NULL DEFAULT 0 COMMENT '该组会员访问积分内容是否豁免购买（v10 group_id>=3 天然免积分的 v11 落点）',
  points_day INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '日卡所需积分',
  points_week INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '周卡所需积分',
  points_month INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '月卡所需积分',
  points_year INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '年卡所需积分',
  points_free TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否免费组 0=否 1=是',
  activity_points JSON NULL DEFAULT NULL COMMENT '{day,week,month,year} 促销价',
  activity_start_at JSON NULL DEFAULT NULL COMMENT '{day,week,month,year} 促销开始时间',
  activity_end_at JSON NULL DEFAULT NULL COMMENT '{day,week,month,year} 促销结束时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='会员组（v10 mac_group）'`,
}

// userGroupDown undoes the user_group table (reversible; versionledger
// RollbackLast can remove the head version and this table).
var userGroupDown = []string{
	`DROP TABLE IF EXISTS user_group`,
}

// Migrations returns the D08 user_group migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userGroupUp,
			Down:    userGroupDown,
		},
	}
}
