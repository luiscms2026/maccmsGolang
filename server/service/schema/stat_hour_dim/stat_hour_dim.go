// Package stat_hour_dim implements the D15 schema slice for the stat_hour_dim
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service. It is the wiring
// bridge between the F00 version ledger and the D15 hour-granularity
// dimension aggregate written by server/service/jobs/stat-rollup-hour
// (GormStore.UpsertHour), which reads and writes this table but deliberately
// does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod
// and ai_response_feedback — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back,
// and would silently drift the table away from the v11 shape.
//
// The DDL mirrors the stat_hour_dim half of the v11 migration
// database/migrations/20261010150001_add_v10_report_to_stat_tables.php (that
// single v11 file creates both stat_hour_dim at line 70 and stat_content_day
// at line 86, and ALTERs stat_day / stat_day_dim / stat_retention; this slice
// owns only stat_hour_dim — the other tables are separate tasks/slices).
// The v11 column facts preserved (domains/15-ops.md §B):
//
//   - PK id (unsigned bigint auto-increment);
//   - bucket_start datetime NOT NULL — the hour window start
//     [bucket_start, bucket_start + 1 hour);
//   - dim_type varchar(16) NOT NULL — "all" (dim_key empty string) or
//     "device" (dim_key = device_type, empty/missing → "other");
//   - dim_key varchar(100) NOT NULL, default empty string — dimension value;
//   - pv_count / uv_count / session_count int unsigned NOT NULL DEFAULT 0;
//   - computed_at / created_at / updated_at datetime NOT NULL;
//   - UNIQUE KEY uk_bucket_dim (bucket_start, dim_type, dim_key) — the
//     idempotency backstop for the DELETE+INSERT upsert in
//     stat-rollup-hour.GormStore.UpsertHour (15-ops.md §B「统计回滚
//     DELETE+INSERT 事务内幂等」);
//   - No deleted_at (hard delete, no soft delete).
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
package stat_hour_dim

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the stat_hour_dim table, mirroring the v11
// migration 20261010150001_add_v10_report_to_stat_tables.php (stat_hour_dim at
// line 70) for cross-reference. It must be unique within the integrator's
// serial migration ordering.
//
// The same v11 file also creates stat_content_day (line 86, a separate slice)
// and ALTERs stat_day / stat_day_dim / stat_retention (also separate slices),
// so the sibling slices must take distinct versions. Because the v11 Phinx
// timestamp predates the versions already applied in businessMigrations (the
// wired head is ai_response_feedback 20261016118102), the integrator may
// renumber this slice during serial wiring to keep the strictly-ascending
// ledger order with no backward gap-fill — cross-reference to v11 is by table
// shape and migration name, not by a one-to-one ledger version (the same
// convention as service/schema/collect and service/schema/themedisplay).
const Version = 20261010150001

// migrationName mirrors the stat_hour_dim half of the v11 migration
// 20261010150001_add_v10_report_to_stat_tables.php.
const migrationName = "create_stat_hour_dim_table"

// statHourDimUp is the MySQL 8.4 DDL for stat_hour_dim, structurally identical
// to the v11 create (the stat_hour_dim half of 20261010150001). It is a single
// reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash mid-apply can be
// self-healed by a later Up re-run.
var statHourDimUp = []string{
	`CREATE TABLE IF NOT EXISTS stat_hour_dim (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '聚合行 ID',
  bucket_start DATETIME NOT NULL COMMENT '小时起点',
  dim_type VARCHAR(16) NOT NULL COMMENT '维度类型：all（dim_key 为空串）/device',
  dim_key VARCHAR(100) NOT NULL DEFAULT '' COMMENT '维度取值',
  pv_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该小时 PV 数',
  uv_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该小时 PV 的去重访客数',
  session_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该小时 PV 的去重会话数',
  computed_at DATETIME NOT NULL COMMENT '最近一次计算时间',
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_bucket_dim (bucket_start, dim_type, dim_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='小时粒度维度聚合（issue #735，v10 analytics_hour_dim，由 stat:rollup 小时汇总写入）'`,
}

// statHourDimDown undoes the stat_hour_dim table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var statHourDimDown = []string{
	`DROP TABLE IF EXISTS stat_hour_dim`,
}

// Migrations returns the D15 stat_hour_dim migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      statHourDimUp,
			Down:    statHourDimDown,
		},
	}
}
