// Package ip_block implements the D15 schema slice for the ip_block table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D15「IP 封禁」read/write model
// (server/service/ops/ipblock BlockRow + IpBlockService, the Go counterpart of
// v11 app/common/service/security/IpBlockService.php), whose /admin/ip-blocks
// CRUD and IsBlocked decision path read and write this table but deliberately
// do not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, access_log, alert_rule and alert_event — the F00 version ledger owns
// the full business-table lifecycle (apply in ascending version order, record
// each version in schema_migrations, reject duplicate/out-of-order versions,
// roll back the head). GORM AutoMigrate has no version ledger, cannot roll
// back, and would silently drift the table away from the v11 shape.
//
// The DDL mirrors v11 database/migrations/20260921000402_create_ip_block_table.php
// exactly: ip_block is a single-create table with no later ALTER, so the single
// CREATE TABLE produces the final v11 shape directly. It is the「可查的事件
// 记录」half of 取舍 6: the pass/block decision reads only Valkey
// (security:ip_block:<id> + security:ip_block:active_ids), and this table is
// the persistent audit/management record — 谁、什么时候、因为什么、封了哪个
// IP、谁解封的 — which survives a full Valkey flush and backs the
// syncActiveFromDb() rebuild path.
//
// # v11 facts preserved
//
//   - PK id BIGINT UNSIGNED AUTO_INCREMENT.
//   - ip_or_cidr VARCHAR(64) NOT NULL (single address or CIDR, e.g. 1.2.3.0/24).
//   - reason VARCHAR(255) NOT NULL (human-readable, 取舍 5 申诉/复核依据).
//   - source VARCHAR(10) NOT NULL ('auto' by AnomalyDetector / 'manual' by
//     POST /admin/ip-blocks).
//   - created_by VARCHAR(60) NOT NULL DEFAULT 'system' (manual = operator
//     username snapshot; auto = fixed 'system', same as admin_audit).
//   - expires_at DATETIME NOT NULL (permanent blocks use the sentinel
//     9999-12-31 23:59:59, which is lexicographically always future).
//   - revoked_at / revoked_by DATETIME/VARCHAR(60) NULL — unban is a soft
//     delete (revoked_at IS NULL AND expires_at > now = currently active).
//   - created_at DATETIME NOT NULL.
//   - Three non-unique indexes: idx_ip_or_cidr, idx_expires_at, idx_created_at.
//     No UNIQUE KEY — the same IP may have multiple history rows (banned and
//     unbanned repeatedly); active judgment uses revoked_at/expires_at, not
//     "one value one row".
//   - No foreign key (matching the repository's log/record-table style).
//
// # Out of scope (owned by other slices, left to the integrator)
//
//   - the Valkey active-set write/read path and IsBlocked pass/block decision;
//   - access_anomaly (sibling F01101, its own schema slice);
//   - the /admin/ip-blocks HTTP routes, ip_block.* Casbin points and the
//     security:ip-block-sync / security:prune command registration;
//   - registering this slice into initialize.businessMigrations (serial wiring).
package ip_block

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the ip_block table, mirroring the v11
// migration 20260921000402_create_ip_block_table.php for cross-reference. It
// sorts strictly after access_anomaly (20260921000401, sibling F01101) and
// before access_log (20260921000501) in the integrator's serial ordering, and
// must be unique within that ordering.
const Version = 20260921000402

// migrationName mirrors the v11 migration class name.
const migrationName = "create_ip_block_table"

// ipBlockUp is the MySQL 8.4 DDL for ip_block, structurally identical to v11
// database/migrations/20260921000402_create_ip_block_table.php:
//
//	PK id (unsigned bigint auto-increment)
//	ip_or_cidr varchar(64) not null
//	reason varchar(255) not null
//	source varchar(10) not null
//	created_by varchar(60) not null default 'system'
//	expires_at datetime not null
//	revoked_at datetime null default null
//	revoked_by varchar(60) null default null
//	created_at datetime not null
//	KEY idx_ip_or_cidr (ip_or_cidr)
//	KEY idx_expires_at (expires_at)
//	KEY idx_created_at (created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. ip_block deliberately has NO
// UNIQUE KEY: the same ip_or_cidr may appear in many rows (repeated ban/unban),
// and the active predicate is revoked_at/expires_at, not row uniqueness.
var ipBlockUp = []string{
	`CREATE TABLE IF NOT EXISTS ip_block (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '封禁行 ID',
  ip_or_cidr VARCHAR(64) NOT NULL COMMENT '被封禁的 IP 或 CIDR 网段',
  reason VARCHAR(255) NOT NULL COMMENT '封禁原因（可读文案，供申诉与复核，取舍 5）',
  source VARCHAR(10) NOT NULL COMMENT 'auto/manual',
  created_by VARCHAR(60) NOT NULL DEFAULT 'system' COMMENT 'manual 时为管理员用户名快照，auto 时固定 system',
  expires_at DATETIME NOT NULL COMMENT '过期时间',
  revoked_at DATETIME NULL DEFAULT NULL COMMENT '解封时间，NULL 表示未被主动解封',
  revoked_by VARCHAR(60) NULL DEFAULT NULL COMMENT '解封操作的管理员用户名快照',
  created_at DATETIME NOT NULL COMMENT '封禁行创建时间',
  PRIMARY KEY (id),
  KEY idx_ip_or_cidr (ip_or_cidr),
  KEY idx_expires_at (expires_at),
  KEY idx_created_at (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='IP 封禁记录（阶段17D）'`,
}

// ipBlockDown undoes the ip_block table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var ipBlockDown = []string{
	`DROP TABLE IF EXISTS ip_block`,
}

// Migrations returns the D15 ip_block migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      ipBlockUp,
			Down:    ipBlockDown,
		},
	}
}
