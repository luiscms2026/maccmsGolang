// Package config implements the D01 schema slice for the `config` table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D01 settings slice
// (server/service/cmsadmin/settings), whose ConfigStore reads and writes this
// table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, vod,
// themedisplay and the other per-table slices — the F00 version ledger owns the
// full business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape (e.g. inject a
// created_at / deleted_at column the v11 migration never declared). The
// settings.ConfigStore therefore stays AutoMigrate-free and the config table is
// created here by explicit DDL, structurally identical to v11.
//
// The table mirrors v11 database/migrations/20260910000001_create_config_tables.php
// (the `config` block, lines 15–22) structurally: id is the unsigned-int
// auto-increment primary key; scope is the 32-char config group; name is the
// 64-char in-group key; value is the JSON value column (scalars are stored as
// JSON too and re-typed on read per the field schema); remark is the 255-char
// description; updated_at is the nullable update time. There is NO created_at
// and NO soft-delete column — v11's config carries only updated_at (01-admin.md
// §B: 「config 表无软删除、无 created_at，只有 updated_at」), so the Go model
// (settings.ConfigRow) deliberately omits CreatedAt/DeletedAt.
//
// Indexes mirror v11 exactly: the UNIQUE KEY uk_scope_name (scope, name) is the
// single secondary index, enforcing one value per (group, key). There are no
// foreign keys and no other secondary indexes.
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
package config

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the config table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104) and after the other continuation-numbered per-table slices
// already developed in the 202609250001xx block (themedisplay 20260925000105,
// chatmessage 20260925000106, chat_mute 20260925000107, comment 20260925000108,
// card 20260925000110, annex_tool_task 20260925000110, annex_tool_task_row
// 20260925000111, annex_tool_execution 20260925000112, art 20260925000113,
// class 20260925000114, content_relation 20260925000115).
//
// It does NOT mirror the v11 Phinx number 20260910000001 — that migration file
// creates four tables (config + player + play_server + downloader) in one file,
// so its number cannot be a unique per-table ledger version, and it was already
// consumed by the D02 vod slice (vod.VersionConfigTables = 20260910000001 for
// player/play_server/downloader) and it predates the already-applied head (a
// backward gap-fill). The Go side therefore uses a continuation version for
// ordering only. Cross-reference to v11 is by table shape and migration name,
// not by ledger version number (same convention as themedisplay/comment/
// content_relation); the final serial number remains the integrator's to assign
// during serial wiring.
const Version = 20260925000116

// migrationName mirrors the v11 migration class name (CreateConfigTables),
// narrowed to this slice's single table.
const migrationName = "create_config_table"

// configUp is the MySQL 8.4 DDL for config, structurally identical to the v11
// create migration's config block. It is a single reentrant statement
// (CREATE TABLE IF NOT EXISTS), so a crash mid-apply can be self-healed by a
// later Up re-run. Column order, types, widths, nullability, defaults, primary
// key, indexes and comments mirror v11 exactly.
var configUp = []string{
	`CREATE TABLE IF NOT EXISTS config (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '自增主键',
  scope VARCHAR(32) NOT NULL DEFAULT '' COMMENT '配置组：site/user/upload/api/interface/play/connect/email/sms/oss/seo/install …',
  name VARCHAR(64) NOT NULL DEFAULT '' COMMENT '组内键名',
  value JSON NULL DEFAULT NULL COMMENT '值（标量也以 JSON 存，读取时按 schema 转型）',
  remark VARCHAR(255) NOT NULL DEFAULT '' COMMENT '配置项说明，后台表单提示用',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_scope_name (scope, name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='站点配置（v10 配置文件入库，节点无状态的前提）'`,
}

// configDown undoes the config table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var configDown = []string{
	`DROP TABLE IF EXISTS config`,
}

// Migrations returns the D01 config migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      configUp,
			Down:    configDown,
		},
	}
}
