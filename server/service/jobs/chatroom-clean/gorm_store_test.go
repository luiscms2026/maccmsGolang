package chatroomclean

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

// openChatDB opens a temp-file SQLite database with only the chat_message
// columns the clean slice deletes against. The table has no deleted_at column
// on purpose: chatroom:clean is a physical delete, and any attempt to write a
// tombstone column would fail, locking the no-soft-delete contract.
func openChatDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "chatroom-clean.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE chat_message (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		vod_id     INTEGER NOT NULL DEFAULT 0,
		user_id    INTEGER NOT NULL DEFAULT 0,
		user_name  TEXT NOT NULL DEFAULT '',
		content    TEXT NOT NULL DEFAULT '',
		ip         TEXT NOT NULL DEFAULT '',
		status     INTEGER NOT NULL DEFAULT 1,
		report     INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME NOT NULL
	)`).Error; err != nil {
		t.Fatalf("create chat_message: %v", err)
	}
	return db
}

func insertChat(t *testing.T, db *gorm.DB, id int64, createdAt time.Time) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO chat_message (id, vod_id, user_id, user_name, content, ip, status, report, created_at)
		 VALUES (?, 1, 0, 'guest', 'hi', '127.0.0.1', 1, 0, ?)`,
		id, createdAt,
	).Error; err != nil {
		t.Fatalf("insert chat_message: %v", err)
	}
}

func countChat(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM chat_message").Scan(&n).Error; err != nil {
		t.Fatalf("count chat_message: %v", err)
	}
	return n
}

// TestGormStoreDeleteOlderThan locks the real DELETE statement against a SQL
// engine: only rows strictly older than the threshold are removed, boundary
// rows survive, and the affected count is reported.
func TestGormStoreDeleteOlderThan(t *testing.T) {
	db := openChatDB(t)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	insertChat(t, db, 1, now.Add(-2*24*time.Hour)) // over-age → deleted
	insertChat(t, db, 2, now.Add(-24*time.Hour))   // exactly 1 day → survives
	insertChat(t, db, 3, now)                      // fresh → survives

	store := NewGormStore(db)
	deleted, err := store.DeleteOlderThan(context.Background(), now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("DeleteOlderThan = %v", err)
	}
	if deleted != 1 {
		t.Fatalf("DeleteOlderThan deleted = %d, want 1", deleted)
	}
	if n := countChat(t, db); n != 2 {
		t.Fatalf("rows after delete = %d, want 2", n)
	}
	var ids []int64
	if err := db.Raw("SELECT id FROM chat_message ORDER BY id").Scan(&ids).Error; err != nil {
		t.Fatalf("select ids: %v", err)
	}
	if len(ids) != 2 || ids[0] != 2 || ids[1] != 3 {
		t.Fatalf("surviving ids = %v, want [2 3]", ids)
	}
}

// TestGormStoreNilDBFailsClosed locks the wiring precondition at the adapter
// level: a nil db returns errMissingDependency, never a fake 0-success.
func TestGormStoreNilDBFailsClosed(t *testing.T) {
	if _, err := NewGormStore(nil).DeleteOlderThan(context.Background(), fixedNow); !errors.Is(err, errMissingDependency) {
		t.Fatalf("DeleteOlderThan(nil db) err = %v, want errMissingDependency", err)
	}
}
