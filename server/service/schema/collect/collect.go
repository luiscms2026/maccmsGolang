// Package collect implements the D10 schema slice for the nine collect-domain
// tables: explicit, versioned DDL migrations (NOT GORM AutoMigrate) consumed by
// the shared versionledger service (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/openapp
// and service/schema/vod — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the tables away from the v11 shape. The collect-domain models
// (service/collect/collectstore, cjstore, extstore) only AutoMigrate in local
// SQLite contract tests; production has no DDL for them, which this slice
// supplies.
//
// The DDL mirrors the v11 migrations for these tables:
//
//   - database/migrations/20260910000012_create_collect_tables.php (collect /
//     cj_node / cj_content / cj_history / ext_provider / ext_sync_job /
//     ext_sync_log — the ext_search_cache / ext_source_item / ext_source_map
//     tables from the same file have no Go consumer and stay out);
//   - database/migrations/20260914000002_create_collect_run_table.php;
//   - database/migrations/20260923000201_create_resource_site_check_table.php.
//
// with the subsequent ALTERs merged into the create statements so each CREATE
// TABLE produces the final table shape (domains/10-collect.md §B / §H):
//
//   - collect: the later 20260914000003 ALTER adds `inrule` / `uprule` /
//     `urlrole`, and 20260922000401 adds `check_status` / `checked_at` /
//     `check_latency_ms` / `check_error` (+ idx_collect_checked_at); both are
//     baked in here so the create statement already carries the final columns.
//
// v11 facts preserved (domains/10-collect.md §B):
//
//   - collect has NO URL unique key (同 URL 可建多条，资源中心按 URL 反查取后者);
//     binding / filter_from / filter_year / inrule / uprule are JSON columns;
//     appkey is plaintext in storage (masked only at the service/HTTP boundary).
//   - cj_history keys on md5(url) as a CHAR(32) ascii primary key.
//   - ext_provider.code is the uk_code UNIQUE key.
//   - resource_site_check keys url_hash (sha256 of the normalized URL) as a
//     CHAR(64) ascii UNIQUE key uk_url_hash.
//   - collect_run has no foreign key (application layer guarantees collect_id).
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
package collect

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Ledger versions. The v11 Phinx versions (20260910000012 / 20260914000002 /
// 20260923000201) predate the versions already applied in businessMigrations
// (open_app 20260920000101, adminbootstrap 202609210001xx, schedule
// 20260922000101, buffer_flush_log 20260922000102), and versionledger requires
// a strictly ascending list with no backward gap-fill. Like service/jobs/
// schedule, the Go side therefore uses continuing versions strictly greater
// than the current head — these are ledger-ordering only and do not change the
// v11 structural correspondence documented above.
const (
	// VersionCollectTables is collect + cj_node + cj_content + cj_history +
	// ext_provider + ext_sync_job + ext_sync_log (v11 20260910000012, with the
	// 20260914000003 and 20260922000401 ALTERs merged into collect).
	VersionCollectTables = 20260923000101
	// VersionCollectRun is collect_run (v11 20260914000002).
	VersionCollectRun = 20260923000102
	// VersionResourceSiteCheck is resource_site_check (v11 20260923000201).
	VersionResourceSiteCheck = 20260923000103
)

const (
	collectTablesName     = "create_collect_tables"
	collectRunName        = "create_collect_run_table"
	resourceSiteCheckName = "create_resource_site_check_table"
)

// collectTableUp is the MySQL 8.4 DDL for `collect`, the final shape after
// merging the inrule/uprule/urlrole ALTER (20260914000003) and the check_*
// ALTER (20260922000401). It deliberately has NO URL unique key (v11 fact: the
// same URL may be registered several times and the resource center resolves by
// URL to the latest row). binding/filter_from/filter_year/inrule/uprule are
// JSON columns; appkey stays plaintext.
var collectTableUp = []string{
	`CREATE TABLE IF NOT EXISTS collect (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '资源站 ID',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '资源站名称',
  url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '采集接口地址（无唯一键，同 URL 可建多条）',
  type TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '接口类型 1=json 2=xml',
  mid TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '采集模块 1=vod 2=art 12=manga',
  appid VARCHAR(60) NOT NULL DEFAULT '' COMMENT '接口 appid',
  appkey VARCHAR(60) NOT NULL DEFAULT '' COMMENT '接口 appkey（明文入库，输出掩码）',
  param VARCHAR(255) NOT NULL DEFAULT '' COMMENT '附加请求参数',
  filter TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否启用过滤 0=否 1=是',
  filter_from JSON NULL DEFAULT NULL COMMENT '过滤播放源列表（v10 逗号串）',
  filter_year JSON NULL DEFAULT NULL COMMENT '过滤年份列表（v10 逗号串）',
  opt TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '入库策略 0=都做 1=只新增 2=只更新',
  sync_pic_opt TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0跟随全局 1开启 2关闭',
  binding JSON NULL DEFAULT NULL COMMENT '资源站分类绑定（v10 存于 extra/bind*.php 配置文件）',
  inrule JSON NULL DEFAULT NULL COMMENT '去重维度字母集合（a-h），空=不去重（20260914000003 ALTER 合并）',
  uprule JSON NULL DEFAULT NULL COMMENT '命中去重后允许更新的字段字母集合（a-j）（20260914000003 ALTER 合并）',
  urlrole TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '同名播放分组处理 0=替换 1=按集合并去重（20260914000003 ALTER 合并）',
  check_status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近一次检测结果 0=从未检测 1=正常 2=失败（20260922000401 ALTER 合并）',
  checked_at DATETIME NULL DEFAULT NULL COMMENT '最近一次检测完成时刻，NULL=从未检测（20260922000401 ALTER 合并）',
  check_latency_ms INT UNSIGNED NULL DEFAULT NULL COMMENT '最近一次探测实测耗时（毫秒），失败时为 NULL（20260922000401 ALTER 合并）',
  check_error VARCHAR(64) NOT NULL DEFAULT '' COMMENT '失败归类，只允许 blocked/network/too_large/parse 之一，成功为空串（20260922000401 ALTER 合并）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '添加时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  KEY idx_mid (mid),
  KEY idx_collect_checked_at (checked_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='采集资源站'`,
}

// cjNodeTableUp is the MySQL 8.4 DDL for `cj_node`. source_type mirrors v11
// (0=列表页 1=RSS, though the Go slice only implements numbered/multi/single
// source types); the v10-only down_attachment/watermark columns are kept for
// schema completeness (always 0, never written by the adapter).
var cjNodeTableUp = []string{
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

// cjContentTableUp is the MySQL 8.4 DDL for `cj_content` (the CJ three-stage
// staging table; data is the serialized extracted-field map).
var cjContentTableUp = []string{
	`CREATE TABLE IF NOT EXISTS cj_content (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '暂存 ID',
  node_id SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '采集节点 ID -> cj_node.id',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=未入库 1=待入库 2=已入库',
  url VARCHAR(512) NOT NULL DEFAULT '' COMMENT '来源详情页 URL',
  title VARCHAR(255) NOT NULL DEFAULT '' COMMENT '抓取到的标题',
  data MEDIUMTEXT NULL DEFAULT NULL COMMENT '抓取到的原始字段（序列化）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '抓取时间',
  PRIMARY KEY (id),
  KEY idx_node_status (node_id, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='采集暂存内容'`,
}

// cjHistoryTableUp is the MySQL 8.4 DDL for `cj_history`: md5(url) is the
// CHAR(32) ascii primary key (the CJ URL dedupe fingerprint), created_at is
// used for the expiry prune.
var cjHistoryTableUp = []string{
	`CREATE TABLE IF NOT EXISTS cj_history (
  md5 CHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已采集 URL 指纹',
  created_at DATETIME NULL DEFAULT NULL COMMENT '采集时间，用于过期清理',
  PRIMARY KEY (md5)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='采集去重历史'`,
}

// extProviderTableUp is the MySQL 8.4 DDL for `ext_provider`. code is the
// uk_code UNIQUE key; conf is the field-whitelist JSON (url/mid required);
// no soft delete.
var extProviderTableUp = []string{
	`CREATE TABLE IF NOT EXISTS ext_provider (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '数据源 ID',
  code VARCHAR(32) NOT NULL DEFAULT '' COMMENT '数据源标识（唯一）',
  name VARCHAR(80) NOT NULL DEFAULT '' COMMENT '数据源名称',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '是否启用 0=否 1=是',
  type VARCHAR(32) NOT NULL DEFAULT 'api' COMMENT '接入方式 api/scrape/federation',
  conf JSON NULL DEFAULT NULL COMMENT '接入配置（密钥、限流、字段映射）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '接入时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_code (code),
  KEY idx_enabled (enabled)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='外部数据源提供方'`,
}

// extSyncJobTableUp is the MySQL 8.4 DDL for `ext_sync_job`: the sync-task row
// whose param column holds the param snapshot and whose retry/last_run_at/
// next_run_at are system-maintained (written by the queue worker /
// collect:dispatch-due, never by the client).
var extSyncJobTableUp = []string{
	`CREATE TABLE IF NOT EXISTS ext_sync_job (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  provider_code VARCHAR(32) NOT NULL DEFAULT '' COMMENT '数据源标识 -> ext_provider.code',
  type VARCHAR(32) NOT NULL DEFAULT 'feed_recent' COMMENT '任务类型 feed_recent/full_sync 等',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=停用 1=启用',
  param JSON NULL DEFAULT NULL COMMENT '任务参数',
  interval_sec INT UNSIGNED NOT NULL DEFAULT 3600 COMMENT '执行间隔（秒）',
  retry TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '连续失败次数',
  last_run_at DATETIME NULL DEFAULT NULL COMMENT '上次执行时间',
  next_run_at DATETIME NULL DEFAULT NULL COMMENT '下次执行时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  KEY idx_status_next (status, next_run_at),
  KEY idx_provider (provider_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='外部数据源同步任务'`,
}

// extSyncLogTableUp is the MySQL 8.4 DDL for `ext_sync_log`: one run-log row
// per sync-job execution, written by the ext.sync queue worker.
var extSyncLogTableUp = []string{
	`CREATE TABLE IF NOT EXISTS ext_sync_log (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '日志 ID',
  job_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务 ID -> ext_sync_job.id',
  provider_code VARCHAR(32) NOT NULL DEFAULT '' COMMENT '数据源标识 -> ext_provider.code',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '结果 0=失败 1=成功',
  msg VARCHAR(1000) NOT NULL DEFAULT '' COMMENT '结果说明/错误信息',
  total INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '处理条目总数',
  success INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '成功条目数',
  created_at DATETIME NULL DEFAULT NULL COMMENT '执行时间',
  PRIMARY KEY (id),
  KEY idx_provider_time (provider_code, created_at),
  KEY idx_job (job_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='外部数据源同步日志'`,
}

// collectTablesUp is the ordered list of CREATE TABLE IF NOT EXISTS statements
// for the seven collect/cj/ext tables of the first migration.
func collectTablesUp() []string {
	up := make([]string, 0, 7)
	up = append(up, collectTableUp...)
	up = append(up, cjNodeTableUp...)
	up = append(up, cjContentTableUp...)
	up = append(up, cjHistoryTableUp...)
	up = append(up, extProviderTableUp...)
	up = append(up, extSyncJobTableUp...)
	up = append(up, extSyncLogTableUp...)
	return up
}

// collectTablesDown undoes the seven tables of the collect/cj/ext migration in
// dependency-safe order (children before parents; there are no foreign keys, so
// order is cosmetic).
var collectTablesDown = []string{
	`DROP TABLE IF EXISTS ext_sync_log`,
	`DROP TABLE IF EXISTS ext_sync_job`,
	`DROP TABLE IF EXISTS ext_provider`,
	`DROP TABLE IF EXISTS cj_history`,
	`DROP TABLE IF EXISTS cj_content`,
	`DROP TABLE IF EXISTS cj_node`,
	`DROP TABLE IF EXISTS collect`,
}

// collectRunTableUp is the MySQL 8.4 DDL for `collect_run`. status is a tinyint
// state machine (0=queued 1=running 2=done 3=failed 4=cancelled); no foreign
// key (the application layer guarantees collect_id validity).
var collectRunTableUp = []string{
	`CREATE TABLE IF NOT EXISTS collect_run (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '运行记录 ID',
  collect_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '资源站 ID -> collect.id',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '运行状态 0=queued 1=running 2=done 3=failed 4=cancelled',
  param JSON NULL DEFAULT NULL COMMENT '本次运行发起时的参数快照（页码范围/t/pg 等）',
  current_page INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前处理到的页码，断点续采据此从下一页重新投递',
  total_pages INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '总页数，取自资源站接口首页响应',
  success_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '成功入库条目数',
  skipped_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '跳过条目数（未绑定分类/命中过滤词/opt 策略不新增或不更新）',
  failed_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '失败条目数',
  last_error TEXT NULL DEFAULT NULL COMMENT '最近一次失败的错误信息（历史明文已由 20261020136801 打码）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '发起时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  PRIMARY KEY (id),
  KEY idx_collect_created (collect_id, created_at),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='采集运行记录（断点续采、失败重试的状态载体）'`,
}

// collectRunTableDown undoes collect_run (reversible).
var collectRunTableDown = []string{
	`DROP TABLE IF EXISTS collect_run`,
}

// resourceSiteCheckTableUp is the MySQL 8.4 DDL for `resource_site_check`. The
// url_hash (sha256 of the normalized URL) is a CHAR(64) ascii UNIQUE key
// uk_url_hash — the constraint that collapses equivalent URLs onto one row.
var resourceSiteCheckTableUp = []string{
	`CREATE TABLE IF NOT EXISTS resource_site_check (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '检测记录 ID',
  url_hash CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '归一化 URL 的 sha256，见 ResourceSiteUrlNormalizer',
  url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '原始 URL（未归一化，供列表展示/排查）',
  check_status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近一次检测结果 0=从未检测 1=正常 2=失败',
  checked_at DATETIME NULL DEFAULT NULL COMMENT '最近一次检测完成时刻，NULL=从未检测',
  check_latency_ms INT UNSIGNED NULL DEFAULT NULL COMMENT '最近一次探测实测耗时（毫秒），失败时为 NULL',
  check_error VARCHAR(64) NOT NULL DEFAULT '' COMMENT '失败归类原因，只允许 blocked/network/too_large/parse 四个固定词之一，成功为空串；绝不写原始异常 message（防 URL/appkey 泄露）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '首次检测时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最近一次更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_url_hash (url_hash),
  KEY idx_checked_at (checked_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='资源站中心·按 URL 的健康检测结果'`,
}

// resourceSiteCheckTableDown undoes resource_site_check (reversible).
var resourceSiteCheckTableDown = []string{
	`DROP TABLE IF EXISTS resource_site_check`,
}

// Migrations returns the D10 collect schema migrations in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The tables are created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: VersionCollectTables,
			Name:    collectTablesName,
			Up:      collectTablesUp(),
			Down:    collectTablesDown,
		},
		{
			Version: VersionCollectRun,
			Name:    collectRunName,
			Up:      collectRunTableUp,
			Down:    collectRunTableDown,
		},
		{
			Version: VersionResourceSiteCheck,
			Name:    resourceSiteCheckName,
			Up:      resourceSiteCheckTableUp,
			Down:    resourceSiteCheckTableDown,
		},
	}
}
