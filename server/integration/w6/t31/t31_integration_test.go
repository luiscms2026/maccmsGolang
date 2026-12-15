package t31

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newFixture opens a temp-file SQLite database and builds the real visibility
// service over the Store adapter. Only the columns the visibility slice touches
// (id, status) plus the two non-condition columns it must ignore (cate_id,
// is_locked) are created, mirroring the real `live` table shape
// (20260910000007_create_actor_topic_website_live_tables.php:256-281); the
// remaining live columns (name/sub/en/pic/sort/level/hits*/blurb/content/
// hits_at/created_at/updated_at) carry no information for this slice and are
// omitted. All data is synthetic and the file lives in t.TempDir().
func newFixture(t *testing.T) (*gorm.DB, *visibility.Service) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "live-visibility.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	if err := db.Exec(`
		CREATE TABLE live (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			cate_id INTEGER NOT NULL DEFAULT 0,
			name TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 1,
			is_locked INTEGER NOT NULL DEFAULT 0
		)
	`).Error; err != nil {
		t.Fatalf("create table live: %v", err)
	}

	return db, visibility.New(NewStore(db))
}

// seedLive inserts one synthetic live row with an explicit id.
func seedLive(t *testing.T, db *gorm.DB, id, cateID uint32, status, isLocked int8) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO live (id, cate_id, name, status, is_locked) VALUES (?, ?, ?, ?, ?)`,
		id, cateID, "synthetic-channel", status, isLocked,
	).Error; err != nil {
		t.Fatalf("seed live %d: %v", id, err)
	}
}

// TestStoreResolvesOnShelfOffShelfAndMissing is the cross-package wiring test:
// the real SQLite Store adapter + the service resolve an on-shelf row to
// visible, an off-shelf row to invisible with ErrNotFound, and a missing row to
// invisible with the same ErrNotFound (v11 does not tell "not exists" apart
// from "exists but disabled"). The GORM adapter's ErrRecordNotFound folding is
// exercised only here, not in the white-box unit tests.
func TestStoreResolvesOnShelfOffShelfAndMissing(t *testing.T) {
	db, svc := newFixture(t)
	ctx := context.Background()
	seedLive(t, db, 1, 1, int8(visibility.StatusEnabled), 0)  // status=1
	seedLive(t, db, 2, 1, int8(visibility.StatusDisabled), 0) // status=0
	// id 999999 is never inserted → gorm.ErrRecordNotFound → found=false.

	// On-shelf: Visible true, Resolve returns the enabled status with no error.
	if got, err := svc.Visible(ctx, 1); err != nil || !got {
		t.Fatalf("Visible(1) = (%v, %v), want (true, nil)", got, err)
	}
	if st, err := svc.Resolve(ctx, 1); err != nil || st != visibility.StatusEnabled {
		t.Fatalf("Resolve(1) = (%v, %v), want (StatusEnabled, nil)", st, err)
	}

	// Off-shelf: Visible false with no error; Resolve → ErrNotFound.
	if got, err := svc.Visible(ctx, 2); err != nil || got {
		t.Fatalf("Visible(2) = (%v, %v), want (false, nil)", got, err)
	}
	if _, err := svc.Resolve(ctx, 2); !errors.Is(err, visibility.ErrNotFound) {
		t.Fatalf("Resolve(2) err = %v, want ErrNotFound", err)
	}

	// Missing: indistinguishable from off-shelf — both fold to invisible and
	// ErrNotFound with the single v11 machine code not_found.
	if got, err := svc.Visible(ctx, 999999); err != nil || got {
		t.Fatalf("Visible(999999) = (%v, %v), want (false, nil)", got, err)
	}
	if _, err := svc.Resolve(ctx, 999999); !errors.Is(err, visibility.ErrNotFound) {
		t.Fatalf("Resolve(999999) err = %v, want ErrNotFound", err)
	}
	if code := visibility.Code(visibility.ErrNotFound); code != visibility.CodeNotFound {
		t.Fatalf("Code(ErrNotFound) = %q, want %q", code, visibility.CodeNotFound)
	}
}

// TestVisibilityIgnoresCategoryAndLock locks the three v11 non-conditions across
// the real table: cate_id (including 0 = 无分类, issue #1388) and is_locked do
// not participate. The adapter selects only `status`, and the service's single
// condition is status==1, so a channel with no category or with is_locked=1 is
// still visible when status=1, and still invisible when status=0.
func TestVisibilityIgnoresCategoryAndLock(t *testing.T) {
	db, svc := newFixture(t)
	ctx := context.Background()

	cases := []struct {
		id       uint32
		cateID   uint32
		status   int8
		isLocked int8
		want     bool
	}{
		{1, 0, 1, 0, true},  // no category (cate_id=0) is still visible
		{2, 0, 1, 1, true},  // locked but enabled → still visible
		{3, 5, 1, 1, true},  // has a category, locked, enabled → visible
		{4, 0, 0, 0, false}, // no category, disabled → invisible
		{5, 5, 0, 1, false}, // disabled beats lock/category → invisible
	}
	for _, c := range cases {
		seedLive(t, db, c.id, c.cateID, c.status, c.isLocked)
		got, err := svc.Visible(ctx, c.id)
		if err != nil {
			t.Fatalf("Visible(%d) err = %v, want nil", c.id, err)
		}
		if got != c.want {
			t.Errorf("Visible(id=%d cate_id=%d status=%d is_locked=%d) = %v, want %v",
				c.id, c.cateID, c.status, c.isLocked, got, c.want)
		}
	}
}

// TestPhysicalDeleteIsIndistinguishableFromOffShelf verifies the live domain's
// physical-delete semantics across the boundary: the `live` table has no
// recycled_at column (no recycle bin), so after a row is deleted the adapter
// reports found=false and the service yields the exact same ErrNotFound it
// yields for an off-shelf row. A caller cannot tell "deleted" from "disabled".
func TestPhysicalDeleteIsIndistinguishableFromOffShelf(t *testing.T) {
	db, svc := newFixture(t)
	ctx := context.Background()
	seedLive(t, db, 1, 1, int8(visibility.StatusEnabled), 0)  // on-shelf
	seedLive(t, db, 2, 1, int8(visibility.StatusDisabled), 0) // off-shelf

	if err := db.Exec(`DELETE FROM live WHERE id = 1`).Error; err != nil {
		t.Fatalf("delete live 1: %v", err)
	}

	// Deleted row: found=false → invisible + ErrNotFound.
	if got, err := svc.Visible(ctx, 1); err != nil || got {
		t.Fatalf("Visible(deleted 1) = (%v, %v), want (false, nil)", got, err)
	}
	_, deletedErr := svc.Resolve(ctx, 1)

	// Off-shelf row: same sentinel.
	_, offShelfErr := svc.Resolve(ctx, 2)

	if !errors.Is(deletedErr, visibility.ErrNotFound) {
		t.Fatalf("Resolve(deleted 1) err = %v, want ErrNotFound", deletedErr)
	}
	if !errors.Is(offShelfErr, visibility.ErrNotFound) {
		t.Fatalf("Resolve(off-shelf 2) err = %v, want ErrNotFound", offShelfErr)
	}
	// Both map to the identical machine code: the 404 does not leak whether the
	// channel was deleted or merely off-shelf.
	if visibility.Code(deletedErr) != visibility.Code(offShelfErr) {
		t.Errorf("Code(deleted)=%q != Code(off-shelf)=%q, want identical",
			visibility.Code(deletedErr), visibility.Code(offShelfErr))
	}
}
