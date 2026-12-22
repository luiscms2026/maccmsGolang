package tags

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestServiceListOrderAndPagination(t *testing.T) {
	m := NewMemoryStore(
		Tag{ID: 3, Name: "c", Slug: "c", UseCount: 1},
		Tag{ID: 1, Name: "a", Slug: "a", UseCount: 0},
		Tag{ID: 2, Name: "b", Slug: "b", UseCount: 2},
	)
	svc := New(m, nil)

	items, total, err := svc.List(context.Background(), 1, 2)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	if len(items) != 2 || items[0].ID != 1 || items[1].ID != 2 {
		t.Fatalf("page1 = %+v, want [1 2]", items)
	}

	items, _, _ = svc.List(context.Background(), 2, 2)
	if len(items) != 1 || items[0].ID != 3 {
		t.Fatalf("page2 = %+v, want [3]", items)
	}
}

func TestGormStoreList(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "tags.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, slug TEXT NOT NULL UNIQUE, use_count INTEGER NOT NULL DEFAULT 0)`).Error; err != nil {
		t.Fatalf("create schema: %v", err)
	}

	store := NewGormStore(db)
	svc := New(store, nil)

	if _, err := svc.Create(context.Background(), "剧情"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Create(context.Background(), "悬疑"); err != nil {
		t.Fatalf("Create: %v", err)
	}

	items, total, err := svc.List(context.Background(), 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 || len(items) != 2 || items[0].Name != "剧情" {
		t.Fatalf("List = %+v total=%d, want [剧情 悬疑]/2", items, total)
	}
}
