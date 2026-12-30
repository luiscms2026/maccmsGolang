package manga

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newMangaTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "manga.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddl := []string{
		`CREATE TABLE manga (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0, group_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', source_name TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', pic_slide TEXT NOT NULL DEFAULT '', pic_screenshot TEXT, blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', tpl TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, is_locked INTEGER NOT NULL DEFAULT 0, points INTEGER NOT NULL DEFAULT 0, points_detail INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0, score_all INTEGER NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, pwd TEXT NOT NULL DEFAULT '', pwd_url TEXT NOT NULL DEFAULT '', content TEXT, serial TEXT NOT NULL DEFAULT '0', total INTEGER NOT NULL DEFAULT 0, chapter_from TEXT NOT NULL DEFAULT '', age_rating INTEGER NOT NULL DEFAULT 0, orientation INTEGER NOT NULL DEFAULT 0, is_vip INTEGER NOT NULL DEFAULT 0, copyright_info TEXT NOT NULL DEFAULT '', hits_at DATETIME, made_at DATETIME, last_chapter_at DATETIME, recycled_at DATETIME, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE manga_i18n (manga_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', content TEXT, status INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'manual', updated_at DATETIME, PRIMARY KEY (manga_id, lang))`,
		`CREATE TABLE manga_chapter (id INTEGER PRIMARY KEY AUTOINCREMENT, manga_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '', pages TEXT, created_at DATETIME, UNIQUE (manga_id, sid, nid))`,
		`CREATE TABLE type (id INTEGER PRIMARY KEY, mid INTEGER NOT NULL DEFAULT 0, pid INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, slug TEXT NOT NULL UNIQUE, use_count INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, mid INTEGER NOT NULL DEFAULT 0, use_count INTEGER NOT NULL DEFAULT 0, UNIQUE (mid, name))`,
		`CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
		`CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
		`CREATE TABLE content_relation (id INTEGER PRIMARY KEY AUTOINCREMENT, src_mid INTEGER NOT NULL, src_id INTEGER NOT NULL, dst_mid INTEGER NOT NULL, dst_id INTEGER NOT NULL DEFAULT 0, dst_name TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE vod (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE art (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema %q: %v", stmt, err)
		}
	}
	if err := db.Exec(`INSERT INTO type (id, mid, pid) VALUES (12, 12, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	return db
}

func gormMangaService(t *testing.T, db *gorm.DB) *MangaService {
	return NewMangaServiceWith(
		NewGormStore(db),
		NewTypeLookup(db),
		WithTagResolver(NewTagResolver(db)),
		WithClassResolver(NewClassResolver(db)),
		WithTagNames(NewTagNames(db)),
		WithClassNames(NewClassNames(db)),
		WithRelationExists(NewRelationExists(db)),
	)
}

func TestGormStoreCreateWithChaptersTagsI18n(t *testing.T) {
	db := newMangaTestDB(t)
	svc := gormMangaService(t, db)
	ctx := context.Background()

	d, err := svc.Create(ctx, MangaInput{
		TypeID: i32(12), Name: str("漫画"),
		Tags: []string{"剧情"}, Classes: []string{"长篇"},
		I18n:     map[string]*I18nInput{"en": {Name: "Manga"}},
		Chapters: []Source{{SID: i(1), Name: "src", Chapters: []Chapter{{NID: i(1), Name: "第1话", URL: "http://x", Pages: []string{"p1"}}}}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(d.Tags) != 1 || d.Tags[0] != "剧情" {
		t.Fatalf("tags = %v", d.Tags)
	}
	if len(d.Chapters) != 1 || d.Chapters[0].NID != 1 {
		t.Fatalf("chapters = %+v", d.Chapters)
	}
	if d.I18n["en"].Name != "Manga" {
		t.Fatalf("i18n = %+v", d.I18n)
	}

	var count int64
	db.Table("content_tag").Where("mid = ? AND rid = ?", MID, d.ID).Count(&count)
	if count != 1 {
		t.Fatalf("content_tag count = %d, want 1", count)
	}
	db.Table("manga_chapter").Where("manga_id = ?", d.ID).Count(&count)
	if count != 1 {
		t.Fatalf("manga_chapter count = %d, want 1", count)
	}
	db.Table("manga_i18n").Where("manga_id = ?", d.ID).Count(&count)
	if count != 1 {
		t.Fatalf("manga_i18n count = %d, want 1", count)
	}
}
