package ledger

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 `user` and `points_log` shapes (columns `points` for the
// signed delta and `remarks` for the remark, `uk_idempotency_key` unique index).
var schemaDDL = []string{
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		points INTEGER NOT NULL DEFAULT 0,
		points_froze INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE points_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		peer_uid INTEGER NOT NULL DEFAULT 0,
		type INTEGER NOT NULL DEFAULT 1,
		points INTEGER NOT NULL DEFAULT 0,
		biz_type TEXT NOT NULL DEFAULT '',
		biz_id TEXT NOT NULL DEFAULT '',
		idempotency_key TEXT,
		remarks TEXT NOT NULL DEFAULT '',
		balance_after INTEGER NOT NULL DEFAULT 0,
		created_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_idempotency_key ON points_log (idempotency_key)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN (the closest SQLite
// analogue to MySQL row-level FOR UPDATE) and busy_timeout makes concurrent
// transactions wait instead of failing, so the concurrent replay test genuinely
// overlaps its unique-index conflict.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ledger.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedUser(t *testing.T, db *gorm.DB, id, points, frozen int64) {
	t.Helper()
	if err := db.Exec("INSERT INTO user (id, points, points_froze) VALUES (?, ?, ?)", id, points, frozen).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

func userPoints(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var pts int64
	if err := db.Raw("SELECT points FROM user WHERE id = ?", id).Row().Scan(&pts); err != nil {
		t.Fatalf("userPoints(%d): %v", id, err)
	}
	return pts
}

func userFrozen(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var f int64
	if err := db.Raw("SELECT points_froze FROM user WHERE id = ?", id).Row().Scan(&f); err != nil {
		t.Fatalf("userFrozen(%d): %v", id, err)
	}
	return f
}

func countPointsLog(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM points_log").Row().Scan(&n); err != nil {
		t.Fatalf("count points_log: %v", err)
	}
	return n
}

// ——— 回归测试 ———

// TestGormStoreCreditAndReplay pins the GORM adapter's unique-index replay:
// a credit writes one row and the correct balance_after; the same key replays
// the committed row without re-applying the delta.
func TestGormStoreCreditAndReplay(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 0, 0)
	svc := New(NewGormStore(db), nil, nil)

	first, err := svc.Record(ctx, 1, BizSignIn, "sign:2026-12-17", 5, "", "签到")
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if first.IdempotentReplay || first.Delta != 5 || first.BalanceAfter != 5 {
		t.Fatalf("first = %+v, want delta=5 balance_after=5 replay=false", first)
	}
	if got := userPoints(t, db, 1); got != 5 {
		t.Fatalf("balance = %d, want 5", got)
	}

	second, err := svc.Record(ctx, 1, BizSignIn, "sign:2026-12-17", 5, "", "签到")
	if err != nil {
		t.Fatalf("replay Record: %v", err)
	}
	if !second.IdempotentReplay || second.ID != first.ID || second.BalanceAfter != 5 {
		t.Fatalf("replay = %+v, want same id / balance 5 / replay=true", second)
	}
	if got := userPoints(t, db, 1); got != 5 {
		t.Fatalf("balance after replay = %d, want 5 (no double credit)", got)
	}
	if n := countPointsLog(t, db); n != 1 {
		t.Fatalf("points_log rows = %d, want 1", n)
	}
}

// TestGormStoreDeductionAntiOverdraft pins the conditional update: a deduction
// beyond balance matches 0 rows and leaves points and the ledger untouched,
// distinguishing insufficient balance from a missing account.
func TestGormStoreDeductionAntiOverdraft(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 2, 3, 0)
	svc := New(NewGormStore(db), nil, nil)

	if _, err := svc.Record(ctx, 2, BizContentUnlock, "u:1", -5, "", ""); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("err = %v, want ErrInsufficientBalance", err)
	}
	if got := userPoints(t, db, 2); got != 3 {
		t.Fatalf("balance = %d, want unchanged 3", got)
	}
	if n := countPointsLog(t, db); n != 0 {
		t.Fatalf("points_log rows = %d, want 0", n)
	}

	if _, err := svc.Record(ctx, 999, BizContentUnlock, "u:2", -5, "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing-account err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Record(ctx, 999, BizRecharge, "r:1", 5, "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing-account credit err = %v, want ErrNotFound", err)
	}
}

