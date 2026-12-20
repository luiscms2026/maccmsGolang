// Package ext_source_map implements the D10 schema slice for the single
// `ext_source_map` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger). It is the wiring bridge between the
// F00 version ledger and the external-source → local-content mapping rows that
// the D10 external-source ingestion pipeline writes (server/service/collect),
// whose GORM adapter reads and writes this table but deliberately does not
// create it.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/openapp,
// annex, collect, vod and the sibling collect/cj_*/ext_* per-table slices — the
// F00 version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// v11 source: database/migrations/20260910000012_create_collect_tables.php
// (the ext_source_map block, lines 138-149). No later ALTER migration touches
// this table, so the single CREATE TABLE is already the final v11 shape.
//
// v11 facts preserved (domains/10-collect.md §B):
//
//   - ext_source_map is the mapping table that pins an external-source item to
//     the local content row it matched (mid + rid), so it carries a UNIQUE key
//     uk_map (provider_code, item_key, mid, rid): the same source item maps to
//     the same local object at most once. This is the opposite of the
//     append-only ext_sync_log shape.
//   - provider_code references ext_provider.code and (mid, rid) reference the
//     local content object by convention only — v11 declares no foreign key
//     (不加外键). mid is the local content module (1=vod 2=art 12=manga …),
//     rid is the local content id.
//   - the second index idx_cms_obj (mid, rid) serves the reverse lookup: "which
//     source items are mapped onto this local object".
//   - confidence is DECIMAL(8,4) NOT NULL DEFAULT 0.0000 (匹配度 0-1), a signed
//     decimal (Phinx `decimal` precision 8 scale 4, no `signed => false`).
//   - no soft-delete column: the mapping is hard-deleted when the binding is
//     removed.
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package ext_source_map

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ext_source_map table. The v11 Phinx
// version (20260910000012) is shared by nine other tables in the same migration
// file (collect, cj_node, cj_content, cj_history, ext_provider,
// ext_search_cache, ext_source_item, ext_sync_job, ext_sync_log), so there is
// no unique v11 timestamp for ext_source_map alone, and that number predates
// the versions already applied in businessMigrations (open_app 20260920000101,
// adminbootstrap 202609210001xx, schedule 20260922000101, buffer_flush_log
// 20260922000102, sign 20260925000101/02/03, update 20260925000104).
// versionledger requires a strictly ascending list with no backward gap-fill,
// so — like service/schema/collect, themedisplay and the sibling cj_node
// (20260925000116) / cj_content (20260925000117) / collect_run
// (20260925000118) / ext_sync_log (20260925000127) / ext_sync_job
// (20260925000128) per-table slices — the Go side uses a continuing
// ledger-ordering-only version strictly greater than the current head. It does
// not change the v11 structural correspondence documented above, and the
// integrator owns the final serial numbering (编号保留给整合人).
//
// ext_source_map is v11's 8th table (between ext_source_item and ext_sync_job),
// so it takes 20260925000126 — immediately before the already-reserved
// ext_sync_log (27) / ext_sync_job (28). If a sibling slice picks a colliding
// version, the integrator renumbers to keep the strict ascending order without
// changing this DDL.
const Version = 20260925000126

// migrationName mirrors the v11 migration class name (CreateCollectTables),
// narrowed to this slice's single table (same convention as annex's
// create_annex_table for the shared CreateAdminTables source).
const migrationName = "create_ext_source_map_table"

// extSourceMapTableUp is the MySQL 8.4 DDL for `ext_source_map`, structurally
// identical to v11 database/migrations/20260910000012_create_collect_tables.php
// (lines 138-149):
//
//	PK id (bigint unsigned auto-increment)
//	provider_code varchar(32) not null default '' (no FK, -> ext_provider.code)
//	item_key varchar(128) not null default '' (no FK, -> ext_source_item.item_key)
//	mid tinyint unsigned not null default 0 (local content module, no FK)
//	rid int unsigned not null default 0 (local content id, no FK)
//	confidence decimal(8,4) not null default 0.0000 (匹配度 0-1, signed)
//	created_at datetime null
//	updated_at datetime null
//	UNIQUE KEY uk_map (provider_code, item_key, mid, rid)
//	KEY idx_cms_obj (mid, rid)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. The uk_map unique key is the
// mapping-identity constraint (one source item → one local object); there are
// no foreign keys and no soft-delete column, mirroring v11.
var extSourceMapTableUp = []string{
	`CREATE TABLE IF NOT EXISTS ext_source_map (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '映射 ID',
  provider_code VARCHAR(32) NOT NULL DEFAULT '' COMMENT '数据源标识 -> ext_provider.code',
  item_key VARCHAR(128) NOT NULL DEFAULT '' COMMENT '数据源内的条目唯一键',
  mid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '本站内容模块',
  rid INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '本站内容 ID',
  confidence DECIMAL(8,4) NOT NULL DEFAULT 0.0000 COMMENT '匹配置信度 0-1',
  created_at DATETIME NULL DEFAULT NULL COMMENT '建立时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_map (provider_code, item_key, mid, rid),
  KEY idx_cms_obj (mid, rid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='外部条目与本站内容的映射'`,
}

// extSourceMapTableDown undoes the ext_source_map table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var extSourceMapTableDown = []string{
	`DROP TABLE IF EXISTS ext_source_map`,
}

// Migrations returns the D10 ext_source_map migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      extSourceMapTableUp,
			Down:    extSourceMapTableDown,
		},
	}
}
