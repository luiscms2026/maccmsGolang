// Package website implements the D03 catalog schema slice for the website
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service.
//
// website is the 「网址导航/网站收录」 main table written and read by the D03
// catalog website service (server/service/catalog/website, v11 WebsiteService /
// app/common/service/WebsiteService.php and WebsitePublicService /
// app/common/service/WebsitePublicService.php) and read by the SSR website
// detail/list pages (KindWebsite in service/ssr/urlrule, metadata, seometa).
// The catalog website service's Store/Repository bind against this table but
// deliberately do not create it: the F00 version ledger owns the table
// lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/actor,
// service/schema/topic and service/schema/topic_i18n — the F00 version ledger
// owns the full business-table lifecycle (apply in ascending version order,
// record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger,
// cannot roll back, and would silently drift the table away from the v11
// shape.
//
// The DDL mirrors the `website` block of v11
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// structurally (columns, types, widths, defaults, PK, KEY idx_list /
// idx_level / idx_hits / idx_referer / idx_name / idx_letter, InnoDB /
// utf8mb4_0900_ai_ci), with the later soft-delete ALTER merged into the create
// statement so the CREATE TABLE produces the final table shape:
//
//   - 20260912000002_add_recycled_at_to_topic_website.php adds `recycled_at`
//     (datetime null, NULL=正常) plus `KEY idx_recycle (recycled_at)`, the same
//     recycle-bin column contract as art/vod/manga/actor/role/topic
//     (domains/03-catalog.md §A3: 文章/漫画/演员/角色/专题/网站回收用
//     recycled_at 时间戳软删，非 GORM deleted_at).
//
// v11 事实（不改变本 DDL）：
//   - name 是 VARCHAR(60)（网站名比 actor.name 的 255 窄）；sub/en 是
//     VARCHAR(255)。
//   - status 默认 0（0=待审 1=已审），与 actor/role 同、与 topic 的默认 1 不同。
//   - sort 是 **有符号** INT（v11 用 plain `integer`，无 `signed => false`），
//     catalog/website 的 sortMax=2147483647 即此列上限；letter 是 CHAR(1)。
//   - pic_screenshot 是 JSON NULL（截图 URL 数组）；content 是 MEDIUMTEXT
//     NULL（v11 `text` limit 16777215，与 catalog/website 的
//     contentMaxBytes=16777215 一致）。
//   - referer / referer_day / referer_week / referer_month 是 UNSIGNED 计数
//     （带回流量），与 hits 系列并列，均只读不随管理写提交（catalog/website
//     allowedTopLevelKeys 明确拒绝 hits/referer/score/up/down）。
//   - name/en 无 UNIQUE 键（同名网站可并存）；idx_name 无前缀限制（name 仅
//     60 宽，整列即可，与 actor/topic 的 name(64) 前缀索引不同）。
//   - score 是 DECIMAL(3,1) UNSIGNED（0.0–10.0）。
//
// 版本唯一性：本迁移文件（20260910000007）还创建 actor / actor_i18n / role /
// role_i18n / topic / topic_i18n / website_i18n / live_category / live /
// live_url / live_i18n / link。本包只供应 website 单表；其中 actor 切片已
// 占用 20260910000007，其余同源表各为独立切片，整合人接线时须各自使用不同
// 版本号。本包因此使用「续编版本」（严格大于已接线头 20261016118102 的
// ai_response_feedback 与兄弟切片 topic 20261016118103 / topic_i18n
// 20261016118104），最终编号保留给整合人。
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
package website

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the website table slice.
//
// The v11 CREATE migration is 20260910000007, which the sibling actor slice
// (server/service/schema/actor, task F01103) already claims — that v11 file
// creates thirteen tables, each an independent F slice. Reusing 20260910000007
// here would collide with actor; the recycled_at ALTER 20260912000002 is
// shared with topic. There is therefore no unique v11 timestamp for website
// alone, so — like service/schema/topic and service/schema/topic_i18n's
// continuing versions — this slice uses a strictly-greater ledger-ordering-only
// version (greater than the already-wired head ai_response_feedback
// 20261016118102, and greater than the sibling topic 20261016118103 and
// topic_i18n 20261016118104). It does not change the v11 structural
// correspondence documented above, and the integrator owns the final serial
// numbering (编号保留给整合人).
const Version = 20261016118105

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_website_table"

