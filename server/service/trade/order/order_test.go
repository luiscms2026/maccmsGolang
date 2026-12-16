package order

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/quote"
)

// ---- test doubles --------------------------------------------------------

func staticConfig(c PayConfig) ConfigSource {
	return ConfigFunc(func(context.Context) (PayConfig, error) { return c, nil })
}

// openCatalog treats a fixed set of channels as open; anything else is closed.
func openCatalog(open ...string) ChannelCatalog {
	set := make(map[string]bool, len(open))
	for _, c := range open {
		set[c] = true
	}
	return ChannelCatalogFunc(func(ch string) bool { return set[ch] })
}

type couponCall struct {
	userID      uint
	couponID    *uint
	amountCents int64
	channel     string
}

type fakeCoupons struct {
	price RechargePrice
	err   error
	calls []couponCall
}

func (f *fakeCoupons) PriceRecharge(_ context.Context, uid uint, cid *uint, amountCents int64, channel string) (RechargePrice, error) {
	f.calls = append(f.calls, couponCall{uid, cid, amountCents, channel})
	if f.err != nil {
		return RechargePrice{}, f.err
	}
	return f.price, nil
}

// sequenceCodes returns a CodeGenerator that yields the given codes in order,
// then keeps returning the last one.
func sequenceCodes(codes ...string) CodeGenerator {
	i := 0
	return func(time.Time) string {
		c := codes[i]
		if i < len(codes)-1 {
			i++
		}
		return c
	}
}

func newService(t *testing.T, cfg PayConfig, catalog ChannelCatalog, coupons CouponPricer, code CodeGenerator) (*Service, *MemoryStore) {
	t.Helper()
	store := NewMemoryStore()
	s := New(store, staticConfig(cfg), catalog, coupons)
	if code != nil {
		s.code = code
	}
	s.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }
	return s, store
}

// ---- TestD09 / G02 -------------------------------------------------------

func TestD09(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("recharge_pricing_persisted", testG02RechargePricingPersisted)
		t.Run("coupon_reduces_cash_not_points", testG02CouponReducesCashNotPoints)
		t.Run("below_min_zero_side_effect", testG02BelowMinZeroSideEffect)
		t.Run("extra_key_422", testG02ExtraKey422)
	})
	t.Run("G02_gorm", func(t *testing.T) {
		t.Run("gorm_persists_status0_row", testGormPersistsStatus0Row)
		t.Run("gorm_collision_retries", testGormCollisionRetries)
		t.Run("gorm_collision_exhausted_500", testGormCollisionExhausted500)
		t.Run("gorm_below_min_zero_side_effect", testGormBelowMinZeroSideEffect)
	})
	t.Run("show_order", func(t *testing.T) {
		t.Run("own_order_visible", testShowOrderOwnVisible)
		t.Run("other_user_404", testShowOrderOtherUser404)
		t.Run("missing_404", testShowOrderMissing404)
		t.Run("gorm_own_visible", testGormShowOrderOwnVisible)
		t.Run("gorm_not_yours_404", testGormShowOrderNotYours404)
		t.Run("gorm_missing_404", testGormShowOrderMissing404)
	})
}

