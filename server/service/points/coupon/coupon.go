// Package coupon implements the D18 「优惠券有效期与使用门槛」 slice: the
// two reusable business rules of v11 CouponService that every coupon consumer
// (claim list, recharge pricing, vip-group upgrade) shares —
//
//  1. 有效期 (validity window): whether a coupon row is enabled and the current
//     time falls inside its `[start_at, end_at]` window, plus the exact v11
//     `unavailableReason` classification (offline / not_started / expired /
//     out_of_stock) and the claimable-list window filter.
//  2. 使用门槛 (usage threshold): the `min_price` minimum-spend gate and the
//     `applyDiscount` discount arithmetic, including the "zero-price" rejection
//     (`final < 1`).
//
// It mirrors the integer-points path of v11 CouponService::computeVipDiscount /
// ::priceUpgradeOrder (scene=vip): value/min_price are carried in the
// `decimal(10,2)` column but interpreted as whole points, discount `value` is a
// 0<ratio<1 pay ratio, and amounts are int64 points. The recharge (yuan) path
// with its two-decimal float rounding belongs to the trade pricing slice
// (server/service/trade/quote) and is out of scope here; the threshold and
// window primitives below are the shared pieces both paths consume.
//
// The package is self-contained. Persistence is expressed through the Store
// interface (see service.go) so a later GORM adapter can plug the `coupon`
// table without touching this package; tests run against the in-memory store
// with synthetic values only. No database, network or real content is touched.
//
// v11 sources: CouponService::withinWindow / ::unavailableReason /
// ::applyDiscount / ::assertBusinessRules / ::listClaimable /
// ::computeVipDiscount (app/common/service/coupon/CouponService.php),
// ErrorCode coupon_* strings (app/common/enum/ErrorCode.php:392-415) and the
// coupon table DDL (database/migrations/20260910000009_create_points_trade_tables.php:139-157).
//
// The claim transaction (v11 CouponService::claim) with the `coupon_user`
// three-column unique-key seq allocation and the per_user limit is implemented
// in claim.go. Still out of scope and left to other slices: the `target`
// decode/match for scene=recharge (needs PaymentDriverRegistry) and the
// recharge yuan pricing. The HTTP adapter maps the machine codes below 1:1
// (validation_failed, coupon_not_applicable, coupon_not_available and
// coupon_limit_exceeded are all 422; coupon_not_found is 404).
package coupon

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

// Coupon is the minimal view of a `coupon` row needed by the validity-window,
// usage-threshold and mine-list rules. Name is the display name (券名); Value
// and MinPrice are the decimal(10,2) column strings exactly as stored
// ("50.00", "0.90"); for scene=vip they are read as whole points, for discount
// type Value is the 0<ratio<1 pay ratio.
type Coupon struct {
	ID       int64
	Name     string // 优惠券名称 (display only; carried for the mine list join)
	Type     string // TypeAmount | TypeDiscount
	Value    string // decimal(10,2): face value (amount) or pay ratio (discount)
	MinPrice string // decimal(10,2): minimum amount to use the coupon
	Scene    string // SceneAll | SceneRecharge | SceneVIP
	Target   string // raw `coupon.target` JSON: scene=vip → {"groups":[...],"longs":[...]}, scene=recharge → pay_type list, "" = unlimited
	Status   int8   // StatusDisabled(0) | StatusEnabled(1)
	Total    int64  // 发行总量, 0 = 不限
	Received int64  // 已领取数量
	PerUser  int    // 每人限领张数 (>= 1)
	StartAt  *time.Time
	EndAt    *time.Time
}

// Coupon type values (coupon.type column).
const (
	// TypeAmount is 满减: Value is the points deducted off the amount.
	TypeAmount = "amount"
	// TypeDiscount is 折扣: Value is a 0<ratio<1 pay ratio (0.9 = pay 90%).
	TypeDiscount = "discount"
)

// Coupon scene values (coupon.scene column).
const (
	SceneAll      = "all"
	SceneRecharge = "recharge"
	SceneVIP      = "vip"
)

// Coupon status values (coupon.status column).
const (
	// StatusDisabled is 0: 停用, never claimable or usable.
	StatusDisabled int8 = 0
	// StatusEnabled is 1: 启用.
	StatusEnabled int8 = 1
)

