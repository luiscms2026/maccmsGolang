package userdynamicspage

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

func TestFavsAndHistory(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO user_record (id, user_id, mid, type, rid, created_at) VALUES (1, 1, 1, 2, 10, ?), (2, 1, 1, 1, 11, ?), (3, 1, 1, 4, 12, ?)`, time.Now(), time.Now(), time.Now()).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	favs, err := s.Favs(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true}, 1, 20)
	if err != nil || favs.Pagination.Total != 1 || favs.Items[0].Rid != 10 {
		t.Fatalf("favs = %+v, %v", favs, err)
	}
	hist, err := s.History(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true}, 1, 20)
	if err != nil || hist.Pagination.Total != 2 {
		t.Fatalf("history = %+v, %v", hist, err)
	}
}

func TestUnauthorized(t *testing.T) {
	s := New(newDB(t), Config{DefaultLang: "zh-Hans"})
	if _, err := s.Favs(context.Background(), "zh-Hans", Guest, 1, 20); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ud.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE user_record (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 0, mid INTEGER NOT NULL DEFAULT 0, type INTEGER NOT NULL DEFAULT 1, rid INTEGER NOT NULL DEFAULT 0, sid INTEGER NOT NULL DEFAULT 0, nid INTEGER NOT NULL DEFAULT 0, points INTEGER NOT NULL DEFAULT 0, position INTEGER NOT NULL DEFAULT 0, duration INTEGER NOT NULL DEFAULT 0, touch INTEGER NOT NULL DEFAULT 0, created_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