// testG02RechargePricingPersisted is the D09 G2 acceptance: amount 10.00 元 ×
// scale 100 → points 1000, DB price "10.00", status=0, code unique, and the
// payment_order row is persisted (and no pay_url is produced — A02).
func testG02RechargePricingPersisted(t *testing.T) {
	svc, store := newService(t, PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"},
		openCatalog("alipay"), nil, nil)

	o, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v, want nil", err)
	}

	if o.Points != 1000 {
		t.Fatalf("points = %d, want 1000 (scale 100 × 10.00 元)", o.Points)
	}
	if o.Price != "10.00" {
		t.Fatalf("price = %q, want %q (decimal(12,2))", o.Price, "10.00")
	}
	if o.Status != StatusPending {
		t.Fatalf("status = %d, want 0 (pending)", o.Status)
	}
	if o.PayType != "alipay" {
		t.Fatalf("pay_type = %q, want %q", o.PayType, "alipay")
	}
	if o.Code == "" {
		t.Fatal("code must be generated, got empty")
	}
	if o.ID == 0 {
		t.Fatal("order id must be assigned by the store")
	}

	// The persisted row is the same status=0 row, and A02 never produces a
	// pay_url (the Order type has no pay_url field at all).
	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("store has %d rows, want 1", len(rows))
	}
	row := rows[0]
	if row.Code != o.Code || row.Points != 1000 || row.Price != "10.00" || row.Status != StatusPending {
		t.Fatalf("persisted row = %+v, want code=%q points=1000 price=%q status=0",
			row, o.Code, "10.00")
	}
}

// testG02CouponReducesCashNotPoints verifies the "券只减现金不减积分" rule:
// a coupon discount reduces the payable price but the credited points stay on
// the pre-coupon original amount.
func testG02CouponReducesCashNotPoints(t *testing.T) {
	coupons := &fakeCoupons{price: RechargePrice{OriginalCents: 1000, DiscountCents: 200, PayCents: 800}}
	svc, store := newService(t, PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"},
		openCatalog("alipay"), coupons, nil)

	cid := uint(9)
	o, err := svc.CreateOrder(context.Background(), 7, 1000, &cid, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v, want nil", err)
	}

	if o.Points != 1000 {
		t.Fatalf("points = %d, want 1000 (coupon must not reduce points)", o.Points)
	}
	if o.Price != "8.00" {
		t.Fatalf("price = %q, want %q (10.00 − 2.00 coupon)", o.Price, "8.00")
	}

	// The coupon pricer received the resolved channel (not the sub-channel).
	if len(coupons.calls) != 1 {
		t.Fatalf("coupon pricer calls = %d, want 1", len(coupons.calls))
	}
	call := coupons.calls[0]
	if call.channel != "alipay" || call.amountCents != 1000 || call.couponID == nil || *call.couponID != cid {
		t.Fatalf("coupon call = %+v, want channel=alipay amount=1000 coupon=%d", call, cid)
	}

	rows := store.Snapshot()
	if len(rows) != 1 || rows[0].Points != 1000 || rows[0].Price != "8.00" {
		t.Fatalf("rows = %+v, want one row points=1000 price=8.00", rows)
	}
}

// testG02BelowMinZeroSideEffect verifies the minimum-recharge negative case:
// amount below config.pay.min → ErrValidationFailed with machine code
// "validation_failed" (HTTP 422) and no payment_order row written.
func testG02BelowMinZeroSideEffect(t *testing.T) {
	svc, store := newService(t, PayConfig{Scale: 100, MinCents: 500, Driver: "alipay"},
		openCatalog("alipay"), nil, nil)

	_, err := svc.CreateOrder(context.Background(), 11, 400, nil, "", "")
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed", err)
	}
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q", got, CodeValidationFailed)
	}
	if got := HTTPStatus(err); got != 422 {
		t.Fatalf("HTTPStatus(err) = %d, want 422", got)
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows, want 0 (below-min must not persist)", store.Count())
	}
}

// testG02ExtraKey422 verifies the input whitelist: any key beyond the four
// amount/coupon_id/pay_type/payment yields validation_failed (422), mirroring
// the v11 controller's array_diff_key guard.
func testG02ExtraKey422(t *testing.T) {
	_, err := ParseRequest(map[string]any{"amount": 1000, "extra": "x"})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("extra key err = %v, want ErrValidationFailed", err)
	}
	if got := HTTPStatus(err); got != 422 {
		t.Fatalf("extra key HTTPStatus = %d, want 422", got)
	}

	// All four whitelisted keys together are accepted.
	req, err := ParseRequest(map[string]any{
		"amount": 10, "coupon_id": float64(9), "pay_type": "1", "payment": "codepay",
	})
	if err != nil {
		t.Fatalf("whitelisted keys err = %v, want nil", err)
	}
	if req.AmountCents != 1000 || req.CouponID == nil || *req.CouponID != 9 ||
		req.PayType != "1" || req.Payment != "codepay" {
		t.Fatalf("req = %+v, want amount=1000 coupon=9 pay_type=1 payment=codepay", req)
	}
}

