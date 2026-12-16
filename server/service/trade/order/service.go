package order

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/quote"
)

// ConfigSource reads the config.pay scope the recharge flow needs. The
// integrator wires the ConfigService scope reader here; tests use ConfigFunc.
type ConfigSource interface {
	Pay(ctx context.Context) (PayConfig, error)
}

// PayConfig is the config.pay slice CreateOrder reads, mirroring v11
// ConfigService::get('pay') for scale / min / driver. MinCents is the
// configured minimum already converted to cents (the adapter maps a decimal
// min via quote.ToCents); 0 means no minimum.
type PayConfig struct {
	// Scale is config.pay.scale: credited points per yuan.
	Scale int64
	// MinCents is config.pay.min converted to cents (0 = no minimum).
	MinCents int64
	// Driver is config.pay.driver: the default channel when the request does
	// not select one via `payment`.
	Driver string
}

// ConfigFunc adapts a function to ConfigSource, for tests and thin adapters.
type ConfigFunc func(ctx context.Context) (PayConfig, error)

// Pay implements ConfigSource.
func (f ConfigFunc) Pay(ctx context.Context) (PayConfig, error) { return f(ctx) }

// ChannelCatalog answers the user-selected-channel question, mirroring v11
// PayChannelCatalog::isOpenForPayment (implemented + the channel's appid is
// set). It is a pure config-presence check — under A02 no payment driver is
// ever constructed here, so this must not build or call a driver.
type ChannelCatalog interface {
	// IsOpenForPayment reports whether the channel may be selected by a user
	// for payment.
	IsOpenForPayment(channel string) bool
}

// ChannelCatalogFunc adapts a function to ChannelCatalog.
type ChannelCatalogFunc func(channel string) bool

// IsOpenForPayment implements ChannelCatalog.
func (f ChannelCatalogFunc) IsOpenForPayment(channel string) bool { return f(channel) }

// RechargePrice is the result of pricing a recharge order against a coupon
// (v11 CouponService::priceRechargeOrder). All values are integer cents.
type RechargePrice struct {
	OriginalCents int64 // pre-coupon amount (always == the requested amount)
	DiscountCents int64 // cash discount (0 when no coupon applies)
	PayCents      int64 // final cash amount = original - discount
}

// CouponPricer prices a recharge order's coupon discount, mirroring v11
// CouponService::priceRechargeOrder for the scene=recharge path. A coupon only
// reduces the payable cash — points stay on the pre-coupon original amount.
// couponID is the coupon id the member selected (v11 pickHoldingForRecharge
// resolves it to the member's holding); channel is the resolved pay channel
// (the scene=recharge target whitelist is matched against it). The pricer's
// errors (coupon_not_found / coupon_already_used / coupon_not_applicable) are
// propagated verbatim.
type CouponPricer interface {
	PriceRecharge(ctx context.Context, userID uint, couponID *uint, amountCents int64, channel string) (RechargePrice, error)
}

// Store is the persistence boundary for the recharge-order slice. A GORM
// adapter implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// Insert atomically inserts a status=0 payment_order row and returns the
	// saved row (with its assigned id). It must return ErrCodeCollision (nil
	// order) when the code already exists (uk_code), so the service retries
	// with a fresh candidate up to MaxCodeRetry. The row's pay status must be
	// StatusPending and must never be changed here (A02).
	Insert(ctx context.Context, req InsertRequest) (*Order, error)

	// FindByCode returns the member's own payment_order row by code. A code
	// that does not exist, or exists but belongs to another member, reports
	// found=false — the merged "not found / not yours" 404 semantics of v11
	// OrderService::showOrder (WHERE code=? AND user_id=?).
	FindByCode(ctx context.Context, code string, userID int64) (*Order, bool, error)
}

// InsertRequest carries everything the atomic insert needs.
type InsertRequest struct {
	UserID  int64
	Code    string
	Price   string // decimal(12,2) fixed two-decimal string (quote.FormatCents)
	Points  int64
	PayType string
}

// CodeGenerator produces an order-code candidate from now, mirroring
// OrderCodeGenerator::generate. It is injectable so tests can drive collision
// retry deterministically.
type CodeGenerator func(now time.Time) string

// DefaultCodeGenerator returns a CodeGenerator using math/rand/v2 for the
// 6-digit random suffix in [100000, 999999] (v11 random_int(100000, 999999));
// the collision-retry loop is the uniqueness safety net, not the distribution.
func DefaultCodeGenerator() CodeGenerator {
	return func(now time.Time) string {
		return GenerateCode(now, func() int { return 100000 + rand.IntN(900000) })
	}
}

// Service implements the D09 recharge-order creation slice.
type Service struct {
	store   Store
	config  ConfigSource
	catalog ChannelCatalog
	coupons CouponPricer
	code    CodeGenerator
	now     func() time.Time
}