// Unavailability reasons returned by UnavailableReasonFor, mirroring v11
// CouponService::unavailableReason's 'offline'|'not_started'|'expired'|
// 'out_of_stock' (v10-compat codes 1003/1004/1005/1007 are derived from these
// by the compat HTTP entry, not by this package).
const (
	UnavailableOffline    = "offline"
	UnavailableNotStarted = "not_started"
	UnavailableExpired    = "expired"
	UnavailableOutOfStock = "out_of_stock"
)

// Pricing/application failure reasons, mirroring v11
// CouponPricingException::reason() for the threshold and discount branches.
const (
	// ReasonMinPrice is "订单金额未达满减门槛": amount < min_price.
	ReasonMinPrice = "min_price"
	// ReasonZero is "全额抵扣券不能创建零元订单": the discounted amount is < 1.
	ReasonZero = "zero"
	// ReasonSceneMismatch is "优惠券场景不匹配": the coupon scene does not
	// allow this order type (vip usage requires scene all|vip).
	ReasonSceneMismatch = "scene_mismatch"
	// ReasonTargetMismatch is "优惠券适用目标不匹配": the scene=vip target
	// (groups/longs) does not contain the purchased group/duration.
	ReasonTargetMismatch = "target_mismatch"
)

// Error is a structured coupon failure. Code is one of the Code* constants
// mirroring a v11 ErrorCode machine name so the HTTP adapter maps it 1:1.
// Reason is set only for coupon_not_applicable failures, to preserve the v11
// CouponPricingException::reason() distinction (min_price / zero).
type Error struct {
	Code   string
	Reason string
}

func (e *Error) Error() string {
	if e.Reason != "" {
		return e.Code + ": " + e.Reason
	}
	return e.Code
}

// Code returns the v11 machine code of err, or "" when err is not one of this
// package's errors. It is the cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Reason returns the pricing reason of err (min_price / zero), or "" when err
// carries none. It is the hook the compat HTTP entry uses to reconstruct v10
// codes.
func Reason(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Reason
	}
	return ""
}

// Machine codes returned by this slice, mirroring v11 ErrorCode strings.
const (
	// CodeValidationFailed mirrors v11 `validation_failed` (422): a write rule
	// (type/value/scene/start_at<end_at) is violated.
	CodeValidationFailed = "validation_failed"
	// CodeCouponNotApplicable mirrors v11 `coupon_not_applicable` (422): the
	// coupon does not apply to this order (below min_price, or zero price).
	CodeCouponNotApplicable = "coupon_not_applicable"
)

// Sentinel errors for the reasons that carry no finer distinction.
var (
	// ErrValidation mirrors v11 validation_failed; returned by Validate.
	ErrValidation = &Error{Code: CodeValidationFailed}
)

// NotApplicable returns a coupon_not_applicable error carrying the given reason
// (ReasonMinPrice or ReasonZero).
func NotApplicable(reason string) *Error {
	return &Error{Code: CodeCouponNotApplicable, Reason: reason}
}

// WithinWindow reports whether now falls inside the coupon's validity window,
// mirroring v11 CouponService::withinWindow: a nil start_at means "open start",
// a nil end_at means "open end", start_at == now is already started and
// end_at == now is still valid (both comparisons are strict). It does not look
// at status, exactly like v11.
func WithinWindow(startAt, endAt *time.Time, now time.Time) bool {
	if startAt != nil && startAt.After(now) {
		return false
	}
	if endAt != nil && endAt.Before(now) {
		return false
	}
	return true
}

// UnavailableReasonFor classifies why a coupon cannot be claimed, mirroring v11
// CouponService::unavailableReason and its fixed priority order: offline
// (missing or disabled) → not_started (start_at in the future) → expired
// (end_at in the past) → out_of_stock (in window and enabled, so the only
// remaining cause is exhausted inventory).
func UnavailableReasonFor(c *Coupon, now time.Time) string {
	if c == nil || c.Status != StatusEnabled {
		return UnavailableOffline
	}
	if c.StartAt != nil && c.StartAt.After(now) {
		return UnavailableNotStarted
	}
	if c.EndAt != nil && c.EndAt.Before(now) {
		return UnavailableExpired
	}
	return UnavailableOutOfStock
}

