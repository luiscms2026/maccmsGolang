// Package vod_i18n implements the D02 schema slice for the single `vod_i18n`
// table (影片译文): an explicit, versioned DDL migration (NOT GORM AutoMigrate)
// consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// vod_i18n is the translation table of the vod entity: one row per
// (vod_id, lang), the v10 mac_content_lang JSON (content_type=vod) exploded
// into a normalized per-language table. It is written by the vod entity write
// path (service/vod/entity.writeI18n — delete-then-insert, service.go:540),
// read by service/vod/publicstore / querystore (public.read / query read via
// GORM — one row per (vod, lang), selected for the requested language), and
// physically deleted by service/vod/deletecascade (拆表物理删除). All of those
// consumers bind Store/GORM models against this table but deliberately do not
// create it: the F00 version ledger owns the table lifecycle.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect, service/schema/actor and service/schema/vod_plot —
// the F00 version ledger owns the full business-table lifecycle (apply in
// ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// v11 source: the CREATE lives at
// database/migrations/20260910000004_create_vod_tables.php:103-115 (the
// vod_i18n block). That single v11 file creates eleven tables — the ten vod
// tables plus vod_search — each split into an independent F slice by wave-13
// (this package owns vod_i18n only). A later ALTER
// database/migrations/20261010110001_add_v10_fields_to_content_i18n.php adds
// six v10-translatable columns (tag / class / area / language / version /
// state, all VARCHAR(255) NOT NULL with an empty-string default). Following
// the established convention (service/schema/actor_i18n,
// service/schema/website_i18n,
// service/schema/topic_i18n, service/schema/type_i18n), that ALTER is merged
// into the CREATE so a single CREATE TABLE already produces the final v11
// table shape (domains/02-vod.md §B; table-owners.tsv flags vod_i18n as
// "需核增量" — the increment being this ALTER).
//
// v11 facts preserved (domains/02-vod.md §B; VodService::I18N_FIELDS
// ['name','sub','blurb','remarks','content','tag','class','area','language',
// 'version','state']):
//
//   - composite PRIMARY KEY (vod_id, lang) — one translation row per vod per
//     language, no surrogate auto-increment id;
//   - vod_id INT UNSIGNED NOT NULL (影片 ID -> vod.id, no default, no foreign
//     key);
//   - lang VARCHAR(12) NOT NULL (语言代码
//     zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt);
//   - name/sub/blurb VARCHAR(255) NOT NULL, empty-string default (该语言
//     下的片名/副标题/简介); remarks VARCHAR(100) NOT NULL, empty-string
//     default;
//   - content MEDIUMTEXT NULL DEFAULT NULL (v11 `text limit 16777215` = 16 MiB
//     MEDIUMTEXT, nullable with NULL default);
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 0 (0=机翻未校对 1=人工已校对);
//   - source VARCHAR(10) NOT NULL DEFAULT 'manual' (译文来源 manual=人工
//     mt=机器翻译);
//   - updated_at DATETIME NULL DEFAULT NULL (译文更新时间 — this table DOES
//     carry updated_at, unlike vod_plot/vod_play_*);
//   - the six merged ALTER columns (tag / class / area / language / version /
//     state) are all VARCHAR(255) NOT NULL with an empty-string default — v10
//     translations lived
//     in a JSON blob without per-field length limits, so the v11 ALTER
//     deliberately widens them past the main-table widths (area 20 → 255,
//     version/state 30 → 255). `language` is the 语言译文 column — NOT the
//     language code, which is the `lang` PK column;
//   - secondary non-unique index idx_lang_name (lang, name(64)) — the v11
//     `addIndex(['lang','name'], ['name'=>'idx_lang_name','limit'=>['name'=>64]])`;
//   - no foreign key, no soft-delete column (recycled_at lives only on the vod
//     main table — 拆表/关联表物理删除, domains/02-vod.md §B), no
//     created_at (v11 does not declare it on this table).
//
// Lockstep note: the production GORM model server/service/vod/entity/models.go
// (VodI18n, lines 122-137) and its I18nEntry (entity/service.go) currently bind
// only the ten base columns. The six 20261010110001 columns must be added
// there too (F01265 scope) before wiring, so the schema slice and the model
// stay in lockstep — wiring a write path against the old model would fail with
// `Unknown column` on the six v10 fields.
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
package vod_i18n

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000004, which is the same file that
// creates the other ten vod-domain tables (vod, vod_i18n, vod_person,
// vod_play_source, vod_play_url, vod_down_source, vod_down_url, vod_plot,
// vod_audit_rule, vod_play_fail, vod_search) — each an independent F slice.
// Reusing 20260910000004 here would collide with the vod main-table slice
// (task F01265); the ALTER 20261010110001 is shared by six *_i18n tables.
// There is therefore no unique v11 timestamp for vod_i18n alone, and the v11
// timestamps predate the wired head (ai_response_feedback 20261016118102), so
// — like service/schema/vod_play_fail's, service/schema/vod_play_source's,
// service/schema/vod_plot's and service/schema/vod_play_url's continuing
// versions — this slice uses a strictly-greater ledger-ordering-only version.
// It is greater than the already-committed same-family continuing versions
// vod_play_fail 20261220000004 / vod_play_source 20261220000005 /
// vod_audit_rule 20261220000005 / vod_plot 20261220000006 /
// vod_play_url 20261220000007, and also greater than the not-yet-integrated
// vod_down_source / vod_audit_rule_hit (20261220000008) and vod_down_url
// (20261220000009) siblings, so it does not collide with any of them. It does
// not change the v11 structural correspondence documented above, and the
// integrator owns the final serial numbering (编号保留给整合人).
const Version = 20261220000010

