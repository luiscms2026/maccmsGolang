package ledger

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func newSvc(store Store) *Service {
	return New(store, nil, nil)
}

func seed(store *MemoryStore, uid, points, frozen int64) {
	store.SeedUser(uid, points, frozen)
}

// TestRegistryWhitelist locks the 19 registered business types.
func TestRegistryWhitelist(t *testing.T) {
	if !IsKnown(BizAdminAdjust) || !IsKnown(BizCashWithdraw) || !IsKnown(BizInviteCommissionReversal) {
		t.Fatal("expected core biz types to be known")
	}
	if IsKnown("unknown_type") {
		t.Fatal("unknown biz type must not be known")
	}
	if got := len(Known()); got != 19 {
		t.Fatalf("Known() = %d types, want 19", got)
	}
	// Defensive copy: mutating the returned slice must not corrupt the registry.
	known := Known()
	known[0] = "corrupted"
	if !IsKnown(BizAdminAdjust) {
		t.Fatal("Known() returned aliased slice")
	}
}

// TestRecordCreditAndReplay mirrors G1: a credit records once; a replay of the
// same key returns the committed row with IdempotentReplay=true and no second
// write.
func TestRecordCreditAndReplay(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 0, 0)

	first, err := svc.Record(ctx, 1, BizSignIn, "sign:2026-12-17:1", 5, "", "")
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if first.IdempotentReplay {
		t.Fatal("first write must not be a replay")
	}
	if first.Delta != 5 || first.BalanceAfter != 5 {
		t.Fatalf("first = %+v, want delta=5 balance_after=5", first)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}

	second, err := svc.Record(ctx, 1, BizSignIn, "sign:2026-12-17:1", 5, "", "")
	if err != nil {
		t.Fatalf("replay Record: %v", err)
	}
	if !second.IdempotentReplay {
		t.Fatal("replay must set IdempotentReplay")
	}
	if second.ID != first.ID || second.BalanceAfter != 5 {
		t.Fatalf("replay = %+v, want same id and balance 5", second)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows after replay = %d, want 1", store.RowCount())
	}
	if p, _, _ := store.Account(1); p != 5 {
		t.Fatalf("balance = %d, want 5", p)
	}
}

// TestRecordDeductionInsufficient mirrors G2: a deduction beyond balance fails
// with points_insufficient_balance and writes nothing.
func TestRecordDeductionInsufficient(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 2, 3, 0)

	_, err := svc.Record(ctx, 2, BizContentUnlock, "u:1", -5, "", "")
	if !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("err = %v, want ErrInsufficientBalance", err)
	}
	if Code(err) != "points_insufficient_balance" {
		t.Fatalf("Code = %q, want points_insufficient_balance", Code(err))
	}
	if p, _, _ := store.Account(2); p != 3 {
		t.Fatalf("balance = %d, want unchanged 3", p)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0", store.RowCount())
	}
}

// TestRecordDeductionSuccess verifies a within-balance deduction debits and
// records a negative delta with the post-change balance.
func TestRecordDeductionSuccess(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 10, 100, 0)

	e, err := svc.Record(ctx, 10, BizContentUnlock, "u:1", -30, "1", "解锁")
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if e.Delta != -30 || e.BalanceAfter != 70 {
		t.Fatalf("entry = %+v, want delta=-30 balance_after=70", e)
	}
	if p, _, _ := store.Account(10); p != 70 {
		t.Fatalf("balance = %d, want 70", p)
	}
}

// TestRecordNotFound verifies both credit and deduction report not_found for a
// missing account.
func TestRecordNotFound(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)

	if _, err := svc.Record(ctx, 99, BizRecharge, "r:1", 5, "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("credit err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Record(ctx, 99, BizContentUnlock, "u:1", -5, "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deduction err = %v, want ErrNotFound", err)
	}
}