// MinPrice returns the usage threshold as whole points: v11
// `(int) round((float) $coupon['min_price'])` for scene=vip, computed exactly
// (round half up) without binary float. "0.00" yields 0 (no minimum).
func MinPrice(c *Coupon) (int64, error) {
	h, err := valueHundredths(c.MinPrice)
	if err != nil {
		return 0, ErrValidation
	}
	return roundToUnit(h), nil
}

// ApplyDiscount computes the post-discount points, mirroring v11
// CouponService::applyDiscount for the integer-points path:
//
//   - TypeAmount: max(0, amount - round(value))  — value deducted off, floored
//     at zero;
//   - TypeDiscount: floor(amount * value)         — value is a pay ratio
//     (0.9 = pay 90%), truncated toward zero.
//
// It reports ErrValidation for a malformed value or an unknown type. It does
// not re-check the value range (Validate owns that), mirroring v11 applyDiscount
// which likewise trusts the caller.
func ApplyDiscount(typ, value string, amount int64) (int64, error) {
	switch typ {
	case TypeAmount:
		h, err := valueHundredths(value)
		if err != nil {
			return 0, ErrValidation
		}
		final := amount - roundToUnit(h)
		if final < 0 {
			final = 0
		}
		return final, nil
	case TypeDiscount:
		h, err := valueHundredths(value)
		if err != nil {
			return 0, ErrValidation
		}
		return discountFloor(amount, h), nil
	default:
		return 0, ErrValidation
	}
}

// ComputePrice applies a coupon to an order amount in whole points, mirroring
// the threshold→discount→zero branch of v11 computeVipDiscount: when amount is
// below the MinPrice threshold it returns NotApplicable(ReasonMinPrice); after
// ApplyDiscount, a result below 1 point returns NotApplicable(ReasonZero).
//
// It does not re-check status/window/scene/target: like v11 computeVipDiscount
// the caller must have already established those usage-eligibility facts before
// the threshold check (this package exposes WithinWindow and UnavailableReasonFor
// for that leg).
func ComputePrice(c *Coupon, amount int64) (int64, error) {
	threshold, err := MinPrice(c)
	if err != nil {
		return 0, err
	}
	if amount < threshold {
		return 0, NotApplicable(ReasonMinPrice)
	}
	final, err := ApplyDiscount(c.Type, c.Value, amount)
	if err != nil {
		return 0, err
	}
	if final < 1 {
		return 0, NotApplicable(ReasonZero)
	}
	return final, nil
}

// UsableForVip reports whether the coupon applies to a vip-group upgrade
// purchase of groupID and duration, mirroring the scene gate + scene=vip
// target match of v11 CouponService::computeVipDiscount (the read-only
// eligibility leg that ComputePrice deliberately leaves to the caller):
//
//   - scene must be all or vip, otherwise NotApplicable(ReasonSceneMismatch);
//   - for scene=vip, the decoded target's groups (when non-empty) must contain
//     groupID and its longs (when non-empty) must contain duration, otherwise
//     NotApplicable(ReasonTargetMismatch).
//
// Compose it as: status/window gate (WithinWindow) → UsableForVip → resolve
// base price (trade/upgrade.ResolvePrice) → ComputePrice. A malformed or
// non-object Target decodes to "unlimited" (both dimensions empty), matching
// v11 decodeVipTarget's read-path tolerance for legacy dirty rows.
func UsableForVip(c *Coupon, groupID int64, duration string) error {
	if c.Scene != SceneAll && c.Scene != SceneVIP {
		return NotApplicable(ReasonSceneMismatch)
	}
	if c.Scene == SceneVIP {
		groups, longs := decodeVipTarget(c.Target)
		if len(groups) != 0 && !containsInt64(groups, groupID) {
			return NotApplicable(ReasonTargetMismatch)
		}
		if len(longs) != 0 && !containsString(longs, duration) {
			return NotApplicable(ReasonTargetMismatch)
		}
	}
	return nil
}

