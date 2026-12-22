package topic

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newTopicTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "topic.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddl := []string{
		`CREATE TABLE topic (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 1, sort INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', tpl TEXT NOT NULL DEFAULT '', mid_scope TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', pic_slide TEXT NOT NULL DEFAULT '', seo_key TEXT NOT NULL DEFAULT '', seo_des TEXT NOT NULL DEFAULT '', seo_title TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0, score_all INTEGER NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, content TEXT, extend TEXT, hits_at DATETIME, made_at DATETIME, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME)`,
		`CREATE TABLE topic_i18n (topic_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', seo_key TEXT NOT NULL DEFAULT '', seo_des TEXT NOT NULL DEFAULT '', seo_title TEXT NOT NULL DEFAULT '', content TEXT, type TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'manual', updated_at DATETIME, PRIMARY KEY (topic_id, lang))`,
		`CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, slug TEXT NOT NULL UNIQUE, use_count INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
		`CREATE TABLE content_relation (id INTEGER PRIMARY KEY AUTOINCREMENT, src_mid INTEGER NOT NULL, src_id INTEGER NOT NULL, dst_mid INTEGER NOT NULL, dst_id INTEGER NOT NULL DEFAULT 0, dst_name TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE vod (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE art (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema %q: %v", stmt, err)
		}
	}
	if err := db.Exec(`INSERT INTO vod (id, name) VALUES (1, 'film')`).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	return db
}

func gormTopicManager(t *testing.T, db *gorm.DB) *Manager {
	return NewManagerWith(
		NewGormStore(db),
		func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) },
		WithRelationExists(NewRelationExists(db)),
		WithTagResolver(NewTagResolver(db)),
		WithTagNames(NewTagNames(db)),
	)
}

func TestGormStoreCreateWithTagsI18nRelations(t *testing.T) {
	db := newTopicTestDB(t)
	m := gormTopicManager(t, db)
	ctx := context.Background()

	d, err := m.Create(ctx, Input{
		"name":      mustJSON(t, "专题名"),
		"tags":      mustJSON(t, []string{"剧情", "悬疑"}),
		"i18n":      mustJSON(t, map[string]any{"en": map[string]any{"name": "Topic"}}),
		"relations": mustJSON(t, []map[string]any{{"dst_mid": 1, "dst_id": 1}}),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(d.Tags) != 2 || d.Tags[0] != "剧情" {
		t.Fatalf("tags = %v", d.Tags)
	}
	if d.I18n["en"].Name != "Topic" {
		t.Fatalf("i18n = %+v", d.I18n)
	}
	if len(d.Relations) != 1 || d.Relations[0].DstID != 1 {
		t.Fatalf("relations = %+v", d.Relations)
	}

	var count int64
	db.Table("content_tag").Where("mid = ? AND rid = ?", MID, d.ID).Count(&count)
	if count != 2 {
		t.Fatalf("content_tag count = %d, want 2", count)
	}
	db.Table("topic_i18n").Where("topic_id = ?", d.ID).Count(&count)
	if count != 1 {
		t.Fatalf("topic_i18n count = %d, want 1", count)
	}
	db.Table("content_relation").Where("src_mid = ? AND src_id = ?", MID, d.ID).Count(&count)
	if count != 1 {
		t.Fatalf("content_relation count = %d, want 1", count)
	}
}

func TestGormStoreRelationExistence(t *testing.T) {
	db := newTopicTestDB(t)
	m := gormTopicManager(t, db)
	ctx := context.Background()

	// dst_id that does not exist in vod → validation_failed.
	_, err := m.Create(ctx, Input{
		"name":      mustJSON(t, "x"),
		"relations": mustJSON(t, []map[string]any{{"dst_mid": 1, "dst_id": 999}}),
	})
	if err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("Create(relation dst_id=999) err = %v, want validation_failed", err)
	}
}
