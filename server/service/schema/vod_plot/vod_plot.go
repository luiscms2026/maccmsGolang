// Package vod_plot implements the D02 schema slice for the single `vod_plot`
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared versionledger service (server/service/schema/versionledger).
//
// vod_plot is the 「影片分集剧情」 split table: one row per (vod_id, nid), the
// v10 vod_plot_name / vod_plot_detail $$$-serialized strings exploded into a
// normalized per-episode table. It is written by the vod entity write path
// (service/vod/entity.writePlots — delete-then-insert, service.go:504) whose
// input is validated by service/vod/plot (name ≤255 runes, detail ≤16777215
// bytes, nid assigned sequentially from 1), read by service/vod/publicstore /
// querystore (public.read/query read via GORM), and physically deleted by
// service/vod/deletecascade (拆表物理删除). All of those consumers bind
// Store/GORM models against this table but deliberately do not create it: the
// F00 version ledger owns the table lifecycle.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect, service/schema/actor and service/schema/vod_play_source —
// the F00 version ledger owns the full business-table lifecycle (apply in
// ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// v11 source: the CREATE lives at
// database/migrations/20260910000004_create_vod_tables.php:177-184 (the
// vod_plot block). That single v11 file creates eleven tables — the ten vod
// tables plus vod_search — each split into an independent F slice by wave-13
// (this package owns vod_plot only). There is no later ALTER for vod_plot, so
// the single CREATE TABLE already produces the final v11 table shape.
//
// v11 facts preserved (domains/02-vod.md §B; service/vod/entity/models.go
// VodPlot):
//
//   - id BIGINT UNSIGNED AUTO_INCREMENT surrogate PK (v11 `biginteger` — not
//     INT like vod_play_fail, matching the model's uint64);
//   - vod_id INT UNSIGNED NOT NULL, NO default (v11 declares none);
//   - nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 (v11 `smallinteger`, 分集序号);
//   - name VARCHAR(255) NOT NULL (empty-string default; 分集标题, validated
//     ≤255 runes by service/vod/plot);
//   - detail MEDIUMTEXT NULL DEFAULT NULL (v11 `text limit 16777215` = 16 MiB
//     MEDIUMTEXT, validated ≤16777215 bytes by service/vod/plot; nullable with
//     NULL default);
//   - UNIQUE KEY uk_vod_nid (vod_id, nid) — the v11 唯一键; no secondary
//     non-unique index;
//   - no foreign key, no soft-delete column (recycled_at lives only on the vod
//     main table — 拆表/关联表物理删除, domains/02-vod.md §B), no
//     created_at/updated_at (v11 does not declare them on this table).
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
package vod_plot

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
// (task F01265); there is no unique v11 timestamp for vod_plot alone, and the
// v11 timestamps predate the wired head (ai_response_feedback 20261016118102),
// so — like service/schema/vod_play_fail and service/schema/vod_play_source's
// continuing versions — this slice uses a strictly-greater ledger-ordering-only
// version. It is adjacent to the same-family slices F01272 (20261220000004) /
// F01273 (20261220000005) without duplicating them. It does not change the v11
// structural correspondence documented above, and the integrator owns the
// final serial numbering (编号保留给整合人).
const Version = 20261220000006

// migrationName mirrors the vod_plot half of the v11 migration
// 20260910000004_create_vod_tables.php (the vod slice owns the ten-table half;
// each per-table F slice narrows the name to its single table).
const migrationName = "create_vod_plot"

// vodPlotTableUp is the MySQL 8.4 DDL for `vod_plot`, structurally identical
// to v11 database/migrations/20260910000004_create_vod_tables.php lines
// 177-184. Surrogate auto-increment PK id (BIGINT UNSIGNED), vod_id INT
// UNSIGNED NOT NULL (no default), nid SMALLINT UNSIGNED NOT NULL DEFAULT 0,
// name VARCHAR(255) NOT NULL (empty-string default), detail MEDIUMTEXT NULL,
// UNIQUE KEY uk_vod_nid (vod_id, nid); no foreign key, no soft-delete column,
// no created_at/updated_at.
var vodPlotTableUp = []string{
	`CREATE TABLE IF NOT EXISTS vod_plot (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '剧情 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '分集序号',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '分集标题',
  detail MEDIUMTEXT NULL DEFAULT NULL COMMENT '分集剧情正文',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_nid (vod_id, nid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片分集剧情（v10 vod_plot_name/vod_plot_detail 的 $$$ 串拆出）'`,
}

// vodPlotTableDown undoes the vod_plot table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var vodPlotTableDown = []string{
	`DROP TABLE IF EXISTS vod_plot`,
}

// Migrations returns the D02 vod_plot schema migration as a single-element
// slice. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      vodPlotTableUp,
			Down:    vodPlotTableDown,
		},
	}
}
