// Package contentclass implements the D03 catalog schema slice for the
// `content_class` (内容-扩展分类关联) table: an explicit, versioned DDL
// migration (NOT GORM AutoMigrate) consumed by the shared
// server/service/schema/versionledger service. It is the wiring bridge between
// the F00 version ledger and the D03 extended-class association rows
// (server/service/catalog/classes attachIds write-back, class_in_use
// delete-protection and use_count recount), whose Store reads and writes this
// table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay, class, content_relation and content_tag — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// The DDL mirrors the `content_class` block of v11
// database/migrations/20260910000003_create_taxonomy_tables.php:82 (the
// 内容-扩展分类关联 association table of the single CreateTaxonomyTables
// migration — the sibling tables type / type_i18n / tag / class / content_tag /
// content_relation are owned by their own slices). Column order, types, widths,
// nullability, defaults, primary key, indexes, engine, charset, collation and
// table comment mirror v11 exactly. The later
// 20260910000016_fix_mid_comments.php touches content_class.mid COMMENT only
// (restores the correct v10 mac_get_mid_code() mapping 9=role 11=website), and
// the v11 create snapshot already carries that corrected comment, so no ALTER
// is merged — the single CREATE TABLE produces the final shape directly.
//
// Net shape: composite PK (mid, rid, class_id) — no auto-increment id; mid
// TINYINT UNSIGNED NOT NULL (no default); rid INT UNSIGNED NOT NULL (内容 ID，
// 含义随 mid); class_id INT UNSIGNED NOT NULL (扩展分类 ID -> class.id); sort
// SMALLINT UNSIGNED NOT NULL DEFAULT 0 (保留原逗号串中的顺序); KEY idx_class
// (class_id, mid). There are NO foreign keys (matching the repository-wide v11
// style — 不加外键) and NO soft-delete column (the association table is
// hard-deleted when a content row is destroyed or recycled, and its rows are
// the source of truth for class delete-protection (class_in_use) and use_count
// recount).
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
package contentclass

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the content_class table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104, themedisplay 20260925000105) and after the D03 siblings
// already numbered in the 202609250001xx block (art 20260925000113, class
// 20260925000114, content_relation 20260925000115). It does NOT mirror the v11
// migration number 20260910000003 — that number is shared by seven sibling
// tables (type / type_i18n / tag / content_tag / class / content_class /
// content_relation) from the same v11 file, and it predates the versions
// already applied in businessMigrations, so reusing it would collide and would
// be a backward gap-fill (rejected by versionledger, same reasoning as
// service/schema/collect and the D03 siblings). Cross-reference to v11 is by
// table shape and migration name, not by ledger version number; the final
// number is the integrator's to assign during serial wiring (编号保留给整合人).
const Version = 20260925000121

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns (the v11 CreateTaxonomyTables migration creates seven
// tables; this slice owns `content_class` only).
const migrationName = "create_content_class_table"

// contentClassUp is the MySQL 8.4 DDL for `content_class`, structurally
// identical to the content_class block of v11
// 20260910000003_create_taxonomy_tables.php:82 (the mid comment already carries
// the 9=role 11=website correction that 20260910000016_fix_mid_comments.php
// applies, so no ALTER is merged):
//
//	composite PK (mid, rid, class_id) — no auto-increment id
//	mid tinyint unsigned not null (no default)
//	rid int unsigned not null
//	class_id int unsigned not null
//	sort smallint unsigned not null default 0
//	KEY idx_class (class_id, mid)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var contentClassUp = []string{
	`CREATE TABLE IF NOT EXISTS content_class (
  mid TINYINT UNSIGNED NOT NULL COMMENT '模块 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga',
  rid INT UNSIGNED NOT NULL COMMENT '内容 ID（含义随 mid）',
  class_id INT UNSIGNED NOT NULL COMMENT '扩展分类 ID -> class.id',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '保留原逗号串中的顺序',
  PRIMARY KEY (mid, rid, class_id),
  KEY idx_class (class_id, mid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容-扩展分类关联'`,
}

// contentClassDown undoes the content_class table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var contentClassDown = []string{
	`DROP TABLE IF EXISTS content_class`,
}

// Migrations returns the D03 content_class migration in ascending version order
// (a single version). It is the single, actually-callable registration entry
// for this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      contentClassUp,
			Down:    contentClassDown,
		},
	}
}