// TestRecordValidation verifies zero delta and unknown biz type rejections
// (G8 whitelist refusal writes nothing).
func TestRecordValidation(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 10, 0)

	if _, err := svc.Record(ctx, 1, BizSignIn, "k", 0, "", ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("zero delta err = %v, want ErrValidation", err)
	}
	if _, err := svc.Record(ctx, 1, "unknown_type", "k", 5, "", ""); !errors.Is(err, ErrBizTypeInvalid) {
		t.Fatalf("unknown biz err = %v, want ErrBizTypeInvalid", err)
	}
	if got := Code(ErrBizTypeInvalid); got != "points_biz_type_invalid" {
		t.Fatalf("Code(ErrBizTypeInvalid) = %q, want points_biz_type_invalid", got)
	}
	if p, _, _ := store.Account(1); p != 10 {
		t.Fatalf("balance = %d, want unchanged 10", p)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0", store.RowCount())
	}
}

// TestFreezeUnfreezeSettleConservation mirrors G3: freeze/unfreeze preserve the
// two-column sum and write no ledger; settleFrozen writes one negative row.
func TestFreezeUnfreezeSettleConservation(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 3, 100, 0)

	if err := svc.Freeze(ctx, 3, 50); err != nil {
		t.Fatalf("Freeze: %v", err)
	}
	if p, f, _ := store.Account(3); p != 50 || f != 50 {
		t.Fatalf("after freeze points=%d frozen=%d, want 50/50", p, f)
	}
	if store.RowCount() != 0 {
		t.Fatalf("freeze must not write a ledger row, got %d", store.RowCount())
	}

	if err := svc.Unfreeze(ctx, 3, 50); err != nil {
		t.Fatalf("Unfreeze: %v", err)
	}
	if p, f, _ := store.Account(3); p != 100 || f != 0 {
		t.Fatalf("after unfreeze points=%d frozen=%d, want 100/0", p, f)
	}
	if store.RowCount() != 0 {
		t.Fatalf("unfreeze must not write a ledger row, got %d", store.RowCount())
	}

	if err := svc.Freeze(ctx, 3, 50); err != nil {
		t.Fatalf("second Freeze: %v", err)
	}
	e, err := svc.SettleFrozen(ctx, 3, BizCashWithdraw, "cash:1", 50, "1", "提现")
	if err != nil {
		t.Fatalf("SettleFrozen: %v", err)
	}
	if p, f, _ := store.Account(3); p != 50 || f != 0 {
		t.Fatalf("after settle points=%d frozen=%d, want 50/0", p, f)
	}
	if e.Delta != -50 || e.BalanceAfter != 50 {
		t.Fatalf("settle entry = %+v, want delta=-50 balance_after=50", e)
	}
	if store.RowCount() != 1 {
		t.Fatalf("settle must write exactly one ledger row, got %d", store.RowCount())
	}
}

// TestFreezeInsufficientAndValidation covers the freeze failure branches.
func TestFreezeInsufficientAndValidation(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 4, 30, 0)

	if err := svc.Freeze(ctx, 4, 50); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("freeze over balance err = %v, want ErrInsufficientBalance", err)
	}
	if p, f, _ := store.Account(4); p != 30 || f != 0 {
		t.Fatalf("failed freeze must not move balance: %d/%d", p, f)
	}
	for _, amt := range []int64{0, -5} {
		if err := svc.Freeze(ctx, 4, amt); !errors.Is(err, ErrValidation) {
			t.Fatalf("freeze amount=%d err = %v, want ErrValidation", amt, err)
		}
	}
	if err := svc.Unfreeze(ctx, 4, 0); !errors.Is(err, ErrValidation) {
		t.Fatalf("unfreeze zero err = %v, want ErrValidation", err)
	}
}

// TestUnfreezeMismatch mirrors G7: a frozen balance below the amount is a data
// inconsistency (internal_error), and neither column changes.
func TestUnfreezeMismatch(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 5, 100, 10)

	err := svc.Unfreeze(ctx, 5, 50)
	if !errors.Is(err, ErrInternal) {
		t.Fatalf("err = %v, want ErrInternal", err)
	}
	if Code(err) != "internal_error" {
		t.Fatalf("Code = %q, want internal_error", Code(err))
	}
	if p, f, _ := store.Account(5); p != 100 || f != 10 {
		t.Fatalf("mismatch must not change columns: points=%d frozen=%d", p, f)
	}
	// Missing account also resolves to internal_error (0-row update).
	if err := svc.Unfreeze(ctx, 999, 1); !errors.Is(err, ErrInternal) {
		t.Fatalf("missing-account err = %v, want ErrInternal", err)
	}
}

