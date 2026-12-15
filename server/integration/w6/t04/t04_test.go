// Package t04 is the wave-6 cross-package verification of the read-only
// integration module server/integration/cataloglinks (D03 友链及导航公开读).
// It imports cataloglinks as an external consumer — a different package — and
// drives only its exported surface:
//
//   - cataloglinks.NewLinksStore(*gorm.DB)      → links.Store (友链公开读)
//   - cataloglinks.NewWebsiteStore(*gorm.DB)    → website.Store (导航状态)
//   - cataloglinks.VisibleWebsites(ctx, db)     → 导航公开读查询
//
// The point is to prove the public-read contract holds across the package
// boundary: that an external package can assemble the whole 友链 + 导航
// public-read stack from exported symbols alone, that the public read path is
// genuinely side-effect free (只读), and that the two modules wired over the
// same database do not interfere with each other.
//
// No business rule is re-implemented here: the real links/website service
// packages make every decision, and the cataloglinks adapters speak the real
// `link` / `link_i18n` / `website` column shapes. The fixture below only
// creates those tables in an isolated SQLite temp file with synthetic values.
package t04

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/cataloglinks"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/links"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/website"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const defaultLang = "zh-Hans"

// fixture aggregates the real services built over the cataloglinks adapters,
// plus the shared *gorm.DB so tests can seed synthetic rows and (for the
// read-only regression) snapshot the database before/after the public reads.
type fixture struct {
	db       *gorm.DB
	links    *links.Service
	websites *website.Service
}

// newFixture opens a temp-file SQLite database and creates only the tables the
// cataloglinks adapters touch (`link`, `link_i18n`, `website`), mirroring the
// real column shapes. `_txlock=immediate` + busy_timeout serialize transactions
// like MySQL row locks for this single-threaded test scope. All data is
// synthetic and lives in t.TempDir().
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t04.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	stmts := []string{
		`CREATE TABLE link (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			type INTEGER NOT NULL DEFAULT 0,
			name TEXT NOT NULL DEFAULT '',
			sort INTEGER NOT NULL DEFAULT 0,
			url TEXT NOT NULL DEFAULT '',
			logo TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME,
			updated_at DATETIME
		)`,
		`CREATE TABLE link_i18n (
			link_id INTEGER NOT NULL,
			lang TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 0,
			source TEXT NOT NULL DEFAULT 'manual',
			updated_at DATETIME,
			PRIMARY KEY (link_id, lang)
		)`,
		`CREATE TABLE website (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			status INTEGER NOT NULL DEFAULT 0,
			recycled_at DATETIME,
			created_at DATETIME,
			updated_at DATETIME
		)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	return &fixture{
		db:       db,
		links:    links.New(cataloglinks.NewLinksStore(db)),
		websites: website.New(cataloglinks.NewWebsiteStore(db)),
	}
}

func (f *fixture) seedLink(t *testing.T, id int32, typ int8, name, url string, sort int16, status int8) {
	t.Helper()
	now := time.Now()
	if err := f.db.Exec(
		`INSERT INTO link (id, type, name, sort, url, logo, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, '', ?, ?, ?)`,
		id, typ, name, sort, url, status, now, now,
	).Error; err != nil {
		t.Fatalf("seed link %d: %v", id, err)
	}
}

func (f *fixture) seedLinkI18n(t *testing.T, linkID int32, lang, name string) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO link_i18n (link_id, lang, name) VALUES (?, ?, ?)`,
		linkID, lang, name,
	).Error; err != nil {
		t.Fatalf("seed link_i18n (%d, %s): %v", linkID, lang, err)
	}
}

