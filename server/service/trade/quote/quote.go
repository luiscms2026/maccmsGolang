// Package quote implements the D09 recharge-order pricing slice: precise
// yuan↔cents amount handling (the Go equivalent of v11
// app/common/service/trade/YuanAmount.php) and the server-side points quote
// (points = scale × amount, plus the minimum-recharge check) that v11
// OrderService::placeOrder / insertOrderRow apply before a `payment_order` row
// is inserted (app/common/service/trade/OrderService.php:367-374,509-523).
//
// Amounts are always carried as int64 cents or decimal strings, never float64,
// per the A04/B rule that forbids float from money comparisons
// (docs/reference/domains/09-trade.md §B). This package is pure: it performs
// no persistence, no network I/O and no payment-driver work (A02). The GORM
// adapter and the OrderService slice own the surrounding transaction and the
// `payment_order` row; this package only computes the price/points quote.
//
// Points are computed as scale × amountCents / 100 (integer division). For
// non-negative amounts this equals the v11 (int)($scale * $original) cast of
// scale × yuan (insertOrderRow OrderService.php:519), so fractional points are
// truncated toward zero and no float is involved.
package quote

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// CodeValidationFailed is the v11 machine code for a recharge amount below the
// configured minimum (ErrorCode::ValidationFailed, HTTP 422).
const CodeValidationFailed = "validation_failed"

var (
	// ErrValidationFailed is returned by Quote when amountCents is below the
	// minimum recharge amount. It maps to the v11 machine code
	// validation_failed (422).
	ErrValidationFailed = errors.New("quote: validation_failed")
	// ErrInvalidAmount is returned by ToCents/Normalize when the decimal string
	// is not a valid non-negative amount ("", "-1", "1e2", "10.", ...).
	ErrInvalidAmount = errors.New("quote: invalid amount")
	// ErrPointsOverflow is returned by Quote when scale × amountCents would
	// overflow int64, so the credited points cannot be represented. It has no
	// v11 machine code (the wiring layer maps it to an internal error).
	ErrPointsOverflow = errors.New("quote: points overflow")
)

// Code maps err to the v11 machine code, or "" when err is not one of this
// package's errors. It is the cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// Parse converts a strict "yuan, at most two decimals" string to cents. It
// mirrors YuanAmount::parse (regex ^(\d+)(?:\.(\d{1,2}))?$): "10", "10.5",
// "10.50" and "0.07" are accepted; negative, scientific, empty, three-or-more
// decimals and a trailing dot return ok == false.
func Parse(raw string) (int64, bool) {
	intPart := raw
	frac := ""
	if i := strings.IndexByte(raw, '.'); i >= 0 {
		intPart = raw[:i]
		frac = raw[i+1:]
		if len(frac) == 0 || len(frac) > 2 {
			return 0, false
		}
	}
	if intPart == "" || !allDigits(intPart) || (frac != "" && !allDigits(frac)) {
		return 0, false
	}
	whole, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0, false
	}
	var f int64
	if frac != "" {
		if len(frac) == 1 {
			frac += "0"
		}
		f, err = strconv.ParseInt(frac, 10, 64)
		if err != nil {
			return 0, false
		}
	}
	cents, ok := mulAdd100(whole, f)
	if !ok {
		return 0, false
	}
	return cents, true
}

// ToCents converts a non-negative decimal string to cents, rounding to the
// nearest cent (half away from zero) when more than two decimals are supplied.
// It mirrors YuanAmount::toCents = (int) round((float)$yuan * 100), but parses
// exactly (no binary float), so "0.29" is exactly 29 cents and never suffers
// the 28.9999… drift of a float multiply. A leading '+' is tolerated; a
// leading '-' is rejected (money amounts in v11 never carry a sign).
func ToCents(yuan string) (int64, error) {
	s := strings.TrimSpace(yuan)
	if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	if s == "" || strings.HasPrefix(s, "-") {
		return 0, ErrInvalidAmount
	}

	intPart := s
	frac := ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart = s[:i]
		frac = s[i+1:]
		if frac == "" {
			return 0, ErrInvalidAmount
		}
	}
	if intPart == "" || !allDigits(intPart) || (frac != "" && !allDigits(frac)) {
		return 0, ErrInvalidAmount
	}
	whole, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0, ErrInvalidAmount
	}

	var fracCents int64
	switch len(frac) {
	case 0:
		// no fractional part
	case 1:
		f, _ := strconv.ParseInt(frac, 10, 64)
		fracCents = f * 10
	case 2:
		f, _ := strconv.ParseInt(frac, 10, 64)
		fracCents = f
	default:
		f, _ := strconv.ParseInt(frac[:2], 10, 64)
		fracCents = f
		// round half away from zero on the third fractional digit (only the
		// third digit matters for rounding to two decimals).
		if frac[2] >= '5' {
			fracCents++
		}
	}
	cents, ok := mulAdd100(whole, fracCents)
	if !ok {
		return 0, ErrInvalidAmount
	}
	return cents, nil
}

