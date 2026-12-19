package alertprune

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal SQLite-compatible rendering of the v11 `alert_event`
// table needed for the prune regression tests. Only the identity and the
// retention timestamp are exercised by the conditional DELETE; the remaining
// columns are the alert slice's concern and are deliberately not reproduced
// here. `created_at` is TEXT so the `created_at < ?` string comparison mirrors
// v11's `where('created_at', '<', $threshold)` exactly.
var schemaDDL = []string{
	`CREATE TABLE alert_event (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at TEXT NOT NULL
	)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic alert_event
// schema.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "alert-prune.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema (%q): %v", s, err)
		}
	}
	return db
}

// seedEvent inserts one alert_event row with the given created_at and returns
// its id.
func seedEvent(t *testing.T, db *gorm.DB, created time.Time) int64 {
	t.Helper()
	res := db.Exec("INSERT INTO alert_event (created_at) VALUES (?)", created.Format(createdLayout))
	if res.Error != nil {
		t.Fatalf("seed alert_event: %v", res.Error)
	}
	return res.RowsAffected // 1 for a fresh insert
}

// countEvents returns the number of alert_event rows in the database.
func countEvents(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM alert_event").Scan(&n).Error; err != nil {
		t.Fatalf("count alert_event: %v", err)
	}
	return n
}

// TestGormDeleteEventsOlderThan locks the real conditional DELETE over SQLite:
// only rows strictly older than the cutoff are removed, a row exactly at the
// cutoff survives, and RowsAffected is the exact deleted count.
func TestGormDeleteEventsOlderThan(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)

	seedEvent(t, db, fixedNow.Add(-2*24*time.Hour)) // over-age → deleted
	seedEvent(t, db, fixedNow.Add(-24*time.Hour))   // exactly the 1-day cutoff → survives
	seedEvent(t, db, fixedNow.Add(-time.Hour))      // inside window → survives

	threshold := fixedNow.Add(-24 * time.Hour)
	deleted, err := store.DeleteEventsOlderThan(context.Background(), threshold)
	if err != nil {
		t.Fatalf("DeleteEventsOlderThan: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("DeleteEventsOlderThan deleted = %d, want 1", deleted)
	}
	if n := countEvents(t, db); n != 2 {
		t.Fatalf("alert_event rows after delete = %d, want 2", n)
	}
}

// TestGormDeleteNoRowsAffected locks the empty-pass contract: when no row is
// over-age the delete reports 0 affected rows (not an error and not a fake
// positive).
func TestGormDeleteNoRowsAffected(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)

	seedEvent(t, db, fixedNow.Add(-time.Hour)) // inside window → survives

	deleted, err := store.DeleteEventsOlderThan(context.Background(), fixedNow.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("DeleteEventsOlderThan: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("DeleteEventsOlderThan deleted = %d, want 0", deleted)
	}
	if n := countEvents(t, db); n != 1 {
		t.Fatalf("alert_event rows after delete = %d, want 1", n)
	}
}
