package art

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestParseArtPath(t *testing.T) {
	cases := []struct {
		path string
		kind artKind
		id   string
		page int
		ok   bool
	}{
		{"/art", artKindList, "", 0, true},
		{"/en/art", artKindList, "", 0, true},
		{"/art/1.html", artKindDetail, "1", 0, true},
		{"/en/art/42.html", artKindDetail, "42", 0, true},
		{"/art/1/2", artKindRead, "1", 2, true},
		{"/en/art/42/3", artKindRead, "42", 3, true},
		{"/art/1/0", artKindRead, "1", 0, false},
		{"/art/1/abc", artKindRead, "1", 0, false},
		{"/art/1/1234567890", artKindRead, "1", 0, false},
		{"/art/1/0123", artKindRead, "1", 0, false},
		{"/vod/1.html", artKindList, "", 0, false},
	}
	for _, c := range cases {
		kind, id, page, ok := parseArtPath(c.path)
		if kind != c.kind || id != c.id || page != c.page || ok != c.ok {
			t.Errorf("parseArtPath(%q) = (%d,%q,%d,%v), want (%d,%q,%d,%v)", c.path, kind, id, page, ok, c.kind, c.id, c.page, c.ok)
		}
	}
}

func TestMapArtError(t *testing.T) {
	cases := []struct {
		err    error
		status int
	}{
		{artpage.ErrNotFound, http.StatusNotFound},
		{artpage.ErrForbidden, http.StatusForbidden},
		{artpage.ErrValidationFailed, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		res, err := mapArtError(c.err)
		if err != nil || res.Kind != resolve.KindReject || res.Status != c.status {
			t.Errorf("mapArtError(%v) = (%+v,%v), want reject %d", c.err, res, err, c.status)
		}
	}
	if _, err := mapArtError(artpage.ErrDependencyUnavailable); err == nil {
		t.Fatalf("dependency_unavailable -> nil error, want 502/503")
	}
}

func TestResolverDispatchAndProjection(t *testing.T) {
	db := newArtDB(t)
	seed(t, db)

	svc := artpage.New(db, urlrule.New(urlrule.DefaultConfig(), nil), artpage.Config{
		SiteName:     "测试站",
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans", "en"},
	}).WithAccessPolicy(allowPolicy{allowList: true, allowRead: true})

	r := New(svc, func(context.Context, string) (artpage.Identity, error) { return artpage.Guest, nil }, nil, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	// Non-art route -> miss.
	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-art -> (%+v,%v), want miss", res, err)
	}

	// Channel home.
	fr, err := r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/art"})
	if err != nil {
		t.Fatalf("channel: %v", err)
	}
	if fr.page.Template != "default/art_index" || fr.page.Title != "文章首页 - 测试站" || fr.page.Canonical != "/art" {
		t.Fatalf("channel page = %+v", fr.page)
	}
	if fr.art == nil || fr.art.Module != "art" || len(fr.art.HotItems) == 0 || len(fr.art.LatestItems) == 0 {
		t.Fatalf("channel art = %+v", fr.art)
	}
	if fr.art.TypeRoot == nil || fr.art.TypeRoot.Name != "资讯" || len(fr.art.TypeItems) != 1 {
		t.Fatalf("channel categories = %+v / %+v", fr.art.TypeRoot, fr.art.TypeItems)
	}

	// Detail.
	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/art/1.html"})
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if fr.page.Template != "default/art_detail" || fr.page.Title != "文章一 - 测试站" || fr.page.Canonical != "/art/1.html" || fr.page.Description != "blurb" {
		t.Fatalf("detail page = %+v", fr.page)
	}
	if fr.art == nil || fr.art.Art == nil || fr.art.Art.ID != 1 {
		t.Fatalf("detail art = %+v", fr.art)
	}

	// Read page.
	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/art/1/1"})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if fr.page.Template != "default/art_read" || fr.page.Canonical != "/art/1/1" {
		t.Fatalf("read page = %+v", fr.page)
	}
	if fr.art == nil || fr.art.ReadPage == nil || fr.art.ReadPage.Page != 1 || fr.art.ReadPage.Content != "正文1" {
		t.Fatalf("read art = %+v", fr.art)
	}
}

// --- doubles + sqlite ---

type allowPolicy struct {
	allowList bool
	allowRead bool
}

func (p allowPolicy) AllowList(context.Context, artpage.Identity, int32) (bool, error) {
	return p.allowList, nil
}
func (p allowPolicy) AllowRead(context.Context, artpage.Identity, int32) (bool, error) {
	return p.allowRead, nil
}
func (p allowPolicy) IsPointsExempt(context.Context, artpage.Identity) (bool, error) {
	return false, nil
}
func (p allowPolicy) HiddenTypeIDs(context.Context, artpage.Identity) ([]int32, error) {
	return nil, nil
}

var tables = map[string]string{
	"art": `CREATE TABLE art (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', source_name TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', pic_slide TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, points INTEGER NOT NULL DEFAULT 0,
		points_detail INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0,
		score REAL NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, pwd TEXT NOT NULL DEFAULT '', pwd_url TEXT NOT NULL DEFAULT '',
		title TEXT, note TEXT, content TEXT, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME
	)`,
	"art_i18n": `CREATE TABLE art_i18n (
		art_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', title TEXT, note TEXT, content TEXT,
		tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', PRIMARY KEY (art_id, lang)
	)`,
	"type": `CREATE TABLE type (
		id INTEGER PRIMARY KEY AUTOINCREMENT, pid INTEGER NOT NULL DEFAULT 0, mid INTEGER NOT NULL DEFAULT 0,
		en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, sort INTEGER NOT NULL DEFAULT 0
	)`,
	"type_i18n":     `CREATE TABLE type_i18n (type_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (type_id, lang))`,
	"content_tag":   `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
	"tag":           `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	"content_class": `CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
	"class":         `CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
}

func newArtDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "art.db") + "?_txlock=immediate"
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
	if err := db.Exec(`INSERT INTO art (id, type_id, name, sub, en, status, letter, author, pic, pic_thumb, blurb, remarks, level, hits, hits_week, points, pwd, pwd_url, title, note, content, updated_at)
		VALUES (1, 1, '文章一', 'sub', 'en-1', 1, 'A', '作者', '/p', '/t', 'blurb', 'rem', 1, 10, 5, 0, '', '', '标题1$$$标题2', 'note', '正文1$$$正文2', ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed art: %v", err)
	}
	if err := db.Exec(`INSERT INTO type (id, pid, mid, en, name, status, sort) VALUES (1, 0, 2, 'news', '资讯', 1, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
}
