// Package openapp implements the D17 schema slice for the open_app table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D17 open_app credentials model
// (server/service/openapp/credentials), whose GORM adapter reads and writes
// this table but deliberately does not create it.
//
// Why not AutoMigrate: the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger and cannot roll back; it would
// also silently drift the table away from the v11 shape (e.g. add columns the
// v11 migration never declared). The credentials model therefore stays
// AutoMigrate-free and the open_app table is created here by explicit DDL,
// structurally identical to v11 database/migrations/20260920000101_create_open_app_table.php.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the open_app slice and does not run it.
package openapp

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the open_app table, matching the v11
// migration 20260920000101_create_open_app_table.php for cross-reference. It
// must be unique within the integrator's serial migration ordering.
const Version = 20260920000101

// migrationName mirrors the v11 migration class name.
const migrationName = "create_open_app_table"

// openAppUp is the MySQL 8.4 DDL for open_app, structurally identical to v11
// database/migrations/20260920000101_create_open_app_table.php:
//
//	PK id (unsigned bigint auto-increment)
//	name varchar(80) not null
//	app_key varchar(64) not null, UNIQUE KEY idx_app_key
//	app_secret varchar(128) not null
//	status tinyint unsigned not null default 1
//	scope text not null (JSON array)
//	daily_quota int unsigned not null default 10000
//	remark varchar(255) not null default ''
//	last_called_at / created_at / updated_at datetime null
//	KEY idx_status(status)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. app_secret keeps the v11 column
// width (128) but the Go side stores a reversible protected representation
// (~83 chars) rather than plaintext (17-open.md §B 差异, credentials §B).
var openAppUp = []string{
	`CREATE TABLE IF NOT EXISTS open_app (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '应用 ID',
  name VARCHAR(80) NOT NULL COMMENT '应用名称',
  app_key VARCHAR(64) NOT NULL COMMENT '对外公开标识，客户端请求头 X-App-Key 携带，创建后不可修改',
  app_secret VARCHAR(128) NOT NULL COMMENT '密钥，Go 侧受保护存储不落明文（17-open.md §B 差异）',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=禁用 1=启用',
  scope TEXT NOT NULL COMMENT 'JSON 数组，应用能调用的对外端点权限，默认仅 content:read',
  daily_quota INT UNSIGNED NOT NULL DEFAULT 10000 COMMENT '日调用配额（0 表示不限）',
  remark VARCHAR(255) NOT NULL DEFAULT '' COMMENT '备注',
  last_called_at DATETIME NULL DEFAULT NULL COMMENT '最后一次被调用的时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY idx_app_key (app_key),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='第三方应用凭据（阶段 15 API 平台）'`,
}

// openAppDown undoes the open_app table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var openAppDown = []string{
	`DROP TABLE IF EXISTS open_app`,
}

// Migrations returns the D17 open_app migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      openAppUp,
			Down:    openAppDown,
		},
	}
}
