package ledgeradmin

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// The decode layer mirrors the v11 controller's "校验形状 → array_diff_key →
// Service" split: Decode* enforces the single-field shape rules and the
// unknown-key rejection (422 validation_failed), leaving the cross-field rules
// (date pairing) and the delete-target semantics to the service. Query params
// arrive as a single-valued map (the HTTP adapter's url.Values.Get()); integer
// fields are parsed strictly — "1.5", "1e3", "abc" and negatives are rejected
// rather than silently coerced, matching the project's ConcernsStrictIntegers
// direction (a deliberate tightening over v11's non-strict `integer` rule).

// Defaults and bounds mirrored from v11
// AdminPointsGlobalLedgerListValidate + BatchDeleteTarget.
const (
	// DefaultPerPage is the v11 default page size (adminLedger per_page default).
	DefaultPerPage = 20

	maxPerPage    = 100
	maxBizTypeLen = 50
	maxDateLen    = 32

	// MaxDeleteIDs is v11 BatchDeleteTarget::MAX_IDS: ids may hold 1..1000
	// positive integers.
	MaxDeleteIDs = 1000
)

// adminLedgerQueryKeys is the v11 Points::index key whitelist
// (AdminPointsGlobalLedgerListValidate + array_diff_key).
var adminLedgerQueryKeys = map[string]bool{
	"user_id":          true,
	"biz_type":         true,
	"commission_level": true,
	"start_date":       true,
	"end_date":         true,
	"page":             true,
	"per_page":         true,
}

// DecodeAdminLedgerQuery decodes GET /admin/points/ledger query params into a
// resolved Filter (defaults applied). An unknown key returns ErrUnknownKey
// (422); a malformed value returns its field's sentinel (all 422).
func DecodeAdminLedgerQuery(params map[string]string) (Filter, error) {
	if err := rejectUnknown(params, adminLedgerQueryKeys); err != nil {
		return Filter{}, err
	}
	f := Filter{Page: 1, PerPage: DefaultPerPage}

	userID, err := int64Param(params, "user_id", ErrBadUserID)
	if err != nil {
		return Filter{}, err
	}
	if userID != nil && *userID < 1 {
		return Filter{}, ErrBadUserID
	}
	f.UserID = userID

	if raw, ok := params["biz_type"]; ok {
		if len(raw) > maxBizTypeLen {
			return Filter{}, ErrBadBizType
		}
		f.BizType = raw
	}

	level, err := intParam(params, "commission_level", ErrBadCommissionLevel)
	if err != nil {
		return Filter{}, err
	}
	if level != nil && (*level < 1 || *level > 3) {
		return Filter{}, ErrBadCommissionLevel
	}
	f.CommissionLevel = level

	if raw, ok := params["start_date"]; ok {
		if len(raw) > maxDateLen {
			return Filter{}, ErrBadDate
		}
		f.StartDate = raw
	}
	if raw, ok := params["end_date"]; ok {
		if len(raw) > maxDateLen {
			return Filter{}, ErrBadDate
		}
		f.EndDate = raw
	}

	page, err := intParam(params, "page", ErrBadPage)
	if err != nil {
		return Filter{}, err
	}
	if page != nil {
		if *page < 1 {
			return Filter{}, ErrBadPage
		}
		f.Page = *page
	}

	perPage, err := intParam(params, "per_page", ErrBadPerPage)
	if err != nil {
		return Filter{}, err
	}
	if perPage != nil {
		if *perPage < 1 || *perPage > maxPerPage {
			return Filter{}, ErrBadPerPage
		}
		f.PerPage = *perPage
	}

	return f, nil
}

// DecodeDeleteTarget decodes a points_log batch-delete body, the v11
// BatchDeleteTarget::parse shape: a JSON object with exactly one of
// `{ids: [positive ints, 1..1000]}` or `{all: true}`.
func DecodeDeleteTarget(raw []byte) (DeleteTarget, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return DeleteTarget{}, ErrDeleteNotObject
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(t, &obj); err != nil {
		return DeleteTarget{}, ErrDeleteNotObject
	}

	_, hasIDs := obj["ids"]
	_, hasAll := obj["all"]
	if len(obj) != 1 || hasIDs == hasAll {
		return DeleteTarget{}, ErrDeleteKeys
	}

	if hasAll {
		var all bool
		if err := json.Unmarshal(obj["all"], &all); err != nil || !all {
			return DeleteTarget{}, ErrDeleteAll
		}
		return DeleteTarget{All: true}, nil
	}

	ids, err := decodeStrictIDs(obj["ids"])
	if err != nil {
		return DeleteTarget{}, err
	}
	return DeleteTarget{IDs: ids}, nil
}

// decodeStrictIDs decodes the `ids` member as a JSON array of 1..1000 strict
// positive integers (no fractions, exponents, leading zeros, negatives or
// non-number members), de-duplicating while preserving first-occurrence order.
func decodeStrictIDs(raw json.RawMessage) ([]int64, error) {
	var elems []json.RawMessage
	if err := json.Unmarshal(raw, &elems); err != nil {
		return nil, ErrDeleteIDs
	}
	if len(elems) == 0 || len(elems) > MaxDeleteIDs {
		return nil, ErrDeleteIDs
	}

	ids := make([]int64, 0, len(elems))
	seen := make(map[int64]struct{}, len(elems))
	for _, e := range elems {
		s := string(bytes.TrimSpace(e))
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil || !strictPosIntString(s) || v < 1 {
			return nil, ErrDeleteIDs
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		ids = append(ids, v)
	}
	return ids, nil
}

// strictPosIntString reports whether s is the canonical decimal form of a
// positive integer: non-empty, all digits, no leading zero.
func strictPosIntString(s string) bool {
	if s == "" || s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// rejectUnknown returns ErrUnknownKey when params holds any key outside allowed
// (v11 array_diff_key).
func rejectUnknown(params map[string]string, allowed map[string]bool) error {
	for k := range params {
		if !allowed[k] {
			return ErrUnknownKey
		}
	}
	return nil
}

// intParam parses an optional integer query param. Absent means nil; a present
// value must parse as a decimal integer (strict), otherwise bad is returned.
func intParam(params map[string]string, key string, bad error) (*int, error) {
	raw, ok := params[key]
	if !ok {
		return nil, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return nil, bad
	}
	return &v, nil
}

// int64Param parses an optional int64 query param. Absent means nil; a present
// value must parse as a decimal integer, otherwise bad is returned.
func int64Param(params map[string]string, key string, bad error) (*int64, error) {
	raw, ok := params[key]
	if !ok {
		return nil, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, bad
	}
	return &v, nil
}
