// Package t22 is the wave-6 cross-package integration test for the read-only
// module server/service/trade/cash (09 trade domain, withdrawal slice). It
// treats cash as a black box — only its exported API is used — and wires it to
// a synthetic points-ledger fixture that models the 18-domain
// PointsLedgerService contract (freeze/unfreeze/settleFrozen with an
// idempotency key). The point of the integration test is the cross-module
// invariant: the cash row's terminal status and the ledger's actual point
// movements must always agree, and exactly one of the three mutually exclusive
// transitions (approve/reject/cancel) may win, with at most one ledger effect
// per withdrawal.
//
// This deliberately does NOT re-test the white-box behaviors already covered by
// cash/cash_test.go (per-row status checks, money formatting, error-code
// mapping, store rollback details). It only asserts what an outside module
// (the 18-domain) can observe: balance conservation, settle/unfreeze counts,
// the settle idempotency key, and the loser error code.
package t22

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/cash"
)

// ——— synthetic 18-domain ledger fixture ————————————————————————————————

// ledgerError is the 18-domain sentinel the fixture returns; the cash package
// must propagate it verbatim (it is not one of cash's own sentinels).
var (
	errValidation     = errors.New("ledger: validation_failed")
	errInsufficient   = errors.New("ledger: points_insufficient_balance")
	errLedgerInternal = errors.New("ledger: internal_error")
)

// settleEntry is one successful settleFrozen call as observed by the 18-domain
// (the points_log row the real adapter would write).
type settleEntry struct {
	uid            int64
	bizType        string
	idempotencyKey string
	amount         int64
	bizID          string
	remark         string
}

// pointsLedger is the integration fixture standing in for the 18-domain
// PointsLedgerService. It owns the balance state (points + points_froze) and
// the settle log, exactly like the real adapter would, and rejects duplicate
// idempotency keys to model replay protection.
type pointsLedger struct {
	mu     sync.Mutex
	points map[int64]int64
	froze  map[int64]int64

	freezeCalls   int
	unfreezeCalls int
	settles       []settleEntry
	seenIdemKeys  map[string]bool

	freezeErr   error
	unfreezeErr error
	settleErr   error
}

func newPointsLedger(points map[int64]int64) *pointsLedger {
	if points == nil {
		points = map[int64]int64{}
	}
	return &pointsLedger{
		points:       points,
		froze:        map[int64]int64{},
		seenIdemKeys: map[string]bool{},
	}
}

func (l *pointsLedger) Freeze(_ context.Context, uid, amount int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.freezeErr != nil {
		return l.freezeErr
	}
	if amount <= 0 {
		return errValidation
	}
	if l.points[uid] < amount {
		return errInsufficient
	}
	l.points[uid] -= amount
	l.froze[uid] += amount
	l.freezeCalls++
	return nil
}

func (l *pointsLedger) Unfreeze(_ context.Context, uid, amount int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unfreezeErr != nil {
		return l.unfreezeErr
	}
	if amount <= 0 {
		return errValidation
	}
	if l.froze[uid] < amount {
		return errLedgerInternal
	}
	l.froze[uid] -= amount
	l.points[uid] += amount
	l.unfreezeCalls++
	return nil
}

func (l *pointsLedger) SettleFrozen(_ context.Context, uid int64, bizType, idempotencyKey string, amount int64, bizID, remark string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.settleErr != nil {
		return l.settleErr
	}
	if amount <= 0 {
		return errValidation
	}
	if l.froze[uid] < amount {
		return errLedgerInternal
	}
	if l.seenIdemKeys[idempotencyKey] {
		// 18-domain replay protection: the same points_log key must never be
		// written twice. cash's conditional update guarantees this, so the
		// fixture would only trip here if cash double-settled a row.
		return errors.New("ledger: duplicate idempotency key " + idempotencyKey)
	}
	l.froze[uid] -= amount
	l.seenIdemKeys[idempotencyKey] = true
	l.settles = append(l.settles, settleEntry{
		uid: uid, bizType: bizType, idempotencyKey: idempotencyKey,
		amount: amount, bizID: bizID, remark: remark,
	})
	return nil
}

