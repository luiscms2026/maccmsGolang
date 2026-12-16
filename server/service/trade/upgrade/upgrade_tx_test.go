package upgrade

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// txLoader is a thread-safe GroupLoader double for the transaction tests (the
// memLoader in upgrade_test.go keeps a non-atomic call counter and is therefore
// unfit for the concurrent test).
type txLoader struct{ group *Group }

func (l *txLoader) FindPurchasable(_ context.Context, groupID int) (*Group, error) {
	if l.group == nil || l.group.ID != groupID {
		return nil, nil
	}
	g := *l.group
	return &g, nil
}

// realLedger adapts the real 18-domain ledger.Service to this package's Ledger
// contract, so the transaction tests exercise the actual idempotency and
// insufficient-balance semantics rather than a fake.
type realLedger struct{ svc *ledger.Service }

func (r realLedger) Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (LedgerRecord, error) {
	e, err := r.svc.Record(ctx, uid, bizType, idempotencyKey, delta, bizID, remark)
	if err != nil {
		return LedgerRecord{}, err
	}
	return LedgerRecord{ID: e.ID, Replayed: e.IdempotentReplay}, nil
}

// countingHook records commission invocations.
type countingHook struct {
	mu      sync.Mutex
	calls   int
	lastID  int64
	lastFee int64
}

func (c *countingHook) DistributeIfEnabled(_ context.Context, _ int64, ledgerID int64, feePoints int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.lastID = ledgerID
	c.lastFee = feePoints
	return nil
}

func (c *countingHook) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// txFixture wires a paid group loader, the upgrade MemoryStore and the real
// ledger for the transaction tests.
type txFixture struct {
	store    *MemoryStore
	ledgerSt *ledger.MemoryStore
	svc      *Service
}

func newTxFixture(group Group, hook CommissionHook) *txFixture {
	lst := ledger.NewMemoryStore()
	svc := NewUpgrade(&txLoader{group: &group}, NewMemoryStore(), realLedger{svc: ledger.New(lst, nil, nil)}, hook)
	return &txFixture{store: svc.store.(*MemoryStore), ledgerSt: lst, svc: svc}
}

// txGroup is a purchasable, non-free group: month costs 2000 points.
func txGroup() Group {
	return Group{
		ID: 3, Name: "VIP", Status: StatusEnabled, PointsFree: PointsFreeNo,
		PointsDay: 100, PointsWeek: 600, PointsMonth: 2000, PointsYear: 20000,
		ActivityPoints:  map[string]int64{},
		ActivityStartAt: map[string]string{},
		ActivityEndAt:   map[string]string{},
	}
}

var txNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func TestUpgradeIdempotencyKeyRequired(t *testing.T) {
	f := newTxFixture(txGroup(), nil)
	f.store.SeedUser(42, nil)
	f.ledgerSt.SeedUser(42, 2000, 0)

	_, err := f.svc.Upgrade(context.Background(), 42, 3, DurationMonth, "", txNow)
	if !errors.Is(err, ErrIdempotencyKeyRequired) {
		t.Fatalf("Upgrade(empty key) err = %v, want ErrIdempotencyKeyRequired", err)
	}
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q", got, CodeValidationFailed)
	}
	if got := HTTPStatus(err); got != 422 {
		t.Fatalf("HTTPStatus(err) = %d, want 422", got)
	}
	if f.ledgerSt.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after empty key, want 0", f.ledgerSt.RowCount())
	}
	if v, ok := f.store.VipEndAt(42); ok && v != nil {
		t.Fatalf("vip_end_at = %v after empty key, want unchanged (nil)", *v)
	}
	if got := f.store.GroupIDs(42); len(got) != 0 {
		t.Fatalf("group map = %v after empty key, want empty", got)
	}
}