func (f *fixture) seedWebsite(t *testing.T, id int32, status website.Status, recycledAt *time.Time) {
	t.Helper()
	now := time.Now()
	if err := f.db.Exec(
		`INSERT INTO website (id, status, recycled_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		id, int8(status), recycledAt, now, now,
	).Error; err != nil {
		t.Fatalf("seed website %d: %v", id, err)
	}
}

// snapshot returns a canonical, deterministic dump of every row in the three
// tables the module touches. It is used to prove the public read path leaves
// the database byte-for-byte unchanged.
func (f *fixture) snapshot(t *testing.T) string {
	t.Helper()
	var b strings.Builder

	var ls []struct {
		ID     int32  `gorm:"column:id"`
		Type   int8   `gorm:"column:type"`
		Name   string `gorm:"column:name"`
		URL    string `gorm:"column:url"`
		Logo   string `gorm:"column:logo"`
		Sort   int16  `gorm:"column:sort"`
		Status int8   `gorm:"column:status"`
	}
	if err := f.db.Raw(`SELECT id, type, name, url, logo, sort, status FROM link ORDER BY id`).Scan(&ls).Error; err != nil {
		t.Fatalf("snapshot link: %v", err)
	}
	for _, l := range ls {
		fmt.Fprintf(&b, "link|%d|%d|%q|%q|%q|%d|%d\n", l.ID, l.Type, l.Name, l.URL, l.Logo, l.Sort, l.Status)
	}

	var is []struct {
		LinkID int32  `gorm:"column:link_id"`
		Lang   string `gorm:"column:lang"`
		Name   string `gorm:"column:name"`
	}
	if err := f.db.Raw(`SELECT link_id, lang, name FROM link_i18n ORDER BY link_id, lang`).Scan(&is).Error; err != nil {
		t.Fatalf("snapshot link_i18n: %v", err)
	}
	for _, x := range is {
		fmt.Fprintf(&b, "i18n|%d|%q|%q\n", x.LinkID, x.Lang, x.Name)
	}

	var ws []struct {
		ID         int32      `gorm:"column:id"`
		Status     int8       `gorm:"column:status"`
		RecycledAt *time.Time `gorm:"column:recycled_at"`
	}
	if err := f.db.Raw(`SELECT id, status, recycled_at FROM website ORDER BY id`).Scan(&ws).Error; err != nil {
		t.Fatalf("snapshot website: %v", err)
	}
	for _, w := range ws {
		ra := "nil"
		if w.RecycledAt != nil {
			ra = w.RecycledAt.Format(time.RFC3339Nano)
		}
		fmt.Fprintf(&b, "website|%d|%d|%s\n", w.ID, w.Status, ra)
	}

	return b.String()
}

// TestW6T04 is the wave-6 cross-package regression entry for the read-only
// cataloglinks module. Each leaf exercises the exported API from this external
// package, never the (unexported) cataloglinks test helpers.
func TestW6T04(t *testing.T) {
	t.Run("friendlink_public_read", testFriendlinkPublicRead)
	t.Run("navigation_public_read", testNavigationPublicRead)
	t.Run("public_read_is_readonly", testPublicReadIsReadonly)
	t.Run("shared_db_module_isolation", testSharedDBModuleIsolation)
}

// testFriendlinkPublicRead re-verifies the 友链公开读 contract through the
// exported adapter alone: only status=1 rows are returned, optional type∈{0,1}
// narrowing, sort ASC / id ASC, and per-language name fallback. It proves an
// external consumer can obtain the full public list without touching the
// module's internals.
func testFriendlinkPublicRead(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedLink(t, 1, 0, "首页链接", "https://home.example", 2, 1)
	f.seedLink(t, 2, 1, "内页链接", "https://inner.example", 1, 1)
	f.seedLink(t, 3, 0, "禁用链接", "https://off.example", 0, 0)
	f.seedLinkI18n(t, 2, "en", "Inner English")

	// Default language: only status=1, ordered sort ASC then id ASC.
	got, err := f.links.PublicList(ctx, nil, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList(default): %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("default list = %d items, want 2 (disabled row excluded)", len(got))
	}
	if got[0].Name != "内页链接" || got[0].Sort != 1 || got[0].URL != "https://inner.example" {
		t.Fatalf("item[0] = %+v, want 内页链接 sort=1 first", got[0])
	}
	if got[1].Name != "首页链接" || got[1].Sort != 2 {
		t.Fatalf("item[1] = %+v, want 首页链接 sort=2 second", got[1])
	}
	for _, it := range got {
		if it.NameFallback {
			t.Fatalf("default-language item %+v must never fall back", it)
		}
	}

	// Type narrowing over the exported ParseTypeFilter boundary.
	type0, err := links.ParseTypeFilter("0")
	if err != nil {
		t.Fatalf("ParseTypeFilter(0): %v", err)
	}
	home, err := f.links.PublicList(ctx, type0, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList(type=0): %v", err)
	}
	if len(home) != 1 || home[0].Name != "首页链接" {
		t.Fatalf("type=0 = %+v, want only 首页链接 (disabled 禁用链接 hidden)", home)
	}

	type1, err := links.ParseTypeFilter("1")
	if err != nil {
		t.Fatalf("ParseTypeFilter(1): %v", err)
	}
	inner, err := f.links.PublicList(ctx, type1, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList(type=1): %v", err)
	}
	if len(inner) != 1 || inner[0].Name != "内页链接" {
		t.Fatalf("type=1 = %+v, want only 内页链接", inner)
	}

	// Non-default language name fallback over the real link_i18n table.
	en, err := f.links.PublicList(ctx, nil, "en", defaultLang)
	if err != nil {
		t.Fatalf("PublicList(en): %v", err)
	}
	if len(en) != 2 {
		t.Fatalf("en list = %d items, want 2", len(en))
	}
	// id=2 (内页链接) has a translation; id=1 (首页链接) does not.
	if en[0].Name != "Inner English" || en[0].NameFallback {
		t.Fatalf("en item[0] = %+v, want translated Inner English, no fallback", en[0])
	}
	if en[1].Name != "首页链接" || !en[1].NameFallback {
		t.Fatalf("en item[1] = %+v, want 首页链接 with fallback", en[1])
	}

	// Invalid raw type still maps to the v11 422 validation_failed code.
	if _, err := links.ParseTypeFilter("2"); !errors.Is(err, links.ErrTypeInvalid) {
		t.Fatalf("ParseTypeFilter(2) err = %v, want ErrTypeInvalid", err)
	} else if links.Code(err) != links.CodeTypeInvalid {
		t.Fatalf("Code = %q, want %q", links.Code(err), links.CodeTypeInvalid)
	}
}

// testNavigationPublicRead re-verifies the 导航公开读 contract across the
// module boundary: the visible query returns only approved non-recycled rows,
// recycle/restore flip visibility, physical delete only removes recycled rows
// and rejects a batch containing a live row, and every returned row agrees
// with the website.Visible predicate.
func testNavigationPublicRead(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	at := time.Now()
	f.seedWebsite(t, 10, website.StatusApproved, nil)
	f.seedWebsite(t, 11, website.StatusPending, nil)
	f.seedWebsite(t, 12, website.StatusApproved, &at)

	// Initial visible query: only the approved, non-recycled id=10.
	rows, err := cataloglinks.VisibleWebsites(ctx, f.db)
	if err != nil {
		t.Fatalf("VisibleWebsites(initial): %v", err)
	}
	if len(rows) != 1 || rows[0].ID != 10 {
		t.Fatalf("initial visible = %+v, want exactly id=10", rows)
	}
	if !website.Visible(rows[0].Status, rows[0].RecycledAt) {
		t.Fatalf("visible query returned non-visible row %+v", rows[0])
	}

	// Recycle id=10 hides it from the public read.
	if n, err := f.websites.Recycle(ctx, []int32{10}); err != nil || n != 1 {
		t.Fatalf("Recycle([10]) = (%d, %v), want (1, nil)", n, err)
	}
	rows, err = cataloglinks.VisibleWebsites(ctx, f.db)
	if err != nil || len(rows) != 0 {
		t.Fatalf("post-recycle visible = %v, %v; want empty", rows, err)
	}

	// Restore brings it back.
	if n, err := f.websites.Restore(ctx, []int32{10}); err != nil || n != 1 {
		t.Fatalf("Restore([10]) = (%d, %v), want (1, nil)", n, err)
	}
	rows, err = cataloglinks.VisibleWebsites(ctx, f.db)
	if err != nil || len(rows) != 1 || rows[0].ID != 10 {
		t.Fatalf("post-restore visible = %v, %v; want exactly id=10", rows, err)
	}

	// Recycle [10,12]: only 10 changes state (12 already recycled) → n=1.
	if n, err := f.websites.Recycle(ctx, []int32{10, 12}); err != nil || n != 1 {
		t.Fatalf("Recycle([10,12]) = (%d, %v), want (1, nil)", n, err)
	}

	// Physical delete removes the recycled rows; live rows are untouched here.
	if n, err := f.websites.Delete(ctx, []int32{10, 12}); err != nil || n != 2 {
		t.Fatalf("Delete([10,12]) = (%d, %v), want (2, nil)", n, err)
	}
	rows, err = cataloglinks.VisibleWebsites(ctx, f.db)
	if err != nil {
		t.Fatalf("post-delete VisibleWebsites: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("post-delete visible = %+v, want empty", rows)
	}

	// A batch containing a live row is rejected all-or-nothing.
	at2 := time.Now()
	f.seedWebsite(t, 20, website.StatusApproved, nil)
	f.seedWebsite(t, 21, website.StatusApproved, &at2)
	if _, err := f.websites.Delete(ctx, []int32{20, 21}); !errors.Is(err, website.ErrNotInRecycle) {
		t.Fatalf("Delete([20,21]) err = %v, want ErrNotInRecycle", err)
	}
	rows, err = cataloglinks.VisibleWebsites(ctx, f.db)
	if err != nil || len(rows) != 1 || rows[0].ID != 20 {
		t.Fatalf("after rejected delete, visible = %v, %v; want exactly id=20", rows, err)
	}
}

// testPublicReadIsReadonly is the 只读 regression: repeated public reads (both
// the friend-link list, including the i18n name resolution path, and the
// navigation visible query) must leave every table byte-for-byte unchanged.
func testPublicReadIsReadonly(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	at := time.Now()
	f.seedLink(t, 1, 0, "中文链接名", "https://lang.example", 0, 1)
	f.seedLink(t, 2, 0, "禁用行", "https://off.example", 0, 0)
	f.seedLinkI18n(t, 1, "ja", "")
	f.seedLinkI18n(t, 1, "en", "English version")
	f.seedWebsite(t, 10, website.StatusApproved, nil)
	f.seedWebsite(t, 11, website.StatusApproved, &at)

	before := f.snapshot(t)

	// Drive every public-read path several times, including the non-default
	// language path that hits the link_i18n table.
	for i := 0; i < 3; i++ {
		if _, err := f.links.PublicList(ctx, nil, defaultLang, defaultLang); err != nil {
			t.Fatalf("PublicList(default) iter %d: %v", i, err)
		}
		if _, err := f.links.PublicList(ctx, nil, "en", defaultLang); err != nil {
			t.Fatalf("PublicList(en) iter %d: %v", i, err)
		}
		if _, err := f.links.PublicList(ctx, nil, "ja", defaultLang); err != nil {
			t.Fatalf("PublicList(ja) iter %d: %v", i, err)
		}
		if _, err := cataloglinks.VisibleWebsites(ctx, f.db); err != nil {
			t.Fatalf("VisibleWebsites iter %d: %v", i, err)
		}
	}

	after := f.snapshot(t)
	if before != after {
		t.Fatalf("public read path mutated the database:\n--- before ---\n%s\n--- after ---\n%s", before, after)
	}
}

// testSharedDBModuleIsolation verifies the two modules wired over the same
// database do not interfere: the friend-link query sees only link rows and the
// navigation query sees only website rows, and disabled/pending rows stay
// hidden in their respective module without affecting the other.
func testSharedDBModuleIsolation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedLink(t, 1, 0, "唯一友链", "https://link.example", 0, 1)
	f.seedLink(t, 2, 1, "禁用友链", "https://off.example", 0, 0)
	f.seedWebsite(t, 10, website.StatusApproved, nil)
	f.seedWebsite(t, 11, website.StatusPending, nil)

	// Interleave the two public reads over the shared DB.
	links1, err := f.links.PublicList(ctx, nil, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList: %v", err)
	}
	web1, err := cataloglinks.VisibleWebsites(ctx, f.db)
	if err != nil {
		t.Fatalf("VisibleWebsites: %v", err)
	}

	// Friend-link read: exactly one enabled link, no website rows leaked in.
	if len(links1) != 1 || links1[0].Name != "唯一友链" {
		t.Fatalf("friend-link read = %+v, want exactly 唯一友链", links1)
	}
	// Navigation read: exactly one approved non-recycled website, no link rows.
	if len(web1) != 1 || web1[0].ID != 10 {
		t.Fatalf("navigation read = %+v, want exactly id=10", web1)
	}

	// Second interleaving with a type filter: still no cross-table leakage.
	type0, err := links.ParseTypeFilter("0")
	if err != nil {
		t.Fatalf("ParseTypeFilter(0): %v", err)
	}
	links0, err := f.links.PublicList(ctx, type0, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList(type=0): %v", err)
	}
	if len(links0) != 1 || links0[0].ID != 1 {
		t.Fatalf("type=0 read = %+v, want only id=1", links0)
	}
	type1, err := links.ParseTypeFilter("1")
	if err != nil {
		t.Fatalf("ParseTypeFilter(1): %v", err)
	}
	links1again, err := f.links.PublicList(ctx, type1, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList(type=1): %v", err)
	}
	if len(links1again) != 0 {
		t.Fatalf("type=1 read = %+v, want empty (id=2 is disabled)", links1again)
	}

	// The navigation visible predicate still agrees after all interleaving.
	web2, err := cataloglinks.VisibleWebsites(ctx, f.db)
	if err != nil {
		t.Fatalf("VisibleWebsites(2): %v", err)
	}
	for _, r := range web2 {
		if !website.Visible(r.Status, r.RecycledAt) {
			t.Fatalf("visible query returned non-visible row %+v", r)
		}
	}
}
