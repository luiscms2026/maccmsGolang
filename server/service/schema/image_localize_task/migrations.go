// Package image_localize_task implements the D16 schema slice for the
// image_localize_task table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D16
// remote-image localizer (server/service/jobs/annextool LocalizeService /
// LocalizeStore, v11 ImageLocalizeService / ImageFieldScope), whose GORM
// adapter will read and write this table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, access_log,
// annex and the other wave-13 table-DDL slices — the F00 version ledger owns
// the full business-table lifecycle (apply in ascending version order, record
// each version in schema_migrations, reject duplicate/out-of-order versions,
// roll back the head). GORM AutoMigrate has no version ledger, cannot roll
// back, and would silently drift the table away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors v11
// database/migrations/20260923000302_create_image_localize_task_table.php
// exactly (阶段 18T「图片本地化与附件台账工具」计划 §1.2): a single CREATE TABLE
// with no later ALTER, so the statement already produces the final v11 shape.
// There is no merged increment for this table (table-owners.tsv marks it
// 「保持业务语义，需核增量」 — the only 增量 to verify is that the column set
// matches the v11 create, which it does: 17 columns, PK id, one non-unique
// KEY idx_status).
//
// v11 facts preserved:
//
//   - PK id BIGINT UNSIGNED AUTO_INCREMENT (biginteger + identity).
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 0 — 0=queued/1=running/2=done/
//     3=failed, the same status-machine semantics as 18K-A/18K-B and the Go
//     jobsannextool.Status enum (StatusQueued..StatusFailed).
//   - mid TINYINT UNSIGNED NOT NULL — content module id, limited at the API/
//     service layer to ImageFieldScope::LOCALIZE_TABLES (isLocalizeSupported).
//   - field VARCHAR(20) NOT NULL with an empty-string default — pic=cover
//     field, content=inline remote images.
//   - scope VARCHAR(10) NOT NULL DEFAULT 'all' — all=全部, date=仅 scope_date
//     那天的记录.
//   - scope_date DATE NULL DEFAULT NULL — the target date when scope=date.
//   - mode VARCHAR(20) NOT NULL DEFAULT 'skip_failed' — the failure-filter mode
//     (the Go service additionally accepts skip_today_failed, which fits in the
//     v11 width; the default remains 'skip_failed').
//   - total / processed / succeeded / failed / skipped_images INT UNSIGNED NULL
//     DEFAULT NULL — the running counters, NULL until the worker writes them.
//   - requested_by INT UNSIGNED NULL DEFAULT NULL — the requesting admin id
//     (审计用途，软引用，不加外键). Note: v11 declares plain `integer` unsigned
//     (INT UNSIGNED), NOT bigint; the Go LocalizeView uses *int64 as a safe
//     superset, but the DDL stays v11-aligned.
//   - error_message TEXT NULL DEFAULT NULL — 失败原因.
//   - created_at / started_at / finished_at DATETIME NULL DEFAULT NULL.
//   - KEY idx_status (status) — the single non-unique index (v11 ->addIndex).
//   - No foreign key (v11 明示「不加外键，同仓库既有任务表风格」) and no
//     soft-delete column (the task rows are hard-lived).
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
package image_localize_task

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the image_localize_task table, mirroring the
// v11 migration 20260923000302_create_image_localize_task_table.php for
// cross-reference (the same single-table-create mirror convention as
// service/schema/access_log and service/schema/alert_event). It must be unique
// within the integrator's serial migration ordering. The sibling
// image_sync_failure slice mirrors 20260923000301 and sorts immediately before
// this one, matching the v11 migration order.
//
// NOTE for the integrator: 20260923000302 sorts below the already-wired head
// (update 20260925000104). When wiring this slice after that head, renumber it
// to keep the strictly-ascending order (the versionledger rejects a backward
// gap-fill), exactly as access_log/actor/alert_event are handled. Cross-
// reference to v11 is by table shape and migration name, not by the version
// number.
const Version = 20260923000302

// migrationName mirrors the v11 migration class name (CreateImageLocalizeTaskTable).
const migrationName = "create_image_localize_task_table"

// imageLocalizeTaskUp is the MySQL 8.4 DDL for image_localize_task,
// structurally identical to v11 database/migrations/20260923000302_create_image_localize_task_table.php:
//
//	PK id (unsigned bigint auto-increment)
//	status tinyint unsigned not null default 0
//	mid tinyint unsigned not null
//	field varchar(20) not null default ''
//	scope varchar(10) not null default 'all'
//	scope_date date null
//	mode varchar(20) not null default 'skip_failed'
//	total / processed / succeeded / failed / skipped_images int unsigned null
//	requested_by int unsigned null
//	error_message text null
//	created_at / started_at / finished_at datetime null
//	KEY idx_status (status)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run.
var imageLocalizeTaskUp = []string{
	`CREATE TABLE IF NOT EXISTS image_localize_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务状态 0=queued 1=running 2=done 3=failed',
  mid TINYINT UNSIGNED NOT NULL COMMENT '内容模块 -> app\common\enum\AnnexMid，取值限 ImageFieldScope::LOCALIZE_TABLES 白名单',
  field VARCHAR(20) NOT NULL DEFAULT '' COMMENT 'pic=封面字段 content=正文内嵌远程图片',
  scope VARCHAR(10) NOT NULL DEFAULT 'all' COMMENT 'all=全部 date=仅某一天更新的记录（见 scope_date）',
  scope_date DATE NULL DEFAULT NULL COMMENT 'scope=date 时的目标日期',
  mode VARCHAR(20) NOT NULL DEFAULT 'skip_failed' COMMENT 'skip_failed=跳过已有失败记录的 retry_failed=只处理已有失败记录的 all=不过滤失败记录',
  total INT UNSIGNED NULL DEFAULT NULL COMMENT '候选记录总数',
  processed INT UNSIGNED NULL DEFAULT NULL COMMENT '已处理记录数，分块执行时每块提交后立即累加',
  succeeded INT UNSIGNED NULL DEFAULT NULL COMMENT '本地化成功的记录数',
  failed INT UNSIGNED NULL DEFAULT NULL COMMENT '本地化失败/写回被跳过的记录数',
  skipped_images INT UNSIGNED NULL DEFAULT NULL COMMENT 'field=content 时，单条正文命中图片数超过上限（50）被跳过未处理的图片数量累计',
  requested_by INT UNSIGNED NULL DEFAULT NULL COMMENT '发起任务的管理员 ID -> admin.id（审计用途，软引用，不加外键）',
  error_message TEXT NULL DEFAULT NULL COMMENT '失败原因',
  created_at DATETIME NULL DEFAULT NULL COMMENT '登记时间',
  started_at DATETIME NULL DEFAULT NULL COMMENT '开始处理时间',
  finished_at DATETIME NULL DEFAULT NULL COMMENT '结束时间（成功或失败）',
  PRIMARY KEY (id),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='图片本地化异步任务（状态机）'`,
}

// imageLocalizeTaskDown undoes the image_localize_task table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var imageLocalizeTaskDown = []string{
	`DROP TABLE IF EXISTS image_localize_task`,
}

// Migrations returns the D16 image_localize_task migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      imageLocalizeTaskUp,
			Down:    imageLocalizeTaskDown,
		},
	}
}
