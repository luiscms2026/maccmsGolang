// Package statsession implements the D15 schema slice for the stat_session
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service. It is the wiring
// bridge between the F00 version ledger and the D15 analytics detail table that
// the production consumers read with raw SQL (server/service/jobs/stat-rollup,
// server/service/jobs/stat-rollup-hour, server/service/ops/retention,
// server/service/jobs/stat-prune) but deliberately do not create.
//
// Why not AutoMigrate: same rationale as service/schema/access_log, openapp,
// vod and ai_response_feedback — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors v11 database/migrations/20260920000501_create_stat_session_table.php
// (the base CREATE) with the three later ALTER migrations merged in, so the
// single CREATE TABLE produces the final v11 shape:
//
//   - 20261007033401_add_region_code_to_stat_session.php: region_code
//     VARCHAR(8) NOT NULL, empty-string default (issue #334, positioned after
//     ip_truncated);
//   - 20261010093401_add_v10_fields_to_stat_tables.php: visitor_id / user_id /
//     device_type / os / browser / app_version / entry_path / exit_path /
//     page_count / duration_sec / is_bounce (issue #734, v10 fields) plus
//     idx_user / idx_visitor / idx_device_started;
//   - 20261108182401_add_covering_indexes_to_stat_pv_session.php: idx_started_at
//     widened from (started_at) to (started_at, duration_sec, is_bounce)
//     (issue #1824 / #1863).
//
// Merging the ALTERs follows the access_log / collect convention ("subsequent
// ALTERs merged into the create statements so each CREATE TABLE produces the
// final table shape"); table-owners.tsv marks stat_session 「需核增量」 and these
// increments are exactly region_code + the v10 fields + the covering index.
//
// # v11 facts reproduced
//
//   - PK id BIGINT UNSIGNED AUTO_INCREMENT.
//   - session_id VARCHAR(32) NOT NULL, a 32-char hex string generated
//     server-side, NOT derived from uid (取舍 8: no user identifier column is
//     derived from uid in the base shape; user_id below is the v10 add-on and
//     is 0 for guests).
//   - first_source VARCHAR(100) NOT NULL, empty-string default / device_category
//     VARCHAR(20) NOT NULL DEFAULT 'unknown' / ip_truncated VARCHAR(45) NOT
//     NULL, empty-string default (IpTruncator-truncated, never the raw IP).
//   - region_code VARCHAR(8) NOT NULL, empty-string default (province code,
//     empty when analytics.track_region is off / unresolved).
//   - started_at / ended_at DATETIME NOT NULL; ended_at is pushed forward by
//     the StatSessionFlusher's INSERT ... ON DUPLICATE KEY UPDATE (GREATEST),
//     first-touch values never overwritten.
//   - The v10 columns: visitor_id VARCHAR(64) / user_id INT UNSIGNED DEFAULT 0 /
//     device_type VARCHAR(16) / os VARCHAR(32) / browser VARCHAR(32) /
//     app_version VARCHAR(32) / entry_path VARCHAR(512) / exit_path
//     VARCHAR(512) / page_count SMALLINT UNSIGNED DEFAULT 0 / duration_sec INT
//     UNSIGNED DEFAULT 0 / is_bounce TINYINT(1) UNSIGNED DEFAULT 0.
//   - is_bounce is Phinx `boolean` with signed => false, i.e. TINYINT(1)
//     UNSIGNED — NOT a plain tinyint unsigned (same care as the access_log
//     booleans, which are signed tinyint(1)).
//   - Indexes: UNIQUE uk_session_id(session_id) — the key the
//     INSERT ... ON DUPLICATE KEY UPDATE upsert hits; KEY idx_started_at
//     (started_at, duration_sec, is_bounce); KEY idx_ended_at(ended_at);
//     KEY idx_user(user_id); KEY idx_visitor(visitor_id);
//     KEY idx_device_started(device_type, started_at).
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the write path (StatSessionFlusher / BufferFlushService) that upserts
//     rows from the Valkey buffer;
//   - stat_pv / stat_event / stat_hour / stat_day / stat_retention /
//     stat_day_dim / stat_hour_dim / stat_content_day / stat_flow_day /
//     stat_path_day (sibling D15 tables with their own migrations);
//   - the stat:prune retention job;
//   - registering this slice into initialize.businessMigrations (serial wiring).
package statsession

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the stat_session table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations().
//
// The v11 base migration 20260920000501_create_stat_session_table.php predates
// the versions already applied in businessMigrations (the wired head is
// ai_response_feedback 20261016118102), and versionledger rejects a pending
// version that sorts below the already-applied head (backward gap-fill). Like
// service/schema/collect, the Go side therefore uses a continuing version
// strictly greater than the current head rather than the v11 timestamp; the
// v11 correspondence is by table shape and migration name, not a one-to-one
// ledger version. The integrator owns the final serial ordering and may
// renumber on sibling collision (precedent: annex 20260925000106 →
// 20260925000105 in commit 5292457).
const Version = 20261016118103

