// Package t48 holds the D09 integration slice for the read-only group-upgrade
// module (service/trade/upgrade). It verifies, from outside the package, that
// the quotation (points price) and duration rules compose correctly with the
// two downstream owners that v11 GroupUpgradeService delegates to:
//
//   - 18-domain points ledger (service/points/ledger): the quoted points and
//     the ledger remark produced by upgrade are exactly what a group_upgrade
//     deduction records (base price and an in-window activity price alike), and
//     a rejected quotation never reaches the ledger.
//   - 08-domain membership (service/member/vip + service/member/groups): the
//     vip_end_at that upgrade.ExtendVipEndAt computes is consumed by
//     vip.IsActive / groups.Service.EffectiveGroupIDs as an unexpired paid-group
//     grant, and the expiry extends (顺延) rather than resets.
//
// All values are synthetic in-memory fixtures — an in-memory GroupLoader double
// plus the real ledger.MemoryStore / groups.MemoryStore. No database, network,
// cache or real credentials are involved; the production GORM adapters remain
// the integrator's job (待联调). The per-branch logic of each module is already
// covered by its own unit tests; this slice only asserts the cross-package
// contract where upgrade's outputs meet ledger's and member/vip's inputs.
package t48

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
)

// groupLoader is the in-memory GroupLoader double for the quotation path. It is
// a synthetic fixture, not a GORM adapter: the production adapter reads
// user_group WHERE id=? AND status=1 and decodes the activity_* JSON columns,
// which stays the integrator's job. It still mirrors the "missing row → nil"
// contract the service depends on.
type groupLoader struct {
	groups map[int]*upgrade.Group
}

func newGroupLoader(gs ...upgrade.Group) *groupLoader {
	l := &groupLoader{groups: make(map[int]*upgrade.Group)}
	for i := range gs {
		g := gs[i]
		l.groups[g.ID] = &g
	}
	return l
}

func (l *groupLoader) FindPurchasable(_ context.Context, groupID int) (*upgrade.Group, error) {
	g, ok := l.groups[groupID]
	if !ok {
		return nil, nil
	}
	cp := *g
	return &cp, nil
}

// paidGroup returns a purchasable (id=3, enabled, not free) group with the
// given base tier prices and empty activity_* JSON (no promotion window),
// mirroring a decoded user_group row.
func paidGroup(pointsDay, pointsWeek, pointsMonth, pointsYear int64) upgrade.Group {
	return upgrade.Group{
		ID: 3, Name: "VIP", Status: upgrade.StatusEnabled, PointsFree: upgrade.PointsFreeNo,
		PointsDay: pointsDay, PointsWeek: pointsWeek, PointsMonth: pointsMonth, PointsYear: pointsYear,
		ActivityPoints:  map[string]int64{},
		ActivityStartAt: map[string]string{},
		ActivityEndAt:   map[string]string{},
	}
}

// now is the fixed wall-clock anchor for every scenario (synthetic).
var now = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// TestQuoteToLedgerDeduction wires the read-only quotation (Service.QuotePrice
// over the GroupLoader double) to the real 18-domain ledger: the payable points
// and the ledger remark produced by upgrade are exactly the inputs a
// group_upgrade deduction records, and the balance conservation is exact.
func TestQuoteToLedgerDeduction(t *testing.T) {
	t.Run("月卡原价", func(t *testing.T) {
		svc := upgrade.New(newGroupLoader(paidGroup(100, 600, 2000, 20000)))
		quote, err := svc.QuotePrice(context.Background(), 3, upgrade.DurationMonth, now)
		if err != nil {
			t.Fatalf("QuotePrice(month) = %v, want nil", err)
		}
		if quote.Points != 2000 {
			t.Fatalf("QuotePrice(month) points = %d, want 2000", quote.Points)
		}

		store := ledger.NewMemoryStore()
		store.SeedUser(42, quote.Points, 0)
		l := ledger.New(store, nil, nil)

		entry, err := l.Record(context.Background(), 42, ledger.BizGroupUpgrade,
			"upgrade:3:2026-12", -quote.Points, strconv.Itoa(quote.Group.ID),
			upgrade.LedgerRemark(upgrade.DurationMonth, false))
		if err != nil {
			t.Fatalf("ledger.Record = %v, want nil", err)
		}
		if entry.Delta != -2000 || entry.BalanceAfter != 0 {
			t.Fatalf("ledger entry = %+v, want delta -2000 balance_after 0", entry)
		}
		if entry.Remark != "会员组升级：月卡" || entry.BizID != "3" {
			t.Fatalf("ledger entry remark/biz_id = %q/%q, want 会员组升级：月卡/3", entry.Remark, entry.BizID)
		}
		if got, _, _ := store.Account(42); got != 0 {
			t.Fatalf("balance after deduction = %d, want 0", got)
		}
	})

	t.Run("促销价流入台账", func(t *testing.T) {
		g := paidGroup(100, 600, 2000, 20000)
		g.ActivityPoints = map[string]int64{upgrade.DurationMonth: 1500}
		g.ActivityStartAt = map[string]string{upgrade.DurationMonth: "2026-12-01 00:00:00"}
		g.ActivityEndAt = map[string]string{upgrade.DurationMonth: "2026-12-31 23:59:59"}
		svc := upgrade.New(newGroupLoader(g))

		quote, err := svc.QuotePrice(context.Background(), 3, upgrade.DurationMonth, now)
		if err != nil {
			t.Fatalf("QuotePrice(month, activity) = %v, want nil", err)
		}
		if quote.Points != 1500 {
			t.Fatalf("QuotePrice(month, activity) points = %d, want 1500", quote.Points)
		}

		store := ledger.NewMemoryStore()
		store.SeedUser(42, 1500, 0)
		l := ledger.New(store, nil, nil)
		if _, err := l.Record(context.Background(), 42, ledger.BizGroupUpgrade,
			"upgrade:3:promo", -quote.Points, "3",
			upgrade.LedgerRemark(upgrade.DurationMonth, false)); err != nil {
			t.Fatalf("ledger.Record(activity) = %v, want nil", err)
		}
		if got, _, _ := store.Account(42); got != 0 {
			t.Fatalf("balance after activity deduction = %d, want 0", got)
		}
	})
}

