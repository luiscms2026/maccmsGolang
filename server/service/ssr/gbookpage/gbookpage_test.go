package gbookpage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestList(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO gbook (rid, user_id, status, name, content, created_at) VALUES (0, 0, 1, '游客', '留言一', ?), (0, 0, 0, '游客', '待审', ?)`, time.Now(), time.Now()).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	data, err := s.List(context.Background(), "zh-Hans", 0, 1, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].Content != "留言一" {
		t.Fatalf("items = %+v", data.Items)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "gbook.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE gbook (id INTEGER PRIMARY KEY AUTOINCREMENT, rid INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 1, name TEXT NOT NULL DEFAULT '', ip TEXT NOT NULL DEFAULT '', content TEXT NOT NULL DEFAULT '', report INTEGER NOT NULL DEFAULT 0, reply TEXT NOT NULL DEFAULT '', replied_at DATETIME, created_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