// TestGormStoreFreezeUnfreezeSettleConservation pins the two-column
// conservation over the real tables: freeze/unfreeze move value without a row;
// settleFrozen spends frozen and writes one negative row.
func TestGormStoreFreezeUnfreezeSettleConservation(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 3, 100, 0)
	svc := New(NewGormStore(db), nil, nil)

	if err := svc.Freeze(ctx, 3, 50); err != nil {
		t.Fatalf("Freeze: %v", err)
	}
	if p, f := userPoints(t, db, 3), userFrozen(t, db, 3); p != 50 || f != 50 {
		t.Fatalf("after freeze points/frozen = %d/%d, want 50/50", p, f)
	}
	if n := countPointsLog(t, db); n != 0 {
		t.Fatalf("freeze must not write a row, got %d", n)
	}

	if err := svc.Unfreeze(ctx, 3, 50); err != nil {
		t.Fatalf("Unfreeze: %v", err)
	}
	if p, f := userPoints(t, db, 3), userFrozen(t, db, 3); p != 100 || f != 0 {
		t.Fatalf("after unfreeze points/frozen = %d/%d, want 100/0", p, f)
	}

	if err := svc.Freeze(ctx, 3, 50); err != nil {
		t.Fatalf("second Freeze: %v", err)
	}
	e, err := svc.SettleFrozen(ctx, 3, BizCashWithdraw, "cash:1", 50, "1", "提现")
	if err != nil {
		t.Fatalf("SettleFrozen: %v", err)
	}
	if e.Delta != -50 || e.BalanceAfter != 50 {
		t.Fatalf("settle = %+v, want delta=-50 balance_after=50", e)
	}
	if p, f := userPoints(t, db, 3), userFrozen(t, db, 3); p != 50 || f != 0 {
		t.Fatalf("after settle points/frozen = %d/%d, want 50/0", p, f)
	}
	if n := countPointsLog(t, db); n != 1 {
		t.Fatalf("settle must write exactly one row, got %d", n)
	}
}

// TestGormStoreFreezeFailureBranches pins the GORM adapter's freeze
// conditional-update failure branches against the real table: an over-balance
// freeze maps to ErrInsufficientBalance (account exists, 0-row conditional
// update) and a missing account to ErrNotFound, both leaving the two columns
// untouched. This is the SQL-level counterpart of the MemoryStore-only
// TestFreezeInsufficientAndValidation.
func TestGormStoreFreezeFailureBranches(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 12, 30, 0)
	svc := New(NewGormStore(db), nil, nil)

	if err := svc.Freeze(ctx, 12, 50); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("freeze over balance err = %v, want ErrInsufficientBalance", err)
	}
	if p, f := userPoints(t, db, 12), userFrozen(t, db, 12); p != 30 || f != 0 {
		t.Fatalf("failed freeze moved columns: points/frozen = %d/%d, want 30/0", p, f)
	}

	if err := svc.Freeze(ctx, 999, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("freeze missing account err = %v, want ErrNotFound", err)
	}
}

