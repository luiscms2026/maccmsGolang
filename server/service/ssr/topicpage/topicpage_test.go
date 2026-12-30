package topicpage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var testTables = map[string]string{
	"topic": `CREATE TABLE topic (
		id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '',
		sub TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, sort INTEGER NOT NULL DEFAULT 0,
		letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', tpl TEXT NOT NULL DEFAULT '',
		mid_scope TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '',
		pic_slide TEXT NOT NULL DEFAULT '', seo_key TEXT NOT NULL DEFAULT '', seo_des TEXT NOT NULL DEFAULT '',
		seo_title TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '',
		level INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0,
		score REAL NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0,
		content TEXT, updated_at DATETIME, recycled_at DATETIME
	)`,
	"topic_i18n": `CREATE TABLE topic_i18n (
		topic_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '', seo_key TEXT NOT NULL DEFAULT '', seo_des TEXT NOT NULL DEFAULT '',
		seo_title TEXT NOT NULL DEFAULT '', content TEXT, type TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '',
		tag TEXT NOT NULL DEFAULT '', PRIMARY KEY (topic_id, lang)
	)`,
	"content_relation": `CREATE TABLE content_relation (
		id INTEGER PRIMARY KEY AUTOINCREMENT, src_mid INTEGER NOT NULL, src_id INTEGER NOT NULL,
		dst_mid INTEGER NOT NULL, dst_id INTEGER NOT NULL DEFAULT 0, dst_name TEXT NOT NULL DEFAULT '',
		sort INTEGER NOT NULL DEFAULT 0
	)`,
	"content_tag": `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
	"tag":         `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	"vod":         `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', hits INTEGER NOT NULL DEFAULT 0, updated_at DATETIME, recycled_at DATETIME)`,
	"art":         `CREATE TABLE art (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', hits INTEGER NOT NULL DEFAULT 0, updated_at DATETIME, recycled_at DATETIME)`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "topicpage.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for name, ddl := range testTables {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}

func newService(t *testing.T, db *gorm.DB) *Service {
	t.Helper()
	return New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{
		SiteName:     "测试站",
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans", "en"},
	})
}

func seedTopic(t *testing.T, db *gorm.DB, id uint32, name string, status int) {
	t.Helper()
	if err := db.Exec(`INSERT INTO topic (id, name, en, sub, status, blurb, remarks, hits, updated_at)
		VALUES (?, ?, ?, 'sub', ?, 'blurb', 'rem', 5, ?)`,
		id, name, "en-"+name, status, time.Now()).Error; err != nil {
		t.Fatalf("seed topic %d: %v", id, err)
	}
}

func TestListValidationFailed(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"bogus": {"1"}}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("unknown key err = %v, want validation_failed", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"page": {"0"}}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("page=0 err = %v, want validation_failed", err)
	}
}

func TestListFilterSortPaginate(t *testing.T) {
	db := newTestDB(t)
	for i := 1; i <= 5; i++ {
		seedTopic(t, db, uint32(i), "专题"+string(rune('0'+i)), 1)
	}
	s := newService(t, db)
	data, err := s.List(context.Background(), "zh-Hans", map[string][]string{
		"order": {"id"}, "per_page": {"2"}, "page": {"2"},
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Pagination.Total != 5 || data.Pagination.TotalPages != 3 || data.Pagination.Page != 2 || len(data.Items) != 2 {
		t.Fatalf("pagination = %+v, items = %+v", data.Pagination, data.Items)
	}
	// order=id desc -> page 2 = ids 3,2.
	if data.Items[0].ID != 3 || data.Items[1].ID != 2 {
		t.Fatalf("items ids = %d,%d, want 3,2", data.Items[0].ID, data.Items[1].ID)
	}
	if data.Items[0].URL != "/topic/3.html" {
		t.Fatalf("url = %q, want /topic/3.html", data.Items[0].URL)
	}
}

func TestListI18nOverlay(t *testing.T) {
	db := newTestDB(t)
	seedTopic(t, db, 1, "专题一", 1)
	if err := db.Exec(`INSERT INTO topic_i18n (topic_id, lang, name, sub, blurb) VALUES (1, 'en', 'Topic One', 'Sub EN', 'Blurb EN')`).Error; err != nil {
		t.Fatalf("seed i18n: %v", err)
	}
	s := newService(t, db)
	data, err := s.List(context.Background(), "en", map[string][]string{"per_page": {"10"}})
	if err != nil {
		t.Fatalf("list en: %v", err)
	}
	if len(data.Items) != 1 || data.Items[0].Name != "Topic One" || data.Items[0].Sub != "Sub EN" {
		t.Fatalf("en items = %+v", data.Items)
	}
}

func TestDetailRelatedContent(t *testing.T) {
	db := newTestDB(t)
	seedTopic(t, db, 1, "专题一", 1)
	// tag 1
	if err := db.Exec(`INSERT INTO tag (id, name) VALUES (1, '标签甲')`).Error; err != nil {
		t.Fatalf("seed tag: %v", err)
	}
	// exact: topic 1 -> vod 10
	if err := db.Exec(`INSERT INTO content_relation (src_mid, src_id, dst_mid, dst_id, sort) VALUES (3, 1, 1, 10, 0)`).Error; err != nil {
		t.Fatalf("seed relation: %v", err)
	}
	// fuzzy: topic 1 tag 1; vod 10 (dedupe) + vod 11 both tag 1
	if err := db.Exec(`INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (3, 1, 1, 0)`).Error; err != nil {
		t.Fatalf("seed topic tag: %v", err)
	}
	if err := db.Exec(`INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (1, 10, 1, 0), (1, 11, 1, 0)`).Error; err != nil {
		t.Fatalf("seed vod tags: %v", err)
	}
	// visible vods 10, 11, 12 (12 not tagged)
	for _, id := range []uint32{10, 11, 12} {
		if err := db.Exec(`INSERT INTO vod (id, name, en, status, pic, hits, updated_at) VALUES (?, '影片', 'v', 1, '/p', 1, ?)`, id, time.Now()).Error; err != nil {
			t.Fatalf("seed vod: %v", err)
		}
	}
	// topic_i18n for detail tags
	if err := db.Exec(`INSERT INTO topic_i18n (topic_id, lang, name, tag) VALUES (1, 'zh-Hans', '', '')`).Error; err != nil {
		t.Fatalf("seed topic i18n: %v", err)
	}

	s := newService(t, db)
	data, err := s.Detail(context.Background(), "zh-Hans", "1", 1, 10)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if data.Topic == nil || data.Topic.Name != "专题一" || data.Topic.URL != "/topic/1.html" {
		t.Fatalf("topic = %+v", data.Topic)
	}
	// related = exact vod10 + fuzzy vod11 (vod10 deduped), vod12 not tagged.
	if len(data.Related) != 2 || data.Related[0].ID != 10 || data.Related[1].ID != 11 {
		t.Fatalf("related = %+v, want [10, 11]", data.Related)
	}
	if data.RelatedPagination == nil || data.RelatedPagination.Total != 2 || data.RelatedPagination.Limit != 10 {
		t.Fatalf("related pagination = %+v", data.RelatedPagination)
	}
}

func TestDetailNotFound(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.Detail(context.Background(), "zh-Hans", "999", 1, 20); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want not_found", err)
	}
}
