package order

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// orderSchemaDDL is the minimal synthetic schema for the GormStore regression
// tests, mirroring the v11 `payment_order` column shapes. price is
// decimal(12,2) in v11 and is carried as TEXT here so the two-decimal string
// round-trips without SQLite numeric coercion; uk_code is the unique index the
// Insert collision path and the retry loop depend on.
var orderSchemaDDL = []string{
	`CREATE TABLE payment_order (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		code TEXT NOT NULL DEFAULT '',
		price TEXT NOT NULL DEFAULT '0.00',
		points INTEGER NOT NULL DEFAULT 0,
		pay_type TEXT NOT NULL DEFAULT '',
		paid_at datetime NULL,
		remarks TEXT NULL,
		created_at datetime NULL
	)`,
	`CREATE UNIQUE INDEX uk_code ON payment_order (code)`,
}

// openOrderTestDB opens a temp-file SQLite database with the synthetic schema.
func openOrderTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "order.db")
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
	for _, s := range orderSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedOrder inserts a payment_order row directly (a pre-existing row for the
// collision-retry tests and the ShowOrder ownership checks).
func seedOrder(t *testing.T, db *gorm.DB, o Order) {
	t.Helper()
	created := o.CreatedAt
	if created.IsZero() {
		created = time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	}
	if err := db.Exec(
		"INSERT INTO payment_order (id, user_id, status, code, price, points, pay_type, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		o.ID, o.UserID, int8(o.Status), o.Code, o.Price, o.Points, o.PayType, created.Format(createdLayout),
	).Error; err != nil {
		t.Fatalf("seed order: %v", err)
	}
}

// countOrders returns the number of payment_order rows.
func countOrders(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM payment_order").Row().Scan(&n); err != nil {
		t.Fatalf("count orders: %v", err)
	}
	return n
}

// readOrder reads one row by code for direct DB assertions.
func readOrder(t *testing.T, db *gorm.DB, code string) orderRow {
	t.Helper()
	var row orderRow
	if err := db.Table("payment_order").Where("code = ?", code).Take(&row).Error; err != nil {
		t.Fatalf("read order %q: %v", code, err)
	}
	return row
}

// ——— TestD09 G02 over the real GormStore ———

// testGormPersistsStatus0Row is the G02 positive example against the real
// GormStore: amount 10.00 元 × scale 100 → points 1000, one status=0 row with
// price "10.00", a generated code, and paid_at left NULL (A02).
func testGormPersistsStatus0Row(t *testing.T) {
	db := openOrderTestDB(t)
	svc := New(NewGormStore(db), staticConfig(PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}),
		openCatalog("alipay"), nil)
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	o, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v, want nil", err)
	}
	if o.Points != 1000 || o.Price != "10.00" || o.Status != StatusPending || o.PayType != "alipay" {
		t.Fatalf("order = %+v, want points=1000 price=10.00 status=0 pay_type=alipay", o)
	}
	if o.Code == "" || o.ID == 0 {
		t.Fatalf("code/id must be assigned, got code=%q id=%d", o.Code, o.ID)
	}

	if n := countOrders(t, db); n != 1 {
		t.Fatalf("payment_order rows = %d, want 1", n)
	}
	row := readOrder(t, db, o.Code)
	if row.Status != int8(StatusPending) || row.Points != 1000 || row.Price != "10.00" || row.PaidAt != nil {
		t.Fatalf("row status/points/price/paid_at = %d/%d/%q/%v, want 0/1000/10.00/nil",
			row.Status, row.Points, row.Price, row.PaidAt)
	}
	if row.UserID != 7 || row.CreatedAt.IsZero() {
		t.Fatalf("row user_id/created_at = %d/%v, want 7/non-zero", row.UserID, row.CreatedAt)
	}
}

// testGormCollisionRetries pins the uk_code collision contract against the real
// DB: a first candidate that already exists yields ErrCodeCollision inside the
// adapter, the service retries, and the second candidate is persisted.
func testGormCollisionRetries(t *testing.T) {
	db := openOrderTestDB(t)
	seedOrder(t, db, Order{ID: 1, UserID: 1, Status: StatusPending, Code: "PAY20261215120000111111", Price: "10.00", Points: 1000, PayType: "alipay"})

	svc := New(NewGormStore(db), staticConfig(PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}),
		openCatalog("alipay"), nil)
	svc.code = sequenceCodes("PAY20261215120000111111", "PAY20261215120000222222")
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	o, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v, want nil after one collision", err)
	}
	if o.Code == "PAY20261215120000111111" {
		t.Fatalf("code = %q, must differ from the colliding seed code", o.Code)
	}
	if n := countOrders(t, db); n != 2 {
		t.Fatalf("payment_order rows = %d, want 2 (seed + new)", n)
	}
}

