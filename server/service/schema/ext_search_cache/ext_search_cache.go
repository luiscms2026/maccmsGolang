// Package ext_search_cache implements the D10 external-search-cache schema
// slice: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service.
//
// ext_search_cache is the 「外部搜索缓存」 table of v11
// database/migrations/20260910000012_create_collect_tables.php:101-115: one
// row per external-provider search keyed by cache_key =
// sha1(query_word + query_mid + provider_code), with the result snapshot held
// in result_payload JSON and an expire_at watermark for the prune command.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, sign and
// ai_thread — the F00 version ledger owns the full business-table lifecycle
// (apply in ascending version order, record each version in schema_migrations,
// reject duplicate/out-of-order versions, roll back the head). GORM AutoMigrate
// has no version ledger, cannot roll back, and would silently drift the table
// away from the v11 shape.
//
// The DDL mirrors the v11 ext_search_cache block structurally (columns, types,
// widths, defaults, PK, UNIQUE KEY uk_cache_key, KEY idx_query / idx_expire,
// InnoDB / utf8mb4_0900_ai_ci) with no subsequent v11 ALTER to merge.
//
// v11 facts preserved (no change to this DDL):
//
//   - cache_key is a CHAR(40) ascii/ascii_bin UNIQUE key (uk_cache_key): the
//     sha1 hex digest of 关键词+模块+数据源, so it is always lowercase-hex and
//     never contains non-ASCII.
//   - idx_query is a prefix index on the first 64 characters of query_word
//     (query_word(64), query_mid) — v11's `limit => ['query_word' => 64]` —
//     because a full-length utf8mb4 index on VARCHAR(255) would exceed the
//     InnoDB index byte budget.
//   - result_payload is JSON NULL (a result-set snapshot); expire_at/created_at/
//     updated_at are DATETIME NULL.
//   - no foreign keys and no soft-delete column, matching the repository-wide
//     style and v11 (there is no deleted_at).
//
// Scope note: this table has NO Go consumer yet (the only reference is the
// q99 table-name inventory at server/integration/q99/cmdtable/inventory.go:160).
// It is deliberately excluded from the D10 domain slice server/service/schema/
// collect (collect.go:18-19: "the ext_search_cache / ext_source_item /
// ext_source_map tables from the same file have no Go consumer and stay out"),
// which is why this package supplies it as its own slice. The GORM model /
// service / HTTP layers for external search belong to later tasks.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job — the task
// explicitly assigns it).
package ext_search_cache

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ext_search_cache table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104). It does NOT mirror the v11 Phinx number
// 20260910000012 — that number predates the already-applied head and would be a
// backward gap-fill (the same convention as customschedule/themedisplay/annex/
// annex_tool_execution). Cross-reference to v11 is by table shape and migration
// name, not by ledger version number.
//
// It sits in the 2026092500012x block alongside the sibling ext_* slices from
// the same v11 migration file (ext_provider = 20260925000120,
// ext_source_map = 20260925000126). The final serial number is the
// integrator's: if a sibling slice collides or must be renumbered to keep the
// strict ascending order, that renumbering does not change this DDL.
const Version = 20260925000121

// migrationName mirrors the v11 migration class name (CreateCollectTables),
// narrowed to this slice's single table.
const migrationName = "create_ext_search_cache_table"

// extSearchCacheUp is the MySQL 8.4 DDL for ext_search_cache, structurally
// identical to the ext_search_cache block of v11
// database/migrations/20260910000012_create_collect_tables.php:101-115.
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore crash-consistency strategy.
var extSearchCacheUp = []string{
	`CREATE TABLE IF NOT EXISTS ext_search_cache (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '缓存 ID',
  cache_key CHAR(40) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '缓存键 sha1(关键词+模块+数据源)',
  query_word VARCHAR(255) NOT NULL DEFAULT '' COMMENT '查询关键词',
  query_mid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '查询模块',
  provider_code VARCHAR(32) NOT NULL DEFAULT '' COMMENT '数据源标识 -> ext_provider.code',
  result_total INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '结果总数',
  result_payload JSON NULL DEFAULT NULL COMMENT '结果集快照',
  expire_at DATETIME NULL DEFAULT NULL COMMENT '过期时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '写入时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_cache_key (cache_key),
  KEY idx_query (query_word(64), query_mid),
  KEY idx_expire (expire_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='外部搜索缓存'`,
}

// extSearchCacheDown undoes the ext_search_cache table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var extSearchCacheDown = []string{
	`DROP TABLE IF EXISTS ext_search_cache`,
}

// Migrations returns the ext_search_cache migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      extSearchCacheUp,
			Down:    extSearchCacheDown,
		},
	}
}
