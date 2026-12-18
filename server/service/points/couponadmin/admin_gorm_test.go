package couponadmin

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/coupon"
)

// adminGormSchemaDDL is the minimal synthetic coupon / coupon_user schema this
// test touches, mirroring the v11 migration shapes
// (20260910000009_create_points_trade_tables.php:139-176 and
// 20260918000301_add_seq_to_coupon_seckill_user.php). value/min_price are the
// decimal(10,2) column strings (TEXT here so the exact "10.00" form round-trips
// in SQLite, which has no native decimal); target is the nullable JSON column;
// start_at/end_at/created_at are nullable; coupon_user carries the three-column
// unique key (coupon_id, user_id, seq).
var adminGormSchemaDDL = []string{
	`CREATE TABLE coupon (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		type TEXT NOT NULL DEFAULT 'amount',
		value TEXT NOT NULL DEFAULT '0.00',
		min_price TEXT NOT NULL DEFAULT '0.00',
		scene TEXT NOT NULL DEFAULT 'all',
		target TEXT NULL,
		total INTEGER NOT NULL DEFAULT 0,
		received INTEGER NOT NULL DEFAULT 0,
		used INTEGER NOT NULL DEFAULT 0,
		per_user INTEGER NOT NULL DEFAULT 1,
		start_at DATETIME NULL,
		end_at DATETIME NULL,
		status INTEGER NOT NULL DEFAULT 1,
		created_at DATETIME NULL
	)`,
	`CREATE TABLE coupon_user (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		coupon_id INTEGER NOT NULL DEFAULT 0,
		user_id INTEGER NOT NULL DEFAULT 0,
		seq INTEGER NOT NULL DEFAULT 1,
		status INTEGER NOT NULL DEFAULT 0,
		order_id INTEGER NOT NULL DEFAULT 0,
		order_code TEXT NOT NULL DEFAULT '',
		used_at DATETIME NULL,
		created_at DATETIME NULL,
		UNIQUE (coupon_id, user_id, seq)
	)`,
}

// openAdminGormDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing, so a concurrent-delete race
// genuinely overlaps the row-lock + reference-check + delete unit of work.
func openAdminGormDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "couponadmin.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

func countAdminCoupons(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM coupon").Row().Scan(&n); err != nil {
		t.Fatalf("count coupon: %v", err)
	}
	return n
}

// seedCouponUser inserts a coupon_user reference row directly, bypassing the
// service, for the delete-protection tests.
func seedCouponUser(t *testing.T, db *gorm.DB, couponID, userID int64) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO coupon_user (coupon_id, user_id, seq, status, order_id, order_code, created_at) VALUES (?, ?, 1, 0, 0, '', ?)",
		couponID, userID, "2026-12-17 12:00:00",
	).Error; err != nil {
		t.Fatalf("seed coupon_user: %v", err)
	}
}

