package pagewire

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp SQLite database with the v11 `config`, `domain`,
// `site` and `vod` tables (minimal columns the wiring reads). All data is
// synthetic.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "pages.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&sites.Domain{}, &sites.Site{}); err != nil {
		t.Fatalf("automigrate domain/site: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE config (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			scope VARCHAR(32) NOT NULL DEFAULT '',
			name VARCHAR(64) NOT NULL DEFAULT '',
			value JSON,
			remark VARCHAR(255) NOT NULL DEFAULT '',
			updated_at DATETIME,
			CONSTRAINT uk_scope_name UNIQUE (scope, name)
		)`,
		`CREATE TABLE plugin (slug TEXT PRIMARY KEY, status INTEGER)`,
		`CREATE TABLE theme_display_config (id INTEGER PRIMARY KEY, seos_json JSON)`,
		`CREATE TABLE content_tag (mid INTEGER,rid INTEGER,tag_id INTEGER,sort INTEGER)`,
		`CREATE TABLE tag (id INTEGER PRIMARY KEY,name TEXT)`,
		`CREATE TABLE user_group (id INTEGER PRIMARY KEY, status INTEGER, type_rules TEXT, popedom TEXT)`,
		`INSERT INTO user_group VALUES(1,1,'["*"]','{"*":{"2":true}}')`,
		`CREATE TABLE vod_play_url (vod_id INTEGER, sid INTEGER, nid INTEGER, name TEXT, url TEXT)`,
		`CREATE TABLE vod (
			jump_url TEXT DEFAULT '',
			points_play INTEGER DEFAULT 0, points_down INTEGER DEFAULT 0, pwd_play TEXT DEFAULT '', pwd_down TEXT DEFAULT '', copyright INTEGER DEFAULT 0,
 type_id INTEGER DEFAULT 0,group_id INTEGER DEFAULT 0,points INTEGER DEFAULT 0,pwd TEXT DEFAULT '',
			seo_title TEXT DEFAULT '',seo_des TEXT DEFAULT '',content TEXT,pic TEXT DEFAULT '',
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name VARCHAR(255) NOT NULL DEFAULT '',
			blurb VARCHAR(255) NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 0,
			recycled_at DATETIME
		)`,
		`CREATE TABLE type (
			id INTEGER PRIMARY KEY,
			name VARCHAR(60) NOT NULL DEFAULT '',
			en VARCHAR(60) NOT NULL DEFAULT '',
			mid INTEGER NOT NULL DEFAULT 1,
			pid INTEGER NOT NULL DEFAULT 0,
			status INTEGER NOT NULL DEFAULT 1,
			sort INTEGER NOT NULL DEFAULT 0
		)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

func insertConfig(t *testing.T, db *gorm.DB, scope, name string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %s.%s: %v", scope, name, err)
	}
	if err := db.Exec(`INSERT INTO config (scope, name, value) VALUES (?, ?, ?)`, scope, name, string(raw)).Error; err != nil {
		t.Fatalf("insert config %s.%s: %v", scope, name, err)
	}
}

// seedSite creates a site row and a bind_type=site domain row for it.
func seedSite(t *testing.T, db *gorm.DB, domain string, status uint8) int64 {
	t.Helper()
	site := &sites.Site{Name: "主站", Status: status}
	if err := db.Create(site).Error; err != nil {
		t.Fatalf("create site: %v", err)
	}
	d := &sites.Domain{Domain: domain, BindType: "site", BindID: &site.ID, Status: 1}
	if err := db.Create(d).Error; err != nil {
		t.Fatalf("create domain: %v", err)
	}
	return site.ID
}

func seedVod(t *testing.T, db *gorm.DB, name, blurb string, status int) {
	t.Helper()
	if err := db.Exec(`INSERT INTO vod (name, blurb, status) VALUES (?, ?, ?)`, name, blurb, status).Error; err != nil {
		t.Fatalf("insert vod: %v", err)
	}
}

// TestNewRequiresDatabase verifies the fail-explicit contract: nil db is an
// error, never a synthetic fallback.
func TestNewRequiresDatabase(t *testing.T) {
	if _, err := New(nil, nil, "", nil); err == nil {
		t.Fatal("New(nil db) = nil error, want fail-explicit")
	}
}

