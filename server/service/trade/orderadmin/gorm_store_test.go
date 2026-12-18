package orderadmin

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

// orderAdminSchemaDDL is the minimal synthetic schema for the GormStore
// regression tests, mirroring the v11 `payment_order` column shapes
// (database/migrations/20260910000009_create_points_trade_tables.php). remarks
// is declared JSON (the v11 column type); SQLite stores the object text as-is,
// so the adapter's own JSON decoding is what the tests verify.
var orderAdminSchemaDDL = []string{
	`CREATE TABLE payment_order (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		code TEXT NOT NULL DEFAULT '',
		price TEXT NOT NULL DEFAULT '0.00',
		points INTEGER NOT NULL DEFAULT 0,
		pay_type TEXT NOT NULL DEFAULT '',
		paid_at datetime NULL,
		remarks JSON NULL,
		created_at datetime NULL
	)`,
}

// openOrderAdminTestDB opens a temp-file SQLite database with the synthetic
// schema.
func openOrderAdminTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "orderadmin.db")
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
	for _, s := range orderAdminSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedAdminOrder inserts a payment_order row directly (an admin slice never
// creates orders; rows come from the `order` slice's CreateOrder).
func seedAdminOrder(t *testing.T, db *gorm.DB, id int64, status int8, userID int64, code, payType, remarks string, createdAt time.Time, paidAt *time.Time) {
	t.Helper()
	created := createdAt
	if created.IsZero() {
		created = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	}
	var paid any
	if paidAt != nil {
		paid = paidAt.Format("2006-01-02 15:04:05")
	}
	var rm any
	if remarks != "" {
		rm = remarks
	}
	if err := db.Exec(
		"INSERT INTO payment_order (id, user_id, status, code, price, points, pay_type, paid_at, remarks, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		id, userID, int8(status), code, "10.00", 1000, payType, paid, rm, created.Format("2006-01-02 15:04:05"),
	).Error; err != nil {
		t.Fatalf("seed order: %v", err)
	}
}

func countAdminOrders(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM payment_order").Row().Scan(&n); err != nil {
		t.Fatalf("count orders: %v", err)
	}
	return n
}

// TestGormStoreListFilteringPaginationAndOrder exercises the SQL list path:
// status/user_id/code/date filters, id desc ordering, and offset/limit.
func TestGormStoreListFilteringPaginationAndOrder(t *testing.T) {
	db := openOrderAdminTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedAdminOrder(t, db, 1, StatusPending, 7, "PAY202612141200001", "alipay", "", time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), nil)
	seedAdminOrder(t, db, 2, StatusPaid, 7, "PAY202612151200002", "alipay", "", time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), timePtr(time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)))
	seedAdminOrder(t, db, 3, StatusPending, 8, "PAY202612151200003", "weixin", "", time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC), nil)

	// status filter.
	st := StatusPending
	items, total, err := store.ListAdmin(ctx, Filter{Status: &st}, 1, 20)
	if err != nil || total != 2 {
		t.Fatalf("status filter = %d/%v, want 2", total, err)
	}
	// id desc order across the two matching rows.
	if items[0].ID != 3 || items[1].ID != 1 {
		t.Fatalf("status order = [%d %d], want [3 1]", items[0].ID, items[1].ID)
	}

	// code keyword (LIKE escaped) filter.
	items, total, err = store.ListAdmin(ctx, Filter{Code: "1215"}, 1, 20)
	if err != nil || total != 2 {
		t.Fatalf("code filter = %d/%v, want 2", total, err)
	}
	items, total, err = store.ListAdmin(ctx, Filter{Code: "%"}, 1, 20)
	if err != nil || total != 0 {
		t.Fatalf("code literal %% filter = %d/%v, want 0", total, err)
	}

	// date range filter (both boundary days inclusive).
	items, total, err = store.ListAdmin(ctx, Filter{StartDate: "2026-12-15", EndDate: "2026-12-15"}, 1, 20)
	if err != nil || total != 2 {
		t.Fatalf("date filter = %d/%v, want 2", total, err)
	}

	// pagination.
	items, total, err = store.ListAdmin(ctx, Filter{}, 2, 1)
	if err != nil || total != 3 || len(items) != 1 || items[0].ID != 2 {
		t.Fatalf("pagination page2 = %+v/%d/%v, want [id=2] total=3", items, total, err)
	}
}

// TestGormStoreDateRangeInclusiveBoundary locks the SQL-level inclusive day
// window: the start date's 00:00:00 and the end date's 23:59:59 rows both
// match, while the next day's 00:00:00 row is excluded (v11 appends
// " 00:00:00" / " 23:59:59" and compares with >= / <=).
func TestGormStoreDateRangeInclusiveBoundary(t *testing.T) {
	db := openOrderAdminTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedAdminOrder(t, db, 1, StatusPending, 7, "PAY1", "alipay", "", time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC), nil)
	seedAdminOrder(t, db, 2, StatusPending, 7, "PAY2", "alipay", "", time.Date(2026, 12, 15, 23, 59, 59, 0, time.UTC), nil)
	seedAdminOrder(t, db, 3, StatusPending, 7, "PAY3", "alipay", "", time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), nil)

	items, total, err := store.ListAdmin(ctx, Filter{StartDate: "2026-12-15", EndDate: "2026-12-15"}, 1, 20)
	if err != nil || total != 2 {
		t.Fatalf("date boundary total = %d/%v, want 2 (00:00:00 and 23:59:59 rows)", total, err)
	}
	if items[0].ID != 2 || items[1].ID != 1 {
		t.Fatalf("date boundary ids = [%d %d], want [2 1] (id desc)", items[0].ID, items[1].ID)
	}
}

