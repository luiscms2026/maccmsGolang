package mallpage

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestGoods(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO mall_goods (id, name, type, points, stock, status) VALUES (1, 'VIP会员', 'vip', 100, 10, 1), (2, '下架商品', 'vip', 200, 0, 0)`).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Goods(context.Background(), "zh-Hans", 1, 20)
	if err != nil || data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].Name != "VIP会员" {
		t.Fatalf("data = %+v, %v", data, err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "mall.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE mall_goods (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', type TEXT NOT NULL DEFAULT '', points INTEGER NOT NULL DEFAULT 0, stock INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 0, ext TEXT NOT NULL DEFAULT '')`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
