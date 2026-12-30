package website

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newWebTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "web.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddl := []string{
		`CREATE TABLE website (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', is_locked INTEGER NOT NULL DEFAULT 0, sort INTEGER NOT NULL DEFAULT 0, jump_url TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', pic_screenshot TEXT, logo TEXT NOT NULL DEFAULT '', area TEXT NOT NULL DEFAULT '', lang TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, remarks TEXT NOT NULL DEFAULT '', tpl TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', content TEXT, made_at DATETIME, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME)`,
		`CREATE TABLE website_i18n (website_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', content TEXT, area TEXT NOT NULL DEFAULT '', language TEXT NOT NULL DEFAULT '', tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'manual', updated_at DATETIME, PRIMARY KEY (website_id, lang))`,
		`CREATE TABLE type (id INTEGER PRIMARY KEY, mid INTEGER NOT NULL DEFAULT 0, pid INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, slug TEXT NOT NULL UNIQUE, use_count INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, mid INTEGER NOT NULL DEFAULT 0, use_count INTEGER NOT NULL DEFAULT 0, UNIQUE (mid, name))`,
		`CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
		`CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema %q: %v", stmt, err)
		}
	}
	if err := db.Exec(`INSERT INTO type (id, mid, pid) VALUES (11, 11, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	return db
}

func gormWebManager(t *testing.T, db *gorm.DB) *Manager {
	return NewManagerWith(
		NewGormStore(db),
		func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) },
		WithTagResolver(NewTagResolver(db)),
		WithClassResolver(NewClassResolver(db)),
		WithTagNames(NewTagNames(db)),
		WithClassNames(NewClassNames(db)),
	)
}

func TestGormStoreCreateWithTagsClassesI18n(t *testing.T) {
	db := newWebTestDB(t)
	m := gormWebManager(t, db)
	ctx := context.Background()

	d, err := m.Create(ctx, Input{
		"type_id": mustJSON(t, 11),
		"name":    mustJSON(t, "站点"),
		"tags":    mustJSON(t, []string{"剧情"}),
		"classes": mustJSON(t, []string{"长篇"}),
		"i18n":    mustJSON(t, map[string]any{"en": map[string]any{"name": "Site"}}),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(d.Tags) != 1 || d.Tags[0] != "剧情" {
		t.Fatalf("tags = %v", d.Tags)
	}
	if len(d.Classes) != 1 || d.Classes[0] != "长篇" {
		t.Fatalf("classes = %v", d.Classes)
	}
	if d.I18n["en"].Name != "Site" {
		t.Fatalf("i18n = %+v", d.I18n)
	}

	var count int64
	db.Table("content_tag").Where("mid = ? AND rid = ?", MID, d.ID).Count(&count)
	if count != 1 {
		t.Fatalf("content_tag count = %d, want 1", count)
	}
	db.Table("content_class").Where("mid = ? AND rid = ?", MID, d.ID).Count(&count)
	if count != 1 {
		t.Fatalf("content_class count = %d, want 1", count)
	}
	db.Table("website_i18n").Where("website_id = ?", d.ID).Count(&count)
	if count != 1 {
		t.Fatalf("website_i18n count = %d, want 1", count)
	}
}

func TestGormStoreTypeInvalid(t *testing.T) {
	db := newWebTestDB(t)
	m := gormWebManager(t, db)
	// type 999 does not exist → website_type_invalid.
	_, err := m.Create(context.Background(), Input{"type_id": mustJSON(t, 999), "name": mustJSON(t, "x")})
	if err == nil || Code(err) != CodeWebsiteTypeInvalid {
		t.Fatalf("Create(type=999) err = %v, want website_type_invalid", err)
	}
}
