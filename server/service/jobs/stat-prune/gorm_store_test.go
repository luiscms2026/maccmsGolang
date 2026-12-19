package statprune

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// statPruneSchemaDDL is the SQLite double of the v11 stat_session / stat_pv /
// stat_event tables, matching the ops-domain shapes (datetimes stored as TEXT
// in SQLite; the GORM adapter always renders the DELETE threshold as the
// fixed-width "Y-m-d H:i:s" text, so the comparison works lexicographically
// against this double and against a real MySQL DATETIME column alike).
var statPruneSchemaDDL = []string{
	`CREATE TABLE stat_session (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		first_source TEXT,
		device_category TEXT,
		ip_truncated TEXT,
		started_at TEXT,
		ended_at TEXT
	)`,
	`CREATE TABLE stat_pv (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		route TEXT NOT NULL,
		content_ref TEXT NOT NULL,
		created_at TEXT
	)`,
	`CREATE TABLE stat_event (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		event_name TEXT NOT NULL,
		properties TEXT,
		created_at TEXT
	)`,
}

// newTestDB opens a temp-file SQLite database (unique per test) with the
// synthetic schema.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "statprune.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, ddl := range statPruneSchemaDDL {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func insertSession(t *testing.T, db *gorm.DB, sessionID, endedAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_session (session_id, first_source, device_category, ip_truncated, started_at, ended_at) VALUES (?, ?, ?, ?, ?, ?)`,
		sessionID, "", "desktop", "10.0.0.1", endedAt, endedAt,
	).Error; err != nil {
		t.Fatalf("insert stat_session: %v", err)
	}
}

func insertPV(t *testing.T, db *gorm.DB, sessionID, createdAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_pv (session_id, route, content_ref, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, "/", "", createdAt,
	).Error; err != nil {
		t.Fatalf("insert stat_pv: %v", err)
	}
}

func insertEvent(t *testing.T, db *gorm.DB, sessionID, createdAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_event (session_id, event_name, properties, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, "click", "{}", createdAt,
	).Error; err != nil {
		t.Fatalf("insert stat_event: %v", err)
	}
}

func countRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// TestGormStoreDeletesOlderThanThreshold locks the real SQL: each table is
// pruned by its own time column, strictly before the threshold.
func TestGormStoreDeletesOlderThanThreshold(t *testing.T) {
	db := newTestDB(t)
	insertSession(t, db, "s-old", "2026-01-01 10:00:00") // old
	insertSession(t, db, "s-cut", "2026-01-15 12:00:00") // == threshold, kept
	insertPV(t, db, "s-old", "2026-01-01 10:00:00")      // old
	insertPV(t, db, "s-cut", "2026-01-16 00:00:00")      // after, kept
	insertEvent(t, db, "s-old", "2026-01-01 10:00:00")   // old
	insertEvent(t, db, "s-cut", "2026-01-15 12:00:00")   // == threshold, kept

	store := NewGormStore(db)
	before := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

	session, err := store.DeleteSessionsOlderThan(context.Background(), before)
	if err != nil {
		t.Fatalf("DeleteSessionsOlderThan: %v", err)
	}
	pv, err := store.DeletePvsOlderThan(context.Background(), before)
	if err != nil {
		t.Fatalf("DeletePvsOlderThan: %v", err)
	}
	event, err := store.DeleteEventsOlderThan(context.Background(), before)
	if err != nil {
		t.Fatalf("DeleteEventsOlderThan: %v", err)
	}
	if session != 1 || pv != 1 || event != 1 {
		t.Fatalf("deleted = session:%d pv:%d event:%d, want all 1", session, pv, event)
	}
	if got := countRows(t, db, "stat_session"); got != 1 {
		t.Fatalf("stat_session rows = %d, want 1", got)
	}
	if got := countRows(t, db, "stat_pv"); got != 1 {
		t.Fatalf("stat_pv rows = %d, want 1", got)
	}
	if got := countRows(t, db, "stat_event"); got != 1 {
		t.Fatalf("stat_event rows = %d, want 1", got)
	}
}

// TestGormPruneEndToEnd runs the whole Service over the GORM adapter with a
// frozen clock and asserts the three tables are pruned by their own columns.
func TestGormPruneEndToEnd(t *testing.T) {
	db := newTestDB(t)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

	// ~106 days old → deleted at 90d; 5 days old → kept.
	insertSession(t, db, "s1", "2025-10-01 00:00:00")
	insertSession(t, db, "s2", "2026-01-10 00:00:00")
	insertPV(t, db, "s1", "2025-10-01 00:00:00")
	insertPV(t, db, "s2", "2026-01-10 00:00:00")
	insertEvent(t, db, "s1", "2025-10-01 00:00:00")
	insertEvent(t, db, "s2", "2026-01-10 00:00:00")

	svc := New(NewGormStore(db), WithClock(func() time.Time { return now }))
	res, err := svc.Run(context.Background(), nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Session != 1 || res.PV != 1 || res.Event != 1 {
		t.Fatalf("Run = %+v, want Session=1 PV=1 Event=1", res)
	}
	for _, tbl := range []string{"stat_session", "stat_pv", "stat_event"} {
		if got := countRows(t, db, tbl); got != 1 {
			t.Fatalf("%s rows = %d, want 1", tbl, got)
		}
	}
}
