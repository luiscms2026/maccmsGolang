// Package db_backup_task implements the D16 schema slice for the
// db_backup_task table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D16
// backup/restore state-machine model (server/service/jobs/backup), whose GORM
// adapter reads and writes this table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// annex, access_log — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors v11 database/migrations/20260918001201_create_db_backup_task_table.php
// with the two later ALTERs merged in, so the single CREATE TABLE produces the
// final v11 shape (16-jobs.md「H 节合并 ALTER」口径):
//
//   - 20261008160301_add_volumes_to_db_backup_task.php (volumes INT UNSIGNED
//     NOT NULL DEFAULT 1, AFTER object_key; issue #603 备份分卷);
//   - 20261010083501_add_tables_to_db_backup_task.php (tables TEXT NULL,
//     AFTER type; issue #835 只备份勾选表).
//
// Column order, types, widths, nullability, defaults, primary key, indexes,
// engine, charset, collation and table comment mirror v11 exactly, including
// the two ALTER columns in their v11 AFTER positions (tables directly after
// type; volumes directly after object_key).
//
// # v11 facts reproduced
//
//   - Backup and restore share one state-machine table, distinguished by type
//     (0=backup 1=restore). A restore is a special task that produces no new
//     backup file but first auto-triggers a pre-backup (pre_backup_id points at
//     another type=backup row in this table).
//   - Backup artifacts never touch the node's local disk: object_key/size_bytes/
//     checksum describe the file in object storage (RustFS), runtime/ is only
//     streaming transit deleted when the task ends.
//   - checksum is sha256 hex (64 chars): a restore request must carry the
//     target backup's checksum and a mismatch is rejected 422
//     (db_restore_checksum_mismatch) — the second confirmation for this
//     destructive operation.
//   - status: 0=queued 1=running 2=done 3=failed. BackupJob/RestoreJob claim by
//     conditional UPDATE WHERE id=? AND status=0 (idempotent), so at-least-once
//     queue delivery never double-runs a task.
//   - No foreign keys (source_backup_id/pre_backup_id soft-reference this
//     table's own id) and no soft-delete column (D16 ledger tables are
//     hard-deleted) — matching the repository-wide conventions.
//
// # Version
//
// The v11 Phinx version 20260918001201 predates the already-applied head
// (update 20260925000104) and would be a backward gap-fill, so — like
// service/schema/annex, themedisplay and annex_tool_execution — this slice uses
// a strictly-greater ledger-ordering-only continuation version (20260925000107).
// The earlier server/service/jobs/backup/migrations.go slice chose
// 20260922000103 (the then-next after buffer_flush_log), which is now stale: it
// is a backward gap-fill relative to the head and collides with
// server/service/jobs/annex's 20260922000103; it is not wired into
// businessMigrations and is superseded by this slice. Cross-reference to v11 is
// by table shape and migration name, not by ledger version number. The
// integrator owns the final serial numbering (编号保留给整合人) and renumbers on
// collision without changing this DDL.
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the backup/restore write path (BackupTaskService / BackupJob / RestoreJob
//     in server/service/jobs/backup) that appends and mutates rows;
//   - the db.backup / db.restore queue consumers and the object-storage sink
//     (RustFS, real integration pending);
//   - data_replace_task / db_sql_log / failed_jobs (other D16 tables with their
//     own migrations);
//   - registering this slice into initialize.businessMigrations (serial wiring).
package db_backup_task

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the db_backup_task table, a strictly-greater
// continuation after the already-wired head (update 20260925000104) and after
// themedisplay (20260925000105) / annex (20260925000106). It does NOT mirror
// the v11 Phinx number 20260918001201 — that number predates the head and would
// be a backward gap-fill. Cross-reference to v11 is by table shape and
// migration name.
const Version = 20260925000107

// migrationName mirrors the v11 migration class name (CreateDbBackupTaskTable).
const migrationName = "create_db_backup_task_table"

// backupTaskUp is the MySQL 8.4 DDL for db_backup_task, structurally identical
// to v11 database/migrations/20260918001201_create_db_backup_task_table.php
// with the volumes (20261008160301, after object_key) and tables
// (20261010083501, after type) ALTERs merged in:
//
//	PK id (unsigned bigint auto-increment)
//	type tinyint unsigned not null default 0            (0=backup 1=restore)
//	tables text null (issue #835, JSON 数组, NULL=全部)
//	status tinyint unsigned not null default 0         (0/1/2/3)
//	source_backup_id bigint unsigned null (soft self-ref)
//	pre_backup_id bigint unsigned null (soft self-ref)
//	object_key varchar(255) null
//	volumes int unsigned not null default 1            (issue #603)
//	size_bytes bigint unsigned null
//	checksum varchar(64) null (sha256 十六进制小写)
//	table_count int unsigned null
//	row_count bigint unsigned null
//	error_message text null
//	created_at/updated_at/started_at/finished_at datetime null
//	KEY idx_status(status), KEY idx_type_created(type, created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply is self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var backupTaskUp = []string{
	`CREATE TABLE IF NOT EXISTS db_backup_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  type TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务类型 0=backup 1=restore',
  tables TEXT NULL DEFAULT NULL COMMENT '只备份这些表（JSON 数组），NULL=全部（issue #835）',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务状态 0=queued 1=running 2=done 3=failed',
  source_backup_id BIGINT UNSIGNED NULL DEFAULT NULL COMMENT 'type=restore 时，被还原的目标备份任务 id -> db_backup_task.id',
  pre_backup_id BIGINT UNSIGNED NULL DEFAULT NULL COMMENT 'type=restore 时，还原前自动生成的预备份任务 id -> db_backup_task.id',
  object_key VARCHAR(255) NULL DEFAULT NULL COMMENT '对象存储内的备份文件 key（type=backup 且 status=done 才有值）',
  volumes INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '备份卷数（issue #603）',
  size_bytes BIGINT UNSIGNED NULL DEFAULT NULL COMMENT '备份文件大小（字节）',
  checksum VARCHAR(64) NULL DEFAULT NULL COMMENT '备份文件 sha256 校验和（十六进制小写 64 字符）',
  table_count INT UNSIGNED NULL DEFAULT NULL COMMENT '备份/还原涉及的表数量',
  row_count BIGINT UNSIGNED NULL DEFAULT NULL COMMENT '备份/还原涉及的行数',
  error_message TEXT NULL DEFAULT NULL COMMENT '失败原因（含网络错误分类文案）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '登记时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  started_at DATETIME NULL DEFAULT NULL COMMENT '开始处理时间',
  finished_at DATETIME NULL DEFAULT NULL COMMENT '结束时间（成功或失败）',
  PRIMARY KEY (id),
  KEY idx_status (status),
  KEY idx_type_created (type, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='数据库备份／还原任务（状态机 + 对象存储位置 + 校验和）'`,
}

// backupTaskDown undoes the db_backup_task table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var backupTaskDown = []string{
	`DROP TABLE IF EXISTS db_backup_task`,
}

// Migrations returns the D16 db_backup_task migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      backupTaskUp,
			Down:    backupTaskDown,
		},
	}
}
