package arts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gin-gonic/gin"
)

// wireSchema creates the art / art_i18n / tag / class / content_tag / class /
// content_relation / type tables the production factory needs. SQLite stands in
// for MySQL here to prove the factory composes the real GORM stores, never the
// in-memory stores.
func wireSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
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
}

type wireSink struct {
	bumps int
	syncs int
}

func (w *wireSink) BumpDomain(context.Context, string) error                       { w.bumps++; return nil }
func (w *wireSink) InvalidateContent(context.Context, string, int32, *int32) error { return nil }
func (w *wireSink) SyncMeili(context.Context, int, []int32)                        { w.syncs++ }

func TestProductionFactoryUsesGormStores(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "wire.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	wireSchema(t, db)

	sink := &wireSink{}
	api := NewProductionArtsApi(db, allowAllActor(), sink)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitArtsRouter(r.Group("/admin"), api)

	// Create persists through the art GORM store + writes tags/classes/i18n.
	body := `{"type_id":10,"name":"  标题  ","pages":[{"title":"T","note":"","content":"正文"}],"tags":["剧情"],"classes":["长篇"],"i18n":{"en":{"name":"Title"}}}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/arts", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	data, ok := env.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("data not object: %#v", env.Data)
	}
	id := int32(data["id"].(float64))

	var count int64
	if err := db.Table("art").Where("id = ? AND name = ?", id, "标题").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("art persisted count=%d err=%v, want 1", count, err)
	}
	// tags/classes/i18n written via the GORM store.
	if err := db.Table("content_tag").Where("mid = 2 AND rid = ?", id).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("content_tag count=%d err=%v, want 1", count, err)
	}
	if err := db.Table("art_i18n").Where("art_id = ?", id).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("art_i18n count=%d err=%v, want 1", count, err)
	}
	// The invalidation sink fired on create.
	if sink.bumps == 0 || sink.syncs == 0 {
		t.Fatalf("invalidation not fired: bumps=%d syncs=%d", sink.bumps, sink.syncs)
	}
}
