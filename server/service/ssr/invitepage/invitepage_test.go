package invitepage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestStatus(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO user (id, status, invite_code, invite_count, invite_reward_level) VALUES (1, 1, 'INV-1', 5, 2)`).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Status(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true})
	if err != nil || data.InviteCode != "INV-1" || data.InviteCount != 5 {
		t.Fatalf("data = %+v, %v", data, err)
	}
	if _, err := s.Status(context.Background(), "zh-Hans", Guest); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "invite.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE user (id INTEGER PRIMARY KEY AUTOINCREMENT, status INTEGER NOT NULL DEFAULT 0, invite_code TEXT NOT NULL DEFAULT '', invite_count INTEGER NOT NULL DEFAULT 0, invite_reward_level INTEGER NOT NULL DEFAULT 0)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
