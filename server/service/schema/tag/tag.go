// Package tag implements the D03 catalog schema slice for the single `tag`
// table (标签字典): an explicit, versioned DDL migration (NOT GORM AutoMigrate)
// consumed by the shared server/service/schema/versionledger service.
//
// tag is the 「标签」 dictionary written and read by the D03 catalog tag service
// (v11 TagService / app/common/service/TagService.php) and the content-tag
// association table content_tag (tag_id -> tag.id). The tag service's Store
// binds against this table but deliberately does not create it: the F00 version
// ledger owns the table lifecycle.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/actor,
// service/schema/openapp and the D03 sibling slices (type / type_i18n / class /
// content_class / content_tag / content_relation) — the F00 version ledger owns
// the full business-table lifecycle (apply in ascending version order, record
// each version in schema_migrations, reject duplicate/out-of-order versions,
// roll back the head). GORM AutoMigrate has no version ledger, cannot roll
// back, and would silently drift the table away from the v11 shape.
//
// The DDL mirrors the `tag` block of v11
// database/migrations/20260910000003_create_taxonomy_tables.php (lines 55-63)
// structurally: columns, types, widths, defaults, PK, the UNIQUE KEY uk_name
// and the ordinary KEY idx_use_count, plus the later slug UNIQUE KEY
// 20260911000001_add_tag_uk_slug.php:57 (uk_slug) merged into the create
// statement so a single CREATE TABLE produces the final v11 table shape
// (table-owners.tsv row 37 flags tag as "UK slug 后增：20260911000001:57";
// domains/03-catalog.md §B).
//
// v11 事实（不改变本 DDL）：
//   - id 是 INT UNSIGNED AUTO_INCREMENT（与 type 的 SMALLINT 不同，tag 规模
//     可超过 65535，v11 integer 一致）。
//   - name VARCHAR(60) NOT NULL，UNIQUE KEY uk_name —— 标签名全局唯一，应用层
//     重名抛 tag_name_duplicate（TagService.php:81），数据库 uk_name 兜底。
//   - slug VARCHAR(60) NOT NULL，UNIQUE KEY uk_slug —— 由
//     20260911000001_add_tag_uk_slug.php 后加；slug 音译生成、冲突自动加数字/
//     哈希后缀（TagService.php:405-455），数据库 uk_slug 兜底捕获并发冲突。
//   - use_count INT UNSIGNED NOT NULL DEFAULT 0 —— 被引用次数，内容迁移完后
//     统一重算（tag:recount，TagService.php:316），普通索引 idx_use_count。
//   - created_at DATETIME NULL（首次出现时间），无 updated_at 列。
//
// 版本唯一性：v11 迁移文件 20260910000003 还创建 type / type_i18n /
// content_tag / class / content_class / content_relation。本包只供应 tag 单表；
// 这些同源表各为独立切片（type 20260925000118 / type_i18n 20260925000119），
// 整合人接线时不得复用本版本号。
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
package tag

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the tag table.
//
// 编号说明：v11 迁移号 20260910000003（tag 是该迁移文件第三张表）早于
// businessMigrations 已应用的版本头（ai_response_feedback 20261016118102），
// 直接镜像会构成向后回填（versionledger 拒绝乱序）。与 service/schema/collect
// 的延续版本先例一致，本切片使用严格递增的账本顺序号，落在 202609250001xx 块：
// D03 同批切片协调分配 art 20260925000113 / class 20260925000114 /
// content_relation 20260925000115 / content_class 20260925000116 /
// content_tag 20260925000117 / type 20260925000118 / type_i18n 20260925000119 /
// tag 20260925000120。该编号只是账本顺序，不改变上面的 v11 结构对应关系；
// 最终串行编号保留给整合人（跨域如有冲突由整合人重排）。
const Version = 20260925000120

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_tag_table"

// tagUp is the MySQL 8.4 DDL for `tag`, the final v11 shape after merging the
// 20260911000001 uk_slug ALTER:
//
//	PK id (unsigned int auto-increment)
//	name varchar(60) not null default '' — UNIQUE KEY uk_name
//	slug varchar(60) not null default '' — UNIQUE KEY uk_slug (merged ALTER)
//	use_count int unsigned not null default 0 — KEY idx_use_count (ordinary)
//	created_at datetime null
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var tagUp = []string{
	`CREATE TABLE IF NOT EXISTS tag (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '标签 ID',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '标签名（全局唯一）',
  slug VARCHAR(60) NOT NULL DEFAULT '' COMMENT 'URL 片段',
  use_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '被引用次数，内容迁移完后统一重算',
  created_at DATETIME NULL DEFAULT NULL COMMENT '首次出现时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_name (name),
  UNIQUE KEY uk_slug (slug),
  KEY idx_use_count (use_count)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='标签字典（v10 各表 *_tag 逗号串拆出）'`,
}

// tagDown undoes the tag table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var tagDown = []string{
	`DROP TABLE IF EXISTS tag`,
}

// Migrations returns the D03 tag migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      tagUp,
			Down:    tagDown,
		},
	}
}