// websiteUp is the MySQL 8.4 DDL for website, structurally identical to the
// website block of v11 20260910000007_create_actor_topic_website_live_tables.php
// with the 20260912000002 recycled_at ALTER merged:
//
//	PK id (unsigned int auto-increment)
//	type_id / type_id_1 smallint unsigned not null default 0
//	name varchar(60) / sub varchar(255) / en varchar(255) not null default ''
//	status tinyint unsigned not null default 0 (0=待审 1=已审)
//	letter char(1) / color varchar(6) not null default ''
//	is_locked tinyint unsigned not null default 0
//	sort int not null default 0 (signed, 越小越靠前)
//	jump_url varchar(255) / pic varchar(1024) not null default ''
//	pic_screenshot json null (截图 URL 数组)
//	logo varchar(255) / area varchar(20) / lang varchar(20) not null default ''
//	level tinyint unsigned not null default 0
//	hits / hits_day / hits_week / hits_month int unsigned not null default 0
//	referer / referer_day / referer_week / referer_month int unsigned not null default 0
//	score decimal(3,1) unsigned not null default 0.0
//	score_all / score_num / up / down mediumint unsigned not null default 0
//	remarks varchar(100) / tpl varchar(30) / blurb varchar(255) not null default ''
//	content mediumtext null (v11 text limit 16777215)
//	hits_at / made_at / referer_at / created_at / updated_at datetime null
//	recycled_at datetime null (merged ALTER, NULL=正常)
//	KEY idx_list (type_id, status, sort)
//	KEY idx_level (level, status)
//	KEY idx_hits (status, hits)
//	KEY idx_referer (status, referer)
//	KEY idx_name (name)
//	KEY idx_letter (letter)
//	KEY idx_recycle (recycled_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var websiteUp = []string{
	`CREATE TABLE IF NOT EXISTS website (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '网址 ID',
  type_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '主分类 ID -> type.id',
  type_id_1 SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '父分类 ID，冗余便于按父类筛选',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '站点名称',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '副标题',
  en VARCHAR(255) NOT NULL DEFAULT '' COMMENT '英文名/URL 别名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '状态 0=待审 1=已审',
  letter CHAR(1) NOT NULL DEFAULT '' COMMENT '名称首字母，用于字母索引',
  color VARCHAR(6) NOT NULL DEFAULT '' COMMENT '标题颜色（6 位十六进制，不含 #）',
  is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '锁定 0=否 1=是（采集不覆盖）',
  sort INT NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  jump_url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '跳转 URL，非空时详情页直接跳转',
  pic VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '封面图 URL',
  pic_screenshot JSON NULL DEFAULT NULL COMMENT '截图 URL 数组',
  logo VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'LOGO 图 URL',
  area VARCHAR(20) NOT NULL DEFAULT '' COMMENT '地区',
  lang VARCHAR(20) NOT NULL DEFAULT '' COMMENT '站点语言（内容属性）',
  level TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '推荐级别 0=不推荐，数值越大越靠前',
  hits INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '总点击量',
  hits_day INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '日点击量（定时任务清零）',
  hits_week INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '周点击量（定时任务清零）',
  hits_month INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '月点击量（定时任务清零）',
  referer INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '总带回流量数',
  referer_day INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '日带回流量数',
  referer_week INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '周带回流量数',
  referer_month INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '月带回流量数',
  score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0 COMMENT '平均评分 0.0-10.0',
  score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分总和',
  score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分人次',
  up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '顶（赞）数',
  down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '踩数',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '备注（如「更新至第 12 集」）',
  tpl VARCHAR(30) NOT NULL DEFAULT '' COMMENT '独立模板文件名，空=用分类/全局模板',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '简介',
  content MEDIUMTEXT NULL DEFAULT NULL COMMENT '站点介绍（HTML）',
  hits_at DATETIME NULL DEFAULT NULL COMMENT '最近点击时间',
  made_at DATETIME NULL DEFAULT NULL COMMENT '静态页生成时间',
  referer_at DATETIME NULL DEFAULT NULL COMMENT '最近带回流量时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '收录时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '资料更新时间',
  recycled_at DATETIME NULL DEFAULT NULL COMMENT '进回收站时间，NULL=正常（20260912000002 ALTER 合并）',
  PRIMARY KEY (id),
  KEY idx_list (type_id, status, sort),
  KEY idx_level (level, status),
  KEY idx_hits (status, hits),
  KEY idx_referer (status, referer),
  KEY idx_name (name),
  KEY idx_letter (letter),
  KEY idx_recycle (recycled_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='网址导航'`,
}

// websiteDown undoes the website table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var websiteDown = []string{
	`DROP TABLE IF EXISTS website`,
}

// Migrations returns the D03 website migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL,
// never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      websiteUp,
			Down:    websiteDown,
		},
	}
}
