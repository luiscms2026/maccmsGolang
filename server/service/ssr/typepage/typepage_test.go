package typepage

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

func TestPage(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO type (id, pid, mid, en, name, status, sort) VALUES (1, 0, 1, 'tv', '电视剧', 1, 0), (2, 1, 1, 'drama', '都市', 1, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, updated_at) VALUES (1, 1, '影片一', 'a', 1, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Page(context.Background(), "tv", "zh-Hans", 1, 20)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if data.Type == nil || data.Type.Name != "电视剧" || len(data.Type.Children) != 1 || data.Type.Children[0].Name != "都市" {
		t.Fatalf("type = %+v", data.Type)
	}
	if len(data.Items) != 1 || data.Items[0].Name != "影片一" {
		t.Fatalf("items = %+v", data.Items)
	}
}

func TestPageNotFound(t *testing.T) {
	s := New(newDB(t), Config{DefaultLang: "zh-Hans"})
	if _, err := s.Page(context.Background(), "nope", "zh-Hans", 1, 20); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want not_found", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "type.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for name, ddl := range map[string]string{
		"type": `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, pid INTEGER NOT NULL DEFAULT 0, mid INTEGER NOT NULL DEFAULT 0, en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, sort INTEGER NOT NULL DEFAULT 0)`,
		"vod":  `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', updated_at DATETIME, recycled_at DATETIME)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}
