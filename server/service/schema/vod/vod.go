// Package vod implements the D02 schema slice for the fifteen vod-domain
// tables: explicit, versioned DDL migrations (NOT GORM AutoMigrate) consumed
// by the shared versionledger service (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/openapp —
// the F00 version ledger owns the full business-table lifecycle (apply in
// ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the tables away
// from the v11 shape (e.g. add columns the v11 migration never declared).
//
// The DDL mirrors v11 database/migrations/20260910000004_create_vod_tables.php
// (the 10 vod tables), 20260910000001_create_config_tables.php (player /
// play_server / downloader), 20260920000401_create_content_quality_score_table.php
// and 20260921000601_create_vod_audit_rule_hit_table.php, with the subsequent
// ALTERs merged into the create statements so each CREATE TABLE produces the
// final table shape:
//
//   - vod_play_fail: the later 20260918001101 ALTER adds `status`
//     (tinyint unsigned default 0) and `idx_status`; those are baked in here
//     (domains/02-vod.md §B notes the建表态非最终, Go 建表须合并该 ALTER).
//   - vod.pic_screenshot is JSON NULL (no DEFAULT), so the entity model's
//     *string field writes NULL rather than the empty string MySQL rejects.
//   - content_quality_score: the later 20261010190001 ALTER (v10 four-dim
//     scores) is merged — total_score becomes DECIMAL(5,2) and
//     score_behavior/score_interact/score_complete/score_fresh/is_cold_start
//     plus idx_cold_score are present, matching the contentquality.Score model
//     the read-only adapter binds against.
//
// Out of scope by design (owned by other domains or later slices):
//   - `config` from create_config_tables.php is D01 config scope, not here.
//   - `vod_search` from create_vod_tables.php is D04 search scope, not here.
//   - The wave-11 vod ALTERs (duration_seconds generated columns, the
//     visible_updated / recycle_name / type_hits indexes) are not in
//     domains/02-vod.md §B and have no Go consumer yet; they stay out.
//
// Reentrancy: MySQL DDL is not transactional. Every statement is therefore
// reentrant (CREATE TABLE IF NOT EXISTS / DROP TABLE IF EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package vod

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Ledger versions, mirroring the v11 migration timestamps for cross-reference.
// They must be unique within the integrator's serial migration ordering.
const (
	// VersionConfigTables is player/play_server/downloader (the vod part of v11
	// 20260910000001_create_config_tables.php; `config` itself is D01).
	VersionConfigTables = 20260910000001
	// VersionVodTables is the 10 vod tables (v11
	// 20260910000004_create_vod_tables.php, minus D04's vod_search).
	VersionVodTables = 20260910000004
	// VersionContentQuality is content_quality_score (v11 20260920000401 with
	// the 20261010190001 v10-scores ALTER merged).
	VersionContentQuality = 20260920000401
	// VersionAuditRuleHit is vod_audit_rule_hit (v11 20260921000601).
	VersionAuditRuleHit = 20260921000601
)

const (
	configTablesName   = "create_player_play_server_downloader"
	vodTablesName      = "create_vod_tables"
	contentQualityName = "create_content_quality_score"
	auditRuleHitName   = "create_vod_audit_rule_hit"
)

// configTablesUp is the MySQL 8.4 DDL for the three D02 config tables, taken
// from v11 database/migrations/20260910000001_create_config_tables.php
// (player / play_server / downloader blocks only). PK id, UNIQUE KEY uk_code,
// KEY idx_status_sort; options is JSON NULL.
var configTablesUp = []string{
	`CREATE TABLE IF NOT EXISTS player (
  id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '播放器 ID',
  code VARCHAR(30) NOT NULL DEFAULT '' COMMENT '播放器标识，对应 vod_play_source.flag',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '播放器内部名称',
  show_name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '前台显示名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=停用 1=启用',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  target TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=当前页 1=新窗口',
  parse_url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '解析接口',
  is_parse TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否需要解析 0=否 1=是',
  tip VARCHAR(255) NOT NULL DEFAULT '' COMMENT '播放页提示文案',
  options JSON NULL DEFAULT NULL COMMENT '播放器其余参数',
  created_at DATETIME NULL DEFAULT NULL COMMENT '添加时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_code (code),
  KEY idx_status_sort (status, sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='播放器配置（v10 extra/vodplayer.php）'`,

	`CREATE TABLE IF NOT EXISTS play_server (
  id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '播放服务器 ID',
  code VARCHAR(30) NOT NULL DEFAULT '' COMMENT '服务器标识，对应 vod_play_source.server',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '服务器显示名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=禁用 1=正常',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  options JSON NULL DEFAULT NULL COMMENT '其余参数（超时、鉴权等）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '添加时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_code (code),
  KEY idx_status_sort (status, sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='播放服务器配置（v10 extra/vodserver.php）'`,

	`CREATE TABLE IF NOT EXISTS downloader (
  id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '下载器 ID',
  code VARCHAR(30) NOT NULL DEFAULT '' COMMENT '下载器标识，对应 vod_down_source.flag',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '下载器内部名称',
  show_name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '前台显示名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=禁用 1=正常',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  options JSON NULL DEFAULT NULL COMMENT '其余参数',
  created_at DATETIME NULL DEFAULT NULL COMMENT '添加时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_code (code),
  KEY idx_status_sort (status, sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='下载器配置（v10 extra/voddowner.php）'`,
}

