// Package integrity_scan implements the D15 schema slice for the
// integrity_scan table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D15
// safety models (server/service/ops/safety IntegrityScan), whose GORM adapter
// reads and writes this table but deliberately does not create it.
//
// integrity_scan is the 「文件完整性异步扫描任务」 table: POST
// /admin/safety/integrity/scan (v11 Safety::integrityScan, trace V45964)
// registers one queued row and enqueues the integrity.scan queue
// (IntegrityScanService::Trigger), the worker asynchronously runs the state
// machine queued→running→done/failed (v11 app\common\job\Integrity\ScanJob),
// and GET /admin/safety/integrity (trace V46035) read-only returns the latest
// result. It is the same 「登记 + 异步执行 + 只读查询」 state-machine writing as
// db_backup_task / data_replace_task (status 0=queued 1=running 2=done
// 3=failed); the per-file difference rows live in the sibling table
// integrity_scan_result (task F01168), which this table does NOT create.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, ai_thread and ai_response_feedback — the F00 version ledger owns the
// full business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back,
// and would silently drift the table away from the v11 shape.
//
// The DDL mirrors the integrity_scan half of the v11 migration
// database/migrations/20260922000301_create_integrity_scan_tables.php (that
// single v11 file creates both integrity_scan and integrity_scan_result; this
// slice owns only integrity_scan — integrity_scan_result is the sibling task
// F01168). The v11 column facts preserved:
//
//   - PK id (unsigned bigint auto-increment).
//   - status tinyint unsigned not null default 0 — 0=queued 1=running 2=done
//     3=failed (matches safety.Status 0..3).
//   - requested_by int unsigned null — 发起扫描的管理员 ID -> admin.id（审计
//     用途，软引用，不加外键）.
//   - manifest_generated_at datetime null — 本次比对所用清单（对象存储
//     integrity/manifest.json）的生成时间，扫描真正执行后才填，登记时未知.
//   - include_vendor tinyint SIGNED not null default 0 — 本次比对的清单是否
//     包含 vendor/（跟随清单自身记录的取值，不由触发请求指定）. This is the
//     only signed tinyinteger in the table (v11 declared signed => true, unlike
//     status which is signed => false): it is emitted WITHOUT the unsigned
//     suffix, so a stored value is bounded to the signed tinyint range
//     (-128..127) — the v11 fidelity point asserted by the MySQL test.
//   - manifest_file_count / scanned_file_count / modified_count / missing_count
//     / extra_count int unsigned null — 只有扫描完成才填，登记/运行阶段为 NULL.
//   - error_message text null — 失败原因.
//   - created_at / started_at / finished_at datetime null.
//   - One non-unique index: idx_status (status). No unique key, no foreign key,
//     no deleted_at (hard delete, no soft delete).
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
package integrity_scan

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the integrity_scan table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104).
//
// The v11 file database/migrations/20260922000301_create_integrity_scan_tables.php
// creates BOTH integrity_scan and integrity_scan_result. This slice takes the
// v11-mirror version 20260922000301; the sibling integrity_scan_result slice
// (service/schema/integrity_scan_result, task F01168) takes the independent
// next value 20260922000302 — grouped with this slice in the ledger ordering
// (matching v11's own migration order where integrity_scan precedes
// integrity_scan_result). Cross-reference to v11 is by table shape and
// migration name, not by a one-to-one ledger version.
//
// NOTE: this v11-mirror version (20260922000301) sorts BELOW the head already
// wired into initialize.businessMigrations() (update 20260925000104), so the
// integrator must renumber this slice (and the sibling integrity_scan_result)
// to strictly-greater values when serial wiring.
const Version = 20260922000301

// migrationName identifies this migration in the ledger. It mirrors the
// integrity_scan half of the v11 migration
// 20260922000301_create_integrity_scan_tables.php.
const migrationName = "create_integrity_scan_table"

// integrityScanUp is the MySQL 8.4 DDL for integrity_scan, structurally
// identical to the v11 create (the integrity_scan half of 20260922000301). It
// is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run.
var integrityScanUp = []string{
	`CREATE TABLE IF NOT EXISTS integrity_scan (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务状态 0=queued 1=running 2=done 3=failed',
  requested_by INT UNSIGNED NULL DEFAULT NULL COMMENT '发起扫描的管理员 ID -> admin.id（审计用途，软引用，不加外键）',
  manifest_generated_at DATETIME NULL DEFAULT NULL COMMENT '本次比对所用清单（对象存储 integrity/manifest.json）的生成时间，扫描真正执行后才填，登记时未知',
  include_vendor TINYINT NOT NULL DEFAULT 0 COMMENT '本次比对的清单是否包含 vendor/（跟随清单自身记录的取值，不由触发请求指定）',
  manifest_file_count INT UNSIGNED NULL DEFAULT NULL COMMENT '清单里记录的文件总数',
  scanned_file_count INT UNSIGNED NULL DEFAULT NULL COMMENT '本次扫描实际在本地遍历到的文件总数',
  modified_count INT UNSIGNED NULL DEFAULT NULL COMMENT '哈希不一致的文件数',
  missing_count INT UNSIGNED NULL DEFAULT NULL COMMENT '清单有、本地文件不存在的数量',
  extra_count INT UNSIGNED NULL DEFAULT NULL COMMENT '本地存在、清单没有的数量',
  error_message TEXT NULL DEFAULT NULL COMMENT '失败原因',
  created_at DATETIME NULL DEFAULT NULL COMMENT '登记时间',
  started_at DATETIME NULL DEFAULT NULL COMMENT '开始处理时间',
  finished_at DATETIME NULL DEFAULT NULL COMMENT '结束时间（成功或失败）',
  PRIMARY KEY (id),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='文件完整性异步扫描任务（状态机）'`,
}

// integrityScanDown undoes the integrity_scan table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var integrityScanDown = []string{
	`DROP TABLE IF EXISTS integrity_scan`,
}

// Migrations returns the D15 integrity_scan migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      integrityScanUp,
			Down:    integrityScanDown,
		},
	}
}
