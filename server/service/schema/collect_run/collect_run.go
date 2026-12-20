// Package collect_run implements the D10 schema slice for the single
// `collect_run` table (采集运行记录 / collection-run record): an explicit,
// versioned DDL migration (NOT GORM AutoMigrate) consumed by the shared
// versionledger service (server/service/schema/versionledger).
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay and cj_node — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape. The D10 run models
// (service/collect/collectstore.CollectRun, service/collect/run,
// service/collect/progress) only AutoMigrate in local SQLite contract tests;
// production has no DDL for collect_run, which this slice supplies.
//
// # v11 alignment
//
// The DDL mirrors v11
// database/migrations/20260914000002_create_collect_run_table.php (阶段 8
// 「采集与数据交换」计划 8A, v11 取舍 2: 每次点击"开始采集"落一行；每个 Job 只
// 处理一页，处理完更新 current_page 与三项计数，断点续采 = 从 current_page
// 重新投递——断点状态落库而不是本地文件/带 TTL 的缓存). There is no structural
// ALTER for this table: the only later migration touching it,
// 20261020136801_redact_collect_run_last_error.php, is a one-time DATA cleanup
// (redacting credential plaintext already stored in last_error, issue #1368)
// that does not change the column shape — the comment on last_error records
// this fact.
//
// # v11 facts preserved (domains/10-collect.md §B / §C)
//
//   - id is BIGINT UNSIGNED AUTO_INCREMENT (v11 biginteger identity).
//   - collect_id is INT UNSIGNED NOT NULL DEFAULT 0 — NO foreign key (the
//     application layer guarantees collect_id validity, CollectRunService.php).
//   - status is TINYINT UNSIGNED NOT NULL DEFAULT 0 — the tinyint state machine
//     (NOT a MySQL enum), 0=queued 1=running 2=done 3=failed 4=cancelled
//     (service/collect/progress.Status, v11 CollectRunService STATUS_*).
//   - param is JSON NULL — the run-start parameter snapshot (run.Params).
//   - current_page / total_pages / success_count / skipped_count / failed_count
//     are INT UNSIGNED NOT NULL DEFAULT 0; current_page is the last
//     fully-processed page (breakpoint resume re-dispatches from current_page+1).
//   - last_error is TEXT NULL — the most recent failure message.
//   - created_at / updated_at are DATETIME NULL.
//   - Two non-unique indexes: idx_collect_created (collect_id, created_at) for
//     the per-collect run-history list, and idx_status (status) for the
//     running/queued self-heal scan. No unique key, no soft delete (deleted_at).
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the start/cancel/resume/completePage/markFailed lifecycle logic
//     (service/collect/run and service/collect/progress, whose store adapter
//     service/collect/collectstore reads/writes this table);
//   - registering this slice into initialize.businessMigrations (serial wiring);
//   - the collect / cj_node / cj_content / cj_history / ext_* /
//     resource_site_check sibling tables (each its own F slice with its own v11
//     migration; the old domain-level slice service/schema/collect bundled all
//     nine into one migration — this per-table slice is the feature-surface
//     ("一张表 = 一个版本化 DDL") replacement, so the integrator wires only one
//     collect_run DDL, never both).
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package collect_run

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the collect_run table. The v11 Phinx version
// (20260914000002) predates the versions already applied in businessMigrations
// (open_app 20260920000101, adminbootstrap 202609210001xx, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104), and versionledger requires a strictly ascending list
// with no backward gap-fill. Following the same convention as
// service/schema/collect, themedisplay and cj_node, the Go side therefore uses
// a continuing version strictly greater than the current head. It is
// ledger-ordering only and does not change the v11 structural correspondence
// documented above; the integrator must keep it unique among the per-table
// slices wired alongside this one.
const Version = 20260925000118

// migrationName mirrors the v11 migration class name (CreateCollectRunTable).
const migrationName = "create_collect_run_table"

// collectRunTableUp is the MySQL 8.4 DDL for collect_run, structurally
// identical to v11 database/migrations/20260914000002_create_collect_run_table.php:
//
//	PK id (bigint unsigned auto-increment)
//	collect_id int unsigned not null default 0 (no FK)
//	status tinyint unsigned not null default 0 (state machine)
//	param json null (run-start parameter snapshot)
//	current_page / total_pages / success_count / skipped_count / failed_count
//	  int unsigned not null default 0
//	last_error text null
//	created_at / updated_at datetime null
//	KEY idx_collect_created (collect_id, created_at)
//	KEY idx_status (status)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run.
var collectRunTableUp = []string{
	`CREATE TABLE IF NOT EXISTS collect_run (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '运行记录 ID',
  collect_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '资源站 ID -> collect.id',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '运行状态 0=queued 1=running 2=done 3=failed 4=cancelled',
  param JSON NULL DEFAULT NULL COMMENT '本次运行发起时的参数快照（页码范围/t/pg 等）',
  current_page INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前处理到的页码，断点续采据此从下一页重新投递',
  total_pages INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '总页数，取自资源站接口首页响应',
  success_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '成功入库条目数',
  skipped_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '跳过条目数（未绑定分类/命中过滤词/opt 策略不新增或不更新）',
  failed_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '失败条目数',
  last_error TEXT NULL DEFAULT NULL COMMENT '最近一次失败的错误信息（历史明文已由 20261020136801 打码）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '发起时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  PRIMARY KEY (id),
  KEY idx_collect_created (collect_id, created_at),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='采集运行记录（断点续采、失败重试的状态载体）'`,
}

// collectRunTableDown undoes the collect_run table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var collectRunTableDown = []string{
	`DROP TABLE IF EXISTS collect_run`,
}

// Migrations returns the D10 collect_run migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      collectRunTableUp,
			Down:    collectRunTableDown,
		},
	}
}
