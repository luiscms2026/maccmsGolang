package cataloglinks

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/links"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/website"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const defaultLang = "zh-Hans"

// newFixture opens a temp-file SQLite database and builds the real links and
// website services over their Store adapters, sharing the same database. Only
// the columns each slice touches are created (mirroring the real table shapes
// of `link` / `link_i18n` / `website`). `_txlock=immediate` acquires the write
// lock at BEGIN (the closest SQLite analogue to MySQL row locks) and
// busy_timeout makes contenders wait instead of failing. All data is synthetic
// and the file lives in t.TempDir().
func newFixture(t *testing.T) (*gorm.DB, *links.Service, *website.Service) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cataloglinks.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		// link: id smallint unsigned, type tinyint, name varchar(60), sort
		// smallint, url/logo varchar(255), status tinyint (0=禁用 1=启用).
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
		// link_i18n: composite PK (link_id, lang), name varchar(60).
		`CREATE TABLE link_i18n (
			link_id INTEGER NOT NULL,
			lang TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 0,
			source TEXT NOT NULL DEFAULT 'manual',
			updated_at DATETIME,
			PRIMARY KEY (link_id, lang)
		)`,
		// website: only the columns the status/recycle rules need. recycled_at
		// is the v11 timestamp soft-delete (not GORM deleted_at).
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

	return db, links.New(NewLinksStore(db)), website.New(NewWebsiteStore(db))
}

func seedLink(t *testing.T, db *gorm.DB, id int32, typ int8, name, url string, sort int16, status int8) {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO link (id, type, name, sort, url, logo, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, '', ?, ?, ?)`,
		id, typ, name, sort, url, status, now, now,
	).Error; err != nil {
		t.Fatalf("seed link %d: %v", id, err)
	}
}

func seedLinkI18n(t *testing.T, db *gorm.DB, linkID int32, lang, name string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO link_i18n (link_id, lang, name) VALUES (?, ?, ?)`,
		linkID, lang, name,
	).Error; err != nil {
		t.Fatalf("seed link_i18n (%d, %s): %v", linkID, lang, err)
	}
}

func seedWebsite(t *testing.T, db *gorm.DB, id int32, status int8, recycledAt *time.Time) {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO website (id, status, recycled_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		id, status, recycledAt, now, now,
	).Error; err != nil {
		t.Fatalf("seed website %d: %v", id, err)
	}
}

// TestD03 is the D03 domain entry. G04 is the friend-link public-list
// acceptance; the website-directory public read (status=1 AND recycled_at IS
// NULL) is the navigation counterpart of the same public-read contract.
func TestD03(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("status_filter_and_sort", testD03G04StatusFilterAndSort)
		t.Run("type_filter", testD03G04TypeFilter)
		t.Run("invalid_type_rejected", testD03G04InvalidTypeRejected)
		t.Run("name_fallback", testD03G04NameFallback)
		t.Run("sort_tie_by_id", testD03G04SortTieByID)
	})
	t.Run("navigation_public_read", func(t *testing.T) {
		t.Run("visible_query", testNavigationVisibleQuery)
		t.Run("recycle_restore_flips_visibility", testNavigationRecycleRestoreFlipsVisibility)
		t.Run("recycle_restore_idempotent", testNavigationRecycleRestoreIdempotent)
		t.Run("delete_rejects_live_batch", testNavigationDeleteRejectsLiveBatch)
		t.Run("delete_ignores_missing_ids", testNavigationDeleteIgnoresMissingIDs)
	})
}

// testD03G04StatusFilterAndSort verifies G04: only status=1 links are returned,
// ordered sort ASC, id ASC, and the public item carries no status field
// (v11 ApiLinkHttpTest "只返回 status=1 的行，按 sort ASC, id ASC 排序").
func testD03G04StatusFilterAndSort(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedLink(t, db, 1, 0, "启用A", "https://a.example", 2, 1)
	seedLink(t, db, 2, 0, "启用B", "https://b.example", 1, 1)
	seedLink(t, db, 3, 0, "禁用C", "https://c.example", 0, 0)

	got, err := svc.PublicList(ctx, nil, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList: %v", err)
	}

	var names []string
	for _, it := range got {
		names = append(names, it.Name)
	}
	if len(names) != 2 || names[0] != "启用B" || names[1] != "启用A" {
		t.Fatalf("names = %v, want [启用B 启用A] (only status=1, sort ASC)", names)
	}
	// The public response item must not expose the admin `status` column.
	// LinkPublic has no Status field; assert the exposed fields stay intact.
	if got[0].URL != "https://b.example" || got[0].NameFallback {
		t.Fatalf("item[0] = %+v, want no fallback and url kept", got[0])
	}
}