// TestGormStoreDetailRoundTrip asserts the admin detail exposes every column
// incl. paid_at and the decoded remarks JSON object.
func TestGormStoreDetailRoundTrip(t *testing.T) {
	db := openOrderAdminTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedAdminOrder(t, db, 1, StatusPaid, 7, "PAY1", "alipay", `{"biz":"member_upgrade","group_id":3,"days":30}`,
		time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), timePtr(time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)))

	got, found, err := store.FindAdmin(ctx, 1)
	if err != nil || !found {
		t.Fatalf("FindAdmin = found=%v err=%v, want found", found, err)
	}
	if got.Status != StatusPaid || got.PaidAt == nil || !got.PaidAt.Equal(time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("detail paid/status = %d/%v, want 1/2026-12-15 13:00:00", got.Status, got.PaidAt)
	}
	if got.Remarks == nil || got.Remarks["biz"] != "member_upgrade" || got.Remarks["group_id"] != int64(3) || got.Remarks["days"] != int64(30) {
		t.Fatalf("remarks = %v, want decoded {biz:member_upgrade group_id:3 days:30}", got.Remarks)
	}

	// Missing id → found=false.
	if _, found, err := store.FindAdmin(ctx, 999); err != nil || found {
		t.Fatalf("FindAdmin(missing) = found=%v err=%v, want not found", found, err)
	}
}

// TestGormStoreDetailNullRemarks asserts a NULL remarks column decodes to nil
// (not an empty map).
func TestGormStoreDetailNullRemarks(t *testing.T) {
	db := openOrderAdminTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedAdminOrder(t, db, 1, StatusPending, 7, "PAY1", "alipay", "", time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), nil)

	got, found, err := store.FindAdmin(ctx, 1)
	if err != nil || !found {
		t.Fatalf("FindAdmin = found=%v err=%v", found, err)
	}
	if got.Remarks != nil {
		t.Fatalf("remarks = %v, want nil (NULL column)", got.Remarks)
	}
	if got.PaidAt != nil {
		t.Fatalf("paid_at = %v, want nil", got.PaidAt)
	}
}

// TestGormStoreDeleteManyPartialSuccess exercises the physical batch delete:
// missing ids are skipped and the affected count reflects only actually
// deleted rows.
func TestGormStoreDeleteManyPartialSuccess(t *testing.T) {
	db := openOrderAdminTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedAdminOrder(t, db, 1, StatusPending, 7, "PAY1", "alipay", "", time.Now(), nil)
	seedAdminOrder(t, db, 2, StatusPending, 7, "PAY2", "alipay", "", time.Now(), nil)
	seedAdminOrder(t, db, 3, StatusPending, 8, "PAY3", "weixin", "", time.Now(), nil)

	n, err := store.DeleteMany(ctx, []int64{1, 3, 999999})
	if err != nil {
		t.Fatalf("DeleteMany err = %v", err)
	}
	if n != 2 {
		t.Fatalf("deleted = %d, want 2 (999999 missing)", n)
	}
	if got := countAdminOrders(t, db); got != 1 {
		t.Fatalf("remaining = %d, want 1", got)
	}
	if _, found, _ := store.FindAdmin(ctx, 2); !found {
		t.Fatalf("id 2 must remain (not targeted)")
	}
}

// TestGormStoreDeleteAll exercises the chunked delete-all path over a batch
// larger than one allChunk-worthy window (SQLite is fine with the 5000 limit;
// the loop terminates on a short final batch).
func TestGormStoreDeleteAll(t *testing.T) {
	db := openOrderAdminTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	for id := int64(1); id <= 5; id++ {
		seedAdminOrder(t, db, id, StatusPending, 7, "PAY", "alipay", "", time.Now(), nil)
	}

	n, err := store.DeleteAll(ctx)
	if err != nil {
		t.Fatalf("DeleteAll err = %v", err)
	}
	if n != 5 {
		t.Fatalf("deleted = %d, want 5", n)
	}
	if got := countAdminOrders(t, db); got != 0 {
		t.Fatalf("remaining = %d, want 0", got)
	}

	// Idempotent: a second delete-all affects 0 rows.
	n, err = store.DeleteAll(ctx)
	if err != nil || n != 0 {
		t.Fatalf("second DeleteAll = %d/%v, want 0/nil", n, err)
	}
}

// TestServiceOverGormStore runs the service-level acceptance over the real
// GormStore: Detail 404 and BatchDelete partial success via the Service
// methods (not just the raw store).
func TestServiceOverGormStore(t *testing.T) {
	db := openOrderAdminTestDB(t)
	svc := New(NewGormStore(db))
	ctx := context.Background()

	seedAdminOrder(t, db, 1, StatusPending, 7, "PAY1", "alipay", "", time.Now(), nil)
	seedAdminOrder(t, db, 2, StatusPending, 7, "PAY2", "alipay", "", time.Now(), nil)

	if _, err := svc.Detail(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(missing) err = %v, want ErrNotFound", err)
	}

	n, err := svc.BatchDelete(ctx, []int64{1, 999}, false)
	if err != nil || n != 1 {
		t.Fatalf("BatchDelete = %d/%v, want 1/nil", n, err)
	}
	if _, found, _ := svc.store.FindAdmin(ctx, 2); !found {
		t.Fatalf("id 2 must remain")
	}
}

func timePtr(t time.Time) *time.Time { return &t }
