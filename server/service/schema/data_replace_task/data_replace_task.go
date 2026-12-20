// Package data_replace_task implements the D16 schema slice for the single
// `data_replace_task` table (批量数据替换 / 批量播放源替换任务状态机): an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D16 datareplace service
// (server/service/jobs/datareplace), whose Service/GormStore reads and writes
// this table (DataReplaceTask) but deliberately does not create it — that
// service has no migrations.go and only ever AutoMigrates the table inside its
// SQLite unit tests.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay, sign and the other D16 schema slices (custom_schedule_task,
// schedule, bufferflush) — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// v11 source: database/migrations/20260918001501_create_data_replace_task_
// tables.php:67-88 creates the `data_replace_task` table (and its sibling
// `data_replace_task_row` at :90-98 — a separate slice, NOT owned by this
// package). The one later ALTER touching this table is merged into the single
// CREATE so it produces the final net shape directly:
//
//   - 20261010083502_add_filters_to_data_replace_task.php adds `filters`
//     (TEXT NULL, AFTER replace_value) for the v10 Database::rep() optional
//     narrowing conditions (id range / category / extra WHERE, issue #835).
//
// (The other follow-up — 20261005000101_widen_data_replace_task_row_values.php
// — touches only the sibling data_replace_task_row table and is therefore out
// of scope here.)
//
// v11 facts preserved (domains/16-jobs.md §B, DataReplaceTaskService.php):
//
//   - id is BIGINT UNSIGNED auto-increment (v11 `biginteger` unsigned
//     identity); kind/status/match_mode are TINYINT UNSIGNED; table_name /
//     field_name / fingerprint are VARCHAR(64); search_value / replace_value /
//     error_message are TEXT; matched/replaced/skipped_count and created_by
//     are INT UNSIGNED (v11 `integer` unsigned), not BIGINT.
//   - status is the three-state machine 0=queued 1=running 2=done 3=failed
//     (queued→running 用条件更新防重复首次执行); kind distinguishes the two
//     endpoints 0=data_replace (generic) / 1=batch_player (player/server).
//   - search_value/replace_value are TEXT (not VARCHAR) because the whitelisted
//     fields include URL/pic columns up to 1024 and the search substring can
//     equal a whole field value.
//   - fingerprint is VARCHAR(64) sha256 hex over `id + 当前字段内容` of every
//     matched row; a stale fingerprint is 409 data_replace_fingerprint_stale
//     and no task row is created.
//   - replaced_count/skipped_count/error_message/created_by/started_at/
//     finished_at are NULL until the worker runs; no soft-delete column (this
//     domain physically deletes, data_replace_prune removes orphans).
//   - no foreign keys (same as the rest of the repo); secondary indexes
//     idx_status(status) and idx_kind_created(kind, created_at).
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
package data_replace_task

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the data_replace_task table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104) and after the already-allocated themedisplay
// 20260925000105.
//
// It does NOT mirror the v11 migration number 20260918001501 — that number
// predates the versions already applied in businessMigrations, and
// versionledger requires a strictly ascending list with no backward gap-fill.
// The v11 create file is also shared with the sibling data_replace_task_row
// table, so there is no unique v11 timestamp for this table alone. Cross-
// reference to v11 is by table shape and migration name, not by ledger version
// number; the integrator owns the final serial numbering (编号保留给整合人).
const Version = 20260925000116

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns (the v11 file creates two tables).
const migrationName = "create_data_replace_task_table"

// dataReplaceTaskUp is the MySQL 8.4 DDL for `data_replace_task`, the final v11
// shape after merging the filters ALTER (20261010083502). It is a single
// reentrant statement (CREATE TABLE IF NOT EXISTS). Column order follows the
// v11 net shape: id, kind, status, table_name, field_name, match_mode,
// search_value, replace_value, filters (AFTER replace_value), fingerprint,
// matched_count, replaced_count, skipped_count, error_message, created_by,
// created_at, updated_at, started_at, finished_at.
var dataReplaceTaskUp = []string{
	`CREATE TABLE IF NOT EXISTS data_replace_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  kind TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务种类 0=data_replace（通用字段替换）1=batch_player（播放源 player/server 替换）',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务状态 0=queued 1=running 2=done 3=failed',
  table_name VARCHAR(64) NOT NULL DEFAULT '' COMMENT '目标表名（服务端白名单校验后落库，不是原样信任请求字符串）',
  field_name VARCHAR(64) NOT NULL DEFAULT '' COMMENT '目标字段名（白名单校验后落库）',
  match_mode TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '匹配方式 0=exact（整值相等，batch_player 固定用这个）1=contains（子串包含，data_replace 用）',
  search_value TEXT NOT NULL COMMENT '要查找的原值/子串',
  replace_value TEXT NOT NULL COMMENT '替换成的新值',
  filters TEXT NULL DEFAULT NULL COMMENT '过滤条件 JSON，NULL=不过滤（issue #835，20261010083502 ALTER 合并）',
  fingerprint VARCHAR(64) NOT NULL DEFAULT '' COMMENT '提交时校验通过的指纹（sha256 十六进制），留痕供审计',
  matched_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '提交/执行时命中的行数（execute() 阶段一现查得到）',
  replaced_count INT UNSIGNED NULL DEFAULT NULL COMMENT '实际执行时发生变化的行数（可能小于 matched_count）',
  skipped_count INT UNSIGNED NULL DEFAULT NULL COMMENT '阶段二复核发现内容已变而跳过未替换的行数',
  error_message TEXT NULL DEFAULT NULL COMMENT '失败原因',
  created_by INT UNSIGNED NULL DEFAULT NULL COMMENT '发起该任务的管理员 ID -> admin.id（软引用，不加外键）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '登记时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  started_at DATETIME NULL DEFAULT NULL COMMENT '开始处理时间',
  finished_at DATETIME NULL DEFAULT NULL COMMENT '结束时间（成功或失败）',
  PRIMARY KEY (id),
  KEY idx_status (status),
  KEY idx_kind_created (kind, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='批量数据替换/批量播放源替换任务（状态机 + 替换条件 + 指纹）'`,
}

// dataReplaceTaskDown undoes the data_replace_task table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var dataReplaceTaskDown = []string{
	`DROP TABLE IF EXISTS data_replace_task`,
}

// Migrations returns the D16 data_replace_task migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      dataReplaceTaskUp,
			Down:    dataReplaceTaskDown,
		},
	}
}
