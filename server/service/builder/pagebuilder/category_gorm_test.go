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
// `type` table: mac_type preserves the requested id order and filters by mid +
// visibility; mac_top_types returns top-level visible rows ordered by sort/id,
// limited, with the factory url_rule default /type/{en}.html URL.
func TestGormCategoryResolver(t *testing.T) {
	db := newCategoryDB(t)
	rows := []typeRow{
		{ID: 1, Name: "电影", En: "dianying", Mid: 1, Pid: 0, Status: 1, Sort: 0},
		{ID: 2, Name: "电视剧", En: "dianshiju", Mid: 1, Pid: 0, Status: 1, Sort: 2},
		{ID: 3, Name: "动漫", En: "dongman", Mid: 1, Pid: 0, Status: 1, Sort: 1},
		{ID: 11, Name: "动作片", En: "dongzuo", Mid: 1, Pid: 1, Status: 1, Sort: 0},
		{ID: 12, Name: "科幻片", En: "kehuan", Mid: 1, Pid: 1, Status: 1, Sort: 1},
		{ID: 90, Name: "隐藏", En: "hidden", Mid: 1, Pid: 0, Status: 0, Sort: 0},     // hidden
		{ID: 91, Name: "小说分类", En: "art-type", Mid: 2, Pid: 0, Status: 1, Sort: 0}, // wrong mid
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	r := NewGormCategoryResolver(db)
	ctx := context.Background()

	// mac_type({ids:[12,11,999], mid:1}) — order preserved, missing id skipped,
	// hidden/mid-mismatched rows excluded, URL = /type/{en}.html.
	got, err := r.TypesByIDs(ctx, []int{12, 11, 999}, 1)
	if err != nil {
		t.Fatalf("TypesByIDs: %v", err)
	}
	if len(got) != 2 || got[0].TypeID != 12 || got[0].TypeName != "科幻片" || got[1].TypeID != 11 {
		t.Fatalf("TypesByIDs = %+v, want [科幻片 动作片] in requested order", got)
	}
	if got[0].URL != "/type/kehuan.html" || got[0].TypePID != 1 {
		t.Fatalf("TypesByIDs URL/PID = %q/%d, want /type/kehuan.html / 1", got[0].URL, got[0].TypePID)
	}

	// mac_top_types(1, 2) — top-level visible rows ordered by sort, limited.
	top, err := r.TopTypes(ctx, 1, 2)
	if err != nil {
		t.Fatalf("TopTypes: %v", err)
	}
	if len(top) != 2 || top[0].TypeName != "电影" || top[1].TypeName != "动漫" {
		t.Fatalf("TopTypes = %+v, want [电影 动漫] (sort order, limited 2)", top)
	}
	if top[0].TypePID != 0 || top[0].URL != "/type/dianying.html" {
		t.Fatalf("TopTypes[0] = %+v, want pid 0 and /type/dianying.html", top[0])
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
