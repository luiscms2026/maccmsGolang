// Package class implements the D03 catalog schema slice for the `class`
// (扩展分类字典) table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D03
// extended-class dictionary service (server/service/catalog/classes), whose
// Store reads and writes this table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod
// and themedisplay — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the `class` block of v11
// database/migrations/20260910000003_create_taxonomy_tables.php:73
// structurally (columns, types, widths, defaults, PK, UNIQUE KEY uk_mid_name,
// InnoDB / utf8mb4_0900_ai_ci). There is no later ALTER touching `class`, so
// nothing is merged — the single CREATE TABLE produces the final shape.
//
// v11 facts preserved (domains/03-catalog.md §A2 / §B, tables.tsv:36):
//
//   - UNIQUE KEY uk_mid_name (mid, name): the (mid, name) pair is globally
//     unique per module — the constraint the classes service maps to
//     class_name_duplicate (ErrClassNameDuplicate) and that backstops the
//     check-then-insert race window on Create/Update.
//   - mid TINYINT UNSIGNED DEFAULT 0: 0 = 通用 (generic, shared across
//     modules); ALLOWED_MID is {0,1,2,3,8,9,11,12} (KlassService::ALLOWED_MID).
//     This differs from content_class.mid / type.mid (default 1): class admits
//     the mid=0 generic dictionary.
//   - no updated_at column: the dictionary row only tracks created_at (首次
//     出现时间); v11 KlassService::create writes name/mid/use_count/created_at
//     and update rewrites name/mid in place without a timestamp.
//   - no soft-delete column (no recycled_at / deleted_at): v11 KlassService::
//     delete is a physical DELETE guarded only by the content_class in-use
//     check (class_in_use).
//   - no secondary (non-unique) index: uk_mid_name is the only index besides
//     the primary key (contrast tag, which has idx_use_count).
//
// The same v11 migration file also creates type / type_i18n / tag / content_tag
// / content_class / content_relation — each an independent F slice, so this
// slice does not claim 20260910000003 as its ledger version (see Version
// below). The integrator (serial wiring) concatenates Migrations() into the
// ordered migration list it feeds versionledger.Service.Up; this package only
// supplies the slice and does not run it, write business data, or register
// itself into initialize.businessMigrations (that wiring is the integrator's
// job).
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
package class

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the class table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104). It does NOT mirror the v11 migration number 20260910000003
// — that number is shared by six sibling tables (type / type_i18n / tag /
// content_tag / content_class / content_relation) from the same v11 file, and
// it predates the versions already applied in businessMigrations, so reusing
// it would collide and would be a backward gap-fill (rejected by
// versionledger, same reasoning as service/schema/collect and
// service/jobs/schedule). Cross-reference to v11 is by table shape and
// migration name, not by ledger version number; the final number is the
// integrator's to assign during serial wiring (编号保留给整合人).
const Version = 20260925000114

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns (the v11 CreateTaxonomyTables migration creates seven
// tables; this slice owns `class` only).
const migrationName = "create_class_table"

// classUp is the MySQL 8.4 DDL for `class`, structurally identical to the class
// block of v11 20260910000003_create_taxonomy_tables.php:73:
//
//	PK id (unsigned int auto-increment)
//	name varchar(60) not null default ''
//	mid tinyint unsigned not null default 0 (0=通用)
//	use_count int unsigned not null default 0
//	created_at datetime null (no updated_at)
//	UNIQUE KEY uk_mid_name (mid, name)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var classUp = []string{
	`CREATE TABLE IF NOT EXISTS class (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '扩展分类 ID',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '扩展分类名',
  mid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '所属模块，0=通用',
  use_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '被引用次数，内容迁移完后统一重算',
  created_at DATETIME NULL DEFAULT NULL COMMENT '首次出现时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_mid_name (mid, name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='扩展分类字典（v10 各表 *_class 逗号串拆出）'`,
}

// classDown undoes the class table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var classDown = []string{
	`DROP TABLE IF EXISTS class`,
}

// Migrations returns the D03 class migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      classUp,
			Down:    classDown,
		},
	}
}
