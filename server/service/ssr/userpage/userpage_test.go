package userpage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestProfile(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO user (id, name, nick_name, status, points, points_froze) VALUES (1, 'alice', 'Alice', 1, 100, 5)`).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Profile(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true})
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if data.Profile == nil || data.Profile.Name != "alice" || data.Profile.Points != 100 || !data.Authenticated {
		t.Fatalf("profile = %+v", data.Profile)
	}
}

func TestProfileUnauthorized(t *testing.T) {
	s := New(newDB(t), Config{DefaultLang: "zh-Hans"})
	if _, err := s.Profile(context.Background(), "zh-Hans", Guest); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v, want unauthorized", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "user.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE user (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', nick_name TEXT NOT NULL DEFAULT '', portrait TEXT NOT NULL DEFAULT '', points INTEGER NOT NULL DEFAULT 0, points_froze INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 0)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
