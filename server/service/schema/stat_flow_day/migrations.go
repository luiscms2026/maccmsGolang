// Package stat_flow_day implements the D15 schema slice for the stat_flow_day
// table: an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed
// by the shared server/service/schema/versionledger service.
//
// stat_flow_day is the 「路径流转按日聚合」 table written by the D15 behavior
// report rollup (v11 `php think stat:rollup --granularity=day`, the Go
// counterpart server/service/jobs/stat-rollup-day) and read by the behavior
// report block (报表行为块). It records, for every (上一页, 本页) pair whose
// prev_path is non-empty, the number of times that transition happened on a
// given bucket_date. The day rollup writes it in the SAME transaction as
// stat_day / stat_path_day and overwrites the day's rows (DELETE + INSERT), so
// the table must be idempotent-friendly at the writer level; the DDL itself is
// a plain CREATE with no unique key — identical (prev_path, route) transitions
// are aggregated into a single row by the writer, but the table does not
// enforce that (the v11 CREATE declares only idx_bucket_date).
//
// Why not AutoMigrate: same rationale as service/schema/access_log,
// ai_response_feedback and alert_event — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back,
// and would silently drift the table away from the v11 shape. No Go service
// currently binds against this table (the rollup writer and behavior reader
// are not yet wired); it exists so the integrator can assemble the full D15
// schema and the q99 inventory can see the table.
//
// # v11 alignment
//
// The DDL mirrors v11
// database/migrations/20261110183801_add_stat_behavior_day_tables.php
// stat_flow_day block (line 62), structurally identical:
//
//   - PK id BIGINT UNSIGNED AUTO_INCREMENT.
//   - bucket_date DATE NOT NULL.
//   - prev_path VARCHAR(512) NOT NULL DEFAULT 空串 (同 stat_pv.prev_path；空串不入库).
//   - route VARCHAR(255) NOT NULL DEFAULT 空串 (同 stat_pv.route).
//   - flow_cnt INT UNSIGNED NOT NULL DEFAULT 0 (当日该流转次数).
//   - computed_at / created_at / updated_at DATETIME NOT NULL (no default).
//   - KEY idx_bucket_date (bucket_date) — the ONLY index, non-unique.
//   - No UNIQUE KEY (v11 declares none: the flow table aggregates, it does not
//     dedupe via a unique constraint).
//   - ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci.
//
// That single v11 migration also creates stat_path_day (line 48) and ALTERs
// stat_day (adds session_duration_sec_sum / session_is_bounce_count). Those are
// owned by other slices: stat_day is F01231 (base migration
// 20260920000702_create_stat_day_table.php), stat_path_day is F01237 (the
// first table of 20261110183801, taking the v11-mirror version 20261110183801).
// This slice owns only stat_flow_day — the SECOND table of that migration — and
// therefore takes the independent next version 20261110183802, mirroring the
// ai_response_feedback / ai_client_action precedent (sibling took 20261016118101,
// second table took 20261016118102).
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the rollup writer that DELETE+INSERTs the day's flow rows (the Go
//     stat:rollup --granularity=day behavior-block half is not yet wired);
//   - the behavior report reader (报表行为块) that consumes this table;
//   - stat_path_day / stat_day (other tables of the same v11 migration);
//   - registering this slice into initialize.businessMigrations (serial wiring).
package stat_flow_day

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the stat_flow_day table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations().
//
// The v11 file database/migrations/20261110183801_add_stat_behavior_day_tables.php
// creates BOTH stat_path_day (first table) and stat_flow_day (second table).
// The sibling stat_path_day slice (service/schema/stat_path_day, F01237) takes
// the v11-mirror version 20261110183801, so this slice takes the independent
// next value 20261110183802 — strictly greater than the wired head and the
// sibling (no duplicate, no out-of-order gap-fill), and grouped with the
// sibling in the ledger ordering (matching v11's own migration order where
// stat_path_day precedes stat_flow_day). Cross-reference to v11 is by table
// shape and migration name, not by a one-to-one ledger version.
const Version = 20261110183802

// migrationName identifies this migration in the ledger. It mirrors the
// stat_flow_day half of the v11 migration
// 20261110183801_add_stat_behavior_day_tables.php.
const migrationName = "create_stat_flow_day_table"

// statFlowDayUp is the MySQL 8.4 DDL for stat_flow_day, structurally identical
// to the v11 create (the stat_flow_day half of 20261110183801):
//
//	PK id (unsigned bigint auto-increment)
//	bucket_date date not null
//	prev_path varchar(512) not null default 空串 (空串不入库)
//	route varchar(255) not null default 空串
//	flow_cnt int unsigned not null default 0
//	computed_at / created_at / updated_at datetime not null
//	KEY idx_bucket_date (bucket_date) — non-unique
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. stat_flow_day has NO unique key
// — identical (prev_path, route) transitions may all be recorded (the writer
// aggregates them, the DDL does not dedupe them).
var statFlowDayUp = []string{
	`CREATE TABLE IF NOT EXISTS stat_flow_day (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '聚合行 ID',
  bucket_date DATE NOT NULL COMMENT '日期',
  prev_path VARCHAR(512) NOT NULL DEFAULT '' COMMENT '上一页路径，同 stat_pv.prev_path；空串不入库',
  route VARCHAR(255) NOT NULL DEFAULT '' COMMENT '本页路径，同 stat_pv.route',
  flow_cnt INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当日该流转次数',
  computed_at DATETIME NOT NULL COMMENT '最近一次计算时间',
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL,
  PRIMARY KEY (id),
  KEY idx_bucket_date (bucket_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='路径流转按日聚合（issue #1838，由 stat:rollup 日汇总写入，报表行为块只读此表）'`,
}

// statFlowDayDown undoes the stat_flow_day table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var statFlowDayDown = []string{
	`DROP TABLE IF EXISTS stat_flow_day`,
}

// Migrations returns the D15 stat_flow_day migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      statFlowDayUp,
			Down:    statFlowDayDown,
		},
	}
}
