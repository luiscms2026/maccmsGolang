package search

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/searchpage"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMapSearchError(t *testing.T) {
	cases := []struct {
		err    error
		status int
	}{
		{searchpage.ErrNotFound, http.StatusNotFound},
		{searchpage.ErrValidationFailed, http.StatusUnprocessableEntity},
		{searchpage.ErrSearchDisabled, http.StatusForbidden},
		{searchpage.ErrVerificationRequired, http.StatusForbidden},
		{searchpage.ErrTooManyRequests, http.StatusTooManyRequests},
	}
	for _, c := range cases {
		res, err := mapSearchError(c.err)
		if err != nil || res.Kind != resolve.KindReject || res.Status != c.status {
			t.Errorf("mapSearchError(%v) = (%+v,%v), want reject %d", c.err, res, err, c.status)
		}
	}
}

func TestResolverProjection(t *testing.T) {
	db := newSearchDB(t)
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, sub, en, status, updated_at) VALUES (1, 1, '热门影片', 'sub', 'hot', 1, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	svc := searchpage.New(db, searchpage.Config{SiteName: "测试站", DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	r := New(svc, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-search -> (%+v,%v)", res, err)
	}
	fr, err := r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/search", Query: map[string][]string{"wd": {"热门"}}})
	if err != nil || fr.page.Template != "default/vod_search" || fr.search == nil || len(fr.search.Items) == 0 {
		t.Fatalf("search -> (%+v,%v)", fr.page, err)
	}
}

var tables = map[string]string{
	"vod": `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', score REAL, year INTEGER NOT NULL DEFAULT 0, area TEXT NOT NULL DEFAULT '', hits INTEGER NOT NULL DEFAULT 0, updated_at DATETIME, recycled_at DATETIME)`,
}

func newSearchDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "search.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for name, ddl := range tables {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	for _, module := range []string{"art", "manga", "actor", "role", "topic", "website"} {
		if err := db.Exec("CREATE TABLE " + module + " AS SELECT * FROM vod WHERE 0").Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}
