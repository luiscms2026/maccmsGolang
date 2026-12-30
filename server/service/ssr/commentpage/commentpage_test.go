package commentpage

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
	if err := db.Exec(`INSERT INTO comment (mid, rid, pid, user_id, status, name, content, created_at) VALUES (1, 1, 0, 0, 1, '游客', '评论一', ?), (1, 1, 0, 0, 0, '游客', '待审', ?)`, time.Now(), time.Now()).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	data, err := s.List(context.Background(), "zh-Hans", 1, 1, 1, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].Content != "评论一" {
		t.Fatalf("items = %+v", data.Items)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "comment.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE comment (id INTEGER PRIMARY KEY AUTOINCREMENT, mid INTEGER NOT NULL DEFAULT 1, rid INTEGER NOT NULL DEFAULT 0, pid INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 1, name TEXT NOT NULL DEFAULT '', ip TEXT NOT NULL DEFAULT '', content TEXT NOT NULL DEFAULT '', up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, reply_count INTEGER NOT NULL DEFAULT 0, report INTEGER NOT NULL DEFAULT 0, created_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