// ---- ShowOrder (V36803) --------------------------------------------------

// testShowOrderOwnVisible is the V36803 positive example on the service level:
// the owner reads back their own order by code.
func testShowOrderOwnVisible(t *testing.T) {
	svc, _ := newService(t, PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"},
		openCatalog("alipay"), nil, nil)

	created, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v", err)
	}

	got, err := svc.ShowOrder(context.Background(), 7, created.Code)
	if err != nil {
		t.Fatalf("ShowOrder err = %v, want nil", err)
	}
	if got.Code != created.Code || got.Points != 1000 || got.Price != "10.00" ||
		got.Status != StatusPending || got.PayType != "alipay" {
		t.Fatalf("ShowOrder = %+v, want code=%q points=1000 price=10.00 status=0 pay_type=alipay",
			got, created.Code)
	}
}

// testShowOrderOtherUser404 is the ownership negative example: the same code
// requested by a different member is not_found (404), merged with the missing
// case and never leaking the row.
func testShowOrderOtherUser404(t *testing.T) {
	svc, _ := newService(t, PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"},
		openCatalog("alipay"), nil, nil)

	created, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v", err)
	}

	_, err = svc.ShowOrder(context.Background(), 8, created.Code)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("ShowOrder(other user) err = %v, want ErrNotFound", err)
	}
}

// testShowOrderMissing404 is the missing-code negative example: an unknown code
// is not_found (404) with the v11 machine code.
func testShowOrderMissing404(t *testing.T) {
	svc, _ := newService(t, PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"},
		openCatalog("alipay"), nil, nil)

	_, err := svc.ShowOrder(context.Background(), 7, "PAY20261215120000999999")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("ShowOrder(missing) err = %v, want ErrNotFound", err)
	}
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("Code(err) = %q, want %q", got, CodeNotFound)
	}
	if got := HTTPStatus(err); got != 404 {
		t.Fatalf("HTTPStatus(err) = %d, want 404", got)
	}
}

// ---- code collision retry ------------------------------------------------

// TestCodeCollisionRetry verifies the uk_code collision loop: a first candidate
// that already exists is discarded and the next candidate is used, up to
// MaxCodeRetry.
func TestCodeCollisionRetry(t *testing.T) {
	seed := Order{ID: 1, UserID: 1, Status: StatusPending, Code: "PAY20261215120000111111", Price: "10.00", Points: 1000, PayType: "alipay"}
	store := NewMemoryStore(seed)
	svc := New(store, staticConfig(PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}),
		openCatalog("alipay"), nil)
	svc.code = sequenceCodes(seed.Code, "PAY20261215120000222222")
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	o, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v, want nil after one collision", err)
	}
	if o.Code == seed.Code {
		t.Fatalf("code = %q, must differ from the colliding seed code", o.Code)
	}
	if store.Count() != 2 {
		t.Fatalf("store has %d rows, want 2 (seed + new)", store.Count())
	}
}