// TestQuoteRejectionNeverTouchesLedger checks the negative cross-package
// contract: a non-quotable request is surfaced with the v11 machine code and
// HTTP status from outside the package, and the integrator's short-circuit
// leaves the ledger untouched.
func TestQuoteRejectionNeverTouchesLedger(t *testing.T) {
	svc := upgrade.New(newGroupLoader(paidGroup(100, 600, 2000, 20000)))

	cases := []struct {
		name     string
		groupID  int
		duration string
	}{
		{"id below paid minimum", 2, upgrade.DurationMonth},
		{"unknown duration", 3, "foo"},
		{"missing group", 99, upgrade.DurationMonth},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := ledger.NewMemoryStore()
			store.SeedUser(42, 10000, 0)

			_, err := svc.QuotePrice(context.Background(), c.groupID, c.duration, now)
			if !errors.Is(err, upgrade.ErrGroupUpgradeInvalid) {
				t.Fatalf("QuotePrice err = %v, want ErrGroupUpgradeInvalid", err)
			}
			if got := upgrade.Code(err); got != upgrade.CodeGroupUpgradeInvalid {
				t.Fatalf("Code(err) = %q, want %q", got, upgrade.CodeGroupUpgradeInvalid)
			}
			if got := upgrade.HTTPStatus(err); got != 422 {
				t.Fatalf("HTTPStatus(err) = %d, want 422", got)
			}
			if store.RowCount() != 0 {
				t.Fatalf("ledger rows = %d after rejected quote, want 0", store.RowCount())
			}
		})
	}
}

// TestExtendVipEndAtFeedsMemberGroups wires the duration half of upgrade to the
// 08-domain membership owners: the produced vip_end_at is an active,
// second-precision expiry consumed by vip.IsActive, and groups.Service reports
// the paid group effective and nothing expired.
func TestExtendVipEndAtFeedsMemberGroups(t *testing.T) {
	t.Run("新购从now起算", func(t *testing.T) {
		extended := upgrade.ExtendVipEndAt(nil, upgrade.DurationDays(upgrade.DurationMonth), now)
		want := time.Date(2027, 1, 14, 12, 0, 0, 0, time.UTC)
		if !extended.Equal(want) {
			t.Fatalf("ExtendVipEndAt(nil, month) = %v, want %v", extended, want)
		}
		assertActiveGrant(t, extended, 42)
	})

	t.Run("剩余有效期顺延不重置", func(t *testing.T) {
		current := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
		extended := upgrade.ExtendVipEndAt(&current, upgrade.DurationDays(upgrade.DurationWeek), now)
		want := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
		if !extended.Equal(want) {
			t.Fatalf("ExtendVipEndAt(future, week) = %v, want %v (顺延)", extended, want)
		}
		assertActiveGrant(t, extended, 42)
	})
}

// assertActiveGrant drives the real member/groups service over its memory store
// with the user already mapped to the paid group plus the extended expiry, and
// asserts the 08-domain read path sees an active, effective, unexpired grant.
func assertActiveGrant(t *testing.T, extended time.Time, userID uint32) {
	t.Helper()

	// vip.IsActive consumes the second-precision expiry with exclusive >
	// semantics: active now, expired the moment now reaches the stored second.
	if !vip.IsActive(&extended, now) {
		t.Fatalf("vip.IsActive(extended, now) = false, want true")
	}
	if vip.IsActive(&extended, extended) {
		t.Fatalf("vip.IsActive(extended, extended) = true, want false (expires at stored second)")
	}

	gs := groups.NewMemoryStore()
	gs.SetMapping(userID, []uint16{2, 3})
	gs.SetVipEndAt(userID, extended)
	svc := groups.New(gs)

	eff, err := svc.EffectiveGroupIDs(context.Background(), userID, now)
	if err != nil {
		t.Fatalf("groups.EffectiveGroupIDs = %v, want nil", err)
	}
	if len(eff) != 2 || eff[0] != 2 || eff[1] != 3 {
		t.Fatalf("effective groups = %v, want [2 3]", eff)
	}

	// The just-extended grant is not expired: data hygiene deletes nothing.
	if n, err := svc.ExpireVIP(context.Background(), now); err != nil || n != 0 {
		t.Fatalf("ExpireVIP = %d, %v; want 0, nil", n, err)
	}
}
