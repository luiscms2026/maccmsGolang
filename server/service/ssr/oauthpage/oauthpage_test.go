package oauthpage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestBindings(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO user_oauth (id, uid, provider, openid) VALUES (1, 1, 'qq', 'qq-openid-1')`).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Bindings(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true})
	if err != nil || len(data.Bindings) != 1 || data.Bindings[0].Provider != "qq" {
		t.Fatalf("data = %+v, %v", data, err)
	}
	if _, err := s.Bindings(context.Background(), "zh-Hans", Guest); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "oauth.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE user_oauth (id INTEGER PRIMARY KEY AUTOINCREMENT, uid INTEGER NOT NULL, provider TEXT NOT NULL DEFAULT '', openid TEXT NOT NULL DEFAULT '', created_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
