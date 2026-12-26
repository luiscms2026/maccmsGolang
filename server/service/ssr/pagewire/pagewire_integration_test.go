package pagewire

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/router/internalpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openMySQL connects to the isolated synthetic MySQL 8.4 instance. Gated on
// PAGEWIRE_TEST_MYSQL_DSN: unset → skip; set but unreachable → fail.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("PAGEWIRE_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("PAGEWIRE_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping mysql: %v", err)
	}
	return db
}

// openValkey connects to the isolated synthetic Valkey instance. Gated on
// PAGEWIRE_TEST_VALKEY_ADDR: unset → skip; set but unreachable → fail.
func openValkey(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("PAGEWIRE_TEST_VALKEY_ADDR")
	if addr == "" {
		t.Skip("PAGEWIRE_TEST_VALKEY_ADDR 未设置；需指向独立合成 Valkey 实例")
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 14})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		t.Fatalf("valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(context.Background()).Err(); err != nil {
		t.Fatalf("valkey flushdb: %v", err)
	}
	return rdb
}

// resetSchema drops the five synthetic tables so the test starts from empty.
func resetSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS plugin,user_group,user_group_map,user`,
		`DROP TABLE IF EXISTS theme_display_config`,
		`DROP TABLE IF EXISTS vod`,
		`DROP TABLE IF EXISTS config`,
		`DROP TABLE IF EXISTS domain`,
		`DROP TABLE IF EXISTS site`,
		`DROP TABLE IF EXISTS type`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
	if err := db.AutoMigrate(&sites.Domain{}, &sites.Site{}); err != nil {
		t.Fatalf("automigrate domain/site: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE theme_display_config (id BIGINT PRIMARY KEY,seos_json JSON)`,
		`CREATE TABLE config (
			id INT UNSIGNED NOT NULL AUTO_INCREMENT,
			scope VARCHAR(32) NOT NULL DEFAULT '',
			name VARCHAR(64) NOT NULL DEFAULT '',
			value JSON NULL,
			remark VARCHAR(255) NOT NULL DEFAULT '',
			updated_at DATETIME NULL,
			PRIMARY KEY (id),
			UNIQUE KEY uk_scope_name (scope, name)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE vod (
			type_id INT UNSIGNED NOT NULL DEFAULT 0,
			id INT UNSIGNED NOT NULL AUTO_INCREMENT,
			name VARCHAR(255) NOT NULL DEFAULT '',
			blurb VARCHAR(255) NOT NULL DEFAULT '',
			pic VARCHAR(1024) NOT NULL DEFAULT '',
			status INT NOT NULL DEFAULT 0,
			recycled_at DATETIME NULL,
			PRIMARY KEY (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE type (
			id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT,
			name VARCHAR(60) NOT NULL DEFAULT '',
			en VARCHAR(60) NOT NULL DEFAULT '',
			sort SMALLINT UNSIGNED NOT NULL DEFAULT 0,
			mid TINYINT UNSIGNED NOT NULL DEFAULT 1,
			pid SMALLINT UNSIGNED NOT NULL DEFAULT 0,
			status TINYINT UNSIGNED NOT NULL DEFAULT 1,
			PRIMARY KEY (id),
			KEY idx_mid_status_sort (mid, status, sort),
			KEY idx_pid (pid),
			KEY idx_en (en)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
}

func insertConfigRow(t *testing.T, db *gorm.DB, scope, name string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %s.%s: %v", scope, name, err)
	}
	if err := db.Exec(`INSERT INTO config (scope, name, value) VALUES (?, ?, ?)`, scope, name, string(raw)).Error; err != nil {
		t.Fatalf("insert config %s.%s: %v", scope, name, err)
	}
}

// TestD05RealClosedLoop is the integration acceptance for P1#2: the internal
// page wiring, backed by a real MySQL 8.4 and a real Valkey, serves the real
// publish-gated site and the real vod content, grants a cache licence, writes
// it through to Valkey under the derived key, invalidates it by tag, and
// discards a stale backfill after a version bump.
func TestD05RealClosedLoop(t *testing.T) {
	db := openMySQL(t)
	rdb := openValkey(t)
	ctx := context.Background()
	resetSchema(t, db)

	// Seed the real tables (synthetic data).
	site := &sites.Site{Name: "主站", Status: 1}
	if err := db.Create(site).Error; err != nil {
		t.Fatalf("create site: %v", err)
	}
	d := &sites.Domain{Domain: "main.example", BindType: "site", BindID: &site.ID, Status: 1}
	if err := db.Create(d).Error; err != nil {
		t.Fatalf("create domain: %v", err)
	}
	insertConfigRow(t, db, "site", "url", "https://main.example")
	insertConfigRow(t, db, "template", "active", "default")
	insertConfigRow(t, db, "page_cache", "enabled", true)
	insertConfigRow(t, db, "page_cache", "ttl_home", 300)
	for _, name := range []string{"Film A", "Film B"} {
		if err := db.Exec(`INSERT INTO vod (name, blurb, status) VALUES (?, ?, 1)`, name, "blurb").Error; err != nil {
			t.Fatalf("insert vod: %v", err)
		}
	}
	// A draft must never surface.
	if err := db.Exec(`INSERT INTO vod (name, blurb, status) VALUES (?, ?, 0)`, "Draft", "").Error; err != nil {
		t.Fatalf("insert draft vod: %v", err)
	}

	w, err := New(db, rdb, "it:", nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// 1. resolve home → real content + a granted licence.
	resp, err := w.Resolve.Resolve(ctx, resolve.Request{Method: "GET", Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("resolve home: %v", err)
	}
	if resp.Kind != resolve.KindMiss || resp.Page == nil {
		t.Fatalf("home = kind %q page %v, want miss + page", resp.Kind, resp.Page)
	}
	if len(resp.Page.Data.Items) != 2 {
		t.Fatalf("home items = %d, want 2 (draft hidden)", len(resp.Page.Data.Items))
	}
	if resp.License == nil {
		t.Fatal("published site + enabled cache must grant a licence")
	}
	if resp.License.Domain != "main.example" || resp.License.Version != 1 {
		t.Fatalf("licence = domain %q version %d, want main.example version 1", resp.License.Domain, resp.License.Version)
	}

	// 2. write-through: the licence + a rendered body lands in Valkey under the
	// server-derived key.
	out := w.Cache.Write(ctx, cachewrite.Request{
		License:     *resp.License,
		Body:        []byte("<html>rendered</html>"),
		ContentType: "text/html; charset=utf-8",
		Status:      200,
		Cacheable:   true,
	})
	if !out.Written || out.Reason != cachewrite.ReasonWritten {
		t.Fatalf("cache write = written %t reason %q, want written", out.Written, out.Reason)
	}
	key, err := pagekey.KeyFromDomain(resp.License.Domain, resp.License.Lang, resp.License.Route, resp.License.Query, resp.License.AllowedKeys, false, resp.License.TemplateKey())
	if err != nil {
		t.Fatalf("derive expected key: %v", err)
	}
	raw, err := rdb.Get(ctx, "it:"+key).Result()
	if err != nil {
		t.Fatalf("read back cache key %q: %v", "it:"+key, err)
	}
	var value struct {
		Body         string `json:"body"`
		ResponseType string `json:"response_type"`
	}
	if err := json.Unmarshal([]byte(raw), &value); err != nil || value.Body != "<html>rendered</html>" || value.ResponseType != "html" {
		t.Fatalf("stored value = %q err=%v, want body rendered + response_type html", raw, err)
	}
	// The mandatory domain tag + the home tag are registered.
	if isMember, _ := rdb.SIsMember(ctx, "it:cmsai:pagetag:home", key).Result(); !isMember {
		t.Fatalf("tag set home missing key %q", key)
	}
	if isMember, _ := rdb.SIsMember(ctx, "it:cmsai:pagetag:domain:main.example", key).Result(); !isMember {
		t.Fatalf("domain tag set missing key %q", key)
	}

	// 3. tag invalidation (the real cachestore.Service) removes the written key.
	invStore := cachestore.NewRedis(rdb, cachestore.Config{Prefix: "it:"})
	deleted, err := invStore.InvalidateTag(ctx, "home")
	if err != nil || deleted <= 0 {
		t.Fatalf("invalidate home tag = %d err=%v, want >0 nil", deleted, err)
	}
	if _, err := rdb.Get(ctx, "it:"+key).Result(); err != redis.Nil {
		t.Fatalf("key %q still present after tag invalidation (err %v)", key, err)
	}

	// 4. stale backfill: bump the version, re-resolve (new licence v2), then a
	// delayed v1 backfill must be discarded without overwriting.
	if err := w.Version.Bump(ctx); err != nil {
		t.Fatalf("bump version: %v", err)
	}
	resp2, err := w.Resolve.Resolve(ctx, resolve.Request{Method: "GET", Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("resolve home after bump: %v", err)
	}
	if resp2.License == nil || resp2.License.Version != 2 {
		t.Fatalf("post-bump licence version = %v, want 2", resp2.License)
	}
	out2 := w.Cache.Write(ctx, cachewrite.Request{
		License:     *resp.License, // the OLD v1 licence backfilled late
		Body:        []byte("STALE"),
		ContentType: "text/html; charset=utf-8",
		Status:      200,
		Cacheable:   true,
	})
	if out2.Written || out2.Reason != cachewrite.ReasonVersionStale {
		t.Fatalf("stale backfill = written %t reason %q, want discarded version_stale", out2.Written, out2.Reason)
	}
}

// TestD05HTTPClosedLoop drives the actual internal listener engine
// (internalpage.New) over its real HTTP endpoints: POST /internal/v1/pages/
// resolve returns the real page and a wire licence, and POST /internal/v1/
// pages/cache echoes that licence back through the pagecache handler into the
// cachewrite service, which re-checks and writes to Valkey. This proves the
// licence survives the JSON wire format between the two endpoints.
func TestD05HTTPClosedLoop(t *testing.T) {
	db := openMySQL(t)
	rdb := openValkey(t)
	ctx := context.Background()
	resetSchema(t, db)

	site := &sites.Site{Name: "主站", Status: 1}
	if err := db.Create(site).Error; err != nil {
		t.Fatalf("create site: %v", err)
	}
	d := &sites.Domain{Domain: "main.example", BindType: "site", BindID: &site.ID, Status: 1}
	if err := db.Create(d).Error; err != nil {
		t.Fatalf("create domain: %v", err)
	}
	insertConfigRow(t, db, "site", "url", "https://main.example")
	insertConfigRow(t, db, "lang", "default", "fr")
	insertConfigRow(t, db, "lang", "enabled", []string{"fr", "en"})
	insertConfigRow(t, db, "template", "active", "kanju")
	insertConfigRow(t, db, "page_cache", "enabled", true)
	if err := db.Exec(`INSERT INTO vod (name, blurb, status, pic) VALUES ('Film A', 'blurb', 1, 'movie.png')`).Error; err != nil {
		t.Fatalf("insert vod: %v", err)
	}

	w, err := New(db, rdb, "it:", nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	token := strings.Repeat("ab", 32)
	engine, err := internalpage.New(token, w.Resolve, w.Cache)
	if err != nil {
		t.Fatalf("internalpage.New: %v", err)
	}
	auth := "Bearer " + token

	// 1. resolve over HTTP with the service identity.
	payload := `{"method":"GET","host":"main.example","path":"/"}`
	req := httptest.NewRequest(http.MethodPost, resolve.InternalResolvePath, strings.NewReader(payload))
	req.Header.Set("Authorization", auth)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve status = %d, want 200", rec.Code)
	}
	var resp struct {
		Kind    string          `json:"kind"`
		License json.RawMessage `json:"license"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode resolve: %v", err)
	}
	if resp.Kind != resolve.KindMiss || len(resp.License) == 0 {
		t.Fatalf("resolve = kind %q license %s, want miss + licence", resp.Kind, resp.License)
	}

	// 2. cache over HTTP echoing the licence back.
	cacheBody := map[string]any{
		"license":      resp.License,
		"body":         []byte("<html>http-rendered</html>"),
		"content_type": "text/html; charset=utf-8",
		"status":       200,
		"cacheable":    true,
	}
	raw, err := json.Marshal(cacheBody)
	if err != nil {
		t.Fatalf("marshal cache body: %v", err)
	}
	req2 := httptest.NewRequest(http.MethodPost, "/internal/v1/pages/cache", bytes.NewReader(raw))
	req2.Header.Set("Authorization", auth)
	rec2 := httptest.NewRecorder()
	engine.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("cache status = %d, want 200", rec2.Code)
	}
	if string(rec2.Body.Bytes()) != "<html>http-rendered</html>" {
		t.Fatalf("cache response body = %q, want the generated response verbatim", rec2.Body.String())
	}

	// The write landed in Valkey under the server-derived key.
	var lic cachewrite.License
	if err := json.Unmarshal(resp.License, &lic); err != nil {
		t.Fatalf("decode licence: %v", err)
	}
	key, err := pagekey.KeyFromDomain(lic.Domain, lic.Lang, lic.Route, lic.Query, lic.AllowedKeys, false, lic.TemplateKey())
	if err != nil {
		t.Fatalf("derive expected key: %v", err)
	}
	if _, err := rdb.Get(ctx, "it:"+key).Result(); err != nil {
		t.Fatalf("cache key %q not written over HTTP (err %v)", key, err)
	}
	if lic.Lang != "fr" {
		t.Fatalf("unprefixed licence language %q", lic.Lang)
	}
	if lic.SEOVariant == "" {
		t.Fatal("missing SEO cache variant")
	}
	check := func() resolve.Response {
		t.Helper()
		got, err := w.Resolve.Resolve(ctx, resolve.Request{Method: "GET", Host: "main.example", Path: "/"})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if hit := check(); hit.Kind != resolve.KindHit || string(hit.Body) != "<html>http-rendered</html>" {
		t.Fatalf("expected warm replay: %+v", hit)
	}
	// Change policy against the same hot key, without rebuilding the wiring.
	exec := func(sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO type(id,pid) VALUES(1,0),(2,1)`)
	exec(`UPDATE vod SET type_id=2`)
	blocked := func() {
		t.Helper()
		if got := check(); got.Kind != resolve.KindMiss || got.Page == nil || len(got.Page.Data.Items) != 0 || got.License == nil || got.License.SEOVariant == lic.SEOVariant {
			t.Fatalf("stale visibility: %+v", got)
		}
	}
	exec(`UPDATE type SET status=0 WHERE id=1`)
	blocked()
	exec(`UPDATE type SET status=1 WHERE id=1`)
	exec(`CREATE TABLE plugin(slug VARCHAR(64), status INT)`)
	exec(`INSERT INTO plugin VALUES('kanjutheme',2)`)
	insertConfigRow(t, db, "plugin.kanjutheme", "midnight_type_id", 1)
	blocked()
	exec(`UPDATE plugin SET status=1`)
	if check().Kind != resolve.KindHit {
		t.Fatal("inactive plugin must not exclude categories")
	}
	exec(`CREATE TABLE user_group(id INT,status INT,type_rules JSON,popedom JSON)`)
	exec(`INSERT INTO user_group VALUES(1,1,'[1]','{}'),(2,1,'[2]','{}')`)
	exec(`CREATE TABLE user(id INT,status INT)`)
	exec(`INSERT INTO user VALUES(17,1)`)
	exec(`CREATE TABLE user_group_map(user_id INT,group_id INT,sort INT)`)
	exec(`INSERT INTO user_group_map VALUES(17,2,0)`)
	insertConfigRow(t, db, "content_list", "popedom_filter", true)
	blocked()
	member := strings.Repeat("cd", 32)
	if err := tokens.NewValkeyStoreFromRedis(rdb, "it:").Set(ctx, member, 17); err != nil {
		t.Fatal(err)
	}
	personal, err := w.Resolve.Resolve(ctx, resolve.Request{Method: "GET", Host: "main.example", Path: "/", MemberToken: member})
	if err != nil || personal.License != nil || personal.Page == nil || len(personal.Page.Data.Items) != 1 {
		t.Fatalf("member must get private list: %+v %v", personal, err)
	}
	blocked()
	exec(`DELETE FROM config WHERE scope='content_list'`)
	exec(`DROP TABLE plugin`)
	if got, err := w.Resolve.Resolve(ctx, resolve.Request{Method: "GET", Host: "main.example", Path: "/"}); err == nil || got.Page != nil || got.License != nil || len(got.Body) != 0 {
		t.Fatalf("failed policy read served content: %+v %v", got, err)
	}
	exec(`DELETE FROM config WHERE scope='plugin.kanjutheme'`)
	if got := check(); got.Kind != resolve.KindHit {
		t.Fatal("restoring visibility should select the warm variant")
	}
	exec(`UPDATE vod SET status=0`)
	blocked()
	exec(`UPDATE vod SET status=1`)
	insertConfigRow(t, db, "upload", "mode", "remote")
	insertConfigRow(t, db, "upload", "remoteurl", "https://cdn.example/")
	if changed := check(); changed.Kind != resolve.KindMiss || changed.License == nil || changed.License.SEOVariant == lic.SEOVariant || changed.Page == nil || len(changed.Page.Data.Items) != 1 || changed.Page.Data.Items[0].Pic != "https://cdn.example/movie.png" {
		t.Fatalf("stale image after upload settings changed: %+v", changed)
	}
	if err := db.Exec(`DELETE FROM config WHERE scope='upload'`).Error; err != nil {
		t.Fatal(err)
	}
	if hit := check(); hit.Kind != resolve.KindHit {
		t.Fatal("restoring the original image policy should select the warm variant")
	}
	insertConfigRow(t, db, "site", "description", "updated description")
	if changed := check(); changed.Kind != resolve.KindMiss || changed.Page == nil || changed.Page.Description != "updated description" || changed.License == nil || changed.License.SEOVariant == lic.SEOVariant {
		t.Fatalf("stale metadata after config write: %+v", changed)
	}
	// A warm default-language cache must not bypass the language gate or
	// deliver the default page for a different enabled language.
	for _, lang := range []string{"en", "de"} {
		r := httptest.NewRequest(http.MethodPost, resolve.InternalResolvePath, strings.NewReader(strings.Replace(payload, `"path":"/"`, `"path":"/`+lang+`"`, 1)))
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, r)
		var got resolve.Response
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if lang == "de" {
			if got.Kind != resolve.KindReject || got.Status != 404 {
				t.Fatalf("disabled locale: %+v", got)
			}
			continue
		}
		if got.Kind != resolve.KindMiss || got.Page == nil || got.Page.Language == nil || got.License == nil || got.License.Lang != lang {
			t.Fatalf("language miss: %+v", got)
		}
		pol := got.Page.Language
		if pol.Default != "fr" || pol.Lang != lang || !pol.Routed || pol.Theme != "kanju" || strings.Join(pol.Enabled, ",") != "fr,en" {
			t.Fatalf("layout: %+v", pol)
		}
	}
}