// New returns a Service backed by the given store, config, channel catalog and
// coupon pricer. store and config are required; a nil catalog treats every
// user-selected channel as closed (ErrPayDriverNotSupported), a nil coupons
// pricer treats a coupon_id as an unsupported input (ErrValidationFailed), a
// nil code generator falls back to DefaultCodeGenerator, and now defaults to
// time.Now.
func New(store Store, config ConfigSource, catalog ChannelCatalog, coupons CouponPricer) *Service {
	return &Service{
		store:   store,
		config:  config,
		catalog: catalog,
		coupons: coupons,
		code:    DefaultCodeGenerator(),
		now:     time.Now,
	}
}

// Request is the validated POST /api/trade/orders body: the four whitelisted
// keys, with amount parsed to cents.
type Request struct {
	AmountCents int64
	CouponID    *uint
	PayType     string
	Payment     string
}

// ParseRequest validates the raw JSON-decoded body against the four-key
// whitelist (amount/coupon_id/pay_type/payment), mirroring the v11 controller's
// `array_diff_key` check plus TradeCreateOrderValidate: any extra key, a
// missing/non-positive/non-numeric amount, a non-positive coupon_id, or a
// non-string pay_type/payment yields ErrValidationFailed (422). The amount is
// converted to cents exactly (no binary float): a JSON number renders through
// its shortest decimal form, a string through quote.Parse.
func ParseRequest(body map[string]any) (Request, error) {
	for k := range body {
		switch k {
		case "amount", "coupon_id", "pay_type", "payment":
		default:
			return Request{}, ErrValidationFailed
		}
	}

	raw, ok := body["amount"]
	if !ok {
		return Request{}, ErrValidationFailed
	}
	cents, ok := amountToCents(raw)
	if !ok || cents < 1 {
		return Request{}, ErrValidationFailed
	}

	req := Request{AmountCents: cents}

	if raw, ok := body["coupon_id"]; ok {
		id, ok := positiveInt(raw)
		if !ok {
			return Request{}, ErrValidationFailed
		}
		req.CouponID = &id
	}
	if raw, ok := body["pay_type"]; ok {
		s, ok := raw.(string)
		if !ok || s == "" || len(s) > 32 {
			return Request{}, ErrValidationFailed
		}
		req.PayType = s
	}
	if raw, ok := body["payment"]; ok {
		s, ok := raw.(string)
		if !ok || s == "" || len(s) > 30 {
			return Request{}, ErrValidationFailed
		}
		req.Payment = s
	}

	return req, nil
}

// amountToCents converts a JSON amount (number or decimal string) to exact
// integer cents. Numbers go through their shortest-decimal rendering
// (json.Number preserves the literal; float64 renders via 'f' shortest), so
// "0.07" is exactly 7 cents and never suffers float drift.
func amountToCents(v any) (int64, bool) {
	var s string
	switch t := v.(type) {
	case string:
		s = t
	case json.Number:
		s = t.String()
	case float64:
		s = strconv.FormatFloat(t, 'f', -1, 64)
	case float32:
		s = strconv.FormatFloat(float64(t), 'f', -1, 32)
	case int:
		s = strconv.FormatInt(int64(t), 10)
	case int64:
		s = strconv.FormatInt(t, 10)
	case uint:
		s = strconv.FormatUint(uint64(t), 10)
	case uint64:
		s = strconv.FormatUint(t, 10)
	default:
		return 0, false
	}
	// quote.Parse is the strict "yuan, at most two decimals" parser (mirrors
	// YuanAmount::parse), so a three-decimal amount is rejected rather than
	// silently rounded — the exact-decimal A04/B rule, and the same shape the
	// v11 TradeCreateOrderValidate enforces (integer amounts only).
	c, ok := quote.Parse(s)
	if !ok {
		return 0, false
	}
	return c, true
}

// positiveInt coerces a JSON number to a positive int (mirroring the v11
// integer/egt:1 shape rule for coupon_id). Accepts JSON numbers (integral),
// json.Number and integral Go integers; rejects strings, floats with a
// fractional part and values below 1.
func positiveInt(v any) (uint, bool) {
	switch t := v.(type) {
	case json.Number:
		n, err := t.Int64()
		if err != nil || n < 1 {
			return 0, false
		}
		return uint(n), true
	case float64:
		if t != float64(int64(t)) || t < 1 {
			return 0, false
		}
		return uint(int64(t)), true
	case int:
		if t < 1 {
			return 0, false
		}
		return uint(t), true
	case int64:
		if t < 1 {
			return 0, false
		}
		return uint(t), true
	case uint:
		if t < 1 {
			return 0, false
		}
		return t, true
	case uint64:
		if t < 1 {
			return 0, false
		}
		return uint(t), true
	default:
		return 0, false
	}
}

