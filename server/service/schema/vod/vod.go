// Package vod implements the D02 schema slice for the vod main table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D02 vod-domain service layer
// (server/service/vod/...), whose GORM adapters read this table but deliberately
// do not create it.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/openapp —
// the F00 version ledger owns the full business-table lifecycle (apply in
// ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// This is a single-table slice: the wave-13 split carves the former
// fifteen-table aggregate package (S50200) into one package per table, and this
// package owns exactly the vod main table. The sibling slices — vod_i18n,
// vod_person, vod_play_source, vod_play_url, vod_down_source, vod_down_url,
// vod_plot, vod_audit_rule, vod_play_fail, vod_search, content_quality_score,
// player, play_server, downloader — each own their table in their own package;
// the integrator removes those tables from the old aggregate during serial
// wiring, so no table is double-owned.
//
// # v11 alignment
//
// The DDL mirrors v11 database/migrations/20260910000004_create_vod_tables.php
// (the vod main table block, lines 15–103). No subsequent ALTER touches the vod
// main table's create shape (the wave-11 vod ALTERs — duration_seconds
// generated columns, visible_updated / recycle_name / type_hits indexes — are
// not in domains/02-vod.md §B and have no Go consumer, so they stay out).
//
// # v11 facts reproduced
//
//   - PK id INT UNSIGNED AUTO_INCREMENT.
//   - 69 columns, including pic_screenshot JSON NULL (no DEFAULT, so the entity
//     model's *string field writes NULL rather than the empty string MySQL
//     rejects) and recycled_at DATETIME NULL — the v11 soft-delete marker
//     (non-NULL = in recycle bin), NOT a GORM deleted_at.
//   - 16 non-unique indexes: idx_list/idx_type1/idx_level/idx_hits/idx_hits_day/
//     idx_hits_week/idx_hits_month/idx_score/idx_created/idx_published/
//     idx_name(64)/idx_en(64)/idx_letter/idx_filter/idx_recycle/idx_group.
//   - NO unique key and NO foreign key: name/en may repeat across rows. The
//     per-vod uniqueness contracts (uk_vod_role_name, uk_vod_sid,
//     uk_vod_sid_nid, uk_vod_nid) live on the split tables, not here.
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the fourteen other vod-domain tables (their own schema slices);
//   - the write/read service layer (server/service/vod/...);
//   - registering this slice into initialize.businessMigrations (serial wiring).
package vod

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the vod main table. It is a continuation
// number, strictly above the wired head ai_response_feedback 20261016118102:
// the v11 CREATE timestamp 20260910000004 is shared by the whole vod family and
// sorts below the already-applied head, so it cannot be reused as-is. The final
// number within the integrator's serial ordering (alongside the sibling vod_*
// and config-table slices) is assigned by the integrator; this placeholder must
// stay unique within the ordered list.
const Version = 20261220000003

// migrationName mirrors the v11 migration class name for cross-reference.
const migrationName = "create_vod_table"