// TestSettleFrozenValidationAndMismatch covers settle failure branches.
func TestSettleFrozenValidationAndMismatch(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 6, 0, 10)

	if _, err := svc.SettleFrozen(ctx, 6, BizCashWithdraw, "k", 0, "", ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("zero amount err = %v, want ErrValidation", err)
	}
	if _, err := svc.SettleFrozen(ctx, 6, "unknown_type", "k", 1, "", ""); !errors.Is(err, ErrBizTypeInvalid) {
		t.Fatalf("unknown biz err = %v, want ErrBizTypeInvalid", err)
	}
	if _, err := svc.SettleFrozen(ctx, 6, BizCashWithdraw, "k", 50, "", ""); !errors.Is(err, ErrInternal) {
		t.Fatalf("over-frozen settle err = %v, want ErrInternal", err)
	}
	if _, f, _ := store.Account(6); f != 10 {
		t.Fatalf("failed settle must not change frozen: %d", f)
	}
	if store.RowCount() != 0 {
		t.Fatalf("failed settle must not write a row, got %d", store.RowCount())
	}
}

// TestSettleFrozenReplay verifies a repeated settle returns the committed row
// without double-spending the frozen balance.
func TestSettleFrozenReplay(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 7, 100, 0)

	if err := svc.Freeze(ctx, 7, 50); err != nil {
		t.Fatalf("Freeze: %v", err)
	}
	first, err := svc.SettleFrozen(ctx, 7, BizCashWithdraw, "cash:7", 50, "7", "")
	if err != nil {
		t.Fatalf("SettleFrozen: %v", err)
	}
	if first.IdempotentReplay {
		t.Fatal("first settle must not be a replay")
	}
	second, err := svc.SettleFrozen(ctx, 7, BizCashWithdraw, "cash:7", 50, "7", "")
	if err != nil {
		t.Fatalf("replay settle: %v", err)
	}
	if !second.IdempotentReplay || second.ID != first.ID {
		t.Fatalf("replay settle = %+v, want same row and replay=true", second)
	}
	if _, f, _ := store.Account(7); f != 0 {
		t.Fatalf("frozen = %d, want 0 (no double settle)", f)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}
}

// TestBalance verifies balance reads and the not_found branch.
func TestBalance(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 8, 42, 7)

	b, err := svc.Balance(ctx, 8)
	if err != nil || b != 42 {
		t.Fatalf("Balance = (%d, %v), want (42, nil)", b, err)
	}
	if _, err := svc.Balance(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing balance err = %v, want ErrNotFound", err)
	}
}

// TestIsReplay verifies the read-only replay check.
func TestIsReplay(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 9, 0, 0)

	if _, err := svc.Record(ctx, 9, BizSignIn, "d:1", 5, "", ""); err != nil {
		t.Fatalf("Record: %v", err)
	}
	ok, err := svc.IsReplay(ctx, BizSignIn, 9, "d:1")
	if err != nil || !ok {
		t.Fatalf("IsReplay(committed) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = svc.IsReplay(ctx, BizSignIn, 9, "d:2")
	if err != nil || ok {
		t.Fatalf("IsReplay(other key) = (%v, %v), want (false, nil)", ok, err)
	}
}

// TestRecordNote verifies the zero-delta note row leaves balance untouched and
// replays idempotently.
func TestRecordNote(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 11, 10, 0)

	e, err := svc.RecordNote(ctx, 11, BizSeckillReward, "sk:1", "秒杀到账说明", "1")
	if err != nil {
		t.Fatalf("RecordNote: %v", err)
	}
	if e.Delta != 0 || e.BalanceAfter != 10 || e.IdempotentReplay {
		t.Fatalf("note = %+v, want delta=0 balance_after=10 replay=false", e)
	}
	if p, _, _ := store.Account(11); p != 10 {
		t.Fatalf("note must not change balance: %d", p)
	}

	re, err := svc.RecordNote(ctx, 11, BizSeckillReward, "sk:1", "秒杀到账说明", "1")
	if err != nil || !re.IdempotentReplay || re.ID != e.ID {
		t.Fatalf("note replay = %+v (err=%v), want same row replay=true", re, err)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}

	if _, err := svc.RecordNote(ctx, 999, BizSeckillReward, "sk:2", "x", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing-account note err = %v, want ErrNotFound", err)
	}
}