// snapshot returns a consistent copy of the ledger's balance state.
func (l *pointsLedger) snapshot(uid int64) (points, froze int64, settles, freezes, unfreezes int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.points[uid], l.froze[uid], len(l.settles), l.freezeCalls, l.unfreezeCalls
}

// ——— helpers ————————————————————————————————————————————————————————————

const (
	testUID     = 7
	testPoints  = 300
	testRatio   = 10
	testBalance = 1000
)

func newService(t *testing.T) (*cash.Service, *cash.MemoryStore, *pointsLedger) {
	t.Helper()
	store := cash.NewMemoryStore()
	ledger := newPointsLedger(map[int64]int64{testUID: testBalance})
	cfg := cash.ConfigFunc(func(context.Context) (cash.Config, error) {
		return cash.Config{Enabled: true, Ratio: testRatio, MinPoints: 1}, nil
	})
	return cash.New(store, ledger, cfg), store, ledger
}

// apply seeds one pending withdrawal and returns its id, failing the test on any
// error.
func apply(t *testing.T, svc *cash.Service) int64 {
	t.Helper()
	v, err := svc.Apply(context.Background(), testUID, testPoints, "工商银行", "6222000000000000", "张三")
	if err != nil {
		t.Fatalf("Apply err = %v, want nil", err)
	}
	if v.Status != cash.StatusPending {
		t.Fatalf("apply status = %v, want pending", v.Status)
	}
	return v.ID
}

// ——— 跨模块不变量：终态与账务一致，且三态互斥 ————————————————————————————

// TestD09 is the 09-trade domain entry; G04 is the withdrawal state-machine
// acceptance (提现状态机互斥 + 撤销). Keeping every integration assertion under
// this entry ensures `go test -run '^TestD09$'` actually exercises the package
// instead of reporting a zero-test pass.
func TestD09(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("mutual_exclusion_conserves_balance", testMutualExclusionConservesBalance)
		t.Run("settle_recorded_under_cash_idempotency_key", testSettleRecordedUnderCashIdempotencyKey)
		t.Run("concurrent_transitions_exactly_one_winner", testConcurrentTransitionsExactlyOneWinner)
		t.Run("settle_failure_rolls_back_and_retry_settles_once", testSettleFailureRollsBackAndRetrySettlesOnce)
	})
}

