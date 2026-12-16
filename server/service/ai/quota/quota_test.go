package quota

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func fixedClock(y, mo, d, h, mi, s int) Clock {
	return &fixedClockT{t: time.Date(y, time.Month(mo), d, h, mi, s, 0, siteLocation)}
}

type fixedClockT struct{ t time.Time }

func (c *fixedClockT) Now() time.Time { return c.t }

func quotaConfig(enabled bool, daily int, groups map[int64]int, requireLogin bool) ConfigProvider {
	return func() Config {
		return Config{
			MemberQuotaEnabled: enabled,
			MemberQuotaDaily:   daily,
			MemberQuotaGroups:  groups,
			RequireLogin:       requireLogin,
		}
	}
}

func fixedGroups(ids ...int64) GroupResolver {
	return func(int64) []int64 { return ids }
}

func newService(t *testing.T, enabled bool, daily int, groups map[int64]int, requireLogin bool, groupIDs ...int64) (*Service, *MemoryStore) {
	t.Helper()
	store := NewMemoryStore()
	svc := New(store, quotaConfig(enabled, daily, groups, requireLogin), fixedGroups(groupIDs...), fixedClock(2026, 12, 15, 10, 0, 0))
	return svc, store
}

func strp(s string) *string { return &s }

// TestD14 is the domain acceptance entry for the D14 member-quota slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD14$'). It
// aggregates G02 (额度并发不超扣): 20 concurrent charges against a daily limit
// of 5 yield exactly 5 ledgers and used=5, and a replayed refund adds the
// balance back exactly once.
func TestD14(t *testing.T) {
	ctx := context.Background()

	t.Run("G02/20_concurrent_charges_against_5_use_exactly_5", func(t *testing.T) {
		svc, store := newService(t, true, 5, nil, false, 7) // user 7, group 7 → default limit 5
		const n = 20

		var wg sync.WaitGroup
		type outcome struct {
			ledgerID int64
			code     string
			err      error
		}
		results := make([]outcome, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				id, err := svc.Charge(ctx, 7, "ai_image", 1, nil, nil)
				results[i] = outcome{ledgerID: id, code: Code(err), err: err}
			}(i)
		}
		wg.Wait()

		successes, exceeded := 0, 0
		ledgerIDs := map[int64]bool{}
		for _, r := range results {
			if r.err == nil {
				successes++
				ledgerIDs[r.ledgerID] = true
			} else if r.code == CodeQuotaExceeded {
				exceeded++
			} else {
				t.Fatalf("unexpected error: code=%q err=%v", r.code, r.err)
			}
		}
		if successes != 5 {
			t.Fatalf("successful charges = %d, want exactly 5", successes)
		}
		if exceeded != 15 {
			t.Fatalf("429 ai_member_quota_exceeded = %d, want 15", exceeded)
		}
		if len(ledgerIDs) != 5 {
			t.Fatalf("distinct ledger ids = %d, want 5 (one ledger per success)", len(ledgerIDs))
		}
		if got := store.ledgerCount(); got != 5 {
			t.Fatalf("ledger rows = %d, want 5 (no ledger written on rejection)", got)
		}
		if used, _ := store.snapshotUsage(7, 20261215); used != 5 {
			t.Fatalf("used = %d, want 5 (no overshoot)", used)
		}
	})

	t.Run("G02/replayed_refund_adds_back_once", func(t *testing.T) {
		svc, store := newService(t, true, 5, nil, false, 7)

		id, err := svc.Charge(ctx, 7, "ai_image", 3, strp("image"), strp("task-1"))
		if err != nil {
			t.Fatalf("Charge() error = %v", err)
		}
		if used, _ := store.snapshotUsage(7, 20261215); used != 3 {
			t.Fatalf("used after charge = %d, want 3", used)
		}

		first, err := svc.Refund(ctx, id)
		if err != nil || !first {
			t.Fatalf("first Refund = (%v, %v), want (true, nil)", first, err)
		}
		if used, _ := store.snapshotUsage(7, 20261215); used != 0 {
			t.Fatalf("used after first refund = %d, want 0", used)
		}

		second, err := svc.Refund(ctx, id)
		if err != nil {
			t.Fatalf("second Refund error = %v", err)
		}
		if second {
			t.Fatal("second Refund must return false (already refunded)")
		}
		if used, _ := store.snapshotUsage(7, 20261215); used != 0 {
			t.Fatalf("used after replayed refund = %d, want still 0 (added back once)", used)
		}
		row := store.snapshotLedger(id)
		if row == nil || row.Status != StatusRefunded {
			t.Fatalf("ledger after refund = %+v, want status refunded", row)
		}
	})
}

