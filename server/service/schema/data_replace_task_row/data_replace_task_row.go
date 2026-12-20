// Package data_replace_task_row implements the D16 schema slice for the
// data_replace_task_row table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D16
// batch data-replace row-snapshot table (server/service/jobs/datareplace),
// whose GORM adapter reads and writes this table but deliberately does not
// create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp / collect /
// sign — the F00 version ledger owns the full business-table lifecycle (apply
// in ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// v11 reference: database/migrations/20260918001501_create_data_replace_task_tables.php
// (the data_replace_task_row block — the second of the two tables in that file;
// data_replace_task is the sibling slice, not this package) and the later ALTER
// database/migrations/20261005000101_widen_data_replace_task_row_values.php
// (issue #253) that widened old_value/current_value from TEXT to MEDIUMTEXT so
// they can snapshot long content columns (vod.content / art.content etc.). The
// widen ALTER is merged into the create statement here so the single CREATE
// TABLE already produces the final v11 table shape (domains/16-jobs.md §B/H).
//
// The table records one snapshot row per replaced/skipped row for manual review
// (v11 取舍 5: no automatic rollback — the original values are the only audit
// trail). A replaced row stores old_value (current_value stays NULL); a skipped
// row stores old_value + current_value (the value found by the phase-2 recheck).
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package data_replace_task_row

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the data_replace_task_row table. It mirrors
// the v11 migration that produces the table's final shape
// (20261005000101_widen_data_replace_task_row_values.php) and sorts strictly
// after every version already declared in this baseline (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104, theme_display_config 20260925000105). The v11 create
// migration number (20260918001501) predates the already-applied head and
// therefore cannot be mirrored (versionledger rejects a backward gap-fill);
// cross-reference to v11 is by table shape and migration name. The final serial
// position belongs to the integrator's wiring.
const Version = 20261005000101

// migrationName documents which half of the v11 create migration this slice
// owns (the row table; data_replace_task is the sibling slice). The Go side
// merges create + widen into one statement, hence the create-* name.
const migrationName = "create_data_replace_task_row_table"

// dataReplaceTaskRowUp is the MySQL 8.4 DDL for data_replace_task_row,
// structurally identical to the v11 final shape: the create migration
// (20260918001501) with the widen ALTER (20261005000101, issue #253) merged in,
// so old_value/current_value are MEDIUMTEXT (16MB) from the start. It is a
// single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// can be self-healed by a later Up re-run, matching versionledger.GormStore's
// MySQL crash-consistency strategy.
//
// No foreign key (matching the whole-repo style): task_id is a soft reference
// to data_replace_task.id, enforced at the application layer by
// service/jobs/datareplace.
var dataReplaceTaskRowUp = []string{
	`CREATE TABLE IF NOT EXISTS data_replace_task_row (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '快照行 ID',
  task_id BIGINT UNSIGNED NOT NULL COMMENT '所属任务 -> data_replace_task.id',
  row_id BIGINT UNSIGNED NOT NULL COMMENT '目标表被替换/被跳过那一行的主键值',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=replaced（已替换）1=skipped（阶段二复核发现内容与阶段一不一致，跳过未替换）',
  old_value MEDIUMTEXT NULL DEFAULT NULL COMMENT '阶段一（预览时读到）的原值；replaced 行的替换前原值即为此值经阶段二复核确认未变后的值（mediumtext，能装下 vod.content 等长文本列）',
  current_value MEDIUMTEXT NULL DEFAULT NULL COMMENT '仅 status=skipped 时有意义，记录阶段二复核时读到的当前值；replaced 行恒为 NULL（mediumtext）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '写入时间（等于该行所属分块提交执行的时间）',
  PRIMARY KEY (id),
  KEY idx_task (task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='批量替换原值快照（v11 取舍 5：不做自动回滚，原值记录是人工回溯的唯一依据）'`,
}

// dataReplaceTaskRowDown undoes the data_replace_task_row table. It is
// reversible (versionledger RollbackLast can remove the head version and this
// table).
var dataReplaceTaskRowDown = []string{
	`DROP TABLE IF EXISTS data_replace_task_row`,
}

// Migrations returns the D16 data_replace_task_row migration in ascending
// version order. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      dataReplaceTaskRowUp,
			Down:    dataReplaceTaskRowDown,
		},
	}
}
