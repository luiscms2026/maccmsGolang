// Package chatmute implements the D11 social schema slice for the chat_mute
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service. It is the wiring
// bridge between the F00 version ledger and the D11 chatroom slice
// (server/service/social/chatroom, S1104), whose GORM Store (store.go
// chatMuteRow) reads and writes this table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay and the other per-table slices — the F00 version ledger
// owns the full business-table lifecycle (apply in ascending version order,
// record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// The table mirrors v11 database/migrations/20260917000001_create_chat_mute_table.php
// structurally, with the later 20260917000002_add_action_to_chat_mute_table.php
// `action` column merged into the single CREATE so it produces the final table
// shape directly (same merged-ALTER convention as vod/collect/themedisplay):
//
//   - id is the auto-increment bigint primary key (v11 biginteger identity);
//   - user_id is the muted member (unsigned int -> user.id, no room dimension —
//     v11 只做聊天室内禁言，不做全站封禁);
//   - action is the 10-char record type (mute=禁言 unmute=解除), default 'mute',
//     added by the 20260917000002 migration AFTER user_id;
//   - admin_id is the operator (unsigned int -> admin.id, default 0);
//   - minutes is the mute duration in minutes (0 for an unmute row);
//   - expires_at is the non-null mute expiry (== created_at for an unmute row);
//   - created_at is the nullable operation time.
//
// There are NO foreign keys (matching the repository-wide v11 style), NO
// unique key (the append-only timeline relies on the auto-increment id — the
// same user_id may appear on many rows), and NO soft-delete column: the ledger
// is append-only by construction (v11 阶段 17 口径「审计日志只追加，不提供任何
// 修改与单条删除接口」— unmute appends an action='unmute' row and never
// rewrites or deletes the earlier action='mute' row).
//
// Runtime authority is NOT this table: the Valkey TTL key (chatroom:mute:<user_id>)
// is what gates whether a member is currently muted (无状态铁律); chat_mute is
// only the queryable audit ledger and is never consulted at runtime, so a
// failed ledger write cannot break the actual mute enforcement.
//
// Indexes mirror v11 exactly: idx_user_time (user_id, created_at) serves the
// admin member-scoped listing of who was muted/unmuted when.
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
package chatmute

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the chat_mute table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104, themedisplay 20260925000105) and after the sibling
// chat_message slice (20260925000106, F01128). It does NOT mirror the v11
// Phinx numbers 20260917000001/00002 — those predate the already-applied head
// (a backward gap-fill) and the Go side uses a continuation version for
// ordering only. Cross-reference to v11 is by table shape and migration name,
// not by ledger version number (same convention as
// customschedule/themedisplay/chat_message).
//
// Sibling table slices (F01130 cj_content etc.) should follow strictly after
// this version. If sibling slices pick colliding versions, the integrator
// renumbers them to keep the strict ascending order without changing this DDL.
const Version = 20260925000107

// migrationName mirrors the v11 migration class name (CreateChatMuteTable),
// with the 20260917000002 action ALTER merged in.
const migrationName = "create_chat_mute_table"

// chatMuteUp is the MySQL 8.4 DDL for chat_mute, structurally identical to the
// v11 create migration plus the merged `action` column (v11
// 20260917000002_add_action_to_chat_mute_table.php, added AFTER user_id). It
// is a single reentrant statement (CREATE TABLE IF NOT EXISTS), so a crash
// mid-apply can be self-healed by a later Up re-run. Column order, types,
// widths, nullability, defaults, primary key, indexes and comments mirror v11
// exactly.
var chatMuteUp = []string{
	`CREATE TABLE IF NOT EXISTS chat_mute (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '记录 ID',
  user_id INT UNSIGNED NOT NULL COMMENT '被禁言会员 ID -> user.id',
  action VARCHAR(10) NOT NULL DEFAULT 'mute' COMMENT '记录类型 mute=禁言 unmute=解除',
  admin_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '操作管理员 ID -> admin.id',
  minutes INT UNSIGNED NOT NULL COMMENT '本次禁言时长（分钟）',
  expires_at DATETIME NOT NULL COMMENT '本次禁言到期时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '操作时间',
  PRIMARY KEY (id),
  KEY idx_user_time (user_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='聊天室禁言记录（判断是否生效走 Valkey TTL，本表只是可查台账）'`,
}

// chatMuteDown undoes the chat_mute table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var chatMuteDown = []string{
	`DROP TABLE IF EXISTS chat_mute`,
}

// Migrations returns the D11 chat_mute migration in ascending version order.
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
			Up:      chatMuteUp,
			Down:    chatMuteDown,
		},
	}
}