// decodeVipTarget decodes the scene=vip coupon.target JSON
// `{"groups":[...], "longs":[...]}` into its two dimensions, mirroring v11
// CouponService::decodeVipTarget. Both keys may be absent or empty; a missing,
// null or non-array value for one key yields an empty ("unlimited") slice for
// that key only while the other key is still decoded — v11 tolerates each key
// independently (the write slice has already validated the shape, so an
// anomalous shape here can only be legacy dirty data).
//
// Element coercion matches v11 array_map('intval') / array_map('strval'): a
// JSON string number "3" → 3 and a float 3.9 → 3 for groups, a JSON number 1 →
// "1" for longs. This keeps the scene=vip target gate fail-closed exactly like
// v11 instead of silently widening a malformed row into "unlimited".
func decodeVipTarget(target string) (groups []int64, longs []string) {
	if target == "" {
		return nil, nil
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal([]byte(target), &decoded); err != nil || decoded == nil {
		return nil, nil
	}
	return decodeVipGroups(decoded["groups"]), decodeVipLongs(decoded["longs"])
}

// decodeVipGroups decodes the groups dimension (or nil when absent/null/non-array).
func decodeVipGroups(raw json.RawMessage) []int64 {
	var elems []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &elems) != nil || elems == nil {
		return nil
	}
	out := make([]int64, 0, len(elems))
	for _, e := range elems {
		out = append(out, jsonIntval(e))
	}
	return out
}

// decodeVipLongs decodes the longs dimension (or nil when absent/null/non-array).
func decodeVipLongs(raw json.RawMessage) []string {
	var elems []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &elems) != nil || elems == nil {
		return nil
	}
	out := make([]string, 0, len(elems))
	for _, e := range elems {
		out = append(out, jsonStrval(e))
	}
	return out
}

// jsonIntval coerces a decoded JSON element to int64 with v11 intval()
// semantics for the scalar shapes a dirty coupon.target can contain: JSON
// numbers truncate toward zero, strings read their leading numeric prefix
// ("3.9" → 3, "abc" → 0), true → 1, false/null → 0. Nested arrays/objects
// (never produced by the write slice) read as 1 when non-empty and 0 when
// empty, matching PHP's int cast.
func jsonIntval(raw json.RawMessage) int64 {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0
	}
	switch x := v.(type) {
	case nil:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		return floatToInt64(x)
	case string:
		return leadingInt(x)
	case []any:
		if len(x) > 0 {
			return 1
		}
		return 0
	case map[string]any:
		return 1
	default:
		return 0
	}
}

// jsonStrval coerces a decoded JSON element to string with v11 strval()
// semantics: strings pass through, JSON numbers render their shortest decimal
// form (1 → "1", 1.5 → "1.5"), true → "1", false/null → "".
func jsonStrval(raw json.RawMessage) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if x {
			return "1"
		}
		return ""
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return x
	default:
		return ""
	}
}

// floatToInt64 truncates a JSON number toward zero, saturating on overflow so
// the result is always a defined int64 (JSON numbers decode as float64; group
// ids are small and always in range).
func floatToInt64(f float64) int64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if f >= 1<<63 {
		return math.MaxInt64
	}
	if f <= -(1 << 63) {
		return math.MinInt64
	}
	return int64(f)
}

// leadingInt reads the leading numeric prefix of a string the way PHP intval()
// does (base 10): optional leading ASCII whitespace, optional sign, then digits
// until the first non-digit — "3.9" → 3, "-12" → -12, "abc" → 0, "" → 0.
// Overflow saturates to int64 min/max like PHP's int cast.
func leadingInt(s string) int64 {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\v' || s[i] == '\f') {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	n, err := strconv.ParseInt(s[start:i], 10, 64)
	if err != nil {
		if neg {
			return math.MinInt64
		}
		return math.MaxInt64
	}
	if neg {
		return -n
	}
	return n
}

