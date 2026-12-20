// Package cj_content implements the D10 schema slice for the single
// `cj_content` table (采集暂存内容 / CJ staging content): an explicit, versioned
// DDL migration (NOT GORM AutoMigrate) consumed by the shared versionledger
// service (server/service/schema/versionledger).
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay and cj_node — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape. The CJ domain model
// (service/collect/cjstore.CjContentModel) only AutoMigrates in local SQLite
// contract tests; production has no DDL for cj_content, which this slice
// supplies.
//
// The DDL mirrors the v11 `cj_content` block of
// database/migrations/20260910000012_create_collect_tables.php (lines 72-80),
// structurally (columns, types, widths, defaults, PK id, KEY idx_node_status,
// InnoDB / utf8mb4 / utf8mb4_0900_ai_ci). No subsequent ALTER touches
// cj_content, so the CREATE statement already produces the final v11 table
// shape.
//
// v11 facts preserved (domains/10-collect.md §A6 / §B):
//
//   - id is BIGINT UNSIGNED (v11 biginteger identity) — the staging table can
//     grow large across the three CJ stages;
//   - node_id is SMALLINT UNSIGNED DEFAULT 0 (采集节点 ID -> cj_node.id);
//   - status is TINYINT UNSIGNED DEFAULT 1 (状态 0=未入库 1=待入库 2=已入库; the
//     CJ three-stage service maps 1=待取正文 → 2=待发布 → 3=已发布 on top of the
//     column's 0/1/2 values, see service/collect/cjnode/content.go);
//   - url is VARCHAR(512) NOT NULL, empty-string default (来源详情页 URL);
//   - title is VARCHAR(255) NOT NULL, empty-string default;
//   - data is MEDIUMTEXT NULL (v11 Phinx `text` limit 16777215 = MySQL
//     MEDIUMTEXT) — the serialized extracted-field map, nullable;
//   - created_at is DATETIME NULL (抓取时间);
//   - the only secondary index is idx_node_status (node_id, status) — the
//     composite key the CJ stage transitions scan on; no unique key and no
//     foreign key to cj_node (the application layer guarantees node_id
//     validity, and a node delete cascades cj_content in one transaction).
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// 版本唯一性：v11 迁移 20260910000012 还创建 collect / cj_node / cj_history /
// ext_provider / ext_sync_job / ext_sync_log（以及本切片不供应的
// ext_search_cache / ext_source_item / ext_source_map）。本包只供应 cj_content
// 单表；这些同源表各为独立切片（F01131 cj_history / F01132 cj_node / F01134
// collect / F01135 collect_run / F01157+ ext_*），整合人接线时不得复用本包的
// Version，须各自使用不同版本号。旧域级切片 server/service/schema/collect 曾把
// cj_content 与其余八张表并在一个迁移（Version 20260923000101）里；本单表切片
// 是功能面（一张表 = 一个版本化 DDL）口径下的替代，整合人接线时对 cj_content
// 只接其一，不得同时接线两份 cj_content DDL。
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package cj_content

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the cj_content table. The v11 Phinx version
// (20260910000012) predates the versions already applied in businessMigrations
// (open_app 20260920000101, adminbootstrap 202609210001xx, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 202609250001xx, update
// 20260925000104), and versionledger requires a strictly ascending list with no
// backward gap-fill. Following the same convention as service/schema/collect
// and service/schema/cj_node, the Go side therefore uses a continuing version
// strictly greater than the current head. It is ledger-ordering only and does
// not change the v11 structural correspondence documented above; the integrator
// must keep it unique among the per-table slices wired alongside this one
// (cj_node already occupies 20260925000116).
const Version = 20260925000117

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_cj_content_table"

// cjContentUp is the MySQL 8.4 DDL for cj_content, structurally identical to
// the cj_content block of v11 20260910000012_create_collect_tables.php:72-80:
//
//	PK id (bigint unsigned auto-increment)
//	node_id smallint unsigned not null default 0
//	status tinyint unsigned not null default 1
//	url varchar(512) not null default ''
//	title varchar(255) not null default ''
//	data mediumtext null (v11 text limit 16777215)
//	created_at datetime null
//	KEY idx_node_status (node_id, status)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var cjContentUp = []string{
	`CREATE TABLE IF NOT EXISTS cj_content (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '暂存 ID',
  node_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '采集节点 ID -> cj_node.id',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=未入库 1=待入库 2=已入库',
  url VARCHAR(512) NOT NULL DEFAULT '' COMMENT '来源详情页 URL',
  title VARCHAR(255) NOT NULL DEFAULT '' COMMENT '抓取到的标题',
  data MEDIUMTEXT NULL DEFAULT NULL COMMENT '抓取到的原始字段（序列化）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '抓取时间',
  PRIMARY KEY (id),
  KEY idx_node_status (node_id, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='采集暂存内容'`,
}

// cjContentDown undoes the cj_content table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var cjContentDown = []string{
	`DROP TABLE IF EXISTS cj_content`,
}

// Migrations returns the D10 cj_content migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      cjContentUp,
			Down:    cjContentDown,
		},
	}
}
