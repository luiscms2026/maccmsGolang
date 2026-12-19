// Package ai_client_action implements the D14 schema slice for the
// ai_client_action table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// ai_client_action is the 「AI 找片待回传的客户端动作」 table written by the D14
// AI 找片流式响应服务（v11 `app\common\service\aichat\AiClientActionService`）:
// when the thinking loop asks the model to call a client-side player tool, the
// service pauses the loop and records one pending action (together with the
// message snapshot / request / loop state needed to resume). The front end
// executes the action and POSTs the result back; the Go service then claims the
// row with a conditional `UPDATE ... WHERE status = 1` (only one request can
// advance it), and a zero-row update surfaces as 409 ai_client_action_consumed.
// The writer binds against this table but deliberately does not create it: the
// F00 version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp and
// service/schema/sign — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors v11
// database/migrations/20261016118101_create_ai_client_action_tables.php
// structurally (columns, types, widths, defaults, PK, UNIQUE KEY uk_action,
// KEY idx_response / idx_thread, InnoDB / utf8mb4_0900_ai_ci). That v11
// migration also creates `ai_response_feedback`; this package deliberately
// supplies only the ai_client_action table (ai_response_feedback is a separate
// slice). The ledger Version below mirrors the v11 migration timestamp for
// cross-reference — the integrator must keep versions unique across packages,
// so the ai_response_feedback slice must not reuse 20261016118101.
//
// v11 事实（不改变本 DDL）：
//   - `action_id` 对外形如 `act_` + 24 位十六进制（`bin2hex(random_bytes(12))`），
//     列宽 32；`response_id` 形如 `resp_` + 24 位十六进制，列宽 40。二者均在
//     列宽内，结构无需变化。
//   - `status` 1=待回传（STATUS_PENDING）/ 2=已消费（STATUS_CONSUMED）；抢占用
//     条件更新 `UPDATE ... WHERE status=1`，影响 0 行即 409 ai_client_action_consumed。
//   - `state` 存续接所需的消息快照、请求与工具循环状态（JSON），`arguments` 存
//     下发给前端的工具参数（JSON）。
//   - 无软删除字段，与统一 GORM 软删除不同 —— 按 v11 实际，本表为硬删除 + 条件
//     更新幂等，不设 deleted_at。
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package ai_client_action

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ai_client_action table, mirroring the
// v11 migration 20261016118101_create_ai_client_action_tables.php for
// cross-reference. It must be unique within the integrator's serial migration
// ordering; ai_response_feedback (same v11 migration file) must use a distinct
// version when wired alongside this one.
const Version = 20261016118101

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_ai_client_action_table"

// aiClientActionUp is the MySQL 8.4 DDL for ai_client_action, structurally
// identical to the ai_client_action block of v11
// database/migrations/20261016118101_create_ai_client_action_tables.php:
//
//	PK id (unsigned bigint auto-increment)
//	action_id varchar(32) not null, UNIQUE KEY uk_action
//	thread_id bigint unsigned not null
//	response_id varchar(40) not null
//	name varchar(40) not null
//	arguments json null
//	status tinyint unsigned not null default 1 (1=待回传 2=已消费)
//	state json null
//	created_at / consumed_at datetime null
//	KEY idx_response (response_id), KEY idx_thread (thread_id)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore crash-consistency strategy. arguments / state are JSON NULL DEFAULT
// NULL exactly as v11 declares them (no JSON default beyond NULL).
var aiClientActionUp = []string{
	`CREATE TABLE IF NOT EXISTS ai_client_action (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '动作 ID（内部）',
  action_id VARCHAR(32) NOT NULL COMMENT '对外动作 ID act_xxx',
  thread_id BIGINT UNSIGNED NOT NULL COMMENT '-> ai_thread.id',
  response_id VARCHAR(40) NOT NULL COMMENT '下发本动作的响应 ID',
  name VARCHAR(40) NOT NULL COMMENT '客户端工具名',
  arguments JSON NULL DEFAULT NULL COMMENT '下发给前端的参数',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1=待回传 2=已消费',
  state JSON NULL DEFAULT NULL COMMENT '续接用的消息快照、请求与循环状态',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  consumed_at DATETIME NULL DEFAULT NULL COMMENT '回传时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_action (action_id),
  KEY idx_response (response_id),
  KEY idx_thread (thread_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='AI 找片待回传的客户端动作'`,
}

// aiClientActionDown undoes the ai_client_action table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var aiClientActionDown = []string{
	`DROP TABLE IF EXISTS ai_client_action`,
}

// Migrations returns the D14 ai_client_action migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      aiClientActionUp,
			Down:    aiClientActionDown,
		},
	}
}
