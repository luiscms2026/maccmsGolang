package seckilladmin

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// adminGormSchemaDDL is the minimal synthetic seckill / seckill_user schema this
// test touches, mirroring the v11 migration shapes
// (20260910000009_create_points_trade_tables.php:172 and
// 20260918000301_add_seq_to_coupon_seckill_user.php). start_at/end_at/created_at
// are nullable; seckill_user carries the three-column unique key.
var adminGormSchemaDDL = []string{
	`CREATE TABLE seckill (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		target_type TEXT NOT NULL DEFAULT 'vip_group',
		target_id INTEGER NOT NULL DEFAULT 0,
		target_long TEXT NOT NULL DEFAULT 'month',
		origin_points INTEGER NOT NULL DEFAULT 0,
		price_points INTEGER NOT NULL DEFAULT 0,
		total INTEGER NOT NULL DEFAULT 0,
		sold INTEGER NOT NULL DEFAULT 0,
		per_user INTEGER NOT NULL DEFAULT 1,
		start_at DATETIME NULL,
		end_at DATETIME NULL,
		status INTEGER NOT NULL DEFAULT 1,
		created_at DATETIME NULL
	)`,
	`CREATE TABLE seckill_user (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		seckill_id INTEGER NOT NULL DEFAULT 0,
		user_id INTEGER NOT NULL DEFAULT 0,
		seq INTEGER NOT NULL DEFAULT 1,
		order_code TEXT NOT NULL DEFAULT '',
		created_at DATETIME NULL,
		UNIQUE (seckill_id, user_id, seq)
	)`,
}

// openAdminGormDB opens a temp-file SQLite database with the synthetic schema.
func openAdminGormDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "seckilladmin.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range adminGormSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func countAdminSeckills(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM seckill").Row().Scan(&n); err != nil {
		t.Fatalf("count seckill: %v", err)
	}
	return n
}

// TestGormStoreCRUDRoundTrip drives the GORM adapter against real SQLite:
// Create → Detail → List → Update → Delete round-trips the full row, including
// the start_at/end_at time window.
func TestGormStoreCRUDRoundTrip(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	created, err := svc.Create(ctx, validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == 0 || created.Sold != 0 || created.PerUser != 1 {
		t.Fatalf("Create() = %+v, want auto id, sold 0, per_user 1", created)
	}

	got, err := svc.Detail(ctx, created.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.Name != "限时抢购" || got.PricePoints != 99 || got.Total != 10 ||
		got.StartAt == nil || got.StartAt.Format(datetimeLayout) != "2026-12-17 00:00:00" {
		t.Fatalf("Detail() = %+v, want round-tripped row incl. start_at", got)
	}

	items, total, err := svc.List(ctx, ListFilter{}, 1, 20)
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != created.ID {
		t.Fatalf("List() = total %d items %+v err %v, want 1 row id %d", total, items, err, created.ID)
	}

	// Update preserves sold and rewrites the settable columns.
	if err := db.Exec("UPDATE seckill SET sold = 4 WHERE id = ?", created.ID).Error; err != nil {
		t.Fatalf("bump sold: %v", err)
	}
	in := validInput()
	in.Name = "改名"
	in.Total = 20
	updated, err := svc.Update(ctx, created.ID, in)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "改名" || updated.Total != 20 || updated.Sold != 4 {
		t.Fatalf("Update() = %+v, want name 改名 total 20 sold 4", updated)
	}

	if err := svc.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if n := countAdminSeckills(t, db); n != 0 {
		t.Fatalf("seckill rows = %d, want 0", n)
	}
}

// TestGormStoreListActiveOverSQLite runs ListActive against real SQLite with a
// mixed set of active/disabled/future/expired rows and per-user purchase counts.
func TestGormStoreListActiveOverSQLite(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))
	svc.now = func() time.Time { return testNow }

	active := mustCreate(t, svc, ctx, withWindow("2026-12-17 00:00:00", "2026-12-17 23:59:59"))
	future := mustCreate(t, svc, ctx, withWindow("2026-12-18 00:00:00", "2026-12-19 00:00:00"))
	expired := mustCreate(t, svc, ctx, withWindow("2026-12-16 00:00:00", "2026-12-17 11:00:00"))

	// Disable one row, leave the future/expired rows enabled (window excludes them).
	if _, err := svc.SetStatus(ctx, []int64{future.ID}, StatusDisabled); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}

	// Seed a purchase for user 10 on the active row.
	if err := db.Exec("INSERT INTO seckill_user (seckill_id, user_id, seq, order_code, created_at) VALUES (?, ?, 1, 'S', ?)",
		active.ID, 10, testNow.Format(datetimeLayout)).Error; err != nil {
		t.Fatalf("seed purchase: %v", err)
	}

	page, err := svc.ListActive(ctx, 10, 1, 100)
	if err != nil {
		t.Fatalf("ListActive() error = %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != active.ID {
		t.Fatalf("ListActive() = total %d items %+v, want only active id %d", page.Total, page.Items, active.ID)
	}
	if page.Items[0].PurchasedCount != 1 || !page.Items[0].LimitReached {
		t.Fatalf("active item = purchased %d reached %v, want 1 true", page.Items[0].PurchasedCount, page.Items[0].LimitReached)
	}

	// The expired and future rows must never appear.
	_ = expired
}

