package topics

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

func topicWireSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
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
}

type wireSink struct{ bumps, syncs int }

func (w *wireSink) BumpDomain(context.Context, string) error                       { w.bumps++; return nil }
func (w *wireSink) InvalidateContent(context.Context, string, int32, *int32) error { return nil }
func (w *wireSink) SyncMeili(context.Context, int, []int32)                        { w.syncs++ }

func TestProductionFactoryUsesGormStores(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "wire.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	topicWireSchema(t, db)

	sink := &wireSink{}
	api := NewProductionTopicsApi(db, fakeActor{id: 1, set: allSet}, sink)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitTopicsRouter(r.Group("/admin"), api)

	body := `{"name":"专题名","tags":["剧情"],"i18n":{"en":{"name":"Topic"}},"relations":[{"dst_mid":1,"dst_id":1}]}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/topics", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	id := int32(env.Data["id"].(float64))

	var count int64
	if err := db.Table("topic").Where("id = ? AND name = ?", id, "专题名").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("topic persisted count=%d err=%v, want 1", count, err)
	}
	if err := db.Table("topic_i18n").Where("topic_id = ?", id).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("topic_i18n count=%d err=%v, want 1", count, err)
	}
	if sink.bumps == 0 || sink.syncs == 0 {
		t.Fatalf("invalidation not fired: bumps=%d syncs=%d", sink.bumps, sink.syncs)
	}
}
