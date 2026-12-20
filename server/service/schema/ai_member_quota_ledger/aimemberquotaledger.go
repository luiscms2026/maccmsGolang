// Package aimemberquotaledger implements the D14 schema slice for the
// ai_member_quota_ledger table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D14
// member-AI-quota ledger model (server/service/ai/quota), whose GORM adapter
// inserts and refunds rows in this table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay, sign and accessanomaly — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape. The table is
// therefore created here by explicit DDL, structurally identical to v11
// database/migrations/20261015117701_create_ai_member_quota_tables.php (the
// ai_member_quota_ledger half — that v11 migration also creates
// ai_member_quota_usage, which is owned by the sibling F01110 slice).
//
// v11 facts preserved (domains/14-ai.md §B, migration 20261015117701,
// AiMemberQuotaService.php charge()/refund()):
//
//   - id is BIGINT UNSIGNED auto-increment (the ledger is append-heavy: one row
//     per charge, and refunds reuse the same row, so the narrower INT used by
//     the per-day usage table would be insufficient for a high-volume site).
//   - user_id / day / purpose / amount are NOT NULL. day is the Ymd integer of
//     the charge's natural day (site process timezone Asia/Shanghai); refund
//     adds the amount back to that same day's ai_member_quota_usage row.
//   - ref_type (VARCHAR 32) / ref_id (VARCHAR 64) are NULL DEFAULT NULL — the
//     caller-defined association object; v11 writes them only when the caller
//     passes them (charge() maps null to null).
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 1 encodes 1=已扣(charged)
//     2=已退(refunded); refund is a conditional update
//     `UPDATE ... SET status=2, refunded_at=? WHERE id=? AND status=1`, so a
//     repeated refund affects 0 rows and never adds the amount back twice.
//   - created_at / refunded_at are DATETIME NULL DEFAULT NULL; refunded_at is
//     only set on a successful refund.
//   - KEY idx_user_created (user_id, created_at) serves the per-member ledger
//     listing (charge time descending); KEY idx_ref (ref_type, ref_id) serves
//     the association-object lookup (e.g. "was this task's spend already
//     refunded").
//   - No foreign keys (same style as the repository's existing business tables)
//     and no soft-delete column (14-ai.md:36 — 硬删除 + 条件更新幂等, no
//     deleted_at; the ledger rows are only ever status-flipped, never soft
//     deleted).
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
package aimemberquotaledger

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ai_member_quota_ledger table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104) and after the themedisplay (20260925000105) and
// access_anomaly (20260925000106) slices already reserved in-tree by sibling
// wave-13 table tasks. It does NOT mirror the v11 migration number
// 20261015117701 — that timestamp is a ThinkPHP migration id, not the Go
// ledger's YYYYMMDD+NNNNNN scheme; cross-reference to v11 is by table shape and
// migration name, not by ledger version number. The integrator owns the final
// serial numbering and may re-order this slice among the wave-13 table
// migrations without changing its DDL.
const Version = 20260925000107

// migrationName mirrors the v11 migration class name (the ledger half of
// CreateAiMemberQuotaTables).
const migrationName = "create_ai_member_quota_ledger_table"

// aiMemberQuotaLedgerUp is the MySQL 8.4 DDL for ai_member_quota_ledger,
// structurally identical to v11
// database/migrations/20261015117701_create_ai_member_quota_tables.php (the
// ledger half). It is a single reentrant statement (CREATE TABLE IF NOT
// EXISTS), so a crash mid-apply can be self-healed by a later Up re-run.
var aiMemberQuotaLedgerUp = []string{
	`CREATE TABLE IF NOT EXISTS ai_member_quota_ledger (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '流水 ID',
  user_id INT UNSIGNED NOT NULL COMMENT '会员 ID',
  day INT UNSIGNED NOT NULL COMMENT '扣减所属自然日 Ymd（退还时加回这一天）',
  purpose VARCHAR(32) NOT NULL COMMENT '用途：ai_search_smart / ai_image / ai_playlist …',
  amount INT UNSIGNED NOT NULL COMMENT '扣减数量',
  ref_type VARCHAR(32) NULL DEFAULT NULL COMMENT '关联对象类型（调用方自定）',
  ref_id VARCHAR(64) NULL DEFAULT NULL COMMENT '关联对象 ID（调用方自定）',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1=已扣 2=已退',
  created_at DATETIME NULL DEFAULT NULL COMMENT '扣减时间',
  refunded_at DATETIME NULL DEFAULT NULL COMMENT '退还时间',
  PRIMARY KEY (id),
  KEY idx_user_created (user_id, created_at),
  KEY idx_ref (ref_type, ref_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='会员 AI 用量扣减流水'`,
}

// aiMemberQuotaLedgerDown undoes the ai_member_quota_ledger table. It is
// reversible (versionledger RollbackLast can remove the head version and this
// table).
var aiMemberQuotaLedgerDown = []string{
	`DROP TABLE IF EXISTS ai_member_quota_ledger`,
}

// Migrations returns the D14 ai_member_quota_ledger migration in ascending
// version order. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      aiMemberQuotaLedgerUp,
			Down:    aiMemberQuotaLedgerDown,
		},
	}
}
