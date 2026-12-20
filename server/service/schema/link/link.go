// Package link implements the D03 catalog schema slice for the `link` table
// (导航友链 / friend links): an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// It is the wiring bridge between the F00 version ledger and the D03 catalog
// link service (server/service/catalog/links, v11 app/common/service/LinkService.php),
// whose Store binds against this table but deliberately does not create it:
// the F00 version ledger owns the full business-table lifecycle (apply in
// ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors the `link` block of v11
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (line 304) structurally, with the later
// database/migrations/20260918001101_add_status_to_link_and_vod_play_fail.php
// ALTER merged into the create statement so a single CREATE TABLE produces the
// final v11 table shape (table-owners.tsv row 30 flags `link` as "需核增量" —
// the increment being exactly this `status` column):
//
//	PK id SMALLINT UNSIGNED AUTO_INCREMENT
//	type TINYINT UNSIGNED NOT NULL DEFAULT 0        (0=首页 1=内页)
//	name VARCHAR(60) NOT NULL DEFAULT ''
//	sort SMALLINT NOT NULL DEFAULT 0                 (有符号)
//	url VARCHAR(255) NOT NULL DEFAULT ''
//	logo VARCHAR(255) NOT NULL DEFAULT ''
//	status TINYINT UNSIGNED NOT NULL DEFAULT 1       (20260918001101 ALTER, after logo)
//	created_at / updated_at DATETIME NULL
//	KEY idx_type_sort (type, sort)                  (非唯一)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// v11 事实（不改变本 DDL）：
//   - sort 是有符号 SMALLINT（迁移未声明 signed=>false），与 live_url.sort
//     （显式 unsigned）不同 —— LinkService.php:48 注明「link.sort 是有符号
//     SMALLINT」，域规格 03-catalog.md §A4 亦写「sort 有符号 SMALLINT 范围」。
//   - id 是 SMALLINT UNSIGNED（不是 INT/BIGINT），v11 迁移显式 smallinteger +
//     signed=>false + identity。
//   - status 来自 20260918001101 ALTER（0=禁用 1=启用，默认 1 兼容既有数据），
//     且 v11 未给 link 加 idx_status（站长手工维护的极小字典表，不加索引）；
//     只有基表建的 idx_type_sort 一条普通索引，无唯一键。
//   - 无软删列、无外键；批量删除物理删并级联删 link_i18n（应用层做）。
//
// 版本唯一性：本迁移文件（20260910000007）还创建 actor / actor_i18n / role /
// role_i18n / topic / topic_i18n / website / website_i18n / live_category /
// live / live_url / live_i18n。actor 切片已占用 v11 镜像号 20260910000007；
// 本包因此使用「续编版本」（严格大于已接线头），跨照 v11 以表结构与迁移名为准，
// 最终编号保留给整合人串行装配。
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
package link

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the link table.
//
// The v11 CREATE lives in 20260910000007_create_actor_topic_website_live_tables.php
// (a single file that creates thirteen tables), whose mirror number the sibling
// actor slice (server/service/schema/actor) already claims. There is therefore
// no unique v11 timestamp for link alone, so — like service/schema/actor_i18n
// and the other wave-13 single-table DDL slices — this slice uses a
// strictly-greater ledger-ordering-only continuation version. It sorts after
// the already-wired businessMigrations head (update 20260925000104) and after
// themedisplay 20260925000105; the integrator owns the final unique,
// strictly-ascending serial numbering (编号保留给整合人). Cross-reference to v11
// is by table shape and migration name, not by this ledger version number.
const Version = 20260925000107

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns (CreateActorTopicWebsiteLiveTables → the link block).
const migrationName = "create_link_table"

// linkUp is the MySQL 8.4 DDL for `link`, structurally identical to the link
// block of v11 20260910000007_create_actor_topic_website_live_tables.php with
// the 20260918001101 `status` ALTER merged in (the column sits after logo,
// matching the v11 `after logo` clause):
//
//	PK id (unsigned smallint auto-increment)
//	type tinyint unsigned not null default 0
//	name varchar(60) not null default ''
//	sort smallint not null default 0            (signed)
//	url varchar(255) not null default ''
//	logo varchar(255) not null default ''
//	status tinyint unsigned not null default 1   (20260918001101 ALTER)
//	created_at / updated_at datetime null
//	KEY idx_type_sort (type, sort)              (non-unique)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var linkUp = []string{
	`CREATE TABLE IF NOT EXISTS link (
  id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '友链 ID',
  type TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '友链位置 0=首页 1=内页',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '站点名称',
  sort SMALLINT NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '站点地址',
  logo VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'LOGO 图 URL',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=禁用 1=启用（20260918001101 ALTER 合并）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '添加时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  KEY idx_type_sort (type, sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='友情链接'`,
}

// linkDown undoes the link table. It is reversible (versionledger RollbackLast
// can remove the head version and this table).
var linkDown = []string{
	`DROP TABLE IF EXISTS link`,
}

// Migrations returns the D03 link migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      linkUp,
			Down:    linkDown,
		},
	}
}