// stubLimiter is a scriptable rate limiter for the admin-adjust tests.
type stubLimiter struct {
	err error
}

func (s stubLimiter) Assert(_, _ string, _, _ int) error { return s.err }

// TestAdminAdjust verifies rate limit, delta bound and successful delegation.
func TestAdminAdjust(t *testing.T) {
	ctx := context.Background()

	store := NewMemoryStore()
	seed(store, 20, 0, 0)
	svc := New(store, func() Config {
		return Config{AdminAdjustMax: 100, AdminAdjustRateMax: 20, AdminAdjustRateWindow: 60}
	}, stubLimiter{})

	e, err := svc.AdminAdjust(ctx, 3, 20, 80, "人工调账", "adj:1")
	if err != nil {
		t.Fatalf("AdminAdjust: %v", err)
	}
	if e.BizType != BizAdminAdjust || e.BizID != "3" || e.Delta != 80 || e.BalanceAfter != 80 {
		t.Fatalf("adjust = %+v, want biz_type=admin_adjust biz_id=3 delta=80 balance_after=80", e)
	}

	// Delta bound (including the negative bound, without abs overflow).
	for _, d := range []int64{0, 101, -101} {
		if _, err := svc.AdminAdjust(ctx, 3, 20, d, "", "adj:x"); !errors.Is(err, ErrValidation) {
			t.Fatalf("delta=%d err = %v, want ErrValidation", d, err)
		}
	}

	// Rate limiter blocks before any delta validation.
	blocked := New(store, func() Config {
		return Config{AdminAdjustMax: 100, AdminAdjustRateMax: 20, AdminAdjustRateWindow: 60}
	}, stubLimiter{err: errors.New("rate limited")})
	if _, err := blocked.AdminAdjust(ctx, 3, 20, 1, "", "adj:y"); !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("rate-limited err = %v, want ErrTooManyRequests", err)
	}
	if Code(errors.New("x")) != "" {
		t.Fatal("Code on a non-ledger error must be empty")
	}
}

// TestRecordParallelReplay mirrors the G1 concurrency wording: concurrent
// Records of the same key produce exactly one write; the rest replay.
func TestRecordParallelReplay(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 30, 0, 0)

	const n = 32
	results := make([]*Entry, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e, err := svc.Record(ctx, 30, BizSignIn, "sign:par", 5, "", "")
			if err != nil {
				t.Errorf("goroutine %d: %v", i, err)
				return
			}
			results[i] = e
		}(i)
	}
	wg.Wait()

	writes, replays := 0, 0
	for _, e := range results {
		if e == nil {
			t.Fatal("a goroutine did not record a result")
		}
		if e.IdempotentReplay {
			replays++
		} else {
			writes++
		}
	}
	if writes != 1 || replays != n-1 {
		t.Fatalf("writes=%d replays=%d, want 1/%d", writes, replays, n-1)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}
	if p, _, _ := store.Account(30); p != 5 {
		t.Fatalf("balance = %d, want 5 (credited once)", p)
	}
}

// TestRecordParallelDeduction verifies the conditional update prevents
// overdrawing under concurrency: only enough deductions win.
func TestRecordParallelDeduction(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 31, 10, 0)

	const n = 4
	succ := make([]bool, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.Record(ctx, 31, BizContentUnlock, fmt.Sprintf("u:%d", i), -7, "", "")
			succ[i] = err == nil
		}(i)
	}
	wg.Wait()

	wins := 0
	for _, ok := range succ {
		if ok {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("deduction winners = %d, want exactly 1", wins)
	}
	if p, _, _ := store.Account(31); p != 3 {
		t.Fatalf("balance = %d, want 3 (10-7)", p)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}
}

// TestCreatedAtFormat verifies the persisted timestamp uses the v11 layout.
func TestCreatedAtFormat(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.Now = func() time.Time { return time.Date(2026, 12, 17, 9, 30, 45, 0, time.UTC) }
	svc := newSvc(store)
	seed(store, 40, 0, 0)

	e, err := svc.Record(ctx, 40, BizSignIn, "t", 5, "", "")
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if e.CreatedAt != "2026-12-17 09:30:45" {
		t.Fatalf("CreatedAt = %q, want 2026-12-17 09:30:45", e.CreatedAt)
	}
}
