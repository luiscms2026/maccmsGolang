// Regression tests for the GORM adapter (store.go): the real share.Service is
// driven over the real SQLite-backed Store against the actual share_log table
// (the unique key uk_user_content_day included), replacing the in-memory fake of
// share_test.go with the persistence boundary. Only synthetic data in
// t.TempDir() is used.
package share

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// shareLogSchema is the minimal synthetic SQLite schema mirroring the v11
// migration 20260910000011_create_social_tables.php share_log table: the
// columns plus the per-day dedup unique key uk_user_content_day. Only the
// columns the adapter reads/writes are present.
var shareLogSchema = []string{
	`CREATE TABLE share_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		mid INTEGER NOT NULL DEFAULT 1,
		rid INTEGER NOT NULL DEFAULT 0,
		platform TEXT NOT NULL DEFAULT '',
		ip TEXT NOT NULL DEFAULT '',
		share_date TEXT NOT NULL,
		created_at DATETIME
	)`,
	`CREATE UNIQUE INDEX uk_user_content_day ON share_log (user_id, mid, rid, share_date)`,
}

// newGormStore opens a temp-file SQLite database, creates the share_log schema,
// and returns the GORM Store plus the raw *gorm.DB for assertions.
func newGormStore(t *testing.T) (*Store, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "share.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, ddl := range shareLogSchema {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return NewStore(db), db
}

func TestGormUpsertShareCreatedAndDuplicate(t *testing.T) {
	store, db := newGormStore(t)
	ctx := context.Background()

	row := &Row{UserID: 42, MID: 1, RID: 7, Platform: "weixin", IP: "10.0.0.1", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"}
	created, err := store.UpsertShare(ctx, row)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if !created {
		t.Fatalf("first upsert created = false, want true")
	}
	if row.ID == 0 {
		t.Fatalf("first upsert did not assign an id")
	}

	var count int64
	if err := db.Model(&shareLogRow{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows = %d, want 1", count)
	}

	// Same (user_id, mid, rid, share_date), different platform/ip: duplicate.
	dup := &Row{UserID: 42, MID: 1, RID: 7, Platform: "qq", IP: "10.0.0.2", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 11:00:00"}
	created, err = store.UpsertShare(ctx, dup)
	if err != nil {
		t.Fatalf("duplicate upsert: %v", err)
	}
	if created {
		t.Fatalf("duplicate upsert created = true, want false")
	}
	if err := db.Model(&shareLogRow{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows after duplicate = %d, want 1 (unique key enforced)", count)
	}
}

func TestGormUpsertShareConcurrentSameKeySingleRow(t *testing.T) {
	store, db := newGormStore(t)
	ctx := context.Background()

	const workers = 8
	errs := make(chan error, workers)
	created := make(chan bool, workers)
	for i := 0; i < workers; i++ {
		go func() {
			r := &Row{UserID: 42, MID: 1, RID: 7, Platform: "weixin", IP: "10.0.0.1", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"}
			c, err := store.UpsertShare(ctx, r)
			created <- c
			errs <- err
		}()
	}
	createdCount := 0
	for i := 0; i < workers; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent upsert: %v", err)
		}
		if <-created {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("concurrent upserts created = %d rows, want exactly 1", createdCount)
	}
	var count int64
	if err := db.Model(&shareLogRow{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows after concurrent upserts = %d, want 1", count)
	}
}

func TestGormListFiltersAndPagination(t *testing.T) {
	store, _ := newGormStore(t)
	ctx := context.Background()

	for _, r := range []*Row{
		{UserID: 1, MID: 1, RID: 10, Platform: "weixin", IP: "a", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"},
		{UserID: 2, MID: 1, RID: 20, Platform: "qq", IP: "b", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 12:00:00"},
		{UserID: 3, MID: 2, RID: 10, Platform: "weixin", IP: "c", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 11:00:00"},
	} {
		if _, err := store.UpsertShare(ctx, r); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	mid := int8(1)
	rows, total, err := store.List(ctx, ListQuery{Page: 1, PerPage: 20, MID: &mid})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 {
		t.Fatalf("mid=1 total = %d, want 2", total)
	}
	if len(rows) != 2 || rows[0].RID != 20 || rows[1].RID != 10 {
		t.Fatalf("mid=1 order wrong: %+v", rows)
	}

	// Pagination: page 1 size 1 → the newest (rid 20).
	rows, total, err = store.List(ctx, ListQuery{Page: 1, PerPage: 1, MID: &mid})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 || len(rows) != 1 || rows[0].RID != 20 {
		t.Fatalf("page1 = total %d rows %+v, want total 2, [rid20]", total, rows)
	}
	rows, _, err = store.List(ctx, ListQuery{Page: 2, PerPage: 1, MID: &mid})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 1 || rows[0].RID != 10 {
		t.Fatalf("page2 rows = %+v, want [rid10]", rows)
	}
}

func TestGormDeleteByIDsAndFilters(t *testing.T) {
	store, db := newGormStore(t)
	ctx := context.Background()

	ids := make([]int64, 0, 3)
	for _, r := range []*Row{
		{UserID: 1, MID: 1, RID: 10, Platform: "weixin", IP: "a", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"},
		{UserID: 2, MID: 1, RID: 20, Platform: "qq", IP: "b", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 11:00:00"},
		{UserID: 3, MID: 2, RID: 10, Platform: "weixin", IP: "c", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 12:00:00"},
	} {
		if _, err := store.UpsertShare(ctx, r); err != nil {
			t.Fatalf("seed: %v", err)
		}
		ids = append(ids, r.ID)
	}

	n, err := store.DeleteByIDs(ctx, []int64{ids[0], ids[1]})
	if err != nil {
		t.Fatalf("DeleteByIDs: %v", err)
	}
	if n != 2 {
		t.Fatalf("DeleteByIDs = %d, want 2", n)
	}

	mid := int8(2)
	n, err = store.DeleteByFilters(ctx, DeleteFilters{MID: &mid})
	if err != nil {
		t.Fatalf("DeleteByFilters: %v", err)
	}
	if n != 1 {
		t.Fatalf("DeleteByFilters mid=2 = %d, want 1", n)
	}

	var count int64
	if err := db.Model(&shareLogRow{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("remaining rows = %d, want 0", count)
	}
}

func TestGormDeleteByFiltersEmptyClearsAll(t *testing.T) {
	store, db := newGormStore(t)
	ctx := context.Background()

	for _, r := range []*Row{
		{UserID: 1, MID: 1, RID: 10, Platform: "weixin", IP: "a", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"},
		{UserID: 2, MID: 2, RID: 20, Platform: "qq", IP: "b", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 11:00:00"},
	} {
		if _, err := store.UpsertShare(ctx, r); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	n, err := store.DeleteByFilters(ctx, DeleteFilters{})
	if err != nil {
		t.Fatalf("DeleteByFilters: %v", err)
	}
	if n != 2 {
		t.Fatalf("clear-all = %d, want 2", n)
	}
	var count int64
	if err := db.Model(&shareLogRow{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("remaining rows = %d, want 0", count)
	}
}
