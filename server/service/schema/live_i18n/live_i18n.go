// Package live_i18n implements the D13 schema slice for the single
// `live_i18n` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect and service/schema/actor_i18n — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate/
// out-of-order versions, roll back the head). GORM AutoMigrate has no version
// ledger, cannot roll back, and would silently drift the table away from the
// v11 shape. The live-domain GORM models (service/live/gorm, LiveI18n) only
// AutoMigrate in local SQLite contract tests; production has no DDL for them,
// which this slice supplies.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (the live_i18n block, line 292). Unlike actor_i18n, there is NO later ALTER
// for live_i18n: the 20261010110001_add_v10_fields_to_content_i18n.php ALTER
// covers only vod_i18n / art_i18n / manga_i18n / actor_i18n / website_i18n /
// topic_i18n (live_i18n is deliberately absent — v10 live translations were
// never carried in mac_content_lang), so the single CREATE TABLE already
// produces the final v11 table shape (domains/13-live.md §B).
//
// v11 facts preserved (domains/13-live.md §B; the same thin-field-set shape as
// website_i18n, per the 20260929000301 link_i18n migration comment):
//   - composite PRIMARY KEY (live_id, lang): one translation row per channel
//     per language;
//   - NO secondary index — the composite PK alone supports the by-live_id
//     prefix scan (same as website_i18n);
//   - content is TEXT NULL (nullable), source defaults to 'manual',
//     status is 0=机翻未校对 / 1=人工已校对;
//   - NO foreign key (the application layer cascades live_i18n on channel
//     delete, LiveService::delete) and NO unique key other than the primary
//     key;
//   - NO soft delete (recycled_at / GORM deleted_at): live_i18n is physically
//     deleted with its parent live channel, per 13-live.md "无回收站，直接
//     物理删除".
//
// Version uniqueness: the v11 CREATE migration 20260910000007 is shared by
// thirteen tables (actor / actor_i18n / role / role_i18n / topic / topic_i18n
// / website / website_i18n / live_category / live / live_url / live_i18n /
// link), each an independent F slice; the actor slice already claims
// 20260910000007. There is therefore no unique v11 timestamp for live_i18n
// alone, so — like service/schema/actor_i18n's and service/schema/collect's
// continuing versions — this slice uses a strictly-greater ledger-ordering-only
// version. It does not change the v11 structural correspondence documented
// above, and the integrator owns the final serial numbering (编号保留给整合人).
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
package live_i18n

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000007, which the sibling actor slice
// (server/service/schema/actor, task F01103) already claims — that v11 file
// creates thirteen tables, each an independent F slice. There is no unique v11
// timestamp for live_i18n alone, so this slice uses a strictly-greater
// ledger-ordering-only version (same convention as actor_i18n's
// 20260925000106); the integrator owns the final serial numbering.
const Version = 20260925000113

const migrationName = "create_live_i18n"

// liveI18nTableUp is the MySQL 8.4 DDL for `live_i18n`, the final v11 shape.
// Composite PK (live_id, lang); no secondary index, no foreign key, no unique
// key other than the primary key, no soft delete.
var liveI18nTableUp = []string{
	`CREATE TABLE IF NOT EXISTS live_i18n (
  live_id INT UNSIGNED NOT NULL COMMENT '直播频道 ID -> live.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的频道名',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的副标题',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的简介',
  content TEXT NULL DEFAULT NULL COMMENT '该语言下的频道介绍',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '译文状态 0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  PRIMARY KEY (live_id, lang)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='直播频道译文'`,
}

// liveI18nTableDown undoes live_i18n (reversible).
var liveI18nTableDown = []string{
	`DROP TABLE IF EXISTS live_i18n`,
}

// Migrations returns the D13 live_i18n schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      liveI18nTableUp,
			Down:    liveI18nTableDown,
		},
	}
}
