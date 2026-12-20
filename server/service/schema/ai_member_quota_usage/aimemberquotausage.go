// Package aimemberquotausage implements the D14 schema slice for the
// ai_member_quota_usage table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D14
// member-AI-quota model (server/service/ai/quota), whose GORM adapter runs the
// guarded conditional-update charge/refund on this table but deliberately does
// not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay, sign, accessanomaly and aimemberquotaledger — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape. The
// table is therefore created here by explicit DDL, structurally identical to v11
// database/migrations/20261015117701_create_ai_member_quota_tables.php (the
// ai_member_quota_usage half — that v11 migration also creates
// ai_member_quota_ledger, which is owned by the sibling F01109 slice).
//
// v11 facts preserved (domains/14-ai.md §B, migration 20261015117701,
// AiMemberQuotaService.php charge()/refund()):
//
//   - the composite PRIMARY KEY is (user_id, day): exactly one row per member
//     per natural day (site timezone Asia/Shanghai, day = Ymd integer). There
//     is no surrogate id column and no AUTO_INCREMENT — the day row is located
//     by its identity, and a fresh day simply has no row until EnsureUsageRow's
//     INSERT IGNORE creates it (used defaults to 0).
//   - user_id / day are INT UNSIGNED NOT NULL (v11 `integer` + `signed => false`),
//     matching user.id's INT UNSIGNED width; used is INT UNSIGNED NOT NULL
//     DEFAULT 0, the running total of that day's spend.
//   - updated_at is DATETIME NULL DEFAULT NULL — the last charge/refund touch.
//   - deduction is a single guarded conditional UPDATE
//     `UPDATE ... SET used = used + n, updated_at = ? WHERE user_id = ? AND
//     day = ? AND used + n <= limit`, whose matched-row count is the concurrency
//     mutex (InnoDB row lock serializes racing charges so the cap can never
//     overshoot; 0 matched rows → 429 ai_member_quota_exceeded). A refund adds
//     the amount back with `used = CASE WHEN used >= ? THEN used - ? ELSE 0 END`
//     so it can never go below 0.
//   - no foreign keys (same style as the repository's existing business tables)
//     and no soft-delete column (14-ai.md:36 — 硬删除 + 条件更新幂等; the usage
//     row is only ever conditionally incremented/decremented, never soft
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
package aimemberquotausage

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ai_member_quota_usage table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104) and after the themedisplay (20260925000105),
// access_anomaly (20260925000106) and ai_member_quota_ledger (20260925000107)
// slices already reserved in-tree by sibling wave-13 table tasks. It does NOT
// mirror the v11 migration number 20261015117701 — that timestamp is a ThinkPHP
// migration id, not the Go ledger's YYYYMMDD+NNNNNN scheme; cross-reference to
// v11 is by table shape and migration name, not by ledger version number. The
// integrator owns the final serial numbering and may re-order this slice among
// the wave-13 table migrations without changing its DDL.
const Version = 20260925000108

// migrationName mirrors the v11 migration class name (the usage half of
// CreateAiMemberQuotaTables).
const migrationName = "create_ai_member_quota_usage_table"

// aiMemberQuotaUsageUp is the MySQL 8.4 DDL for ai_member_quota_usage,
// structurally identical to v11
// database/migrations/20261015117701_create_ai_member_quota_tables.php (the
// usage half). It is a single reentrant statement (CREATE TABLE IF NOT
// EXISTS), so a crash mid-apply can be self-healed by a later Up re-run.
var aiMemberQuotaUsageUp = []string{
	`CREATE TABLE IF NOT EXISTS ai_member_quota_usage (
  user_id INT UNSIGNED NOT NULL COMMENT '会员 ID',
  day INT UNSIGNED NOT NULL COMMENT '站点时区自然日 Ymd',
  used INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当日已用量',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后一次扣减/退还时间',
  PRIMARY KEY (user_id, day)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='会员 AI 每日用量'`,
}

// aiMemberQuotaUsageDown undoes the ai_member_quota_usage table. It is
// reversible (versionledger RollbackLast can remove the head version and this
// table).
var aiMemberQuotaUsageDown = []string{
	`DROP TABLE IF EXISTS ai_member_quota_usage`,
}

// Migrations returns the D14 ai_member_quota_usage migration in ascending
// version order. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      aiMemberQuotaUsageUp,
			Down:    aiMemberQuotaUsageDown,
		},
	}
}
