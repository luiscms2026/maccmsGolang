// Package access_anomaly implements the D15 schema slice for the
// access_anomaly table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// access_anomaly is the 「异常访问检测事件」 table written by the D15 anomaly
// detector (the Go counterpart of v11 `php think anomaly:detect` /
// AnomalyDetector::recordHit) and read by the read-only admin list endpoint
// GET /admin/access-anomalies (v11 AccessAnomalyService::adminList, trace
// V45747). Both writer and reader bind against this table but deliberately do
// not create it: the F00 version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp and
// service/schema/sign — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors v11 database/migrations/20260921000401_create_access_anomaly_table.php
// structurally (columns, types, widths, defaults, PK, UNIQUE KEY uk_type_ip,
// KEY idx_created_at / idx_last_seen_at, InnoDB / utf8mb4_0900_ai_ci). No
// later ALTER touches this table: 20261007049201 only references it as an
// in-use table with no structural change.
//
// v11 事实（不改变本 DDL）：`type` 列宽 VARCHAR(30)，建表注释只列了四种类型
// （high_frequency / sensitive_path / login_bruteforce / ua_anomaly），但 v11
// issue #606 的 `AnomalyDetector::detectErr4` 还会写入第五种 `err4`——它在列宽
// 内、也复用同一 `uk_type_ip` 唯一键与 upsert 逻辑，因此结构无需变化。
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package access_anomaly

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the access_anomaly table, matching the v11
// migration 20260921000401_create_access_anomaly_table.php for cross-reference.
// It must be unique within the integrator's serial migration ordering.
const Version = 20260921000401

// migrationName mirrors the v11 migration class name.
const migrationName = "create_access_anomaly_table"

// accessAnomalyUp is the MySQL 8.4 DDL for access_anomaly, structurally
// identical to v11 database/migrations/20260921000401_create_access_anomaly_table.php:
//
//	PK id (unsigned bigint auto-increment)
//	type varchar(30) not null
//	ip_or_segment varchar(64) not null
//	matched_rule varchar(255) not null default ''
//	hit_count int unsigned not null default 1
//	disposition varchar(20) not null
//	reason varchar(255) not null default ''
//	first_seen_at / last_seen_at / created_at / updated_at datetime not null
//	UNIQUE KEY uk_type_ip (type, ip_or_segment)
//	KEY idx_created_at (created_at), KEY idx_last_seen_at (last_seen_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore crash-consistency strategy. The four datetime columns are NOT NULL
// without a default (exactly as v11 declares them): the writer always supplies
// them, so a missing value surfaces as a MySQL strict-mode error rather than
// silently writing a zero date.
var accessAnomalyUp = []string{
	`CREATE TABLE IF NOT EXISTS access_anomaly (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '事件行 ID',
  type VARCHAR(30) NOT NULL COMMENT 'high_frequency/sensitive_path/login_bruteforce/ua_anomaly',
  ip_or_segment VARCHAR(64) NOT NULL COMMENT '截断/聚合后的来源 IP 或网段',
  matched_rule VARCHAR(255) NOT NULL DEFAULT '' COMMENT '命中的规则描述（阈值/窗口/模式），供人工复核可读',
  hit_count INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '本窗口累计命中次数',
  disposition VARCHAR(20) NOT NULL COMMENT 'block/throttle/ignore',
  reason VARCHAR(255) NOT NULL DEFAULT '' COMMENT '处置原因（可读文案，供申诉与复核）',
  first_seen_at DATETIME NOT NULL COMMENT '本窗口首次命中时间',
  last_seen_at DATETIME NOT NULL COMMENT '最近一次命中时间',
  created_at DATETIME NOT NULL COMMENT '事件行创建时间',
  updated_at DATETIME NOT NULL COMMENT '事件行最近更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_type_ip (type, ip_or_segment),
  KEY idx_created_at (created_at),
  KEY idx_last_seen_at (last_seen_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='异常访问检测事件（阶段17D）'`,
}

// accessAnomalyDown undoes the access_anomaly table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var accessAnomalyDown = []string{
	`DROP TABLE IF EXISTS access_anomaly`,
}

// Migrations returns the D15 access_anomaly migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      accessAnomalyUp,
			Down:    accessAnomalyDown,
		},
	}
}
