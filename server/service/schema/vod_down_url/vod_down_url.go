// Package vod_down_url implements the D02 schema slice for the single
// `vod_down_url` table (影片下载地址): an explicit, versioned DDL migration
// (NOT GORM AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/vod_play_url and service/schema/vod_down_source — the F00
// version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has
// no version ledger, cannot roll back, and would silently drift the table
// away from the v11 shape.
//
// This is a single-table slice of the wave-13 split: the former fifteen-table
// aggregate package (service/schema/vod) is carved into one package per table,
// and this package owns exactly vod_down_url. The sibling slices — vod,
// vod_i18n, vod_person, vod_play_source, vod_play_url, vod_down_source,
// vod_plot, vod_audit_rule, vod_play_fail, vod_search, content_quality_score,
// player, play_server, downloader — each own their table in their own package;
// the integrator removes those tables from the old aggregate during serial
// wiring, so no table is double-owned.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000004_create_vod_tables.php (the vod_down_url
// block, lines 165-175). There is no subsequent ALTER for this table, so the
// CREATE below already produces the final v11 table shape.
//
// v11 facts preserved:
//   - surrogate auto-increment PK `id` (BIGINT UNSIGNED) — v11 biginteger
//     identity;
//   - `vod_id` INT UNSIGNED NOT NULL (影片 ID -> vod.id, no foreign key);
//   - `source_id` BIGINT UNSIGNED NOT NULL (所属线路 -> vod_down_source.id,
//     no foreign key);
//   - `sid` TINYINT UNSIGNED NOT NULL DEFAULT 0 (冗余线路序号, 便于按
//     (vod,sid,nid) 直查);
//   - `nid` SMALLINT UNSIGNED NOT NULL DEFAULT 0 (集序号, 下标 0 起);
//   - `name` VARCHAR(100) NOT NULL DEFAULT 空串 (集名, 如「第01集」);
//   - `url` VARCHAR(1024) NOT NULL DEFAULT 空串 (下载地址, 磁力/ed2k/http);
//   - UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid): one row per
//     (影片, 线路, 集);
//   - secondary non-unique index idx_source (source_id) — episodePage /
//     download report look rows up by the parent line via this column;
//   - no foreign key (application layer guarantees vod_id/source_id refer to
//     vod / vod_down_source), no soft-delete column (domains/02-vod.md §B:
//     拆表物理删除, 仅 vod 主表有 recycled_at).
//
// The column shape is the exact one bound by the production GORM model
// server/service/vod/entity/models.go (VodDownURL, lines 194-206), which
// documents the same v11 correspondence; the schema slice and the model must
// stay in lockstep.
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
package vod_down_url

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
// (task F01265); there is no unique v11 timestamp for vod_down_url alone, and
// the v11 timestamps predate the wired head (ai_response_feedback
// 20261016118102), so — like service/schema/vod_down_source's and
// service/schema/vod_play_url's continuing versions — this slice uses a
// strictly-greater ledger-ordering-only version. It does not change the v11
// structural correspondence documented above, and the integrator owns the
// final serial numbering (编号保留给整合人).
const Version = 20261220000009

const migrationName = "create_vod_down_url"

// vodDownURLTableUp is the MySQL 8.4 DDL for `vod_down_url`, the final v11
// shape (no later ALTER). Surrogate auto-increment PK id (BIGINT UNSIGNED);
// UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid); secondary index idx_source
// (source_id); no foreign key, no soft-delete column.
var vodDownURLTableUp = []string{
	`CREATE TABLE IF NOT EXISTS vod_down_url (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '下载地址 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  source_id BIGINT UNSIGNED NOT NULL COMMENT '所属线路 -> vod_down_source.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '冗余线路序号，便于按 (vod,sid,nid) 直查',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '集序号（下标 0 起）',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '集名，如「第01集」',
  url VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '下载地址（磁力/ed2k/http）',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid),
  KEY idx_source (source_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片下载地址（v10 vod_down_url 拆出）'`,
}

// vodDownURLTableDown undoes vod_down_url (reversible).
var vodDownURLTableDown = []string{
	`DROP TABLE IF EXISTS vod_down_url`,
}

// Migrations returns the D02 vod_down_url schema migration as a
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
			Up:      vodDownURLTableUp,
			Down:    vodDownURLTableDown,
		},
	}
}
