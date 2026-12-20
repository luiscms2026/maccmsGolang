// Package art implements the D03 schema slice for the `art` main table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D03 article CRUD model
// (server/service/catalog/art), whose Store reads and writes this table but
// deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign and themedisplay — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger and cannot roll back; it would
// also silently drift the table away from the v11 shape. The catalog/art Store
// therefore stays AutoMigrate-free and the table is created here by explicit
// DDL, structurally identical to v11 database/migrations/
// 20260910000005_create_art_tables.php:15 (the `art` block only).
//
// The same v11 migration file also creates `art_i18n` (its second block at
// line 72). That table is a separate Go slice (server/service/schema/art_i18n,
// task F01125), which already claimed the v11 migration timestamp
// 20260910000005 as its ledger version. To avoid a ledger-version collision in
// the integrator's serial DDL ordering, this `art` slice therefore uses a
// serial continuation version (strictly after the currently wired head,
// update 20260925000104) instead of mirroring the shared v11 timestamp. The
// final version number is the integrator's to assign during serial wiring; the
// cross-reference to v11 is by table shape and migration name, not by ledger
// version number.
//
// No later v11 ALTER touches the `art` main table: 20261010110001
// (issue #742) and 20261010130001 (issue #792) only add columns to art_i18n /
// topic_i18n, so nothing is merged here. The `art` table keeps v11's
// `recycled_at` datetime soft-delete (NOT GORM's deleted_at) — the recycle/
// restore/physical-delete semantics are owned by the catalog/content
// RecycleBinService (task T27).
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
package art

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the `art` table. It is a serial
// continuation version (strictly after the currently wired head, update
// 20260925000104, and after the themedisplay slice 20260925000105). It does
// NOT mirror the v11 migration timestamp 20260910000005 — that number is
// shared with art_i18n (same v11 migration file) and was already claimed by
// the art_i18n slice (F01125). The final number is the integrator's to assign
// during serial wiring; cross-reference to v11 is by table shape and migration
// name, not by ledger version number.
const Version = 20260925000113

// migrationName mirrors the v11 migration class name (the create_art_tables
// migration creates both `art` and `art_i18n`; this slice owns `art` only).
const migrationName = "create_art_tables"

// artUp is the MySQL 8.4 DDL for the `art` table, structurally identical to
// v11 database/migrations/20260910000005_create_art_tables.php:15 (the `art`
// block). Column order follows the v11 create order; text columns with limit
// 16777215 are MEDIUMTEXT; score is DECIMAL(3,1) UNSIGNED; pic_screenshot is
// JSON NULL; recycled_at is the soft-delete column (NULL = visible).
var artUp = []string{
	`CREATE TABLE IF NOT EXISTS art (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '文章 ID',
  type_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '主分类 ID -> type.id',
  type_id_1 SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '父分类 ID，冗余便于按父类筛选',
  group_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '可见会员组 ID -> user_group.id',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '文章标题',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '副标题',
  en VARCHAR(255) NOT NULL DEFAULT '' COMMENT '英文名/URL 别名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '状态 0=待审 1=已审',
  letter CHAR(1) NOT NULL DEFAULT '' COMMENT '名称首字母，用于字母索引',
  color VARCHAR(6) NOT NULL DEFAULT '' COMMENT '标题颜色（6 位十六进制，不含 #）',
  source_name VARCHAR(30) NOT NULL DEFAULT '' COMMENT '来源（v10 art_from）',
  author VARCHAR(30) NOT NULL DEFAULT '' COMMENT '作者',
  pic VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '封面图 URL',
  pic_thumb VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '缩略图 URL',
  pic_slide VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '幻灯图 URL',
  pic_screenshot JSON NULL DEFAULT NULL COMMENT '截图 URL 数组',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '简介',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '备注（如「更新至第 12 集」）',
  jump_url VARCHAR(150) NOT NULL DEFAULT '' COMMENT '跳转 URL，非空时详情页直接跳转',
  tpl VARCHAR(30) NOT NULL DEFAULT '' COMMENT '独立模板文件名，空=用分类/全局模板',
  level TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '推荐级别 0=不推荐，数值越大越靠前',
  is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '锁定 0=否 1=是（采集不覆盖）',
  points SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '查看所需积分',
  points_detail SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '查看分页正文所需积分',
  up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '顶（赞）数',
  down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '踩数',
  hits INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '总点击量',
  hits_day INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '日点击量（定时任务清零）',
  hits_week INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '周点击量（定时任务清零）',
  hits_month INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '月点击量（定时任务清零）',
  score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0 COMMENT '平均评分 0.0-10.0',
  score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分总和',
  score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分人次',
  pwd VARCHAR(10) NOT NULL DEFAULT '' COMMENT '访问密码，空=不需要',
  pwd_url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '密码验证页 URL',
  title MEDIUMTEXT NULL DEFAULT NULL COMMENT '分页小节标题（v10 art_title）',
  note MEDIUMTEXT NULL DEFAULT NULL COMMENT '编者按/摘要备注',
  content MEDIUMTEXT NULL DEFAULT NULL COMMENT '详细介绍（HTML）',
  hits_at DATETIME NULL DEFAULT NULL COMMENT '最近点击时间',
  made_at DATETIME NULL DEFAULT NULL COMMENT '静态页生成时间',
  recycled_at DATETIME NULL DEFAULT NULL COMMENT '进回收站时间，NULL=正常',
  created_at DATETIME NULL DEFAULT NULL COMMENT '入库时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '内容更新时间',
  PRIMARY KEY (id),
  KEY idx_list (type_id, status, updated_at),
  KEY idx_type1 (type_id_1, status, updated_at),
  KEY idx_level (level, status, updated_at),
  KEY idx_hits (status, hits),
  KEY idx_hits_day (status, hits_day),
  KEY idx_hits_week (status, hits_week),
  KEY idx_hits_month (status, hits_month),
  KEY idx_created (created_at),
  KEY idx_name (name(64)),
  KEY idx_letter (letter),
  KEY idx_recycle (recycled_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='文章/小说主表'`,
}

// artDown undoes the `art` table. It is reversible (versionledger RollbackLast
// can remove the head version and this table).
var artDown = []string{
	`DROP TABLE IF EXISTS art`,
}

// Migrations returns the D03 `art` migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      artUp,
			Down:    artDown,
		},
	}
}
