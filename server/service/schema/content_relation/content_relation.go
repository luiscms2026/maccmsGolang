// Package contentrelation implements the D03 catalog schema slice for the
// `content_relation` (内容互关联) table: an explicit, versioned DDL migration
// (NOT GORM AutoMigrate) consumed by the shared
// server/service/schema/versionledger service. It is the wiring bridge between
// the F00 version ledger and the D03 content-relation services
// (server/service/catalog/relations for the normalization + write-back slice,
// server/service/catalog/topic for the related-content read model), whose
// Store interfaces read and write this table but deliberately do not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// class and themedisplay — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the `content_relation` block of v11
// database/migrations/20260910000003_create_taxonomy_tables.php:90
// structurally (columns, types, widths, defaults, PK, UNIQUE KEY uk_rel,
// KEY idx_dst, InnoDB / utf8mb4_0900_ai_ci). There is no later ALTER touching
// content_relation, so nothing is merged — the single CREATE TABLE produces
// the final shape.
//
// v11 facts preserved (domains/03-catalog.md §B, tables.tsv:46,
// ContentRelationService::write/read):
//
//   - UNIQUE KEY uk_rel (src_mid, src_id, dst_mid, dst_id, dst_name): the
//     five-tuple is globally unique per relation — the constraint that
//     backstops the check-then-insert race window when a source's relations
//     are replaced (delete-then-insert, mirroring v11
//     ContentRelationService::write()).
//   - dst_id INT UNSIGNED DEFAULT 0: 0 = 仅有名称 (name-only target that
//     failed to match a real row during migration); dst_name is the v10
//     free-text name carried over as dst_id=0. The two target forms (ID form
//     {dst_mid, dst_id} and name form {dst_mid, dst_name}) coexist — exactly
//     v11's two-shape model, not a single-column unification.
//   - no created_at / updated_at column: the relation is a pure join row
//     ordered by sort; v11 ContentRelationService::write inserts only
//     src_mid/src_id/dst_mid/dst_id/dst_name/sort.
//   - no soft-delete column (no recycled_at / deleted_at): v11 replaces a
//     source's relations by delete-then-insert in the caller's transaction.
//   - KEY idx_dst (dst_mid, dst_id) is the only secondary (non-unique) index
//     besides the primary key and uk_rel.
//
// The same v11 migration file also creates type / type_i18n / tag / content_tag
// / content_class / class — each an independent F slice, so this slice does
// not claim 20260910000003 as its ledger version (see Version below). The
// integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
package contentrelation

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the content_relation table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104, and the D03 siblings already numbered in the
// 202609250001xx block — art 20260925000113, class 20260925000114). It does
// NOT mirror the v11 migration number 20260910000003 — that number is shared
// by six sibling tables (type / type_i18n / tag / content_tag / content_class /
// content_relation) from the same v11 file, and it predates the versions
// already applied in businessMigrations, so reusing it would collide and would
// be a backward gap-fill (rejected by versionledger, same reasoning as
// service/schema/collect and service/schema/class). Cross-reference to v11 is
// by table shape and migration name, not by ledger version number; the final
// number is the integrator's to assign during serial wiring (编号保留给整合人).
const Version = 20260925000115

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns (the v11 CreateTaxonomyTables migration creates seven
// tables; this slice owns `content_relation` only).
const migrationName = "create_content_relation_table"

// contentRelationUp is the MySQL 8.4 DDL for `content_relation`, structurally
// identical to the content_relation block of v11
// 20260910000003_create_taxonomy_tables.php:90:
//
//	PK id (unsigned bigint auto-increment)
//	src_mid tinyint unsigned not null
//	src_id int unsigned not null
//	dst_mid tinyint unsigned not null
//	dst_id int unsigned not null default 0 (0=name-only)
//	dst_name varchar(255) not null default ''
//	sort smallint unsigned not null default 0
//	UNIQUE KEY uk_rel (src_mid, src_id, dst_mid, dst_id, dst_name)
//	KEY idx_dst (dst_mid, dst_id)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var contentRelationUp = []string{
	`CREATE TABLE IF NOT EXISTS content_relation (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '关联 ID',
  src_mid TINYINT UNSIGNED NOT NULL COMMENT '来源模块',
  src_id INT UNSIGNED NOT NULL COMMENT '来源内容 ID',
  dst_mid TINYINT UNSIGNED NOT NULL COMMENT '目标模块',
  dst_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=仅有名称、迁移时未匹配到实体',
  dst_name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '保留 v10 原始名称串中的单项，不丢数据',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '保留原逗号串中的顺序',
  PRIMARY KEY (id),
  UNIQUE KEY uk_rel (src_mid, src_id, dst_mid, dst_id, dst_name),
  KEY idx_dst (dst_mid, dst_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容互关联（v10 *_rel_vod / *_rel_art / topic_rel_* 逗号串拆出）'`,
}

// contentRelationDown undoes the content_relation table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var contentRelationDown = []string{
	`DROP TABLE IF EXISTS content_relation`,
}

// Migrations returns the D03 content_relation migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      contentRelationUp,
			Down:    contentRelationDown,
		},
	}
}
