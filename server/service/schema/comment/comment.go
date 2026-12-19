// Package comment implements the D11 social schema slice for the comment
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service. It is the wiring
// bridge between the F00 version ledger and the D11 comment slice
// (server/service/social/comment), whose Repository interface is implemented
// by the integrator's GORM adapter against this table (and deliberately does
// not create it).
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay, chatmessage and the other per-table slices — the F00
// version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has
// no version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// The table mirrors v11 database/migrations/20260910000011_create_social_tables.php
// (the comment block) structurally: id is the auto-increment bigint primary
// key; mid is the tinyint module id (1=vod 2=art 3=topic 8=actor 9=role
// 11=website 12=manga); rid is the unsigned-int content id within mid; pid is
// the bigint parent comment id (0 = top-level, >0 = reply); user_id is the
// unsigned-int member id (0 = guest); status is the two-state moderation flag
// (0 = 待审/屏蔽, 1 = 正常 — v11 deliberately reuses one column for both
// "pending review" and "blocked", the two states are indistinguishable on the
// row); name is the 60-char display-name snapshot; ip is the 45-char source
// address; content is the 1000-char body; up/down/reply_count/report are the
// mediumint denormalized counters (reply_count is maintained async by
// CounterBuffer, not in-request); created_at is the nullable publish time.
// There are NO foreign keys (matching the repository-wide v11 style) and NO
// soft-delete column (the domain recycles via the real status column, not a
// synthetic tombstone — 01-boundaries 第 2 条).
//
// Indexes mirror v11 exactly: idx_obj_time (mid, rid, status, created_at)
// serves the public list (top-level by target, newest first); idx_pid (pid)
// serves the one-batch child reply pull; idx_user_time (user_id, created_at)
// serves admin member-scoped listing. The comment table carries no unique key
// — v11 relies on the auto-increment id for deduplication, not a business
// unique constraint (the same identity may post many comments to one target).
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
package comment

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the comment table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104, themedisplay 20260925000105) and after the sibling social
// slices already developed (chatmessage 20260925000106, chat_mute
// 20260925000107). It does NOT mirror the v11 Phinx number 20260910000011 —
// that migration creates six social tables
// (comment/gbook/danmaku/chat_message/dynamic/share_log) in one file, so its
// number cannot be a unique per-table ledger version, and it also predates the
// already-applied head (a backward gap-fill); the Go side uses a continuation
// version for ordering only. Cross-reference to v11 is by table shape and
// migration name, not by ledger version number (same convention as
// customschedule/themedisplay/chatmessage).
//
// The sibling comment-domain slices (gbook/danmaku/dynamic/share_log) should
// follow strictly after this version. If sibling slices pick colliding
// versions, the integrator renumbers them to keep the strict ascending order
// without changing this DDL.
const Version = 20260925000108

// migrationName mirrors the v11 migration class name (CreateSocialTables),
// narrowed to this slice's single table.
const migrationName = "create_comment_table"

// commentUp is the MySQL 8.4 DDL for comment, structurally identical to the
// v11 create migration's comment block. It is a single reentrant statement
// (CREATE TABLE IF NOT EXISTS), so a crash mid-apply can be self-healed by a
// later Up re-run. Column order, types, widths, nullability, defaults, primary
// key, indexes and comments mirror v11 exactly.
var commentUp = []string{
	`CREATE TABLE IF NOT EXISTS comment (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '评论 ID',
  mid TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '模块 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga',
  rid INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '内容 ID（含义随 mid）',
  pid BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '父评论',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=待审/屏蔽 1=正常',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '游客昵称快照',
  ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '来源 IP（IPv4/IPv6）',
  content VARCHAR(1000) NOT NULL DEFAULT '' COMMENT '评论正文',
  up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '点赞数',
  down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '点踩数',
  reply_count MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '子回复数',
  report MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '被举报次数',
  created_at DATETIME NULL DEFAULT NULL COMMENT '发表时间',
  PRIMARY KEY (id),
  KEY idx_obj_time (mid, rid, status, created_at),
  KEY idx_pid (pid),
  KEY idx_user_time (user_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='评论'`,
}

// commentDown undoes the comment table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var commentDown = []string{
	`DROP TABLE IF EXISTS comment`,
}

// Migrations returns the D11 comment migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      commentUp,
			Down:    commentDown,
		},
	}
}