func containsInt64(s []int64, v int64) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func containsString(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Validate enforces the write-side business rules of v11
// CouponService::assertBusinessRules that belong to the validity + threshold
// slice:
//
//   - type is amount or discount;
//   - amount: value > 0;
//   - discount: 0 < value < 1;
//   - scene is all/recharge/vip;
//   - when both start_at and end_at are set, start_at < end_at.
//
// The scene=recharge target (payment-driver whitelist) and scene=vip target
// (groups/longs) checks depend on the PaymentDriverRegistry / user_group table
// and are left to the admin write slice; per_user is likewise out of scope
// (v11 normalize forces it to 1). It returns ErrValidation (validation_failed)
// for any violation, uniformly as v11 does.
func Validate(c *Coupon) error {
	switch c.Type {
	case TypeAmount:
		if !positiveDecimal(c.Value) {
			return ErrValidation
		}
	case TypeDiscount:
		if !ratioInOpenUnit(c.Value) {
			return ErrValidation
		}
	default:
		return ErrValidation
	}
	if !validScene(c.Scene) {
		return ErrValidation
	}
	if c.StartAt != nil && c.EndAt != nil && !c.StartAt.Before(*c.EndAt) {
		return ErrValidation
	}
	return nil
}

// validScene reports whether scene is one of all/recharge/vip.
func validScene(scene string) bool {
	switch scene {
	case SceneAll, SceneRecharge, SceneVIP:
		return true
	default:
		return false
	}
}

// errBadDecimal is the internal parse failure for a non-decimal value string.
var errBadDecimal = errors.New("coupon: not a valid non-negative decimal")

// parseDecimal splits a non-negative decimal string into its integer part and
// the raw fractional digit sequence (no trailing-zero normalization). It
// accepts "0", "0.5", "0.50", "100", "100.00" and a leading '+'; it rejects
// "", "-1", "1e2", "10.", non-digit characters and integer parts that overflow
// int64. Leading zeros in the integer part are tolerated, matching PHP's (float)
// cast.
func parseDecimal(s string) (whole int64, frac string, err error) {
	if s == "" {
		return 0, "", errBadDecimal
	}
	if s[0] == '+' {
		s = s[1:]
	}
	if s == "" || s[0] == '-' {
		return 0, "", errBadDecimal
	}
	intPart := s
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart = s[:i]
		frac = s[i+1:]
		if frac == "" {
			return 0, "", errBadDecimal
		}
	}
	if intPart == "" || !allDigits(intPart) || (frac != "" && !allDigits(frac)) {
		return 0, "", errBadDecimal
	}
	whole, err = strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0, "", errBadDecimal
	}
	return whole, frac, nil
}

// valueHundredths converts a decimal string to its fixed-point hundredths value
// (value × 100), rounding half up on the third fractional digit so values with
// more than two decimals match the decimal(10,2) column round-trip ("0.925" →
// 93). It returns errBadDecimal for malformed input.
func valueHundredths(s string) (int64, error) {
	whole, frac, err := parseDecimal(s)
	if err != nil {
		return 0, err
	}
	if whole > (math.MaxInt64-99)/100 {
		return 0, errBadDecimal
	}
	h := whole * 100
	switch {
	case len(frac) == 0:
		// no fractional part
	case len(frac) == 1:
		h += int64(frac[0]-'0') * 10
	default:
		h += int64(frac[0]-'0')*10 + int64(frac[1]-'0')
		if len(frac) >= 3 && frac[2] >= '5' {
			h++
		}
	}
	return h, nil
}

// roundToUnit rounds a hundredths value to whole units, half up (the v11
// `(int) round((float) $value)` cast for non-negative input). 4950 → 50,
// 4999 → 50, 9949 → 99, 9950 → 100.
func roundToUnit(hundredths int64) int64 {
	return (hundredths + 50) / 100
}

// discountFloor computes floor(amount × ratioHundredths / 100) exactly in
// int64 for non-negative amount and ratioHundredths, without a float multiply.
// It splits amount = 100·q + r so q·ratioHundredths + r·ratioHundredths/100
// equals the floor of the product; for a discount ratio (ratioHundredths < 100)
// the first term is < amount, so no overflow occurs for any amount that fits
// int64. amount must be >= 0.
func discountFloor(amount, ratioHundredths int64) int64 {
	q := amount / 100
	r := amount % 100
	return q*ratioHundredths + r*ratioHundredths/100
}

// positiveDecimal reports whether the decimal string is strictly greater than
// zero ("0.00" and "0" are false; "0.01" and "1" are true). It returns false
// for malformed input.
func positiveDecimal(s string) bool {
	whole, frac, err := parseDecimal(s)
	if err != nil {
		return false
	}
	return whole > 0 || hasNonZeroDigit(frac)
}

// ratioInOpenUnit reports whether the decimal string lies in the open interval
// (0, 1), the v11 discount-value range. It returns false for malformed input.
func ratioInOpenUnit(s string) bool {
	whole, frac, err := parseDecimal(s)
	if err != nil {
		return false
	}
	return whole == 0 && hasNonZeroDigit(frac)
}

func hasNonZeroDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return true
		}
	}
	return false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
