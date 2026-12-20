// Package manga implements the D03 catalog schema slice for the single `manga`
// main table: an explicit, versioned DDL migration (NOT GORM AutoMigrate)
// consumed by the shared server/service/schema/versionledger service.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect and the sibling service/schema/manga_i18n /
// service/schema/manga_chapter — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors the `manga` block of v11
// database/migrations/20260910000006_create_manga_tables.php (lines 15-73),
// structurally identical (columns, types, widths, defaults, PK id, the eleven
// secondary KEYs, InnoDB / utf8mb4_0900_ai_ci). The v11 CREATE already carries
// the soft-delete column (`recycled_at`, NULL=正常) and needs no
// 2026091200000x recycled_at ALTER merged, unlike actor / role / topic /
// website (their recycled_at came from later ALTERs).
//
// Out of scope by design (no Go consumer yet, not in domains/03-catalog.md §B
// whose columns are authoritative per docs/reference/raw/tables.tsv):
//   - seo_title / seo_des from the later
//     20260920000802_add_seo_fields_to_content_tables.php ALTER (shared with
//     vod / art) are NOT merged — same convention as the integrated
//     service/schema/vod main table, which likewise keeps the "field exists
//     but no consumer" columns out.
//   - check_state / check_reason / check_time + idx_manga_check_state from
//     20261023142301_add_content_check_columns_and_log_table.php are NOT
//     merged — the D15 content-check reader has no Go consumer bound to the
//     manga table yet, matching the integrated vod slice.
//
// v11 事实（不改变本 DDL）：
//   - id 是 INT UNSIGNED AUTO_INCREMENT（主表自增，与章节 manga_chapter.id 的
//     BIGINT 不同）。
//   - name / en / sub 均无 UNIQUE 键（同名漫画可并存）；idx_name / idx_en
//     不存在，v11 只对 name 建前缀索引 idx_name (name(64))，en 不建索引
//     （与 actor 同时建 idx_name + idx_en 不同，漫画只有 idx_name）。
//   - score 是 DECIMAL(3,1) UNSIGNED（0.0-10.0），serial 是 VARCHAR(20)
//     DEFAULT '0'（字符串 '0'，非数值），hits 系列为 UNSIGNED 计数。
//   - content 是 MEDIUMTEXT（v11 text limit 16777215，16 MiB），pic_screenshot
//     是 JSON NULL（无 DEFAULT，实体模型 *string 写 NULL 而非空串）。
//   - recycled_at 软删（非 GORM deleted_at），进回收站置时间戳、恢复置 NULL，
//     与 art / vod 同契约（domains/03-catalog.md §A3）。
//   - 无外键：type_id / type_id_1 / group_id 均为注释语义软引用。
//
// # Version numbering
//
// The v11 CREATE migration is 20260910000006_create_manga_tables.php, which
// creates three tables — manga (line 15, this slice), manga_i18n (line 78,
// sibling F01184) and manga_chapter (line 92, sibling F01183). That v11
// timestamp is shared by all three and also sorts far below the
// already-wired businessMigrations head (update 20260925000104), so mirroring
// it would be a backward gap-fill. Following the established wave-13
// convention (service/schema/annex, service/schema/themedisplay,
// service/schema/annex_tool_execution), this slice uses a strictly-greater
// ledger-ordering-only continuation version and cross-references v11 by table
// shape and migration name, not by ledger version number.
//
// The v11 file order is manga → manga_i18n → manga_chapter. The siblings have
// already reserved manga_i18n = 20260925000109 and manga_chapter =
// 20260925000113; this slice takes 20260925000107 — strictly greater than the
// wired head (20260925000104), below both siblings to preserve the v11 file
// order, and clear of the other in-tree reservations (themedisplay 00105,
// annex / actor_i18n 00106, annex_tool_* 00110-00112). manga_i18n.manga_id and
// manga_chapter.manga_id soft-reference manga.id without a foreign key, so the
// ordering is logical (not functional); the integrator owns the final serial
// numbering (编号保留给整合人) and must keep the list strictly ascending and
// unique when wiring this slice alongside its siblings and the other wave-13
// table slices.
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
package manga

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration. See the
// package comment for the numbering rationale: it is a ledger-ordering-only
// continuation version, cross-referenced to v11 by table shape (the v11 CREATE
// migration 20260910000006 is shared by manga / manga_i18n / manga_chapter and
// sorts below the wired head).
const Version = 20260925000107

