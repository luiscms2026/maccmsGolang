// Package t41_test provides the D08 「VIP 过期时点与组回退规则」 cross-package
// integration (联调) tests: they drive the read-only member/vip module through
// the Resolver wiring in this package and assert the read-time verdicts stay
// consistent across the three v11 entry points on the same synthetic facts.
//
// This slice does not re-test the individual vip functions (their per-function
// unit tests live in service/member/vip) and does not re-wire the member/groups
// Service (that is w6/t14). It pins only what the wave-5 slice left as 待联调
// and what no other package owns: the sort-carrying primary-group read, and the
// cross-entry agreement between effective groups, the primary label and the
// expire-vip selection.
//
// All data is synthetic; no database, network or external service is touched.
package t41

import (
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
)

// ts parses a `Y-m-d H:i:s` value into a second-precision UTC instant.
func ts(v string) time.Time {
	t, err := time.Parse(DateTimeLayout, v)
	if err != nil {
		panic(err)
	}
	return t
}

func wantGroupIDs(t *testing.T, got, want []uint16) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("group ids = %v, want %v", got, want)
	}
}

func wantUserIDs(t *testing.T, got, want []uint32) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("user ids = %v, want %v", got, want)
	}
}

// TestPrimaryGroupSortAndExpiryFallback pins the one path only this slice
// wires: the sort-carrying primary-group read (v11 UserAccessService::
// primaryGroupId). The primary row is the smallest sort (0), and when that
// paid group's VIP has expired the label falls back to the default group 2 —
// not to any other surviving effective group.
func TestPrimaryGroupSortAndExpiryFallback(t *testing.T) {
	now := ts("2026-12-15 12:00:00")
	f := NewFixture()
	// paid primary (sort 0) + free secondary (sort 1), stored in PK order.
	f.SetMappings(7, []vip.Mapping{{GroupID: 3, Sort: 0}, {GroupID: 2, Sort: 1}})
	r := NewResolver(f)

	t.Run("active_vip_keeps_paid_primary", func(t *testing.T) {
		f.SetVipEndAt(7, ts("2026-12-15 12:00:01"))
		if got := r.PrimaryGroupID(7, now); got != 3 {
			t.Fatalf("PrimaryGroupID = %d, want 3", got)
		}
	})

	t.Run("expired_vip_falls_back_to_default", func(t *testing.T) {
		f.SetVipEndAt(7, ts("2026-12-15 11:59:59"))
		if got := r.PrimaryGroupID(7, now); got != vip.DefaultGroupID {
			t.Fatalf("PrimaryGroupID = %d, want default %d", got, vip.DefaultGroupID)
		}
	})

	t.Run("null_vip_falls_back_to_default", func(t *testing.T) {
		f.SetVipEndAt(7, time.Time{}) // NULL
		if got := r.PrimaryGroupID(7, now); got != vip.DefaultGroupID {
			t.Fatalf("PrimaryGroupID = %d, want default %d", got, vip.DefaultGroupID)
		}
	})
}

// TestReadTimeConsistencyAcrossEntryPoints feeds one synthetic user through all
// three entry points and asserts they agree: an active paid VIP keeps the paid
// group in the effective set and as the primary label and is never selected for
// cleanup; an expired VIP drops the paid group, falls the label back to 2 and
// is selected for cleanup — all from the same fixture rows.
func TestReadTimeConsistencyAcrossEntryPoints(t *testing.T) {
	now := ts("2026-12-15 12:00:00")
	f := NewFixture()
	f.SetMappings(7, []vip.Mapping{{GroupID: 3, Sort: 0}, {GroupID: 2, Sort: 1}})
	r := NewResolver(f)

	t.Run("active", func(t *testing.T) {
		f.SetVipEndAt(7, ts("2026-12-15 12:00:01"))
		wantGroupIDs(t, r.EffectiveGroupIDs(7, now), []uint16{3, 2})
		if got := r.PrimaryGroupID(7, now); got != 3 {
			t.Fatalf("PrimaryGroupID = %d, want 3", got)
		}
		wantUserIDs(t, r.ExpiredUserIDs(now), nil)
	})

	t.Run("expired", func(t *testing.T) {
		f.SetVipEndAt(7, ts("2026-12-15 12:00:00")) // exactly now -> expired (<=)
		wantGroupIDs(t, r.EffectiveGroupIDs(7, now), []uint16{2})
		if got := r.PrimaryGroupID(7, now); got != vip.DefaultGroupID {
			t.Fatalf("PrimaryGroupID = %d, want default %d", got, vip.DefaultGroupID)
		}
		wantUserIDs(t, r.ExpiredUserIDs(now), []uint32{7})
	})
}

// TestExpiryBoundaryThroughResolver observes the whole-second expiry point
// (vip_end_at > now, `<=` expires) through the resolver — the same predicate
// every entry point shares — without calling vip.IsActive directly.
func TestExpiryBoundaryThroughResolver(t *testing.T) {
	f := NewFixture()
	f.SetMappings(9, []vip.Mapping{{GroupID: 5, Sort: 0}})
	r := NewResolver(f)

	now := ts("2026-12-15 12:00:00")
	// The whole second containing now: vip_end_at exactly equal to now expires.
	f.SetVipEndAt(9, ts("2026-12-15 12:00:00"))
	wantGroupIDs(t, r.EffectiveGroupIDs(9, now), []uint16{vip.DefaultGroupID})
	wantUserIDs(t, r.ExpiredUserIDs(now), []uint32{9})

	// One second later is active.
	f.SetVipEndAt(9, ts("2026-12-15 12:00:01"))
	wantGroupIDs(t, r.EffectiveGroupIDs(9, now), []uint16{5})
	wantUserIDs(t, r.ExpiredUserIDs(now), nil)

	// A sub-second now still compares at the whole second: 12:00:00.999 floors
	// to 12:00:00, so vip_end_at 12:00:01 stays active and 12:00:00 stays
	// expired.
	nowSub := now.Add(999 * time.Millisecond)
	f.SetVipEndAt(9, ts("2026-12-15 12:00:01"))
	wantGroupIDs(t, r.EffectiveGroupIDs(9, nowSub), []uint16{5})
	f.SetVipEndAt(9, ts("2026-12-15 12:00:00"))
	wantGroupIDs(t, r.EffectiveGroupIDs(9, nowSub), []uint16{vip.DefaultGroupID})
}