func TestUpgradeInvalidQuote(t *testing.T) {
	cases := []struct {
		name     string
		group    Group
		groupID  int
		duration string
	}{
		{"unknown duration", txGroup(), 3, "foo"},
		{"group below paid minimum", txGroup(), 2, DurationMonth},
		{"free group price<1", func() Group { g := txGroup(); g.PointsFree = PointsFreeYes; return g }(), 3, DurationMonth},
		{"unpriced tier price<1", func() Group { g := txGroup(); g.PointsMonth = 0; return g }(), 3, DurationMonth},
		{"missing group", txGroup(), 99, DurationMonth},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newTxFixture(c.group, nil)
			f.store.SeedUser(42, nil)
			f.ledgerSt.SeedUser(42, 2000, 0)

			_, err := f.svc.Upgrade(context.Background(), 42, c.groupID, c.duration, "key", txNow)
			if !errors.Is(err, ErrGroupUpgradeInvalid) {
				t.Fatalf("Upgrade err = %v, want ErrGroupUpgradeInvalid", err)
			}
			if got := Code(err); got != CodeGroupUpgradeInvalid {
				t.Fatalf("Code(err) = %q, want %q", got, CodeGroupUpgradeInvalid)
			}
			if got := HTTPStatus(err); got != 422 {
				t.Fatalf("HTTPStatus(err) = %d, want 422", got)
			}
			if f.ledgerSt.RowCount() != 0 {
				t.Fatalf("ledger rows = %d after rejected quote, want 0", f.ledgerSt.RowCount())
			}
			if got := f.store.GroupIDs(42); len(got) != 0 {
				t.Fatalf("group map = %v after rejected quote, want empty", got)
			}
		})
	}
}

func TestUpgradeInsufficientBalance(t *testing.T) {
	f := newTxFixture(txGroup(), nil)
	future := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	f.store.SeedUser(42, &future)
	f.ledgerSt.SeedUser(42, 100, 0) // month costs 2000

	_, err := f.svc.Upgrade(context.Background(), 42, 3, DurationMonth, "key", txNow)
	if err == nil {
		t.Fatal("Upgrade = nil, want insufficient-balance error")
	}
	if got := ledger.Code(err); got != "points_insufficient_balance" {
		t.Fatalf("ledger.Code(err) = %q, want points_insufficient_balance", got)
	}
	// Account unchanged: no ledger row, balance intact, vip_end_at untouched,
	// no group map row.
	if f.ledgerSt.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after insufficient balance, want 0", f.ledgerSt.RowCount())
	}
	if p, _, _ := f.ledgerSt.Account(42); p != 100 {
		t.Fatalf("balance = %d after insufficient balance, want 100", p)
	}
	if v, ok := f.store.VipEndAt(42); !ok || v == nil || !v.Equal(future) {
		t.Fatalf("vip_end_at changed on insufficient balance: ok=%v v=%v", ok, v)
	}
	if got := f.store.GroupIDs(42); len(got) != 0 {
		t.Fatalf("group map = %v after insufficient balance, want empty", got)
	}
}

func TestUpgradeExtendsNotShrinks(t *testing.T) {
	f := newTxFixture(txGroup(), nil)
	// A still-valid future expiry must be extended (顺延), never reset to now.
	future := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	f.store.SeedUser(42, &future)
	f.ledgerSt.SeedUser(42, 2000, 0)

	res, err := f.svc.Upgrade(context.Background(), 42, 3, DurationDay, "key", txNow)
	if err != nil {
		t.Fatalf("Upgrade = %v, want nil", err)
	}
	want := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC) // 12-20 + 1 day
	if !res.VipEndAt.Equal(want) {
		t.Fatalf("VipEndAt = %v, want %v (顺延, never reset to now+1d)", res.VipEndAt, want)
	}
	if res.Points != 100 {
		t.Fatalf("Points = %d, want 100", res.Points)
	}
	if res.GroupID != 3 || res.Duration != DurationDay {
		t.Fatalf("result group/duration = %d/%q, want 3/day", res.GroupID, res.Duration)
	}
	if got := f.store.GroupIDs(42); len(got) != 1 || got[0] != 3 {
		t.Fatalf("group map = %v, want [3]", got)
	}
	// The ledger recorded the day price, not the month price.
	rows := f.ledgerSt.Rows()
	if len(rows) != 1 || rows[0].Delta != -100 || rows[0].BizType != BizTypeGroupUpgrade || rows[0].BizID != "3" {
		t.Fatalf("ledger rows = %+v, want one -100 group_upgrade bizID=3 row", rows)
	}
	if rows[0].Remark != "会员组升级：日卡" {
		t.Fatalf("ledger remark = %q, want 会员组升级：日卡", rows[0].Remark)
	}
}