// TestResolveServesRealSiteAndContent wires the real adapters (nil Valkey) and
// verifies the resolve service serves the real publish-gated site and the real
// vod list/detail — never the synthetic home.
func TestResolveServesRealSiteAndContent(t *testing.T) {
	db := newTestDB(t)
	seedSite(t, db, "main.example", 1)
	insertConfig(t, db, "site", "url", "https://main.example")
	seedVod(t, db, "Film A", "blurb A", 1)
	seedVod(t, db, "Film B", "blurb B", 1)
	seedVod(t, db, "Draft", "hidden", 0)

	w, err := New(db, nil, "", nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	// Home: real published vods, newest first, the draft hidden.
	resp, err := w.Resolve.Resolve(ctx, resolve.Request{Method: "GET", Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve home: %v", err)
	}
	if resp.Kind != resolve.KindMiss || resp.Page == nil {
		t.Fatalf("home = kind %q page %v, want miss + page", resp.Kind, resp.Page)
	}
	if resp.Page.Title != "maccms" {
		t.Fatalf("home title = %q, want site name maccms", resp.Page.Title)
	}
	if len(resp.Page.Data.Items) != 2 {
		t.Fatalf("home items = %d, want 2 (draft hidden)", len(resp.Page.Data.Items))
	}
	if resp.Page.Data.Items[0].Title != "Film B" || resp.Page.Data.Items[1].Title != "Film A" {
		t.Fatalf("home order = %q,%q, want Film B,Film A (id desc)", resp.Page.Data.Items[0].Title, resp.Page.Data.Items[1].Title)
	}
	if resp.Page.Data.Items[0].URL != "/vod/2.html" {
		t.Fatalf("home item URL = %q, want /vod/2.html", resp.Page.Data.Items[0].URL)
	}
	if resp.License != nil {
		t.Fatal("nil Valkey must not grant a licence")
	}

	// Detail: real vod.
	resp, err = w.Resolve.Resolve(ctx, resolve.Request{Method: "GET", Host: "main.example", Path: "/vod/1.html"})
	if err != nil {
		t.Fatalf("Resolve detail: %v", err)
	}
	if resp.Kind != resolve.KindMiss || resp.Page == nil || resp.Page.Title != "Film A" || resp.Page.Description != "blurb A" {
		t.Fatalf("detail = %+v, want Film A with blurb", resp.Page)
	}

	// Detail with no data (draft status, unknown id) is a 404 reject.
	for _, path := range []string{"/vod/3.html", "/vod/999.html"} {
		resp, err = w.Resolve.Resolve(ctx, resolve.Request{Method: "GET", Host: "main.example", Path: path})
		if err != nil {
			t.Fatalf("Resolve %s: %v", path, err)
		}
		if resp.Kind != resolve.KindReject || resp.Status != 404 {
			t.Fatalf("detail %s = kind %q status %d, want reject 404", path, resp.Kind, resp.Status)
		}
	}

	// Disabled language prefix → 404 (site has default zh-Hans only).
	resp, err = w.Resolve.Resolve(ctx, resolve.Request{Method: "GET", Host: "main.example", Path: "/en/vod/1.html"})
	if err != nil {
		t.Fatalf("Resolve disabled lang: %v", err)
	}
	if resp.Kind != resolve.KindReject || resp.Status != 404 {
		t.Fatalf("disabled lang = kind %q status %d, want reject 404", resp.Kind, resp.Status)
	}
}

// TestResolveRejectsUnpublishedSite verifies the publish gate: a site row with
// status=0 rejects the home before any content is read.
func TestResolveRejectsUnpublishedSite(t *testing.T) {
	db := newTestDB(t)
	seedSite(t, db, "main.example", 0)
	insertConfig(t, db, "site", "url", "https://main.example")

	w, err := New(db, nil, "", nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, err := w.Resolve.Resolve(context.Background(), resolve.Request{Method: "GET", Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != resolve.KindReject || resp.Status != 404 {
		t.Fatalf("unpublished site = kind %q status %d, want reject 404", resp.Kind, resp.Status)
	}
}

// fakeVersionStore is an in-memory VersionStore for the ContentVersion and
// stateChecker unit tests.
type fakeVersionStore struct {
	mu   sync.Mutex
	data map[string]string
}

func newFakeVersionStore() *fakeVersionStore {
	return &fakeVersionStore{data: make(map[string]string)}
}

func (f *fakeVersionStore) Get(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.data[key]
	if !ok {
		return "", gorm.ErrRecordNotFound
	}
	return v, nil
}

func (f *fakeVersionStore) SetNX(_ context.Context, key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.data[key]; !ok {
		f.data[key] = value
	}
	return nil
}

func (f *fakeVersionStore) Incr(_ context.Context, key string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	if v, ok := f.data[key]; ok {
		_ = json.Unmarshal([]byte(v), &n)
	}
	n++
	f.data[key] = jsonNum(n)
	return n, nil
}

func jsonNum(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// TestContentVersionBumpAdvances verifies the SETNX 1 + INCR bump pattern: the
// first bump moves 1→2 so a post-bump version can never equal the baseline.
func TestContentVersionBumpAdvances(t *testing.T) {
	store := newFakeVersionStore()
	v := newContentVersion(store, "p:")
	ctx := context.Background()

	if got, err := v.Current(ctx); err != nil || got != 1 {
		t.Fatalf("initial Current = %d err=%v, want 1", got, err)
	}
	if err := v.Bump(ctx); err != nil {
		t.Fatalf("Bump: %v", err)
	}
	if got, _ := v.Current(ctx); got != 2 {
		t.Fatalf("post-bump Current = %d, want 2", got)
	}
}

// fakeSiteResolver implements resolve.SiteResolver with a fixed result.
type fakeSiteResolver struct {
	site *resolve.Site
	err  error
}

func (f fakeSiteResolver) Resolve(context.Context, string) (*resolve.Site, error) {
	return f.site, f.err
}

// TestStateCheckerRechecksVersionAndOnline verifies the write-time re-check:
// it reports the current version and re-resolves the licensed site's publish
// state, and fails closed on a site resolver error.
func TestStateCheckerRechecksVersionAndOnline(t *testing.T) {
	ctx := context.Background()
	version := newContentVersion(newFakeVersionStore(), "")

	online := &stateChecker{sites: fakeSiteResolver{site: &resolve.Site{Domain: "main.example", Published: true}}, version: version}
	state, err := online.Check(ctx, cachewrite.License{Domain: "main.example"})
	if err != nil || !state.Online || state.Version != 1 {
		t.Fatalf("online Check = %+v err=%v, want online version 1", state, err)
	}

	offline := &stateChecker{sites: fakeSiteResolver{site: &resolve.Site{Domain: "main.example", Published: false}}, version: version}
	state, err = offline.Check(ctx, cachewrite.License{Domain: "main.example"})
	if err != nil || state.Online {
		t.Fatalf("offline Check = %+v err=%v, want offline", state, err)
	}

	failed := &stateChecker{sites: fakeSiteResolver{err: context.Canceled}, version: version}
	if _, err := failed.Check(ctx, cachewrite.License{Domain: "main.example"}); err == nil {
		t.Fatal("site resolver error must fail closed (non-nil error)")
	}
}