// testD03G04TypeFilter verifies the optional type∈{0,1} narrowing of the
// public list, matching v11 app/api/controller/Link.php:29.
func testD03G04TypeFilter(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedLink(t, db, 1, 0, "首页链接", "https://home.example", 0, 1)
	seedLink(t, db, 2, 1, "内页链接", "https://inner.example", 0, 1)

	type0, err := links.ParseTypeFilter("0")
	if err != nil {
		t.Fatalf("ParseTypeFilter(0): %v", err)
	}
	type1, err := links.ParseTypeFilter("1")
	if err != nil {
		t.Fatalf("ParseTypeFilter(1): %v", err)
	}

	home, err := svc.PublicList(ctx, type0, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList(type=0): %v", err)
	}
	if len(home) != 1 || home[0].Name != "首页链接" {
		t.Fatalf("type=0 = %+v, want only 首页链接", home)
	}

	inner, err := svc.PublicList(ctx, type1, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList(type=1): %v", err)
	}
	if len(inner) != 1 || inner[0].Name != "内页链接" {
		t.Fatalf("type=1 = %+v, want only 内页链接", inner)
	}
}

// testD03G04InvalidTypeRejected verifies the controller boundary: a raw `type`
// query value that is neither "0" nor "1" maps to validation_failed (422).
func testD03G04InvalidTypeRejected(t *testing.T) {
	_, svc, _ := newFixture(t)
	ctx := context.Background()

	for _, raw := range []string{"2", "-1", "abc"} {
		if _, err := links.ParseTypeFilter(raw); !errors.Is(err, links.ErrTypeInvalid) {
			t.Fatalf("ParseTypeFilter(%q) err = %v, want ErrTypeInvalid", raw, err)
		} else if code := links.Code(err); code != links.CodeTypeInvalid {
			t.Fatalf("Code(%q) = %q, want %q", raw, code, links.CodeTypeInvalid)
		}
	}

	// The service must tolerate a filter that skipped validation: an
	// out-of-range type matches no rows rather than erroring (v11 applies the
	// where clause unconditionally).
	outOfRange := int8(2)
	got, err := svc.PublicList(ctx, &outOfRange, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList(out-of-range): %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("out-of-range type filter = %v, want empty", got)
	}
}

// testD03G04NameFallback verifies the per-language name resolution over the
// real link_i18n table: a missing/empty translation falls back to the default
// name with name_fallback=true; a present translation is used with
// name_fallback=false; the default language never falls back.
func testD03G04NameFallback(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedLink(t, db, 1, 0, "中文链接名", "https://lang.example", 0, 1)
	seedLinkI18n(t, db, 1, "ja", "")                // empty → treated as missing
	seedLinkI18n(t, db, 1, "en", "English version") // present translation

	// Default language: never falls back.
	got, err := svc.PublicList(ctx, nil, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList(default): %v", err)
	}
	if len(got) != 1 || got[0].Name != "中文链接名" || got[0].NameFallback {
		t.Fatalf("default item = %+v, want name 中文链接名, no fallback", got[0])
	}

	// ja has an empty translation row → fall back with the flag.
	ja, err := svc.PublicList(ctx, nil, "ja", defaultLang)
	if err != nil {
		t.Fatalf("PublicList(ja): %v", err)
	}
	if len(ja) != 1 || ja[0].Name != "中文链接名" || !ja[0].NameFallback {
		t.Fatalf("ja item = %+v, want name 中文链接名 fallback=true", ja[0])
	}

	// en has a present translation → use it, no fallback.
	en, err := svc.PublicList(ctx, nil, "en", defaultLang)
	if err != nil {
		t.Fatalf("PublicList(en): %v", err)
	}
	if len(en) != 1 || en[0].Name != "English version" || en[0].NameFallback {
		t.Fatalf("en item = %+v, want name English version fallback=false", en[0])
	}

	// ko has no link_i18n row at all → missing translation also falls back.
	ko, err := svc.PublicList(ctx, nil, "ko", defaultLang)
	if err != nil {
		t.Fatalf("PublicList(ko): %v", err)
	}
	if len(ko) != 1 || ko[0].Name != "中文链接名" || !ko[0].NameFallback {
		t.Fatalf("ko item = %+v, want name 中文链接名 fallback=true", ko[0])
	}
}

