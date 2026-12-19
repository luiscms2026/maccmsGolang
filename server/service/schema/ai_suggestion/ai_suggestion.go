// Package ai_suggestion implements the D14 schema slice for the ai_suggestion
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service. It is the wiring
// bridge between the F00 version ledger and the D14 AI-suggestion lifecycle
// model (server/service/ai/suggestion), whose GORM adapter reads and writes
// this table but deliberately leaves the table lifecycle to the version ledger.
//
// Why not AutoMigrate: the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger and cannot roll back; it would
// also silently drift the table away from the v11 shape. The DDL here is
// structurally identical to v11
// database/migrations/20260920000801_create_ai_suggestion_table.php with the
// later ALTER
// database/migrations/20261006000201_add_confidence_to_ai_suggestion_table.php
// merged into the single CREATE (confidence DECIMAL(4,3) NULL after
// generation_error), so one Up installs the final v11 shape — the same merge
// convention as service/schema/vod. It matches the GORM model in
// service/ai/suggestion/gorm_store.go (columns, types, nullable columns and the
// four non-unique indexes).
//
// There is deliberately no unique key on (mid, rid, type): the v11 contract
// states the pending de-duplication is application-layer (idx_content only
// accelerates the check, it is not a constraint), so the race window is
// reproduced faithfully and not papered over by a DB constraint.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the ai_suggestion slice and does not run it or register itself into
// initialize.businessMigrations.
package ai_suggestion

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ai_suggestion table, mirroring the v11
// base migration timestamp 20260920000801_create_ai_suggestion_table.php for
// cross-reference (the 20261006000201 confidence ALTER is merged into the
// CREATE below). It must be unique within the integrator's serial migration
// ordering.
const Version = 20260920000801

// migrationName mirrors the v11 base migration class name.
const migrationName = "create_ai_suggestion_table"

// aiSuggestionUp is the MySQL 8.4 DDL for ai_suggestion, structurally identical
// to v11 database/migrations/20260920000801_create_ai_suggestion_table.php with
// the 20261006000201_add_confidence_to_ai_suggestion_table.php ALTER merged in:
//
//	PK id (unsigned bigint auto-increment)
//	mid tinyint unsigned not null (1=vod 2=art 12=manga, MeiliMid)
//	rid int unsigned not null
//	type varchar(20) not null (tag/summary/seo_title/seo_description/title/body/type_id)
//	status tinyint unsigned not null default 0 (0=pending 1=accepted 2=rejected 3=reverted)
//	ai_task_id bigint unsigned not null
//	prompt_version varchar(40) not null
//	model varchar(100) not null
//	original_value mediumtext not null
//	suggested_value mediumtext null
//	generation_error text null
//	confidence decimal(4,3) null (type=type_id 置信度 0..1)
//	processed_by int unsigned null / processed_at datetime null
//	reverted_by int unsigned null / reverted_at datetime null
//	created_at / updated_at datetime null
//	KEY idx_content(mid,rid,type), idx_status(status), idx_created_at(created_at), idx_ai_task(ai_task_id)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var aiSuggestionUp = []string{
	`CREATE TABLE IF NOT EXISTS ai_suggestion (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '建议 ID',
  mid TINYINT UNSIGNED NOT NULL COMMENT '内容模块 1=vod 2=art 12=manga（MeiliMid）',
  rid INT UNSIGNED NOT NULL COMMENT '内容行 ID -> vod/art/manga.id',
  type VARCHAR(20) NOT NULL COMMENT '建议类型 tag/summary/seo_title/seo_description/title/body/type_id',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=pending 1=accepted 2=rejected 3=reverted',
  ai_task_id BIGINT UNSIGNED NOT NULL COMMENT '-> ai_task.id，追溯本次调用/花费',
  prompt_version VARCHAR(40) NOT NULL COMMENT '创建时 config.ai.prompt_version 快照',
  model VARCHAR(100) NOT NULL COMMENT '创建时 config.ai.model 快照',
  original_value MEDIUMTEXT NOT NULL COMMENT '创建时目标字段当前值快照，采纳/撤销校验与回滚都以此为准',
  suggested_value MEDIUMTEXT NULL DEFAULT NULL COMMENT 'AI 建议值，NULL=尚未从 ai_task 回填（仍在排队/执行中）',
  generation_error TEXT NULL DEFAULT NULL COMMENT 'ai_task 失败时的原因（回填自 ai_task.error），不得含密钥明文',
  confidence DECIMAL(4,3) NULL DEFAULT NULL COMMENT 'type=type_id 时模型自评置信度 0..1，其它类型为 NULL',
  processed_by INT UNSIGNED NULL DEFAULT NULL COMMENT '采纳/驳回的管理员 admin.id',
  processed_at DATETIME NULL DEFAULT NULL COMMENT '采纳/驳回时间',
  reverted_by INT UNSIGNED NULL DEFAULT NULL COMMENT '撤销的管理员 admin.id，独立于 processed_by（记录采纳人）',
  reverted_at DATETIME NULL DEFAULT NULL COMMENT '撤销时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '建议创建（入队）时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后一次状态/内容变化时间',
  PRIMARY KEY (id),
  KEY idx_content (mid, rid, type),
  KEY idx_status (status),
  KEY idx_created_at (created_at),
  KEY idx_ai_task (ai_task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='AI 标注/SEO 建议：默认待确认，显式采纳才落到内容表（v11 取舍 1）'`,
}

// aiSuggestionDown undoes the ai_suggestion table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var aiSuggestionDown = []string{`DROP TABLE IF EXISTS ai_suggestion`}

// Migrations returns the D14 ai_suggestion migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      aiSuggestionUp,
			Down:    aiSuggestionDown,
		},
	}
}
