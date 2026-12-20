// Package vod_down_source implements the D02 schema slice for the single
// `vod_down_source` table (影片下载线路): an explicit, versioned DDL migration
// (NOT GORM AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/vod_play_source and service/schema/collect — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// This is a single-table slice of the wave-13 split: the former fifteen-table
// aggregate package (service/schema/vod, S50200) is carved into one package per
// table, and this package owns exactly vod_down_source. The sibling slices —
// vod, vod_i18n, vod_person, vod_play_source, vod_play_url, vod_down_url,
// vod_plot, vod_audit_rule, vod_play_fail, vod_search, content_quality_score,
// player, play_server, downloader — each own their table in their own package;
// the integrator removes those tables from the old aggregate during serial
// wiring, so no table is double-owned.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000004_create_vod_tables.php (the
// vod_down_source block, lines 153-164). There is no subsequent ALTER for this
// table, so the CREATE below already produces the final v11 table shape.
//
// v11 facts preserved:
//   - surrogate auto-increment PK `id` (BIGINT UNSIGNED) — v11 biginteger
//     identity;
//   - `vod_id` INT UNSIGNED NOT NULL (影片 ID -> vod.id, no foreign key);
//   - `sid` TINYINT UNSIGNED NOT NULL DEFAULT 0 (下载线路序号, 下标 0 起);
//   - `flag` VARCHAR(30) NOT NULL, default 空串 (-> downloader.code);
//   - `server` VARCHAR(30) NOT NULL, default 空串 (下载服务器标识);
//   - `note` VARCHAR(255) NOT NULL, default 空串 (线路备注);
//   - `episode_num` SMALLINT UNSIGNED NOT NULL DEFAULT 0 (该线路集数, 冗余);
//   - UNIQUE KEY uk_vod_sid (vod_id, sid): one 线路 per (vod, sid);
//   - secondary non-unique index idx_flag (flag) — playerconfig references
//     vod_down_source.flag by this column;
//   - no foreign key (application layer guarantees vod_id/sid/flag/server
//     refer to vod / downloader / play_server), no soft-delete column
//     (domains/02-vod.md §B: 拆表物理删除, 仅 vod 主表有 recycled_at).
//
// The column shape is the exact one bound by the production GORM model
// server/service/vod/entity/models.go (VodDownSource), which documents the same
// v11 correspondence; the schema slice and the model must stay in lockstep.
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package vod_down_source

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000004, which is the same file that
// creates the other ten vod-domain tables (vod, vod_i18n, vod_person,
// vod_play_source, vod_play_url, vod_down_source, vod_down_url, vod_plot,
// vod_audit_rule, vod_play_fail, vod_search) — each an independent F slice.
// Reusing 20260910000004 here would collide with the vod main-table slice
// (task F01265); there is no unique v11 timestamp for vod_down_source alone,
// and the v11 timestamps predate the wired head (ai_response_feedback
// 20261016118102), so — like service/schema/vod_play_source's continuing
// version — this slice uses a strictly-greater ledger-ordering-only version.
// It does not change the v11 structural correspondence documented above, and
// the integrator owns the final serial numbering (编号保留给整合人).
const Version = 20261220000008

const migrationName = "create_vod_down_source"

// vodDownSourceTableUp is the MySQL 8.4 DDL for `vod_down_source`, the final
// v11 shape (no later ALTER). Surrogate auto-increment PK id (BIGINT UNSIGNED);
// UNIQUE KEY uk_vod_sid (vod_id, sid); secondary index idx_flag (flag); no
// foreign key, no soft-delete column.
var vodDownSourceTableUp = []string{
	`CREATE TABLE IF NOT EXISTS vod_down_source (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '线路 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '下载线路序号（下标 0 起）',
  flag VARCHAR(30) NOT NULL DEFAULT '' COMMENT '-> downloader.code',
  server VARCHAR(30) NOT NULL DEFAULT '' COMMENT '下载服务器标识',
  note VARCHAR(255) NOT NULL DEFAULT '' COMMENT '线路备注',
  episode_num SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该线路集数，冗余便于列表',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_sid (vod_id, sid),
  KEY idx_flag (flag)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片下载线路（v10 vod_down_from/server/note 拆出）'`,
}

// vodDownSourceTableDown undoes vod_down_source (reversible).
var vodDownSourceTableDown = []string{
	`DROP TABLE IF EXISTS vod_down_source`,
}

// Migrations returns the D02 vod_down_source schema migration as a
// single-element, ascending list. It is the single, actually-callable
// registration entry for this package: the integrator concatenates the result
// into its serial DDL ordering and applies it with versionledger.Service.Up.
// The table is created by explicit DDL, never by GORM AutoMigrate, and no
// business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      vodDownSourceTableUp,
			Down:    vodDownSourceTableDown,
		},
	}
}
