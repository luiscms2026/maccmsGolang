package couponadmin

import (
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/coupon"
)

// The decode layer mirrors the v11 controller's "校验形状 → array_diff_key →
// Service" split: DecodeAdminCouponQuery enforces the /admin/coupons query-key
// whitelist and the per-field shape rules of CouponListValidate (unknown key →
// ErrUnknownKey; a bad field value → ErrAdminValidation, both 422
// validation_failed), leaving only the cross-field filter application to
// Service.List. Query params arrive as a single-valued map (the HTTP adapter's
// url.Values.Get()); integer fields are parsed strictly — "1.5", "1e3", "abc"
// and negatives are rejected rather than silently coerced, matching the
// project's ConcernsStrictIntegers direction (a deliberate tightening over
// v11's non-strict `integer` rule).

// couponListQueryKeys is the v11 /admin/coupons query-key whitelist
// (app/admin/controller/Coupon.php index(): status, scene, type, validity, wd,
// page, per_page). Any other key is rejected validation_failed.
var couponListQueryKeys = map[string]bool{
	"status":   true,
	"scene":    true,
	"type":     true,
	"validity": true,
	"wd":       true,
	"page":     true,
	"per_page": true,
}

// ListQuery is the decoded GET /admin/coupons query: the admin List filters
// plus the pagination. Page defaults to 1 and PerPage to 20 (v11 Coupon::index
// defaults), matching the {items,total} adminList result the List method
// returns.
type ListQuery struct {
	Filter  ListFilter
	Page    int
	PerPage int
}

// DecodeAdminCouponQuery decodes GET /admin/coupons query params. It enforces
// the v11 controller's two shape gates in order:
//
//  1. array_diff_key against the whitelist — an unknown key returns
//     ErrUnknownKey (validation_failed, 422), so a typo can never be silently
//     ignored;
//  2. CouponListValidate's per-field rules — status ∈ {0,1}, scene ∈
//     {all,recharge,vip}, type ∈ {amount,discount}, validity ∈ {active,expired},
//     wd ≤100 runes, page ≥1 and per_page ∈ [1,100] — a violation returns
//     ErrAdminValidation (validation_failed, 422).
//
// Absent keys take their defaults (page 1, per_page 20, every filter empty).
func DecodeAdminCouponQuery(params map[string]string) (ListQuery, error) {
	if err := rejectUnknownCouponKeys(params); err != nil {
		return ListQuery{}, err
	}

	q := ListQuery{Page: 1, PerPage: 20}

	if raw, ok := params["status"]; ok {
		v, err := strconv.Atoi(raw)
		if err != nil || (v != StatusDisabled && v != StatusEnabled) {
			return ListQuery{}, ErrAdminValidation
		}
		q.Filter.Status = &v
	}

	if raw, ok := params["scene"]; ok {
		if !validScene(raw) {
			return ListQuery{}, ErrAdminValidation
		}
		q.Filter.Scene = raw
	}

	if raw, ok := params["type"]; ok {
		if raw != coupon.TypeAmount && raw != coupon.TypeDiscount {
			return ListQuery{}, ErrAdminValidation
		}
		q.Filter.Type = raw
	}

	if raw, ok := params["validity"]; ok {
		if raw != validityActive && raw != validityExpired {
			return ListQuery{}, ErrAdminValidation
		}
		q.Filter.Validity = raw
	}

	if raw, ok := params["wd"]; ok {
		if utf8.RuneCountInString(raw) > wdMaxLength {
			return ListQuery{}, ErrAdminValidation
		}
		q.Filter.WD = raw
	}

	if raw, ok := params["page"]; ok {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			return ListQuery{}, ErrAdminValidation
		}
		q.Page = v
	}

	if raw, ok := params["per_page"]; ok {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 100 {
			return ListQuery{}, ErrAdminValidation
		}
		q.PerPage = v
	}

	return q, nil
}

// rejectUnknownCouponKeys returns ErrUnknownKey when params holds any key
// outside couponListQueryKeys (v11 array_diff_key).
func rejectUnknownCouponKeys(params map[string]string) error {
	for k := range params {
		if !couponListQueryKeys[k] {
			return ErrUnknownKey
		}
	}
	return nil
}
