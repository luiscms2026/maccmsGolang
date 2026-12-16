package invite

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
)

func newMilestoneService(t *testing.T, granter GroupGranter) (*InviteMilestoneService, *ledger.MemoryStore, *MemoryMilestoneStore) {
	t.Helper()
	svc, store := newLedgerSvc()
	mstore := NewMemoryMilestoneStore()
	s := NewMilestoneService(mstore, svc, granter)
	return s, store, mstore
}

func TestDecodeTiers(t *testing.T) {
	valid := `[{"count":1,"group_id":0,"duration":"day","points":100},{"count":2,"group_id":3,"duration":"week","points":0}]`
	tiers := DecodeTiers(valid)
	if len(tiers) != 2 {
		t.Fatalf("DecodeTiers len = %d, want 2", len(tiers))
	}
	if tiers[0].Count != 1 || tiers[0].Points != 100 || tiers[0].GroupID != 0 {
		t.Fatalf("tier0 = %+v", tiers[0])
	}
	if tiers[1].GroupID != 3 || tiers[1].Duration != "week" {
		t.Fatalf("tier1 = %+v", tiers[1])
	}

	if got := DecodeTiers("not json"); got != nil {
		t.Fatalf("DecodeTiers(invalid json) = %v, want nil", got)
	}
	if got := DecodeTiers(`{"count":1}`); got != nil {
		t.Fatalf("DecodeTiers(non-array) = %v, want nil", got)
	}
	// Ill-shaped tier (missing duration, wrong types) is skipped individually.
	got := DecodeTiers(`[{"count":"x","group_id":0,"duration":"day","points":1},{"count":1,"group_id":0,"duration":"day","points":2}]`)
	if len(got) != 1 || got[0].Count != 1 {
		t.Fatalf("DecodeTiers(mixed) = %v, want only the valid tier", got)
	}
}

func TestApplyIfEligibleSingleTierPoints(t *testing.T) {
	ctx := context.Background()
	s, store, mstore := newMilestoneService(t, nil)
	store.SeedUser(1, 0, 0)
	mstore.SeedState(1, InviteState{InviteCount: 1, RewardLevel: 0})

	granted, err := s.ApplyIfEligible(ctx, 1, `[{"count":1,"group_id":0,"duration":"day","points":100}]`)
	if err != nil {
		t.Fatalf("ApplyIfEligible: %v", err)
	}
	if len(granted) != 1 || granted[0].Points != 100 {
		t.Fatalf("granted = %+v, want one 100-point tier", granted)
	}

	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}
	row := store.Rows()[0]
	if row.BizType != ledger.BizInviteMilestone || row.Delta != 100 || row.BizID != "" {
		t.Fatalf("row = %+v, want invite_milestone +100 biz_id empty", row)
	}

	state, _ := mstore.State(1)
	if state.RewardLevel != 1 {
		t.Fatalf("reward_level = %d, want 1", state.RewardLevel)
	}
}

func TestApplyIfEligibleSkipsBelowLevel(t *testing.T) {
	ctx := context.Background()
	s, store, mstore := newMilestoneService(t, nil)
	store.SeedUser(1, 0, 0)
	// Already at level 1; tier count=1 must not re-fire even though invite_count=2.
	mstore.SeedState(1, InviteState{InviteCount: 2, RewardLevel: 1})

	granted, err := s.ApplyIfEligible(ctx, 1, `[{"count":1,"group_id":0,"duration":"day","points":100}]`)
	if err != nil {
		t.Fatalf("ApplyIfEligible: %v", err)
	}
	if len(granted) != 0 {
		t.Fatalf("granted = %+v, want empty", granted)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0", store.RowCount())
	}
}

func TestApplyIfEligibleMultiTier(t *testing.T) {
	ctx := context.Background()
	s, store, mstore := newMilestoneService(t, nil)
	store.SeedUser(1, 0, 0)
	mstore.SeedState(1, InviteState{InviteCount: 2, RewardLevel: 0})

	granted, err := s.ApplyIfEligible(ctx, 1,
		`[{"count":1,"group_id":0,"duration":"day","points":10},{"count":2,"group_id":0,"duration":"day","points":20}]`)
	if err != nil {
		t.Fatalf("ApplyIfEligible: %v", err)
	}
	if len(granted) != 2 {
		t.Fatalf("granted len = %d, want 2", len(granted))
	}
	if store.RowCount() != 2 {
		t.Fatalf("ledger rows = %d, want 2", store.RowCount())
	}
	rows := store.Rows()
	if rows[0].Delta != 10 || rows[1].Delta != 20 {
		t.Fatalf("deltas = [%d %d], want [10 20]", rows[0].Delta, rows[1].Delta)
	}
	state, _ := mstore.State(1)
	if state.RewardLevel != 2 {
		t.Fatalf("reward_level = %d, want 2", state.RewardLevel)
	}
}

