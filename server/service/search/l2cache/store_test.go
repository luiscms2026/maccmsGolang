// Regression tests for the GORM Store adapter (store.go): the real Service is
// driven over the SQLite-backed Store against an actual `vod_search` table,
// proving the SQL-level semantics the pure-logic tests model with a mutex —
// the in-place `hit_count = hit_count + 1`, the INSERT ... ON DUPLICATE KEY
// UPDATE, and the `updated_at <= cutoff` physical delete. Only synthetic data
// in t.TempDir() is used; no network, MySQL or real data is involved.
package l2cache

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newSQLiteService opens a temp-file SQLite database with the `vod_search`
// table shape (mirroring the migration's columns; result_ids is TEXT here since
// SQLite has no native JSON type) and returns the real Service wired to the
// GORM Store adapter.
func newSQLiteService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "l2cache.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)

	if err := db.Exec(`
		CREATE TABLE vod_search (
			search_key   TEXT PRIMARY KEY,
			word         TEXT NOT NULL DEFAULT '',
			field        TEXT NOT NULL DEFAULT '',
			hit_count    INTEGER NOT NULL DEFAULT 0,
			result_count INTEGER NOT NULL DEFAULT 0,
			result_ids   TEXT,
			last_hit_at  DATETIME,
			updated_at   DATETIME
		)
	`).Error; err != nil {
		t.Fatalf("create vod_search: %v", err)
	}
	return New(NewGormStore(db)), db
}

func readRow(t *testing.T, db *gorm.DB, key string) vodSearchRow {
	t.Helper()
	var m vodSearchRow
	if err := db.Where("search_key = ?", key).First(&m).Error; err != nil {
		t.Fatalf("read vod_search row: %v", err)
	}
	return m
}

func TestGormStoreUpsertThenHitIncrement(t *testing.T) {
	ctx := context.Background()
	svc, db := newSQLiteService(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	if err := svc.Write(ctx, "hello", ProfileNative, "", []ResultID{{Mid: 1, ID: 10}, {Mid: 12, ID: 3}}, now); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// First hit (fresh) increments in place.
	if _, hit, err := svc.Read(ctx, "hello", ProfileNative, "", 10, now.Add(time.Minute)); err != nil || !hit {
		t.Fatalf("Read fresh = hit %v err %v", hit, err)
	}
	// Second hit.
	if _, hit, err := svc.Read(ctx, "hello", ProfileNative, "", 10, now.Add(2*time.Minute)); err != nil || !hit {
		t.Fatalf("Read fresh #2 = hit %v err %v", hit, err)
	}

	m := readRow(t, db, Key("hello", ProfileNative, ""))
	if m.HitCount != 3 {
		t.Fatalf("hit_count = %d, want 3 (insert 1 + two SQL in-place increments)", m.HitCount)
	}
	if string(m.ResultIDs) != `[{"mid":1,"id":10},{"mid":12,"id":3}]` {
		t.Fatalf("result_ids = %s", m.ResultIDs)
	}
}

func TestGormStoreUpsertConflictIncrements(t *testing.T) {
	ctx := context.Background()
	svc, db := newSQLiteService(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	if err := svc.Write(ctx, "w", ProfileNative, "", []ResultID{{Mid: 1, ID: 1}}, now); err != nil {
		t.Fatalf("Write 1: %v", err)
	}
	// Conflict upsert: overwrites cache columns and increments hit_count.
	if err := svc.Write(ctx, "w", ProfileNative, "", []ResultID{{Mid: 2, ID: 2}}, now.Add(time.Minute)); err != nil {
		t.Fatalf("Write 2: %v", err)
	}

	m := readRow(t, db, Key("w", ProfileNative, ""))
	if m.HitCount != 2 {
		t.Fatalf("hit_count = %d, want 2 (insert 1 + conflict increment)", m.HitCount)
	}
	if m.ResultCount != 1 || string(m.ResultIDs) != `[{"mid":2,"id":2}]` {
		t.Fatalf("row = %+v, want refreshed result_ids/result_count", m)
	}
}

func TestGormStoreConcurrentIncrementDoesNotLoseCounts(t *testing.T) {
	ctx := context.Background()
	svc, db := newSQLiteService(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	if err := svc.Write(ctx, "hot", ProfileNative, "", []ResultID{{Mid: 1, ID: 1}}, now); err != nil {
		t.Fatalf("Write: %v", err)
	}

	const n = 50
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := svc.Read(ctx, "hot", ProfileNative, "", 10, now); err != nil {
				t.Errorf("Read: %v", err)
			}
		}()
	}
	wg.Wait()

	m := readRow(t, db, Key("hot", ProfileNative, ""))
	if m.HitCount != int64(n+1) {
		t.Fatalf("hit_count = %d, want %d (SQL in-place increment must not lose concurrent counts)", m.HitCount, n+1)
	}
}

func TestGormStoreDeleteExpired(t *testing.T) {
	ctx := context.Background()
	svc, db := newSQLiteService(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	write := func(word string, updatedAt time.Time, id int32) {
		if err := svc.Write(ctx, word, ProfileNative, "", []ResultID{{Mid: 1, ID: id}}, updatedAt); err != nil {
			t.Fatalf("Write(%s): %v", word, err)
		}
	}
	write("fresh", now.Add(-time.Minute), 1)
	write("boundary", now.Add(-10*time.Minute), 2)
	write("older", now.Add(-11*time.Minute), 3)

	n, err := svc.ClearExpired(ctx, 10, now)
	if err != nil {
		t.Fatalf("ClearExpired: %v", err)
	}
	if n != 2 {
		t.Fatalf("deleted %d, want 2", n)
	}

	var count int64
	if err := db.Model(&vodSearchRow{}).Where("search_key = ?", Key("fresh", ProfileNative, "")).Count(&count).Error; err != nil {
		t.Fatalf("count fresh: %v", err)
	}
	if count != 1 {
		t.Fatalf("fresh row must survive")
	}
	for _, w := range []string{"boundary", "older"} {
		var c int64
		if err := db.Model(&vodSearchRow{}).Where("search_key = ?", Key(w, ProfileNative, "")).Count(&c).Error; err != nil {
			t.Fatalf("count %s: %v", w, err)
		}
		if c != 0 {
			t.Fatalf("row %q must be physically deleted", w)
		}
	}
}
