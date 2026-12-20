// Package manga_i18n implements the D03 schema slice for the single
// `manga_i18n` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect and the sibling service/schema/actor_i18n — the F00
// version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000006_create_manga_tables.php (the manga_i18n
// block, line 78), and the later ALTER
// database/migrations/20261010110001_add_v10_fields_to_content_i18n.php adds
// two v10-translatable columns (tag / class). Following the established
// convention (service/schema/actor_i18n merges its eight 20261010110001 ALTER
// columns; the vod package likewise bakes later ALTERs into each CREATE), the
// ALTER is merged into the CREATE so a single CREATE TABLE produces the final
// v11 table shape. This is the increment that table-owners.tsv row 34 flags for
// manga_i18n as "需核增量" — the increment being this tag/class ALTER.
//
// v11 facts preserved:
//   - composite PRIMARY KEY (manga_id, lang): one translation row per manga per
//     language;
//   - content is MEDIUMTEXT NULL (v11 text with limit 16777215 — 16 MiB, unlike
//     actor_i18n whose content is plain TEXT), source defaults to 'manual',
//     status is 0=机翻未校对 / 1=人工已校对;
//   - the only secondary index is idx_lang_name (lang, name(64)); there is no
//     foreign key and no unique key other than the primary key (manga_id is a
//     soft reference to manga.id with comment-only semantics, exactly as v11);
//   - the two merged ALTER columns are both VARCHAR(255) NOT NULL with an
//     empty-string default (v10 translations lived in a JSON blob without
//     per-field length limits, so the v11 ALTER deliberately widens them past
//     any main-table width).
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
package manga_i18n

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000006_create_manga_tables.php, which
// creates three tables — manga (line 15, sibling task F01182), manga_i18n
// (line 78, this slice) and manga_chapter (line 92, sibling task F01183). The
// later ALTER 20261010110001 (tag/class) is shared by six *_i18n tables. There
// is therefore no unique v11 timestamp for manga_i18n alone, and the CREATE
// timestamp sorts far below the already-wired businessMigrations head (update
// 20260925000104), so mirroring it would be a backward gap-fill. Like
// service/schema/actor_i18n and service/schema/collect's continuing versions,
// this slice uses a strictly-greater ledger-ordering-only version and
// cross-references v11 by table shape and migration name, not by ledger version
// number.
//
// The v11 file order is manga → manga_i18n → manga_chapter; the sibling
// manga_chapter slice (F01183) already claims 20260925000113. To keep the v11
// ordering, this slice takes 20260925000109 — strictly greater than the wired
// head (20260925000104), below manga_chapter, and clear of the in-tree
// reservations (themedisplay 20260925000105, annex/actor_i18n 20260925000106,
// annex_tool_task 20260925000110, annex_tool_task_row 20260925000111,
// annex_tool_execution 20260925000112). manga_i18n.manga_id soft-references
// manga.id without a foreign key, so the ordering is logical (not functional);
// the integrator owns the final serial numbering (编号保留给整合人) and must
// keep the list strictly ascending and unique when wiring this slice alongside
// the manga / manga_chapter siblings.
const Version = 20260925000109

const migrationName = "create_manga_i18n_table"

// mangaI18nUp is the MySQL 8.4 DDL for `manga_i18n`, the final v11 shape after
// merging the two 20261010110001 ALTER columns (tag / class). Composite PK
// (manga_id, lang); idx_lang_name (lang, name(64)); content is MEDIUMTEXT
// (v11 text limit 16777215); no foreign key, no unique key other than the
// primary key, no auto-increment.
var mangaI18nUp = []string{
	`CREATE TABLE IF NOT EXISTS manga_i18n (
  manga_id INT UNSIGNED NOT NULL COMMENT '漫画 ID -> manga.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的漫画名',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的副标题',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的简介',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '该语言下的备注',
  content MEDIUMTEXT NULL DEFAULT NULL COMMENT '该语言下的详细介绍',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '译文状态 0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  tag VARCHAR(255) NOT NULL DEFAULT '' COMMENT '标签译文（逗号分隔，v10 *_tag，20261010110001 ALTER 合并）',
  class VARCHAR(255) NOT NULL DEFAULT '' COMMENT '扩展分类译文（逗号分隔，v10 *_class，20261010110001 ALTER 合并）',
  PRIMARY KEY (manga_id, lang),
  KEY idx_lang_name (lang, name(64))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='漫画译文'`,
}

// mangaI18nDown undoes manga_i18n (reversible).
var mangaI18nDown = []string{
	`DROP TABLE IF EXISTS manga_i18n`,
}

// Migrations returns the D03 manga_i18n schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      mangaI18nUp,
			Down:    mangaI18nDown,
		},
	}
}
