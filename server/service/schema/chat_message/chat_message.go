// Package chatmessage implements the D11 social schema slice for the
// chat_message table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D11
// chatroom slice (server/service/social/chatroom, S1104), whose GORM Store
// (store.go chatMessageRow) reads and writes this table but deliberately does
// not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay and the other per-table slices — the F00 version ledger
// owns the full business-table lifecycle (apply in ascending version order,
// record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// The table mirrors v11 database/migrations/20260910000011_create_social_tables.php
// (the chat_message block) structurally: id is the auto-increment bigint
// primary key; vod_id/user_id are unsigned ints (room = vod, user = member,
// 0 = guest); user_name is a 30-char display-name snapshot; content is the
// 500-char message body; ip is the 45-char source address; status is the
// two-state moderation flag (0 = blocked, 1 = normal — v11 无提交前审核，发出即
// status=1); report is the mediumint report counter; created_at is the nullable
// send time. There are NO foreign keys (matching the repository-wide v11 style)
// and NO soft-delete column (the domain recycles via the real status column,
// not a synthetic tombstone — 01-boundaries 第 2 条).
//
// Indexes mirror v11 exactly: idx_room_id (vod_id, id) serves the per-room
// after_id incremental pull (ListAfter) and the newest-N first load
// (ListLatest); idx_user_time (user_id, created_at) serves admin member-scoped
// listing. The chat_message table carries no unique key — v11 relies on the
// auto-increment id for deduplication, not a business unique constraint.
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
package chatmessage

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the chat_message table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104, themedisplay 20260925000105). It does NOT mirror the v11
// Phinx number 20260910000011 — that migration creates six social tables
// (comment/gbook/danmaku/chat_message/dynamic/share_log) in one file, so its
// number cannot be a unique per-table ledger version, and it also predates the
// already-applied head (a backward gap-fill); the Go side uses a continuation
// version for ordering only. Cross-reference to v11 is by table shape and
// migration name, not by ledger version number (same convention as
// customschedule/themedisplay/aimemberimage).
//
// The sibling chat_mute slice (F01129) should follow strictly after this
// version. If sibling slices pick colliding versions, the integrator renumbers
// them to keep the strict ascending order without changing this DDL.
const Version = 20260925000106

// migrationName mirrors the v11 migration class name (CreateSocialTables),
// narrowed to this slice's single table.
const migrationName = "create_chat_message_table"

// chatMessageUp is the MySQL 8.4 DDL for chat_message, structurally identical
// to the v11 create migration's chat_message block. It is a single reentrant
// statement (CREATE TABLE IF NOT EXISTS), so a crash mid-apply can be
// self-healed by a later Up re-run. Column order, types, widths, nullability,
// defaults, primary key, indexes and comments mirror v11 exactly.
var chatMessageUp = []string{
	`CREATE TABLE IF NOT EXISTS chat_message (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '消息 ID',
  vod_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '房间=影片',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID，0=游客',
  user_name VARCHAR(30) NOT NULL DEFAULT '' COMMENT '昵称快照',
  content VARCHAR(500) NOT NULL DEFAULT '' COMMENT '消息正文',
  ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '来源 IP（IPv4/IPv6）',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=屏蔽 1=正常',
  report MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '被举报次数',
  created_at DATETIME NULL DEFAULT NULL COMMENT '发送时间',
  PRIMARY KEY (id),
  KEY idx_room_id (vod_id, id),
  KEY idx_user_time (user_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='聊天室消息（v10 mac_chatroom；实时扇出改 SSE + Redis Pub/Sub）'`,
}

// chatMessageDown undoes the chat_message table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var chatMessageDown = []string{
	`DROP TABLE IF EXISTS chat_message`,
}

// Migrations returns the D11 chat_message migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate. This slice does not wire itself
// into initialize.businessMigrations.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      chatMessageUp,
			Down:    chatMessageDown,
		},
	}
}
