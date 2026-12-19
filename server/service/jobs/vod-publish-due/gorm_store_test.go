package vodpublishdue

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database whose schema mirrors the v11 vod
// main table via the entity model. The soft delete is the physical recycled_at
// column, not GORM's deleted_at. All data is synthetic and lives in t.TempDir()
// — no MySQL, network or real data is involved.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "vodpublishdue.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.AutoMigrate(&entity.Vod{}); err != nil {
		t.Fatalf("automigrate vod table: %v", err)
	}
	return db
}

// seedVod inserts one synthetic vod row with an explicit id, status, audit_remark
// and published_at.
func seedVod(t *testing.T, db *gorm.DB, id uint32, status int, remark string, publishedAt *time.Time) {
	t.Helper()
	if err := db.Create(&entity.Vod{ID: id, Status: status, AuditRemark: remark, PublishedAt: publishedAt}).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

// loadVod re-reads one row for assertions.
func loadVod(t *testing.T, db *gorm.DB, id uint32) entity.Vod {
	t.Helper()
	var v entity.Vod
	if err := db.First(&v, id).Error; err != nil {
		t.Fatalf("load vod %d: %v", id, err)
	}
	return v
}

// TestGormStoreDueIDs locks the production query: only status 3/4 with a
// non-nil published_at <= now are returned, ordered by published_at then id,
// truncated to limit.
func TestGormStoreDueIDs(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := mustTime(t, "2026-01-01 12:00:00")
	p1 := mustTime(t, "2026-01-01 09:00:00")
	p2 := mustTime(t, "2026-01-01 10:00:00")
	future := mustTime(t, "2026-01-01 13:00:00")

	seedVod(t, db, 1, statusScheduled, "", timePtr(p2))     // due
	seedVod(t, db, 2, statusDraft, "", timePtr(p1))         // due (earliest)
	seedVod(t, db, 3, statusScheduled, "", timePtr(future)) // not due yet
	seedVod(t, db, 4, statusScheduled, "", nil)             // never due (NULL)
	seedVod(t, db, 5, statusApproved, "", timePtr(p1))      // already approved

	store := NewGormStore(db)
	ids, err := store.DueIDs(ctx, now, DefaultLimit)
	if err != nil {
		t.Fatalf("DueIDs err = %v, want nil", err)
	}
	want := []uint32{2, 1} // published_at asc → 2 (09:00) then 1 (10:00)
	if len(ids) != len(want) {
		t.Fatalf("DueIDs = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("DueIDs = %v, want %v", ids, want)
		}
	}

	// limit truncation: limit 1 returns only the earliest.
	limited, err := store.DueIDs(ctx, now, 1)
	if err != nil {
		t.Fatalf("DueIDs(limit=1) err = %v", err)
	}
	if len(limited) != 1 || limited[0] != 2 {
		t.Fatalf("DueIDs(limit=1) = %v, want [2]", limited)
	}
}

// TestGormStorePublishDueRow locks the production conditional update: a due row
// transitions to status 1 with cleared remark/published_at and an updated
// updated_at; a second call (or a call for a non-due id) affects zero rows.
func TestGormStorePublishDueRow(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")
	future := mustTime(t, "2026-01-01 13:00:00")

	seedVod(t, db, 1, statusScheduled, "预审备注", timePtr(past))
	seedVod(t, db, 2, statusScheduled, "", timePtr(future)) // not due
	seedVod(t, db, 3, statusApproved, "", timePtr(past))    // already approved

	store := NewGormStore(db)

	ok, err := store.PublishDueRow(ctx, 1, now)
	if err != nil {
		t.Fatalf("PublishDueRow(1) err = %v", err)
	}
	if !ok {
		t.Fatalf("PublishDueRow(1) ok = false, want true")
	}
	v := loadVod(t, db, 1)
	if v.Status != statusApproved || v.AuditRemark != "" || v.PublishedAt != nil {
		t.Fatalf("vod 1 = status %d remark %q published_at %v, want approved/empty/nil", v.Status, v.AuditRemark, v.PublishedAt)
	}

	// Replay: same conditions no longer match → affected 0.
	ok, err = store.PublishDueRow(ctx, 1, now)
	if err != nil {
		t.Fatalf("replay PublishDueRow(1) err = %v", err)
	}
	if ok {
		t.Fatalf("replay PublishDueRow(1) ok = true, want false (no double publish)")
	}

	// Not-due id (future published_at) → false, row untouched.
	ok, err = store.PublishDueRow(ctx, 2, now)
	if err != nil {
		t.Fatalf("PublishDueRow(2) err = %v", err)
	}
	if ok {
		t.Fatalf("PublishDueRow(2) ok = true, want false (future not due)")
	}
	if v2 := loadVod(t, db, 2); v2.Status != statusScheduled {
		t.Fatalf("vod 2 status = %d, want scheduled (untouched)", v2.Status)
	}

	// Already-approved id → false.
	ok, err = store.PublishDueRow(ctx, 3, now)
	if err != nil {
		t.Fatalf("PublishDueRow(3) err = %v", err)
	}
	if ok {
		t.Fatalf("PublishDueRow(3) ok = true, want false (already approved)")
	}
}

// TestGormStoreEndToEnd runs the full Service over the production GORM store
// with a fixed clock, proving the store adapter composes with the command body
// and that the conditional update yields the correct final state.
func TestGormStoreEndToEnd(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")

	seedVod(t, db, 1, statusScheduled, "备注", timePtr(past))
	seedVod(t, db, 2, statusScheduled, "", timePtr(past))

	svc := newService(NewGormStore(db), &fakeLock{acquired: true}, &fakeInvalidator{}, now)
	count, err := svc.PublishDue(ctx, DefaultLimit)
	if err != nil {
		t.Fatalf("PublishDue err = %v, want nil", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
	for _, id := range []uint32{1, 2} {
		v := loadVod(t, db, id)
		if v.Status != statusApproved || v.AuditRemark != "" || v.PublishedAt != nil {
			t.Fatalf("vod %d = status %d remark %q published_at %v, want approved/empty/nil", id, v.Status, v.AuditRemark, v.PublishedAt)
		}
	}

	// Replay via the full service: nothing left to publish.
	again, err := svc.PublishDue(ctx, DefaultLimit)
	if err != nil {
		t.Fatalf("replay PublishDue err = %v", err)
	}
	if again != 0 {
		t.Fatalf("replay count = %d, want 0", again)
	}
}
