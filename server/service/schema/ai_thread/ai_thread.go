// Package ai_thread implements the D14 schema slice for the ai_thread table:
// an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service.
//
// ai_thread is the 「AI 找片会话」 table written by the D14 AI 找片流式响应服务
// (v11 `app\common\service\aichat\AiThreadService`): one row per conversation.
// The externally-visible id is `uid` (`thr_` + 24 hex, never the auto-increment
// id). Ownership is either a logged-in member (`user_id`) or a guest
// (`client_id`, the `X-Client-Id` request header) — exactly one of the two is
// non-empty; a guest who switches `X-Client-Id` can no longer see the old
// thread (ownership mismatch is surfaced as 404, not 403). `status` is 1=正常
// 2=归档. The Go writer binds against this table but deliberately does not
// create it: the F00 version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, sign and
// ai_client_action — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors v11
// database/migrations/20261015117801_create_ai_thread_tables.php structurally
// (columns, types, widths, defaults, PK, UNIQUE KEY uk_uid, KEY idx_user /
// idx_client, InnoDB / utf8mb4_0900_ai_ci). That v11 migration also creates
// `ai_thread_message`; this package deliberately supplies only the ai_thread
// table (ai_thread_message is a separate slice F01116). The ledger Version
// below mirrors the v11 migration timestamp for cross-reference — the
// integrator must keep versions unique across packages, so the
// ai_thread_message slice must not reuse 20261015117801.
//
// v11 事实（不改变本 DDL）：
//   - `uid` 对外形如 `thr_` + 24 位十六进制（`bin2hex(random_bytes(12))`），
//     列宽 32；`last_response_id` 形如 `resp_` + 24 位十六进制，列宽 40。
//   - `status` 1=正常（STATUS_ACTIVE）/ 2=归档（STATUS_ARCHIVED）；
//     AiThreadService.MAX_MESSAGES=40 条上限在消息表侧约束。
//   - 无软删除字段，与统一 GORM 软删除不同 —— 按 v11 实际，删除即物理删含消息
//     （AiThreadService.php:91），不设 deleted_at。
//   - 不加外键（与全仓库既有风格一致）。
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package ai_thread

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ai_thread table, mirroring the v11
// migration 20261015117801_create_ai_thread_tables.php for cross-reference. It
// must be unique within the integrator's serial migration ordering;
// ai_thread_message (same v11 migration file) must use a distinct version when
// wired alongside this one.
const Version = 20261015117801

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_ai_thread_table"

// aiThreadUp is the MySQL 8.4 DDL for ai_thread, structurally identical to the
// ai_thread block of v11
// database/migrations/20261015117801_create_ai_thread_tables.php:
//
//	PK id (unsigned bigint auto-increment)
//	uid varchar(32) not null, UNIQUE KEY uk_uid
//	user_id int unsigned not null default 0 (会员 ID，游客为 0)
//	client_id varchar(64) not null default '' (游客 X-Client-Id)
//	title varchar(120) not null default ''
//	search_mode varchar(16) not null default 'fast' (fast/thinking)
//	status tinyint unsigned not null default 1 (1=正常 2=归档)
//	message_count int unsigned not null default 0
//	last_response_id varchar(40) not null default ''
//	created_at / updated_at datetime null
//	KEY idx_user (user_id, status, updated_at), KEY idx_client (client_id, status, updated_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore crash-consistency strategy. No deleted_at, no foreign keys.
var aiThreadUp = []string{
	`CREATE TABLE IF NOT EXISTS ai_thread (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '会话 ID（内部）',
  uid VARCHAR(32) NOT NULL COMMENT '对外会话 ID thr_xxx',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID，游客为 0',
  client_id VARCHAR(64) NOT NULL DEFAULT '' COMMENT '游客客户端 ID（X-Client-Id），会员为空串',
  title VARCHAR(120) NOT NULL DEFAULT '' COMMENT '标题（首个问题截断）',
  search_mode VARCHAR(16) NOT NULL DEFAULT 'fast' COMMENT '最近一次的检索档位 fast/thinking',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1=正常 2=归档',
  message_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '消息条数',
  last_response_id VARCHAR(40) NOT NULL DEFAULT '' COMMENT '最近一次响应 ID',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最近一次对话时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_uid (uid),
  KEY idx_user (user_id, status, updated_at),
  KEY idx_client (client_id, status, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='AI 找片会话'`,
}

// aiThreadDown undoes the ai_thread table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var aiThreadDown = []string{
	`DROP TABLE IF EXISTS ai_thread`,
}

// Migrations returns the D14 ai_thread migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL,
// never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      aiThreadUp,
			Down:    aiThreadDown,
		},
	}
}
