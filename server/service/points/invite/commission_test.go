package invite

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

func newCommissionService(t *testing.T, cfg Config) (*InviteCommissionService, *ledger.MemoryStore, *MemoryCommissionStore) {
	t.Helper()
	svc, store := newLedgerSvc()
	cstore := NewMemoryCommissionStore()
	s := NewCommissionService(cstore, svc, func() Config { return cfg })
	return s, store, cstore
}

// stubLedger fails every record with a fixed error, for the strict-error
// propagation test.
type stubLedger struct {
	err error
}

func (s stubLedger) Record(context.Context, int64, string, string, int64, string, string) (*ledger.Entry, error) {
	return nil, s.err
}
func (s stubLedger) RecordNote(context.Context, int64, string, string, string, string) (*ledger.Entry, error) {
	return nil, s.err
}

var _ Ledger = stubLedger{}

// errStore makes BuyerChain fail with a fixed error.
type errStore struct{ err error }

func (e errStore) BuyerChain(context.Context, int64) (PidChain, bool, error) {
	return PidChain{}, false, e.err
}
func (e errStore) FindCommission(context.Context, int64) (CommissionRow, bool, error) {
	return CommissionRow{}, false, nil
}

var _ CommissionStore = errStore{}

func TestDistributeIfEnabledDisabled(t *testing.T) {
	ctx := context.Background()
	s, store, cstore := newCommissionService(t, Config{RewardStatus: false, RewardRatio: 50})
	cstore.SeedChain(2, PidChain{PID: 1})
	store.SeedUser(1, 0, 0)

	if err := s.DistributeIfEnabled(ctx, 2, 100, 200); err != nil {
		t.Fatalf("DistributeIfEnabled: %v", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 when reward_status=false", store.RowCount())
	}
}

func TestDistributeIfEnabledThreeLevels(t *testing.T) {
	ctx := context.Background()
	s, store, cstore := newCommissionService(t, Config{
		RewardStatus: true, RewardRatio: 10, RewardRatio2: 20, RewardRatio3: 5,
	})
	// buyer(4) -> l1(3) -> l2(2) -> l3(1); feePoints 99 → 9 / 19 / 4.
	cstore.SeedChain(4, PidChain{PID: 3, PID2: 2, PID3: 1})
	store.SeedUser(3, 0, 0)
	store.SeedUser(2, 0, 0)
	store.SeedUser(1, 0, 0)

	if err := s.DistributeIfEnabled(ctx, 4, 100, 99); err != nil {
		t.Fatalf("DistributeIfEnabled: %v", err)
	}

	rows := store.Rows()
	if len(rows) != 3 {
		t.Fatalf("ledger rows = %d, want 3", len(rows))
	}
	byUID := map[int64]ledger.Entry{}
	for _, r := range rows {
		byUID[r.UserID] = r
	}
	if got := byUID[3].Delta; got != 9 {
		t.Fatalf("level1 delta = %d, want 9", got)
	}
	if got := byUID[2].Delta; got != 19 {
		t.Fatalf("level2 delta = %d, want 19", got)
	}
	if got := byUID[1].Delta; got != 4 {
		t.Fatalf("level3 delta = %d, want 4", got)
	}
	for _, r := range rows {
		if r.BizType != ledger.BizInviteCommission {
			t.Fatalf("biz_type = %q, want invite_commission", r.BizType)
		}
		if r.BizID != "4" {
			t.Fatalf("biz_id = %q, want buyer id 4", r.BizID)
		}
		if !strings.Contains(r.Remark, "分销佣金：来自会员#4消费99积分") {
			t.Fatalf("remark = %q, want level prefix + 来自会员#4消费99积分", r.Remark)
		}
	}
}

func TestDistributeIfEnabledSkipsEmptyAncestor(t *testing.T) {
	ctx := context.Background()
	s, store, cstore := newCommissionService(t, Config{
		RewardStatus: true, RewardRatio: 10, RewardRatio2: 20, RewardRatio3: 30,
	})
	// inviter(1) has no upstream: pid_2 = pid_3 = 0 → only level 1 awarded.
	cstore.SeedChain(4, PidChain{PID: 1})
	store.SeedUser(1, 0, 0)

	if err := s.DistributeIfEnabled(ctx, 4, 100, 100); err != nil {
		t.Fatalf("DistributeIfEnabled: %v", err)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 (level1 only)", store.RowCount())
	}
	if got := store.Rows()[0].Delta; got != 10 {
		t.Fatalf("delta = %d, want 10", got)
	}
}

func TestDistributeIfEnabledSkipsDanglingAncestor(t *testing.T) {
	ctx := context.Background()
	s, store, cstore := newCommissionService(t, Config{
		RewardStatus: true, RewardRatio: 10, RewardRatio2: 20, RewardRatio3: 30,
	})
	// pid_2 = 999 points to a deleted account; the credit to it hits not_found
	// and must be swallowed, with levels 1 and 3 still awarded.
	cstore.SeedChain(4, PidChain{PID: 3, PID2: 999, PID3: 1})
	store.SeedUser(3, 0, 0)
	store.SeedUser(1, 0, 0)
	// account 999 deliberately not seeded.

	if err := s.DistributeIfEnabled(ctx, 4, 100, 100); err != nil {
		t.Fatalf("DistributeIfEnabled: %v", err)
	}
	rows := store.Rows()
	if len(rows) != 2 {
		t.Fatalf("ledger rows = %d, want 2 (levels 1 and 3)", len(rows))
	}
	uids := map[int64]bool{}
	for _, r := range rows {
		uids[r.UserID] = true
	}
	if !uids[3] || !uids[1] || uids[999] {
		t.Fatalf("credited uids = %v, want {1,3}", uids)
	}
}

func TestDistributeIfEnabledIdempotentReplay(t *testing.T) {
	ctx := context.Background()
	s, store, cstore := newCommissionService(t, Config{
		RewardStatus: true, RewardRatio: 50,
	})
	cstore.SeedChain(4, PidChain{PID: 3})
	store.SeedUser(3, 0, 0)

	if err := s.DistributeIfEnabled(ctx, 4, 100, 10); err != nil {
		t.Fatalf("first DistributeIfEnabled: %v", err)
	}
	if err := s.DistributeIfEnabled(ctx, 4, 100, 10); err != nil {
		t.Fatalf("second DistributeIfEnabled: %v", err)
	}

	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 (same sourceLedgerID replays)", store.RowCount())
	}
	points, _, _ := store.Account(3)
	if points != 5 {
		t.Fatalf("ancestor points = %d, want 5 (single credit, not doubled)", points)
	}
}

