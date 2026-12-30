package vod

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/vodpage"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestParseVodPath(t *testing.T) {
	cases := []struct {
		path     string
		kind     vodKind
		id       string
		sid, nid int
		ok       bool
	}{
		{"/vod", vodKindList, "", 0, 0, true},
		{"/vod/1.html", vodKindDetail, "1", 0, 0, true},
		{"/play/1/0/1", vodKindPlay, "1", 0, 1, true},
		{"/topic/1.html", vodKindList, "", 0, 0, false},
	}
	for _, c := range cases {
		kind, id, sid, nid, ok := parseVodPath(c.path)
		if kind != c.kind || id != c.id || sid != c.sid || nid != c.nid || ok != c.ok {
			t.Errorf("parseVodPath(%q) = (%d,%q,%d,%d,%v)", c.path, kind, id, sid, nid, ok)
		}
	}
}

func TestMapVodError(t *testing.T) {
	if res, err := mapVodError(vodpage.ErrNotFound); err != nil || res.Kind != resolve.KindReject || res.Status != http.StatusNotFound {
		t.Fatalf("not_found -> (%+v,%v)", res, err)
	}
	if res, err := mapVodError(vodpage.ErrForbidden); err != nil || res.Status != http.StatusForbidden {
		t.Fatalf("forbidden -> (%+v,%v)", res, err)
	}
}

func TestResolverProjection(t *testing.T) {
	db := newVodDB(t)
	seed(t, db)
	svc := vodpage.New(db, urlrule.New(urlrule.DefaultConfig(), nil), vodpage.Config{SiteName: "测试站", DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}}).WithAccessPolicy(allowPolicy{})
	r := New(svc, func(context.Context, string) (vodpage.Identity, error) { return vodpage.Guest, nil }, nil, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "topic", ID: "1"}, resolve.Request{Path: "/topic/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-vod -> (%+v,%v)", res, err)
	}
	fr, err := r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/vod"})
	if err != nil || fr.page.Template != "default/vod_index" || fr.page.Canonical != "/vod" || fr.vod == nil || len(fr.vod.Items) == 0 {
		t.Fatalf("list -> (%+v,%v)", fr.page, err)
	}
	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || fr.page.Template != "default/vod_detail" || fr.page.Canonical != "/vod/1.html" || fr.vod.Vod == nil {
		t.Fatalf("detail -> (%+v,%v)", fr.page, err)
	}
}

type allowPolicy struct{}

func (allowPolicy) AllowList(context.Context, vodpage.Identity, int32) (bool, error) {
	return true, nil
}
func (allowPolicy) AllowDetail(context.Context, vodpage.Identity, int32) (bool, error) {
	return true, nil
}
func (allowPolicy) AllowPlay(context.Context, vodpage.Identity, int32) (bool, error) {
	return true, nil
}
func (allowPolicy) HiddenTypeIDs(context.Context, vodpage.Identity) ([]int32, error) { return nil, nil }

var tables = map[string]string{
	"vod":             `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', area TEXT NOT NULL DEFAULT '', lang TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '', year INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, is_end INTEGER NOT NULL DEFAULT 0, blurb TEXT NOT NULL DEFAULT '', content TEXT, total INTEGER NOT NULL DEFAULT 0, serial TEXT NOT NULL DEFAULT '0', tv TEXT NOT NULL DEFAULT '', weekday TEXT NOT NULL DEFAULT '', duration TEXT NOT NULL DEFAULT '', pubdate TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, pwd TEXT NOT NULL DEFAULT '', pwd_url TEXT NOT NULL DEFAULT '', has_plot INTEGER NOT NULL DEFAULT 0, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME)`,
	"vod_i18n":        `CREATE TABLE vod_i18n (vod_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', content TEXT, blurb TEXT NOT NULL DEFAULT '', PRIMARY KEY (vod_id, lang))`,
	"vod_person":      `CREATE TABLE vod_person (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, role INTEGER NOT NULL DEFAULT 1, name TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0)`,
	"vod_plot":        `CREATE TABLE vod_plot (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', detail TEXT)`,
	"vod_play_source": `CREATE TABLE vod_play_source (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, flag TEXT NOT NULL DEFAULT '', server TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', episode_num INTEGER NOT NULL DEFAULT 0)`,
	"vod_play_url":    `CREATE TABLE vod_play_url (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '')`,
	"content_tag":     `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
	"tag":             `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	"content_class":   `CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
	"class":           `CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
	"type":            `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '')`,
	"type_i18n":       `CREATE TABLE type_i18n (type_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (type_id, lang))`,
}

func newVodDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "vod.db") + "?_txlock=immediate"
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
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, sub, en, status, blurb, updated_at) VALUES (1, 1, '影片甲', 'sub', 'en-1', 1, 'blurb', ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_play_source (vod_id, sid, flag, server, episode_num) VALUES (1, 0, '线路一', 's1', 1)`).Error; err != nil {
		t.Fatalf("seed source: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_play_url (vod_id, sid, nid, name, url) VALUES (1, 0, 1, '第1集', 'http://x/1')`).Error; err != nil {
		t.Fatalf("seed url: %v", err)
	}
}