// TestCodeCollisionExhausted verifies the MaxCodeRetry exhaustion branch: a
// generator that only ever produces a taken code yields ErrInternalError (500)
// and writes no new row.
func TestCodeCollisionExhausted(t *testing.T) {
	seed := Order{ID: 1, UserID: 1, Status: StatusPending, Code: "PAY20261215120000111111", Price: "10.00", Points: 1000, PayType: "alipay"}
	store := NewMemoryStore(seed)
	svc := New(store, staticConfig(PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}),
		openCatalog("alipay"), nil)
	svc.code = sequenceCodes(seed.Code) // always collides
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	_, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if !errors.Is(err, ErrInternalError) {
		t.Fatalf("err = %v, want ErrInternalError after MaxCodeRetry collisions", err)
	}
	if got := Code(err); got != CodeInternalError {
		t.Fatalf("Code(err) = %q, want %q", got, CodeInternalError)
	}
	if got := HTTPStatus(err); got != 500 {
		t.Fatalf("HTTPStatus(err) = %d, want 500", got)
	}
	if store.Count() != 1 {
		t.Fatalf("store has %d rows, want 1 (no new row on exhaustion)", store.Count())
	}
}

// TestCreateOrderRejectsNonPositiveAmount verifies the service-level amount
// floor: even with config.pay.min=0, a direct caller cannot insert a zero or
// negative price/points order (v11 controller validate amount|egt:1).
func TestCreateOrderRejectsNonPositiveAmount(t *testing.T) {
	svc, store := newService(t, PayConfig{Scale: 100, MinCents: 0, Driver: "alipay"},
		openCatalog("alipay"), nil, nil)
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

	for _, amount := range []int64{0, -1, -100} {
		_, err := svc.CreateOrder(context.Background(), 7, amount, nil, "", "")
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("CreateOrder(amount=%d) err = %v, want ErrValidationFailed", amount, err)
		}
		if got := HTTPStatus(err); got != 422 {
			t.Fatalf("CreateOrder(amount=%d) HTTPStatus = %d, want 422", amount, got)
		}
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows, want 0 (non-positive amount must not persist)", store.Count())
	}
}

// ---- channel selection ---------------------------------------------------

func TestPaymentChannelSelection(t *testing.T) {
	// payment empty → config.pay.driver.
	svc, _ := newService(t, PayConfig{Scale: 100, MinCents: 100, Driver: "weixin"},
		openCatalog("weixin"), nil, nil)
	o, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder err = %v", err)
	}
	if o.PayType != "weixin" {
		t.Fatalf("pay_type = %q, want %q (default driver)", o.PayType, "weixin")
	}

	// payment selects a channel; a closed channel is rejected before any write.
	svc, store := newService(t, PayConfig{Scale: 100, MinCents: 100, Driver: "weixin"},
		openCatalog("alipay"), nil, nil)
	_, err = svc.CreateOrder(context.Background(), 7, 1000, nil, "", "codepay")
	if !errors.Is(err, ErrPayDriverNotSupported) {
		t.Fatalf("closed channel err = %v, want ErrPayDriverNotSupported", err)
	}
	if got := Code(err); got != CodePayDriverNotSupported {
		t.Fatalf("Code(err) = %q, want %q", got, CodePayDriverNotSupported)
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows, want 0 (driver rejection must not persist)", store.Count())
	}

	// an open channel is used.
	o, err = svc.CreateOrder(context.Background(), 7, 1000, nil, "", "alipay")
	if err != nil {
		t.Fatalf("open channel err = %v", err)
	}
	if o.PayType != "alipay" {
		t.Fatalf("pay_type = %q, want %q", o.PayType, "alipay")
	}

	// An unknown/empty configured default driver is rejected like v11
	// PaymentDriverRegistry::assertImplemented (422 pay_driver_not_supported)
	// before any order row is written.
	for _, driver := range []string{"", "unknown"} {
		svc, store := newService(t, PayConfig{Scale: 100, MinCents: 100, Driver: driver},
			openCatalog("alipay"), nil, nil)
		_, err := svc.CreateOrder(context.Background(), 7, 1000, nil, "", "")
		if !errors.Is(err, ErrPayDriverNotSupported) {
			t.Fatalf("default driver %q err = %v, want ErrPayDriverNotSupported", driver, err)
		}
		if got := Code(err); got != CodePayDriverNotSupported {
			t.Fatalf("default driver %q Code = %q, want %q", driver, got, CodePayDriverNotSupported)
		}
		if store.Count() != 0 {
			t.Fatalf("default driver %q persisted %d rows, want 0", driver, store.Count())
		}
	}
}