// testMutualExclusionConservesBalance drives every ordering of the three
// mutually exclusive transitions and asserts the black-box contract between the
// cash module and the synthetic 18-domain ledger:
//   - the first transition wins and the second returns cash_not_pending;
//   - the loser causes no extra ledger effect;
//   - the ledger's final balance matches the winning status: approve spends the
//     frozen points (balance drops by testPoints), reject/cancel return them
//     (balance is restored), and settle is recorded under the "cash:<id>" key.
func testMutualExclusionConservesBalance(t *testing.T) {
	type transition struct {
		name    string
		run     func(svc *cash.Service, id int64) error
		winner  cash.Status
		settles int // expected settle-log length after this transition wins
	}
	transitions := []transition{
		{
			name:   "approve",
			run:    func(s *cash.Service, id int64) error { _, err := s.Approve(context.Background(), id, 1); return err },
			winner: cash.StatusPaid, settles: 1,
		},
		{
			name:   "reject",
			run:    func(s *cash.Service, id int64) error { _, err := s.Reject(context.Background(), id, 1); return err },
			winner: cash.StatusRejected, settles: 0,
		},
		{
			name: "cancel",
			run: func(s *cash.Service, id int64) error {
				_, err := s.Cancel(context.Background(), testUID, id)
				return err
			},
			winner: cash.StatusCanceled, settles: 0,
		},
	}

	for _, first := range transitions {
		for _, second := range transitions {
			name := first.name + "_then_" + second.name
			t.Run(name, func(t *testing.T) {
				svc, store, ledger := newService(t)
				id := apply(t, svc)

				// Freeze conserved the total: points dropped, froze rose, sum
				// unchanged, no settle yet.
				if p, f, s, frz, unf := ledger.snapshot(testUID); p+f != testBalance || p != testBalance-testPoints || f != testPoints || s != 0 || frz != 1 || unf != 0 {
					t.Fatalf("after apply ledger state = points=%d froze=%d settles=%d freezes=%d unfreezes=%d; want conserved %d with one freeze and no settle",
						p, f, s, frz, unf, testBalance)
				}

				if err := first.run(svc, id); err != nil {
					t.Fatalf("first transition %s err = %v, want nil", first.name, err)
				}

				secondErr := second.run(svc, id)
				if !errors.Is(secondErr, cash.ErrCashNotPending) {
					t.Fatalf("second transition %s err = %v, want ErrCashNotPending", second.name, secondErr)
				}
				if code := cash.Code(secondErr); code != "cash_not_pending" {
					t.Fatalf("second transition code = %q, want %q", code, "cash_not_pending")
				}

				// Exactly one ledger effect total: one settle iff the winner was
				// approve, otherwise one unfreeze; never both.
				p, f, settles, _, unfreezes := ledger.snapshot(testUID)
				if settles != first.settles {
					t.Fatalf("settle count = %d, want %d (winner %s)", settles, first.settles, first.name)
				}
				wantUnfreezes := 0
				if first.settles == 0 {
					wantUnfreezes = 1
				}
				if unfreezes != wantUnfreezes {
					t.Fatalf("unfreeze count = %d, want %d (winner %s)", unfreezes, wantUnfreezes, first.name)
				}

				// Balance matches the winner: approve spends the points, the
				// other two restore them; froze is always drained to zero.
				wantPoints := int64(testBalance - testPoints)
				if first.settles == 0 {
					wantPoints = int64(testBalance)
				}
				if p != wantPoints || f != 0 {
					t.Fatalf("final ledger points/froze = %d/%d, want %d/0 (winner %s)", p, f, wantPoints, first.name)
				}

				// The stored row's terminal status agrees with the ledger.
				row, found, err := store.Find(context.Background(), id)
				if err != nil || !found {
					t.Fatalf("Find(%d) = found=%v err=%v, want found", id, found, err)
				}
				if row.Status != first.winner {
					t.Fatalf("row status = %v, want %v (winner %s)", row.Status, first.winner, first.name)
				}
			})
		}
	}
}

// testSettleRecordedUnderCashIdempotencyKey verifies the approve settlement
// crosses the module boundary with the exact v11 contract the 18-domain keys
// its points_log on: bizType=cash_withdraw, idempotencyKey="cash:<id>",
// bizID="<id>", remark=提现打款. A wrong key would break replay protection.
func testSettleRecordedUnderCashIdempotencyKey(t *testing.T) {
	svc, _, ledger := newService(t)
	id := apply(t, svc)

	if _, err := svc.Approve(context.Background(), id, 42); err != nil {
		t.Fatalf("Approve err = %v, want nil", err)
	}

	ledger.mu.Lock()
	settles := append([]settleEntry(nil), ledger.settles...)
	ledger.mu.Unlock()

	if len(settles) != 1 {
		t.Fatalf("settle entries = %d, want 1", len(settles))
	}
	e := settles[0]
	wantKey := "cash:" + strconv.FormatInt(id, 10)
	if e.uid != testUID || e.amount != testPoints || e.bizType != cash.BizTypeCashWithdraw ||
		e.idempotencyKey != wantKey || e.bizID != strconv.FormatInt(id, 10) || e.remark != cash.SettleRemark {
		t.Fatalf("settle entry = %+v, want uid=%d amount=%d bizType=%q idemKey=%q bizID=%q remark=%q",
			e, testUID, testPoints, cash.BizTypeCashWithdraw, wantKey, strconv.FormatInt(id, 10), cash.SettleRemark)
	}
}

// ——— 并发互斥：三路竞争恰一胜 ————————————————————————————————————————————

