// Package t17 is the wave6 D18 cross-package integration slice. It verifies the
// read-only module service/points/ledger (积分扣减冻结守恒与重放规则) strictly
// through its exported API, from an external package, without re-modeling any
// rule and without touching the module's internals. The unit tests in
// service/points/ledger already lock each method's branch; this slice only
// asserts the invariants that emerge when those methods are composed across
// the package boundary:
//
//   - the idempotency-key contract `{bizType}:{uid}:{callerKey}` — every
//     component isolates a key, so two different business events never collide
//     even with a sloppy caller key;
//   - the replay rule — a replayed key returns the already-committed row
//     (same id, IdempotentReplay) without re-applying the delta;
//   - the conservation law — points + points_froze changes exactly by the sum
//     of committed ledger deltas; freeze/unfreeze move value between the two
//     columns (no economic event, no row), settleFrozen writes the negative
//     row once the value is truly spent.
//
// Everything is synthetic and in-memory (ledger.MemoryStore); no MySQL,
// Valkey, network or real data is touched. The GORM adapter for ledger.Store
// remains 待联调 (see the wave5 T17/R06 logs); this slice composes the real
// Service with the real MemoryStore only.
package t17

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// newSvc builds a Service over a fresh in-memory store with the production
// defaults for config/limiter (nil → fail-closed admin adjust, never-blocking
// limiter). It is the only wiring this integration slice performs.
func newSvc(store ledger.Store) *ledger.Service {
	return ledger.New(store, nil, nil)
}

func sumDeltas(rows []ledger.Entry) int64 {
	var s int64
	for _, r := range rows {
		s += r.Delta
	}
	return s
}

// TestIdempotencyKeyContract locks the public key format
// `{bizType}:{uid}:{callerKey}` and that every component isolates a key.
func TestIdempotencyKeyContract(t *testing.T) {
	if got, want := ledger.BuildIdempotencyKey(ledger.BizSignIn, 7, "2026-12-17"), "sign_in:7:2026-12-17"; got != want {
		t.Fatalf("BuildIdempotencyKey = %q, want %q", got, want)
	}

	a := ledger.BuildIdempotencyKey(ledger.BizSignIn, 7, "2026-12-17")
	if b := ledger.BuildIdempotencyKey(ledger.BizTaskReward, 7, "2026-12-17"); a == b {
		t.Fatalf("bizType must isolate a key: %q == %q", a, b)
	}
	if b := ledger.BuildIdempotencyKey(ledger.BizSignIn, 8, "2026-12-17"); a == b {
		t.Fatalf("uid must isolate a key: %q == %q", a, b)
	}
	if b := ledger.BuildIdempotencyKey(ledger.BizSignIn, 7, "2026-12-18"); a == b {
		t.Fatalf("callerKey must isolate a key: %q == %q", a, b)
	}
}

// TestReplayRuleScoping verifies the replay rule at the boundary: the same
// caller key under a different biz type or a different uid is an independent
// write, while the exact same tuple replays the committed row unchanged.
func TestReplayRuleScoping(t *testing.T) {
	ctx := context.Background()
	store := ledger.NewMemoryStore()
	svc := newSvc(store)
	store.SeedUser(1, 0, 0)
	store.SeedUser(2, 0, 0)

	// Same caller key, two biz types → two independent writes.
	sign, err := svc.Record(ctx, 1, ledger.BizSignIn, "day:2026-12-17", 5, "", "")
	if err != nil {
		t.Fatalf("sign Record: %v", err)
	}
	if sign.IdempotentReplay {
		t.Fatal("first sign write must not be a replay")
	}

	task, err := svc.Record(ctx, 1, ledger.BizTaskReward, "day:2026-12-17", 3, "", "")
	if err != nil {
		t.Fatalf("task Record: %v", err)
	}
	if task.IdempotentReplay || task.ID == sign.ID {
		t.Fatalf("same caller key under a different biz type must not replay: %+v vs %+v", task, sign)
	}
	if b, _ := svc.Balance(ctx, 1); b != 8 {
		t.Fatalf("uid 1 balance = %d, want 8 (5+3)", b)
	}

	// Exact same tuple → replay the committed row, no second write.
	replay, err := svc.Record(ctx, 1, ledger.BizSignIn, "day:2026-12-17", 5, "", "")
	if err != nil {
		t.Fatalf("replay Record: %v", err)
	}
	if !replay.IdempotentReplay || replay.ID != sign.ID {
		t.Fatalf("same tuple must replay: %+v vs %+v", replay, sign)
	}
	if b, _ := svc.Balance(ctx, 1); b != 8 {
		t.Fatalf("replay must not re-apply delta, balance = %d, want 8", b)
	}

	// Same caller key, different uid → independent write.
	otherUID, err := svc.Record(ctx, 2, ledger.BizSignIn, "day:2026-12-17", 5, "", "")
	if err != nil {
		t.Fatalf("other-uid Record: %v", err)
	}
	if otherUID.IdempotentReplay || otherUID.ID == sign.ID {
		t.Fatalf("same key under a different uid must not replay: %+v vs %+v", otherUID, sign)
	}
	if b, _ := svc.Balance(ctx, 2); b != 5 {
		t.Fatalf("uid 2 balance = %d, want 5", b)
	}

	// Same tuple, different caller key → independent write.
	nextDay, err := svc.Record(ctx, 1, ledger.BizSignIn, "day:2026-12-18", 5, "", "")
	if err != nil {
		t.Fatalf("next-day Record: %v", err)
	}
	if nextDay.IdempotentReplay || nextDay.ID == sign.ID {
		t.Fatalf("different caller key must not replay: %+v vs %+v", nextDay, sign)
	}
	if b, _ := svc.Balance(ctx, 1); b != 13 {
		t.Fatalf("uid 1 balance = %d, want 13", b)
	}

	if n := store.RowCount(); n != 4 {
		t.Fatalf("ledger rows = %d, want 4 (sign, task, other-uid, next-day)", n)
	}
}

