package schedule

import (
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestMigrationsSeedsEveryRegistryKey 锁定迁移播种与注册表一致：Migrations() 返回
// 单一版本（create_schedule_tables），其 Up 含两张表 DDL 与一条按
// DefaultRegistry().Keys() 播种 schedule_lock 的 INSERT IGNORE（每个 key 一行）。
// 这是 v11「schedule_lock 由迁移按 ScheduleRegistry::keys() 播种」不变量的 Go 侧
// 对应（ScheduleService::trigger 对缺锁行抛 RuntimeException）。
func TestMigrationsSeedsEveryRegistryKey(t *testing.T) {
	ms := Migrations()
	if len(ms) != 1 {
		t.Fatalf("Migrations() len = %d, want 1", len(ms))
	}
	m := ms[0]
	if m.Version != ScheduleTablesVersion {
		t.Fatalf("version = %d, want %d", m.Version, ScheduleTablesVersion)
	}
	if m.Name != scheduleTablesName {
		t.Fatalf("name = %q, want %q", m.Name, scheduleTablesName)
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Migrations() invalid: %v", err)
	}

	// 前两条是两张表的 CREATE，其余是播种语句。
	if len(m.Up) < 3 {
		t.Fatalf("Up statements = %d, want >= 3 (2 DDL + seed)", len(m.Up))
	}
	if !strings.Contains(m.Up[0], "CREATE TABLE IF NOT EXISTS schedule_run") {
		t.Fatalf("Up[0] 不是 schedule_run 建表: %q", m.Up[0])
	}
	if !strings.Contains(m.Up[1], "CREATE TABLE IF NOT EXISTS schedule_lock") {
		t.Fatalf("Up[1] 不是 schedule_lock 建表: %q", m.Up[1])
	}

	seed := strings.Join(m.Up[2:], "\n")
	if !strings.Contains(seed, "INSERT IGNORE INTO schedule_lock") {
		t.Fatalf("播种语句非 INSERT IGNORE: %q", seed)
	}
	for _, k := range DefaultRegistry().Keys() {
		if !strings.Contains(seed, "'"+k+"'") {
			t.Fatalf("播种缺少 key %q", k)
		}
	}
	// enabled 列已并入建表 DDL（16-jobs.md 合并 ALTER）。
	if !strings.Contains(m.Up[1], "enabled TINYINT UNSIGNED NOT NULL DEFAULT 1") {
		t.Fatalf("schedule_lock 建表缺 enabled 列（合并 ALTER）: %q", m.Up[1])
	}
}

// TestMigrationsDownReversible 锁定迁移可回滚：Down 撤销两张表。
func TestMigrationsDownReversible(t *testing.T) {
	ms := Migrations()
	if len(ms[0].Down) == 0 {
		t.Fatal("schedule migration has no Down (not reversible)")
	}
	joined := strings.Join(ms[0].Down, "\n")
	if !strings.Contains(joined, "DROP TABLE IF EXISTS schedule_lock") ||
		!strings.Contains(joined, "DROP TABLE IF EXISTS schedule_run") {
		t.Fatalf("Down 未撤销两张表: %q", joined)
	}
}
