package backup

import (
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestMigrationsCreateDbBackupTaskTable 锁定迁移：Migrations() 返回单一版本
// create_db_backup_task_table，其 Up 是 db_backup_task 的 MySQL 建表 DDL，已合并
// v11 的 volumes 与 tables 两条 ALTER。
func TestMigrationsCreateDbBackupTaskTable(t *testing.T) {
	ms := Migrations()
	if len(ms) != 1 {
		t.Fatalf("Migrations() len = %d, want 1", len(ms))
	}
	m := ms[0]
	if m.Version != BackupTablesVersion {
		t.Fatalf("version = %d, want %d", m.Version, BackupTablesVersion)
	}
	if m.Name != backupTablesName {
		t.Fatalf("name = %q, want %q", m.Name, backupTablesName)
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Migrations() invalid: %v", err)
	}

	ddl := m.Up[0]
	if !strings.Contains(ddl, "CREATE TABLE IF NOT EXISTS db_backup_task") {
		t.Fatalf("Up[0] 不是 db_backup_task 建表: %q", ddl)
	}
	// 关键列齐备（type/status/object_key/checksum/size_bytes + 合并的 volumes/tables）。
	for _, col := range []string{
		"type TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"tables TEXT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"source_backup_id BIGINT UNSIGNED NULL",
		"pre_backup_id BIGINT UNSIGNED NULL",
		"object_key VARCHAR(255) NULL",
		"volumes INT UNSIGNED NOT NULL DEFAULT 1",
		"size_bytes BIGINT UNSIGNED NULL",
		"checksum VARCHAR(64) NULL",
		"table_count INT UNSIGNED NULL",
		"row_count BIGINT UNSIGNED NULL",
		"error_message TEXT NULL",
	} {
		if !strings.Contains(ddl, col) {
			t.Fatalf("建表缺列 %q: %q", col, ddl)
		}
	}
	// 索引齐备。
	if !strings.Contains(ddl, "KEY idx_status (status)") ||
		!strings.Contains(ddl, "KEY idx_type_created (type, created_at)") {
		t.Fatalf("建表缺索引: %q", ddl)
	}
}

// TestMigrationsDownReversible 锁定迁移可回滚：Down 撤销 db_backup_task 表。
func TestMigrationsDownReversible(t *testing.T) {
	ms := Migrations()
	if len(ms[0].Down) == 0 {
		t.Fatal("backup migration has no Down (not reversible)")
	}
	joined := strings.Join(ms[0].Down, "\n")
	if !strings.Contains(joined, "DROP TABLE IF EXISTS db_backup_task") {
		t.Fatalf("Down 未撤销 db_backup_task: %q", joined)
	}
}
