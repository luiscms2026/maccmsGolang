// Package actor implements the D03 catalog schema slice for the actor table:
// an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service.
//
// actor is the 「演员/人物」 main table written and read by the D03 catalog
// actor service (server/service/catalog/actor, v11 ActorService /
// app/common/service/ActorService.php) and read by the SSR actor detail/list
// pages (KindActor in service/ssr/urlrule, metadata, seometa). The catalog
// actor service's Store binds against this table but deliberately does not
// create it: the F00 version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp and
// service/schema/sign — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the `actor` block of v11
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// structurally (columns, types, widths, defaults, PK, KEY idx_list / idx_level /
// idx_name / idx_en / idx_letter / idx_area_sex / idx_hits, InnoDB /
// utf8mb4_0900_ai_ci), with the later soft-delete ALTER merged into the create
// statement so the CREATE TABLE produces the final table shape:
//
//   - 20260912000001_add_recycled_at_to_actor_role.php adds `recycled_at`
//     (datetime null, NULL=正常) plus `KEY idx_recycle (recycled_at)`, the same
//     recycle-bin column contract as art/vod/manga (domains/03-catalog.md §A3:
//     文章/漫画/演员/角色/专题/网站回收用 recycled_at 软删，非 GORM deleted_at).
//
// v11 事实（不改变本 DDL）：
//   - letter/sex 都是 CHAR(1)（名称首字母 / 性别 男/女，空=未知）。
//   - birthday/height/weight/blood/starsign 是自由文本 VARCHAR，不强制 DATE
//     （v10 常见非法日期/非结构化数值）。
//   - name/en/alias 无 UNIQUE 键（同名演员可并存）；idx_name / idx_en 用前缀
//     64 前缀索引（与 v11 ->addIndex limit 64 一致）。
//   - score 是 DECIMAL(3,1) UNSIGNED（0.0–10.0），hits 系列为 UNSIGNED 计数。
//
// 版本唯一性：本迁移文件（20260910000007）还创建 actor_i18n / role /
// role_i18n / topic / topic_i18n / website / website_i18n / live_category /
// live / live_url / live_i18n / link。本包只供应 actor 单表；这些同源表各为
// 独立切片，整合人接线时不得复用 20260910000007，须各自使用不同版本号。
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
package actor

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the actor table, mirroring the v11
// migration 20260910000007_create_actor_topic_website_live_tables.php for
// cross-reference. It must be unique within the integrator's serial migration
// ordering; the other tables from that same v11 migration file (actor_i18n /
// role / role_i18n / topic / topic_i18n / website / website_i18n / live_* /
// link) must each use a distinct version when wired alongside this one.
const Version = 20260910000007

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_actor_table"

