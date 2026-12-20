// Package alert_event implements the D15 schema slice for the alert_event
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service.
//
// alert_event is the 「告警事件」 table written by the D15 alert evaluator
// (server/service/ops/alert, the Go counterpart of v11 `php think alert:evaluate`
// / AlertEvaluateService::fire) and read by the read-only admin endpoints
// GET /admin/alert-events and POST /admin/alert-events/:id/ack (v11
// AlertEventService, trace V47268 / V47311). Both the evaluator and the
// reader bind against this table (server/service/ops/alert/model.go
// AlertEvent) but deliberately do not create it: the F00 version ledger owns
// the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, sign,
// themedisplay and access_anomaly — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back,
// and would silently drift the table away from the v11 shape.
//
// The DDL mirrors the v11 net shape: database/migrations/
// 20260921000302_create_alert_event_table.php (create) plus the
// 20261010074701_alert_rule_event_v10.php upEvent() ALTER merged into a single
// CREATE, so it produces the final table shape directly (same "merge ALTER"
// convention as themedisplay). The final shape is issue #747 "一条事件一行、
// 触发到恢复原地更新" — rule_name/metric/severity/baseline/summary, the
// start_ts/last_ts/end_ts/notify_ts/notify_cnt/notify_result runtime columns,
// DECIMAL(18,4) value/baseline/threshold, and the three indexes
// (idx_alert_event_rule_created / idx_alert_event_rule_end /
// idx_alert_event_status_start). The columns removed by the v10 ALTER
// (comparator/channel/notify_ok/notify_reason) are absent, exactly as the
// live v11 table is after all migrations.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up (initialize/
// schema_migration.go businessMigrations); this package only supplies the
// slice and does not run it, write business data, or register itself.
package alert_event

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the alert_event table, matching the v11
// migration 20260921000302_create_alert_event_table.php for cross-reference.
// It sorts strictly after alert_rule (20260921000301, sibling F01118) and
// before access_anomaly (20260921000401, sibling F01101) in the integrator's
// serial ordering, and must be unique within that ordering.
const Version = 20260921000302

// migrationName mirrors the v11 migration class name.
const migrationName = "create_alert_event_table"

// alertEventUp is the MySQL 8.4 DDL for alert_event, structurally identical to
// the v11 create migration plus the v10 ALTER merged (issue #747 final shape):
//
//	PK id (unsigned bigint auto-increment)
//	alert_rule_id bigint unsigned not null
//	rule_name varchar(100) not null default ''
//	metric varchar(64) not null default ''
//	severity int unsigned not null default 2
//	status varchar(16) not null default 'triggered'
//	value / baseline / threshold decimal(18,4) not null default 0.0000
//	summary varchar(500) not null default ''
//	start_ts / last_ts / end_ts / notify_ts / notify_cnt int unsigned default 0
//	notify_result varchar(500) not null default ''
//	created_at datetime not null
//	KEY idx_alert_event_rule_created (alert_rule_id, created_at)
//	KEY idx_alert_event_rule_end (alert_rule_id, end_ts)
//	KEY idx_alert_event_status_start (status, start_ts)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore crash-consistency strategy.
var alertEventUp = []string{
	`CREATE TABLE IF NOT EXISTS alert_event (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '事件 ID',
  alert_rule_id BIGINT UNSIGNED NOT NULL COMMENT '所属规则 alert_rule.id',
  rule_name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '规则名快照，规则删除后历史仍可读',
  metric VARCHAR(64) NOT NULL DEFAULT '' COMMENT '指标键',
  severity INT UNSIGNED NOT NULL DEFAULT 2 COMMENT '严重度 1提示 2警告 3严重',
  status VARCHAR(16) NOT NULL DEFAULT 'triggered' COMMENT 'triggered 触发中 / recovered 已恢复 / acknowledged 已确认',
  value DECIMAL(18,4) NOT NULL DEFAULT 0.0000 COMMENT '触发时（或最近一次）的实际值',
  baseline DECIMAL(18,4) NOT NULL DEFAULT 0.0000 COMMENT '基线值（运营数据异常检测用）',
  threshold DECIMAL(18,4) NOT NULL DEFAULT 0.0000 COMMENT '阈值快照',
  summary VARCHAR(500) NOT NULL DEFAULT '' COMMENT '评估摘要',
  start_ts INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '开始时间（UNIX 秒）',
  last_ts INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近一次仍满足条件',
  end_ts INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=活跃中；>0=恢复时间',
  notify_ts INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '上次外发通知时间',
  notify_cnt INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已外发通知次数',
  notify_result VARCHAR(500) NOT NULL DEFAULT '' COMMENT '最近一次投递结果，不含凭据',
  created_at DATETIME NOT NULL,
  PRIMARY KEY (id),
  KEY idx_alert_event_rule_created (alert_rule_id, created_at),
  KEY idx_alert_event_rule_end (alert_rule_id, end_ts),
  KEY idx_alert_event_status_start (status, start_ts)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='告警事件（阶段17C，由 alert:evaluate 写入）'`,
}

// alertEventDown undoes the alert_event table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var alertEventDown = []string{
	`DROP TABLE IF EXISTS alert_event`,
}

// Migrations returns the D15 alert_event migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      alertEventUp,
			Down:    alertEventDown,
		},
	}
}