// TestGormStoreUnfreezeAndSettleMismatch pins the G7 failure injection at the
// SQL level: an unfreeze/settle whose conditional update matches 0 rows (frozen
// below amount) returns ErrInternal and rolls back, leaving both columns and
// the ledger untouched. This is the GORM counterpart of the MemoryStore-only
// TestUnfreezeMismatch / TestSettleFrozenValidationAndMismatch.
func TestGormStoreUnfreezeAndSettleMismatch(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 13, 100, 10)
	svc := New(NewGormStore(db), nil, nil)

	if err := svc.Unfreeze(ctx, 13, 50); !errors.Is(err, ErrInternal) {
		t.Fatalf("unfreeze over-frozen err = %v, want ErrInternal", err)
	}
	if p, f := userPoints(t, db, 13), userFrozen(t, db, 13); p != 100 || f != 10 {
		t.Fatalf("failed unfreeze moved columns: points/frozen = %d/%d, want 100/10", p, f)
	}

	if _, err := svc.SettleFrozen(ctx, 13, BizCashWithdraw, "cash:13", 50, "13", ""); !errors.Is(err, ErrInternal) {
		t.Fatalf("settle over-frozen err = %v, want ErrInternal", err)
	}
	if f := userFrozen(t, db, 13); f != 10 {
		t.Fatalf("failed settle changed frozen = %d, want 10", f)
	}
	if n := countPointsLog(t, db); n != 0 {
		t.Fatalf("failed settle wrote a row, got %d", n)
	}
}

// TestGormStoreSettleReplay pins settleFrozen idempotency: a repeated settle
// returns the committed row and never double-spends the frozen balance.
func TestGormStoreSettleReplay(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 7, 100, 0)
	svc := New(NewGormStore(db), nil, nil)

	if err := svc.Freeze(ctx, 7, 50); err != nil {
		t.Fatalf("Freeze: %v", err)
	}
	first, err := svc.SettleFrozen(ctx, 7, BizCashWithdraw, "cash:7", 50, "7", "")
	if err != nil {
		t.Fatalf("SettleFrozen: %v", err)
	}
	second, err := svc.SettleFrozen(ctx, 7, BizCashWithdraw, "cash:7", 50, "7", "")
	if err != nil {
		t.Fatalf("replay SettleFrozen: %v", err)
	}
	if !second.IdempotentReplay || second.ID != first.ID {
		t.Fatalf("replay settle = %+v, want same row replay=true", second)
	}
	if f := userFrozen(t, db, 7); f != 0 {
		t.Fatalf("frozen = %d, want 0 (no double settle)", f)
	}
	if n := countPointsLog(t, db); n != 1 {
		t.Fatalf("points_log rows = %d, want 1", n)
	}
}

// TestGormStoreNoteZeroDelta pins the zero-delta note row: balance untouched,
// balance_after is the snapshot, and the note replays idempotently.
func TestGormStoreNoteZeroDelta(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 11, 10, 0)
	svc := New(NewGormStore(db), nil, nil)

	e, err := svc.RecordNote(ctx, 11, BizSeckillReward, "sk:1", "秒杀到账说明", "1")
	if err != nil {
		t.Fatalf("RecordNote: %v", err)
	}
	if e.Delta != 0 || e.BalanceAfter != 10 || e.IdempotentReplay {
		t.Fatalf("note = %+v, want delta=0 balance_after=10 replay=false", e)
	}
	if got := userPoints(t, db, 11); got != 10 {
		t.Fatalf("note must not change balance: %d", got)
	}

	re, err := svc.RecordNote(ctx, 11, BizSeckillReward, "sk:1", "秒杀到账说明", "1")
	if err != nil || !re.IdempotentReplay || re.ID != e.ID {
		t.Fatalf("note replay = %+v (err=%v), want same row replay=true", re, err)
	}
	if _, err := svc.RecordNote(ctx, 999, BizSeckillReward, "sk:2", "x", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing-account note err = %v, want ErrNotFound", err)
	}
}