// migrationName mirrors the v11 migration class name.
const migrationName = "create_stat_session_table"

// statSessionUp is the MySQL 8.4 DDL for stat_session, structurally identical
// to v11 database/migrations/20260920000501_create_stat_session_table.php with
// the three later ALTERs merged in (region_code after ip_truncated; the v10
// columns appended after ended_at; idx_started_at widened to the covering
// index):
//
//	PK id (unsigned bigint auto-increment)
//	session_id varchar(32) not null (32-char hex, not uid-derived)
//	first_source varchar(100) not null default ''
//	device_category varchar(20) not null default 'unknown'
//	ip_truncated varchar(45) not null default '' (truncated, never raw IP)
//	region_code varchar(8) not null default '' (province code, issue #334)
//	started_at datetime not null
//	ended_at datetime not null
//	visitor_id varchar(64) not null default '' (v10 mac_ana_vid)
//	user_id int unsigned not null default 0 (guest 0)
//	device_type varchar(16) not null default ''
//	os varchar(32) not null default ''
//	browser varchar(32) not null default ''
//	app_version varchar(32) not null default ''
//	entry_path varchar(512) not null default ''
//	exit_path varchar(512) not null default ''
//	page_count smallint unsigned not null default 0
//	duration_sec int unsigned not null default 0
//	is_bounce tinyint(1) unsigned not null default 0
//	UNIQUE KEY uk_session_id(session_id)
//	KEY idx_started_at(started_at, duration_sec, is_bounce)
//	KEY idx_ended_at(ended_at)
//	KEY idx_user(user_id)
//	KEY idx_visitor(visitor_id)
//	KEY idx_device_started(device_type, started_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var statSessionUp = []string{
	`CREATE TABLE IF NOT EXISTS stat_session (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '会话行 ID',
  session_id VARCHAR(32) NOT NULL COMMENT '32 位十六进制随机串，服务端生成，不由 uid 派生',
  first_source VARCHAR(100) NOT NULL DEFAULT '' COMMENT '首次触达时的来源/渠道标识（前台自由传入，仅首次落库生效）',
  device_category VARCHAR(20) NOT NULL DEFAULT 'unknown' COMMENT '归一化设备类别：desktop/mobile/tablet/bot/unknown，不存原始 User-Agent',
  ip_truncated VARCHAR(45) NOT NULL DEFAULT '' COMMENT '按取舍 8 截断后的来源 IP，不是原始 IP',
  region_code VARCHAR(8) NOT NULL DEFAULT '' COMMENT '来源 IP 归属省份简码（IpRegionService::PROVINCES 的键），空=未解析/未开启 analytics.track_region；不存原始 IP',
  started_at DATETIME NOT NULL COMMENT '会话首次触达时间',
  ended_at DATETIME NOT NULL COMMENT '会话最近一次触达时间',
  visitor_id VARCHAR(64) NOT NULL DEFAULT '' COMMENT '匿名访客标识（Cookie mac_ana_vid，v10 同名）',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 id，游客 0；会话中途登录时补上',
  device_type VARCHAR(16) NOT NULL DEFAULT '' COMMENT 'v10 设备类型 web/h5/android/ios（AnalyticsUa::device）',
  os VARCHAR(32) NOT NULL DEFAULT '' COMMENT '操作系统（AnalyticsUa::os）',
  browser VARCHAR(32) NOT NULL DEFAULT '' COMMENT '浏览器（AnalyticsUa::browser）',
  app_version VARCHAR(32) NOT NULL DEFAULT '' COMMENT '客户端版本（v10 api.php/analytics/session 上报）',
  entry_path VARCHAR(512) NOT NULL DEFAULT '' COMMENT '落地路径（会话第一条浏览）',
  exit_path VARCHAR(512) NOT NULL DEFAULT '' COMMENT '离开前最后路径（会话最后一条浏览）',
  page_count SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会话浏览数',
  duration_sec INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会话时长秒（ended_at - started_at）',
  is_bounce TINYINT(1) UNSIGNED NOT NULL DEFAULT 0 COMMENT '跳出会话（浏览数 <= 1）',
  PRIMARY KEY (id),
  UNIQUE KEY uk_session_id (session_id),
  KEY idx_started_at (started_at, duration_sec, is_bounce),
  KEY idx_ended_at (ended_at),
  KEY idx_user (user_id),
  KEY idx_visitor (visitor_id),
  KEY idx_device_started (device_type, started_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='埋点会话（阶段16A，异步缓冲写入）'`,
}

// statSessionDown undoes the stat_session table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var statSessionDown = []string{
	`DROP TABLE IF EXISTS stat_session`,
}

// Migrations returns the D15 stat_session migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      statSessionUp,
			Down:    statSessionDown,
		},
	}
}
