package live

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/livepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestParseLivePath(t *testing.T) {
	cases := []struct {
		path string
		kind liveKind
		id   string
		ok   bool
	}{
		{"/live", liveKindList, "", true},
		{"/en/live", liveKindList, "", true},
		{"/live/1.html", liveKindDetail, "1", true},
		{"/en/live/42.html", liveKindDetail, "42", true},
		{"/vod/1.html", liveKindList, "", false},
	}
	for _, c := range cases {
		kind, id, ok := parseLivePath(c.path)
		if kind != c.kind || id != c.id || ok != c.ok {
			t.Errorf("parseLivePath(%q) = (%d,%q,%v), want (%d,%q,%v)", c.path, kind, id, ok, c.kind, c.id, c.ok)
		}
	}
}

func TestMapLiveError(t *testing.T) {
	if res, err := mapLiveError(livepage.ErrNotFound); err != nil || res.Kind != resolve.KindReject || res.Status != http.StatusNotFound {
		t.Fatalf("not_found -> (%+v,%v), want reject 404", res, err)
	}
	if res, err := mapLiveError(livepage.ErrValidationFailed); err != nil || res.Status != http.StatusUnprocessableEntity {
		t.Fatalf("validation -> (%+v,%v), want reject 422", res, err)
	}
}

func TestResolverProjection(t *testing.T) {
	db := newLiveDB(t)
	seed(t, db)

	svc := livepage.New(db, urlrule.New(urlrule.DefaultConfig(), nil))
	r := New(svc, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	// Non-live -> miss.
	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-live -> (%+v,%v), want miss", res, err)
	}

	// List.
	fr, err := r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/live"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if fr.page.Template != "default/live_index" || fr.page.Title != "直播 - 测试站" || fr.page.Canonical != "/live" {
		t.Fatalf("list page = %+v", fr.page)
	}
	if fr.live == nil || len(fr.live.Items) == 0 || fr.live.CateID != 1 || len(fr.live.LiveCategories) != 1 {
		t.Fatalf("list live = %+v", fr.live)
	}

	// Detail.
	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/live/1.html"})
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if fr.page.Template != "default/live_detail" || fr.page.Title != "频道一 - 测试站" || fr.page.Canonical != "/live/1.html" {
		t.Fatalf("detail page = %+v", fr.page)
	}
	if fr.live == nil || fr.live.Live == nil || fr.live.Live.ID != 1 || len(fr.live.Channels) == 0 {
		t.Fatalf("detail live = %+v", fr.live)
	}
}

var tables = map[string]string{
	"live": `CREATE TABLE live (
		id INTEGER PRIMARY KEY AUTOINCREMENT, cate_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '',
		sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 1, sort INTEGER NOT NULL DEFAULT 0, level INTEGER NOT NULL DEFAULT 0,
		hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0,
		hits_month INTEGER NOT NULL DEFAULT 0, blurb TEXT NOT NULL DEFAULT '', content TEXT,
		updated_at DATETIME
	)`,
	"live_url": `CREATE TABLE live_url (
		id INTEGER PRIMARY KEY AUTOINCREMENT, live_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0,
		quality TEXT NOT NULL DEFAULT '', protocol TEXT NOT NULL DEFAULT 'hls', url TEXT NOT NULL DEFAULT ''
	)`,
	"live_category": `CREATE TABLE live_category (
		id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 1
	)`,
}

func newLiveDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "live.db") + "?_txlock=immediate"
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
	if err := db.Exec(`INSERT INTO live_category (id, name, en, status, sort) VALUES (1, '分类甲', 'a', 1, 0)`).Error; err != nil {
		t.Fatalf("seed category: %v", err)
	}
	if err := db.Exec(`INSERT INTO live (id, cate_id, name, en, status, blurb, content, sort, updated_at) VALUES (1, 1, '频道一', 'en', 1, 'blurb', 'content', 0, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed live: %v", err)
	}
}