// migrationName mirrors the v11 migration class name (CreateMangaTables),
// narrowed to the single table this package owns.
const migrationName = "create_manga_table"

// mangaUp is the MySQL 8.4 DDL for manga, structurally identical to the manga
// block of v11 database/migrations/20260910000006_create_manga_tables.php:
//
//	PK id (unsigned int auto-increment)
//	type_id / type_id_1 / group_id smallint unsigned not null default 0
//	name / sub / en varchar(255) not null default ''
//	status / level / is_locked tinyint unsigned not null default 0
//	letter char(1) not null default ''
//	color varchar(6) not null default ''
//	source_name varchar(30) not null default ''
//	author varchar(255) not null default ''
//	pic / pic_thumb / pic_slide varchar(1024) not null default ''
//	pic_screenshot json null
//	blurb varchar(255) / remarks varchar(100) / jump_url varchar(150) /
//	tpl varchar(30) not null default ''
//	points / points_detail smallint unsigned not null default 0
//	up / down / score_all / score_num / total mediumint unsigned not null default 0
//	hits / hits_day / hits_week / hits_month int unsigned not null default 0
//	score decimal(3,1) unsigned not null default 0.0
//	pwd varchar(10) / pwd_url varchar(255) not null default ''
//	content mediumtext null
//	serial varchar(20) not null default '0'
//	chapter_from varchar(255) not null default ''
//	age_rating / orientation / is_vip tinyint unsigned not null default 0
//	copyright_info varchar(255) not null default ''
//	hits_at / made_at / last_chapter_at / recycled_at / created_at /
//	updated_at datetime null
//	KEY idx_list (type_id, status, updated_at)
//	KEY idx_type1 (type_id_1, status, updated_at)
//	KEY idx_level (level, status, updated_at)
//	KEY idx_hits (status, hits), KEY idx_hits_day (status, hits_day)
//	KEY idx_hits_week (status, hits_week), KEY idx_hits_month (status, hits_month)
//	KEY idx_created (created_at), KEY idx_name (name(64))
//	KEY idx_letter (letter), KEY idx_recycle (recycled_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the
// versionledger GormStore's MySQL crash-consistency strategy. manga has no
// unique key on name/en/sub (同名漫画可并存), only the eleven ordinary
// secondary indexes above.
var mangaUp = []string{
	`CREATE TABLE IF NOT EXISTS manga (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '漫画 ID',
  type_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '主分类 ID -> type.id',
  type_id_1 SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '父分类 ID，冗余便于按父类筛选',
  group_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '可见会员组 ID -> user_group.id',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '漫画名称',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '副标题',
  en VARCHAR(255) NOT NULL DEFAULT '' COMMENT '英文名/URL 别名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '状态 0=待审 1=已审',
  letter CHAR(1) NOT NULL DEFAULT '' COMMENT '名称首字母，用于字母索引',
  color VARCHAR(6) NOT NULL DEFAULT '' COMMENT '标题颜色（6 位十六进制，不含 #）',
  source_name VARCHAR(30) NOT NULL DEFAULT '' COMMENT '来源（v10 manga_from）',
  author VARCHAR(255) NOT NULL DEFAULT '' COMMENT '作者',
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
  points_detail SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '每章所需积分',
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
  content MEDIUMTEXT NULL DEFAULT NULL COMMENT '详细介绍（HTML）',
  serial VARCHAR(20) NOT NULL DEFAULT '0' COMMENT '连载状态文本，如「更新至 12 集」',
  total MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '总章节数',
  chapter_from VARCHAR(255) NOT NULL DEFAULT '' COMMENT '章节来源标识',
  age_rating TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0全年龄 1=12+ 2=18+',
  orientation TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '1左到右 2右到左 3垂直',
  is_vip TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否 VIP 专享 0=否 1=是',
  copyright_info VARCHAR(255) NOT NULL DEFAULT '' COMMENT '版权声明文本',
  hits_at DATETIME NULL DEFAULT NULL COMMENT '最近点击时间',
  made_at DATETIME NULL DEFAULT NULL COMMENT '静态页生成时间',
  last_chapter_at DATETIME NULL DEFAULT NULL COMMENT 'v10 manga_last_update_time',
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='漫画主表'`,
}

// mangaDown undoes the manga table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var mangaDown = []string{
	`DROP TABLE IF EXISTS manga`,
}

// Migrations returns the D03 manga schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      mangaUp,
			Down:    mangaDown,
		},
	}
}
