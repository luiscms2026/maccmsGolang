package t45

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/seckill"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixture wires the real seckill.Service to the GORM adapter over an isolated
// temp-file SQLite database whose `seckill` / `seckill_user` tables mirror the
// v11 column shapes and the three-column unique key uk_seckill_user.
type fixture struct {
	db  *gorm.DB
	svc *seckill.Service
	// store is the adapter under test; tests can drive Reserve directly to
	// bypass the service's quick-fail pre-check and observe transaction
	// rollback semantics.
	store seckill.Store
}

// newFixture opens a temp-file SQLite database and creates only the two tables
// this slice touches, with the v11 unique constraints. `_txlock=immediate`
// acquires the write lock at BEGIN (the closest SQLite analogue to the InnoDB
// row lock v11's sold=sold+1 conditional update holds) and busy_timeout makes
// contenders wait instead of failing. All data is synthetic and lives in
// t.TempDir().
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "seckill.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		TranslateError: true,
		Logger:         logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)

	stmts := []string{
		// seckill: the purchase slice reads id/status/start_at/end_at/
		// total/sold/per_user/price_points and carries the target_* columns
		// for cross-domain wiring (20260910000009_create_points_trade_tables.php:172).
		`CREATE TABLE seckill (
			id INTEGER PRIMARY KEY,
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
		`CREATE INDEX idx_status_time ON seckill (status, start_at, end_at)`,
		// seckill_user: the three-column unique key uk_seckill_user(seckill_id,
		// user_id, seq) is the per-user limit backbone (seq added by
		// 20260918000301_add_seq_to_coupon_seckill_user.php).
		`CREATE TABLE seckill_user (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			seckill_id INTEGER NOT NULL DEFAULT 0,
			user_id INTEGER NOT NULL DEFAULT 0,
			seq INTEGER NOT NULL DEFAULT 1,
			order_code TEXT NOT NULL DEFAULT '',
			created_at DATETIME NULL,
			UNIQUE (seckill_id, user_id, seq)
		)`,
		`CREATE INDEX idx_order_code ON seckill_user (order_code)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	store := NewStore(db)
	return &fixture{db: db, store: store, svc: seckill.New(store)}
}

// seedSeckill inserts one synthetic seckill activity. start_at/end_at are
// passed through (nil → NULL → unbounded window, which keeps the service's
// Active check independent of the wall clock).
func (f *fixture) seedSeckill(t *testing.T, id, total, sold, perUser, pricePoints int64, status int8, startAt, endAt *time.Time) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO seckill (id, total, sold, per_user, price_points, status, start_at, end_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, total, sold, perUser, pricePoints, status, startAt, endAt,
	).Error; err != nil {
		t.Fatalf("seed seckill %d: %v", id, err)
	}
}

