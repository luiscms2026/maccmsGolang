// Package gbook implements the D11 social schema slice for the `gbook` table
// (留言板): an explicit, versioned DDL migration (NOT GORM AutoMigrate)
// consumed by the shared server/service/schema/versionledger service. It is the
// wiring bridge between the F00 version ledger and the D11 gbook slice
// (server/service/social/gbook), whose Store interface is implemented by the
// integrator's GORM adapter against this table (and deliberately does not
// create it).
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay and the sibling social slices (comment/danmaku/
// chat_message/dynamic) — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors v11 database/migrations/20260910000011_create_social_tables.php
// (the gbook block) structurally, with the one later ALTER merged into the
// CREATE so the single statement produces the final table shape:
//
//   - database/migrations/20260927000101_add_report_to_gbook.php adds the
//     `report` MEDIUMINT UNSIGNED column (positioned `after` content). It is
//     baked in here so the create statement already carries the final columns
//     — the v11 report column mirrors comment/danmaku/chat_message's single-
//     field increment-only report counter (AdditiveCounterFlusher reuse; the
//     v10 Gbook::report bug that incremented `gbook_up` is intentionally NOT
//     reproduced).
//
// v11 facts preserved (domains/11-social.md §B):
//
//   - id is the auto-increment bigint primary key (identity=true).
//   - rid is unsigned int (the board partition); user_id is unsigned int
//     (0 = guest); status is the two-state moderation flag (0 = 待审/屏蔽,
//     1 = 正常 — v11 deliberately reuses one column for both states).
//   - name VARCHAR(60) / ip VARCHAR(45) / content VARCHAR(1000) /
//     reply VARCHAR(1000); report is unsigned mediumint (0 default).
//   - replied_at and created_at are nullable datetimes.
//   - Indexes: idx_rid_time (rid, status, created_at) serves the public list
//     (by partition, normal rows first, newest first) and idx_user (user_id)
//     serves member-scoped listing. NO unique key (the same identity may post
//     many messages; dedup relies on the auto-increment id only), NO foreign
//     keys, NO soft-delete column (the domain recycles via the real status
//     column, not a synthetic tombstone — 01-boundaries 第 2 条).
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
package gbook

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the gbook table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104) and after the sibling social slices already developed
// (chat_message 20260925000106, chat_mute 20260925000107, comment
// 20260925000108, danmaku 20260926000101, dynamic 20260926000102). It does
// NOT mirror the v11 Phinx number 20260910000011 — that migration creates six
// social tables (comment/gbook/danmaku/chat_message/dynamic/share_log) in one
// file, so its number cannot be a unique per-table ledger version, and it also
// predates the already-applied head (a backward gap-fill); the Go side uses a
// continuation version for ordering only (same convention as comment/danmaku/
// dynamic). Cross-reference to v11 is by table shape and migration name, not
// by ledger version number.
//
// If a sibling slice picks a colliding version, the integrator renumbers it to
// keep the strict ascending order without changing this DDL.
const Version = 20260926000103

// migrationName mirrors the v11 migration class name (CreateSocialTables),
// narrowed to this slice's single table.
const migrationName = "create_gbook_table"

// gbookUp is the MySQL 8.4 DDL for `gbook`, structurally identical to the v11
// create migration's gbook block with the report column from
// 20260927000101_add_report_to_gbook.php merged in after content. It is a
// single reentrant statement (CREATE TABLE IF NOT EXISTS). Column order, types,
// widths, nullability, defaults, primary key, indexes and comments mirror v11
// exactly.
var gbookUp = []string{
	`CREATE TABLE IF NOT EXISTS gbook (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '留言 ID',
  rid INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '留言板分区',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID，0=游客',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=待审/屏蔽 1=正常',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '留言人昵称快照',
  ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '来源 IP（IPv4/IPv6）',
  content VARCHAR(1000) NOT NULL DEFAULT '' COMMENT '留言正文',
  report MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '被举报次数',
  reply VARCHAR(1000) NOT NULL DEFAULT '' COMMENT '管理员回复内容',
  replied_at DATETIME NULL DEFAULT NULL COMMENT '回复时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '留言时间',
  PRIMARY KEY (id),
  KEY idx_rid_time (rid, status, created_at),
  KEY idx_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='留言板'`,
}

// gbookDown undoes the gbook table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var gbookDown = []string{
	`DROP TABLE IF EXISTS gbook`,
}

// Migrations returns the D11 gbook migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      gbookUp,
			Down:    gbookDown,
		},
	}
}