// TestConservationInvariant drives a multi-biz-type flow and asserts the
// conservation law: points + points_froze always equals the initial total plus
// the sum of committed ledger deltas. Freeze/unfreeze move value without a
// row; settle writes the negative row; a failed deduction leaves both columns
// and the ledger untouched.
func TestConservationInvariant(t *testing.T) {
	ctx := context.Background()
	store := ledger.NewMemoryStore()
	svc := newSvc(store)
	store.SeedUser(100, 0, 0)

	check := func(step string, wantPoints, wantFrozen, wantRows int64) {
		t.Helper()
		p, f, ok := store.Account(100)
		if !ok {
			t.Fatalf("%s: account vanished", step)
		}
		if p != wantPoints || f != wantFrozen {
			t.Fatalf("%s: points/frozen = %d/%d, want %d/%d", step, p, f, wantPoints, wantFrozen)
		}
		if int64(store.RowCount()) != wantRows {
			t.Fatalf("%s: rows = %d, want %d", step, store.RowCount(), wantRows)
		}
		// Conservation: total value == committed deltas (initial total is 0).
		if got, want := p+f, sumDeltas(store.Rows()); got != want {
			t.Fatalf("%s: points+frozen = %d, sum(deltas) = %d — conservation broken", step, got, want)
		}
	}

	if _, err := svc.Record(ctx, 100, ledger.BizRecharge, "order:1001", 1000, "1001", "充值"); err != nil {
		t.Fatalf("recharge: %v", err)
	}
	check("recharge", 1000, 0, 1)

	if _, err := svc.Record(ctx, 100, ledger.BizSignIn, "sign:2026-12-17", 5, "", "签到"); err != nil {
		t.Fatalf("sign-in: %v", err)
	}
	check("sign-in", 1005, 0, 2)

	if _, err := svc.Record(ctx, 100, ledger.BizContentUnlock, "unlock:vod:1", -30, "1", "解锁"); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	check("unlock", 975, 0, 3)

	// Freeze moves 100 into the frozen column: total and rows unchanged.
	if err := svc.Freeze(ctx, 100, 100); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	check("freeze", 875, 100, 3)

	// Negative case: a deduction beyond available points must fail and leave
	// both columns and the ledger intact.
	if _, err := svc.Record(ctx, 100, ledger.BizContentUnlock, "unlock:vod:2", -2000, "2", ""); !errors.Is(err, ledger.ErrInsufficientBalance) {
		t.Fatalf("over-deduction err = %v, want ErrInsufficientBalance", err)
	}
	check("over-deduction rejected", 875, 100, 3)

	// SettleFrozen spends 40 out of frozen: writes one negative row, points
	// unchanged, frozen drops to 60.
	settle, err := svc.SettleFrozen(ctx, 100, ledger.BizCashWithdraw, "cash:1001", 40, "1001", "提现")
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if settle.Delta != -40 || settle.BalanceAfter != 875 {
		t.Fatalf("settle = %+v, want delta=-40 balance_after=875", settle)
	}
	check("settle", 875, 60, 4)

	// Unfreeze returns the remaining 60: total and rows unchanged again.
	if err := svc.Unfreeze(ctx, 100, 60); err != nil {
		t.Fatalf("unfreeze: %v", err)
	}
	check("unfreeze", 935, 0, 4)
}