func TestDistributeIfEnabledZeroFeePoints(t *testing.T) {
	ctx := context.Background()
	s, store, cstore := newCommissionService(t, Config{RewardStatus: true, RewardRatio: 50})
	cstore.SeedChain(4, PidChain{PID: 3})
	store.SeedUser(3, 0, 0)

	if err := s.DistributeIfEnabled(ctx, 4, 100, 0); err != nil {
		t.Fatalf("DistributeIfEnabled: %v", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 for feePoints <= 0", store.RowCount())
	}
}

func TestDistributeIfEnabledBuyerMissing(t *testing.T) {
	ctx := context.Background()
	s, store, _ := newCommissionService(t, Config{RewardStatus: true, RewardRatio: 50})
	// no chain seeded → buyer missing → no-op, no error.

	if err := s.DistributeIfEnabled(ctx, 404, 100, 100); err != nil {
		t.Fatalf("DistributeIfEnabled: %v", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 when buyer missing", store.RowCount())
	}
}

func TestDistributeIfEnabledPropagatesStoreError(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("db down")
	s := NewCommissionService(errStore{err: boom}, stubLedger{}, func() Config {
		return Config{RewardStatus: true, RewardRatio: 50}
	})

	if err := s.DistributeIfEnabled(ctx, 4, 100, 100); !errors.Is(err, boom) {
		t.Fatalf("DistributeIfEnabled err = %v, want %v", err, boom)
	}
}

func TestDistributeIfEnabledPropagatesLedgerError(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("ledger write failed")
	s := NewCommissionService(NewMemoryCommissionStore(), stubLedger{err: boom}, func() Config {
		return Config{RewardStatus: true, RewardRatio: 50}
	})
	// seed a chain so the flow reaches the ledger call.
	s.store.(*MemoryCommissionStore).SeedChain(4, PidChain{PID: 3})

	if err := s.DistributeIfEnabled(ctx, 4, 100, 100); !errors.Is(err, boom) {
		t.Fatalf("DistributeIfEnabled err = %v, want %v (non-not-found ledger error must propagate)", err, boom)
	}
}

// --- Reversal ---------------------------------------------------------------

func TestReverseRecordsNegativeRow(t *testing.T) {
	ctx := context.Background()
	svc, store := newLedgerSvc()
	cstore := NewMemoryCommissionStore()
	s := NewCommissionService(cstore, svc, defaultConfig)

	// Seed the original commission: ancestor(1) credited 20 by buyer(2).
	store.SeedUser(1, 20, 0)
	cstore.SeedCommission(55, CommissionRow{UserID: 1, Points: 20, BizID: "2"})

	if err := s.Reverse(ctx, 55); err != nil {
		t.Fatalf("Reverse: %v", err)
	}

	points, _, _ := store.Account(1)
	if points != 0 {
		t.Fatalf("ancestor points = %d, want 0 after reversal", points)
	}

	var reversal *ledger.Entry
	for _, r := range store.Rows() {
		if r.BizType == ledger.BizInviteCommissionReversal {
			reversal = &r
		}
	}
	if reversal == nil {
		t.Fatal("no invite_commission_reversal row written")
	}
	if reversal.Delta >= 0 {
		t.Fatalf("reversal delta = %d, must be negative (no positive row)", reversal.Delta)
	}
	if reversal.Delta != -20 {
		t.Fatalf("reversal delta = %d, want -20", reversal.Delta)
	}
	if reversal.BizID != "2" {
		t.Fatalf("reversal biz_id = %q, want original 2", reversal.BizID)
	}
}

func TestReverseNotFound(t *testing.T) {
	ctx := context.Background()
	svc, store := newLedgerSvc()
	cstore := NewMemoryCommissionStore()
	s := NewCommissionService(cstore, svc, defaultConfig)

	store.SeedUser(1, 0, 0)

	// Missing id.
	if err := s.Reverse(ctx, 999); ledger.Code(err) != "not_found" {
		t.Fatalf("Reverse(missing) = %v, want not_found", err)
	}
	// The store only ever returns commission rows, so a non-commission id is
	// indistinguishable from a missing id (both not_found) — assert the store
	// contract holds by confirming no row was written.
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0", store.RowCount())
	}
}

func TestReverseInsufficientBalance(t *testing.T) {
	ctx := context.Background()
	svc, store := newLedgerSvc()
	cstore := NewMemoryCommissionStore()
	s := NewCommissionService(cstore, svc, defaultConfig)

	// Ancestor already spent the 20 commission: balance 0.
	store.SeedUser(1, 0, 0)
	cstore.SeedCommission(55, CommissionRow{UserID: 1, Points: 20, BizID: "2"})

	if err := s.Reverse(ctx, 55); ledger.Code(err) != "points_insufficient_balance" {
		t.Fatalf("Reverse err = %v, want points_insufficient_balance", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 (no reversal row on insufficient balance)", store.RowCount())
	}
	points, _, _ := store.Account(1)
	if points != 0 {
		t.Fatalf("ancestor points = %d, want 0 (never negative)", points)
	}
}
