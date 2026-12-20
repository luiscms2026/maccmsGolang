// Package topic_i18n implements the D03 schema slice for the single
// `topic_i18n` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// topic_i18n is the 「专题译文」 translation table read and written by the D03
// multi-language layer (server/service/catalog/i18n — KindTopic → table
// topic_i18n / FKColumn topic_id, the shared fallback & hreflang logic) and
// read by the topic recommendation slice
// (server/service/catalog/topicrecommend — the name/sub/blurb translation
// subset). The catalog topic service defers topic_i18n read/write to that i18n
// layer (T28); those consumers bind Store/Translation interfaces against this
// table but deliberately do not create it: the F00 version ledger owns the
// table lifecycle.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect, service/schema/actor and service/schema/actor_i18n —
// the F00 version ledger owns the full business-table lifecycle (apply in
// ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (the topic_i18n block, lines 168-180), and a later ALTER
// database/migrations/20261010130001_add_art_pages_topic_type_to_i18n.php adds
// the v10-translatable `type` column (v10 topic_type, whose source text lives
// in topic.mid_scope). Following the established convention
// (service/schema/vod, service/schema/collect, service/schema/actor,
// service/schema/actor_i18n), the ALTER is merged into the CREATE so a single
// CREATE TABLE produces the final v11 table shape (domains/03-catalog.md §A3;
// table-owners.tsv row 39 flags topic_i18n as "保持业务语义，需核增量" — the
// increment being this ALTER).
//
// v11 facts preserved:
//   - composite PRIMARY KEY (topic_id, lang): one translation row per topic
//     per language;
//   - content is TEXT NULL (nullable), source defaults to 'manual',
//     status is 0=机翻未校对 / 1=人工已校对;
//   - unlike actor_i18n (which carries idx_lang_name), topic_i18n declares NO
//     secondary index, NO unique key other than the primary key, and NO foreign
//     key (the v11 topic_i18n block calls only ->create() with no addIndex);
//   - the single merged ALTER column `type` is VARCHAR(255) NOT NULL with an
//     empty-string default (空串 = 无译文, v10 topic_type was a translatable
//     comma list without per-field length limits).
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
package topic_i18n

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
// collide with actor; the ALTER 20261010130001 is shared with art_i18n. There
// is therefore no unique v11 timestamp for topic_i18n alone, so — like
// service/schema/actor_i18n and service/schema/topic's continuing versions —
// this slice uses a strictly-greater ledger-ordering-only version: greater than
// the already-wired head ai_response_feedback (20261016118102) and greater than
// the sibling topic slice (20261016118103, task F01248). It does not change the
// v11 structural correspondence documented above, and the integrator owns the
// final serial numbering (编号保留给整合人).
const Version = 20261016118104

const migrationName = "create_topic_i18n"

// topicI18nTableUp is the MySQL 8.4 DDL for `topic_i18n`, the final v11 shape
// after merging the single 20261010130001 ALTER column `type`. Composite PK
// (topic_id, lang); no secondary index, no foreign key, no unique key other
// than the primary key.
var topicI18nTableUp = []string{
	`CREATE TABLE IF NOT EXISTS topic_i18n (
  topic_id INT UNSIGNED NOT NULL COMMENT '专题 ID -> topic.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的专题名',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的副标题',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的简介',
  seo_key VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的 SEO keywords',
  seo_des VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的 SEO description',
  seo_title VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的 SEO 标题',
  content TEXT NULL DEFAULT NULL COMMENT '该语言下的专题正文',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '译文状态 0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  type VARCHAR(255) NOT NULL DEFAULT '' COMMENT '专题类型译文（v10 topic_type，原文在 topic.mid_scope，20261010130001 ALTER 合并）',
  PRIMARY KEY (topic_id, lang)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='专题译文'`,
}

// topicI18nTableDown undoes topic_i18n (reversible).
var topicI18nTableDown = []string{
	`DROP TABLE IF EXISTS topic_i18n`,
}

// Migrations returns the D03 topic_i18n schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      topicI18nTableUp,
			Down:    topicI18nTableDown,
		},
	}
}
