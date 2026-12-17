package backup

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixedNow 是测试固定时钟（UTC）。
var fixedNow = time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC)

// enqueueCall 记录一次队列投递。
type enqueueCall struct {
	queue   string
	payload string
}

// recordingEnqueuer 返回记录投递的 Enqueuer。
func recordingEnqueuer(calls *[]enqueueCall) Enqueuer {
	return func(_ context.Context, queue string, payload []byte) error {
		*calls = append(*calls, enqueueCall{queue: queue, payload: string(payload)})
		return nil
	}
}

// openTestDB 打开 temp 文件 SQLite，`_txlock=immediate` 在 BEGIN 即取写锁（最接近
// MySQL 行锁的 SQLite 语义）、busy_timeout 让并发事务等待而非失败，使条件更新的
// 并发语义被真实演练。所有数据为合成数据，文件在 t.TempDir()。
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "backup.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&Task{}); err != nil {
		t.Fatalf("migrate db_backup_task: %v", err)
	}
	return db
}

// newTestService 构建一个装配了内存对象存储与成功投递 enqueuer 的 Service。
func newTestService(t *testing.T) (*BackupTaskService, *gorm.DB, *MemoryObjectStore) {
	t.Helper()
	db := openTestDB(t)
	objects := NewMemoryObjectStore()
	svc := New(db, objects, func(_ context.Context, _ string, _ []byte) error { return nil }, WithNow(func() time.Time { return fixedNow }))
	return svc, db, objects
}

func ctx() context.Context { return context.Background() }

// countRows 返回 db_backup_task 的总行数（测试断言"无新增还原行"用）。
func countRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&Task{}).Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

// countType 返回指定 type 的行数。
func countType(t *testing.T, db *gorm.DB, typ TaskType) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&Task{}).Where("type = ?", typ).Count(&n).Error; err != nil {
		t.Fatalf("count type %d: %v", typ, err)
	}
	return n
}

// getTask 读出一行（测试助手）。
func getTask(t *testing.T, db *gorm.DB, id uint64) Task {
	t.Helper()
	var row Task
	if err := db.First(&row, id).Error; err != nil {
		t.Fatalf("get task %d: %v", id, err)
	}
	return row
}
