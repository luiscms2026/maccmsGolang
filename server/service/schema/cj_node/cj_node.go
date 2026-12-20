// Package cj_node implements the D10 schema slice for the single `cj_node`
// table (自定义规则采集节点 / custom-rule collection node): an explicit,
// versioned DDL migration (NOT GORM AutoMigrate) consumed by the shared
// versionledger service (server/service/schema/versionledger).
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod
// and themedisplay — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape. The CJ domain models
// (service/collect/cjstore.CjNodeModel, service/collect/cjnode) only AutoMigrate
// in local SQLite contract tests; production has no DDL for cj_node, which this
// slice supplies.
//
// The DDL mirrors the v11 `cj_node` block of
// database/migrations/20260910000012_create_collect_tables.php (lines 35-68),
// structurally (columns, types, widths, defaults, PK id, KEY idx_mid, InnoDB /
// utf8mb4 / utf8mb4_0900_ai_ci). No subsequent ALTER touches cj_node, so the
// CREATE statement already produces the final v11 table shape.
//
// v11 facts preserved (domains/10-collect.md §A6 / §B):
//
//   - id is SMALLINT UNSIGNED (v11 smallinteger identity) — the node table is
//     intentionally small;
//   - mid is TINYINT UNSIGNED DEFAULT 1 (采集模块 1=vod 2=art 12=manga; the CJ
//     node service additionally restricts mid to [1,2,12] at the write path);
//   - source_type is TINYINT UNSIGNED DEFAULT 0: v11 stores 0=列表页 1=RSS here,
//     while the Go service maps the admin-facing 1=序号页 / 2=多网址 / 3=单一网址
//     onto its own list-page semantics (service/collect/cj/listpages.go) — the
//     column keeps the v11 width/default and the adapter writes the v11 value;
//   - url_page / title_html_rule / type_html_rule / content_html_rule are TEXT
//     NULL (nullable); customize_config / program_config are JSON NULL;
//   - last_run_at / created_at / updated_at are DATETIME NULL (v10 lastdate for
//     last_run_at);
//   - down_attachment / watermark are v10-only columns kept for schema
//     completeness (default 0, never written by the Go adapter — see
//     service/collect/cjstore/model.go);
//   - the only secondary index is idx_mid (mid); there is no unique key on name
//     or url_page and no foreign key to collect.
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// 版本唯一性：v11 迁移 20260910000012 还创建 collect / cj_content / cj_history /
// ext_provider / ext_sync_job / ext_sync_log（以及本切片不供应的
// ext_search_cache / ext_source_item / ext_source_map）。本包只供应 cj_node 单表；
// 这些同源表各为独立切片（F01130 cj_content / F01131 cj_history / F01134 collect /
// F01135 collect_run / F01157+ ext_*），整合人接线时不得复用本包的 Version，须
// 各自使用不同版本号。旧域级切片 server/service/schema/collect 曾把 cj_node 与
// 其余八张表并在一个迁移（Version 20260923000101）里；本单表切片是功能面
// （一张表 = 一个版本化 DDL）口径下的替代，整合人接线时对 cj_node 只接其一，
// 不得同时接线两份 cj_node DDL。
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package cj_node

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the cj_node table. The v11 Phinx version
// (20260910000012) predates the versions already applied in businessMigrations
// (open_app 20260920000101, adminbootstrap 202609210001xx, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 202609250001xx, update
// 20260925000104), and versionledger requires a strictly ascending list with no
// backward gap-fill. Following the same convention as service/schema/collect,
// the Go side therefore uses a continuing version strictly greater than the
// current head. It is ledger-ordering only and does not change the v11
// structural correspondence documented above; the integrator must keep it
// unique among the per-table slices wired alongside this one.
const Version = 20260925000116

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_cj_node_table"