// configTablesDown undoes the three config tables (reversible).
var configTablesDown = []string{
	`DROP TABLE IF EXISTS downloader`,
	`DROP TABLE IF EXISTS play_server`,
	`DROP TABLE IF EXISTS player`,
}

// vodTablesUp is the MySQL 8.4 DDL for the 10 vod tables from v11
// database/migrations/20260910000004_create_vod_tables.php (vod_search is D04
// and excluded). vod_play_fail.status + idx_status from the later
// 20260918001101 ALTER are merged into the create statement.
var vodTablesUp = []string{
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

	`CREATE TABLE IF NOT EXISTS vod_i18n (
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的片名',
  sub VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的副标题',
  blurb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的简介',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '该语言下的备注',
  content MEDIUMTEXT NULL DEFAULT NULL COMMENT '该语言下的详细介绍',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  PRIMARY KEY (vod_id, lang),
  KEY idx_lang_name (lang, name(64))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片译文（v10 mac_content_lang 中 content_type=vod 的 JSON 展开）'`,

	`CREATE TABLE IF NOT EXISTS vod_person (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '关联 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  role TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1=演员 2=导演 3=编剧 4=幕后',
  actor_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=未匹配到 actor 表实体',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '原始姓名，未匹配时唯一依据',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '保留原逗号串中的顺序',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_role_name (vod_id, role, name),
  KEY idx_actor (actor_id, role),
  KEY idx_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片-人物关联（v10 vod_actor/director/writer/behind 逗号串拆出）'`,

	`CREATE TABLE IF NOT EXISTS vod_play_source (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '线路 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '线路序号，与 v10 vod_sid 语义一致（弹幕/播放记录引用）',
  flag VARCHAR(30) NOT NULL DEFAULT '' COMMENT '播放器标识 -> player.code',
  server VARCHAR(30) NOT NULL DEFAULT '' COMMENT '-> play_server.code',
  note VARCHAR(255) NOT NULL DEFAULT '' COMMENT '线路备注，前台展示',
  episode_num SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该线路集数，冗余便于列表',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_sid (vod_id, sid),
  KEY idx_flag (flag)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片播放线路（v10 vod_play_from/server/note 的 $$$ 串拆出）'`,

	`CREATE TABLE IF NOT EXISTS vod_play_url (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '播放地址 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  source_id BIGINT UNSIGNED NOT NULL COMMENT '-> vod_play_source.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '冗余线路序号，便于按 (vod,sid,nid) 直查',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '集序号，与 v10 vod_nid 一致',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '集名，如「第01集」',
  url VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '播放地址（m3u8/mp4/解析参数）',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid),
  KEY idx_source (source_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片播放地址（v10 vod_play_url 的 #/$ 串拆出）'`,

	`CREATE TABLE IF NOT EXISTS vod_down_source (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '线路 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '下载线路序号（下标 0 起）',
  flag VARCHAR(30) NOT NULL DEFAULT '' COMMENT '-> downloader.code',
  server VARCHAR(30) NOT NULL DEFAULT '' COMMENT '下载服务器标识',
  note VARCHAR(255) NOT NULL DEFAULT '' COMMENT '线路备注',
  episode_num SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该线路集数，冗余便于列表',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_sid (vod_id, sid),
  KEY idx_flag (flag)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片下载线路（v10 vod_down_from/server/note 拆出）'`,

	`CREATE TABLE IF NOT EXISTS vod_down_url (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '下载地址 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  source_id BIGINT UNSIGNED NOT NULL COMMENT '所属线路 -> vod_down_source.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '冗余线路序号，便于按 (vod,sid,nid) 直查',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '集序号（下标 0 起）',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '集名，如「第01集」',
  url VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '下载地址（磁力/ed2k/http）',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid),
  KEY idx_source (source_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片下载地址（v10 vod_down_url 拆出）'`,

	`CREATE TABLE IF NOT EXISTS vod_plot (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '剧情 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '分集序号',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '分集标题',
  detail MEDIUMTEXT NULL DEFAULT NULL COMMENT '分集剧情正文',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_nid (vod_id, nid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片分集剧情（v10 vod_plot_name/vod_plot_detail 的 $$$ 串拆出）'`,

	`CREATE TABLE IF NOT EXISTS vod_audit_rule (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '规则 ID',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '规则名称',
  type VARCHAR(20) NOT NULL DEFAULT 'title_keyword' COMMENT 'title_keyword|pic_empty|pic_invalid',
  pattern VARCHAR(500) NOT NULL DEFAULT '' COMMENT '匹配内容（关键词每行或 | 分隔）',
  action TINYINT UNSIGNED NOT NULL DEFAULT 2 COMMENT '0待审 1通过 2驳回',
  remark VARCHAR(255) NOT NULL DEFAULT '' COMMENT '命中时写入影片的审核备注',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=停用 1=启用',
  sort INT NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  KEY idx_status_sort (status, sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片自动审核规则'`,

	`CREATE TABLE IF NOT EXISTS vod_play_fail (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '统计 ID',
  vod_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '影片 ID -> vod.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '线路序号 -> vod_play_source.sid',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=整条线路',
  flag VARCHAR(30) NOT NULL DEFAULT '' COMMENT '播放器标识',
  vod_name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '冗余快照',
  fail_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '累计失败次数',
  switch_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '成功切换到下一线路次数',
  first_fail_at DATETIME NULL DEFAULT NULL COMMENT '首次失败时间',
  last_fail_at DATETIME NULL DEFAULT NULL COMMENT '最近失败时间',
  last_fail_ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '最近失败来源 IP',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '处理状态 0=未处理 1=已处理（后续 20260918001101 ALTER 合并）',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid),
  KEY idx_fail_count (fail_count),
  KEY idx_last_fail (last_fail_at),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='线路播放失败统计'`,
}

