package moduleshowpage

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestList(t *testing.T) {
	db := newDB(t)
	for _, m := range []struct {
		id   uint32
		name string
	}{{1, "影片甲"}, {2, "影片乙"}} {
		if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, updated_at) VALUES (?, 1, ?, 'a', 1, ?)`, m.id, m.name, time.Now()).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.List(context.Background(), "zh-Hans", "vod", 1, 20)
	if err != nil || data.Pagination.Total != 2 || len(data.Items) != 2 || !strings.HasPrefix(data.Items[0].URL, "/vod/") {
		t.Fatalf("data = %+v, %v", data, err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", "bogus", 1, 20); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown module err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ms.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for name, ddl := range map[string]string{
		"vod":   `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', updated_at DATETIME, recycled_at DATETIME)`,
		"art":   `CREATE TABLE art (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', updated_at DATETIME, recycled_at DATETIME)`,
		"manga": `CREATE TABLE manga (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', updated_at DATETIME, recycled_at DATETIME)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}
