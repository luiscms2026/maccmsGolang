package website

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/websitepage"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestParseWebsitePath(t *testing.T) {
	cases := []struct {
		path string
		kind websiteKind
		id   string
		ok   bool
	}{
		{"/website", websiteKindList, "", true},
		{"/en/website", websiteKindList, "", true},
		{"/website/1.html", websiteKindDetail, "1", true},
		{"/en/website/42.html", websiteKindDetail, "42", true},
		{"/vod/1.html", websiteKindList, "", false},
	}
	for _, c := range cases {
		kind, id, ok := parseWebsitePath(c.path)
		if kind != c.kind || id != c.id || ok != c.ok {
			t.Errorf("parseWebsitePath(%q) = (%d,%q,%v), want (%d,%q,%v)", c.path, kind, id, ok, c.kind, c.id, c.ok)
		}
	}
}

func TestMapWebsiteError(t *testing.T) {
	cases := []struct {
		err    error
		status int
	}{
		{websitepage.ErrNotFound, http.StatusNotFound},
		{websitepage.ErrForbidden, http.StatusForbidden},
		{websitepage.ErrValidationFailed, http.StatusUnprocessableEntity},
		{websitepage.ErrContentListDisabled, http.StatusForbidden},
		{websitepage.ErrVerificationRequired, http.StatusForbidden},
	}
	for _, c := range cases {
		res, err := mapWebsiteError(c.err)
		if err != nil || res.Kind != resolve.KindReject || res.Status != c.status {
			t.Errorf("mapWebsiteError(%v) = (%+v,%v), want reject %d", c.err, res, err, c.status)
		}
	}
	if _, err := mapWebsiteError(websitepage.ErrDependencyUnavailable); err == nil {
		t.Fatalf("dependency_unavailable -> nil error, want 502/503")
	}
}

func TestResolverProjection(t *testing.T) {
	db := newWebsiteDB(t)
	seed(t, db)

	svc := websitepage.New(db, urlrule.New(urlrule.DefaultConfig(), nil), websitepage.Config{
		SiteName:     "测试站",
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans", "en"},
	}).WithShowGate(allowGate{}).WithAccessPolicy(allowPolicy{allowDetail: true})

	r := New(svc, func(context.Context, string) (websitepage.Identity, error) { return websitepage.Guest, nil }, nil, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	// Non-website -> miss.
	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-website -> (%+v,%v), want miss", res, err)
	}

	// List.
	fr, err := r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/website"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if fr.page.Template != "default/website_index" || fr.page.Title != "网址导航 - 测试站" || fr.page.Canonical != "/website" {
		t.Fatalf("list page = %+v", fr.page)
	}
	if fr.website == nil || len(fr.website.Items) == 0 {
		t.Fatalf("list website = %+v", fr.website)
	}

	// Detail.
	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/website/1.html"})
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if fr.page.Template != "default/website_detail" || fr.page.Title != "网站一 - 测试站" || fr.page.Canonical != "/website/1.html" {
		t.Fatalf("detail page = %+v", fr.page)
	}
	if fr.website == nil || fr.website.Website == nil || fr.website.Website.ID != 1 {
		t.Fatalf("detail website = %+v", fr.website)
	}
}

type allowPolicy struct {
	allowDetail bool
}

func (p allowPolicy) AllowDetail(context.Context, websitepage.Identity, int32) (bool, error) {
	return p.allowDetail, nil
}

type allowGate struct{}

func (allowGate) CheckShow(context.Context, string) error { return nil }

var tables = map[string]string{
	"website": `CREATE TABLE website (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '', pic_screenshot TEXT, logo TEXT NOT NULL DEFAULT '', area TEXT NOT NULL DEFAULT '',
		lang TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0,
		score REAL NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0,
		down INTEGER NOT NULL DEFAULT 0, remarks TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '',
		content TEXT, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME
	)`,
	"website_i18n": `CREATE TABLE website_i18n (
		website_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '', content TEXT, area TEXT NOT NULL DEFAULT '', language TEXT NOT NULL DEFAULT '',
		tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (website_id, lang)
	)`,
	"content_tag":   `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
	"tag":           `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	"content_class": `CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
	"class":         `CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
}

func newWebsiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "website.db") + "?_txlock=immediate"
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
	if err := db.Exec(`INSERT INTO website (id, type_id, name, sub, en, status, letter, pic, area, lang, hits, updated_at)
		VALUES (1, 1, '网站一', 'sub', 'en-1', 1, 'A', '/p', '中国内地', 'zh', 5, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed website: %v", err)
	}
}