// vodUp is the MySQL 8.4 DDL for the vod main table, structurally identical to
// v11 database/migrations/20260910000004_create_vod_tables.php (the vod block).
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
//
//	PK id (unsigned int auto-increment)
//	69 columns (see v11 block lines 15–103)
//	16 non-unique indexes (idx_*)
//	no unique key, no foreign key
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var vodUp = []string{
	`CREATE TABLE IF NOT EXISTS vod (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '影片 ID',
  type_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '主分类 ID -> type.id',
  type_id_1 SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '父分类冗余',
  group_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '可见会员组',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '影片名称',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '副标题',
  en VARCHAR(255) NOT NULL DEFAULT '' COMMENT '英文名/URL 别名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0待审 1已审 2驳回 3草稿 4定时',
  audit_remark VARCHAR(255) NOT NULL DEFAULT '' COMMENT '审核备注（驳回理由）',
  letter CHAR(1) NOT NULL DEFAULT '' COMMENT '名称首字母，用于字母索引',
  color VARCHAR(6) NOT NULL DEFAULT '' COMMENT '标题颜色（6 位十六进制，不含 #）',
  pic VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '封面图 URL',
  pic_thumb VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '缩略图 URL',
  pic_slide VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '幻灯图 URL',
  pic_original VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '原图 URL',
  pic_screenshot JSON NULL DEFAULT NULL COMMENT '截图 URL 数组（v10 $ 分隔串）',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '简介',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '备注（如「更新至第 12 集」）',
  pubdate VARCHAR(100) NOT NULL DEFAULT '' COMMENT '上映日期原文，保持自由文本',
  published_at DATETIME NULL DEFAULT NULL COMMENT '定时上架时间',
  total MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '总集数',
  serial VARCHAR(20) NOT NULL DEFAULT '0' COMMENT '连载状态文本，如「更新至 12 集」',
  tv VARCHAR(30) NOT NULL DEFAULT '' COMMENT '电视台/平台',
  weekday VARCHAR(30) NOT NULL DEFAULT '' COMMENT '更新星期，如「周一,周四」',
  area VARCHAR(20) NOT NULL DEFAULT '' COMMENT '地区',
  lang VARCHAR(20) NOT NULL DEFAULT '' COMMENT '影片语种（内容属性，非界面语言）',
  year SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT 'v10 varchar(10)，非数字年份写 0',
  version VARCHAR(30) NOT NULL DEFAULT '' COMMENT '版本，如 TC/HD/蓝光',
  state VARCHAR(30) NOT NULL DEFAULT '' COMMENT '资源状态，如「正片」',
  author VARCHAR(60) NOT NULL DEFAULT '' COMMENT '编辑者',
  jump_url VARCHAR(150) NOT NULL DEFAULT '' COMMENT '跳转 URL，非空时详情页直接跳转',
  tpl VARCHAR(30) NOT NULL DEFAULT '' COMMENT '独立模板文件名，空=用分类/全局模板',
  tpl_play VARCHAR(30) NOT NULL DEFAULT '' COMMENT '独立播放页模板，空=用分类/全局模板',
  tpl_down VARCHAR(30) NOT NULL DEFAULT '' COMMENT '独立下载页模板，空=用分类/全局模板',
  is_end TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否完结 0=连载 1=完结',
  is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '1=锁定，采集不覆盖',
  level TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '推荐级别',
  copyright TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '版权片 0=否 1=是（不外显播放地址）',
  points SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '查看详情所需积分',
  points_play SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '播放所需积分',
  points_down SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '下载所需积分',
  hits INT UNSIGNED NOT NULL DEFAULT 0 COMMENT 'Redis 原子计数批量回写，不再逐次 UPDATE',
  hits_day INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '日点击量（定时任务清零）',
  hits_week INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '周点击量（定时任务清零）',
  hits_month INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '月点击量（定时任务清零）',
  duration VARCHAR(10) NOT NULL DEFAULT '' COMMENT '片长文本，如「120分钟」',
  up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '顶（赞）数',
  down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '踩数',
  score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0 COMMENT '平均评分 0.0-10.0',
  score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分总和',
  score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分人次',
  try_see SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '试看时长（分钟），0=不限',
  douban_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '豆瓣条目 ID',
  douban_score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0 COMMENT '豆瓣评分',
  reurl VARCHAR(255) NOT NULL DEFAULT '' COMMENT '资源站原始详情页 URL',
  pwd VARCHAR(10) NOT NULL DEFAULT '' COMMENT '访问密码，空=不需要',
  pwd_url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '密码验证页 URL',
  pwd_play VARCHAR(10) NOT NULL DEFAULT '' COMMENT '播放密码',
  pwd_play_url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '播放密码验证页 URL',
  pwd_down VARCHAR(10) NOT NULL DEFAULT '' COMMENT '下载密码',
  pwd_down_url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '下载密码验证页 URL',
  content MEDIUMTEXT NULL DEFAULT NULL COMMENT '详细介绍（HTML）',
  has_plot TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT 'v10 vod_plot',
  share_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '被分享次数',
  hits_at DATETIME NULL DEFAULT NULL COMMENT '最近点击时间',
  made_at DATETIME NULL DEFAULT NULL COMMENT '静态化生成时间',
  recycled_at DATETIME NULL DEFAULT NULL COMMENT '非 NULL=在回收站',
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
  KEY idx_score (status, score),
  KEY idx_created (created_at),
  KEY idx_published (status, published_at),
  KEY idx_name (name(64)),
  KEY idx_en (en(64)),
  KEY idx_letter (letter),
  KEY idx_filter (type_id, year, area, lang),
  KEY idx_recycle (recycled_at),
  KEY idx_group (group_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片主表'`,
}

// vodDown undoes the vod main table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var vodDown = []string{
	`DROP TABLE IF EXISTS vod`,
}

// Migrations returns the D02 vod-main-table migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      vodUp,
			Down:    vodDown,
		},
	}
}
