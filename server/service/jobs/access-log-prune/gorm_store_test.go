package accesslogprune

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// accessLogSchemaDDL is the SQLite-compatible rendering of the v11 `access_log`
// table (the production MySQL DDL lives in the D15 migration; SQLite rejects
// MySQL ENGINE/COMMENT/UNSIGNED/KEY syntax, so this is a faithful translation).
// created_at is nullable exactly like v11 — the property the GormStore relies
// on for `created_at < ?` to skip NULL rows.
var accessLogSchemaDDL = `CREATE TABLE access_log (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	method TEXT NOT NULL,
	path TEXT NOT NULL,
	status_code INTEGER NOT NULL,
	ip TEXT NOT NULL,
	is_admin INTEGER NOT NULL DEFAULT 0,
	created_at TEXT
)`

func newSQLiteStore(t *testing.T) (*GormStore, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(accessLogSchemaDDL).Error; err != nil {
		t.Fatalf("create schema: %v", err)
	}
	return NewGormStore(db), db
}

func seedSQLRow(t *testing.T, db *gorm.DB, createdAt *string) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO access_log (method, path, status_code, ip, is_admin, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		"GET", "/", 200, "203.0.113.1", 0, createdAt,
	).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
}

// TestGormStoreDeleteOlderThanStrictLessThan locks the real SQL path: only the
// strictly-older row is deleted; the row exactly at the threshold second, a row
// inside the window, and a NULL created_at row all survive. This mirrors v11
// `DELETE ... WHERE created_at < ?` against the nullable datetime column.
func TestGormStoreDeleteOlderThanStrictLessThan(t *testing.T) {
	store, db := newSQLiteStore(t)
	cutoff := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	over := cutoff.Add(-time.Second).Format(DateTimeLayout)  // 1s older → deleted
	exact := cutoff.Format(DateTimeLayout)                   // exactly threshold → survives
	inside := cutoff.Add(time.Second).Format(DateTimeLayout) // inside → survives

	seedSQLRow(t, db, &over)
	seedSQLRow(t, db, &exact)
	seedSQLRow(t, db, &inside)
	seedSQLRow(t, db, nil) // NULL created_at → survives

	n, err := store.DeleteOlderThan(context.Background(), cutoff)
	if err != nil {
		t.Fatalf("DeleteOlderThan: %v", err)
	}
	if n != 1 {
		t.Fatalf("DeleteOlderThan deleted = %d, want 1 (only the strictly-older row)", n)
	}

	type createdRow struct {
		CreatedAt *string
	}
	var remaining []createdRow
	if err := db.Raw("SELECT created_at FROM access_log ORDER BY id").Scan(&remaining).Error; err != nil {
		t.Fatalf("query remaining: %v", err)
	}
	if len(remaining) != 3 {
		t.Fatalf("remaining rows = %d (%v), want 3 (exact, inside, NULL survive)", len(remaining), remaining)
	}
	// The first surviving row is the exact-threshold row, the second is the
	// inside-window row, the third is the NULL row.
	if remaining[0].CreatedAt == nil || *remaining[0].CreatedAt != exact {
		t.Fatalf("remaining[0] = %v, want %q", remaining[0].CreatedAt, exact)
	}
	if remaining[1].CreatedAt == nil || *remaining[1].CreatedAt != inside {
		t.Fatalf("remaining[1] = %v, want %q", remaining[1].CreatedAt, inside)
	}
	if remaining[2].CreatedAt != nil {
		t.Fatalf("remaining[2] = %v, want nil (NULL created_at survives)", remaining[2].CreatedAt)
	}
}

// TestGormStoreNilDBFailsClosed pins that a mis-wired GormStore (nil db) fails
// closed instead of panicking.
func TestGormStoreNilDBFailsClosed(t *testing.T) {
	_, err := NewGormStore(nil).DeleteOlderThan(context.Background(), fixedNow)
	if err == nil {
		t.Fatal("GormStore(nil).DeleteOlderThan err = nil, want a non-nil error (fail-closed)")
	}
}
