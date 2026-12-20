// Package alert_rule implements the D15 schema slice for the alert_rule table:
// an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D15 告警规则 read/write model
// (server/service/ops/alert AlertRule model + AlertRuleService /
// AlertEvaluateService), whose /admin/alert-rules CRUD (V46938/V46981/V47031/
// V47061/V47103/V47134/V47234) and alert:evaluate command read and write this
// table but deliberately do not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign and themedisplay — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the FINAL v11 shape of alert_rule — the three migrations that
// touch it are merged so the single CREATE TABLE produces the final table shape
// directly (same approach as service/schema/collect):
//
//   - database/migrations/20260921000301_create_alert_rule_table.php (base
//     create, 阶段 17C 取舍 4);
//   - database/migrations/20260922000201_add_aggregate_to_alert_rule_table.php
//     (adds `aggregate` VARCHAR(8) DEFAULT 'count' after metric, 阶段 18I);
//   - database/migrations/20261010074701_alert_rule_event_v10.php (issue #747:
//     v10 `mac_monitor_alert_rule` alignment — adds source/severity/
//     for_minutes/silence_minutes/recover_minutes/channels/detect_mode/
//     detect_param/pending_since/pending_last_hit/recover_since, changes
//     threshold/last_value to DECIMAL(18,4), and REMOVES the pre-#747
//     consecutive_required/cooldown_seconds/channel/state/consecutive_count/
//     last_trigger_notified_at/last_recover_notified_at columns).
//
// The final column set is exactly AlertRuleService::ALLOWED_KEYS (name, enabled,
// source, metric, tag, aggregate, window_minutes, comparator, threshold,
// for_minutes, severity, silence_minutes, recover_minutes, channels,
// channel_target, detect_mode, detect_param) plus the runtime-state columns
// written only by AlertEvaluateService (pending_since, pending_last_hit,
// recover_since, last_value, last_evaluated_at) plus id/created_at/updated_at —
// 25 columns total, no soft delete, no foreign keys.
//
// v11 facts preserved (domains/15-ops.md §B/§C, AlertRuleService class doc):
//
//   - name / metric / comparator are NOT NULL with no default (REQUIRED_ON_CREATE
//     = name + metric; comparator is a gt/gte/lt/lte white-list enum).
//   - tag is NOT NULL with an empty-string default (empty means global count,
//     not NULL).
//   - aggregate ∈ {count, sum}, DEFAULT 'count' (the pre-18I implicit behavior;
//     sum is only valid for duration histogram metrics like queue_job_duration).
//   - threshold / last_value are DECIMAL(18,4) after #747 (was INT UNSIGNED) —
//     they carry the observation count (count) or duration sum (sum), and
//     last_value is NULL until the first successful evaluation.
//   - severity is INT UNSIGNED (v11 `integer` + `limit=>255` display-width
//     artifact collapses to plain INT UNSIGNED) DEFAULT 2, values 1/2/3.
//   - for_minutes/silence_minutes/recover_minutes/pending_since/pending_last_hit/
//     recover_since are INT UNSIGNED with the v11 defaults (3/30/3/0/0/0).
//   - channels is a comma-separated VARCHAR(255) (the API exposes an array, the
//     storage is a string); channel_target holds the mail recipient address.
//   - enabled is TINYINT(1) NOT NULL DEFAULT 1 (v11 `boolean` DEFAULT true);
//     there is no soft-delete column — rules are toggled by enabled.
//   - KEY idx_alert_rule_enabled (enabled) serves the list ordering
//     (`ORDER BY enabled DESC, id ASC`, AlertRuleService::list).
//
// Column order follows the v11 net shape exactly (create order, with the ALTER
// columns in their AFTER positions and the appended pending_*/recover_since
// runtime columns at the tail).
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up (see
// server/initialize/schema_migration.go businessMigrations); this package only
// supplies the slice and does not run it, write business data, or register
// itself into initialize.businessMigrations (that wiring is the integrator's
// job).
package alert_rule

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the alert_rule table. It mirrors the v11
// migration that produces alert_rule's FINAL shape
// (20261010074701_alert_rule_event_v10.php, issue #747) — that timestamp sorts
// strictly after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104) and after the in-tree reserved slices (themedisplay
// 20260925000105, collect 202609230001xx). The earlier v11 migrations (create
// 20260921000301, add-aggregate 20260922000201) sort below the Go head and are
// merged into this single CREATE rather than gap-filled. Cross-reference to v11
// is by table shape and migration name, not by the create-migration timestamp.
//
// NOTE for the integrator: v11 migration 20261010074701 reshapes BOTH alert_rule
// and alert_event in one file. The sibling alert_event slice (F01117) is a
// separate Go package; when wiring both, assign each its own distinct ledger
// version in the serial ordering (this slice claims the alert_rule half).
const Version = 20261010074701

// migrationName mirrors the v11 migration class that gives alert_rule its final
// shape (CreateAlertRuleTable + AddAggregateToAlertRuleTable merged into
// AlertRuleEventV10::upRule).
const migrationName = "create_alert_rule_table"

// alertRuleUp is the MySQL 8.4 DDL for alert_rule, structurally identical to
// the final v11 shape after 20260921000301 (create) + 20260922000201 (aggregate)
// + 20261010074701 (issue #747 v10 alignment, with the removed pre-#747 columns
// dropped and threshold/last_value promoted to DECIMAL(18,4)). It is a single
// reentrant statement (CREATE TABLE IF NOT EXISTS), so a crash mid-apply can be
// self-healed by a later Up re-run.
var alertRuleUp = []string{
	`CREATE TABLE IF NOT EXISTS alert_rule (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '规则 ID',
  name VARCHAR(100) NOT NULL COMMENT '规则名称',
  metric VARCHAR(64) NOT NULL COMMENT '指标键，见 MetricsService::KNOWN_METRICS',
  aggregate VARCHAR(8) NOT NULL DEFAULT 'count' COMMENT '比较口径 count=观测次数/sum=耗时总和',
  tag VARCHAR(191) NOT NULL DEFAULT '' COMMENT '指标下的细分维度，无细分维度为空字符串',
  window_minutes INT UNSIGNED NOT NULL DEFAULT 5 COMMENT '评估窗口（分钟）',
  comparator VARCHAR(8) NOT NULL COMMENT '比较符 gt|gte|lt|lte 白名单枚举',
  threshold DECIMAL(18,4) NOT NULL DEFAULT 0.0000 COMMENT '阈值',
  severity INT UNSIGNED NOT NULL DEFAULT 2 COMMENT '严重度 1提示 2警告 3严重',
  for_minutes INT UNSIGNED NOT NULL DEFAULT 3 COMMENT '持续 N 分钟才触发',
  silence_minutes INT UNSIGNED NOT NULL DEFAULT 30 COMMENT '同一事件重复通知的最小间隔（分钟）',
  recover_minutes INT UNSIGNED NOT NULL DEFAULT 3 COMMENT '连续 N 分钟不满足才判恢复',
  channels VARCHAR(255) NOT NULL DEFAULT '' COMMENT '逗号分隔的通知渠道（AlertChannel）',
  channel_target VARCHAR(255) NOT NULL DEFAULT '' COMMENT '渠道目标（mail 时为收件邮箱地址）',
  detect_mode VARCHAR(16) NOT NULL DEFAULT 'threshold' COMMENT '检测模式 threshold|yoy|mom|zscore|zerodrop',
  detect_param VARCHAR(500) NOT NULL DEFAULT '' COMMENT 'JSON 检测参数',
  enabled TINYINT(1) NOT NULL DEFAULT 1 COMMENT '是否启用 0=否 1=是',
  source VARCHAR(16) NOT NULL DEFAULT 'metric' COMMENT '数据源 metric|analytics',
  ` + "`last_value`" + ` DECIMAL(18,4) NULL DEFAULT NULL COMMENT '最近一次评估的值（从未评估过为 NULL）',
  last_evaluated_at DATETIME NULL DEFAULT NULL COMMENT '最近一次成功评估的时间（运行期状态）',
  created_at DATETIME NOT NULL COMMENT '创建时间',
  updated_at DATETIME NOT NULL COMMENT '更新时间',
  pending_since INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '运行期：本轮持续满足的起点（UNIX 秒，0=未在计时）',
  pending_last_hit INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '运行期：最近一次满足条件的时间（序列断裂判定）',
  recover_since INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '运行期：恢复计时起点（0=未在计时）',
  PRIMARY KEY (id),
  KEY idx_alert_rule_enabled (enabled)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='告警规则（阶段17C，issue#747 照 v10 mac_monitor_alert_rule 对齐）'`,
}

// alertRuleDown undoes the alert_rule table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var alertRuleDown = []string{
	`DROP TABLE IF EXISTS alert_rule`,
}

// Migrations returns the D15 alert_rule migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      alertRuleUp,
			Down:    alertRuleDown,
		},
	}
}
