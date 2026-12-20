// Package vod_play_fail implements the D02 schema slice for the single
// `vod_play_fail` table (线路播放失败统计): an explicit, versioned DDL
// migration (NOT GORM AutoMigrate) consumed by the shared versionledger service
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
// database/migrations/20260910000004_create_vod_tables.php (the vod_play_fail
// block, lines 200-214), and a later ALTER
// database/migrations/20260918001101_add_status_to_link_and_vod_play_fail.php
// adds the `status` column (TINYINT UNSIGNED NOT NULL DEFAULT 0, 0=未处理
// 1=已处理) plus `idx_status`. Following the established convention
// (service/schema/vod, service/schema/collect, service/schema/access_log), the
// ALTER is merged into the CREATE so a single CREATE TABLE produces the final
// v11 table shape (domains/02-vod.md §B row 41 explicitly notes
// vod_play_fail.status comes from that ALTER — the 建表态非最终, Go 建表须合并
// 该 ALTER).
//
// v11 facts preserved:
//   - surrogate auto-increment PK `id` (INT UNSIGNED);
//   - UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid): one row per 线路+集,
//     nid=0 表整条线路 (whole line, only sid validated);
//   - secondary non-unique indexes idx_fail_count (fail_count),
//     idx_last_fail (last_fail_at), and the ALTER-merged idx_status (status);
//   - first_fail_at / last_fail_at are DATETIME NULL (the GORM adapter models
//     them as *string naive datetime literals, not time.Time);
//   - fail_count / switch_count are INT UNSIGNED cumulative counters written by
//     the CounterBuffer flusher (service/vod/playfailreport), never by the
//     client directly; last_fail_ip is VARCHAR(45) (IPv6-ready);
//   - there is no foreign key (application layer guarantees vod_id/sid refer to
//     vod/vod_play_source).
//
// The column shape is the exact one bound by the production GORM model
// server/service/vod/playfailadmin/model.go (VodPlayFail), which documents the
// same v11 correspondence; the schema slice and the model must stay in lockstep.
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
package vod_play_fail

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000004, which is the same file that
// creates the other ten vod-domain tables (vod, vod_i18n, vod_person,
// vod_play_source, vod_play_url, vod_down_source, vod_down_url, vod_plot,
// vod_audit_rule, vod_search) — each an independent F slice. Reusing
// 20260910000004 here would collide with the vod main-table slice (task
// F01265); the ALTER 20260918001101 is shared with `link` (D03). There is
// therefore no unique v11 timestamp for vod_play_fail alone, and the v11
// timestamps predate the wired head (ai_response_feedback 20261016118102), so
// — like service/schema/collect's continuing versions — this slice uses a
// strictly-greater ledger-ordering-only version. It does not change the v11
// structural correspondence documented above, and the integrator owns the
// final serial numbering (编号保留给整合人).
const Version = 20261220000004

const migrationName = "create_vod_play_fail"

// vodPlayFailTableUp is the MySQL 8.4 DDL for `vod_play_fail`, the final v11
// shape after merging the 20260918001101 ALTER (status + idx_status). Surrogate
// auto-increment PK id; UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid); secondary
// indexes idx_fail_count / idx_last_fail / idx_status; no foreign key.
var vodPlayFailTableUp = []string{
	`CREATE TABLE IF NOT EXISTS vod_play_fail (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '统计 ID',
  vod_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '影片 ID -> vod.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '线路序号 -> vod_play_source.sid',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=整条线路',
  flag VARCHAR(30) NOT NULL DEFAULT '' COMMENT '播放器标识',
  vod_name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '冗余快照',
  fail_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '累计失败次数',
  switch_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '成功切换到下一线路次数',
  first_fail_at DATETIME NULL DEFAULT NULL COMMENT '首次失败时间',
  last_fail_at DATETIME NULL DEFAULT NULL COMMENT '最近失败时间',
  last_fail_ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '最近失败来源 IP',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '处理状态 0=未处理 1=已处理（后续 20260918001101 ALTER 合并）',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid),
  KEY idx_fail_count (fail_count),
  KEY idx_last_fail (last_fail_at),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='线路播放失败统计'`,
}

// vodPlayFailTableDown undoes vod_play_fail (reversible).
var vodPlayFailTableDown = []string{
	`DROP TABLE IF EXISTS vod_play_fail`,
}

// Migrations returns the D02 vod_play_fail schema migration as a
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
			Up:      vodPlayFailTableUp,
			Down:    vodPlayFailTableDown,
		},
	}
}