// TestGormStoreCreatedAtNormalizesRFC3339 locks the S71800 P1 regression at the
// adapter boundary: a created_at value that arrives as RFC3339/RFC3339Nano text
// (what the production parseTime=true MySQL dialector scans a DATETIME into)
// must be normalized back to the canonical Y-m-d H:i:s literal, while an
// already-canonical literal and a blank value pass through unchanged.
func TestGormStoreCreatedAtNormalizesRFC3339(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	seed := func(id int64, createdAt string) {
		t.Helper()
		if err := db.Exec("INSERT INTO seckill (id, name, target_type, target_id, target_long, origin_points, price_points, total, sold, per_user, status, created_at) VALUES (?, ?, 'vip_group', 3, 'month', 300, 99, 10, 0, 1, 1, ?)",
			id, "活动"+fmt.Sprintf("%d", id), createdAt).Error; err != nil {
			t.Fatalf("seed seckill %d: %v", id, err)
		}
	}
	seed(1, "2026-12-19T03:38:37+08:00")        // RFC3339 with offset
	seed(2, "2026-12-19T03:38:37.000000+08:00") // RFC3339Nano
	seed(3, "2026-12-19T03:38:37Z")             // RFC3339 UTC
	seed(4, "2026-12-19 03:38:37")              // already canonical
	seed(5, "")                                 // blank (NULL)

	want := map[int64]string{
		1: "2026-12-19 03:38:37",
		2: "2026-12-19 03:38:37",
		3: "2026-12-19 03:38:37",
		4: "2026-12-19 03:38:37",
		5: "",
	}
	for id, w := range want {
		got, err := svc.Detail(ctx, id)
		if err != nil {
			t.Fatalf("Detail(%d) error = %v", id, err)
		}
		if got.CreatedAt != w {
			t.Fatalf("Detail(%d).CreatedAt = %q, want %q (RFC3339 not normalized)", id, got.CreatedAt, w)
		}
	}
}

// TestGormStoreSetStatusChangedCount pins the conditional status update: only
// rows whose status actually changes are counted, on real SQLite.
func TestGormStoreSetStatusChangedCount(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	a := mustCreate(t, svc, ctx, withWindow("", ""))
	b := mustCreate(t, svc, ctx, withWindow("", ""))

	changed, err := svc.SetStatus(ctx, []int64{a.ID, b.ID, 999999}, StatusDisabled)
	if err != nil || changed != 2 {
		t.Fatalf("SetStatus(disable) = (%d, %v), want (2, nil)", changed, err)
	}
	changed, err = svc.SetStatus(ctx, []int64{a.ID}, StatusDisabled)
	if err != nil || changed != 0 {
		t.Fatalf("SetStatus(same) = (%d, %v), want (0, nil)", changed, err)
	}
}

// TestGormStoreDeleteManyCountsExisting pins the batch delete against real
// SQLite.
func TestGormStoreDeleteManyCountsExisting(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	a := mustCreate(t, svc, ctx, withWindow("", ""))
	b := mustCreate(t, svc, ctx, withWindow("", ""))

	deleted, err := svc.DeleteMany(ctx, []int64{a.ID, b.ID, 999999})
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteMany() = (%d, %v), want (2, nil)", deleted, err)
	}
	if n := countAdminSeckills(t, db); n != 0 {
		t.Fatalf("seckill rows = %d, want 0", n)
	}
}

// TestGormStoreConcurrentDeleteSerializes races several deletes of the same row
// and asserts exactly one succeeds while the rest report not_found (the atomic
// DELETE, not an in-memory mutex).
func TestGormStoreConcurrentDeleteSerializes(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	m := mustCreate(t, svc, ctx, withWindow("", ""))

	const n = 4
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = svc.Delete(ctx, m.ID)
		}(i)
	}
	wg.Wait()

	success, notFound := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case AdminCode(err) == CodeAdminNotFound:
			notFound++
		default:
			t.Fatalf("unexpected delete error: %v", err)
		}
	}
	if success != 1 || notFound != n-1 {
		t.Fatalf("success/notFound = %d/%d, want 1/%d", success, notFound, n-1)
	}
}

// —— helpers ——

func mustCreate(t *testing.T, svc *Service, ctx context.Context, in WriteInput) *AdminSeckill {
	t.Helper()
	m, err := svc.Create(ctx, in)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	return m
}

func withWindow(startAt, endAt string) WriteInput {
	in := validInput()
	in.StartAt = startAt
	in.EndAt = endAt
	return in
}