// TestGormStoreCRUDRoundTrip drives the GORM adapter against real SQLite:
// Create → Detail → List → Update → Delete round-trips the full row, including
// the start_at/end_at window and the value/min_price decimal strings.
func TestGormStoreCRUDRoundTrip(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	created, err := svc.Create(ctx, validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == 0 {
		t.Fatalf("Create() id = 0, want auto-increment assigned")
	}

	got, err := svc.Detail(ctx, created.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.Name != "满 50 减 10" || got.Value != "10.00" || got.MinPrice != "50.00" || got.Total != 100 || got.Status != StatusEnabled {
		t.Fatalf("Detail() = %+v, want round-tripped row", got)
	}
	if got.StartAt == nil || got.EndAt == nil || got.StartAt.Format(datetimeLayout) != "2026-12-17 00:00:00" {
		t.Fatalf("Detail() start_at=%v end_at=%v, want parsed window", got.StartAt, got.EndAt)
	}

	items, total, err := svc.List(ctx, ListFilter{}, 1, 20)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != created.ID {
		t.Fatalf("List() = total %d items %+v, want 1 row id %d", total, items, created.ID)
	}

	updated, err := svc.Update(ctx, created.ID, validInputWithName("改名券"))
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "改名券" || updated.Value != "10.00" {
		t.Fatalf("Update() = %+v, want name 改名券 / value preserved", updated)
	}

	if err := svc.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if n := countAdminCoupons(t, db); n != 0 {
		t.Fatalf("coupon rows = %d, want 0", n)
	}
}

// validInputWithName returns validInput with an overridden name.
func validInputWithName(name string) WriteInput {
	in := validInput()
	in.Name = name
	return in
}

// TestGormStoreSameValueUpdateNoPhantom404 pins the MySQL
// no-CLIENT_FOUND_ROWS behaviour: rewriting the row with identical values
// updates 0 rows but must still return the row, not not_found.
func TestGormStoreSameValueUpdateNoPhantom404(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	m, err := svc.Create(ctx, validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	updated, err := svc.Update(ctx, m.ID, validInput())
	if err != nil {
		t.Fatalf("Update(same) error = %v, want nil", err)
	}
	if updated.ID != m.ID || updated.Name != "满 50 减 10" {
		t.Fatalf("Update(same) = %+v, want id %d name preserved", updated, m.ID)
	}
}

// TestGormStoreDeleteProtection drives the atomic delete over real SQLite: a
// referenced coupon is rejected with coupon_in_use and retained; a missing id
// returns not_found (priority over in_use); an unreferenced coupon is deleted.
func TestGormStoreDeleteProtection(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	m, err := svc.Create(ctx, validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	seedCouponUser(t, db, m.ID, 1)

	if err := svc.Delete(ctx, m.ID); AdminCode(err) != CodeCouponInUse {
		t.Fatalf("Delete(referenced) error = %v, want coupon_in_use", err)
	}
	if n := countAdminCoupons(t, db); n != 1 {
		t.Fatalf("coupon rows = %d, want 1 (referenced row retained)", n)
	}

	if err := svc.Delete(ctx, 9999); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Delete(missing) error = %v, want not_found", err)
	}

	if err := db.Exec("DELETE FROM coupon_user WHERE coupon_id = ?", m.ID).Error; err != nil {
		t.Fatalf("clear coupon_user: %v", err)
	}
	if err := svc.Delete(ctx, m.ID); err != nil {
		t.Fatalf("Delete(unreferenced) error = %v, want nil", err)
	}
	if n := countAdminCoupons(t, db); n != 0 {
		t.Fatalf("coupon rows = %d, want 0", n)
	}
}

// TestGormStoreDeleteManySkipsReferenced pins the batch reference rule over
// real SQLite: referenced ids are skipped (never orphaned), absent ids ignored,
// and only unreferenced rows are physically deleted.
func TestGormStoreDeleteManySkipsReferenced(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	a, _ := svc.Create(ctx, validInput())
	b, _ := svc.Create(ctx, validInput())
	c, _ := svc.Create(ctx, validInput())
	seedCouponUser(t, db, b.ID, 1)

	deleted, err := svc.DeleteMany(ctx, []int64{a.ID, b.ID, c.ID, 999999})
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteMany() = (%d, %v), want (2, nil)", deleted, err)
	}
	if n := countAdminCoupons(t, db); n != 1 {
		t.Fatalf("coupon rows = %d, want 1 (b retained)", n)
	}
	var remaining couponRow
	if err := db.Where("id = ?", b.ID).First(&remaining).Error; err != nil {
		t.Fatalf("b (referenced) should be retained: %v", err)
	}
}

// TestGormStoreCreateTargetRoundTrip pins the nullable JSON target column:
// a scene=vip target round-trips verbatim and an empty target stores NULL.
func TestGormStoreCreateTargetRoundTrip(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	in := validInput()
	in.Scene = coupon.SceneVIP
	in.Target = `{"groups":[3,4],"longs":["month"]}`
	withTarget, err := svc.Create(ctx, in)
	if err != nil {
		t.Fatalf("Create(vip target) error = %v", err)
	}
	got, err := svc.Detail(ctx, withTarget.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.Target != in.Target {
		t.Fatalf("Detail() target = %q, want %q", got.Target, in.Target)
	}

	noTarget, err := svc.Create(ctx, validInput())
	if err != nil {
		t.Fatalf("Create(no target) error = %v", err)
	}
	got, err = svc.Detail(ctx, noTarget.ID)
	if err != nil {
		t.Fatalf("Detail(no target) error = %v", err)
	}
	if got.Target != "" {
		t.Fatalf("Detail(no target) target = %q, want empty (NULL)", got.Target)
	}
}

// TestGormStoreConcurrentDeleteSerializes races several deletes of the same
// unreferenced coupon over the real GORM adapter and asserts exactly one
// succeeds while the rest report not_found — the row-lock + delete unit of
// work, not an in-memory mutex.
func TestGormStoreConcurrentDeleteSerializes(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))

	m, err := svc.Create(ctx, validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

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
	if c := countAdminCoupons(t, db); c != 0 {
		t.Fatalf("coupon rows = %d, want 0", c)
	}
}

// TestNormalizeCreatedAt pins the parseTime=true MySQL scan normalization: an
// RFC3339/RFC3339Nano text is rendered back to the v11 Y-m-d H:i:s literal, and
// an already-canonical or blank value is returned unchanged.
func TestNormalizeCreatedAt(t *testing.T) {
	cases := map[string]string{
		"":                          "",
		"2026-12-17 12:00:00":       "2026-12-17 12:00:00",
		"2026-12-17T12:00:00Z":      "2026-12-17 12:00:00",
		"2026-12-17T12:00:00+08:00": "2026-12-17 12:00:00",
		"not-a-datetime":            "not-a-datetime",
	}
	for in, want := range cases {
		if got := normalizeCreatedAt(in); got != want {
			t.Fatalf("normalizeCreatedAt(%q) = %q, want %q", in, got, want)
		}
	}
}
