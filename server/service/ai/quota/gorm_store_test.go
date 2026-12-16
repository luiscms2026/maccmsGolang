package quota

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// quotaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 column shapes (migration 20261015117701). All data is
// synthetic; the file lives in t.TempDir(). `_txlock=immediate` acquires the
// write lock at BEGIN and busy_timeout makes concurrent writers wait instead of
// failing — the closest SQLite analogue to MySQL row locking — so the
// conditional UPDATE genuinely serializes racing charges/refunds.
var quotaDDL = []string{
	`CREATE TABLE ai_member_quota_usage (
		user_id INTEGER NOT NULL,
		day INTEGER NOT NULL,
		used INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT,
		PRIMARY KEY (user_id, day)
	)`,
	`CREATE TABLE ai_member_quota_ledger (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL,
		day INTEGER NOT NULL,
		purpose TEXT NOT NULL,
		amount INTEGER NOT NULL,
		ref_type TEXT,
		ref_id TEXT,
		status INTEGER NOT NULL DEFAULT 1,
		created_at TEXT,
		refunded_at TEXT
	)`,
}

func newGormStore(t *testing.T) *GormStore {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "quota.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, stmt := range quotaDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return NewGormStore(db)
}

func newGormService(t *testing.T, enabled bool, daily int, groups map[int64]int, groupIDs ...int64) (*Service, *GormStore) {
	t.Helper()
	store := newGormStore(t)
	svc := New(store, quotaConfig(enabled, daily, groups, false), fixedGroups(groupIDs...), fixedClock(2026, 12, 15, 10, 0, 0))
	return svc, store
}

func TestGormChargeRefundRoundTrip(t *testing.T) {
	ctx := context.Background()
	svc, store := newGormService(t, true, 5, nil, 7)

	// UsedOn on a missing row is 0.
	if used, err := store.UsedOn(ctx, 7, 20261215); err != nil || used != 0 {
		t.Fatalf("UsedOn(missing) = (%d, %v), want (0, nil)", used, err)
	}

	id, err := svc.Charge(ctx, 7, "ai_image", 3, strp("image"), strp("t1"))
	if err != nil {
		t.Fatalf("Charge() error = %v", err)
	}
	if id == 0 {
		t.Fatal("Charge() returned ledger id 0")
	}
	if used, _ := store.UsedOn(ctx, 7, 20261215); used != 3 {
		t.Fatalf("used = %d, want 3", used)
	}

	// Reject the next charge (3+3 > 5): no ledger, no change to used.
	if _, err := svc.Charge(ctx, 7, "ai_image", 3, nil, nil); Code(err) != CodeQuotaExceeded {
		t.Fatalf("overshoot Charge code = %q, want ai_member_quota_exceeded", Code(err))
	}
	if used, _ := store.UsedOn(ctx, 7, 20261215); used != 3 {
		t.Fatalf("used after rejected charge = %d, want 3", used)
	}

	// Refund adds back and marks the ledger refunded.
	if ok, err := svc.Refund(ctx, id); err != nil || !ok {
		t.Fatalf("Refund = (%v, %v), want (true, nil)", ok, err)
	}
	if used, _ := store.UsedOn(ctx, 7, 20261215); used != 0 {
		t.Fatalf("used after refund = %d, want 0", used)
	}
	// Replayed refund matches zero rows.
	if ok, err := svc.Refund(ctx, id); err != nil || ok {
		t.Fatalf("replayed Refund = (%v, %v), want (false, nil)", ok, err)
	}
	if used, _ := store.UsedOn(ctx, 7, 20261215); used != 0 {
		t.Fatalf("used after replayed refund = %d, want 0", used)
	}
}

func TestGormConcurrentChargeNoOvershoot(t *testing.T) {
	ctx := context.Background()
	svc, store := newGormService(t, true, 5, nil, 7)
	const n = 20

	var wg sync.WaitGroup
	codes := make([]string, n)
	ids := make([]int64, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id, err := svc.Charge(ctx, 7, "ai_image", 1, nil, nil)
			ids[i] = id
			codes[i] = Code(err)
		}(i)
	}
	wg.Wait()

	success, exceeded := 0, 0
	for i := 0; i < n; i++ {
		switch {
		case codes[i] == "":
			success++
		case codes[i] == CodeQuotaExceeded:
			exceeded++
		default:
			t.Fatalf("unexpected code %q", codes[i])
		}
	}
	if success != 5 || exceeded != 15 {
		t.Fatalf("success=%d exceeded=%d, want 5/15", success, exceeded)
	}
	if used, _ := store.UsedOn(ctx, 7, 20261215); used != 5 {
		t.Fatalf("used = %d, want 5 (no overshoot)", used)
	}
}

func TestGormConcurrentRefundOnce(t *testing.T) {
	ctx := context.Background()
	svc, store := newGormService(t, true, 5, nil, 7)

	id, err := svc.Charge(ctx, 7, "ai_image", 4, nil, nil)
	if err != nil {
		t.Fatalf("Charge() error = %v", err)
	}

	const n = 8
	var wg sync.WaitGroup
	oks := make([]bool, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ok, err := svc.Refund(ctx, id)
			if err != nil {
				t.Errorf("Refund error = %v", err)
				return
			}
			oks[i] = ok
		}(i)
	}
	wg.Wait()

	trueCount := 0
	for _, ok := range oks {
		if ok {
			trueCount++
		}
	}
	if trueCount != 1 {
		t.Fatalf("refunds that took effect = %d, want exactly 1", trueCount)
	}
	if used, _ := store.UsedOn(ctx, 7, 20261215); used != 0 {
		t.Fatalf("used after concurrent refund = %d, want 0 (charged 4, refunded once)", used)
	}
}

func TestGormInsertIgnoreIdempotent(t *testing.T) {
	ctx := context.Background()
	store := newGormStore(t)

	// EnsureUsageRow twice must not error and must not create duplicate rows.
	if err := store.EnsureUsageRow(ctx, 7, 20261215, "2026-12-15 10:00:00"); err != nil {
		t.Fatalf("EnsureUsageRow(1) error = %v", err)
	}
	if err := store.EnsureUsageRow(ctx, 7, 20261215, "2026-12-15 11:00:00"); err != nil {
		t.Fatalf("EnsureUsageRow(2) error = %v", err)
	}
	var count int64
	if err := store.db.Raw("SELECT COUNT(*) FROM ai_member_quota_usage").Scan(&count).Error; err != nil {
		t.Fatalf("count error = %v", err)
	}
	if count != 1 {
		t.Fatalf("usage rows = %d, want 1", count)
	}
}