func TestApplyIfEligibleReplayIdempotent(t *testing.T) {
	ctx := context.Background()
	s, store, mstore := newMilestoneService(t, nil)
	store.SeedUser(1, 0, 0)
	mstore.SeedState(1, InviteState{InviteCount: 1, RewardLevel: 0})

	if _, err := s.ApplyIfEligible(ctx, 1, `[{"count":1,"group_id":0,"duration":"day","points":40}]`); err != nil {
		t.Fatalf("first ApplyIfEligible: %v", err)
	}
	// Simulate a re-trigger: reward_level reset to 0 (data inconsistency), but
	// the ledger's unique idempotency key `tier:1` must prevent a second row.
	mstore.SeedState(1, InviteState{InviteCount: 1, RewardLevel: 0})

	granted, err := s.ApplyIfEligible(ctx, 1, `[{"count":1,"group_id":0,"duration":"day","points":40}]`)
	if err != nil {
		t.Fatalf("second ApplyIfEligible: %v", err)
	}
	if len(granted) != 0 {
		t.Fatalf("granted = %+v, want empty (replayed points are not re-granted)", granted)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 (replay)", store.RowCount())
	}
	points, _, _ := store.Account(1)
	if points != 40 {
		t.Fatalf("points = %d, want 40 (single credit)", points)
	}
}

func TestApplyIfEligibleGroupGrant(t *testing.T) {
	ctx := context.Background()
	granter := NewMemoryGroupGranter()
	granter.SeedGroup(3, "VIP会员")
	s, store, mstore := newMilestoneService(t, granter)
	store.SeedUser(1, 0, 0)
	mstore.SeedState(1, InviteState{InviteCount: 1, RewardLevel: 0})

	granted, err := s.ApplyIfEligible(ctx, 1, `[{"count":1,"group_id":3,"duration":"day","points":0}]`)
	if err != nil {
		t.Fatalf("ApplyIfEligible: %v", err)
	}
	if len(granted) != 1 || granted[0].GroupID != 3 || granted[0].GroupName != "VIP会员" {
		t.Fatalf("granted = %+v, want group 3 VIP会员", granted)
	}

	// Exactly one zero-delta note row (the VIP grant writes no points).
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 note row", store.RowCount())
	}
	row := store.Rows()[0]
	if row.Delta != 0 || row.BizType != ledger.BizInviteMilestone {
		t.Fatalf("row = %+v, want 0-delta invite_milestone note", row)
	}
	// day → 1 day in the note.
	if row.Remark != "邀请满1人赠送会员：VIP会员 1天" {
		t.Fatalf("remark = %q", row.Remark)
	}
}

func TestApplyIfEligibleGroupDisabled(t *testing.T) {
	ctx := context.Background()
	granter := NewMemoryGroupGranter()
	granter.FailGroup(3, upgrade.ErrGroupUpgradeInvalid)
	s, store, mstore := newMilestoneService(t, granter)
	store.SeedUser(1, 0, 0)
	mstore.SeedState(1, InviteState{InviteCount: 1, RewardLevel: 0})

	// points=30 still awarded; group part skipped; reward_level still advances.
	granted, err := s.ApplyIfEligible(ctx, 1, `[{"count":1,"group_id":3,"duration":"day","points":30}]`)
	if err != nil {
		t.Fatalf("ApplyIfEligible: %v", err)
	}
	if len(granted) != 1 || granted[0].Points != 30 || granted[0].GroupID != 0 {
		t.Fatalf("granted = %+v, want points-only tier", granted)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 (points row only)", store.RowCount())
	}
	if store.Rows()[0].Delta != 30 {
		t.Fatalf("delta = %d, want 30", store.Rows()[0].Delta)
	}
	state, _ := mstore.State(1)
	if state.RewardLevel != 1 {
		t.Fatalf("reward_level = %d, want 1", state.RewardLevel)
	}
}

func TestApplyIfEligibleMissingInviter(t *testing.T) {
	ctx := context.Background()
	s, store, _ := newMilestoneService(t, nil)
	store.SeedUser(1, 0, 0)
	// no state seeded → inviter missing → empty result, no error.

	granted, err := s.ApplyIfEligible(ctx, 1, `[{"count":1,"group_id":0,"duration":"day","points":40}]`)
	if err != nil {
		t.Fatalf("ApplyIfEligible: %v", err)
	}
	if len(granted) != 0 {
		t.Fatalf("granted = %+v, want empty", granted)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0", store.RowCount())
	}
}
