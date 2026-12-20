// Package content_batch_task implements the D02 schema slice for the single
// `content_batch_task` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// content_batch_task is the 「内容按筛选批量任务」 state-machine table (v11
// issue #796) written by the filter-mode batch path — v11 routes
// POST /admin/{vods,arts,mangas,websites}/batch filter mode through
// ContentBatchTaskService, which registers one row here and dispatches the
// `content.batch` queue; the Go counterpart is the 16-jobs async path that
// service/vod/batchapply deliberately leaves to the integrator (its Apply
// returns CodeFilterAsync rather than running filter batches synchronously).
// The v11 PlayFailBatchService (issue #2054) also reuses this table with
// resource=playfail. Both writers/readers bind against this table but
// deliberately do not create it: the F00 version ledger owns the table
// lifecycle.
//
// # Why not AutoMigrate
//
// Same rationale as service/schema/openapp, collect, vod and sign — the F00
// version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// # v11 source
//
// The DDL mirrors v11 database/migrations/
// 20261010090101_create_content_batch_task_table.php structurally (columns,
// types, widths, defaults, PK, KEY idx_resource_status, InnoDB /
// utf8mb4_0900_ai_ci). It is a dedicated single-table migration with no later
// ALTER touching this table, so no ALTER is merged into the CREATE.
//
// v11 facts preserved:
//
//   - id is BIGINT UNSIGNED auto-increment (v11 `biginteger` unsigned
//     identity); cursor_id is BIGINT UNSIGNED, matched/processed/updated are
//     INT UNSIGNED, status is TINYINT UNSIGNED.
//   - request is JSON NOT NULL with no default (MySQL JSON columns cannot carry
//     a literal default; the writer always supplies the re-validated request
//     body, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES).
//   - resource is VARCHAR(16) NOT NULL: the v11 create comment lists
//     vod/art/manga/website, but the column is plain varchar so the playfail
//     batch slice reuses it with resource=playfail (8 chars, fits) — no schema
//     change needed.
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 0: the create comment documents
//     0=queued 1=running 2=done 3=failed; the playfail.batch slice adds
//     status=4=partial in code without any migration change (the column width
//     already accommodates it). This is a v11 code-level fact, not a DDL change.
//   - created_at / updated_at are NOT NULL (the writer stamps both on submit),
//     finished_at / error_message / created_by are nullable.
//   - No soft-delete column (deleted_at/recycled_at): this is an append-only
//     task ledger whose rows persist for the progress/requeue lifecycle.
//
// # Reentrancy
//
// MySQL DDL is not transactional. The single Up statement is therefore
// reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply self-heals on a
// later Up re-run, matching versionledger.GormStore's crash-consistency
// strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package content_batch_task

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the content_batch_task table, mirroring the
// dedicated v11 migration 20261010090101_create_content_batch_task_table.php
// for exact cross-reference. Unlike the shared-migration tables (card/art/
// actor and friends, which must use continuation versions because several
// tables share one v11 migration file), content_batch_task owns a dedicated
// migration file, so the v11 timestamp is unique here and — at 2026-10-10 —
// sorts strictly after the currently wired head (update 20260925000104),
// leaving no backward gap-fill. The final serial number remains the
// integrator's to assign; the cross-reference to v11 is by table shape and
// migration name as well.
const Version = 20261010090101

// migrationName mirrors the v11 migration class name.
const migrationName = "create_content_batch_task_table"

// contentBatchTaskUp is the MySQL 8.4 DDL for content_batch_task, structurally
// identical to v11 20261010090101_create_content_batch_task_table.php:
//
//	PK id (unsigned bigint auto-increment)
//	resource varchar(16) not null
//	status tinyint unsigned not null default 0
//	request json not null (no default)
//	matched / processed / updated int unsigned not null default 0
//	cursor_id bigint unsigned not null default 0
//	error_message varchar(500) null
//	created_by int unsigned null
//	created_at / updated_at datetime not null
//	finished_at datetime null
//	KEY idx_resource_status (resource, status)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var contentBatchTaskUp = []string{
	`CREATE TABLE IF NOT EXISTS content_batch_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  resource VARCHAR(16) NOT NULL COMMENT 'vod/art/manga/website（playfail 复用本表）',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=queued 1=running 2=done 3=failed（playfail.batch 另用 4=partial）',
  request JSON NOT NULL COMMENT '原请求体（filter + 操作），执行时重新校验',
  matched INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '提交时命中行数',
  processed INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已处理行数',
  updated INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '实际改动行数',
  cursor_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已处理到的最大内容 id',
  error_message VARCHAR(500) NULL DEFAULT NULL COMMENT '失败原因',
  created_by INT UNSIGNED NULL DEFAULT NULL COMMENT '提交的管理员 id',
  created_at DATETIME NOT NULL COMMENT '创建时间',
  updated_at DATETIME NOT NULL COMMENT '最后更新时间',
  finished_at DATETIME NULL DEFAULT NULL COMMENT '结束时间（成功或失败）',
  PRIMARY KEY (id),
  KEY idx_resource_status (resource, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容按筛选批量任务（issue 796）'`,
}

// contentBatchTaskDown undoes the content_batch_task table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var contentBatchTaskDown = []string{
	`DROP TABLE IF EXISTS content_batch_task`,
}

// Migrations returns the D02 content_batch_task migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      contentBatchTaskUp,
			Down:    contentBatchTaskDown,
		},
	}
}