// actorUp is the MySQL 8.4 DDL for actor, structurally identical to the actor
// block of v11 20260910000007_create_actor_topic_website_live_tables.php with
// the 20260912000001 recycled_at ALTER merged:
//
//	PK id (unsigned int auto-increment)
//	type_id / type_id_1 smallint unsigned not null default 0
//	name / en / alias varchar(255) not null default ''
//	status / is_locked / level tinyint unsigned not null default 0
//	letter / sex char(1) not null default ''
//	color varchar(6) not null default ''
//	pic varchar(1024) not null default ''
//	blurb varchar(255) / remarks varchar(100) / area varchar(20) /
//	height varchar(10) / weight varchar(10) / birthday varchar(10) /
//	birth_area varchar(20) / blood varchar(10) / starsign varchar(10) /
//	school varchar(20) / works varchar(255) not null default ''
//	hits / hits_day / hits_week / hits_month int unsigned not null default 0
//	score decimal(3,1) unsigned not null default 0.0
//	score_all / score_num / up / down mediumint unsigned not null default 0
//	tpl varchar(30) / jump_url varchar(150) not null default ''
//	content text null
//	hits_at / made_at / created_at / updated_at datetime null
//	recycled_at datetime null (merged ALTER, NULL=正常)
//	KEY idx_list (type_id, status, updated_at)
//	KEY idx_level (level, status, updated_at)
//	KEY idx_name (name(64)), KEY idx_en (en(64))
//	KEY idx_letter (letter), KEY idx_area_sex (area, sex)
//	KEY idx_hits (status, hits), KEY idx_recycle (recycled_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var actorUp = []string{
	`CREATE TABLE IF NOT EXISTS actor (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '演员 ID',
  type_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '主分类 ID -> type.id',
  type_id_1 SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '父分类 ID，冗余便于按父类筛选',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '姓名',
  en VARCHAR(255) NOT NULL DEFAULT '' COMMENT '英文名/URL 别名',
  alias VARCHAR(255) NOT NULL DEFAULT '' COMMENT '别名/曾用名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '状态 0=待审 1=已审',
  is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '锁定 0=否 1=是（采集不覆盖）',
  letter CHAR(1) NOT NULL DEFAULT '' COMMENT '名称首字母，用于字母索引',
  sex CHAR(1) NOT NULL DEFAULT '' COMMENT '性别 男/女，空=未知',
  color VARCHAR(6) NOT NULL DEFAULT '' COMMENT '标题颜色（6 位十六进制，不含 #）',
  pic VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '头像/写真 URL',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '简介',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '备注（如「更新至第 12 集」）',
  area VARCHAR(20) NOT NULL DEFAULT '' COMMENT '地区',
  height VARCHAR(10) NOT NULL DEFAULT '' COMMENT '身高文本，如「175cm」',
  weight VARCHAR(10) NOT NULL DEFAULT '' COMMENT '体重文本，如「60kg」',
  birthday VARCHAR(10) NOT NULL DEFAULT '' COMMENT '自由文本，v10 常见非法日期，不强制 DATE',
  birth_area VARCHAR(20) NOT NULL DEFAULT '' COMMENT '出生地',
  blood VARCHAR(10) NOT NULL DEFAULT '' COMMENT '血型',
  starsign VARCHAR(10) NOT NULL DEFAULT '' COMMENT '星座',
  school VARCHAR(20) NOT NULL DEFAULT '' COMMENT '毕业院校',
  works VARCHAR(255) NOT NULL DEFAULT '' COMMENT '代表作品文本',
  level TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '推荐级别 0=不推荐，数值越大越靠前',
  hits INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '总点击量',
  hits_day INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '日点击量（定时任务清零）',
  hits_week INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '周点击量（定时任务清零）',
  hits_month INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '月点击量（定时任务清零）',
  score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0 COMMENT '平均评分 0.0-10.0',
  score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分总和',
  score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分人次',
  up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '顶（赞）数',
  down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '踩数',
  tpl VARCHAR(30) NOT NULL DEFAULT '' COMMENT '独立模板文件名，空=用分类/全局模板',
  jump_url VARCHAR(150) NOT NULL DEFAULT '' COMMENT '跳转 URL，非空时详情页直接跳转',
  content TEXT NULL DEFAULT NULL COMMENT '人物简介（HTML）',
  hits_at DATETIME NULL DEFAULT NULL COMMENT '最近点击时间',
  made_at DATETIME NULL DEFAULT NULL COMMENT '静态页生成时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '入库时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '资料更新时间',
  recycled_at DATETIME NULL DEFAULT NULL COMMENT '进回收站时间，NULL=正常（20260912000001 ALTER 合并）',
  PRIMARY KEY (id),
  KEY idx_list (type_id, status, updated_at),
  KEY idx_level (level, status, updated_at),
  KEY idx_name (name(64)),
  KEY idx_en (en(64)),
  KEY idx_letter (letter),
  KEY idx_area_sex (area, sex),
  KEY idx_hits (status, hits),
  KEY idx_recycle (recycled_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='演员/人物'`,
}

// actorDown undoes the actor table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var actorDown = []string{
	`DROP TABLE IF EXISTS actor`,
}

// Migrations returns the D03 actor migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      actorUp,
			Down:    actorDown,
		},
	}
}
