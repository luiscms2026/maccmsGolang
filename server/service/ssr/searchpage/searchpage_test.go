package searchpage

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

var testTables = map[string]string{
	"vod": `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', score REAL, year INTEGER NOT NULL DEFAULT 0, area TEXT NOT NULL DEFAULT '', hits INTEGER NOT NULL DEFAULT 0, updated_at DATETIME, recycled_at DATETIME)`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "searchpage.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for name, ddl := range testTables {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	for _, module := range []string{"art", "manga", "actor", "role", "topic", "website"} {
		if err := db.Exec("CREATE TABLE " + module + " AS SELECT * FROM vod WHERE 0").Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestSearch(t *testing.T) {
	db := newTestDB(t)
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, sub, en, status, updated_at) VALUES (1, 1, '热门影片', 'sub', 'hot', 1, ?), (2, 1, '其它', 'x', 'other', 1, ?)`, time.Now(), time.Now()).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	data, err := s.Search(context.Background(), "zh-Hans", "热门", "all", 1, 20, nil, "")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].ID != 1 {
		t.Fatalf("items = %+v", data.Items)
	}
}

func TestSearchValidation(t *testing.T) {
	s := New(newTestDB(t), Config{DefaultLang: "zh-Hans"})
	if _, err := s.Search(context.Background(), "zh-Hans", "  ", "all", 1, 20, nil, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("empty wd err = %v", err)
	}
	if _, err := s.Search(context.Background(), "zh-Hans", "x", "all", 0, 20, nil, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("page=0 err = %v", err)
	}
}

func TestSearchGateFailClosed(t *testing.T) {
	s := New(newTestDB(t), Config{DefaultLang: "zh-Hans"}).WithGate(gate{err: ErrSearchDisabled})
	if _, err := s.Search(context.Background(), "zh-Hans", "x", "all", 1, 20, nil, ""); !errors.Is(err, ErrSearchDisabled) {
		t.Fatalf("gate err = %v", err)
	}
}

type gate struct{ err error }

func (g gate) Check(context.Context, string) error { return g.err }
