// Package integrity_scan_result implements the D15 schema slice for the
// integrity_scan_result table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D15
// safety models (server/service/ops/safety IntegrityResult), whose GORM
// adapter reads and writes this table but deliberately does not create it.
//
// integrity_scan_result is the 「文件完整性扫描差异行」 table written by the D15
// integrity scanner worker (v11 `app\common\job\Integrity\ScanJob` / the Go
// counterpart of IntegrityScanService::complete) and read by the read-only
// admin endpoint GET /admin/safety/integrity (v11 Safety::integrity,
// trace V46035). It records only difference rows — one of modified / missing /
// extra — and never writes a row for a file whose hash matched, so the table
// stays sparse (thousands of "一致" files cost no storage). This mirrors the
// v11 rationale documented in the migration class header.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, ai_thread and ai_response_feedback — the F00 version ledger owns the
// full business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back,
// and would silently drift the table away from the v11 shape.
//
// The DDL mirrors the integrity_scan_result half of the v11 migration
// database/migrations/20260922000301_create_integrity_scan_tables.php (that
// single v11 file creates both integrity_scan and integrity_scan_result; this
// slice owns only integrity_scan_result — integrity_scan is the sibling task
// F01167). The v11 column facts preserved:
//
//   - PK id (unsigned bigint auto-increment).
//   - scan_id bigint unsigned not null — 所属任务 -> integrity_scan.id
//     (soft reference only; no foreign key, consistent with the sibling task
//     tables db_backup_task / data_replace_task).
//   - category tinyint unsigned not null — 0=modified（哈希不一致）/
//     1=missing（清单有本地无）/ 2=extra（本地有清单无）.
//   - path varchar(500) not null, empty-string default — 相对仓库根路径，
//     非 secret.
//   - expected_sha256 varchar(64) null — category=extra 时为 NULL（清单记录
//     的哈希）.
//   - actual_sha256 varchar(64) null — category=missing 时为 NULL（本地实测
//     的哈希）.
//   - created_at datetime null — 写入时间.
//   - Secondary indexes: idx_scan (scan_id) and idx_scan_category
//     (scan_id, category) — both non-unique.
//   - No deleted_at (hard delete, no soft delete); no foreign keys.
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
package integrity_scan_result

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the integrity_scan_result table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104).
//
// The v11 file database/migrations/20260922000301_create_integrity_scan_tables.php
// creates BOTH integrity_scan and integrity_scan_result. The sibling
// integrity_scan slice (service/schema/integrity_scan, task F01167) takes the
// v11-mirror version 20260922000301, so this slice takes the independent next
// value 20260922000302 — grouped with the sibling in the ledger ordering
// (matching v11's own migration order where integrity_scan precedes
// integrity_scan_result). Cross-reference to v11 is by table shape and
// migration name, not by a one-to-one ledger version.
//
// NOTE: this v11-mirror version (20260922000302) sorts BELOW the head already
// wired into initialize.businessMigrations() (update 20260925000104), so the
// integrator must renumber this slice (and the sibling integrity_scan) to
// strictly-greater values when serial wiring — the same convention as
// service/schema/image_sync_failure.
const Version = 20260922000302

// migrationName identifies this migration in the ledger. It mirrors the
// integrity_scan_result half of the v11 migration
// 20260922000301_create_integrity_scan_tables.php.
const migrationName = "create_integrity_scan_result_table"

// integrityScanResultUp is the MySQL 8.4 DDL for integrity_scan_result,
// structurally identical to the v11 create (the integrity_scan_result half of
// 20260922000301). It is a single reentrant statement (CREATE TABLE IF NOT
// EXISTS) so a crash mid-apply can be self-healed by a later Up re-run.
var integrityScanResultUp = []string{
	`CREATE TABLE IF NOT EXISTS integrity_scan_result (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '差异行 ID',
  scan_id BIGINT UNSIGNED NOT NULL COMMENT '所属任务 -> integrity_scan.id',
  category TINYINT UNSIGNED NOT NULL COMMENT '差异类别 0=modified（哈希不一致） 1=missing（清单有本地无） 2=extra（本地有清单无）',
  path VARCHAR(500) NOT NULL DEFAULT '' COMMENT '相对仓库根路径（如 app/BaseController.php），非 secret',
  expected_sha256 VARCHAR(64) NULL DEFAULT NULL COMMENT '清单记录的哈希；category=extra 时为 NULL',
  actual_sha256 VARCHAR(64) NULL DEFAULT NULL COMMENT '本地实测的哈希；category=missing 时为 NULL',
  created_at DATETIME NULL DEFAULT NULL COMMENT '写入时间',
  PRIMARY KEY (id),
  KEY idx_scan (scan_id),
  KEY idx_scan_category (scan_id, category)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='文件完整性扫描差异行（只记 modified/missing/extra，一致文件不落行）'`,
}

// integrityScanResultDown undoes the integrity_scan_result table. It is
// reversible (versionledger RollbackLast can remove the head version and this
// table).
var integrityScanResultDown = []string{
	`DROP TABLE IF EXISTS integrity_scan_result`,
}

// Migrations returns the D15 integrity_scan_result migration in ascending
// version order. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      integrityScanResultUp,
			Down:    integrityScanResultDown,
		},
	}
}
