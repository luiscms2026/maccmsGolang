// Package arti18n implements the D03 schema slice for the art_i18n translation
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service. It is the wiring
// bridge between the F00 version ledger and the D03 article translations, whose
// GORM adapter (server/service/catalog/i18n) reads and writes the (art_id, lang)
// composite-primary-key rows but deliberately does not create the table.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/openapp
// and service/schema/vod — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape (e.g. add columns the v11
// migration never declared).
//
// The DDL mirrors v11 database/migrations/20260910000005_create_art_tables.php
// (the art_i18n block, :72), structurally identical to the base v11 shape: the
// composite PRIMARY KEY (art_id, lang), the translatable columns
// name/sub/blurb/remarks/content plus the status/source/updated_at metadata, and
// KEY idx_lang_name (lang, name(64)).
//
// Out of scope by design (documented in the "需核增量" note of
// docs/reference/raw/table-owners.tsv):
//   - The main `art` table created by the same v11 migration is D03/catalog-
//     owned and is deliberately not created here (this slice owns only
//     art_i18n, matching the vod package's split of vod_search out of
//     create_vod_tables.php).
//   - The later ALTERs 20261010110001 (issue #742: tag/class) and
//     20261010130001 (issue #792: title/note) are NOT merged: they are not in
//     domains/03-catalog.md §B and have no Go consumer yet (the i18n.Translation
//     model carries only name/status/source/updated_at; the art main-table
//     model never reads these i18n columns). This matches the vod package's
//     treatment of vod_i18n, which likewise keeps the issue-#742 v10-field
//     ALTER out of the create statement until a Go consumer lands.
//
// Column type conventions follow service/schema/vod's vod_i18n: art_id stays
// INT UNSIGNED (v11 integer unsigned; the Go art model uses int32), lang is
// VARCHAR(12), content is MEDIUMTEXT (v11 text limit 16777215), status is
// TINYINT UNSIGNED, source defaults to 'manual'.
//
// Reentrancy: MySQL DDL is not transactional. The single statement is therefore
// reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply self-heals on a
// later Up re-run, matching versionledger.GormStore's crash-consistency
// strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package arti18n

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the art_i18n table, mirroring v11
// database/migrations/20260910000005_create_art_tables.php (the art_i18n block)
// for cross-reference. It must be unique within the integrator's serial
// migration ordering.
const Version = 20260910000005

// migrationName mirrors the v11 migration (the art_i18n block of
// create_art_tables).
const migrationName = "create_art_i18n_table"

// artI18nUp is the MySQL 8.4 DDL for art_i18n, structurally identical to v11
// database/migrations/20260910000005_create_art_tables.php (art_i18n block):
//
//	PK (art_id, lang)
//	art_id INT UNSIGNED NOT NULL -> art.id
//	lang VARCHAR(12) NOT NULL (zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt)
//	name VARCHAR(255) NOT NULL DEFAULT ''
//	sub VARCHAR(255) NOT NULL DEFAULT ''
//	blurb VARCHAR(255) NOT NULL DEFAULT ''
//	remarks VARCHAR(100) NOT NULL DEFAULT ''
//	content MEDIUMTEXT NULL DEFAULT NULL
//	status TINYINT UNSIGNED NOT NULL DEFAULT 0 (0=机翻未校对 1=人工已校对)
//	source VARCHAR(10) NOT NULL DEFAULT 'manual' (manual/mt)
//	updated_at DATETIME NULL DEFAULT NULL
//	KEY idx_lang_name (lang, name(64))
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var artI18nUp = []string{
	`CREATE TABLE IF NOT EXISTS art_i18n (
  art_id INT UNSIGNED NOT NULL COMMENT '文章 ID -> art.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的标题',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的副标题',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的简介',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '该语言下的备注',
  content MEDIUMTEXT NULL DEFAULT NULL COMMENT '该语言下的正文',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '译文状态 0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  tag VARCHAR(255) NOT NULL DEFAULT '' COMMENT '标签译文（逗号分隔，v10 *_tag，20261010110001 ALTER 合并）',
  class VARCHAR(255) NOT NULL DEFAULT '' COMMENT '扩展分类译文（逗号分隔，v10 *_class，20261010110001 ALTER 合并）',
  title MEDIUMTEXT NULL DEFAULT NULL COMMENT '分页小节标题译文（$$$ 分隔，同 art.title，20261010130001 ALTER 合并）',
  note MEDIUMTEXT NULL DEFAULT NULL COMMENT '分页小节备注译文（$$$ 分隔，同 art.note，20261010130001 ALTER 合并）',
  PRIMARY KEY (art_id, lang),
  KEY idx_lang_name (lang, name(64))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='文章译文（v10 mac_content_lang content_type=art）'`,
}

// artI18nDown undoes the art_i18n table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var artI18nDown = []string{
	`DROP TABLE IF EXISTS art_i18n`,
}

// Migrations returns the D03 art_i18n migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      artI18nUp,
			Down:    artI18nDown,
		},
	}
}
