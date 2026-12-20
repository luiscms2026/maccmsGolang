// Package website_i18n implements the D03 schema slice for the single
// `website_i18n` table (网址导航译文): an explicit, versioned DDL migration
// (NOT GORM AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// website_i18n is the translation table of the D03 website directory
// (server/service/catalog/website — the `website` main table) and the
// KindWebsite member of the shared multi-language layer
// (server/service/catalog/i18n — table `website_i18n` / FKColumn
// `website_id`, the shared fallback & hreflang logic). Those consumers bind
// Store/Translation interfaces against this table but deliberately do not
// create it: the F00 version ledger owns the table lifecycle.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect, service/schema/actor and the D03 i18n siblings
// (actor_i18n / topic_i18n / type_i18n) — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back,
// and would silently drift the table away from the v11 shape.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (the website_i18n block, line 232), and a later ALTER
// database/migrations/20261010110001_add_v10_fields_to_content_i18n.php adds
// five v10-translatable columns (area / language / tag / class / remarks).
// Following the established convention (service/schema/vod,
// service/schema/collect, service/schema/actor, service/schema/actor_i18n,
// service/schema/topic_i18n), the ALTER is merged into the CREATE so a single
// CREATE TABLE produces the final v11 table shape (domains/03-catalog.md §A3;
// table-owners.tsv row 44 flags website_i18n as "保持业务语义，需核增量" — the
// increment being this ALTER).
//
// v11 facts preserved:
//   - composite PRIMARY KEY (website_id, lang): one translation row per
//     website per language;
//   - name is VARCHAR(60) (narrower than actor_i18n.name's 255 — it matches
//     the main website.name width, see service/catalog/website nameMaxLen=60);
//   - content is MEDIUMTEXT NULL (v11 `text` with limit 16777215, matching
//     service/catalog/website contentMaxBytes=16777215), source defaults to
//     'manual', status is 0=机翻未校对 / 1=人工已校对;
//   - there is NO secondary index, NO unique key other than the primary key,
//     and NO foreign key (the v11 website_i18n block calls only ->create()
//     with no addIndex);
//   - the five merged ALTER columns are all VARCHAR(255) NOT NULL with an
//     empty-string default (v10 translations lived in a JSON blob without
//     per-field length limits, so the v11 ALTER deliberately widens them past
//     the main-table widths — e.g. website.area is VARCHAR(20) but
//     website_i18n.area is VARCHAR(255)). The column is named `language` (not
//     `lang`) because the i18n table's `lang` is already the language-code
//     primary-key column (v10 *_lang translatable field).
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
package website_i18n

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000007, which the sibling actor slice
// (server/service/schema/actor, task F01103) already claims — that v11 file
// creates thirteen tables (actor, actor_i18n, role, role_i18n, topic,
// topic_i18n, website, website_i18n, live_category, live, live_url, live_i18n,
// link), each an independent F slice. Reusing 20260910000007 here would
// collide with actor; the ALTER 20261010110001 is shared by six *_i18n tables.
// There is therefore no unique v11 timestamp for website_i18n alone, so — like
// service/schema/collect's continuing versions — this slice uses a
// strictly-greater ledger-ordering-only version: greater than the already-wired
// head ai_response_feedback (20261016118102), greater than the sibling topic
// (20261016118103), topic_i18n (20261016118104) and website
// (20261016118105) slices, and distinct from the member-domain slices
// user_oauth/user_record/visit (20261016118106–8). It does not change the v11
// structural correspondence documented above, and the integrator owns the
// final serial numbering (编号保留给整合人).
const Version = 20261016118109

const migrationName = "create_website_i18n"

// websiteI18nTableUp is the MySQL 8.4 DDL for `website_i18n`, the final v11
// shape after merging the five 20261010110001 ALTER columns. Composite PK
// (website_id, lang); no secondary index, no foreign key, no unique key other
// than the primary key.
var websiteI18nTableUp = []string{
	`CREATE TABLE IF NOT EXISTS website_i18n (
  website_id INT UNSIGNED NOT NULL COMMENT '网址 ID -> website.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '该语言下的站点名',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的副标题',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的简介',
  content MEDIUMTEXT NULL DEFAULT NULL COMMENT '该语言下的站点介绍',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '译文状态 0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  area VARCHAR(255) NOT NULL DEFAULT '' COMMENT '地区译文（20261010110001 ALTER 合并）',
  language VARCHAR(255) NOT NULL DEFAULT '' COMMENT '语言译文（v10 *_lang；不叫 lang——lang 是语言代码主键列，20261010110001 ALTER 合并）',
  tag VARCHAR(255) NOT NULL DEFAULT '' COMMENT '标签译文（逗号分隔，v10 *_tag，20261010110001 ALTER 合并）',
  class VARCHAR(255) NOT NULL DEFAULT '' COMMENT '扩展分类译文（逗号分隔，v10 *_class，20261010110001 ALTER 合并）',
  remarks VARCHAR(255) NOT NULL DEFAULT '' COMMENT '备注译文（20261010110001 ALTER 合并）',
  PRIMARY KEY (website_id, lang)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='网址导航译文'`,
}

// websiteI18nTableDown undoes website_i18n (reversible).
var websiteI18nTableDown = []string{
	`DROP TABLE IF EXISTS website_i18n`,
}

// Migrations returns the D03 website_i18n schema migration as a
// single-element, ascending list. It is the single, actually-callable
// registration entry for this package: the integrator concatenates the result
// into its serial DDL ordering and applies it with versionledger.Service.Up.
// The table is created by explicit DDL, never by GORM AutoMigrate, and no
// business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      websiteI18nTableUp,
			Down:    websiteI18nTableDown,
		},
	}
}
