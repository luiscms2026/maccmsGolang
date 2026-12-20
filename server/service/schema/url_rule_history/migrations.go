// Package url_rule_history implements the D05 schema slice for the single
// `url_rule_history` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// collect, openapp, access_log and sign — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape.
//
// v11 source: database/migrations/20260924002301_create_url_rule_history_table.php
// (阶段 19「伪静态路由引擎」设计批次四 §7.2，验收方决定第 2 条). The table is the
// append-only history of `url_rule` page-type template strings, used by
// `UrlRuleService::resolveOldLink()` to reverse old links via 301 (the
// url_rule_history 301 step in the miss fallback chain, UrlRuleDispatch.php:175).
//
// v11 facts preserved (structurally aligned):
//
//   - PK id (unsigned bigint auto-increment) — each change appends one row.
//   - type VARCHAR(32) NOT NULL — the page type (<type> of `url_rule.<type>`,
//     e.g. vod/art/type/play…), one of the 12 url_rule page kinds.
//   - old_template VARCHAR(255) NOT NULL — the template string BEFORE the
//     change (ConfigService::update writes the pre-change template in the same
//     transaction as the config write).
//   - replaced_at DATETIME NOT NULL — the time this template was replaced
//     (i.e. the current config save). The only timestamp column: there is NO
//     created_at / updated_at and NO deleted_at (hard-append, never rewritten).
//   - Two non-unique indexes: idx_type_replaced_at (type, replaced_at) and
//     idx_replaced_at (replaced_at). No unique key: the same page type may
//     accumulate multiple history rows ("连续改两次规则，两次的旧地址都该被反解"),
//     so identical (type, replaced_at) rows must all be recordable.
//   - 不设保留期，永久保留 (体量极小：仅与 12 个页型模板一一对应的变更才写一行).
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package url_rule_history

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the url_rule_history table. It mirrors the
// v11 migration database/migrations/20260924002301_create_url_rule_history_table.php
// for cross-reference: url_rule_history is a single-table migration with a
// unique v11 timestamp, so — like service/schema/access_log (20260921000501),
// service/schema/actor (20260910000007) and service/schema/alert_event
// (20260921000302) — the ledger version is the v11 timestamp itself.
//
// Ordering note for the integrator: 20260924002301 sorts in the 20260924 block
// (after collect 202609230001xx / customschedule 20260924000101, before sign
// 20260925000101) — i.e. it must be inserted at that position in the serial
// ascending list, NOT appended after the later October block (alert_rule /
// ai_thread / ai_response_feedback). The integrator owns the final serial
// numbering; if a strictly-greater continuation version is required instead
// (the head has already advanced past this value), the structural
// correspondence documented here is unchanged.
const Version = 20260924002301

// migrationName mirrors the v11 migration class name (CreateUrlRuleHistoryTable).
const migrationName = "create_url_rule_history_table"

// urlRuleHistoryUp is the MySQL 8.4 DDL for url_rule_history, structurally
// identical to v11 20260924002301 (see the package doc for the column/index
// fidelity). It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so
// a crash mid-apply can be self-healed by a later Up re-run.
//
//	v11 Phinx mapping: id biginteger unsigned identity → BIGINT UNSIGNED
//	AUTO_INCREMENT; type string(32) → VARCHAR(32); old_template string(255) →
//	VARCHAR(255); replaced_at datetime → DATETIME; two non-unique indexes.
var urlRuleHistoryUp = []string{
	`CREATE TABLE IF NOT EXISTS url_rule_history (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '历史记录 ID',
  type VARCHAR(32) NOT NULL COMMENT '页型（url_rule.<type> 的 <type>，如 vod/art/type/play…）',
  old_template VARCHAR(255) NOT NULL COMMENT '变更前的模板字符串',
  replaced_at DATETIME NOT NULL COMMENT '该模板被替换（即本次配置保存）的时间',
  PRIMARY KEY (id),
  KEY idx_type_replaced_at (type, replaced_at),
  KEY idx_replaced_at (replaced_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='url_rule 页型模板的历史版本（旧链接 301 反解用，永久保留）'`,
}

// urlRuleHistoryDown undoes the url_rule_history table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var urlRuleHistoryDown = []string{
	`DROP TABLE IF EXISTS url_rule_history`,
}

// Migrations returns the D05 url_rule_history migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      urlRuleHistoryUp,
			Down:    urlRuleHistoryDown,
		},
	}
}
