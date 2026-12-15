package t19_test

import (
	"context"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/coupon"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
)

// testNow is a fixed second-precision instant shared across the subtests. The
// coupon window compares time.Time values while upgrade.ResolvePrice compares
// its DateTimeLayout ("2006-01-02 15:04:05") rendering of now, so a
// second-precision UTC instant keeps both modules' windows consistent.
var testNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// ts parses a "2006-01-02 15:04:05" string into a *time.Time for StartAt/EndAt.
func ts(s string) *time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return &t
}

// vipGroupFixture returns a purchasable paid group whose month tier has an
// in-window activity price of 1500 overriding the base price of 2000 — the
// fixture that proves 促销价优先于优惠券: the coupon must apply on the
// resolved activity price, not the raw base price.
func vipGroupFixture() upgrade.Group {
	return upgrade.Group{
		ID: 3, Status: upgrade.StatusEnabled, PointsFree: upgrade.PointsFreeNo,
		PointsDay: 100, PointsWeek: 600, PointsMonth: 2000, PointsYear: 20000,
		ActivityPoints:  map[string]int64{upgrade.DurationMonth: 1500},
		ActivityStartAt: map[string]string{upgrade.DurationMonth: "2026-12-01 00:00:00"},
		ActivityEndAt:   map[string]string{upgrade.DurationMonth: "2026-12-31 23:59:59"},
	}
}

// composeVipCoupon wires the two read-only modules exactly as the read-only
// tail of v11 CouponService::computeVipDiscount does (the legs that exist in Go
// today): the status/window gate decides whether the coupon is usable, then
// upgrade.ResolvePrice yields the 促销价优先 base points, then coupon.ComputePrice
// applies the usage threshold + discount + zero-price rejection. It returns
// usable=false for a disabled or out-of-window coupon, and err for the
// coupon.ComputePrice failure branches (min_price / zero / validation). It does
// not model the coupon_user lookup, the scene or the scene=vip target match —
// those are not implemented anywhere in Go yet (see package doc 待联调).
func composeVipCoupon(c *coupon.Coupon, g upgrade.Group, duration string, now time.Time) (final int64, usable bool, err error) {
	if c == nil || c.Status != coupon.StatusEnabled || !coupon.WithinWindow(c.StartAt, c.EndAt, now) {
		return 0, false, nil
	}
	base := upgrade.ResolvePrice(g, duration, now)
	final, err = coupon.ComputePrice(c, base)
	return final, true, err
}

// TestD18 is the domain-18 cross-package integration entry for the coupon
// validity-window + usage-threshold module, composed with the D09 group-upgrade
// quotation. It exercises the scene=vip coupon usage the way an integrator will
// wire it, without re-testing either package's internal unit coverage.
func TestD18(t *testing.T) {
	t.Run("促销价优先于优惠券门槛与折扣", testActivityPriceWinsBeforeCoupon)
	t.Run("满减券在会员组积分价上抵扣", testAmountCouponOnResolvedPoints)
	t.Run("积分价恰好等于门槛仍适用", testThresholdBoundaryInclusive)
	t.Run("积分价低于门槛拒绝", testBelowThresholdRejected)
	t.Run("折扣券在会员组积分价上打折", testDiscountCouponOnResolvedPoints)
	t.Run("全额抵扣致零积分拒绝", testZeroPointsRejected)
	t.Run("已过期券不可用", testExpiredCouponUnusable)
	t.Run("未开始券不可用", testNotStartedCouponUnusable)
	t.Run("停用券不可用", testDisabledCouponUnusable)
	t.Run("可领列表与会员组升级链路", testClaimListComposesWithUpgrade)
}

func testActivityPriceWinsBeforeCoupon(t *testing.T) {
	g := vipGroupFixture()
	c := &coupon.Coupon{
		ID: 1, Type: coupon.TypeAmount, Value: "100.00", MinPrice: "1000.00",
		Scene: coupon.SceneVIP, Status: coupon.StatusEnabled,
	}

	final, usable, err := composeVipCoupon(c, g, upgrade.DurationMonth, testNow)
	if err != nil {
		t.Fatalf("composeVipCoupon: %v", err)
	}
	if !usable {
		t.Fatalf("in-window enabled coupon should be usable")
	}
	// 促销价优先: resolvePrice returns 1500 (activity overrides 2000), so the
	// 100-point 满减 lands on 1500 → 1400, NOT 2000 → 1900.
	if final != 1400 {
		t.Fatalf("final = %d, want 1400 (coupon applied on activity price 1500, not base 2000)", final)
	}
}

