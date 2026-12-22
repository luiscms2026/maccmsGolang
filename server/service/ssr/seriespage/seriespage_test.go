package seriespage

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
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, serial, updated_at) VALUES (1, 1, '连播剧', 'a', 1, '更新至12集', ?), (2, 1, '完结', 'b', 1, '0', ?)`, time.Now(), time.Now()).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.List(context.Background(), "zh-Hans", 1, 20)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].ID != 1 {
		t.Fatalf("items = %+v", data.Items)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "series.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', serial TEXT NOT NULL DEFAULT '0', updated_at DATETIME, recycled_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
