package art

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/relations"
)

// newArtTestDB opens a temp-file SQLite DB and creates the art / art_i18n /
// tag / class / content_tag / content_class / content_relation / type tables.
//
// Test limitation: SQLite stands in for MySQL 8.4 to exercise the adapter's SQL
// shape and transaction semantics; the owned DDL stays with service/schema/art
// (MySQL). MySQL-specific SELECT ... FOR UPDATE is covered by the shared
// integration run.
func newArtTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "art.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddl := []string{
		`CREATE TABLE art (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0, group_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', source_name TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', pic_slide TEXT NOT NULL DEFAULT '', pic_screenshot TEXT, blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', tpl TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, is_locked INTEGER NOT NULL DEFAULT 0, points INTEGER NOT NULL DEFAULT 0, points_detail INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0, score_all INTEGER NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, pwd TEXT NOT NULL DEFAULT '', pwd_url TEXT NOT NULL DEFAULT '', title TEXT, note TEXT, content TEXT, hits_at DATETIME, made_at DATETIME, recycled_at DATETIME, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE art_i18n (art_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', content TEXT, status INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'manual', updated_at DATETIME, tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', title TEXT, note TEXT, PRIMARY KEY (art_id, lang))`,
		`CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, slug TEXT NOT NULL UNIQUE, use_count INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, mid INTEGER NOT NULL DEFAULT 0, use_count INTEGER NOT NULL DEFAULT 0, UNIQUE (mid, name))`,
		`CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
		`CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
		`CREATE TABLE content_relation (id INTEGER PRIMARY KEY AUTOINCREMENT, src_mid INTEGER NOT NULL, src_id INTEGER NOT NULL, dst_mid INTEGER NOT NULL, dst_id INTEGER NOT NULL DEFAULT 0, dst_name TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE type (id INTEGER PRIMARY KEY, mid INTEGER NOT NULL DEFAULT 0, pid INTEGER NOT NULL DEFAULT 0)`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema %q: %v", stmt, err)
		}
	}
	if err := db.Exec(`INSERT INTO type (id, mid, pid) VALUES (10, 2, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	return db
}

func gormService(t *testing.T, db *gorm.DB) *Service {
	return NewService(NewGormStore(db),
		WithTypeLookup(NewTypeLookup(db)),
		WithTagResolver(NewTagResolver(db)),
		WithClassResolver(NewClassResolver(db)),
		WithTagNames(NewTagNames(db)),
		WithClassNames(NewClassNames(db)),
		WithNow(func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }),
	)
}

func TestGormStoreCreateWithLinksRoundTrip(t *testing.T) {
	db := newArtTestDB(t)
	s := gormService(t, db)
	ctx := context.Background()

	a, err := s.Create(ctx, Input{
		TypeID:  i32Ptr(10),
		Name:    strPtr("标题"),
		Pages:   []PageInput{{Title: "T", Content: "正文"}},
		Tags:    []string{"剧情", "悬疑"},
		Classes: []string{"长篇"},
		I18n: map[string]*I18nInput{
			"en": {Name: "Title", Content: "Body"},
		},
		Relations: []relations.Input{{DstMid: relations.MidVod, DstID: uint32Ptr(7)}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	d, err := s.Detail(ctx, a.ID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if len(d.Tags) != 2 || d.Tags[0] != "剧情" || d.Tags[1] != "悬疑" {
		t.Fatalf("tags = %v", d.Tags)
	}
	if len(d.Classes) != 1 || d.Classes[0] != "长篇" {
		t.Fatalf("classes = %v", d.Classes)
	}
	if d.I18n["en"].Name != "Title" {
		t.Fatalf("i18n = %+v", d.I18n)
	}
	if len(d.Relations) != 1 || d.Relations[0].DstID != 7 {
		t.Fatalf("relations = %+v", d.Relations)
	}

	// The related rows really landed in the DB (not in memory).
	var tagCount int64
	db.Table("content_tag").Where("mid = ? AND rid = ?", MID, a.ID).Count(&tagCount)
	if tagCount != 2 {
		t.Fatalf("content_tag count = %d, want 2", tagCount)
	}
	var i18nCount int64
	db.Table("art_i18n").Where("art_id = ?", a.ID).Count(&i18nCount)
	if i18nCount != 1 {
		t.Fatalf("art_i18n count = %d, want 1", i18nCount)
	}
}

func TestGormStoreUpdateClearsTagsAndKeepsI18n(t *testing.T) {
	db := newArtTestDB(t)
	s := gormService(t, db)
	ctx := context.Background()

	a, err := s.Create(ctx, Input{
		TypeID: i32Ptr(10), Name: strPtr("x"),
		Pages: []PageInput{{Title: "T", Content: "C"}},
		Tags:  []string{"a", "b"},
		I18n:  map[string]*I18nInput{"en": {Name: "EN"}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Update without tags → tags cleared; absent i18n → en kept.
	if _, err := s.Update(ctx, a.ID, Input{
		Name:  strPtr("y"),
		Pages: []PageInput{{Title: "T2", Content: "C2"}},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	var tagCount int64
	db.Table("content_tag").Where("mid = ? AND rid = ?", MID, a.ID).Count(&tagCount)
	if tagCount != 0 {
		t.Fatalf("content_tag count = %d after absent-tags update, want 0", tagCount)
	}
	var i18nCount int64
	db.Table("art_i18n").Where("art_id = ?", a.ID).Count(&i18nCount)
	if i18nCount != 1 {
		t.Fatalf("art_i18n count = %d after absent-i18n update, want 1 (kept)", i18nCount)
	}
}
