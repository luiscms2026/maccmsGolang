// Package vod_search implements the D04 schema slice for the single
// `vod_search` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect and service/schema/actor_i18n — the F00 version ledger
// owns the full business-table lifecycle (apply in ascending version order,
// record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape. The
// D04 consumer (server/service/search/l2cache) binds to this table through its
// own GormStore and deliberately does not create it; this slice supplies the
// production DDL.
//
// v11 source: the CREATE lives at
// database/migrations/20260910000004_create_vod_tables.php:217-228 (the
// vod_search block). That single v11 file creates eleven tables — the ten vod
// tables plus vod_search. The sibling vod slice (server/service/schema/vod,
// task D02) already claims ledger version 20260910000004 for its
// VersionVodTables (the ten vod tables), and its docstring explicitly carves
// vod_search out as "D04 search scope, not here". There is therefore no unique
// v11 timestamp for vod_search alone, so — like service/schema/collect's
// continuing versions and service/schema/actor_i18n — this slice uses a
// strictly-greater ledger-ordering-only version (see Version below). It does
// not change the v11 structural correspondence documented above, and the
// integrator owns the final serial numbering (编号保留给整合人).
//
// v11 facts preserved (domains/04-search.md §B; l2cache/store.go):
//
//   - PRIMARY KEY search_key CHAR(32) CHARACTER SET ascii COLLATE ascii_bin —
//     md5(keyword + match profile), lowercase hex; there is NO surrogate
//     auto-increment id and NO secondary unique key;
//   - word VARCHAR(128) NOT NULL — the original keyword, NO default (v11 has no
//     `default` option on this column);
//   - field VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL — the
//     fixed record-only value `name|sub|en` (l2cache.CacheField), NO default;
//   - hit_count BIGINT UNSIGNED NOT NULL DEFAULT 0 — incremented in place by
//     SQL `hit_count = hit_count + 1` so concurrent hits never lose counts;
//   - result_count INT UNSIGNED NOT NULL DEFAULT 0;
//   - result_ids JSON NULL DEFAULT NULL — ordered `{mid,id}` candidates, at
//     most l2cache.MaxCachedIDs per keyword;
//   - last_hit_at DATETIME NULL DEFAULT NULL / updated_at DATETIME NULL DEFAULT
//     NULL — the fresh/expired boundary (clearExpiredCache deletes
//     `updated_at <= now - cache_minutes*60`);
//   - KEY idx_updated (updated_at), KEY idx_hit_count (hit_count);
//   - no deleted_at (hard delete: expired rows are physically removed by
//     clearExpiredCache), no foreign key;
//   - Meili hits never write this table (the MySQL fallback path's own
//     second-level cache only).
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
package vod_search

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE is 20260910000004_create_vod_tables.php, which the sibling vod
// slice (server/service/schema/vod) already claims for its ten vod tables
// (VersionVodTables = 20260910000004). Reusing 20260910000004 here would
// collide with vod; there is no unique v11 timestamp for vod_search alone. Like
// service/schema/collect's continuing versions and service/schema/actor_i18n,
// this slice therefore uses a strictly-greater ledger-ordering-only version —
// strictly greater than the wired head (ai_response_feedback 20261016118102) so
// serial wiring can append it without a backward gap-fill. It does not change
// the v11 structural correspondence documented above; the integrator owns the
// final serial numbering.
const Version = 20261016118105

// migrationName mirrors the vod_search half of the v11 migration
// 20260910000004_create_vod_tables.php (the vod slice owns the ten-table half).
const migrationName = "create_vod_search"

// vodSearchTableUp is the MySQL 8.4 DDL for `vod_search`, structurally
// identical to v11 database/migrations/20260910000004_create_vod_tables.php
// lines 217-228. PRIMARY KEY search_key (char(32) ascii_bin, no surrogate id),
// word/field NOT NULL with no default (v11 declares none), hit_count BIGINT
// UNSIGNED, result_count INT UNSIGNED, result_ids JSON NULL, the two datetime
// columns NULL, and the two non-unique indexes idx_updated / idx_hit_count.
var vodSearchTableUp = []string{
	`CREATE TABLE IF NOT EXISTS vod_search (
  search_key CHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '关键词 md5',
  word VARCHAR(128) NOT NULL COMMENT '搜索关键词原文',
  field VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '多个用 | 分隔',
  hit_count BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该词被搜索次数',
  result_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '结果条数',
  result_ids JSON NULL DEFAULT NULL COMMENT '结果 id 数组（v10 逗号串）',
  last_hit_at DATETIME NULL DEFAULT NULL COMMENT '最近命中时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '缓存刷新时间',
  PRIMARY KEY (search_key),
  KEY idx_updated (updated_at),
  KEY idx_hit_count (hit_count)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片搜索缓存'`,
}

// vodSearchTableDown undoes vod_search (reversible).
var vodSearchTableDown = []string{
	`DROP TABLE IF EXISTS vod_search`,
}

// Migrations returns the D04 vod_search schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      vodSearchTableUp,
			Down:    vodSearchTableDown,
		},
	}
}
