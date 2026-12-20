// Package typeschema implements the D03 catalog schema slice for the single
// `type` table: an explicit, versioned DDL migration (NOT GORM AutoMigrate)
// consumed by the shared server/service/schema/versionledger service.
//
// 包名说明：本目录是 server/service/schema/type，但 `type` 是 Go 关键字，不能作
// 包名，故包名取 typeschema（与 server/service/ssr/map 目录用包名 mappage 的
// 先例一致）。导入路径仍是 .../server/service/schema/type，整合人接线时按包名
// typeschema 引用。
//
// `type` 是 D03 分类域的根基表：所有内容表（vod / art / manga / actor / website）
// 都带 type_id 列引用 type.id，分类服务（server/service/catalog/taxonomy、tree、
// typebatch、typevisibility、typedupe、typeextend）读写它。这些服务绑定本表但
// 不负责建表：表生命周期归 F00 版本账本。
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/actor and
// service/schema/openapp — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the `type` block of v11
// database/migrations/20260910000003_create_taxonomy_tables.php (lines 15-41)
// structurally: columns, types, widths, defaults, PK, the three secondary KEYs
// idx_mid_status_sort / idx_pid / idx_en, and InnoDB / utf8mb4 /
// utf8mb4_0900_ai_ci. There is no later ALTER for `type` (no recycled_at, no
// extra columns), so the single CREATE TABLE already produces the final v11
// table shape.
//
// v11 事实（不改变本 DDL）：
//   - id 是 SMALLINT UNSIGNED（分类规模 ≤65535，与 v11 smallinteger 一致），
//     不是 INT。
//   - `en` 只有普通索引 idx_en，没有 UNIQUE 键：全局判重由应用层完成
//     （TypeService::assertEnAvailable，domains/03-catalog.md §B 与
//     20260910000003:40）。本 DDL 忠实保留普通索引，不擅自升级为唯一键。
//   - union_ids / extend 是 JSON NULL（v10 type_union 逗号串 / type_extend
//     序列化串的拆解），MySQL 8.4 JSON 列不能有非 NULL 字面默认值，故
//     DEFAULT NULL。
//   - name/en 是 VARCHAR(60)，tpl 系列 VARCHAR(30)，seo_* / logo / jump_url
//     VARCHAR(255)，pic VARCHAR(1024)。
//
// 版本唯一性：本迁移文件（20260910000003）还创建 type_i18n / tag /
// content_tag / class / content_class / content_relation。本包只供应 type
// 单表；这些同源表各为独立切片，整合人接线时不得复用本版本号，须各自使用
// 不同版本号（与 actor / actor_i18n 的先例一致）。
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package typeschema

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the type table.
//
// 编号说明：v11 迁移号 20260910000003（type 是该迁移文件第一张表）早于
// businessMigrations 已应用的版本头（ai_response_feedback 20261016118102），
// 直接镜像会构成向后回填（versionledger 拒绝乱序）。与 service/schema/collect
// 的延续版本先例一致，本切片使用严格递增的账本顺序号，落在 202609250001xx 块：
// D03 同批切片协调分配 art 20260925000113 / class 20260925000114 /
// content_relation 20260925000115 / content_class 20260925000116 /
// content_tag 20260925000117 / type 20260925000118 / type_i18n 20260925000119 /
// tag 20260925000120。该编号只是账本顺序，不改变上面的 v11 结构对应关系；
// 最终串行编号保留给整合人（跨域如有冲突由整合人重排）。
const Version = 20260925000118

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_type_table"

// typeUp is the MySQL 8.4 DDL for `type`, structurally identical to the type
// block of v11 20260910000003_create_taxonomy_tables.php:
//
//	PK id (smallint unsigned auto-increment)
//	name / en varchar(60) not null default ''
//	sort smallint unsigned not null default 0
//	mid tinyint unsigned not null default 1
//	pid smallint unsigned not null default 0
//	status tinyint unsigned not null default 1
//	tpl / tpl_list / tpl_detail / tpl_play / tpl_down varchar(30) not null default ''
//	seo_key / seo_des / seo_title varchar(255) not null default ''
//	union_ids / extend json null (v10 type_union / type_extend 拆解)
//	logo / jump_url varchar(255) not null default ''
//	pic varchar(1024) not null default ''
//	created_at / updated_at datetime null
//	KEY idx_mid_status_sort (mid, status, sort)
//	KEY idx_pid (pid)
//	KEY idx_en (en)  — ordinary, NOT unique (application-level en 判重)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var typeUp = []string{
	`CREATE TABLE IF NOT EXISTS type (
  id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '分类 ID',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '分类名称',
  en VARCHAR(60) NOT NULL DEFAULT '' COMMENT 'URL 别名',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  mid TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '模块 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga',
  pid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '父分类 ID，0=顶级',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=隐藏 1=显示',
  tpl VARCHAR(30) NOT NULL DEFAULT '' COMMENT '分类页模板',
  tpl_list VARCHAR(30) NOT NULL DEFAULT '' COMMENT '列表页模板',
  tpl_detail VARCHAR(30) NOT NULL DEFAULT '' COMMENT '详情页模板',
  tpl_play VARCHAR(30) NOT NULL DEFAULT '' COMMENT '播放页模板',
  tpl_down VARCHAR(30) NOT NULL DEFAULT '' COMMENT '下载页模板',
  seo_key VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'SEO keywords',
  seo_des VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'SEO description',
  seo_title VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'SEO 标题',
  union_ids JSON NULL DEFAULT NULL COMMENT '联合分类 id 数组（v10 type_union 逗号串）',
  extend JSON NULL DEFAULT NULL COMMENT '扩展筛选项（v10 type_extend 序列化串）',
  logo VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'LOGO 图 URL',
  pic VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '分类配图 URL',
  jump_url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '跳转 URL，非空时详情页直接跳转',
  created_at DATETIME NULL DEFAULT NULL COMMENT '添加时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  KEY idx_mid_status_sort (mid, status, sort),
  KEY idx_pid (pid),
  KEY idx_en (en)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容分类'`,
}

// typeDown undoes the type table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var typeDown = []string{
	`DROP TABLE IF EXISTS type`,
}

// Migrations returns the D03 type migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      typeUp,
			Down:    typeDown,
		},
	}
}
