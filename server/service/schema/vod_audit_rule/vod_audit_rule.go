// Package vod_audit_rule implements the D02 schema slice for the single
// `vod_audit_rule` table (影片自动审核规则): an explicit, versioned DDL
// migration (NOT GORM AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect and service/schema/actor_i18n — the F00 version ledger
// owns the full business-table lifecycle (apply in ascending version order,
// record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000004_create_vod_tables.php (the vod_audit_rule
// block, lines 186-199). There is no subsequent ALTER touching vod_audit_rule,
// so the single CREATE already produces the final v11 table shape.
//
// v11 facts preserved (domains/02-vod.md §B):
//
//   - surrogate auto-increment PK `id` (INT UNSIGNED) — the rule dictionary is
//     keyed by an application identity;
//   - name VARCHAR(100) / type VARCHAR(20) / pattern VARCHAR(500) /
//     remark VARCHAR(255), all NOT NULL with empty-string defaults;
//   - type is an enum-like string DEFAULT 'title_keyword'
//     (title_keyword|pic_empty|pic_invalid);
//   - action is TINYINT UNSIGNED DEFAULT 2 (0待审 1通过 2驳回);
//   - status is TINYINT UNSIGNED DEFAULT 1 (0=停用 1=启用);
//   - sort is a SIGNED INT DEFAULT 0 (v11 `integer` without `signed => false`,
//     unlike the dictionary `sort` columns of player/play_server/downloader);
//   - created_at / updated_at are DATETIME NULL;
//   - the only index is the non-unique idx_status_sort (status, sort) — there
//     is no UNIQUE KEY beyond the PRIMARY id, and no deleted_at (no soft
//     delete).
//
// The column shape is the exact one bound by the production GORM model
// server/service/vod/auditrule/model.go (Rule), which documents the same v11
// correspondence (id uint32, action/status uint8, sort int32); the schema slice
// and the model must stay in lockstep.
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
package vod_audit_rule

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000004, which is the same file that
// creates the other ten vod-domain tables (vod, vod_i18n, vod_person,
// vod_play_source, vod_play_url, vod_down_source, vod_down_url, vod_plot,
// vod_play_fail, vod_search) — each an independent F slice. Reusing
// 20260910000004 here would collide with the vod main-table slice (task
// F01265) and the vod_play_fail slice (task F01272, which took the continuing
// version 20261220000004). There is therefore no unique v11 timestamp for
// vod_audit_rule alone, and the v11 timestamps predate the wired head
// (ai_response_feedback 20261016118102), so — like service/schema/collect's
// continuing versions — this slice uses a strictly-greater ledger-ordering-only
// version. It does not change the v11 structural correspondence documented
// above, and the integrator owns the final serial numbering (编号保留给整合人).
const Version = 20261220000005

const migrationName = "create_vod_audit_rule"

// vodAuditRuleTableUp is the MySQL 8.4 DDL for `vod_audit_rule`, the final v11
// shape (no ALTER touches this table). Surrogate auto-increment PK id; the only
// secondary index is the non-unique idx_status_sort (status, sort); no foreign
// key; no deleted_at (no soft delete).
var vodAuditRuleTableUp = []string{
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
}

// vodAuditRuleTableDown undoes the vod_audit_rule table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var vodAuditRuleTableDown = []string{
	`DROP TABLE IF EXISTS vod_audit_rule`,
}

// Migrations returns the D02 vod_audit_rule migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      vodAuditRuleTableUp,
			Down:    vodAuditRuleTableDown,
		},
	}
}