// FromCents formats cents as a yuan string, mirroring YuanAmount::fromCents:
// a whole yuan renders as the bare integer (1000 -> "10") and otherwise as a
// decimal with no trailing zero (1050 -> "10.5", 1005 -> "10.05", 7 -> "0.07").
// Cents must be non-negative.
func FromCents(cents int64) string {
	if cents%100 == 0 {
		return strconv.FormatInt(cents/100, 10)
	}
	whole := cents / 100
	frac := cents % 100
	if frac%10 == 0 {
		return strconv.FormatInt(whole, 10) + "." + strconv.FormatInt(frac/10, 10)
	}
	return strconv.FormatInt(whole, 10) + "." + pad2(frac)
}

// FormatCents formats cents as the fixed two-decimal string used by the
// `payment_order.price` decimal(12,2) column (1000 -> "10.00", 1050 -> "10.50",
// 7 -> "0.07"). It is the DB/display companion to FromCents' normalized form.
func FormatCents(cents int64) string {
	whole := cents / 100
	frac := cents % 100
	return strconv.FormatInt(whole, 10) + "." + pad2(frac)
}

// Normalize mirrors YuanAmount::normalize: it rounds the yuan string to cents
// then formats it back ("20.00" -> "20", "19.90" -> "19.9", "19.999" -> "20").
func Normalize(yuan string) (string, error) {
	c, err := ToCents(yuan)
	if err != nil {
		return "", err
	}
	return FromCents(c), nil
}

// QuoteResult is the server-side pricing for a recharge order without a coupon.
type QuoteResult struct {
	// AmountCents is the precise order amount in cents.
	AmountCents int64
	// Points is the credited-points quote: scale × amount in yuan, truncated
	// to an integer (v11 insertOrderRow: (int)($scale * $original)). A coupon
	// only reduces cash, never points, so points are quoted against the
	// original amount.
	Points int64
	// Price is the amount rendered as the v11 API price field
	// (YuanAmount::normalize of the amount: "10", "10.5", "10.05").
	Price string
}

// Quote computes the recharge-order pricing. amountCents is the precise amount
// in cents, scale the integer points-per-yuan multiplier (config.pay.scale) and
// minCents the minimum recharge amount in cents (config.pay.min). It mirrors
// v11 OrderService::placeOrder (minimum check) and insertOrderRow (points):
// when minCents is positive and the amount is below it, it returns
// ErrValidationFailed and no quote; otherwise Points = scale × amountCents / 100.
func Quote(amountCents, scale, minCents int64) (QuoteResult, error) {
	if minCents > 0 && amountCents < minCents {
		return QuoteResult{}, ErrValidationFailed
	}
	// Guard scale × amountCents from int64 overflow before the /100 division
	// (scale is a non-negative points-per-yuan multiplier in v11).
	if scale > 0 && amountCents > math.MaxInt64/scale {
		return QuoteResult{}, ErrPointsOverflow
	}
	prod := scale * amountCents
	return QuoteResult{
		AmountCents: amountCents,
		Points:      prod / 100,
		Price:       FromCents(amountCents),
	}, nil
}

// mulAdd100 returns whole*100 + add, reporting whether the result fits in
// int64. whole and add must be non-negative (add ≤ 100); negative money
// amounts are rejected before this point. It is the precise overflow guard
// behind Parse/ToCents: a decimal string whose cents form would wrap int64 is
// rejected instead of silently producing a wrong value.
func mulAdd100(whole, add int64) (int64, bool) {
	if whole > (math.MaxInt64-add)/100 {
		return 0, false
	}
	return whole*100 + add, true
}

// allDigits reports whether s is non-empty and made only of ASCII digits.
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

// pad2 renders a value in [0,99] as exactly two digits.
func pad2(v int64) string {
	if v < 10 {
		return "0" + strconv.FormatInt(v, 10)
	}
	return strconv.FormatInt(v, 10)
}