// testGormCollisionExhausted500 is the negative example: a generator that only
// ever produces a taken code exhausts MaxCodeRetry and surfaces ErrInternalError
// (500), writing no new row.
func testGormCollisionExhausted500(t *testing.T) {
	db := openOrderTestDB(t)
	seedOrder(t, db, Order{ID: 1, UserID: 1, Status: StatusPending, Code: "PAY20261215120000111111", Price: "10.00", Points: 1000, PayType: "alipay"})

	svc := New(NewGormStore(db), staticConfig(PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}),
		openCatalog("alipay"), nil)
	svc.code = sequenceCodes("PAY20261215120000111111") // always collides
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	_, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if !errors.Is(err, ErrInternalError) {
		t.Fatalf("err = %v, want ErrInternalError after MaxCodeRetry collisions", err)
	}
	if got := Code(err); got != CodeInternalError {
		t.Fatalf("Code(err) = %q, want %q", got, CodeInternalError)
	}
	if got := HTTPStatus(err); got != 500 {
		t.Fatalf("HTTPStatus(err) = %d, want 500", got)
	}
	if n := countOrders(t, db); n != 1 {
		t.Fatalf("payment_order rows = %d, want 1 (no new row on exhaustion)", n)
	}
}

// testGormBelowMinZeroSideEffect is the below-minimum negative example against
// the real DB: amount below config.pay.min → validation_failed (422) and no
// payment_order row written.
func testGormBelowMinZeroSideEffect(t *testing.T) {
	db := openOrderTestDB(t)
	svc := New(NewGormStore(db), staticConfig(PayConfig{Scale: 100, MinCents: 500, Driver: "alipay"}),
		openCatalog("alipay"), nil)
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	_, err := svc.CreateOrder(context.Background(), 7, 400, nil, "", "")
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed", err)
	}
	if got := HTTPStatus(err); got != 422 {
		t.Fatalf("HTTPStatus(err) = %d, want 422", got)
	}
	if n := countOrders(t, db); n != 0 {
		t.Fatalf("payment_order rows = %d, want 0 (below-min must not persist)", n)
	}
}

// ——— ShowOrder (V36803) over the real GormStore ———

// testGormShowOrderOwnVisible is the V36803 positive example: the owner's code
// round-trips code/points/price/pay_type/status with paid_at nil.
func testGormShowOrderOwnVisible(t *testing.T) {
	db := openOrderTestDB(t)
	svc := New(NewGormStore(db), staticConfig(PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}),
		openCatalog("alipay"), nil)
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	created, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v", err)
	}

	got, err := svc.ShowOrder(context.Background(), 7, created.Code)
	if err != nil {
		t.Fatalf("ShowOrder err = %v, want nil", err)
	}
	if got.Code != created.Code || got.Points != 1000 || got.Price != "10.00" ||
		got.Status != StatusPending || got.PayType != "alipay" || got.PaidAt != nil {
		t.Fatalf("ShowOrder = %+v, want code=%q points=1000 price=10.00 status=0 pay_type=alipay paid_at=nil",
			got, created.Code)
	}
}

// testGormShowOrderNotYours404 is the ownership negative example: the same code
// requested by another member is not_found (404) — merged with the missing
// case, and never leaks the row.
func testGormShowOrderNotYours404(t *testing.T) {
	db := openOrderTestDB(t)
	svc := New(NewGormStore(db), staticConfig(PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}),
		openCatalog("alipay"), nil)
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	created, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v", err)
	}

	if _, err := svc.ShowOrder(context.Background(), 8, created.Code); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ShowOrder(other user) err = %v, want ErrNotFound", err)
	}
}

// testGormShowOrderMissing404 is the missing-code negative example: an unknown
// code is not_found (404) with no DB error.
func testGormShowOrderMissing404(t *testing.T) {
	db := openOrderTestDB(t)
	svc := New(NewGormStore(db), staticConfig(PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}),
		openCatalog("alipay"), nil)
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	_, err := svc.ShowOrder(context.Background(), 7, "PAY20261215120000999999")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("ShowOrder(missing) err = %v, want ErrNotFound", err)
	}
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("Code(err) = %q, want %q", got, CodeNotFound)
	}
	if got := HTTPStatus(err); got != 404 {
		t.Fatalf("HTTPStatus(err) = %d, want 404", got)
	}
}

// TestGormStoreFindByCode pins the adapter read path: owner scope merges
// "not found" and "not yours", and the scanned row round-trips.
func TestGormStoreFindByCode(t *testing.T) {
	db := openOrderTestDB(t)
	seedOrder(t, db, Order{ID: 1, UserID: 7, Status: StatusPending, Code: "PAY1", Price: "10.00", Points: 1000, PayType: "alipay"})

	store := NewGormStore(db)

	got, found, err := store.FindByCode(context.Background(), "PAY1", 7)
	if err != nil || !found {
		t.Fatalf("FindByCode(owner) = found=%v err=%v, want found", found, err)
	}
	if got.Code != "PAY1" || got.UserID != 7 || got.Points != 1000 || got.Status != StatusPending {
		t.Fatalf("FindByCode(owner) = %+v, want code=PAY1 user=7 points=1000 status=0", got)
	}

	if _, found, err := store.FindByCode(context.Background(), "PAY1", 8); err != nil || found {
		t.Fatalf("FindByCode(other user) = found=%v err=%v, want not found", found, err)
	}
	if _, found, err := store.FindByCode(context.Background(), "NOPE", 7); err != nil || found {
		t.Fatalf("FindByCode(missing) = found=%v err=%v, want not found", found, err)
	}
}
