// Package user_access_log implements the D15 schema slice for the
// user_access_log table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D15
// risk-log list/delete slice (server/service/ops/accesslog), whose GormStore
// reads and deletes this table with raw SQL but deliberately does not create
// it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay, access_log and the sibling wave-13 table slices — the F00
// version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors the user_access_log block of v11
// database/migrations/20260910000008_create_user_tables.php:120 (the risk-log
// table, 取舍 7 「log_ip_long 冗余列取消」) with the later ALTER
// 20261002004401_add_created_index_to_user_access_log.php merged in, so the
// single CREATE TABLE produces the final v11 shape — the extra non-unique
// index idx_created (created_at) is baked into the create (same convention as
// access_log merging admin_authenticated and annex merging hash/remote_url).
//
// The mid column comment carries the corrected module order (9=role 11=website,
// v11 20260910000016_fix_mid_comments.php) — comment-only, no column-definition
// difference.
//
// # v11 facts reproduced
//
//   - PK id BIGINT UNSIGNED AUTO_INCREMENT.
//   - user_id INT UNSIGNED NOT NULL DEFAULT 0 (0 = not logged in).
//   - user_name VARCHAR(60) / action VARCHAR(20) / mid TINYINT UNSIGNED /
//     rid INT UNSIGNED / ip VARCHAR(45) (anonymized to /24) / ua VARCHAR(255) /
//     ua_hash CHAR(32) md5 / device VARCHAR(20) / os VARCHAR(30) /
//     browser VARCHAR(30) / path VARCHAR(255) / anonymized TINYINT UNSIGNED
//     default 0 / created_at DATETIME NULL.
//   - Five non-unique indexes: idx_user_time (user_id, created_at),
//     idx_ip_time (ip, created_at), idx_uahash_time (ua_hash, created_at),
//     idx_action_time (action, created_at), plus the merged idx_created
//     (created_at). user_access_log has NO unique key (append-only risk log:
//     every login/play/down/… event must be recordable, even identical ones).
//   - No deleted_at (physical delete only; v11 issue #272 BatchDeleteTarget).
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the write path (UserAccessLogWriter / CounterBuffer 异步刷写);
//   - the D15 read/delete service and HTTP adapter (already in
//     server/service/ops/accesslog / server/api/v1/ops/accesslog);
//   - the user-access-log:prune / user_access_purge retention job;
//   - registering this slice into initialize.businessMigrations (serial wiring).
package user_access_log

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the user_access_log table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (actor …0007 → open_app …000101 → adminbootstrap …0101/02 → alert_event
// …0302 → access_log …0501 → schedule …0101 → buffer_flush_log …0102 → sign
// …0101/02/03 → update …0104 → annex …0105 → actor_i18n …0106 →
// annex_tool_task …0110 → annex_tool_task_row …0111 → annex_tool_execution
// …0112 → alert_rule …074701 → ai_thread …117801 → ai_response_feedback
// 20261016118102).
//
// It does NOT mirror the v11 Phinx number 20260910000008 — that number
// predates the already-applied head and would be a backward gap-fill (the same
// convention as customschedule / themedisplay / annex / annex_tool_execution).
// It is a continuation number (head + 1); because the wave-13 table slices are
// developed in parallel, a sibling slice may pick a colliding version, and the
// integrator renumbers to keep the strict ascending order without changing this
// DDL. Cross-reference to v11 is by table shape and migration name, not by
// ledger version number.
const Version = 20261016118103

// migrationName mirrors the v11 migration class name (CreateUserTables),
// narrowed to this slice's single table.
const migrationName = "create_user_access_log_table"

// userAccessLogUp is the MySQL 8.4 DDL for user_access_log, structurally
// identical to the v11 create block (database/migrations/
// 20260910000008_create_user_tables.php:120) with the 20261002004401
// idx_created ALTER merged in (the index sits after the four base indexes,
// matching the v11 ALTER-adds-at-the-end position):
//
//	PK id (unsigned bigint auto-increment)
//	user_id int unsigned not null default 0
//	user_name varchar(60) not null default ''
//	action varchar(20) not null default ''
//	mid tinyint unsigned not null default 0
//	rid int unsigned not null default 0
//	ip varchar(45) not null default ''
//	ua varchar(255) not null default ''
//	ua_hash char(32) not null default ''
//	device varchar(20) not null default ''
//	os varchar(30) not null default ''
//	browser varchar(30) not null default ''
//	path varchar(255) not null default ''
//	anonymized tinyint unsigned not null default 0
//	created_at datetime null
//	KEY idx_user_time (user_id, created_at)
//	KEY idx_ip_time (ip, created_at)
//	KEY idx_uahash_time (ua_hash, created_at)
//	KEY idx_action_time (action, created_at)
//	KEY idx_created (created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. user_access_log is an
// append-only risk log and has no unique key — identical events must all be
// recordable.
var userAccessLogUp = []string{
	`CREATE TABLE IF NOT EXISTS user_access_log (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '日志 ID',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=未登录',
  user_name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '登录/失败尝试使用的账号名',
  action VARCHAR(20) NOT NULL DEFAULT '' COMMENT 'login/login_fail/register/play/down/fav/want/buy/api_token/comment',
  mid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '模块 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga',
  rid INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '内容 ID（含义随 mid）',
  ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '来源 IP（匿名化后为 /24 网段）',
  ua VARCHAR(255) NOT NULL DEFAULT '' COMMENT '原始 User-Agent（截断），匿名化后清空',
  ua_hash CHAR(32) NOT NULL DEFAULT '' COMMENT 'UA 指纹 md5，用于关联比对',
  device VARCHAR(20) NOT NULL DEFAULT '' COMMENT '解析出的设备类型',
  os VARCHAR(30) NOT NULL DEFAULT '' COMMENT '解析出的操作系统',
  browser VARCHAR(30) NOT NULL DEFAULT '' COMMENT '解析出的浏览器',
  path VARCHAR(255) NOT NULL DEFAULT '' COMMENT '请求路径',
  anonymized TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否已匿名化 0=否 1=是',
  created_at DATETIME NULL DEFAULT NULL COMMENT '记录时间',
  PRIMARY KEY (id),
  KEY idx_user_time (user_id, created_at),
  KEY idx_ip_time (ip, created_at),
  KEY idx_uahash_time (ua_hash, created_at),
  KEY idx_action_time (action, created_at),
  KEY idx_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='用户访问风控日志（v10 log_ip_long 冗余列取消）'`,
}

// userAccessLogDown undoes the user_access_log table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var userAccessLogDown = []string{
	`DROP TABLE IF EXISTS user_access_log`,
}

// Migrations returns the D15 user_access_log migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userAccessLogUp,
			Down:    userAccessLogDown,
		},
	}
}