// vodTablesDown undoes the 10 vod tables in dependency-safe order (children
// before the main table; there are no foreign keys, so order is cosmetic).
var vodTablesDown = []string{
	`DROP TABLE IF EXISTS vod_play_fail`,
	`DROP TABLE IF EXISTS vod_audit_rule`,
	`DROP TABLE IF EXISTS vod_plot`,
	`DROP TABLE IF EXISTS vod_down_url`,
	`DROP TABLE IF EXISTS vod_down_source`,
	`DROP TABLE IF EXISTS vod_play_url`,
	`DROP TABLE IF EXISTS vod_play_source`,
	`DROP TABLE IF EXISTS vod_person`,
	`DROP TABLE IF EXISTS vod_i18n`,
	`DROP TABLE IF EXISTS vod`,
}

// contentQualityUp is the MySQL 8.4 DDL for content_quality_score with the
// v11 base migration (20260920000401) and the later v10-scores ALTER
// (20261010190001) merged: total_score is DECIMAL(5,2) (v10 two-decimals),
// score_behavior/score_interact/score_complete/score_fresh are DECIMAL(5,2),
// is_cold_start is present, and idx_cold_score indexes (is_cold_start,
// total_score). PK (mid, rid).
var contentQualityUp = []string{
	`CREATE TABLE IF NOT EXISTS content_quality_score (
  mid TINYINT UNSIGNED NOT NULL COMMENT '内容模块 1=vod 2=art 12=manga',
  rid INT UNSIGNED NOT NULL COMMENT '内容 ID（含义随 mid）',
  score_completeness TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '字段完整度分项 0-100',
  score_blurb TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '简介长度分项 0-100',
  score_cover TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '封面有无分项 0-100',
  score_resource TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '资源数量分项 0-100',
  score_duplicate TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '重复率分项 0-100',
  score_audit TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '审核历史分项 0-100',
  total_score DECIMAL(5,2) UNSIGNED NOT NULL DEFAULT 0.00 COMMENT '综合质量分 0-100（v10 口径：行为/互动/完整度/时效加权，20261010190001 ALTER 合并）',
  score_behavior DECIMAL(5,2) UNSIGNED NOT NULL DEFAULT 0.00 COMMENT '行为分（v10）0-100：近 30 天停留、跳出、转化、浏览量',
  score_interact DECIMAL(5,2) UNSIGNED NOT NULL DEFAULT 0.00 COMMENT '互动分（v10）0-100：评分、顶踩比、收藏与想看',
  score_complete DECIMAL(5,2) UNSIGNED NOT NULL DEFAULT 0.00 COMMENT '完整度分（v10）0-100：简介、标签、封面、正文',
  score_fresh DECIMAL(5,2) UNSIGNED NOT NULL DEFAULT 0.00 COMMENT '时效分（v10）0-100：exp(-距上架天数/半衰期)×100',
  is_cold_start TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '1=冷启动（近 30 天无浏览数据，行为分与互动分为 0）',
  ai_score TINYINT UNSIGNED NULL DEFAULT NULL COMMENT 'AI 质量分，独立字段不参与 total_score，16C 接入前预留',
  ai_score_updated_at DATETIME NULL DEFAULT NULL COMMENT 'AI 质量分最近写入时间',
  computed_at DATETIME NULL DEFAULT NULL COMMENT '规则分最近一次重算时间',
  created_at DATETIME NULL DEFAULT NULL,
  updated_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (mid, rid),
  KEY idx_mid_score (mid, total_score),
  KEY idx_score (total_score),
  KEY idx_cold_score (is_cold_start, total_score)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容质量分（阶段16E）'`,
}

