package topic

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/topicpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestParseTopicPath(t *testing.T) {
	cases := []struct {
		path string
		kind topicKind
		id   string
		ok   bool
	}{
		{"/topic", topicKindList, "", true},
		{"/en/topic", topicKindList, "", true},
		{"/topic/1.html", topicKindDetail, "1", true},
		{"/en/topic/42.html", topicKindDetail, "42", true},
		{"/vod/1.html", topicKindList, "", false},
	}
	for _, c := range cases {
		kind, id, ok := parseTopicPath(c.path)
		if kind != c.kind || id != c.id || ok != c.ok {
			t.Errorf("parseTopicPath(%q) = (%d,%q,%v), want (%d,%q,%v)", c.path, kind, id, ok, c.kind, c.id, c.ok)
		}
	}
}

func TestMapTopicError(t *testing.T) {
	if res, err := mapTopicError(topicpage.ErrNotFound); err != nil || res.Kind != resolve.KindReject || res.Status != http.StatusNotFound {
		t.Fatalf("not_found -> (%+v,%v), want reject 404", res, err)
	}
	if res, err := mapTopicError(topicpage.ErrValidationFailed); err != nil || res.Status != http.StatusUnprocessableEntity {
		t.Fatalf("validation -> (%+v,%v), want reject 422", res, err)
	}
}

func TestResolverProjection(t *testing.T) {
	db := newTopicDB(t)
	seed(t, db)

	svc := topicpage.New(db, urlrule.New(urlrule.DefaultConfig(), nil), topicpage.Config{
		SiteName:     "测试站",
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans", "en"},
	})
	r := New(svc, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	// Non-topic route -> miss.
	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-topic -> (%+v,%v), want miss", res, err)
	}

	// List.
	fr, err := r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/topic"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if fr.page.Template != "default/topic_index" || fr.page.Title != "专题 - 测试站" || fr.page.Canonical != "/topic" {
		t.Fatalf("list page = %+v", fr.page)
	}
	if fr.topic == nil || len(fr.topic.Items) == 0 {
		t.Fatalf("list topic = %+v", fr.topic)
	}

	// Detail.
	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/topic/1.html"})
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if fr.page.Template != "default/topic_detail" || fr.page.Title != "专题一 - 测试站" || fr.page.Canonical != "/topic/1.html" {
		t.Fatalf("detail page = %+v", fr.page)
	}
	if fr.topic == nil || fr.topic.Topic == nil || fr.topic.Topic.ID != 1 {
		t.Fatalf("detail topic = %+v", fr.topic)
	}
}

var tables = map[string]string{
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

func newTopicDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "topic.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for name, ddl := range tables {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}

func seed(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec(`INSERT INTO topic (id, name, en, sub, status, blurb, remarks, hits, updated_at)
		VALUES (1, '专题一', 'en-1', 'sub', 1, 'blurb', 'rem', 5, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed topic: %v", err)
	}
}