func testAmountCouponOnResolvedPoints(t *testing.T) {
	g := vipGroupFixture()
	// No activity override this time: base month price 2000 stays.
	g.ActivityPoints = map[string]int64{}
	c := &coupon.Coupon{
		ID: 2, Type: coupon.TypeAmount, Value: "300.00", MinPrice: "1000.00",
		Scene: coupon.SceneVIP, Status: coupon.StatusEnabled,
	}

	final, usable, err := composeVipCoupon(c, g, upgrade.DurationMonth, testNow)
	if err != nil {
		t.Fatalf("composeVipCoupon: %v", err)
	}
	if !usable {
		t.Fatalf("in-window enabled coupon should be usable")
	}
	if final != 1700 {
		t.Fatalf("final = %d, want 1700 (2000 - 300)", final)
	}
}

func testThresholdBoundaryInclusive(t *testing.T) {
	g := vipGroupFixture()
	c := &coupon.Coupon{
		ID: 3, Type: coupon.TypeAmount, Value: "100.00", MinPrice: "1500.00",
		Scene: coupon.SceneVIP, Status: coupon.StatusEnabled,
	}

	final, usable, err := composeVipCoupon(c, g, upgrade.DurationMonth, testNow)
	if err != nil {
		t.Fatalf("composeVipCoupon: %v", err)
	}
	if !usable {
		t.Fatalf("in-window enabled coupon should be usable")
	}
	// base 1500 == min_price 1500: the threshold is inclusive, so it applies.
	if final != 1400 {
		t.Fatalf("final = %d, want 1400 (threshold is inclusive)", final)
	}
}

func testBelowThresholdRejected(t *testing.T) {
	g := vipGroupFixture()
	c := &coupon.Coupon{
		ID: 4, Type: coupon.TypeAmount, Value: "100.00", MinPrice: "1600.00",
		Scene: coupon.SceneVIP, Status: coupon.StatusEnabled,
	}

	final, usable, err := composeVipCoupon(c, g, upgrade.DurationMonth, testNow)
	if !usable {
		t.Fatalf("in-window enabled coupon should be usable (threshold is checked inside ComputePrice)")
	}
	if err == nil {
		t.Fatalf("composeVipCoupon err = nil, want min_price rejection")
	}
	if coupon.Code(err) != coupon.CodeCouponNotApplicable || coupon.Reason(err) != coupon.ReasonMinPrice {
		t.Fatalf("err = code %q reason %q, want coupon_not_applicable/min_price", coupon.Code(err), coupon.Reason(err))
	}
	if final != 0 {
		t.Fatalf("final = %d, want 0 on rejection", final)
	}
}

func testDiscountCouponOnResolvedPoints(t *testing.T) {
	g := vipGroupFixture()
	c := &coupon.Coupon{
		ID: 5, Type: coupon.TypeDiscount, Value: "0.90", MinPrice: "1000.00",
		Scene: coupon.SceneVIP, Status: coupon.StatusEnabled,
	}

	final, usable, err := composeVipCoupon(c, g, upgrade.DurationMonth, testNow)
	if err != nil {
		t.Fatalf("composeVipCoupon: %v", err)
	}
	if !usable {
		t.Fatalf("in-window enabled coupon should be usable")
	}
	// pay-90% ratio on the activity price 1500 → floor(1500 × 0.90) = 1350.
	if final != 1350 {
		t.Fatalf("final = %d, want 1350", final)
	}
}

func testZeroPointsRejected(t *testing.T) {
	g := vipGroupFixture()
	c := &coupon.Coupon{
		ID: 6, Type: coupon.TypeAmount, Value: "1500.00", MinPrice: "0.00",
		Scene: coupon.SceneVIP, Status: coupon.StatusEnabled,
	}

	final, usable, err := composeVipCoupon(c, g, upgrade.DurationMonth, testNow)
	if !usable {
		t.Fatalf("in-window enabled coupon should be usable")
	}
	if err == nil {
		t.Fatalf("composeVipCoupon err = nil, want zero-price rejection")
	}
	if coupon.Code(err) != coupon.CodeCouponNotApplicable || coupon.Reason(err) != coupon.ReasonZero {
		t.Fatalf("err = code %q reason %q, want coupon_not_applicable/zero", coupon.Code(err), coupon.Reason(err))
	}
	if final != 0 {
		t.Fatalf("final = %d, want 0 on rejection", final)
	}
}

func testExpiredCouponUnusable(t *testing.T) {
	g := vipGroupFixture()
	c := &coupon.Coupon{
		ID: 7, Type: coupon.TypeAmount, Value: "100.00", MinPrice: "1000.00",
		Scene: coupon.SceneVIP, Status: coupon.StatusEnabled,
		EndAt: ts("2026-12-14 23:59:59"),
	}

	final, usable, err := composeVipCoupon(c, g, upgrade.DurationMonth, testNow)
	if err != nil {
		t.Fatalf("composeVipCoupon: %v", err)
	}
	if usable {
		t.Fatalf("expired coupon should be unusable")
	}
	if final != 0 {
		t.Fatalf("final = %d, want 0 when the window gate rejects the coupon", final)
	}
}

