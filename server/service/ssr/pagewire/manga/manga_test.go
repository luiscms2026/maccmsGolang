package manga

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mangapage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestParseMangaPath(t *testing.T) {
	cases := []struct {
		path     string
		kind     mangaKind
		id       string
		sid, nid int
		ok       bool
	}{
		{"/manga", mangaKindList, "", 0, 0, true},
		{"/en/manga", mangaKindList, "", 0, 0, true},
		{"/manga/1.html", mangaKindDetail, "1", 0, 0, true},
		{"/manga/1/2/3", mangaKindChapter, "1", 2, 3, true},
		{"/en/manga/42/1/5", mangaKindChapter, "42", 1, 5, true},
		{"/manga/1/2", mangaKindList, "", 0, 0, false},
		{"/vod/1.html", mangaKindList, "", 0, 0, false},
	}
	for _, c := range cases {
		kind, id, sid, nid, ok := parseMangaPath(c.path)
		if kind != c.kind || id != c.id || sid != c.sid || nid != c.nid || ok != c.ok {
			t.Errorf("parseMangaPath(%q) = (%d,%q,%d,%d,%v)", c.path, kind, id, sid, nid, ok)
		}
	}
}

func TestResolverProjection(t *testing.T) {
	db := newMangaDB(t)
	seed(t, db)

	svc := mangapage.New(db, urlrule.New(urlrule.DefaultConfig(), nil), mangapage.Config{
		SiteName:     "测试站",
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans"},
	}).WithAccessPolicy(allowPolicy{})

	r := New(svc, func(context.Context, string) (mangapage.Identity, error) { return mangapage.Guest, nil }, nil, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-manga -> (%+v,%v)", res, err)
	}

	fr, err := r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/manga"})
	if err != nil || fr.page.Template != "default/manga_index" || fr.page.Canonical != "/manga" {
		t.Fatalf("list -> (%+v,%v)", fr.page, err)
	}
	if fr.manga == nil || len(fr.manga.Items) == 0 {
		t.Fatalf("list manga = %+v", fr.manga)
	}

	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/manga/1.html"})
	if err != nil || fr.page.Template != "default/manga_detail" || fr.page.Canonical != "/manga/1.html" || fr.manga.Manga == nil {
		t.Fatalf("detail -> (%+v,%v)", fr.page, err)
	}

	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/manga/1/0/1"})
	if err != nil || fr.page.Template != "default/manga_chapter" || fr.page.Canonical != "/manga/1/0/1" || fr.manga.Chapter == nil {
		t.Fatalf("chapter -> (%+v,%v)", fr.page, err)
	}
}

type allowPolicy struct{}

func (allowPolicy) AllowList(context.Context, mangapage.Identity, int32) (bool, error) {
	return true, nil
}
func (allowPolicy) AllowRead(context.Context, mangapage.Identity, int32) (bool, error) {
	return true, nil
}
func (allowPolicy) IsPointsExempt(context.Context, mangapage.Identity) (bool, error) {
	return false, nil
}
func (allowPolicy) HiddenTypeIDs(context.Context, mangapage.Identity) ([]int32, error) {
	return nil, nil
}

var tables = map[string]string{
	"manga": `CREATE TABLE manga (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', source_name TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', pic_slide TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, points INTEGER NOT NULL DEFAULT 0,
		points_detail INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0,
		score REAL NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, pwd TEXT NOT NULL DEFAULT '', pwd_url TEXT NOT NULL DEFAULT '',
		content TEXT, serial TEXT NOT NULL DEFAULT '0', total INTEGER NOT NULL DEFAULT 0, chapter_from TEXT NOT NULL DEFAULT '',
		age_rating INTEGER NOT NULL DEFAULT 0, is_vip INTEGER NOT NULL DEFAULT 0, copyright_info TEXT NOT NULL DEFAULT '',
		created_at DATETIME, updated_at DATETIME, recycled_at DATETIME
	)`,
	"manga_i18n": `CREATE TABLE manga_i18n (
		manga_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', content TEXT, tag TEXT NOT NULL DEFAULT '',
		class TEXT NOT NULL DEFAULT '', PRIMARY KEY (manga_id, lang)
	)`,
	"manga_chapter": `CREATE TABLE manga_chapter (
		id INTEGER PRIMARY KEY AUTOINCREMENT, manga_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0,
		nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '', pages TEXT
	)`,
	"content_tag":   `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
	"tag":           `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	"content_class": `CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
	"class":         `CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
	"type":          `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '')`,
	"type_i18n":     `CREATE TABLE type_i18n (type_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (type_id, lang))`,
}

func newMangaDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "manga.db") + "?_txlock=immediate"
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
	if err := db.Exec(`INSERT INTO type (id, en, name) VALUES (1, 'comic', '漫画')`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO manga (id, type_id, name, sub, en, status, blurb, chapter_from, updated_at) VALUES (1, 1, '漫画一', 'sub', 'en-1', 1, 'blurb', '源一', ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed manga: %v", err)
	}
	if err := db.Exec(`INSERT INTO manga_chapter (manga_id, sid, nid, name, url, pages) VALUES (1, 0, 1, '第1话', 'http://x/1', '["http://x/1.jpg"]')`).Error; err != nil {
		t.Fatalf("seed chapter: %v", err)
	}
}
