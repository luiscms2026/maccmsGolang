package d09

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// gatedStore wraps the real ledger GormStore and gates ApplyDelta behind a
// barrier, so two concurrent same-key deductions both pass the optimistic
// replay pre-check before either inserts — the true-concurrency anti-overdraft
// path (the same technique service/points/ledger's gorm_store_test uses for the
// credit case). Embedding *ledger.GormStore (not the Store interface) keeps
// ListEntries promoted so List still works on the same store.
type gatedStore struct {
	*ledger.GormStore
	gate *barrier
}

func (s *gatedStore) ApplyDelta(ctx context.Context, op ledger.DeltaOp) (ledger.Result, error) {
	s.gate.arrive()
	return s.GormStore.ApplyDelta(ctx, op)
}

// testG07ConcurrentSameKey is the G07 A04/B wallet concurrency core: available
// points 100, two concurrent same-key -60 deductions run as real goroutines
// through the real ledger GormStore. Exactly one deduction commits — balance 40
// (never negative), exactly one points_log row, frozen untouched — the other
// call either replays the committed row or fails the conditional update, and in
// both cases no second row is written.
func testG07ConcurrentSameKey(t *testing.T) {
	db := openDB(t)
	seedUser(t, db, 7, 100, 0)
	svc := ledger.New(&gatedStore{GormStore: ledger.NewGormStore(db), gate: newBarrier(2)}, nil, nil)

	const n = 2
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = svc.Record(context.Background(), 7, ledger.BizContentUnlock, "wallet:1", -60, "", "")
		}(i)
	}
	wg.Wait()

	// Invariant (deterministic): balance 40, frozen 0, exactly one row.
	if got := userPoints(t, db, 7); got != 40 {
		t.Fatalf("balance = %d, want 40 (100 - 60)", got)
	}
	if got := userFrozen(t, db, 7); got != 0 {
		t.Fatalf("frozen = %d, want 0 (no freeze involved)", got)
	}
	if n := countPointsLog(t, db); n != 1 {
		t.Fatalf("points_log rows = %d, want 1", n)
	}

	// The single committed row is the -60 deduction with balance_after 40.
	res, err := svc.List(context.Background(), 7, "", "", "", 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 {
		t.Fatalf("List total/items = %d/%d, want 1/1", res.Total, len(res.Items))
	}
	if e := res.Items[0]; e.Delta != -60 || e.BalanceAfter != 40 {
		t.Fatalf("row = %+v, want delta=-60 balance_after=40", e)
	}
}

// testG07DifferentKeyInsufficientRejected is the G07 different-key negative:
// after one -60 leaves balance 40, a second -60 under a different idempotency
// key is rejected with points_insufficient_balance and leaves points, frozen
// and the ledger untouched (no partial deduction, no extra row).
func testG07DifferentKeyInsufficientRejected(t *testing.T) {
	db := openDB(t)
	seedUser(t, db, 8, 100, 0)
	svc := ledger.New(ledger.NewGormStore(db), nil, nil)
	ctx := context.Background()

	var err error
	if _, err = svc.Record(ctx, 8, ledger.BizContentUnlock, "wallet:a", -60, "", ""); err != nil {
		t.Fatalf("first deduction = %v, want nil", err)
	}
	if got := userPoints(t, db, 8); got != 40 {
		t.Fatalf("balance after first deduction = %d, want 40", got)
	}

	// Different key, same amount → insufficient (40 < 60), no side effects.
	_, err = svc.Record(ctx, 8, ledger.BizContentUnlock, "wallet:b", -60, "", "")
	if !errors.Is(err, ledger.ErrInsufficientBalance) {
		t.Fatalf("second deduction err = %v, want ledger.ErrInsufficientBalance", err)
	}
	if code := ledger.Code(err); code != "points_insufficient_balance" {
		t.Fatalf("Code = %q, want points_insufficient_balance", code)
	}

	if got := userPoints(t, db, 8); got != 40 {
		t.Fatalf("balance = %d, want unchanged 40", got)
	}
	if got := userFrozen(t, db, 8); got != 0 {
		t.Fatalf("frozen = %d, want unchanged 0", got)
	}
	if n := countPointsLog(t, db); n != 1 {
		t.Fatalf("points_log rows = %d, want unchanged 1", n)
	}
}

// testG07WalletIsPointsLedgerNotMoney pins the A04/B "wallet = points ledger"
// decision: the only value columns are user.points and user.points_froze, and
// every balance change is explained by the signed points_log deltas — there is
// no separate money/currency account (no money/balance/wallet column, no
// currency log). The conservation law points + points_froze = initial + Σdelta
// holds after a deduction, a freeze and a settle.
func testG07WalletIsPointsLedgerNotMoney(t *testing.T) {
	db := openDB(t)
	seedUser(t, db, 9, 100, 0)
	svc := ledger.New(ledger.NewGormStore(db), nil, nil)
	ctx := context.Background()

	check := func(step string, wantPoints, wantFrozen, wantRows int64) {
		t.Helper()
		p, f := userPoints(t, db, 9), userFrozen(t, db, 9)
		if p != wantPoints || f != wantFrozen {
			t.Fatalf("%s: points/frozen = %d/%d, want %d/%d", step, p, f, wantPoints, wantFrozen)
		}
		if n := countPointsLog(t, db); n != wantRows {
			t.Fatalf("%s: rows = %d, want %d", step, n, wantRows)
		}
	}

	if _, err := svc.Record(ctx, 9, ledger.BizContentUnlock, "wm:1", -40, "", ""); err != nil {
		t.Fatalf("deduct: %v", err)
	}
	check("deduct", 60, 0, 1)

	if err := svc.Freeze(ctx, 9, 20); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	check("freeze", 40, 20, 1)

	settle, err := svc.SettleFrozen(ctx, 9, ledger.BizCashWithdraw, "wm:settle", 20, "9", "")
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if settle.Delta != -20 || settle.BalanceAfter != 40 {
		t.Fatalf("settle = %+v, want delta=-20 balance_after=40", settle)
	}
	check("settle", 40, 0, 2)

	// Conservation: points + points_froze == initial 100 + Σ signed deltas.
	res, err := svc.List(ctx, 9, "", "", "", 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var sum int64
	for _, e := range res.Items {
		sum += e.Delta
	}
	if got := userPoints(t, db, 9) + userFrozen(t, db, 9); got != 100+sum {
		t.Fatalf("conservation broken: points+frozen = %d, want %d (100 + Σdelta %d)", got, 100+sum, sum)
	}
	if got := userPoints(t, db, 9) + userFrozen(t, db, 9); got != 40 {
		t.Fatalf("total value = %d, want 40", got)
	}
}