func testNotStartedCouponUnusable(t *testing.T) {
	g := vipGroupFixture()
	c := &coupon.Coupon{
		ID: 8, Type: coupon.TypeAmount, Value: "100.00", MinPrice: "1000.00",
		Scene: coupon.SceneVIP, Status: coupon.StatusEnabled,
		StartAt: ts("2026-12-16 00:00:00"),
	}

	final, usable, err := composeVipCoupon(c, g, upgrade.DurationMonth, testNow)
	if err != nil {
		t.Fatalf("composeVipCoupon: %v", err)
	}
	if usable {
		t.Fatalf("not-started coupon should be unusable")
	}
	if final != 0 {
		t.Fatalf("final = %d, want 0 when the window gate rejects the coupon", final)
	}
}

func testDisabledCouponUnusable(t *testing.T) {
	g := vipGroupFixture()
	c := &coupon.Coupon{
		ID: 9, Type: coupon.TypeAmount, Value: "100.00", MinPrice: "1000.00",
		Scene: coupon.SceneVIP, Status: coupon.StatusDisabled,
	}

	final, usable, err := composeVipCoupon(c, g, upgrade.DurationMonth, testNow)
	if err != nil {
		t.Fatalf("composeVipCoupon: %v", err)
	}
	if usable {
		t.Fatalf("disabled coupon should be unusable")
	}
	if final != 0 {
		t.Fatalf("final = %d, want 0 when the status gate rejects the coupon", final)
	}
}

// testClaimListComposesWithUpgrade drives the full read-only chain across the
// two modules: the claimable-list read (coupon.Service over an in-memory Store,
// exercising the status + window filter and id-desc ordering) feeds a vip coupon
// into the group-upgrade pricing composition.
func testClaimListComposesWithUpgrade(t *testing.T) {
	store := coupon.NewMemoryStore(
		coupon.Coupon{ID: 1, Type: coupon.TypeAmount, Value: "100.00", MinPrice: "1000.00", Scene: coupon.SceneAll, Status: coupon.StatusEnabled},                                   // in window (open)
		coupon.Coupon{ID: 2, Type: coupon.TypeDiscount, Value: "0.90", MinPrice: "1000.00", Scene: coupon.SceneVIP, Status: coupon.StatusEnabled, EndAt: ts("2026-12-14 23:59:59")}, // expired
		coupon.Coupon{ID: 3, Type: coupon.TypeAmount, Value: "200.00", MinPrice: "1200.00", Scene: coupon.SceneVIP, Status: coupon.StatusDisabled},                                  // disabled
		coupon.Coupon{ID: 4, Type: coupon.TypeAmount, Value: "300.00", MinPrice: "1000.00", Scene: coupon.SceneVIP, Status: coupon.StatusEnabled},                                   // in window (open)
	)
	svc := coupon.New(store)

	page, err := svc.ListClaimable(context.Background(), testNow, 1, 10)
	if err != nil {
		t.Fatalf("ListClaimable: %v", err)
	}

	// Only the two in-window, enabled coupons surface, ordered id desc: 4 then 1.
	var ids []int64
	for _, c := range page.Items {
		ids = append(ids, c.ID)
	}
	if len(ids) != 2 || ids[0] != 4 || ids[1] != 1 {
		t.Fatalf("claimable ids = %v, want [4 1]", ids)
	}
	if page.Total != 2 {
		t.Fatalf("Total = %d, want 2", page.Total)
	}

	// The vip coupon (id 4) is usable against the group-upgrade quotation.
	g := vipGroupFixture()
	got, err := svc.UnavailableReason(context.Background(), 4, testNow)
	if err != nil {
		t.Fatalf("UnavailableReason(4): %v", err)
	}
	if got != coupon.UnavailableOutOfStock {
		t.Fatalf("UnavailableReason(4) = %q, want %q (in-window, enabled → only inventory left)", got, coupon.UnavailableOutOfStock)
	}

	final, usable, err := composeVipCoupon(&page.Items[0], g, upgrade.DurationMonth, testNow)
	if err != nil {
		t.Fatalf("composeVipCoupon(listed vip coupon): %v", err)
	}
	if !usable {
		t.Fatalf("listed vip coupon should be usable")
	}
	// 300-point 满减 on the activity price 1500 → 1200.
	if final != 1200 {
		t.Fatalf("final = %d, want 1200 (1500 - 300)", final)
	}

	// The expired vip coupon (id 2) is classified expired, not claimable.
	got, err = svc.UnavailableReason(context.Background(), 2, testNow)
	if err != nil {
		t.Fatalf("UnavailableReason(2): %v", err)
	}
	if got != coupon.UnavailableExpired {
		t.Fatalf("UnavailableReason(2) = %q, want %q", got, coupon.UnavailableExpired)
	}
}
