// Package type_i18n implements the D03 schema slice for the single
// `type_i18n` table (分类译文): an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect, service/schema/actor_i18n and the D03 sibling
// slices (class / content_class / content_tag / content_relation) — the F00
// version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has
// no version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000003_create_taxonomy_tables.php (the type_i18n
// block, lines 43-53), and two later ALTERs
// database/migrations/20261001000301_add_missing_content_i18n_storage.php and
// database/migrations/20261002003101_add_extend_to_type_i18n.php add the same
// `extend` JSON column (the second is the more specific, final wording:
// '该语言下的分类扩展字段展示文案'). Following the established convention
// (service/schema/vod, service/schema/collect, service/schema/actor_i18n,
// service/schema/content_class), the ALTER is merged into the CREATE so a
// single CREATE TABLE produces the final v11 table shape
// (domains/03-catalog.md §B; table-owners.tsv row 42 flags type_i18n as
// "需核增量" — the increment being this extend column).
//
// v11 facts preserved:
//   - composite PRIMARY KEY (type_id, lang): one translation row per type per
//     language;
//   - type_id SMALLINT UNSIGNED NOT NULL (分类 ID -> type.id);
//   - name is VARCHAR(60) NOT NULL with an empty-string default (matches the
//     main type.name width), seo_key/seo_des/seo_title are VARCHAR(255) NOT
//     NULL with an empty-string default;
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 0 (0=机翻未校对 1=人工已校对),
//     source VARCHAR(10) NOT NULL DEFAULT 'manual' (manual|mt), updated_at
//     DATETIME NULL;
//   - extend JSON NULL DEFAULT NULL (merged ALTER column);
//   - there is NO secondary index, no foreign key and no unique key other than
//     the composite primary key (v11 declares none for this table).
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package type_i18n

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000003, which the sibling type slice
// (server/service/schema/type, task F01250) already claims — that v11 file
// creates seven tables (type, type_i18n, tag, content_tag, class,
// content_class, content_relation), each an independent F slice. Reusing
// 20260910000003 here would collide with type and predates the versions
// already applied in businessMigrations (a backward gap-fill, rejected by
// versionledger). There is therefore no unique v11 timestamp for type_i18n
// alone, so — like service/schema/collect's continuing versions and the D03
// siblings — this slice uses a strictly-greater ledger-ordering-only version
// in the 202609250001xx block (art 20260925000113, class 20260925000114,
// content_relation 20260925000115, content_class 20260925000116, content_tag
// 20260925000117; type 20260925000118, type_i18n 20260925000119, tag
// 20260925000120). It does not change the v11 structural correspondence
// documented above, and the integrator owns the final serial numbering
// (编号保留给整合人).
const Version = 20260925000119

const migrationName = "create_type_i18n_table"

// typeI18nTableUp is the MySQL 8.4 DDL for `type_i18n`, the final v11 shape
// after merging the `extend` JSON column from
// 20261002003101_add_extend_to_type_i18n.php. Composite PK (type_id, lang);
// no secondary index, no foreign key, no unique key other than the primary key.
var typeI18nTableUp = []string{
	`CREATE TABLE IF NOT EXISTS type_i18n (
  type_id SMALLINT UNSIGNED NOT NULL COMMENT '分类 ID -> type.id',
  lang VARCHAR(12) NOT NULL COMMENT 'zh-Hans zh-Hant en ja ko de es fr pt',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '该语言下的分类名称',
  seo_key VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'SEO keywords',
  seo_des VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'SEO description',
  seo_title VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'SEO 标题',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT 'manual|mt',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  extend JSON NULL DEFAULT NULL COMMENT '该语言下的分类扩展字段展示文案（20261002003101 ALTER 合并）',
  PRIMARY KEY (type_id, lang)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='分类译文'`,
}

// typeI18nTableDown undoes type_i18n (reversible).
var typeI18nTableDown = []string{
	`DROP TABLE IF EXISTS type_i18n`,
}

// Migrations returns the D03 type_i18n schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      typeI18nTableUp,
			Down:    typeI18nTableDown,
		},
	}
}