// cjNodeUp is the MySQL 8.4 DDL for cj_node, structurally identical to the
// cj_node block of v11 20260910000012_create_collect_tables.php:35-68:
//
//	PK id (smallint unsigned auto-increment)
//	name varchar(60) not null default ''
//	mid tinyint unsigned not null default 1
//	source_charset varchar(8) not null default ''
//	source_type tinyint unsigned not null default 0
//	url_page text null
//	pagesize_start smallint unsigned not null default 0
//	pagesize_end mediumint unsigned not null default 0
//	page_base varchar(255) not null default ''
//	par_num tinyint unsigned not null default 1
//	url_contain / url_except / url_start / url_end / title_rule / type_rule /
//	content_rule / content_page_start / content_page_end / content_nextpage
//	varchar(100) not null default ''
//	title_html_rule / type_html_rule / content_html_rule text null
//	content_page_rule / content_page / down_attachment / watermark / coll_order
//	tinyint unsigned not null default 0
//	customize_config / program_config json null
//	last_run_at / created_at / updated_at datetime null
//	KEY idx_mid (mid)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var cjNodeUp = []string{
	`CREATE TABLE IF NOT EXISTS cj_node (
  id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '节点 ID',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '节点名称',
  mid TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '采集模块 1=vod 2=art 12=manga',
  source_charset VARCHAR(8) NOT NULL DEFAULT '' COMMENT '目标站字符集',
  source_type TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '来源类型 0=列表页 1=RSS',
  url_page TEXT NULL DEFAULT NULL COMMENT '列表页 URL 规则（支持翻页变量）',
  pagesize_start SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '起始页码',
  pagesize_end MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '结束页码',
  page_base VARCHAR(255) NOT NULL DEFAULT '' COMMENT '相对链接的基准 URL',
  par_num TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '并发抓取数',
  url_contain VARCHAR(100) NOT NULL DEFAULT '' COMMENT '详情页 URL 必须包含的串',
  url_except VARCHAR(100) NOT NULL DEFAULT '' COMMENT '详情页 URL 排除串',
  url_start VARCHAR(100) NOT NULL DEFAULT '' COMMENT '列表区域起始标记',
  url_end VARCHAR(100) NOT NULL DEFAULT '' COMMENT '列表区域结束标记',
  title_rule VARCHAR(100) NOT NULL DEFAULT '' COMMENT '标题提取规则',
  title_html_rule TEXT NULL DEFAULT NULL COMMENT '标题过滤/替换规则',
  type_rule VARCHAR(100) NOT NULL DEFAULT '' COMMENT '分类提取规则',
  type_html_rule TEXT NULL DEFAULT NULL COMMENT '分类过滤/替换规则',
  content_rule VARCHAR(100) NOT NULL DEFAULT '' COMMENT '正文提取规则',
  content_html_rule TEXT NULL DEFAULT NULL COMMENT '正文过滤/替换规则',
  content_page_start VARCHAR(100) NOT NULL DEFAULT '' COMMENT '正文区域起始标记',
  content_page_end VARCHAR(100) NOT NULL DEFAULT '' COMMENT '正文区域结束标记',
  content_page_rule TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '正文分页规则类型',
  content_page TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '正文是否分页 0=否 1=是',
  content_nextpage VARCHAR(100) NOT NULL DEFAULT '' COMMENT '正文下一页链接规则',
  down_attachment TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否下载附件 0=否 1=是（v10 保留列，Go 不写）',
  watermark TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否加水印 0=否 1=是（v10 保留列，Go 不写）',
  coll_order TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '采集顺序 0=正序 1=倒序',
  customize_config JSON NULL DEFAULT NULL COMMENT '自定义字段规则',
  program_config JSON NULL DEFAULT NULL COMMENT '节目/分集抓取规则',
  last_run_at DATETIME NULL DEFAULT NULL COMMENT 'v10 lastdate',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  KEY idx_mid (mid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='自定义规则采集节点'`,
}

// cjNodeDown undoes the cj_node table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var cjNodeDown = []string{
	`DROP TABLE IF EXISTS cj_node`,
}

// Migrations returns the D10 cj_node migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      cjNodeUp,
			Down:    cjNodeDown,
		},
	}
}
