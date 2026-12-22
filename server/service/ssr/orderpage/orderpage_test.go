package orderpage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestListAndDetail(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO payment_order (id, user_id, status, code, price, points, pay_type, created_at) VALUES (1, 1, 0, 'ORD-1', '10.00', 100, 'alipay', '2026-01-01 00:00:00')`).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.List(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(data.Items) != 1 || data.Items[0].Code != "ORD-1" || data.Items[0].Price != "10.00" {
		t.Fatalf("items = %+v", data.Items)
	}
	detail, err := s.Detail(context.Background(), "zh-Hans", "ORD-1", Identity{UserID: 1, Authenticated: true})
	if err != nil || detail.Order == nil || detail.Order.Code != "ORD-1" {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
	if _, err := s.Detail(context.Background(), "zh-Hans", "NOPE", Identity{UserID: 1, Authenticated: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}

func TestUnauthorized(t *testing.T) {
	s := New(newDB(t), Config{DefaultLang: "zh-Hans"})
	if _, err := s.List(context.Background(), "zh-Hans", Guest); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "order.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE payment_order (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, status INTEGER NOT NULL DEFAULT 0, code TEXT NOT NULL DEFAULT '', price TEXT NOT NULL DEFAULT '', points INTEGER NOT NULL DEFAULT 0, pay_type TEXT NOT NULL DEFAULT '', paid_at DATETIME, created_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
