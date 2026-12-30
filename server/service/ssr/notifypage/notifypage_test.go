package notifypage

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

func TestList(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO notify (id, user_id, type, title, content, is_read, created_at) VALUES (1, 1, 'system', '标题一', '内容一', 0, ?), (2, 0, 'broadcast', '广播', '广播内容', 0, ?)`, time.Now(), time.Now()).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.List(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true}, 1, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Pagination.Total != 2 || len(data.Items) != 2 || data.Items[0].IsBroadcast == false {
		t.Fatalf("items = %+v", data.Items)
	}
}

func TestUnauthorized(t *testing.T) {
	s := New(newDB(t), Config{DefaultLang: "zh-Hans"})
	if _, err := s.List(context.Background(), "zh-Hans", Guest, 1, 10); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "notify.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE notify (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 0, type TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '', content TEXT NOT NULL DEFAULT '', link TEXT NOT NULL DEFAULT '', is_read INTEGER NOT NULL DEFAULT 0, created_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