// TestGormStoreConflictRollsBackTentativePoints is the deterministic fault
// path from v11's DuplicateException branch: the conditional update and the
// insert run in one transaction, and when the insert hits the unique
// idempotency-key index the whole transaction — including the tentative points
// change — rolls back, leaving the committed winner row and the original
// balance.
func TestGormStoreConflictRollsBackTentativePoints(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)
	seedUser(t, db, 1, 100, 0)

	key := BuildIdempotencyKey(BizSignIn, 1, "day:1")
	if err := db.Exec(
		"INSERT INTO points_log (user_id, peer_uid, points, biz_type, biz_id, idempotency_key, remarks, balance_after, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		1, 0, 5, BizSignIn, "", key, "签到", 105, "2026-12-18 00:00:00",
	).Error; err != nil {
		t.Fatalf("seed winner row: %v", err)
	}

	// Re-run the atomic write for the same key, bypassing the optimistic
	// early check, so the insert deterministically hits the unique index.
	op := DeltaOp{UID: 1, BizType: BizSignIn, IdempotencyKey: key, Delta: 5}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, err := store.applyDeltaOn(ctx, tx, op)
		return err
	})
	if !isUniqueViolation(err) {
		t.Fatalf("err = %v, want unique-index violation", err)
	}
	if got := userPoints(t, db, 1); got != 100 {
		t.Fatalf("points = %d, want 100 (tentative +5 rolled back)", got)
	}
	if n := countPointsLog(t, db); n != 1 {
		t.Fatalf("points_log rows = %d, want 1 (winner row only)", n)
	}
}

// barrier releases only after n goroutines arrive, so two concurrent Records
// both pass the optimistic early check before either inserts — exercising the
// unique-index conflict path rather than the pre-check short-circuit.
type barrier struct {
	mu      sync.Mutex
	n       int
	count   int
	release chan struct{}
	once    sync.Once
}

func newBarrier(n int) *barrier {
	return &barrier{n: n, release: make(chan struct{})}
}

func (b *barrier) arrive() {
	b.mu.Lock()
	b.count++
	if b.count == b.n {
		b.once.Do(func() { close(b.release) })
	}
	b.mu.Unlock()
	<-b.release
}

// gatedStore wraps a Store and gates ApplyDelta behind the barrier.
type gatedStore struct {
	Store
	gate *barrier
}

func (s *gatedStore) ApplyDelta(ctx context.Context, op DeltaOp) (Result, error) {
	s.gate.arrive()
	return s.Store.ApplyDelta(ctx, op)
}

// TestGormStoreConcurrentReplaySingleWrite drives two goroutines through the
// real SQLite unique-index conflict: exactly one fresh write and one replay,
// one ledger row, balance credited once.
func TestGormStoreConcurrentReplaySingleWrite(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 0, 0)
	svc := New(&gatedStore{Store: NewGormStore(db), gate: newBarrier(2)}, nil, nil)

	var wg sync.WaitGroup
	results := make([]*Entry, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = svc.Record(ctx, 1, BizSignIn, "sign:par", 5, "", "")
		}(i)
	}
	wg.Wait()

	fresh, replay := 0, 0
	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("Record[%d] error = %v", i, errs[i])
		}
		if results[i].IdempotentReplay {
			replay++
		} else {
			fresh++
		}
	}
	if fresh != 1 || replay != 1 {
		t.Fatalf("concurrent record: fresh=%d replay=%d, want 1/1", fresh, replay)
	}
	if n := countPointsLog(t, db); n != 1 {
		t.Fatalf("points_log rows = %d, want 1", n)
	}
	if got := userPoints(t, db, 1); got != 5 {
		t.Fatalf("balance = %d, want 5 (credited once)", got)
	}
}

// insertLedgerRow writes one points_log row directly with an explicit
// created_at literal and a caller-supplied unique idempotency key, for the
// ListEntries read-path tests.
func insertLedgerRow(t *testing.T, db *gorm.DB, uid int64, bizType, key, createdAt string) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO points_log (user_id, peer_uid, points, biz_type, biz_id, idempotency_key, remarks, balance_after, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		uid, 0, 5, bizType, "", key, "", 5, createdAt,
	).Error; err != nil {
		t.Fatalf("insert ledger row (%s): %v", createdAt, err)
	}
}

