package labelpage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestRank(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO type (id, pid, mid, en, name, status, sort) VALUES (1, 0, 1, 'tv', '电视剧', 1, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, hits_week, hits_month, hits, updated_at) VALUES (1, 1, '热门片', 'a', 1, 10, 20, 30, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	data, err := s.Rank(context.Background(), "zh-Hans")
	if err != nil {
		t.Fatalf("rank: %v", err)
	}
	if len(data.RankTypes) != 1 || data.RankTypes[0].Name != "电视剧" {
		t.Fatalf("rank_types = %+v", data.RankTypes)
	}
	for _, tab := range []string{"week", "month", "all"} {
		if len(data.RankRows[tab]) != 1 || len(data.RankRows[tab][0].Items) != 1 || data.RankRows[tab][0].Items[0].ID != 1 {
			t.Fatalf("rank_rows[%s] = %+v", tab, data.RankRows[tab])
		}
	}
}

func TestPage(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO type (id, pid, mid, en, name, status, sort) VALUES (1, 0, 1, 'tv', '电视剧', 1, 0), (2, 1, 1, 'drama', '都市', 1, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	data, err := s.Page(context.Background(), "zh-Hans", "rank")
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if len(data.Categories) != 1 || data.Categories[0].Name != "电视剧" || len(data.Categories[0].Children) != 1 {
		t.Fatalf("categories = %+v", data.Categories)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "label.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for name, ddl := range map[string]string{
		"type": `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, pid INTEGER NOT NULL DEFAULT 0, mid INTEGER NOT NULL DEFAULT 0, en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, sort INTEGER NOT NULL DEFAULT 0)`,
		"vod":  `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', hits INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, updated_at DATETIME, recycled_at DATETIME)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}