// testD03G04SortTieByID verifies the secondary id ASC tie-break when multiple
// enabled links share the same sort value (v11 order sort ASC, id ASC).
func testD03G04SortTieByID(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedLink(t, db, 5, 0, "同序B", "https://five.example", 1, 1)
	seedLink(t, db, 2, 0, "同序A", "https://two.example", 1, 1)
	seedLink(t, db, 9, 0, "同序C", "https://nine.example", 1, 1)

	got, err := svc.PublicList(ctx, nil, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("PublicList: %v", err)
	}
	if len(got) != 3 || got[0].ID != 2 || got[1].ID != 5 || got[2].ID != 9 {
		t.Fatalf("ids = %+v, want [2 5 9] (sort tie ordered by id ASC)", got)
	}
}

// testNavigationVisibleQuery verifies the website public read: only approved
// (status=1) and non-recycled rows are visible, and every returned row agrees
// with the website.Visible predicate (v11 visibleQuery: status=1 AND
// recycled_at IS NULL).
func testNavigationVisibleQuery(t *testing.T) {
	db, _, _ := newFixture(t)
	ctx := context.Background()
	at := time.Now()
	seedWebsite(t, db, 1, int8(website.StatusApproved), nil) // visible
	seedWebsite(t, db, 2, int8(website.StatusPending), nil)  // pending → hidden
	seedWebsite(t, db, 3, int8(website.StatusApproved), &at) // recycled → hidden
	seedWebsite(t, db, 4, int8(website.StatusPending), &at)  // pending + recycled → hidden

	rows, err := VisibleWebsites(ctx, db)
	if err != nil {
		t.Fatalf("VisibleWebsites: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != 1 {
		t.Fatalf("visible rows = %+v, want only id=1", rows)
	}
	for _, r := range rows {
		if !website.Visible(r.Status, r.RecycledAt) {
			t.Fatalf("visible query returned a non-visible row %+v", r)
		}
	}
}

// testNavigationRecycleRestoreFlipsVisibility verifies the write side stays
// consistent with the public read: recycling an approved website hides it from
// the visible query, restoring it brings it back, and neither operation errors.
func testNavigationRecycleRestoreFlipsVisibility(t *testing.T) {
	db, _, ws := newFixture(t)
	ctx := context.Background()
	seedWebsite(t, db, 10, int8(website.StatusApproved), nil)

	if rows, err := VisibleWebsites(ctx, db); err != nil || len(rows) != 1 {
		t.Fatalf("pre-recycle visible = %v, %v; want exactly id=10", rows, err)
	}

	if n, err := ws.Recycle(ctx, []int32{10}); err != nil || n != 1 {
		t.Fatalf("Recycle = (%d, %v), want (1, nil)", n, err)
	}
	if rows, err := VisibleWebsites(ctx, db); err != nil || len(rows) != 0 {
		t.Fatalf("post-recycle visible = %v, %v; want empty", rows, err)
	}

	if n, err := ws.Restore(ctx, []int32{10}); err != nil || n != 1 {
		t.Fatalf("Restore = (%d, %v), want (1, nil)", n, err)
	}
	rows, err := VisibleWebsites(ctx, db)
	if err != nil {
		t.Fatalf("post-restore VisibleWebsites: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != 10 {
		t.Fatalf("post-restore visible = %+v, want exactly id=10", rows)
	}
}

// testNavigationRecycleRestoreIdempotent verifies repeated recycle/restore
// calls only count rows whose state actually changes, matching v11's
// whereNull/whereNotNull guards.
func testNavigationRecycleRestoreIdempotent(t *testing.T) {
	db, _, ws := newFixture(t)
	ctx := context.Background()
	at := time.Now()
	seedWebsite(t, db, 11, int8(website.StatusApproved), nil)
	seedWebsite(t, db, 12, int8(website.StatusApproved), &at)

	if n, err := ws.Recycle(ctx, []int32{11, 12}); err != nil || n != 1 {
		t.Fatalf("first Recycle = (%d, %v), want (1, nil)", n, err)
	}
	if n, err := ws.Recycle(ctx, []int32{11, 12}); err != nil || n != 0 {
		t.Fatalf("second Recycle = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := ws.Restore(ctx, []int32{11, 12}); err != nil || n != 2 {
		t.Fatalf("Restore = (%d, %v), want (2, nil)", n, err)
	}
	if n, err := ws.Restore(ctx, []int32{11, 12}); err != nil || n != 0 {
		t.Fatalf("second Restore = (%d, %v), want (0, nil)", n, err)
	}
}

// testNavigationDeleteIgnoresMissingIDs verifies a delete batch containing
// only recycled and non-existent ids succeeds and deletes just the existing
// recycled rows (v11 ignores unknown ids).
func testNavigationDeleteIgnoresMissingIDs(t *testing.T) {
	db, _, ws := newFixture(t)
	ctx := context.Background()
	at := time.Now()
	seedWebsite(t, db, 21, int8(website.StatusApproved), &at)
	seedWebsite(t, db, 22, int8(website.StatusPending), nil)

	if n, err := ws.Delete(ctx, []int32{21, 9999}); err != nil || n != 1 {
		t.Fatalf("Delete([21,9999]) = (%d, %v), want (1, nil)", n, err)
	}
	if n, err := ws.Delete(ctx, []int32{9999}); err != nil || n != 0 {
		t.Fatalf("Delete([9999]) = (%d, %v), want (0, nil)", n, err)
	}
	var remainingLive int64
	if err := db.Table("website").Where("id = ?", 22).Count(&remainingLive).Error; err != nil {
		t.Fatalf("count website id=22: %v", err)
	}
	if remainingLive != 1 {
		t.Fatalf("unrelated live website id=22 changed, want present")
	}
}

// testNavigationDeleteRejectsLiveBatch verifies the all-or-nothing physical
// delete: a batch containing a live (non-recycled) row is rejected with
// website_not_in_recycle and deletes nothing; deleting only recycled rows
// physically removes them so they no longer satisfy the visible query.
func testNavigationDeleteRejectsLiveBatch(t *testing.T) {
	db, _, ws := newFixture(t)
	ctx := context.Background()
	at := time.Now()
	seedWebsite(t, db, 1, int8(website.StatusApproved), &at) // recycled
	seedWebsite(t, db, 2, int8(website.StatusApproved), nil) // live

	if _, err := ws.Delete(ctx, []int32{1, 2}); !errors.Is(err, website.ErrNotInRecycle) {
		t.Fatalf("Delete([1,2]) err = %v, want ErrNotInRecycle", err)
	}
	// All-or-nothing: the recycled row 1 must survive the rejected batch.
	var stillThere int64
	if err := db.Table("website").Where("id = ?", 1).Count(&stillThere).Error; err != nil {
		t.Fatalf("count website id=1: %v", err)
	}
	if stillThere != 1 {
		t.Fatalf("website id=1 was deleted despite batch reject, want still present")
	}

	if n, err := ws.Delete(ctx, []int32{1}); err != nil || n != 1 {
		t.Fatalf("Delete([1]) = (%d, %v), want (1, nil)", n, err)
	}
	var remaining int64
	if err := db.Table("website").Where("id = ?", 1).Count(&remaining).Error; err != nil {
		t.Fatalf("count website id=1: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("website id=1 still present after physical delete, want 0 rows")
	}
}
