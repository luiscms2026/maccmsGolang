// Package accesslog implements the D15 schema slice for the access_log table:
// an explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D15 read-only admin access-log list
// (server/service/ops/accesslog), whose GORM adapter reads this table with raw
// SQL but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp and
// service/schema/vod — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors v11 database/migrations/20260921000501_create_access_log_table.php
// (the sampled, append-only PV-level access log, 取舍 7) with the later
// 20261026150101_add_admin_authenticated_to_access_log.php ALTER merged in, so
// the single CREATE TABLE produces the final v11 shape.
//
// Both booleans are emitted as Phinx `boolean`, which MysqlAdapter maps to a
// signed `tinyint(1)` (PHINX_TYPE_BOOLEAN => ['name' => 'tinyint', 'limit' => 1];
// the `unsigned` suffix is only appended when the column is declared
// `signed => false`, and neither is_admin nor admin_authenticated is):
//
//   - is_admin TINYINT(1) NOT NULL DEFAULT 0 — path hit the admin/ prefix
//     (取舍 7: admin requests are recorded in full).
//   - admin_authenticated TINYINT(1) NOT NULL DEFAULT 0 — issue #1511: backend
//     token-authenticated requests, which AnomalyDetector excludes from its
//     high-frequency / 4xx / sensitive-path rules.
//
// The previous slice revision wrote these as TINYINT UNSIGNED, which does NOT
// match the v11 signed tinyint(1) (see the D15 access_log review P1). This
// revision restores the signed shape.
//
// Merging the ALTER follows the vod package's convention ("subsequent ALTERs
// merged into the create statements so each CREATE TABLE produces the final
// table shape"); table-owners.tsv marks access_log 「需核增量」 and this 增量 is
// exactly the admin_authenticated column.
//
// # v11 facts reproduced
//
//   - PK id BIGINT UNSIGNED AUTO_INCREMENT.
//   - method VARCHAR(10) / path VARCHAR(255) / status_code SMALLINT UNSIGNED /
//     ip VARCHAR(45) (IpTruncator-truncated before insert).
//   - is_admin / admin_authenticated signed tinyint(1) booleans (0/1).
//   - created_at DATETIME NULL — the flush time, not the real request time
//     (CounterBuffer 计数模型的已知偏差).
//   - Three non-unique indexes: idx_created_at, idx_is_admin_created_at,
//     idx_status_code_created_at. access_log has NO unique key (append-only).
//   - No update/delete endpoint exists in v11 (a rewritable log is untrustworthy);
//     the Go service reproduces this at the type level (Store exposes only
//     ListAccessLogs).
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the write path (AccessLogSampler / BufferFlushService) that appends rows;
//   - user_access_log / visit / access_anomaly / monitor_abnormal_access (other
//     D15 / D08 tables with their own migrations);
//   - the access-log:prune retention job;
//   - registering this slice into initialize.businessMigrations (serial wiring).
package accesslog

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the access_log table, mirroring the v11
// migration 20260921000501_create_access_log_table.php for cross-reference. It
// must be unique within the integrator's serial migration ordering.
const Version = 20260921000501

// migrationName mirrors the v11 migration class name.
const migrationName = "create_access_log_table"

// accessLogUp is the MySQL 8.4 DDL for access_log, structurally identical to
// v11 database/migrations/20260921000501_create_access_log_table.php with the
// 20261026150101 admin_authenticated ALTER merged in (the column sits right
// after is_admin, matching the v11 `after is_admin` clause):
//
//	PK id (unsigned bigint auto-increment)
//	method varchar(10) not null
//	path varchar(255) not null
//	status_code smallint unsigned not null
//	ip varchar(45) not null (IpTruncator-truncated)
//	is_admin tinyint(1) not null default 0          (v11 Phinx boolean, signed)
//	admin_authenticated tinyint(1) not null default 0 (issue #1511, signed)
//	created_at datetime null
//	KEY idx_created_at(created_at)
//	KEY idx_is_admin_created_at(is_admin, created_at)
//	KEY idx_status_code_created_at(status_code, created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. access_log is append-only and
// has no unique key — same-URL/method/status rows must all be recordable.
var accessLogUp = []string{
	`CREATE TABLE IF NOT EXISTS access_log (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '流水 ID',
  method VARCHAR(10) NOT NULL COMMENT 'HTTP 方法',
  path VARCHAR(255) NOT NULL COMMENT '请求路径（不含查询串）',
  status_code SMALLINT UNSIGNED NOT NULL COMMENT '响应 HTTP 状态码',
  ip VARCHAR(45) NOT NULL COMMENT '客户端来源 IP，落库前已按 IpTruncator 截断',
  is_admin TINYINT(1) NOT NULL DEFAULT 0 COMMENT '请求路径是否命中 admin/ 前缀（取舍 7：管理后台请求一律全量记录）',
  admin_authenticated TINYINT(1) NOT NULL DEFAULT 0 COMMENT '后台 token 校验通过的请求（issue #1511：异常访问检测排除）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '落库刷写时刻的近似值（CounterBuffer 计数模型的已知偏差），不是真实请求发生的时刻',
  PRIMARY KEY (id),
  KEY idx_created_at (created_at),
  KEY idx_is_admin_created_at (is_admin, created_at),
  KEY idx_status_code_created_at (status_code, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='抽样后的访问日志（异步缓冲写入，定期归档）'`,
}

// accessLogDown undoes the access_log table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var accessLogDown = []string{
	`DROP TABLE IF EXISTS access_log`,
}

// Migrations returns the D15 access_log migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      accessLogUp,
			Down:    accessLogDown,
		},
	}
}
