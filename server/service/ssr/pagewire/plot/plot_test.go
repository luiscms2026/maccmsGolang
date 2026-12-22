package plot

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/plotpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestParsePlotPath(t *testing.T) {
	cases := []struct {
		path string
		kind plotKind
		id   string
		ok   bool
	}{
		{"/plot", plotKindList, "", true},
		{"/plot/search", plotKindList, "", true},
		{"/plot/1.html", plotKindDetail, "1", true},
		{"/en/plot/42.html", plotKindDetail, "42", true},
		{"/vod/1.html", plotKindList, "", false},
	}
	for _, c := range cases {
		kind, id, ok := parsePlotPath(c.path)
		if kind != c.kind || id != c.id || ok != c.ok {
			t.Errorf("parsePlotPath(%q) = (%d,%q,%v)", c.path, kind, id, ok)
		}
	}
}

func TestMapPlotError(t *testing.T) {
	if res, err := mapPlotError(plotpage.ErrNotFound); err != nil || res.Kind != resolve.KindReject || res.Status != http.StatusNotFound {
		t.Fatalf("not_found -> (%+v,%v)", res, err)
	}
	if res, err := mapPlotError(plotpage.ErrForbidden); err != nil || res.Status != http.StatusForbidden {
		t.Fatalf("forbidden -> (%+v,%v)", res, err)
	}
}

func TestResolverProjection(t *testing.T) {
	db := newPlotDB(t)
	seed(t, db)
	svc := plotpage.New(db, urlrule.New(urlrule.DefaultConfig(), nil), plotpage.Config{SiteName: "测试站", DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}}).WithAccessPolicy(allowPolicy{})
	r := New(svc, func(context.Context, string) (plotpage.Identity, error) { return plotpage.Guest, nil }, nil, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-plot -> (%+v,%v)", res, err)
	}

	fr, err := r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/plot"})
	if err != nil || fr.page.Template != "default/plot_index" || fr.page.Canonical != "/plot" || fr.plot == nil || len(fr.plot.Items) == 0 {
		t.Fatalf("list -> (%+v,%v)", fr.page, err)
	}

	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/plot/1.html"})
	if err != nil || fr.page.Template != "default/plot_detail" || fr.page.Canonical != "/plot/1" || fr.plot.Vod == nil || len(fr.plot.Vod.Plots) == 0 {
		t.Fatalf("detail -> (%+v,%v)", fr.page, err)
	}
}

type allowPolicy struct{}

func (allowPolicy) AllowDetail(context.Context, plotpage.Identity, int32) (bool, error) {
	return true, nil
}

var tables = map[string]string{
	"vod":       `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', area TEXT NOT NULL DEFAULT '', year INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, has_plot INTEGER NOT NULL DEFAULT 0, updated_at DATETIME, recycled_at DATETIME)`,
	"vod_i18n":  `CREATE TABLE vod_i18n (vod_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', PRIMARY KEY (vod_id, lang))`,
	"vod_plot":  `CREATE TABLE vod_plot (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', detail TEXT)`,
	"type":      `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '')`,
	"type_i18n": `CREATE TABLE type_i18n (type_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (type_id, lang))`,
}

func newPlotDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "plot.db") + "?_txlock=immediate"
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
	if err := db.Exec(`INSERT INTO type (id, en, name) VALUES (1, 'tv', '电视剧')`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, has_plot, updated_at) VALUES (1, 1, '影片甲', 'a', 1, 1, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_plot (vod_id, nid, name, detail) VALUES (1, 1, '第1集', '剧情1')`).Error; err != nil {
		t.Fatalf("seed plot: %v", err)
	}
}
