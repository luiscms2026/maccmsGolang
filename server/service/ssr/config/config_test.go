package config

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp SQLite database and creates the v11 `config` table
// (scope/name/value json, uk_scope_name unique). All data is synthetic.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "config.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE config (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		scope VARCHAR(32) NOT NULL DEFAULT '',
		name VARCHAR(64) NOT NULL DEFAULT '',
		value JSON,
		remark VARCHAR(255) NOT NULL DEFAULT '',
		updated_at DATETIME,
		CONSTRAINT uk_scope_name UNIQUE (scope, name)
	)`).Error; err != nil {
		t.Fatalf("create config table: %v", err)
	}
	return db
}

func insert(t *testing.T, db *gorm.DB, scope, name string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %s.%s: %v", scope, name, err)
	}
	if err := db.Exec(`INSERT INTO config (scope, name, value) VALUES (?, ?, ?)`, scope, name, string(raw)).Error; err != nil {
		t.Fatalf("insert %s.%s: %v", scope, name, err)
	}
}

// TestLoadResolvesV11Defaults verifies a fully empty `config` table resolves to
// the v11 SCOPES defaults: cache disabled, ttl 3600, template default, empty
// site.url, no enabled languages (→ resolve default zh-Hans).
func TestLoadResolvesV11Defaults(t *testing.T) {
	db := newTestDB(t)
	s, err := NewLoader(db).Load(context.Background())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.SiteURL != "" {
		t.Fatalf("SiteURL = %q, want empty default", s.SiteURL)
	}
	if s.SiteName != defaultSiteName {
		t.Fatalf("SiteName = %q, want %q", s.SiteName, defaultSiteName)
	}
	if s.TemplateActive != defaultTemplate {
		t.Fatalf("TemplateActive = %q, want %q", s.TemplateActive, defaultTemplate)
	}
	if s.TemplateHTMLDir != defaultHTMLDir {
		t.Fatalf("TemplateHTMLDir = %q, want %q", s.TemplateHTMLDir, defaultHTMLDir)
	}
	if len(s.Langs) != 0 {
		t.Fatalf("Langs = %v, want empty (default zh-Hans)", s.Langs)
	}
	if s.PageCache.Enabled {
		t.Fatal("PageCache.Enabled = true, want default false")
	}
	if s.PageCache.DisableForAuthenticated == nil || !*s.PageCache.DisableForAuthenticated {
		t.Fatal("DisableForAuthenticated must default to true")
	}
	if s.PageCache.TTLHome != 3600 || s.PageCache.TTLDetail != 3600 || s.PageCache.TTLCategory != 3600 {
		t.Fatalf("TTLs = %d/%d/%d, want 3600 each", s.PageCache.TTLHome, s.PageCache.TTLDetail, s.PageCache.TTLCategory)
	}
	if s.PopedomFilter {
		t.Fatal("PopedomFilter = true, want default false")
	}
}

// TestLoadReadsStoredValues verifies stored rows override the defaults, and
// that page_cache.enabled=true flips the cachepolicy policy into a writable
// state (so a real closed loop can write).
func TestLoadReadsStoredValues(t *testing.T) {
	db := newTestDB(t)
	insert(t, db, "site", "url", "https://main.example")
	insert(t, db, "template", "active", "kanju")
	insert(t, db, "lang", "enabled", []string{"zh-Hans", "en"})
	insert(t, db, "page_cache", "enabled", true)
	insert(t, db, "page_cache", "ttl_home", 600)
	insert(t, db, "content_list", "popedom_filter", true)

	s, err := NewLoader(db).Load(context.Background())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.SiteURL != "https://main.example" {
		t.Fatalf("SiteURL = %q, want https://main.example", s.SiteURL)
	}
	if s.TemplateActive != "kanju" {
		t.Fatalf("TemplateActive = %q, want kanju", s.TemplateActive)
	}
	if len(s.Langs) != 2 || s.Langs[0] != "zh-Hans" || s.Langs[1] != "en" {
		t.Fatalf("Langs = %v, want [zh-Hans en]", s.Langs)
	}
	if s.PageCache.TTLHome != 600 {
		t.Fatalf("TTLHome = %d, want 600", s.PageCache.TTLHome)
	}
	if !s.PopedomFilter {
		t.Fatal("PopedomFilter = false, want true")
	}
	if !s.PageCache.Enabled {
		t.Fatal("PageCache.Enabled = false, want true")
	}
	policy := cachepolicy.New(s.PageCache)
	if !policy.Shared(cachepolicy.Request{}) {
		t.Fatal("policy with enabled=true must allow a guest shared write")
	}
}

// TestLoadNoDatabaseFails verifies a nil db is a fail-explicit error, never a
// silently defaulted snapshot.
func TestLoadNoDatabaseFails(t *testing.T) {
	if _, err := NewLoader(nil).Load(context.Background()); err == nil {
		t.Fatal("Load(nil db) = nil error, want ErrNoDatabase")
	}
}

// TestLoadIgnoresMistypedValue verifies a non-string stored value (a JSON
// number where a string is expected) falls back to the default instead of
// inventing a value.
func TestLoadIgnoresMistypedValue(t *testing.T) {
	db := newTestDB(t)
	insert(t, db, "site", "url", 12345) // wrong type: number, not string

	s, err := NewLoader(db).Load(context.Background())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.SiteURL != "" {
		t.Fatalf("SiteURL = %q, want empty default for a mistyped row", s.SiteURL)
	}
}
