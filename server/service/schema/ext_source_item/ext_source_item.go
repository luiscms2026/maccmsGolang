// Package ext_source_item implements the D10/D14 schema slice for the single
// `ext_source_item` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect and service/schema/actor_i18n — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate /
// out-of-order versions, roll back the head). GORM AutoMigrate has no version
// ledger, cannot roll back, and would silently drift the table away from the
// v11 shape.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000012_create_collect_tables.php (the
// ext_source_item block). That single v11 migration creates ten tables
// (collect / cj_node / cj_content / cj_history / ext_provider /
// ext_search_cache / ext_source_item / ext_source_map / ext_sync_job /
// ext_sync_log); the sibling collect slice (server/service/schema/collect)
// already supplies seven of them and deliberately leaves the three
// ext_search_cache / ext_source_item / ext_source_map tables out because they
// have no collect-domain consumer. Those three are independent F slices
// (F01158 ext_search_cache / F01159 ext_source_item / F01160 ext_source_map).
//
// v11 facts preserved (the DDL below is structurally identical to the v11
// block, including column types, widths, defaults, PK, unique key and
// secondary indexes):
//
//   - id BIGINT UNSIGNED auto-increment proxy PK;
//   - provider_code VARCHAR(32) + item_key VARCHAR(128) form the composite
//     UNIQUE KEY uk_provider_item — one normalized item per (source, source
//     key), so a re-fetch upserts instead of duplicating;
//   - score is DECIMAL(8,4) NOT NULL DEFAULT 0.0000 (the v11 decimal type);
//   - payload is a nullable JSON column (raw message snapshot);
//   - idx_title is a prefix index on title(64) (v11 sets limit 64);
//   - no foreign keys, no soft delete (deleted_at), consistent with the rest
//     of the repo and with the v11 table.
//
// The real Go consumer of this table is the D14 external catalog sync slice
// (server/service/ai/extsync): Repository.SaveItems writes normalized items to
// ext_source_item (provider_code / item_key / mid / title / subtitle / snippet
// / url / cover / score / release_date / payload), whose GORM adapter binds
// exactly the columns this DDL creates. This package only supplies the table
// lifecycle; it does not write business data or implement the adapter.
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
package ext_source_item

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000012_create_collect_tables.php, which
// creates ten tables. The sibling collect slice already supplies seven of them
// under its own continuing Go-side version (collect.VersionCollectTables =
// 20260923000101), so 20260910000012 is not unique to ext_source_item and must
// not be reused here (same rationale as service/schema/actor_i18n, whose v11
// file creates thirteen tables). Following the collect slice's continuing
// numbering (20260923000101/02/03), this slice uses the ledger-ordering-only
// version 20260923000105, reserving 20260923000104 for the sibling
// ext_search_cache slice (F01158) and 20260923000106 for ext_source_map
// (F01160). This does not change the v11 structural correspondence documented
// above, and the integrator owns the final serial numbering across packages
// (编号保留给整合人).
const Version = 20260923000105

const migrationName = "create_ext_source_item"

// extSourceItemTableUp is the MySQL 8.4 DDL for `ext_source_item`, the final
// v11 shape of the ext_source_item block of
// database/migrations/20260910000012_create_collect_tables.php: columns,
// types, widths, defaults, PK, UNIQUE KEY uk_provider_item and the three
// secondary indexes all mirror v11. No foreign keys, no soft delete.
var extSourceItemTableUp = []string{
	`CREATE TABLE IF NOT EXISTS ext_source_item (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '条目 ID',
  provider_code VARCHAR(32) NOT NULL DEFAULT '' COMMENT '数据源标识 -> ext_provider.code',
  item_key VARCHAR(128) NOT NULL DEFAULT '' COMMENT '数据源内的条目唯一键',
  mid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '内容模块 1=vod 2=art 12=manga',
  title VARCHAR(255) NOT NULL DEFAULT '' COMMENT '条目标题',
  subtitle VARCHAR(255) NOT NULL DEFAULT '' COMMENT '条目副标题',
  snippet VARCHAR(500) NOT NULL DEFAULT '' COMMENT '摘要',
  url VARCHAR(500) NOT NULL DEFAULT '' COMMENT '条目原始地址',
  cover VARCHAR(500) NOT NULL DEFAULT '' COMMENT '封面图 URL',
  score DECIMAL(8,4) NOT NULL DEFAULT 0.0000 COMMENT '数据源给出的评分',
  release_date VARCHAR(20) NOT NULL DEFAULT '' COMMENT '上映/发布日期原文',
  payload JSON NULL DEFAULT NULL COMMENT '原始报文快照',
  created_at DATETIME NULL DEFAULT NULL COMMENT '首次抓取时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_provider_item (provider_code, item_key),
  KEY idx_mid_score (mid, score),
  KEY idx_title (title(64)),
  KEY idx_updated (updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='外部数据源标准化条目'`,
}

// extSourceItemTableDown undoes ext_source_item (reversible).
var extSourceItemTableDown = []string{
	`DROP TABLE IF EXISTS ext_source_item`,
}

// Migrations returns the ext_source_item schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      extSourceItemTableUp,
			Down:    extSourceItemTableDown,
		},
	}
}
