package tradepage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestBalance(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO user (id, status, points, points_froze) VALUES (1, 1, 1000, 5)`).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Balance(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true})
	if err != nil || data.Points != 1000 || data.PointsFroze != 5 {
		t.Fatalf("data = %+v, %v", data, err)
	}
	if _, err := s.Balance(context.Background(), "zh-Hans", Guest); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "trade.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE user (id INTEGER PRIMARY KEY AUTOINCREMENT, status INTEGER NOT NULL DEFAULT 0, points INTEGER NOT NULL DEFAULT 0, points_froze INTEGER NOT NULL DEFAULT 0)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