// seedPurchase inserts one seckill_user row directly, simulating a purchase
// already committed (the shape insertSeckillUserWithSeq produces).
func (f *fixture) seedPurchase(t *testing.T, seckillID, userID, seq int64, orderCode string) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO seckill_user (seckill_id, user_id, seq, order_code, created_at) VALUES (?, ?, ?, ?, ?)`,
		seckillID, userID, seq, orderCode, time.Now(),
	).Error; err != nil {
		t.Fatalf("seed seckill_user (%d,%d,%d): %v", seckillID, userID, seq, err)
	}
}

// soldInDB reads sold straight from the table, bypassing the adapter, to prove
// the conditional update actually persisted.
func (f *fixture) soldInDB(t *testing.T, id int64) int64 {
	t.Helper()
	var sold int64
	if err := f.db.Raw(`SELECT sold FROM seckill WHERE id = ?`, id).Scan(&sold).Error; err != nil {
		t.Fatalf("read sold for seckill %d: %v", id, err)
	}
	return sold
}

// userSeqsInDB returns the committed (seq, order_code) pairs for one user's
// purchases on an activity, ordered by seq, straight from the table.
func (f *fixture) userSeqsInDB(t *testing.T, seckillID, userID int64) [][2]string {
	t.Helper()
	type row struct {
		Seq       int64  `gorm:"column:seq"`
		OrderCode string `gorm:"column:order_code"`
	}
	var rows []row
	if err := f.db.Raw(
		`SELECT seq, order_code FROM seckill_user WHERE seckill_id = ? AND user_id = ? ORDER BY seq`,
		seckillID, userID,
	).Scan(&rows).Error; err != nil {
		t.Fatalf("read seckill_user for (%d,%d): %v", seckillID, userID, err)
	}
	out := make([][2]string, len(rows))
	for i, r := range rows {
		out[i] = [2]string{strconv.FormatInt(r.Seq, 10), r.OrderCode}
	}
	return out
}

// TestD18 is the D18 domain entry for the seckill integration slice. It
// verifies the two anti-oversell layers against the real SQL adapter:
// conditional stock decrement (sold<total) and the three-column per-user
// seq unique key, including transaction rollback and concurrency.
func TestD18(t *testing.T) {
	t.Run("seckill_stock_and_per_user_seq", func(t *testing.T) {
		t.Run("purchase_success_persists", testPurchaseSuccessPersists)
		t.Run("per_user_multi_purchase_distinct_seq", testPerUserMultiPurchaseDistinctSeq)
		t.Run("stock_sold_out", testStockSoldOut)
		t.Run("concurrent_anti_oversell", testConcurrentAntiOversell)
		t.Run("concurrent_per_user_limit", testConcurrentPerUserLimit)
		t.Run("reserve_rolls_back_on_seq_exhaustion", testReserveRollsBackOnSeqExhaustion)
	})
}

// testPurchaseSuccessPersists drives the real service over the GORM adapter and
// proves the conditional update and the seckill_user row actually landed in the
// database (not just in memory).
func testPurchaseSuccessPersists(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSeckill(t, 1, 10, 3, 1, 500, 1, nil, nil)

	p, err := f.svc.Purchase(ctx, 42, 1, "S-42")
	if err != nil {
		t.Fatalf("Purchase: %v", err)
	}
	if p.Seq != 1 || p.Key != "seckill:1:42:1" || p.PricePoints != 500 {
		t.Fatalf("Purchase = %+v, want seq=1 key=seckill:1:42:1 price=500", p)
	}
	if got := f.soldInDB(t, 1); got != 4 {
		t.Fatalf("sold in DB = %d, want 4", got)
	}
	if got := f.userSeqsInDB(t, 1, 42); len(got) != 1 || got[0] != [2]string{"1", "S-42"} {
		t.Fatalf("seckill_user rows = %v, want [(1, S-42)]", got)
	}
}

// testPerUserMultiPurchaseDistinctSeq verifies per_user>1: the same user makes
// per_user legal purchases with atomically allocated, distinct seq values, and
// the (per_user+1)-th is rejected with seckill_limit_exceeded while sold only
// advances by per_user.
func testPerUserMultiPurchaseDistinctSeq(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSeckill(t, 1, 10, 0, 3, 100, 1, nil, nil)

	keys := map[string]bool{}
	for i := 1; i <= 3; i++ {
		p, err := f.svc.Purchase(ctx, 7, 1, "S-"+strconv.FormatInt(int64(i), 10))
		if err != nil {
			t.Fatalf("Purchase #%d: %v", i, err)
		}
		if p.Seq != i {
			t.Fatalf("Purchase #%d seq = %d, want %d", i, p.Seq, i)
		}
		if keys[p.Key] {
			t.Fatalf("idempotency key collision at %q", p.Key)
		}
		keys[p.Key] = true
	}

	if _, err := f.svc.Purchase(ctx, 7, 1, "S-4"); !errors.Is(err, seckill.ErrSeckillLimitExceeded) {
		t.Fatalf("4th Purchase err = %v, want ErrSeckillLimitExceeded", err)
	}
	if got := f.soldInDB(t, 1); got != 3 {
		t.Fatalf("sold in DB = %d, want 3", got)
	}
	if got := f.userSeqsInDB(t, 1, 7); len(got) != 3 {
		t.Fatalf("seckill_user rows = %v, want 3 rows", got)
	}
}

// testStockSoldOut verifies layer 1 against the real conditional update: once
// sold==total, the next purchase is rejected with seckill_sold_out and sold is
// unchanged.
func testStockSoldOut(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSeckill(t, 1, 1, 0, 1, 100, 1, nil, nil)

	if _, err := f.svc.Purchase(ctx, 1, 1, "S-1"); err != nil {
		t.Fatalf("first Purchase: %v", err)
	}
	if _, err := f.svc.Purchase(ctx, 2, 1, "S-2"); !errors.Is(err, seckill.ErrSeckillSoldOut) {
		t.Fatalf("second Purchase err = %v, want ErrSeckillSoldOut", err)
	}
	if got := f.soldInDB(t, 1); got != 1 {
		t.Fatalf("sold in DB = %d, want 1 (unchanged)", got)
	}
}

// testConcurrentAntiOversell verifies the conditional update is the real
// concurrency guard: total=1 with N distinct users racing, exactly one wins,
// the rest get seckill_sold_out, and sold ends at 1 (never negative).
func testConcurrentAntiOversell(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSeckill(t, 1, 1, 0, 1, 100, 1, nil, nil)

	const users = 8
	results := make([]error, users)
	var wg sync.WaitGroup
	for i := 0; i < users; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = f.svc.Purchase(ctx, int64(i+1), 1, "S-"+strconv.FormatInt(int64(i+1), 10))
		}(i)
	}
	wg.Wait()

	success := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, seckill.ErrSeckillSoldOut):
			// expected loser
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("success count = %d, want 1 (results: %v)", success, results)
	}
	if got := f.soldInDB(t, 1); got != 1 {
		t.Fatalf("sold in DB = %d, want 1", got)
	}
}

// testConcurrentPerUserLimit verifies layer 2 under concurrency and the
// transaction rollback: the same user fires two concurrent purchases against
// per_user=1; exactly one wins, the other gets seckill_limit_exceeded, and the
// loser's tentative stock increment is rolled back so sold ends at 1.
func testConcurrentPerUserLimit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSeckill(t, 1, 10, 0, 1, 100, 1, nil, nil)

	const attempts = 2
	results := make([]error, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = f.svc.Purchase(ctx, 1, 1, "S-"+strconv.FormatInt(int64(i+1), 10))
		}(i)
	}
	wg.Wait()

	success := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, seckill.ErrSeckillLimitExceeded):
			// expected loser
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("success count = %d, want 1 (results: %v)", success, results)
	}
	if got := f.soldInDB(t, 1); got != 1 {
		t.Fatalf("sold in DB = %d, want 1 (loser's increment rolled back)", got)
	}
	if got := f.userSeqsInDB(t, 1, 1); len(got) != 1 {
		t.Fatalf("seckill_user rows = %v, want exactly 1", got)
	}
}

// testReserveRollsBackOnSeqExhaustion drives the adapter's Reserve directly,
// bypassing the service's quick-fail pre-check, to prove the two layers share
// one transaction: a seq allocation that exhausts per_user rolls the stock
// increment back so no sold-but-not-issued state persists.
func testReserveRollsBackOnSeqExhaustion(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSeckill(t, 1, 10, 0, 1, 100, 1, nil, nil)
	// Simulate a stale quick-fail read: a committed row already occupies the
	// user's only slot, but the caller still reaches Reserve.
	f.seedPurchase(t, 1, 9, 1, "S-stale")

	if _, err := f.store.Reserve(ctx, 1, 9, 1, "S-new"); !errors.Is(err, seckill.ErrSeckillLimitExceeded) {
		t.Fatalf("Reserve err = %v, want ErrSeckillLimitExceeded", err)
	}
	if got := f.soldInDB(t, 1); got != 0 {
		t.Fatalf("sold in DB = %d, want 0 (stock increment rolled back)", got)
	}
	if got := f.userSeqsInDB(t, 1, 9); len(got) != 1 || got[0] != [2]string{"1", "S-stale"} {
		t.Fatalf("seckill_user rows = %v, want only the pre-existing row", got)
	}
}
