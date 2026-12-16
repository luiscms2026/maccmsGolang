// Package order implements the D09 recharge-order slice
// (POST /api/trade/orders → OrderService.CreateOrder, and
// GET /api/trade/orders/{code} → OrderService.ShowOrder): the four-key input
// whitelist, the server-side pricing (points = scale × amountCents/100, a
// coupon only reduces cash — never points), the minimum-recharge gate, the
// uk_code collision retry that inserts exactly one status=0 payment_order row,
// and the owner-scoped single-order read. It mirrors v11
// OrderService::createOrder/placeOrder/insertOrderRow/showOrder
// (app/common/service/trade/OrderService.php).
//
// A02 (payment is config-only) applies here in full: this slice never
// constructs a payment driver, never generates a pay_url, and never changes an
// order's payment status — it only inserts a status=0 row. The points value it
// writes is the "报价" (quote) computed on the pre-coupon original amount; the
// actual ledger credit happens on the payment callback (out of scope), so this
// package never touches the 18-domain ledger.
//
// The package is self-contained: persistence is expressed through the Store
// interface (service.go), the coupon cash discount through the CouponPricer
// interface, and config.pay through the ConfigSource interface. MemoryStore
// backs tests and local dev; GormStore (gorm_store.go) adapts the same Store
// interface to the real payment_order table. Tests run against in-memory fakes
// and a synthetic SQLite schema with synthetic values only; no live database,
// network or real data is involved.
package order

import (
	"errors"
	"fmt"
	"time"
)

// Order status values (payment_order.status). Status=2 is reserved in v11 and
// has no write path here — CreateOrder only ever writes StatusPending.
const (
	StatusPending  int8 = 0 // 待支付
	StatusPaid     int8 = 1 // 已支付
	StatusCanceled int8 = 2 // 已取消(预留)
)

// MaxCodeRetry mirrors OrderService::MAX_CODE_RETRY — the number of fresh
// order-code candidates the insert loop tries before giving up.
const MaxCodeRetry = 5

// PrefixRecharge mirrors OrderCodeGenerator::PREFIX_RECHARGE (v10
// mac_get_uniqid_code prefix for recharge orders). The generated code is
// PAY + YmdHis (14 digits) + 6-digit random = 23 chars, within the
// payment_order.code varchar(30) column.
const PrefixRecharge = "PAY"

// GenerateCode mirrors OrderCodeGenerator::generate: strtoupper(prefix) .
// date('YmdHis') . random_int(100000, 999999). randInt must return a value in
// [100000, 999999] (the six-digit suffix, no leading zero); the %06d padding
// is a safety net so a misbehaving source still yields exactly six digits
// (collision retry, not the distribution, is the uniqueness guarantee).
func GenerateCode(now time.Time, randInt func() int) string {
	return PrefixRecharge + now.Format("20060102150405") + fmt.Sprintf("%06d", randInt())
}

// Machine codes carried by this package's errors, matching the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1.
const (
	// CodeValidationFailed mirrors v11 `validation_failed` (422): an unknown
	// request key, a missing/invalid amount, or an amount below the minimum.
	CodeValidationFailed = "validation_failed"
	// CodePayDriverNotSupported mirrors v11 `pay_driver_not_supported` (422):
	// the user-selected channel is not implemented/open for payment.
	CodePayDriverNotSupported = "pay_driver_not_supported"
	// CodeInternalError mirrors v11 `internal_error` (500): the order code
	// could not be made unique within MaxCodeRetry attempts.
	CodeInternalError = "internal_error"
	// CodeNotFound mirrors v11 `not_found` (404): ShowOrder could not find a
	// payment_order row with this code owned by this member.
	CodeNotFound = "not_found"
)

// Sentinel errors returned by this package. They are returned directly
// (unwrapped) so callers can use errors.Is; Code maps them back to the v11
// machine codes. Errors from the injected CouponPricer (coupon_not_found /
// coupon_already_used / coupon_not_applicable) and Store are propagated
// verbatim — they are the coupon/store adapter's to map, not this package's.
var (
	// ErrValidationFailed is returned for a whitelist or amount-shape failure
	// and for an amount below config.pay.min.
	ErrValidationFailed = errors.New("order: validation_failed")
	// ErrPayDriverNotSupported is returned when the selected channel is not
	// implemented or not open for payment.
	ErrPayDriverNotSupported = errors.New("order: pay_driver_not_supported")
	// ErrInternalError is returned when MaxCodeRetry collisions were exhausted.
	ErrInternalError = errors.New("order: internal_error")
	// ErrNotFound is returned by ShowOrder when no payment_order row exists for
	// this code and this member (v11 showOrder merges "code does not exist" and
	// "code belongs to another member" into one not_found 404).
	ErrNotFound = errors.New("order: not_found")
	// ErrCodeCollision is the internal Store signal that a generated code
	// already exists (uk_code). It is not a v11 machine code: the service
	// consumes it to retry and never surfaces it to the HTTP layer.
	ErrCodeCollision = errors.New("order: code collision")
)

// Code returns the v11 machine code for err (e.g. "validation_failed"), or ""
// when err is not one of this package's sentinels. It is the cheap assertion
// hook for tests and HTTP adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrPayDriverNotSupported):
		return CodePayDriverNotSupported
	case errors.Is(err, ErrInternalError):
		return CodeInternalError
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (404/422/500), or 0 when err
// is not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrValidationFailed), errors.Is(err, ErrPayDriverNotSupported):
		return 422
	case errors.Is(err, ErrNotFound):
		return 404
	case errors.Is(err, ErrInternalError):
		return 500
	default:
		return 0
	}
}

// Order is the persisted payment_order view returned by CreateOrder, mirroring
// v11 createOrder's {id, code, price, points, pay_type, status} — with pay_url
// removed because A02 never produces one.
type Order struct {
	ID     int64
	UserID int64
	Status int8
	Code   string
	// Price is the final cash amount as the fixed two-decimal string the
	// payment_order.price decimal(12,2) column stores ("10.00", "10.50").
	// v11's API normalizes whole yuan to an int (10) via YuanAmount::normalize;
	// the HTTP adapter derives that form with quote.FromCents/quote.Normalize
	// from this value (out of scope here).
	Price   string
	Points  int64  // credited points: scale × original (pre-coupon) yuan, truncated
	PayType string // selected channel (driver id)
	// PaidAt is the payment completion timestamp. It is always nil for rows
	// written by CreateOrder: A02 (payment is config-only) means no payment
	// callback ever writes it in this slice; the field exists so ShowOrder can
	// round-trip the column the way v11 showOrder returns it.
	PaidAt *time.Time
	// CreatedAt is the row's insertion timestamp (payment_order.created_at).
	CreatedAt time.Time
}