func TestUpgradeReplayNoReExtend(t *testing.T) {
	hook := &countingHook{}
	f := newTxFixture(txGroup(), hook)
	future := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	f.store.SeedUser(42, &future)
	f.ledgerSt.SeedUser(42, 4000, 0)

	first, err := f.svc.Upgrade(context.Background(), 42, 3, DurationMonth, "client-key-1", txNow)
	if err != nil {
		t.Fatalf("first Upgrade = %v, want nil", err)
	}
	want := time.Date(2027, 1, 19, 0, 0, 0, 0, time.UTC) // 12-20 + 30 days
	if !first.VipEndAt.Equal(want) {
		t.Fatalf("first VipEndAt = %v, want %v", first.VipEndAt, want)
	}

	// Replay the same key: no second deduction, no second extension.
	second, err := f.svc.Upgrade(context.Background(), 42, 3, DurationMonth, "client-key-1", txNow)
	if err != nil {
		t.Fatalf("replay Upgrade = %v, want nil", err)
	}
	if !second.VipEndAt.Equal(want) {
		t.Fatalf("replay VipEndAt = %v, want unchanged %v (no re-extend)", second.VipEndAt, want)
	}
	if second.Points != 2000 {
		t.Fatalf("replay Points = %d, want 2000 (echoed price)", second.Points)
	}
	if f.ledgerSt.RowCount() != 1 {
		t.Fatalf("ledger rows = %d after replay, want 1", f.ledgerSt.RowCount())
	}
	if p, _, _ := f.ledgerSt.Account(42); p != 2000 {
		t.Fatalf("balance = %d after replay, want 2000 (4000-2000)", p)
	}
	if v, _ := f.store.VipEndAt(42); v == nil || !v.Equal(want) {
		t.Fatalf("stored vip_end_at = %v, want %v", v, want)
	}
	// The stored idempotency key is exactly group_upgrade:<uid>:<key>.
	full := ledger.BuildIdempotencyKey(BizTypeGroupUpgrade, 42, "client-key-1")
	if full != "group_upgrade:42:client-key-1" {
		t.Fatalf("full key = %q, want group_upgrade:42:client-key-1", full)
	}
	if e, err := f.ledgerSt.FindByIdempotencyKey(context.Background(), full); err != nil || e == nil {
		t.Fatalf("FindByIdempotencyKey(%q) = %v, %v; want committed row", full, e, err)
	}
	// Commission fired exactly once (fresh only).
	if got := hook.count(); got != 1 {
		t.Fatalf("commission calls = %d, want 1", got)
	}
	if hook.lastID == 0 || hook.lastFee != 2000 {
		t.Fatalf("commission args = (id %d, fee %d), want (id>0, 2000)", hook.lastID, hook.lastFee)
	}
}

func TestUpgradeConcurrentSameKey(t *testing.T) {
	f := newTxFixture(txGroup(), nil)
	future := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	f.store.SeedUser(42, &future)
	f.ledgerSt.SeedUser(42, 2000, 0) // enough for exactly one month

	var wg sync.WaitGroup
	results := make([]UpgradeResult, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.svc.Upgrade(context.Background(), 42, 3, DurationMonth, "same-key", txNow)
		}(i)
	}
	wg.Wait()

	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d Upgrade = %v, want nil", i, errs[i])
		}
	}
	// Exactly one deduction: one ledger row, balance 0, vip extended once.
	if f.ledgerSt.RowCount() != 1 {
		t.Fatalf("ledger rows = %d after concurrent same-key, want 1", f.ledgerSt.RowCount())
	}
	if p, _, _ := f.ledgerSt.Account(42); p != 0 {
		t.Fatalf("balance = %d after concurrent same-key, want 0 (2000-2000)", p)
	}
	want := time.Date(2027, 1, 19, 0, 0, 0, 0, time.UTC) // 12-20 + 30 days, once
	for i := 0; i < 2; i++ {
		if !results[i].VipEndAt.Equal(want) {
			t.Fatalf("goroutine %d VipEndAt = %v, want %v (extended once, not twice)", i, results[i].VipEndAt, want)
		}
	}
	if v, _ := f.store.VipEndAt(42); v == nil || !v.Equal(want) {
		t.Fatalf("stored vip_end_at = %v, want %v", v, want)
	}
}

func TestUpgradeNilCommissionHook(t *testing.T) {
	f := newTxFixture(txGroup(), nil) // nil hook
	f.store.SeedUser(42, nil)
	f.ledgerSt.SeedUser(42, 2000, 0)

	res, err := f.svc.Upgrade(context.Background(), 42, 3, DurationMonth, "key", txNow)
	if err != nil {
		t.Fatalf("Upgrade (nil hook) = %v, want nil", err)
	}
	want := time.Date(2027, 1, 14, 12, 0, 0, 0, time.UTC) // now + 30 days
	if !res.VipEndAt.Equal(want) {
		t.Fatalf("VipEndAt = %v, want %v", res.VipEndAt, want)
	}
}