func testConcurrentTransitionsExactlyOneWinner(t *testing.T) {
	svc, store, ledger := newService(t)
	id := apply(t, svc)

	type outcome struct {
		name string
		err  error
	}
	outcomes := make(chan outcome, 3)
	var wg sync.WaitGroup
	for _, f := range []struct {
		name string
		run  func() error
	}{
		{"approve", func() error { _, err := svc.Approve(context.Background(), id, 1); return err }},
		{"reject", func() error { _, err := svc.Reject(context.Background(), id, 1); return err }},
		{"cancel", func() error { _, err := svc.Cancel(context.Background(), testUID, id); return err }},
	} {
		wg.Add(1)
		go func(f struct {
			name string
			run  func() error
		}) {
			defer wg.Done()
			outcomes <- outcome{f.name, f.run()}
		}(f)
	}
	wg.Wait()
	close(outcomes)

	wins, losers := 0, 0
	for o := range outcomes {
		switch {
		case o.err == nil:
			wins++
		case errors.Is(o.err, cash.ErrCashNotPending):
			losers++
		default:
			t.Fatalf("unexpected outcome %s err = %v", o.name, o.err)
		}
	}
	if wins != 1 || losers != 2 {
		t.Fatalf("wins/losers = %d/%d, want 1/2", wins, losers)
	}

	// Cross-module: exactly one ledger effect (one settle or one unfreeze),
	// never both, and the frozen points are fully drained.
	_, froze, settles, _, unfreezes := ledger.snapshot(testUID)
	if settles+unfreezes != 1 {
		t.Fatalf("total ledger effects = %d, want 1 (settles=%d unfreezes=%d)", settles+unfreezes, settles, unfreezes)
	}
	if froze != 0 {
		t.Fatalf("froze after race = %d, want 0", froze)
	}

	row, found, _ := store.Find(context.Background(), id)
	if !found {
		t.Fatal("row should exist after the race")
	}
	if row.Status == cash.StatusPending {
		t.Fatal("row must have left the pending state")
	}
}

// ——— 故障注入：账务失败回滚，重试仍只结算一次 ————————————————————————————

// testSettleFailureRollsBackAndRetrySettlesOnce injects a ledger failure into
// approve and asserts the cross-module atomicity contract: the frozen points
// stay frozen (the failed settle did not consume them), the row stays pending,
// and a retry settles exactly once under the same idempotency key.
func testSettleFailureRollsBackAndRetrySettlesOnce(t *testing.T) {
	svc, store, ledger := newService(t)
	id := apply(t, svc)

	ledger.mu.Lock()
	ledger.settleErr = errLedgerInternal
	ledger.mu.Unlock()

	if _, err := svc.Approve(context.Background(), id, 1); !errors.Is(err, errLedgerInternal) {
		t.Fatalf("Approve err = %v, want ledger internal error", err)
	}

	// The failed settle consumed nothing: points still frozen, no settle entry,
	// and the idempotency key was not burned.
	if p, f, settles, _, _ := ledger.snapshot(testUID); p != testBalance-testPoints || f != testPoints || settles != 0 {
		t.Fatalf("after failed approve points/froze/settles = %d/%d/%d, want %d/%d/0", p, f, settles, testBalance-testPoints, testPoints)
	}
	row, found, _ := store.Find(context.Background(), id)
	if !found || row.Status != cash.StatusPending {
		t.Fatalf("row after failed approve = found=%v status=%v, want found pending", found, row.Status)
	}

	// Clear the fault and retry: it must win and settle exactly once.
	ledger.mu.Lock()
	ledger.settleErr = nil
	ledger.mu.Unlock()

	v, err := svc.Approve(context.Background(), id, 2)
	if err != nil {
		t.Fatalf("retry Approve err = %v, want nil", err)
	}
	if v.Status != cash.StatusPaid {
		t.Fatalf("retry status = %v, want paid", v.Status)
	}
	_, froze, settles, _, unfreezes := ledger.snapshot(testUID)
	if settles != 1 || unfreezes != 0 || froze != 0 {
		t.Fatalf("after retry settles/unfreezes/froze = %d/%d/%d, want 1/0/0", settles, unfreezes, froze)
	}
}
