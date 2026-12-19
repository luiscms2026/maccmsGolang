// TestD04 is the D04 domain acceptance entry for the search:cache-clear command
// slice (docs/AGENTS.md requires a TestDxx entry per slice; run with
// `go test ./service/jobs/search-cache-clear/ -run '^TestD04$' -count=1 -v`).
// It reproduces the v11 SearchCacheTest acceptance ("search:cache-clear 清掉
// 过期行，不误删未过期行" — tests/Feature/SearchCacheTest.php:114-156) end to
// end against the real GORM Store: with cache_minutes=5, a fresh row
// (updated_at=now) survives, an expired row (updated_at=now-10min) and a row
// sitting exactly on the cutoff are physically deleted, and the command output
// reports the count.
package searchcacheclear

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openVodSearchDB opens a temp-file SQLite database with the `vod_search` table
// shape (mirroring the migration columns; result_ids is TEXT since SQLite has
// no native JSON type) and returns the raw handle for seeding/asserting.
func openVodSearchDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "searchcacheclear.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	return db
}

// seedVodSearch inserts one vod_search row with the given identity and
// updated_at (the only column the command's expiry boundary reads). The
// result_ids payload is irrelevant to the clear path, so '[]' suffices.
func seedVodSearch(t *testing.T, db *gorm.DB, searchKey, word string, updatedAt time.Time) {
	t.Helper()
	if err := db.Exec(`
		INSERT INTO vod_search (search_key, word, field, hit_count, result_count, result_ids, last_hit_at, updated_at)
		VALUES (?, ?, 'name|sub|en', 1, 0, '[]', ?, ?)
	`, searchKey, word, updatedAt, updatedAt).Error; err != nil {
		t.Fatalf("seed vod_search: %v", err)
	}
}

func countVodSearch(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM vod_search").Scan(&n).Error; err != nil {
		t.Fatalf("count vod_search: %v", err)
	}
	return n
}

func existsVodSearch(t *testing.T, db *gorm.DB, searchKey string) bool {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM vod_search WHERE search_key = ?", searchKey).Scan(&n).Error; err != nil {
		t.Fatalf("count vod_search row: %v", err)
	}
	return n > 0
}

func TestD04(t *testing.T) {
	ctx := context.Background()

	t.Run("G03/search_cache_clear_deletes_only_expired_rows", func(t *testing.T) {
		now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
		db := openVodSearchDB(t)

		// v11 SearchCacheTest: cache_minutes=5; fresh row at now survives, a
		// row at now-10min expires. Add a row exactly on the 5-minute cutoff to
		// pin the `updated_at <= cutoff` boundary.
		seedVodSearch(t, db, "fresh", "fresh", now)
		seedVodSearch(t, db, "expired", "expired", now.Add(-10*time.Minute))
		seedVodSearch(t, db, "boundary", "boundary", now.Add(-5*time.Minute))

		cmd := New(db, 5, WithClock(func() time.Time { return now }))
		res, err := cmd.Clear(ctx)
		if err != nil {
			t.Fatalf("Clear: %v", err)
		}
		if res.Deleted != 2 {
			t.Fatalf("Clear deleted %d, want 2 (expired + on-cutoff boundary)", res.Deleted)
		}
		if existsVodSearch(t, db, "fresh") == false {
			t.Fatalf("fresh row must survive")
		}
		if existsVodSearch(t, db, "expired") {
			t.Fatalf("expired row (updated_at <= cutoff) must be physically deleted")
		}
		if existsVodSearch(t, db, "boundary") {
			t.Fatalf("boundary row (updated_at == cutoff) must be deleted (<= boundary)")
		}
		if n := countVodSearch(t, db); n != 1 {
			t.Fatalf("vod_search count after clear = %d, want 1", n)
		}
		if got := res.Output(); got != "已清理 2 行过期搜索缓存" {
			t.Fatalf("Output = %q, want the v11 command line", got)
		}
	})
}
