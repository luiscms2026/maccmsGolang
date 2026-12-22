package cardspage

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

func TestCards(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO card (id, no, points, use_status, user_id, used_at) VALUES (1, 'CARD-1', 500, 1, 1, ?), (2, 'CARD-2', 500, 0, 0, NULL)`, time.Now()).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Cards(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true}, 1, 20)
	if err != nil || data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].No != "CARD-1" {
		t.Fatalf("data = %+v, %v", data, err)
	}
	if _, err := s.Cards(context.Background(), "zh-Hans", Guest, 1, 20); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cards.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE card (id INTEGER PRIMARY KEY AUTOINCREMENT, no TEXT NOT NULL DEFAULT '', password TEXT NOT NULL DEFAULT '', money TEXT NOT NULL DEFAULT '0.00', points INTEGER NOT NULL DEFAULT 0, use_status INTEGER NOT NULL DEFAULT 0, sale_status INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL DEFAULT 0, used_at DATETIME, created_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