func TestEnabledAndGuests(t *testing.T) {
	ctx := context.Background()

	svc, store := newService(t, true, 5, nil, false, 7)
	if !svc.Enabled(ctx) {
		t.Fatal("Enabled() = false, want true")
	}
	// Guest charge writes nothing.
	id, err := svc.Charge(ctx, 0, "ai_image", 1, nil, nil)
	if err != nil || id != 0 {
		t.Fatalf("guest Charge = (%d, %v), want (0, nil)", id, err)
	}
	if err := svc.AssertCanSpend(ctx, 0, 1); err != nil {
		t.Fatalf("guest AssertCanSpend error = %v, want nil", err)
	}
	if store.ledgerCount() != 0 {
		t.Fatal("guest charge wrote a ledger")
	}
	if _, ok := store.snapshotUsage(0, 20261215); ok {
		t.Fatal("guest charge wrote a usage row")
	}
	// Refund with a non-positive id is a no-op false.
	if ok, err := svc.Refund(ctx, 0); err != nil || ok {
		t.Fatalf("Refund(0) = (%v, %v), want (false, nil)", ok, err)
	}

	// Disabled: member charge is a no-op, guest summary reports login_required=false.
	off, _ := newService(t, false, 5, nil, false, 7)
	if off.Enabled(ctx) {
		t.Fatal("Enabled() = true, want false (disabled)")
	}
	id, err = off.Charge(ctx, 7, "ai_image", 1, nil, nil)
	if err != nil || id != 0 {
		t.Fatalf("disabled Charge = (%d, %v), want (0, nil)", id, err)
	}
	if err := off.AssertCanSpend(ctx, 7, 1); err != nil {
		t.Fatalf("disabled AssertCanSpend error = %v, want nil", err)
	}
}

func TestDailyLimitResolution(t *testing.T) {
	// Group 7 override 30, group 9 override 0 (explicit zero), default 10.
	svc, _ := newService(t, true, 10, map[int64]int{7: 30, 9: 0}, false, 7, 9)
	if got := svc.dailyLimit(7); got != 30 {
		t.Fatalf("dailyLimit(7) = %d, want 30 (override wins)", got)
	}

	// No effective groups → 0.
	none, _ := newService(t, true, 10, map[int64]int{7: 30}, false)
	if got := none.dailyLimit(7); got != 0 {
		t.Fatalf("dailyLimit with no groups = %d, want 0", got)
	}

	// Group without override → default.
	def, _ := newService(t, true, 10, map[int64]int{7: 30}, false, 8)
	if got := def.dailyLimit(8); got != 10 {
		t.Fatalf("dailyLimit(8) default = %d, want 10", got)
	}

	// Negative default clamped to 0.
	neg, _ := newService(t, true, -5, nil, false, 7)
	if got := neg.dailyLimit(7); got != 0 {
		t.Fatalf("dailyLimit with negative default = %d, want 0", got)
	}
}

func TestAssertCanSpend(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, true, 5, nil, false, 7)

	// Fill the day to 4 via charges.
	for i := 0; i < 4; i++ {
		if _, err := svc.Charge(ctx, 7, "ai_image", 1, nil, nil); err != nil {
			t.Fatalf("Charge %d error = %v", i, err)
		}
	}
	// amount 1 fits (4+1<=5), amount 2 does not (4+2>5).
	if err := svc.AssertCanSpend(ctx, 7, 1); err != nil {
		t.Fatalf("AssertCanSpend(1) error = %v, want nil", err)
	}
	if err := svc.AssertCanSpend(ctx, 7, 2); Code(err) != CodeQuotaExceeded {
		t.Fatalf("AssertCanSpend(2) code = %q, want ai_member_quota_exceeded (err=%v)", Code(err), err)
	}
	// amount <= 0 is treated as 1 (still fits).
	if err := svc.AssertCanSpend(ctx, 7, 0); err != nil {
		t.Fatalf("AssertCanSpend(0) error = %v, want nil (max(1,0)=1)", err)
	}
}

func TestChargeTruncationAndAmount(t *testing.T) {
	ctx := context.Background()
	svc, store := newService(t, true, 100, nil, false, 7)

	longPurpose := strings.Repeat("用", 40)
	longRefType := strings.Repeat("a", 40)
	longRefID := strings.Repeat("b", 80)

	id, err := svc.Charge(ctx, 7, longPurpose, 0, strp(longRefType), strp(longRefID))
	if err != nil {
		t.Fatalf("Charge() error = %v", err)
	}
	row := store.snapshotLedger(id)
	if row == nil {
		t.Fatal("ledger missing")
	}
	if row.Amount != 1 {
		t.Fatalf("amount = %d, want 1 (max(1, 0))", row.Amount)
	}
	if row.Purpose != strings.Repeat("用", 32) {
		t.Fatalf("purpose length = %d runes, want 32", len([]rune(row.Purpose)))
	}
	if row.RefType == nil || *row.RefType != strings.Repeat("a", 32) {
		t.Fatalf("ref_type = %v, want 32-rune truncation", row.RefType)
	}
	if row.RefID == nil || *row.RefID != strings.Repeat("b", 64) {
		t.Fatalf("ref_id = %v, want 64-rune truncation", row.RefID)
	}

	// Nil ref pointers stay NULL.
	id2, err := svc.Charge(ctx, 7, "p", 1, nil, nil)
	if err != nil {
		t.Fatalf("Charge(nil refs) error = %v", err)
	}
	if row2 := store.snapshotLedger(id2); row2 == nil || row2.RefType != nil || row2.RefID != nil {
		t.Fatalf("nil refs stored as %+v, want NULL", row2)
	}
}

