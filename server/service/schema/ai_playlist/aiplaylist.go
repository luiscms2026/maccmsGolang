// Package aiplaylist implements the D14 schema slice for the ai_playlist
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service. It is the wiring
// bridge between the F00 version ledger and the D14 member AI playlist-generation
// model, whose request-side (server/service/ai/playlistcreate) and worker-side
// (server/service/ai/playlist) slices read and write this table but
// deliberately do not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// themedisplay, sign, accessanomaly, aimemberimage, aimemberquotaledger and
// aimemberquotausage — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The table mirrors v11 database/migrations/20261016118001_create_ai_playlist_table.php
// (issue #1180, app/common/service/ai/MemberPlaylistService.php): the task
// body lives in the generic ai_task table (task_kind = member_playlist); this
// table only records ownership, the charge ledger row, the input parameters,
// the stage and the cancellation — task_id is ai_task.id (the PRIMARY KEY, not
// an auto-increment surrogate id), user_id is the member (used for "only see
// my own" and the per-member active-count), ledger_id is
// ai_member_quota_ledger.id (0 when the quota switch is off), mode is
// text / image, theme is the generation theme (empty string default), annex_id
// is the uploaded image's annex.id in image mode (0 otherwise), type_ids is a
// JSON array of the category scope ('[]' default), item_count is the playlist
// size (12 default), stage walks the understand → recall → rank → write
// machine, canceled_at is stamped by Cancel (NULL until canceled), and
// created_at is the creation time. There are NO foreign keys (matching the
// repository-wide v11 style) and NO soft-delete column (v11 hard-deletes; the
// playlist row is only ever stage-advanced or canceled, never soft deleted).
//
// Net shape: task_id BIGINT UNSIGNED PRIMARY KEY; user_id INT UNSIGNED;
// ledger_id BIGINT UNSIGNED NOT NULL DEFAULT 0; mode VARCHAR(10) NOT NULL
// DEFAULT 'text'; theme VARCHAR(200) NOT NULL DEFAULT ''; annex_id BIGINT
// UNSIGNED NOT NULL DEFAULT 0; type_ids VARCHAR(255) NOT NULL DEFAULT '[]';
// item_count INT UNSIGNED NOT NULL DEFAULT 12; stage VARCHAR(20) NULL;
// canceled_at DATETIME NULL; created_at DATETIME NULL; KEY idx_user_task
// (user_id, task_id). The idx_user_task index serves the per-member
// queued/running count (playlistcreate ActiveCount) and the "only see my own"
// Show/Cancel lookups (playlist FindOwned).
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
package aiplaylist

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the ai_playlist table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104) and after the themedisplay (20260925000105), access_anomaly
// (20260925000106), ai_member_quota_ledger (20260925000107) and
// ai_member_quota_usage (20260925000108) slices already reserved in-tree by
// sibling wave-13 table tasks. It does NOT mirror the v11 migration number
// 20261016118001 — that timestamp is a ThinkPHP migration id, not the Go
// ledger's YYYYMMDD+NNNNNN scheme; cross-reference to v11 is by table shape and
// migration name, not by ledger version number. The integrator owns the final
// serial numbering and may re-order this slice among the wave-13 table
// migrations without changing its DDL.
const Version = 20260925000109

// migrationName mirrors the v11 migration class name.
const migrationName = "create_ai_playlist_table"

// aiPlaylistUp is the MySQL 8.4 DDL for ai_playlist, structurally identical to
// v11 database/migrations/20261016118001_create_ai_playlist_table.php. It is a
// single reentrant statement (CREATE TABLE IF NOT EXISTS), so a crash mid-apply
// can be self-healed by a later Up re-run. Column order, types, nullability,
// defaults, primary key, index and comments mirror v11 exactly.
var aiPlaylistUp = []string{
	`CREATE TABLE IF NOT EXISTS ai_playlist (
  task_id BIGINT UNSIGNED NOT NULL COMMENT 'ai_task.id',
  user_id INT UNSIGNED NOT NULL COMMENT '会员 ID',
  ledger_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT 'ai_member_quota_ledger.id，额度关闭时 0',
  mode VARCHAR(10) NOT NULL DEFAULT 'text' COMMENT 'text / image',
  theme VARCHAR(200) NOT NULL DEFAULT '' COMMENT '主题',
  annex_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '图片模式的上传图 annex.id',
  type_ids VARCHAR(255) NOT NULL DEFAULT '[]' COMMENT '分类范围（JSON 数组）',
  item_count INT UNSIGNED NOT NULL DEFAULT 12 COMMENT '片单条数',
  stage VARCHAR(20) NULL DEFAULT NULL COMMENT 'understand / recall / rank / write',
  canceled_at DATETIME NULL DEFAULT NULL COMMENT '取消时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  PRIMARY KEY (task_id),
  KEY idx_user_task (user_id, task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='AI 片单生成任务'`,
}

// aiPlaylistDown undoes the ai_playlist table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var aiPlaylistDown = []string{
	`DROP TABLE IF EXISTS ai_playlist`,
}

// Migrations returns the D14 ai_playlist migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate. This slice does not wire itself into
// initialize.businessMigrations.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      aiPlaylistUp,
			Down:    aiPlaylistDown,
		},
	}
}
