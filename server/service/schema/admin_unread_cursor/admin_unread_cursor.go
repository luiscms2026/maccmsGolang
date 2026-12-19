// Package admin_unread_cursor implements the D12 schema slice for the
// admin_unread_cursor table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// admin_unread_cursor is the 「后台未读提醒读游标」 table written and read by
// AdminUnreadService (the Go counterpart of v11
// app/common/service/admin/AdminUnreadService.php, issue #1639): one row per
// (admin_id, kind) holding the per-kind read watermark. The three primary-key
// kinds (comment/gbook/report) advance `last_id` (the largest seen primary key);
// the playfail kind advances `last_read_at` (a timestamp) because vod_play_fail
// is a cumulative-statistics table whose primary key does not grow on a repeat
// failure of the same (vod, sid, nid) row. Neither the writer nor the reader
// creates the table: the F00 version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp and
// service/schema/sign — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape (e.g. a generated `id`
// column the v11 migration deliberately omitted, or a different PK).
//
// The DDL mirrors v11 database/migrations/20261101163901_create_admin_unread_cursor_table.php
// structurally: composite PK (admin_id, kind) with `id => false`, INT UNSIGNED
// admin_id, VARCHAR(16) kind, BIGINT UNSIGNED last_id DEFAULT 0, NULL-able
// DATETIME last_read_at / updated_at, InnoDB / utf8mb4_0900_ai_ci. No later
// migration ALTERs this table (verified against the v11 database/migrations
// directory: only the create migration references admin_unread_cursor).
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up (see
// server/initialize/schema_migration.go businessMigrations); this package only
// supplies the slice and does not run it, write business data, or register
// itself into initialize.businessMigrations.
package admin_unread_cursor

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the admin_unread_cursor table, matching the
// v11 migration 20261101163901_create_admin_unread_cursor_table.php for
// cross-reference. It must be unique within the integrator's serial migration
// ordering.
const Version = 20261101163901

// migrationName mirrors the v11 migration class name
// CreateAdminUnreadCursorTable.
const migrationName = "create_admin_unread_cursor_table"

// adminUnreadCursorUp is the MySQL 8.4 DDL for admin_unread_cursor, structurally
// identical to v11 database/migrations/20261101163901_create_admin_unread_cursor_table.php:
//
//	PK (admin_id, kind) composite, no auto-increment id
//	admin_id int unsigned not null
//	kind varchar(16) not null
//	last_id bigint unsigned not null default 0
//	last_read_at datetime null
//	updated_at datetime null
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore crash-consistency strategy. last_read_at / updated_at are nullable
// exactly as v11 declares them; the two primary-key kinds never populate
// last_read_at (it is NULL on their rows) and the playfail kind populates it on
// first read.
var adminUnreadCursorUp = []string{
	`CREATE TABLE IF NOT EXISTS admin_unread_cursor (
  admin_id INT UNSIGNED NOT NULL COMMENT '管理员 ID',
  kind VARCHAR(16) NOT NULL COMMENT 'comment/gbook/report/playfail',
  last_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已读到的最大主键（comment/gbook/report）',
  last_read_at DATETIME NULL DEFAULT NULL COMMENT '已读时刻（playfail）',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  PRIMARY KEY (admin_id, kind)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='后台未读提醒读游标（每管理员每类一行）'`,
}

// adminUnreadCursorDown undoes the admin_unread_cursor table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var adminUnreadCursorDown = []string{
	`DROP TABLE IF EXISTS admin_unread_cursor`,
}

// Migrations returns the D12 admin_unread_cursor migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      adminUnreadCursorUp,
			Down:    adminUnreadCursorDown,
		},
	}
}