// migrationName mirrors the vod_i18n half of the v11 migration
// 20260910000004_create_vod_tables.php (the vod slice owns the ten-table half;
// each per-table F slice narrows the name to its single table).
const migrationName = "create_vod_i18n"

// vodI18nTableUp is the MySQL 8.4 DDL for `vod_i18n`, the final v11 shape after
// merging the six 20261010110001 ALTER columns. Composite PK (vod_id, lang);
// secondary non-unique index idx_lang_name (lang, name(64)); no surrogate
// auto-increment id, no foreign key, no soft-delete column, no created_at
// (updated_at IS present).
var vodI18nTableUp = []string{
	`CREATE TABLE IF NOT EXISTS vod_i18n (
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的片名',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的副标题',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的简介',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '该语言下的备注',
  content MEDIUMTEXT NULL DEFAULT NULL COMMENT '该语言下的详细介绍',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  tag VARCHAR(255) NOT NULL DEFAULT '' COMMENT '标签译文（逗号分隔，v10 *_tag，20261010110001 ALTER 合并）',
  class VARCHAR(255) NOT NULL DEFAULT '' COMMENT '扩展分类译文（逗号分隔，v10 *_class，20261010110001 ALTER 合并）',
  area VARCHAR(255) NOT NULL DEFAULT '' COMMENT '地区译文（20261010110001 ALTER 合并）',
  language VARCHAR(255) NOT NULL DEFAULT '' COMMENT '语言译文（v10 *_lang；不叫 lang——译文表的 lang 是语言代码主键列，20261010110001 ALTER 合并）',
  version VARCHAR(255) NOT NULL DEFAULT '' COMMENT '版本译文（20261010110001 ALTER 合并）',
  state VARCHAR(255) NOT NULL DEFAULT '' COMMENT '资源状态译文（20261010110001 ALTER 合并）',
  PRIMARY KEY (vod_id, lang),
  KEY idx_lang_name (lang, name(64))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片译文（v10 mac_content_lang 中 content_type=vod 的 JSON 展开）'`,
}

// vodI18nTableDown undoes the vod_i18n table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var vodI18nTableDown = []string{
	`DROP TABLE IF EXISTS vod_i18n`,
}

// Migrations returns the D02 vod_i18n schema migration as a single-element
// slice. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      vodI18nTableUp,
			Down:    vodI18nTableDown,
		},
	}
}