// ---- ParseRequest shape --------------------------------------------------

func TestParseRequestAmountShapes(t *testing.T) {
	cases := []struct {
		name  string
		in    any
		cents int64
		ok    bool
	}{
		{"integer number", 10, 1000, true},
		{"decimal number", 10.5, 1050, true},
		{"decimal string", "10.00", 1000, true},
		{"small cents", "0.07", 7, true},
		{"string integer", "20", 2000, true},
		{"zero", 0, 0, false},
		{"negative", -1, 0, false},
		{"three decimals", "12.505", 0, false},
		{"non-numeric", "abc", 0, false},
		{"bool", true, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req, err := ParseRequest(map[string]any{"amount": c.in})
			if c.ok {
				if err != nil {
					t.Fatalf("ParseRequest err = %v, want nil", err)
				}
				if req.AmountCents != c.cents {
					t.Fatalf("amountCents = %d, want %d", req.AmountCents, c.cents)
				}
			} else if !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("ParseRequest err = %v, want ErrValidationFailed", err)
			}
		})
	}
}

func TestParseRequestCouponShapes(t *testing.T) {
	// string coupon_id is rejected (v11 integer rule).
	if _, err := ParseRequest(map[string]any{"amount": 10, "coupon_id": "9"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("string coupon_id err = %v, want ErrValidationFailed", err)
	}
	// non-positive coupon_id is rejected.
	if _, err := ParseRequest(map[string]any{"amount": 10, "coupon_id": 0}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("zero coupon_id err = %v, want ErrValidationFailed", err)
	}
	// missing amount is rejected even when other keys are valid.
	if _, err := ParseRequest(map[string]any{"payment": "alipay"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("missing amount err = %v, want ErrValidationFailed", err)
	}
}

// ---- code generation -----------------------------------------------------

func TestGenerateCodeShape(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 34, 56, 0, time.UTC)
	c := GenerateCode(now, func() int { return 100042 })
	if want := "PAY20261215123456100042"; c != want {
		t.Fatalf("GenerateCode = %q, want %q", c, want)
	}
	if len(c) != 23 {
		t.Fatalf("len(GenerateCode) = %d, want 23", len(c))
	}
}

// ---- Code / HTTPStatus ---------------------------------------------------

func TestCodeAndHTTPStatus(t *testing.T) {
	cases := []struct {
		err  error
		code string
		http int
	}{
		{ErrValidationFailed, "validation_failed", 422},
		{ErrPayDriverNotSupported, "pay_driver_not_supported", 422},
		{ErrInternalError, "internal_error", 500},
		{ErrNotFound, "not_found", 404},
		{ErrCodeCollision, "", 0},          // internal signal, not surfaced to the HTTP layer
		{quote.ErrValidationFailed, "", 0}, // the order package translates quote errors; it does not map them directly
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.code {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
		if got := HTTPStatus(c.err); got != c.http {
			t.Errorf("HTTPStatus(%v) = %d, want %d", c.err, got, c.http)
		}
	}
}

// TestQuoteErrorTranslation verifies that a below-min quote error surfaces as
// this package's ErrValidationFailed (not quote's sentinel), so the HTTP
// adapter's order.Code maps it to validation_failed.
func TestQuoteErrorTranslation(t *testing.T) {
	svc, _ := newService(t, PayConfig{Scale: 100, MinCents: 500, Driver: "alipay"},
		openCatalog("alipay"), nil, nil)
	_, err := svc.CreateOrder(context.Background(), 7, 400, nil, "", "")
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed (translated from quote)", err)
	}
	if errors.Is(err, quote.ErrValidationFailed) {
		t.Fatal("err must be the order package's sentinel, not quote's")
	}
}
