// Package actor_i18n implements the D03 schema slice for the single
// `actor_i18n` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod and
// service/schema/collect — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (the actor_i18n block, lines 65-75), and a later ALTER
// database/migrations/20261010110001_add_v10_fields_to_content_i18n.php adds
// eight v10-translatable columns (area / birth_area / starsign / school /
// remarks / works / tag / class). Following the established convention
// (service/schema/vod, service/schema/collect, service/schema/access_log),
// the ALTER is merged into the CREATE so a single CREATE TABLE produces the
// final v11 table shape (domains/03-catalog.md §A3; table-owners.tsv row 23
// flags actor_i18n as "需核增量" — the increment being this ALTER).
//
// v11 facts preserved:
//   - composite PRIMARY KEY (actor_id, lang): one translation row per actor
//     per language;
//   - content is TEXT NULL (nullable), source defaults to 'manual',
//     status is 0=机翻未校对 / 1=人工已校对;
//   - the only secondary index is idx_lang_name (lang, name(64)); there is no
//     foreign key and no unique key other than the primary key;
//   - the eight merged ALTER columns are all VARCHAR(255) NOT NULL with an
//     empty-string default (v10 translations lived in a JSON blob without
//     per-field length limits, so the v11 ALTER deliberately widens them past
//     the main-table widths).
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
package actor_i18n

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
// There is therefore no unique v11 timestamp for actor_i18n alone, so — like
// service/schema/collect's continuing versions — this slice uses a
// strictly-greater ledger-ordering-only version. It does not change the v11
// structural correspondence documented above, and the integrator owns the
// final serial numbering (编号保留给整合人).
const Version = 20260925000106

const migrationName = "create_actor_i18n"

// actorI18nTableUp is the MySQL 8.4 DDL for `actor_i18n`, the final v11 shape
// after merging the eight 20261010110001 ALTER columns. Composite PK
// (actor_id, lang); idx_lang_name (lang, name(64)); no foreign key, no unique
// key other than the primary key.
var actorI18nTableUp = []string{
	`CREATE TABLE IF NOT EXISTS actor_i18n (
  actor_id INT UNSIGNED NOT NULL COMMENT '演员 ID -> actor.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的姓名',
  alias VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的别名',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的简介',
  content TEXT NULL DEFAULT NULL COMMENT '该语言下的人物简介',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '译文状态 0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  area VARCHAR(255) NOT NULL DEFAULT '' COMMENT '地区译文（20261010110001 ALTER 合并）',
  birth_area VARCHAR(255) NOT NULL DEFAULT '' COMMENT '出生地译文（v10 actor_birtharea，20261010110001 ALTER 合并）',
  starsign VARCHAR(255) NOT NULL DEFAULT '' COMMENT '星座译文（20261010110001 ALTER 合并）',
  school VARCHAR(255) NOT NULL DEFAULT '' COMMENT '毕业院校译文（20261010110001 ALTER 合并）',
  remarks VARCHAR(255) NOT NULL DEFAULT '' COMMENT '备注译文（20261010110001 ALTER 合并）',
  works VARCHAR(255) NOT NULL DEFAULT '' COMMENT '代表作译文（20261010110001 ALTER 合并）',
  tag VARCHAR(255) NOT NULL DEFAULT '' COMMENT '标签译文（逗号分隔，v10 *_tag，20261010110001 ALTER 合并）',
  class VARCHAR(255) NOT NULL DEFAULT '' COMMENT '扩展分类译文（逗号分隔，v10 *_class，20261010110001 ALTER 合并）',
  PRIMARY KEY (actor_id, lang),
  KEY idx_lang_name (lang, name(64))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='演员译文'`,
}

// actorI18nTableDown undoes actor_i18n (reversible).
var actorI18nTableDown = []string{
	`DROP TABLE IF EXISTS actor_i18n`,
}

// Migrations returns the D03 actor_i18n schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      actorI18nTableUp,
			Down:    actorI18nTableDown,
		},
	}
}
