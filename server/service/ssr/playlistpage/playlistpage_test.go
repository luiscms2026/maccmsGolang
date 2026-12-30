package playlistpage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestExplore(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO plugin_kanjutheme_playlist (id, user_id, title, kind, visibility, fav_count, is_system, created_at) VALUES (1, 1, '我的片单', 'movies', 1, 3, 0, ?), (2, 2, '私有片单', 'movies', 0, 10, 0, ?)`, time.Now(), time.Now()).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Explore(context.Background(), "zh-Hans", "hot", 1, 20)
	if err != nil {
		t.Fatalf("explore: %v", err)
	}
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].Name != "我的片单" {
		t.Fatalf("items = %+v", data.Items)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "playlist.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE plugin_kanjutheme_playlist (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT 'movies', visibility INTEGER NOT NULL DEFAULT 1, fav_count INTEGER NOT NULL DEFAULT 0, is_system INTEGER NOT NULL DEFAULT 0, created_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return db
}
