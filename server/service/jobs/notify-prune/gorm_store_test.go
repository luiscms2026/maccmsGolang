package notifyprune

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 notify migration
// (database/migrations/20260910000010_create_notify_tables.php) column shapes:
// notify.id bigint identity, notify.user_id default 0, notify.created_at
// datetime, and notify_read composite primary key (user_id, notify_id). The
// adapter never AutoMigrates; the schema here is test-owned.
var schemaDDL = []string{
	`CREATE TABLE notify (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		type TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL DEFAULT '',
		content TEXT,
		is_read INTEGER NOT NULL DEFAULT 0,
		link TEXT NOT NULL DEFAULT '',
		created_at TEXT
	)`,
	`CREATE INDEX idx_user_read ON notify (user_id, is_read, created_at)`,
	`CREATE INDEX idx_type_time ON notify (type, created_at)`,
	`CREATE TABLE notify_read (
		user_id INTEGER NOT NULL,
		notify_id INTEGER NOT NULL,
		read_at TEXT,
		PRIMARY KEY (user_id, notify_id)
	)`,
	`CREATE INDEX idx_notify ON notify_read (notify_id)`,
}

func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "notify-prune.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedNotify(t *testing.T, db *gorm.DB, id, userID int64, createdAt string) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO notify (id, user_id, type, title, content, is_read, link, created_at) VALUES (?, ?, '', '', '', 0, '', ?)",
		id, userID, createdAt,
	).Error; err != nil {
		t.Fatalf("seed notify %d: %v", id, err)
	}
}

func seedRead(t *testing.T, db *gorm.DB, userID, notifyID int64) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO notify_read (user_id, notify_id, read_at) VALUES (?, ?, '2026-12-20 12:00:00')",
		userID, notifyID,
	).Error; err != nil {
		t.Fatalf("seed read (%d,%d): %v", userID, notifyID, err)
	}
}

func countRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM " + table).Row().Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func notifIDs(t *testing.T, db *gorm.DB) map[int64]bool {
	t.Helper()
	rows, err := db.Raw("SELECT id FROM notify ORDER BY id").Rows()
	if err != nil {
		t.Fatalf("list notify ids: %v", err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan notify id: %v", err)
		}
		out[id] = true
	}
	return out
}

// fixedNow is the wall clock the GormStore adapter tests pin thresholds to
// (the adapter is a pure Store; its tests do not depend on the Pruner's clock).
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func at(daysAgo int) time.Time { return fixedNow.Add(-time.Duration(daysAgo) * 24 * time.Hour) }

// ——— GormStore: ExpiredBroadcastIDs ———

func TestGormStoreExpiredBroadcastIDs(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	seedNotify(t, db, 1, 0, at(100).Format(timeLayout)) // expired broadcast
	seedNotify(t, db, 2, 7, at(100).Format(timeLayout)) // expired targeted (excluded)
	seedNotify(t, db, 3, 0, at(1).Format(timeLayout))   // fresh broadcast
	seedNotify(t, db, 4, 0, at(90).Format(timeLayout))  // expired broadcast (later id)

	ids, err := s.ExpiredBroadcastIDs(ctx, at(30))
	if err != nil {
		t.Fatalf("ExpiredBroadcastIDs: %v", err)
	}
	// Only broadcasts older than 30 days, ascending by id: [1, 4].
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 4 {
		t.Fatalf("ExpiredBroadcastIDs = %v, want [1 4]", ids)
	}
}

// ——— GormStore: DeleteReadsByNotifies ———

func TestGormStoreDeleteReadsByNotifies(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	seedRead(t, db, 7, 1)
	seedRead(t, db, 8, 1)
	seedRead(t, db, 7, 2) // must survive

	deleted, err := s.DeleteReadsByNotifies(ctx, []int64{1})
	if err != nil {
		t.Fatalf("DeleteReadsByNotifies: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteReadsByNotifies deleted = %d, want 2", deleted)
	}
	if n := countRows(t, db, "notify_read"); n != 1 {
		t.Fatalf("notify_read rows = %d, want 1", n)
	}
	var notifyID int64
	if err := db.Raw("SELECT notify_id FROM notify_read").Row().Scan(&notifyID); err != nil || notifyID != 2 {
		t.Fatalf("surviving read = %d (err=%v), want notify_id 2", notifyID, err)
	}

	// Empty ids is a no-op.
	if n, err := s.DeleteReadsByNotifies(ctx, nil); err != nil || n != 0 {
		t.Fatalf("DeleteReadsByNotifies(nil) = %d (err=%v), want 0/nil", n, err)
	}
}

// ——— GormStore: DeleteNotifyOlderThan ———

func TestGormStoreDeleteNotifyOlderThan(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	seedNotify(t, db, 1, 0, at(100).Format(timeLayout)) // older than 30 days
	seedNotify(t, db, 2, 7, at(100).Format(timeLayout)) // older than 30 days
	seedNotify(t, db, 3, 0, at(29).Format(timeLayout))  // inside window (survives)
	seedNotify(t, db, 4, 7, at(1).Format(timeLayout))   // fresh (survives)

	deleted, err := s.DeleteNotifyOlderThan(ctx, at(30))
	if err != nil {
		t.Fatalf("DeleteNotifyOlderThan: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteNotifyOlderThan deleted = %d, want 2", deleted)
	}
	ids := notifIDs(t, db)
	if len(ids) != 2 || !ids[3] || !ids[4] {
		t.Fatalf("surviving ids = %v, want {3, 4}", ids)
	}
}

// ——— GormStore: nil db fails closed ———

func TestGormStoreNilDBFailsClosed(t *testing.T) {
	s := NewGormStore(nil)
	ctx := context.Background()
	if _, err := s.ExpiredBroadcastIDs(ctx, fixedNow); !errors.Is(err, errMissingDB) {
		t.Fatalf("ExpiredBroadcastIDs(nil db) err = %v, want errMissingDB", err)
	}
	if _, err := s.DeleteReadsByNotifies(ctx, []int64{1}); !errors.Is(err, errMissingDB) {
		t.Fatalf("DeleteReadsByNotifies(nil db) err = %v, want errMissingDB", err)
	}
	if _, err := s.DeleteNotifyOlderThan(ctx, fixedNow); !errors.Is(err, errMissingDB) {
		t.Fatalf("DeleteNotifyOlderThan(nil db) err = %v, want errMissingDB", err)
	}
}