// contentQualityDown undoes content_quality_score (reversible).
var contentQualityDown = []string{
	`DROP TABLE IF EXISTS content_quality_score`,
}

// auditRuleHitUp is the MySQL 8.4 DDL for vod_audit_rule_hit from v11
// 20260921000601_create_vod_audit_rule_hit_table.php: an append-only
// observability log, no foreign keys, idx_rule_id_created_at +
// idx_created_at.
var auditRuleHitUp = []string{
	`CREATE TABLE IF NOT EXISTS vod_audit_rule_hit (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '命中记录 ID',
  rule_id INT UNSIGNED NOT NULL COMMENT '冗余 vod_audit_rule.id，不加外键',
  rule_name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '命中当时的规则名称快照',
  action TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '命中当时规则配置的 action：0待审 1通过 2驳回',
  vod_id INT UNSIGNED NOT NULL COMMENT '冗余 vod.id，不加外键',
  vod_name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '命中当时的影片名称快照',
  remark VARCHAR(255) NOT NULL DEFAULT '' COMMENT '命中后写入影片的最终审核备注',
  created_at DATETIME NULL DEFAULT NULL COMMENT '落库刷写时刻的近似值（CounterBuffer 计数模型的已知偏差），不是真实命中发生的时刻',
  PRIMARY KEY (id),
  KEY idx_rule_id_created_at (rule_id, created_at),
  KEY idx_created_at (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片自动审核规则命中记录（异步缓冲写入）'`,
}

// auditRuleHitDown undoes vod_audit_rule_hit (reversible).
var auditRuleHitDown = []string{
	`DROP TABLE IF EXISTS vod_audit_rule_hit`,
}

// Migrations returns the D02 vod schema migrations in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The tables are created by explicit DDL,
// never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: VersionConfigTables,
			Name:    configTablesName,
			Up:      configTablesUp,
			Down:    configTablesDown,
		},
		{
			Version: VersionVodTables,
			Name:    vodTablesName,
			Up:      vodTablesUp,
			Down:    vodTablesDown,
		},
		{
			Version: VersionContentQuality,
			Name:    contentQualityName,
			Up:      contentQualityUp,
			Down:    contentQualityDown,
		},
		{
			Version: VersionAuditRuleHit,
			Name:    auditRuleHitName,
			Up:      auditRuleHitUp,
			Down:    auditRuleHitDown,
		},
	}
}
