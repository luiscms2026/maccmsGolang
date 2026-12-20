// Package vod_play_source implements the D02 schema slice for the single
// `vod_play_source` table (影片播放线路): an explicit, versioned DDL migration
// (NOT GORM AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect and service/schema/actor_i18n — the F00 version ledger
// owns the full business-table lifecycle (apply in ascending version order,
// record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000004_create_vod_tables.php (the
// vod_play_source block, lines 129-140). There is no subsequent ALTER for this
// table (columns.tsv flags vod_play_source as a single create with no later
// ALTER), so the CREATE below already produces the final v11 table shape.
//
// v11 facts preserved:
//   - surrogate auto-increment PK `id` (BIGINT UNSIGNED) — v11 biginteger
//     identity;
//   - `vod_id` INT UNSIGNED NOT NULL (影片 ID -> vod.id, no foreign key);
//   - `sid` TINYINT UNSIGNED NOT NULL DEFAULT 0 (线路序号, v10 vod_sid
//     semantics, referenced by danmaku / play records);
//   - `flag` VARCHAR(30) NOT NULL, default 空串 (播放器标识 -> player.code);
//   - `server` VARCHAR(30) NOT NULL, default 空串 (-> play_server.code);
//   - `note` VARCHAR(255) NOT NULL, default 空串 (线路备注, 前台展示);
//   - `episode_num` SMALLINT UNSIGNED NOT NULL DEFAULT 0 (该线路集数, 冗余);
//   - UNIQUE KEY uk_vod_sid (vod_id, sid): one 线路 per (vod, sid);
//   - secondary non-unique index idx_flag (flag) — playerconfig references
//     vod_play_source.flag by this column;
//   - no foreign key (application layer guarantees vod_id/sid/flag/server
//     refer to vod / player / play_server), no soft-delete column
//     (domains/02-vod.md §B: 拆表物理删除, 仅 vod 主表有 recycled_at).
//
// The column shape is the exact one bound by the production GORM model
// server/service/vod/entity/models.go (VodPlaySource), which documents the same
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
package vod_play_source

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
// (task F01265); there is no unique v11 timestamp for vod_play_source alone,
// and the v11 timestamps predate the wired head (ai_response_feedback
// 20261016118102), so — like service/schema/vod_play_fail's continuing
// version — this slice uses a strictly-greater ledger-ordering-only version.
// It does not change the v11 structural correspondence documented above, and
// the integrator owns the final serial numbering (编号保留给整合人).
const Version = 20261220000005

const migrationName = "create_vod_play_source"

// vodPlaySourceTableUp is the MySQL 8.4 DDL for `vod_play_source`, the final
// v11 shape (no later ALTER). Surrogate auto-increment PK id (BIGINT UNSIGNED);
// UNIQUE KEY uk_vod_sid (vod_id, sid); secondary index idx_flag (flag); no
// foreign key, no soft-delete column.
var vodPlaySourceTableUp = []string{
	`CREATE TABLE IF NOT EXISTS vod_play_source (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '线路 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '线路序号，与 v10 vod_sid 语义一致（弹幕/播放记录引用）',
  flag VARCHAR(30) NOT NULL DEFAULT '' COMMENT '播放器标识 -> player.code',
  server VARCHAR(30) NOT NULL DEFAULT '' COMMENT '-> play_server.code',
  note VARCHAR(255) NOT NULL DEFAULT '' COMMENT '线路备注，前台展示',
  episode_num SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该线路集数，冗余便于列表',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_sid (vod_id, sid),
  KEY idx_flag (flag)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片播放线路（v10 vod_play_from/server/note 的 $$$ 串拆出）'`,
}

// vodPlaySourceTableDown undoes vod_play_source (reversible).
var vodPlaySourceTableDown = []string{
	`DROP TABLE IF EXISTS vod_play_source`,
}

// Migrations returns the D02 vod_play_source schema migration as a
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
			Up:      vodPlaySourceTableUp,
			Down:    vodPlaySourceTableDown,
		},
	}
}