// TestGormStoreListEntriesScopesByUser locks the SQL-level user_id scoping: a
// List for uid 1 never surfaces uid 2's rows.
func TestGormStoreListEntriesScopesByUser(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 0, 0)
	seedUser(t, db, 2, 0, 0)
	insertLedgerRow(t, db, 1, BizSignIn, "scope:1", "2026-12-17 09:00:00")
	insertLedgerRow(t, db, 2, BizSignIn, "scope:2", "2026-12-17 09:00:00")

	svc := New(NewGormStore(db), nil, nil)
	res, err := svc.List(ctx, 1, "", "", "", 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 || res.Items[0].UserID != 1 {
		t.Fatalf("uid=1 list = total %d items %d, want 1/1 scoped to uid 1", res.Total, len(res.Items))
	}
}

// TestGormStoreListFiltersDateRange locks the inclusive date-range filter over
// the real table with literal created_at values.
func TestGormStoreListFiltersDateRange(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 0, 0)
	insertLedgerRow(t, db, 1, BizSignIn, "range:1", "2026-12-16 23:59:59")
	insertLedgerRow(t, db, 1, BizSignIn, "range:2", "2026-12-17 00:00:00")
	insertLedgerRow(t, db, 1, BizTaskReward, "range:3", "2026-12-17 23:59:59")
	insertLedgerRow(t, db, 1, BizSignIn, "range:4", "2026-12-18 00:00:00")

	svc := New(NewGormStore(db), nil, nil)
	res, err := svc.List(ctx, 1, "", "2026-12-17", "2026-12-17", 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 2 || len(res.Items) != 2 {
		t.Fatalf("date range: total=%d items=%d, want 2/2", res.Total, len(res.Items))
	}
	for _, e := range res.Items {
		if e.CreatedAt < "2026-12-17 00:00:00" || e.CreatedAt > "2026-12-17 23:59:59" {
			t.Fatalf("date range leaked %q", e.CreatedAt)
		}
	}
}

// TestGormStoreListParsesRFC3339CreatedAt locks the wave-10 T55 P1 regression:
// a created_at value that arrives as RFC3339 (what the production parseTime=true
// MySQL dialector scans a DATETIME into) must still match the Y-m-d date range
// and be normalized back to the v11 'Y-m-d H:i:s' literal.
func TestGormStoreListParsesRFC3339CreatedAt(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 0, 0)
	// Simulate the parseTime=true scan: created_at stored as RFC3339 text.
	insertLedgerRow(t, db, 1, BizSignIn, "rfc:1", "2026-12-17T09:00:00Z")
	insertLedgerRow(t, db, 1, BizTaskReward, "rfc:2", "2026-12-18T09:00:00Z")

	svc := New(NewGormStore(db), nil, nil)
	res, err := svc.List(ctx, 1, "", "2026-12-17", "2026-12-17", 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	// The RFC3339 2026-12-17T09:00:00Z row must NOT be filtered out (the old
	// string comparison treated 'T' > ' ' and dropped it).
	if res.Total != 1 || len(res.Items) != 1 {
		t.Fatalf("rfc3339 date range: total=%d items=%d, want 1/1", res.Total, len(res.Items))
	}
	if got := res.Items[0].CreatedAt; got != "2026-12-17 09:00:00" {
		t.Fatalf("CreatedAt = %q, want normalized 2026-12-17 09:00:00", got)
	}
	if res.Items[0].BizType != BizSignIn {
		t.Fatalf("biz_type = %q, want %q", res.Items[0].BizType, BizSignIn)
	}

	// With no date filter both rows come back normalized.
	all, err := svc.List(ctx, 1, "", "", "", 1, 20)
	if err != nil {
		t.Fatalf("List (no date): %v", err)
	}
	if all.Total != 2 {
		t.Fatalf("no-date total = %d, want 2", all.Total)
	}
}
