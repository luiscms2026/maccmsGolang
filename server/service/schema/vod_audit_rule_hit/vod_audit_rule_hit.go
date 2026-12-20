// Package vod_audit_rule_hit implements the D02 schema slice for the single
// `vod_audit_rule_hit` table (影片自动审核规则命中记录): an explicit, versioned
// DDL migration (NOT GORM AutoMigrate) consumed by the shared versionledger
// service (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/vod_play_source and service/schema/collect — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// v11 source: the CREATE lives in its own migration file
// database/migrations/20260921000601_create_vod_audit_rule_hit_table.php
// (line 32), NOT in 20260910000004_create_vod_tables.php. There is no
// subsequent ALTER for this table (tables.tsv flags vod_audit_rule_hit as a
// single create with no later ALTER), so the CREATE below already produces the
// final v11 table shape.
//
// v11 facts preserved:
//   - surrogate auto-increment PK `id` (BIGINT UNSIGNED) — v11 biginteger
//     identity;
//   - `rule_id` INT UNSIGNED NOT NULL (冗余 vod_audit_rule.id, 不加外键);
//   - `rule_name` VARCHAR(100) NOT NULL, empty-string default (命中当时规则名称快照);
//   - `action` TINYINT UNSIGNED NOT NULL DEFAULT 0 (0待审 1通过 2驳回);
//   - `vod_id` INT UNSIGNED NOT NULL (冗余 vod.id, 不加外键);
//   - `vod_name` VARCHAR(255) NOT NULL, empty-string default (命中当时影片名称快照);
//   - `remark` VARCHAR(255) NOT NULL, empty-string default (命中后写入影片的最终审核备注);
//   - `created_at` DATETIME NULL DEFAULT NULL (落库刷写时刻近似值, 非真实命中
//     时刻 — CounterBuffer 计数模型的已知偏差);
//   - no UNIQUE KEY beyond the PRIMARY id (append-only observability log, the
//     same model as search_query_log / user_access_log / open_app_log);
//   - two non-unique indexes: idx_rule_id_created_at (rule_id, created_at) for
//     per-rule hit queries and idx_created_at (created_at) for cross-rule
//     time-ordered listing;
//   - no foreign key (application layer guarantees rule_id/vod_id refer to
//     vod_audit_rule.id / vod.id), no soft-delete column, no updated_at.
//
// The column shape is the exact one bound by the production GORM model
// server/service/vod/auditrule/model.go (Hit), which documents the same v11
// correspondence; the schema slice and the model must stay in lockstep.
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package vod_audit_rule_hit

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260921000601, which is unique to this table
// (its own migration file, unlike the other vod-domain tables that share
// 20260910000004_create_vod_tables.php). However, that timestamp predates the
// wired head (ai_response_feedback 20261016118102), so wiring it as-is would be
// a backward gap-fill that versionledger rejects (ErrOutOfOrder). Like
// service/schema/vod_play_fail's continuing versions, this slice therefore uses
// a strictly-greater ledger-ordering-only version. It does not change the v11
// structural correspondence documented above, and the integrator owns the final
// serial numbering (编号保留给整合人).
const Version = 20261220000008

const migrationName = "create_vod_audit_rule_hit"

// vodAuditRuleHitTableUp is the MySQL 8.4 DDL for `vod_audit_rule_hit`, the
// final v11 shape (no later ALTER). Surrogate auto-increment PK id (BIGINT
// UNSIGNED); no UNIQUE KEY beyond the primary id; two non-unique indexes
// idx_rule_id_created_at / idx_created_at; no foreign key; append-only log.
var vodAuditRuleHitTableUp = []string{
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

// vodAuditRuleHitTableDown undoes vod_audit_rule_hit (reversible).
var vodAuditRuleHitTableDown = []string{
	`DROP TABLE IF EXISTS vod_audit_rule_hit`,
}

// Migrations returns the D02 vod_audit_rule_hit schema migration as a
// single-element, ascending list. It is the single, actually-callable
// registration entry for this package: the integrator concatenates the result
// into its serial DDL ordering and applies it with versionledger.Service.Up.
// The table is created by explicit DDL, never by GORM AutoMigrate, and no
// business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      vodAuditRuleHitTableUp,
			Down:    vodAuditRuleHitTableDown,
		},
	}
}
