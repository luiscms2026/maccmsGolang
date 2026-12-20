// Package ai_response_feedback implements the D14 schema slice for the
// ai_response_feedback table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D14
// feedback models (server/service/aichat/responses FeedbackStore /
// FeedbackRow, server/service/ai/taskboard FeedbackRepository / FeedbackRow),
// whose GORM adapters read and write this table but deliberately do not create
// it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign and themedisplay — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the ai_response_feedback half of the v11 migration
// database/migrations/20261016118101_create_ai_client_action_tables.php (that
// single v11 file creates both ai_client_action and ai_response_feedback; this
// slice owns only ai_response_feedback — ai_client_action is a separate
// task/slice). The v11 column facts preserved (domains/14-ai.md §B):
//
//   - PK id (unsigned bigint auto-increment); NO unique key — the
//     "先查后写" (find-then-write) upsert has no transaction and no unique
//     index, so concurrent submits may produce multiple rows, a documented
//     acceptable contract (14-ai.md §B).
//   - response_id varchar(40) / thread_id bigint unsigned / user_id int
//     unsigned default 0 (guest) / client_id varchar(64) empty-string
//     default / kind varchar(16) ('feedback' | 'bug_report') / rating
//     varchar(8) empty-string default ('up' | 'down', may be empty) /
//     reason varchar(500) / detail JSON nullable / created_at / updated_at.
//   - Secondary indexes: idx_response (response_id, kind) and
//     idx_kind (kind, rating, id) — both non-unique.
//   - No deleted_at (hard delete, no soft delete — 14-ai.md §B 事务边界).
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
package ai_response_feedback

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ai_response_feedback table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104).
//
// The v11 file database/migrations/20261016118101_create_ai_client_action_tables.php
// creates BOTH ai_client_action and ai_response_feedback. The sibling
// ai_client_action slice (service/schema/ai_client_action) already took the
// v11-mirror version 20261016118101, so this slice takes the independent next
// value 20261016118102 — strictly greater than the wired head and the sibling
// (no duplicate, no out-of-order gap-fill), and grouped with the sibling in
// the ledger ordering (matching v11's own migration order where ai_client_action
// precedes ai_response_feedback). Cross-reference to v11 is by table shape and
// migration name, not by a one-to-one ledger version.
const Version = 20261016118102

// migrationName identifies this migration in the ledger. It mirrors the
// ai_response_feedback half of the v11 migration
// 20261016118101_create_ai_client_action_tables.php.
const migrationName = "create_ai_response_feedback_table"

// aiResponseFeedbackUp is the MySQL 8.4 DDL for ai_response_feedback,
// structurally identical to the v11 create (the ai_response_feedback half of
// 20261016118101). It is a single reentrant statement (CREATE TABLE IF NOT
// EXISTS) so a crash mid-apply can be self-healed by a later Up re-run.
var aiResponseFeedbackUp = []string{
	`CREATE TABLE IF NOT EXISTS ai_response_feedback (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '反馈 ID',
  response_id VARCHAR(40) NOT NULL COMMENT '被反馈的响应 ID',
  thread_id BIGINT UNSIGNED NOT NULL COMMENT '-> ai_thread.id',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID，游客为 0',
  client_id VARCHAR(64) NOT NULL DEFAULT '' COMMENT '游客客户端 ID，会员为空串',
  kind VARCHAR(16) NOT NULL COMMENT 'feedback / bug_report',
  rating VARCHAR(8) NOT NULL DEFAULT '' COMMENT 'up / down，可空',
  reason VARCHAR(500) NOT NULL DEFAULT '' COMMENT '原因',
  detail JSON NULL DEFAULT NULL COMMENT '附加信息（标量键值）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最近修改时间',
  PRIMARY KEY (id),
  KEY idx_response (response_id, kind),
  KEY idx_kind (kind, rating, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='AI 找片响应反馈'`,
}

// aiResponseFeedbackDown undoes the ai_response_feedback table. It is
// reversible (versionledger RollbackLast can remove the head version and this
// table).
var aiResponseFeedbackDown = []string{
	`DROP TABLE IF EXISTS ai_response_feedback`,
}

// Migrations returns the D14 ai_response_feedback migration in ascending
// version order. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      aiResponseFeedbackUp,
			Down:    aiResponseFeedbackDown,
		},
	}
}
