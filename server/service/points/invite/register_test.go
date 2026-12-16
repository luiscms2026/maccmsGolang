package invite

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

func TestRegisterRewardCreditsInviter(t *testing.T) {
	ctx := context.Background()
	svc, store := newLedgerSvc()
	store.SeedUser(7, 0, 0)
	s := NewRegisterRewardService(svc, func() Config { return Config{InviteRegPoints: 15} })

	entry, err := s.RegisterReward(ctx, 7, 8)
	if err != nil {
		t.Fatalf("RegisterReward: %v", err)
	}
	if entry.IdempotentReplay {
		t.Fatal("first reward must not be a replay")
	}
	if entry.Delta != 15 || entry.BizType != ledger.BizInviteRegister || entry.BizID != "8" {
		t.Fatalf("entry = %+v, want delta=15 biz_type=invite_register biz_id=8", entry)
	}

	points, _, _ := store.Account(7)
	if points != 15 {
		t.Fatalf("inviter points = %d, want 15", points)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}
}

func TestRegisterRewardZeroPoints(t *testing.T) {
	ctx := context.Background()
	svc, store := newLedgerSvc()
	store.SeedUser(7, 0, 0)
	s := NewRegisterRewardService(svc, func() Config { return Config{InviteRegPoints: 0} })

	entry, err := s.RegisterReward(ctx, 7, 8)
	if err != nil {
		t.Fatalf("RegisterReward: %v", err)
	}
	if entry != nil {
		t.Fatalf("entry = %+v, want nil for 0 points", entry)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0", store.RowCount())
	}
}

func TestRegisterRewardReplaySingleRow(t *testing.T) {
	ctx := context.Background()
	svc, store := newLedgerSvc()
	store.SeedUser(7, 0, 0)
	s := NewRegisterRewardService(svc, func() Config { return Config{InviteRegPoints: 10} })

	if _, err := s.RegisterReward(ctx, 7, 8); err != nil {
		t.Fatalf("first RegisterReward: %v", err)
	}
	second, err := s.RegisterReward(ctx, 7, 8)
	if err != nil {
		t.Fatalf("second RegisterReward: %v", err)
	}
	if !second.IdempotentReplay {
		t.Fatal("second RegisterReward must replay, not re-credit")
	}

	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 (same invitee replays)", store.RowCount())
	}
	points, _, _ := store.Account(7)
	if points != 10 {
		t.Fatalf("inviter points = %d, want 10 (not doubled)", points)
	}
}

func TestRegisterRewardDistinctInvitees(t *testing.T) {
	ctx := context.Background()
	svc, store := newLedgerSvc()
	store.SeedUser(7, 0, 0)
	s := NewRegisterRewardService(svc, func() Config { return Config{InviteRegPoints: 10} })

	if _, err := s.RegisterReward(ctx, 7, 8); err != nil {
		t.Fatalf("RegisterReward(8): %v", err)
	}
	if _, err := s.RegisterReward(ctx, 7, 9); err != nil {
		t.Fatalf("RegisterReward(9): %v", err)
	}

	if store.RowCount() != 2 {
		t.Fatalf("ledger rows = %d, want 2 (distinct invitees)", store.RowCount())
	}
	points, _, _ := store.Account(7)
	if points != 20 {
		t.Fatalf("inviter points = %d, want 20", points)
	}
}
