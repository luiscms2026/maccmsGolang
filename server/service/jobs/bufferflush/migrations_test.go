package bufferflush

import (
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestMigrationsCreateBufferFlushLog 锁定迁移：单一版本、严格升序（在 schedule
// 20260922000101 之后，不占用既有编号）、建表 DDL 含 (batch_id, chunk_no) 复合
// 主键、members JSON、cleaned_at 与三条索引，且可回滚。
func TestMigrationsCreateBufferFlushLog(t *testing.T) {
	ms := Migrations()
	if len(ms) != 1 {
		t.Fatalf("Migrations() len = %d, want 1", len(ms))
	}
	m := ms[0]
	if m.Version != BufferFlushLogVersion {
		t.Fatalf("version = %d, want %d", m.Version, BufferFlushLogVersion)
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Migrations() invalid: %v", err)
	}
	if m.Version <= 20260922000101 {
		t.Fatalf("version %d must be strictly greater than schedule 20260922000101", m.Version)
	}

	ddl := strings.Join(m.Up, "\n")
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS buffer_flush_log",
		"PRIMARY KEY (batch_id, chunk_no)",
		"`rows` INT UNSIGNED", // rows 是 MySQL 保留字，必须反引号引用
		"members JSON",
		"cleaned_at DATETIME",
		"KEY idx_name_cleaned (name, cleaned_at)",
		"KEY idx_cleaned (cleaned_at)",
		"KEY idx_created (created_at)",
	} {
		if !strings.Contains(ddl, want) {
			t.Fatalf("Up DDL 缺 %q", want)
		}
	}
	if len(m.Down) == 0 || !strings.Contains(strings.Join(m.Down, "\n"), "DROP TABLE IF EXISTS buffer_flush_log") {
		t.Fatalf("Down 未撤销 buffer_flush_log: %v", m.Down)
	}
}
