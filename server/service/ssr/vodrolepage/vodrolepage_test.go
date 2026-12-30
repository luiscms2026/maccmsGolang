package vodrolepage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPage(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO type (id, en, name) VALUES (1, 'tv', '电视剧')`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status) VALUES (1, 1, '影片甲', 'a', 1)`).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	if err := db.Exec(`INSERT INTO role (id, vod_id, name, en, status, sort) VALUES (1, 1, '角色一', 'r1', 1, 1), (2, 1, '角色二', 'r2', 1, 0)`).Error; err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Page(context.Background(), "zh-Hans", "1")
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if data.Vod == nil || data.Vod.Name != "影片甲" || len(data.Roles) != 2 || data.Roles[0].Name != "角色一" {
		t.Fatalf("data = %+v", data)
	}
	if _, err := s.Page(context.Background(), "zh-Hans", "999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "vodrole.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for name, ddl := range map[string]string{
		"type": `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '')`,
		"vod":  `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', recycled_at DATETIME)`,
		"role": `CREATE TABLE role (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0, recycled_at DATETIME)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}
