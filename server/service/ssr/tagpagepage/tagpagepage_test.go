package tagpagepage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestWallAndList(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO tag (id, name, slug, use_count) VALUES (1, '标签甲', 'tag-a', 2)`).Error; err != nil {
		t.Fatalf("seed tag: %v", err)
	}
	if err := db.Exec(`INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (1, 1, 1, 0)`).Error; err != nil {
		t.Fatalf("seed content_tag: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, updated_at) VALUES (1, 1, '影片一', 'a', 1, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	wall, err := s.Wall(context.Background(), "zh-Hans", 1, 20)
	if err != nil || wall.Pagination.Total != 1 || wall.Tags[0].Name != "标签甲" {
		t.Fatalf("wall = %+v, %v", wall, err)
	}
	list, err := s.List(context.Background(), "zh-Hans", "标签甲", 1, 1, 20)
	if err != nil || list.Pagination.Total != 1 || list.Items[0].Name != "影片一" {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "tag.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for name, ddl := range map[string]string{
		"tag":         `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', slug TEXT NOT NULL DEFAULT '', use_count INTEGER NOT NULL DEFAULT 0, created_at DATETIME)`,
		"content_tag": `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
		"vod":         `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', updated_at DATETIME, recycled_at DATETIME)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}