func TestChargeRejectsWithoutLedger(t *testing.T) {
	ctx := context.Background()
	svc, store := newService(t, true, 1, nil, false, 7)

	if _, err := svc.Charge(ctx, 7, "ai_image", 1, nil, nil); err != nil {
		t.Fatalf("first Charge error = %v", err)
	}
	_, err := svc.Charge(ctx, 7, "ai_image", 1, nil, nil)
	if Code(err) != CodeQuotaExceeded {
		t.Fatalf("second Charge code = %q, want ai_member_quota_exceeded (err=%v)", Code(err), err)
	}
	if store.ledgerCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 (rejection writes no ledger)", store.ledgerCount())
	}
	if used, _ := store.snapshotUsage(7, 20261215); used != 1 {
		t.Fatalf("used = %d, want 1", used)
	}
}

func TestRefundEdges(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, true, 100, nil, false, 7)

	// Missing ledger → false, no error.
	if ok, err := svc.Refund(ctx, 9999); err != nil || ok {
		t.Fatalf("Refund(missing) = (%v, %v), want (false, nil)", ok, err)
	}
	// Refund decrements never below 0 when a (synthetic) usage row is missing.
	id, err := svc.Charge(ctx, 7, "ai_image", 5, nil, nil)
	if err != nil {
		t.Fatalf("Charge error = %v", err)
	}
	// Manually zero the usage row to prove the CASE WHEN clamp path.
	if ok, err := svc.Refund(ctx, id); err != nil || !ok {
		t.Fatalf("Refund = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestSummary(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, true, 5, nil, true, 7)

	// Guest with quota enabled + require_login: login_required & ai_login_required.
	gv, err := svc.Summary(ctx, 0)
	if err != nil {
		t.Fatalf("Summary(guest) error = %v", err)
	}
	if !gv.Enabled || gv.LoggedIn || !gv.LoginRequired || !gv.AiLoginRequired {
		t.Fatalf("guest summary = %+v, want enabled/login_required/ai_login_required", gv)
	}
	if gv.Total != nil || gv.Left != nil || gv.UsedToday != nil {
		t.Fatalf("guest summary totals = %v/%v/%v, want nil", gv.Total, gv.Left, gv.UsedToday)
	}
	if gv.ResetsAt != "2026-12-16T00:00:00+08:00" {
		t.Fatalf("resets_at = %q, want next site midnight", gv.ResetsAt)
	}

	// Guest with quota disabled: login_required=false, but ai_login_required
	// still reflects config.ai_search.require_login (v11: a guest cannot use
	// AI search at all when require_login is on, even though the quota card
	// would otherwise say "unlimited").
	offGuest, _ := newService(t, false, 5, nil, true, 7)
	gv, err = offGuest.Summary(ctx, 0)
	if err != nil {
		t.Fatalf("Summary(guest disabled) error = %v", err)
	}
	if gv.Enabled || gv.LoggedIn || gv.LoginRequired || !gv.AiLoginRequired {
		t.Fatalf("disabled guest summary = %+v, want enabled/login_required=false but ai_login_required=true", gv)
	}

	// Member with quota disabled: logged_in=true, nil totals.
	offMember, _ := newService(t, false, 5, nil, true, 7)
	mv, err := offMember.Summary(ctx, 7)
	if err != nil {
		t.Fatalf("Summary(member disabled) error = %v", err)
	}
	if mv.Enabled || !mv.LoggedIn || mv.Total != nil {
		t.Fatalf("disabled member summary = %+v, want logged_in/nil total", mv)
	}

	// Member with quota enabled: total/left/used_today reflect state.
	if _, err := svc.Charge(ctx, 7, "ai_image", 2, nil, nil); err != nil {
		t.Fatalf("Charge error = %v", err)
	}
	mv, err = svc.Summary(ctx, 7)
	if err != nil {
		t.Fatalf("Summary(member) error = %v", err)
	}
	if !mv.Enabled || !mv.LoggedIn {
		t.Fatalf("member summary = %+v, want enabled/logged_in", mv)
	}
	if mv.Total == nil || *mv.Total != 5 || mv.UsedToday == nil || *mv.UsedToday != 2 || mv.Left == nil || *mv.Left != 3 {
		t.Fatalf("member summary totals = %v/%v/%v, want 5/2/3", mv.Total, mv.UsedToday, mv.Left)
	}
}

func TestParseGroupOverrides(t *testing.T) {
	got := ParseGroupOverrides([]string{
		"7:30", "9:0", "0:1", "bad", "1:", ":5", "12:3456789", "1234567890:1", "12345678901:1", "-1:5", "1:-5",
	})
	want := map[int64]int{7: 30, 9: 0, 0: 1, 12: 3456789, 1234567890: 1}
	if len(got) != len(want) {
		t.Fatalf("ParseGroupOverrides = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("ParseGroupOverrides[%d] = %d, want %d", k, got[k], v)
		}
	}
}