// CreateOrder creates a recharge order, mirroring v11
// OrderService::createOrder/placeOrder/insertOrderRow under A02:
//
//  1. read config.pay and run the minimum-recharge check on the pre-coupon
//     amount (below min → ErrValidationFailed, before any write);
//  2. resolve the pay channel (payment, or config.pay.driver when absent); a
//     user-selected channel must pass IsOpenForPayment, else
//     ErrPayDriverNotSupported;
//  3. price the coupon (cash-only discount) — points stay on the original
//     amount (quote.Quote computes scale × amountCents / 100);
//  4. insert a status=0 row with a unique code, retrying a fresh candidate up
//     to MaxCodeRetry on ErrCodeCollision, then ErrInternalError.
//
// It never constructs a payment driver, never produces a pay_url and never
// changes an order's payment status (A02). The `payType` sub-channel argument
// is accepted for contract parity and left to the HTTP adapter's allowed-list
// check (it is not stored on the row, matching v11 where payment_order.pay_type
// holds the channel, not the sub-channel).
func (s *Service) CreateOrder(ctx context.Context, uid uint, amountCents int64, couponID *uint, payType, payment string) (*Order, error) {
	_ = payType // sub-channel is validated by the HTTP adapter, not stored (A02).

	// amount must be a positive whole number of cents. ParseRequest enforces
	// this for the HTTP boundary; repeating it here keeps direct service
	// callers from inserting a zero/negative order when config.pay.min is 0
	// (v11 TradeCreateOrderValidate: amount|integer|egt:1).
	if amountCents < 1 {
		return nil, ErrValidationFailed
	}

	cfg, err := s.config.Pay(ctx)
	if err != nil {
		return nil, err
	}

	q, err := quote.Quote(amountCents, cfg.Scale, cfg.MinCents)
	if err != nil {
		return nil, mapQuoteError(err)
	}

	channel, err := s.resolveChannel(cfg, payment)
	if err != nil {
		return nil, err
	}

	payCents := q.AmountCents
	if couponID != nil {
		if s.coupons == nil {
			return nil, ErrValidationFailed
		}
		p, err := s.coupons.PriceRecharge(ctx, uid, couponID, amountCents, channel)
		if err != nil {
			return nil, err
		}
		payCents = p.PayCents
	}

	for attempt := 0; attempt < MaxCodeRetry; attempt++ {
		code := s.code(s.now())
		row, err := s.store.Insert(ctx, InsertRequest{
			UserID:  int64(uid),
			Code:    code,
			Price:   quote.FormatCents(payCents),
			Points:  q.Points,
			PayType: channel,
		})
		switch {
		case err == nil:
			return row, nil
		case errors.Is(err, ErrCodeCollision):
			continue
		default:
			return nil, err
		}
	}
	return nil, ErrInternalError
}

// ShowOrder returns the caller's own recharge order by code, mirroring v11
// OrderService::showOrder (GET /api/trade/orders/{code}). The lookup is scoped
// to the owner: a code that does not exist or belongs to another member is
// merged into ErrNotFound (404). The returned Order carries the persisted row's
// code/price/points/pay_type/status and paid_at (always nil under A02, where
// no payment callback writes it).
func (s *Service) ShowOrder(ctx context.Context, uid uint, code string) (*Order, error) {
	row, found, err := s.store.FindByCode(ctx, code, int64(uid))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return row, nil
}

// resolveChannel selects the pay channel, mirroring v11 placeOrder: an absent
// `payment` uses config.pay.driver (trusted, already validated by the admin
// config writer); a present `payment` must be open for payment.
func (s *Service) resolveChannel(cfg PayConfig, payment string) (string, error) {
	if payment == "" {
		// v11 placeOrder's no-payment branch calls
		// PaymentDriverRegistry::assertImplemented($cfg['driver']) → 422
		// pay_driver_not_supported when the configured default is unknown.
		// The registry is the fixed six-driver set; A02 still never builds a
		// driver here.
		if !isImplementedDriver(cfg.Driver) {
			return "", ErrPayDriverNotSupported
		}
		return cfg.Driver, nil
	}
	if s.catalog == nil || !s.catalog.IsOpenForPayment(payment) {
		return "", ErrPayDriverNotSupported
	}
	return payment, nil
}

// isImplementedDriver mirrors the six entries of v11
// PaymentDriverRegistry::isImplemented(). It is a pure name check (A02: no
// payment driver is constructed or called).
func isImplementedDriver(driver string) bool {
	switch driver {
	case "alipay", "weixin", "codepay", "epay", "jeepay", "zhapay":
		return true
	default:
		return false
	}
}

// mapQuoteError translates the pure quote package's sentinels into this
// package's own, so the HTTP adapter only ever maps order.Code: quote's
// ErrValidationFailed becomes ErrValidationFailed (validation_failed, 422) and
// quote's ErrPointsOverflow (which has no v11 machine code) becomes
// ErrInternalError (internal_error, 500).
func mapQuoteError(err error) error {
	switch {
	case errors.Is(err, quote.ErrValidationFailed):
		return ErrValidationFailed
	case errors.Is(err, quote.ErrPointsOverflow):
		return ErrInternalError
	default:
		return err
	}
}
