// Package link_i18n implements the D03 catalog schema slice for the single
// `link_i18n` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// link_i18n is the 友链译文 (friend-link translation) table written and read
// by the D03 catalog links service (server/service/catalog/links, v11
// LinkService / app/common/service/LinkService.php), which binds its Store
// against this table but deliberately does not create it: the F00 version
// ledger owns the table lifecycle.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect and service/schema/actor_i18n — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate/out-of-
// order versions, roll back the head). GORM AutoMigrate has no version
// ledger, cannot roll back, and would silently drift the table away from the
// v11 shape.
//
// v11 source: the CREATE lives in the dedicated single-table migration
// database/migrations/20260929000301_create_link_i18n_table.php (the whole
// file creates exactly link_i18n; unlike the six sibling *_i18n tables
// bundled inside 20260910000007, link_i18n has its own unique v11 timestamp,
// so this package reuses it directly as the ledger version).
//
// v11 facts preserved:
//   - composite PRIMARY KEY (link_id, lang): one translation row per link per
//     language, no proxy auto-increment id;
//   - link_i18n is a "thin field set" table like live_i18n: the only
//     translatable field is name, so there is no alias/blurb/content;
//   - name is VARCHAR(60) NOT NULL (empty-string default), deliberately narrower than the
//     ContentI18nRepository default of 255 — it matches the main table
//     link.name width (20260910000007:307 `limit => 60`), the same
//     $maxLengthOverrides narrowing used by website_i18n.name;
//   - status is TINYINT UNSIGNED NOT NULL DEFAULT 0 (0=机翻未校对 /
//     1=人工已校对), source VARCHAR(10) NOT NULL DEFAULT 'manual';
//   - there is no secondary index and no foreign key — the composite PK alone
//     supports prefix lookups by link_id, and cascading delete is performed in
//     the links service application layer (server/service/catalog/links
//     Delete/DeleteMany), matching LinkService's pattern.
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
package link_i18n

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration. The v11
// CREATE migration 20260929000301_create_link_i18n_table.php is a dedicated
// single-table file, so — unlike service/schema/actor_i18n, whose table is
// bundled with six others in 20260910000007 — this package reuses the unique
// v11 timestamp directly. It must be unique within the integrator's serial
// migration ordering (the integrator owns the final serial numbering, 编号
// 保留给整合人).
const Version = 20260929000301

const migrationName = "create_link_i18n"

// linkI18nTableUp is the MySQL 8.4 DDL for `link_i18n`, structurally identical
// to v11 database/migrations/20260929000301_create_link_i18n_table.php:
// composite PK (link_id, lang), thin field set (name only), name VARCHAR(60)
// matching link.name, no secondary index, no foreign key.
var linkI18nTableUp = []string{
	`CREATE TABLE IF NOT EXISTS link_i18n (
  link_id INT UNSIGNED NOT NULL COMMENT '友情链接 ID -> link.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '该语言下的链接名称',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '译文状态 0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  PRIMARY KEY (link_id, lang)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='友情链接译文'`,
}

// linkI18nTableDown undoes link_i18n (reversible).
var linkI18nTableDown = []string{
	`DROP TABLE IF EXISTS link_i18n`,
}

// Migrations returns the D03 link_i18n schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      linkI18nTableUp,
			Down:    linkI18nTableDown,
		},
	}
}