// TestGuestAndNoMappingFallbacksThroughResolver pins the two short-circuits
// v11 performs before any storage read: guests are group 1, and a signed-in
// user with no user_group_map row is group 2 — in both the effective set and
// the primary label. A user with no paid mapping is never selected for expire.
func TestGuestAndNoMappingFallbacksThroughResolver(t *testing.T) {
	now := ts("2026-12-15 12:00:00")
	f := NewFixture()
	f.SetMappings(11, []vip.Mapping{{GroupID: 2, Sort: 0}}) // free-only user
	r := NewResolver(f)

	// Guest (userID 0) short-circuits even though the fixture has no row for 0.
	wantGroupIDs(t, r.EffectiveGroupIDs(0, now), []uint16{vip.GuestGroupID})
	if got := r.PrimaryGroupID(0, now); got != vip.GuestGroupID {
		t.Fatalf("PrimaryGroupID(guest) = %d, want %d", got, vip.GuestGroupID)
	}

	// Unknown signed-in user -> no mapping -> default.
	wantGroupIDs(t, r.EffectiveGroupIDs(99, now), []uint16{vip.DefaultGroupID})
	if got := r.PrimaryGroupID(99, now); got != vip.DefaultGroupID {
		t.Fatalf("PrimaryGroupID(no mapping) = %d, want default %d", got, vip.DefaultGroupID)
	}

	// Free-only user is not a paid-mapping holder, so it is never selected.
	wantUserIDs(t, r.ExpiredUserIDs(now), nil)
}

// TestPrimaryFallbackAlwaysDefaultWhenPaidPrimaryExpired pins the v11
// primaryGroupId fallback: when the smallest-sort row is a paid group and VIP
// has expired, the label falls back to the default group 2 even if another
// mapped free group (id 1) survives in the effective set. The primary path
// never promotes an arbitrary surviving group.
func TestPrimaryFallbackAlwaysDefaultWhenPaidPrimaryExpired(t *testing.T) {
	now := ts("2026-12-15 12:00:00")
	f := NewFixture()
	// Paid primary (sort 0) plus free group 1 (sort 1).
	f.SetMappings(8, []vip.Mapping{{GroupID: 3, Sort: 0}, {GroupID: 1, Sort: 1}})
	f.SetVipEndAt(8, ts("2026-12-15 11:59:59"))
	r := NewResolver(f)

	wantGroupIDs(t, r.EffectiveGroupIDs(8, now), []uint16{1})
	if got := r.PrimaryGroupID(8, now); got != vip.DefaultGroupID {
		t.Fatalf("PrimaryGroupID = %d, want default %d (not first surviving group)", got, vip.DefaultGroupID)
	}
}

// TestExpiredSelectionMultiUserThroughResolver drives the expire-vip selection
// over several synthetic members at once: active paid users and free-only users
// are excluded; users with any paid mapping whose vip_end_at is nil, past or
// exactly now are selected, including a user who also holds a free group.
func TestExpiredSelectionMultiUserThroughResolver(t *testing.T) {
	now := ts("2026-12-15 12:00:00")
	f := NewFixture()
	f.SetMappings(1, []vip.Mapping{{GroupID: 3, Sort: 0}})
	f.SetVipEndAt(1, ts("2026-12-15 12:00:01")) // active -> not selected
	f.SetMappings(2, []vip.Mapping{{GroupID: 3, Sort: 0}, {GroupID: 4, Sort: 1}})
	f.SetVipEndAt(2, ts("2026-12-15 11:59:59")) // expired, two paid rows -> once
	f.SetMappings(3, []vip.Mapping{{GroupID: 5, Sort: 0}})
	// user 3: vip_end_at NULL -> selected
	f.SetMappings(4, []vip.Mapping{{GroupID: 2, Sort: 0}})
	// user 4: free-only -> never selected
	f.SetMappings(5, []vip.Mapping{{GroupID: 3, Sort: 0}})
	f.SetVipEndAt(5, ts("2026-12-15 12:00:00")) // exact boundary -> selected
	f.SetMappings(6, []vip.Mapping{{GroupID: 2, Sort: 0}, {GroupID: 3, Sort: 1}})
	f.SetVipEndAt(6, ts("2026-12-15 10:00:00")) // expired with free group -> selected

	r := NewResolver(f)
	wantUserIDs(t, r.ExpiredUserIDs(now), []uint32{2, 3, 5, 6})
	wantGroupIDs(t, r.EffectiveGroupIDs(2, now), []uint16{vip.DefaultGroupID})
	wantGroupIDs(t, r.EffectiveGroupIDs(6, now), []uint16{vip.DefaultGroupID})
	wantGroupIDs(t, r.EffectiveGroupIDs(1, now), []uint16{3})
}
