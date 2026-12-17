// Package backup 的版本化迁移切片：db_backup_task 表（备份/还原共用状态机表）。
// 由 F00 版本账本（service/schema/versionledger）显式 DDL 管理，不经 GORM
// AutoMigrate——与 service/schema/openapp、adminbootstrap、jobs/schedule、
// jobs/bufferflush 同一套账本理由：AutoMigrate 无版本账本、不可回滚，且会漂移出
// v11 结构。
//
// DDL 结构对齐 v11 database/migrations/20260918001201_create_db_backup_task_table.php，
// 并把后续两条 ALTER 按 16-jobs.md「H 节合并 ALTER」直接并入建表 DDL：
//   - 20261008160301_add_volumes_to_db_backup_task.php（volumes INT UNSIGNED 默认 1）；
//   - 20261010083501_add_tables_to_db_backup_task.php（tables TEXT 可空，JSON 数组）。
//
// 版本号：v11 的 Phinx 版本 20260918001201 早于本账本已应用 open_app
// （20260920000101）与 adminbootstrap（20260921xxxxxx）、schedule
// （20260922000101）、bufferflush（20260922000102），而 versionledger 要求严格
// 升序；因此 Go 侧使用延续版本 20260922000103（仅账本排序用途，不改变 v11 结构
// 对照）。
//
// 整合人（initialize/schema_migration.go 的 businessMigrations）把 Migrations()
// 追加到 bufferflush 之后；本包只提供切片，不自行应用。
package backup

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// BackupTablesVersion 是 db_backup_task 的账本版本。它必须是 businessMigrations
// 有序列表中的下一版（严格大于 bufferflush 的 20260922000102）。
const BackupTablesVersion = 20260922000103

const backupTablesName = "create_db_backup_task_table"

// dbBackupTaskUp 是 db_backup_task 的 MySQL 8.4 DDL，结构对齐 v11 三份迁移合并：
// id 自增主键、type（0=backup 1=restore）、tables（JSON 数组或 NULL）、status
// （0/1/2/3）、source_backup_id/pre_backup_id（软引用本表自身）、object_key、
// volumes（默认 1，已合并 ALTER）、size_bytes、checksum（sha256 十六进制 64 字符）、
// table_count、row_count、error_message、created_at/updated_at/started_at/finished_at；
// 索引 idx_status(status)、idx_type_created(type, created_at)。不加外键（与全仓库
// 风格一致）。
var dbBackupTaskUp = []string{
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

// dbBackupTaskDown 撤销整份迁移（可回滚）。
var dbBackupTaskDown = []string{
	`DROP TABLE IF EXISTS db_backup_task`,
}

// Migrations 返回 D16 backup 的版本化迁移（单一版本，建 db_backup_task 表），
// 升序排在 open_app / adminbootstrap / schedule / bufferflush 之后。整合人把结果
// 追加进有序列表并用 versionledger.Service.Up 应用；表由显式 DDL 创建，绝不
// AutoMigrate。
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: BackupTablesVersion,
			Name:    backupTablesName,
			Up:      dbBackupTaskUp,
			Down:    dbBackupTaskDown,
		},
	}
}
