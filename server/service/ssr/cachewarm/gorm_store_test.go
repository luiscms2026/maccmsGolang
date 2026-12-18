package cachewarm

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database, auto-migrates the
// static_warm_task / static_warm_lock tables from the GORM models, and seeds
// the single lock row (the v11 migration seeds it in up()). All data is
// synthetic and the file lives in t.TempDir().
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cachewarm.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Task{}, &Lock{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if err := db.Create(&Lock{LockKey: lockKey, Status: lockStatusIdle, UpdatedAt: testNow}).Error; err != nil {
		t.Fatalf("seed lock row: %v", err)
	}
	return db
}

func TestGormStoreRegisterTaskTakesLock(t *testing.T) {
	store := NewStore(newTestDB(t))
	ctx := context.Background()
	now := testNow

	first, err := store.RegisterTask(ctx, NewTask{
		URLs:         []string{"/vod/1.html", "/vod/2.html"},
		ForceRefresh: true,
		AdminID:      int64Ptr(1),
		TotalPlanned: 2,
	}, now)
	if err != nil {
		t.Fatalf("first register: %v", err)
	}
	if first.ID != 1 || first.Status != StatusQueued || !first.ForceRefresh {
		t.Fatalf("first = %+v, want id=1 queued force_refresh=true", first)
	}
	if first.TotalPlanned == nil || *first.TotalPlanned != 2 {
		t.Fatalf("total_planned = %v, want 2", first.TotalPlanned)
	}
	if len(first.URLs) != 2 || first.URLs[0] != "/vod/1.html" || first.URLs[1] != "/vod/2.html" {
		t.Fatalf("urls = %v, want the two registered urls", first.URLs)
	}

	// The lock is running now → second register is 422 with no row.
	_, err = store.RegisterTask(ctx, NewTask{URLs: []string{"/vod/3.html"}, TotalPlanned: 1}, now)
	if !errors.Is(err, ErrStaticWarmAlreadyRunning) {
		t.Fatalf("second err = %v, want ErrStaticWarmAlreadyRunning", err)
	}

	// Fail-closed rollback releases the lock and marks the row failed.
	if err := store.MarkRegisterFailed(ctx, first.ID, "static.warm 队列投递失败", now); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	row, err := store.FindTask(ctx, first.ID)
	if err != nil || row == nil || row.Status != StatusFailed || row.ErrorMessage == nil {
		t.Fatalf("after mark failed row = (%+v, %v), want failed with message", row, err)
	}
	if row.FinishedAt == nil {
		t.Fatalf("finished_at = nil, want set")
	}

	// Lock released → a third register succeeds.
	if _, err := store.RegisterTask(ctx, NewTask{URLs: []string{"/vod/4.html"}, TotalPlanned: 1}, now); err != nil {
		t.Fatalf("register after lock release: %v", err)
	}
}

func TestGormStoreMissingLockRowFailsClosed(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "cachewarm.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Task{}, &Lock{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	// No lock row seeded → register must fail (migration not run), not fake
	// success.
	store := NewStore(db)
	if _, err := store.RegisterTask(context.Background(), NewTask{URLs: []string{"/vod/1.html"}, TotalPlanned: 1}, testNow); err == nil {
		t.Fatalf("register without lock row succeeded, want error (fail-closed)")
	}
}

func TestGormStoreFindAndList(t *testing.T) {
	store := NewStore(newTestDB(t))
	ctx := context.Background()
	now := testNow

	// Register, then release the lock so the second register can run.
	if _, err := store.RegisterTask(ctx, NewTask{URLs: []string{"/a"}, TotalPlanned: 1}, now); err != nil {
		t.Fatalf("register 1: %v", err)
	}
	if err := store.MarkRegisterFailed(ctx, 1, "release", now); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	if _, err := store.RegisterTask(ctx, NewTask{URLs: []string{"/b"}, TotalPlanned: 1}, now); err != nil {
		t.Fatalf("register 2: %v", err)
	}

	row, err := store.FindTask(ctx, 2)
	if err != nil || row == nil || row.Status != StatusQueued {
		t.Fatalf("find id=2 = (%+v, %v), want queued row", row, err)
	}
	if got, err := store.FindTask(ctx, 99); err != nil || got != nil {
		t.Fatalf("find id=99 = (%+v, %v), want nil,nil", got, err)
	}

	rows, total, err := store.ListTasks(ctx, 1, 1)
	if err != nil || total != 2 || len(rows) != 1 || rows[0].ID != 2 {
		t.Fatalf("list = (%d rows, %d total, %v), want id desc first page id=2", len(rows), total, err)
	}

	// Round-trip a running row with progress through the JSON urls column.
	planned := 7
	seed := Task{
		Status:       StatusRunning,
		URLs:         []string{"/vod/1.html", "/vod/2.html", "/vod/3.html"},
		TotalPlanned: &planned,
		SuccessCount: 3,
		FailedCount:  0,
		CreatedAt:    now,
	}
	seed = dbCreateTask(t, store, seed)
	got, err := store.FindTask(ctx, seed.ID)
	if err != nil || got == nil || len(got.URLs) != 3 || got.URLs[2] != "/vod/3.html" || got.SuccessCount != 3 {
		t.Fatalf("round-trip = (%+v, %v), want 3 urls and success=3", got, err)
	}
}

// dbCreateTask inserts an arbitrary row through the store's db (test helper for
// the JSON column round-trip) and returns it with its assigned id.
func dbCreateTask(t *testing.T, store Store, row Task) Task {
	t.Helper()
	gs, ok := store.(*gormStore)
	if !ok {
		t.Fatalf("store is not *gormStore")
	}
	if err := gs.db.Create(&row).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	return row
}
