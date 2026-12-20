// Package image_sync_failure implements the D16/D10 schema slice for the
// image_sync_failure table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// image_sync_failure is the 「图片同步（本地化）失败台账」 written by the image
// fetch pipeline (server/service/collect/imagefetch ImageSyncFailureRecorder /
// FailureStore — the Go counterpart of v11 ImageSyncFailureRecorder) and read by
// the admin `pic=sync_failed` filter (server/service/vod/query) and the bulk
// `image.localize` tool (server/service/jobs/annextool). Those consumers bind
// against the (mid, rid, field) key of this table but deliberately do not create
// it: the F00 version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, annex and the sibling wave-13 table-DDL slices — the F00 version ledger
// owns the full business-table lifecycle (apply in ascending version order,
// record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// The DDL mirrors v11 database/migrations/20260923000301_create_image_sync_failure_table.php
// exactly (no subsequent ALTER exists — that single migration produces the final
// v11 shape):
//
//   - PK id (unsigned bigint auto-increment).
//   - mid tinyint unsigned not null — content module, AnnexMid value space
//     (vod/art/topic/actor/role/website/manga; Go: jobs/annex Mid*).
//   - rid int unsigned not null — content record id (meaning follows mid).
//   - field varchar(20) not null, default empty string — 'pic' (cover field)
//     or 'content' (in-body embedded images).
//   - url varchar(1024) not null, default empty string — the failing remote URL
//     (for content there may be several candidates; only the most recent
//     failure is kept).
//   - reason varchar(20) not null, default empty string — one fixed classification word
//     (blocked/network/too_large/invalid_image/unknown, see imagefetch/errors.go),
//     never the raw exception message (which can carry the remote URL + query
//     string and would leak credentials when echoed by a list/detail API).
//   - attempts int unsigned not null default 1 — cumulative failures; a repeat
//     failure for the same (mid, rid, field) increments via
//     INSERT ... ON DUPLICATE KEY UPDATE attempts = attempts + 1.
//   - failed_at datetime null — most recent failure time.
//   - UNIQUE KEY uk_mid_rid_field (mid, rid, field): one row per (record,
//     field) — the ledger is 「当前失败态」 (current failure state, for the
//     sync-failed filter / retry), NOT a per-failure audit trail (audit is
//     covered by admin_audit / system logs).
//
// No foreign key (mid/rid are soft references spanning multiple content tables,
// same as the sibling annex/collect slices). No soft-delete column — a success
// deletes the row (ClearFailure), never recycles it.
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
package image_sync_failure

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the image_sync_failure table, mirroring the
// v11 migration 20260923000301_create_image_sync_failure_table.php for
// cross-reference (no renumber — the v11 file is a single create with no ALTER,
// so the ledger version is the v11 Phinx number, same convention as the sibling
// access_log / alert_event / actor / ai_thread / alert_rule slices). It must be
// unique within the integrator's serial migration ordering; because it predates
// some already-wired head versions (update 20260925000104), the integrator
// renumbers it at serial-wiring time if needed, without changing this DDL (same
// as the annex slice's "if a sibling picks a colliding version, the integrator
// renumbers it" note).
const Version = 20260923000301

// migrationName mirrors the v11 migration class name CreateImageSyncFailureTable.
const migrationName = "create_image_sync_failure_table"

// imageSyncFailureUp is the MySQL 8.4 DDL for image_sync_failure, structurally
// identical to v11 database/migrations/20260923000301_create_image_sync_failure_table.php:
//
//	PK id (unsigned bigint auto-increment)
//	mid tinyint unsigned not null
//	rid int unsigned not null
//	field varchar(20) not null default ''
//	url varchar(1024) not null default ''
//	reason varchar(20) not null default ''
//	attempts int unsigned not null default 1
//	failed_at datetime null
//	UNIQUE KEY uk_mid_rid_field (mid, rid, field)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var imageSyncFailureUp = []string{
	`CREATE TABLE IF NOT EXISTS image_sync_failure (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '记录 ID',
  mid TINYINT UNSIGNED NOT NULL COMMENT '内容模块 -> AnnexMid（vod/art/topic/actor/role/website/manga 同一取值空间）',
  rid INT UNSIGNED NOT NULL COMMENT '内容记录 ID（含义随 mid，对应模块主表的 id）',
  field VARCHAR(20) NOT NULL DEFAULT '' COMMENT '失败字段：pic=封面字段 content=正文内嵌图片',
  url VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '失败时的远程地址（content 字段可能有多个候选，仅记最近一次失败的那个）',
  reason VARCHAR(20) NOT NULL DEFAULT '' COMMENT '失败归类词 -> ImageSyncFailureReason，不存原始异常文本',
  attempts INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '累计失败次数（同一 mid+rid+field 重复失败时 +1）',
  failed_at DATETIME NULL DEFAULT NULL COMMENT '最近一次失败时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_mid_rid_field (mid, rid, field)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='图片同步失败台账（当前失败态，非历史流水）'`,
}

// imageSyncFailureDown undoes the image_sync_failure table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var imageSyncFailureDown = []string{
	`DROP TABLE IF EXISTS image_sync_failure`,
}

// Migrations returns the image_sync_failure migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by explicit
// DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      imageSyncFailureUp,
			Down:    imageSyncFailureDown,
		},
	}
}
