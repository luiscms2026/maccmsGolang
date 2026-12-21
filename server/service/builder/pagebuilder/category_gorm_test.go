package pagebuilder

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newCategoryDB opens a temp SQLite database with a minimal `type` table
// (the columns mac_type / mac_top_types read). All data is synthetic.
func newCategoryDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cat.db")+"?_txlock=immediate"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	stmt := `CREATE TABLE type (
		id INTEGER PRIMARY KEY,
		name VARCHAR(60) NOT NULL DEFAULT '',
		en VARCHAR(60) NOT NULL DEFAULT '',
		mid INTEGER NOT NULL DEFAULT 1,
		pid INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 1,
		sort INTEGER NOT NULL DEFAULT 0
	)`
	if err := db.Exec(stmt).Error; err != nil {
		t.Fatalf("create type table: %v", err)
	}
	return db
}

// TestGormCategoryResolver locks the production CategoryResolver over the
// `type` table: mac_type preserves the requested id order and resolves
// cross-module (ignores mid, issue #1612) with the visibility filter;
// mac_top_types returns top-level visible rows of mid ordered by sort/id,
// limited, with the factory url_rule default /type/{id}.html URL.
func TestGormCategoryResolver(t *testing.T) {
	db := newCategoryDB(t)
	rows := []typeRow{
		{ID: 1, Name: "电影", En: "dianying", Mid: 1, Pid: 0, Status: 1, Sort: 0},
		{ID: 2, Name: "电视剧", En: "dianshiju", Mid: 1, Pid: 0, Status: 1, Sort: 2},
		{ID: 3, Name: "动漫", En: "dongman", Mid: 1, Pid: 0, Status: 1, Sort: 1},
		{ID: 11, Name: "动作片", En: "dongzuo", Mid: 1, Pid: 1, Status: 1, Sort: 0},
		{ID: 12, Name: "科幻片", En: "kehuan", Mid: 1, Pid: 1, Status: 1, Sort: 1},
		{ID: 90, Name: "隐藏", En: "hidden", Mid: 1, Pid: 0, Status: 0, Sort: 0},     // hidden
		{ID: 91, Name: "小说分类", En: "art-type", Mid: 2, Pid: 0, Status: 1, Sort: 0}, // cross-module (art)
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	r := NewGormCategoryResolver(db)
	ctx := context.Background()

	// mac_type({ids:[12,11,91,999]}) — order preserved, missing id skipped,
	// hidden rows excluded, and a mid=2 category is NOT dropped (cross-module).
	got, err := r.TypesByIDs(ctx, []int{12, 11, 91, 999}, 1)
	if err != nil {
		t.Fatalf("TypesByIDs: %v", err)
	}
	if len(got) != 3 || got[0].TypeID != 12 || got[1].TypeID != 11 || got[2].TypeID != 91 {
		t.Fatalf("TypesByIDs = %+v, want [12 11 91] cross-module in requested order", got)
	}
	if got[0].URL != "/type/12.html" || got[0].TypePID != 1 {
		t.Fatalf("TypesByIDs URL/PID = %q/%d, want /type/12.html / 1", got[0].URL, got[0].TypePID)
	}
	if got[2].TypeName != "小说分类" || got[2].URL != "/type/91.html" {
		t.Fatalf("TypesByIDs[2] = %+v, want the mid=2 小说分类 row (cross-module)", got[2])
	}

	// mac_top_types(1, 2) — top-level visible rows ordered by sort, limited.
	top, err := r.TopTypes(ctx, 1, 2)
	if err != nil {
		t.Fatalf("TopTypes: %v", err)
	}
	if len(top) != 2 || top[0].TypeName != "电影" || top[1].TypeName != "动漫" {
		t.Fatalf("TopTypes = %+v, want [电影 动漫] (sort order, limited 2)", top)
	}
	if top[0].TypePID != 0 || top[0].URL != "/type/1.html" {
		t.Fatalf("TopTypes[0] = %+v, want pid 0 and /type/1.html", top[0])
	}
}

// TestGormCategoryResolverNilDB degrades a nil db to empty reads (never error),
// matching the "empty database" no-category state.
func TestGormCategoryResolverNilDB(t *testing.T) {
	r := NewGormCategoryResolver(nil)
	got, err := r.TypesByIDs(context.Background(), []int{1}, 1)
	if err != nil || got != nil {
		t.Fatalf("nil db TypesByIDs = (%v, %v), want (nil, nil)", got, err)
	}
	top, err := r.TopTypes(context.Background(), 1, 10)
	if err != nil || top != nil {
		t.Fatalf("nil db TopTypes = (%v, %v), want (nil, nil)", top, err)
	}
}
