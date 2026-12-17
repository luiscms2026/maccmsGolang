package accesslog

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// The decode layer mirrors the v11 controller's "校验形状 → array_diff_key →
// Service" split: Decode* enforces the single-field shape rules and the
// unknown-key rejection (422 validation_failed), leaving the cross-field rules
// (from/to pairing + range, days computation, referer prefix matching,
// visit_mid, delete target semantics) to the services. Query params arrive as
// a single-valued map (the HTTP adapter's url.Values.Get()); integer fields are
// parsed strictly — "1.5", "1e3", "abc" and negatives are rejected rather than
// silently coerced, matching the project's ConcernsStrictIntegers direction
// (a deliberate tightening over v11's non-strict `integer` rule).

// AccessLogQueryKeys is the v11 AccessLog LIST_KNOWN_KEYS whitelist.
var accessLogQueryKeys = map[string]bool{
	"method": true, "status_code": true, "is_admin": true, "from": true, "to": true, "page": true, "per_page": true,
}

// DecodeAccessLogQuery decodes GET /admin/access-logs query params.
func DecodeAccessLogQuery(params map[string]string) (AccessLogQuery, error) {
	if err := rejectUnknown(params, accessLogQueryKeys); err != nil {
		return AccessLogQuery{}, err
	}
	q := AccessLogQuery{}

	if method, ok := params["method"]; ok && len(method) > 10 {
		return AccessLogQuery{}, ErrBadMethod
	} else if ok {
		q.Method = method
	}

	statusCode, err := intParam(params, "status_code", ErrBadStatusCode)
	if err != nil {
		return AccessLogQuery{}, err
	}
	if statusCode != nil && (*statusCode < 100 || *statusCode > 599) {
		return AccessLogQuery{}, ErrBadStatusCode
	}
	q.StatusCode = statusCode

	isAdmin, err := boolParam(params, "is_admin")
	if err != nil {
		return AccessLogQuery{}, err
	}
	q.IsAdmin = isAdmin

	q.From = params["from"]
	q.To = params["to"]

	page, err := intParam(params, "page", ErrBadPage)
	if err != nil {
		return AccessLogQuery{}, err
	}
	if page != nil && *page < 1 {
		return AccessLogQuery{}, ErrBadPage
	}
	q.Page = page

	perPage, err := intParam(params, "per_page", ErrBadPerPage)
	if err != nil {
		return AccessLogQuery{}, err
	}
	if perPage != nil && (*perPage < 1 || *perPage > maxPerPageAccessLog) {
		return AccessLogQuery{}, ErrBadPerPage
	}
	q.PerPage = perPage

	return q, nil
}

// UserAccessLogQueryKeys is the v11 UserAccessLog index key whitelist.
var userAccessLogQueryKeys = map[string]bool{
	"user_id": true, "action": true, "ip": true, "user_name": true, "anonymized": true, "page": true, "per_page": true,
}

// DecodeUserAccessLogQuery decodes GET /admin/user-access-logs query params.
func DecodeUserAccessLogQuery(params map[string]string) (UserAccessLogQuery, error) {
	if err := rejectUnknown(params, userAccessLogQueryKeys); err != nil {
		return UserAccessLogQuery{}, err
	}
	q := UserAccessLogQuery{}

	userID, err := int64Param(params, "user_id", ErrBadUserID)
	if err != nil {
		return UserAccessLogQuery{}, err
	}
	if userID != nil && *userID < 0 {
		return UserAccessLogQuery{}, ErrBadUserID
	}
	q.UserID = userID

	if action, ok := params["action"]; ok && action != "" {
		if !IsUserAccessLogAction(action) {
			return UserAccessLogQuery{}, ErrBadAction
		}
		q.Action = action
	}

	q.IP = params["ip"]
	q.UserName = params["user_name"]

	anonymized, err := intParam(params, "anonymized", ErrBadAnonymized)
	if err != nil {
		return UserAccessLogQuery{}, err
	}
	if anonymized != nil && (*anonymized < 0 || *anonymized > 1) {
		return UserAccessLogQuery{}, ErrBadAnonymized
	}
	q.Anonymized = anonymized

	page, err := intParam(params, "page", ErrBadPage)
	if err != nil {
		return UserAccessLogQuery{}, err
	}
	if page != nil && *page < 1 {
		return UserAccessLogQuery{}, ErrBadPage
	}
	q.Page = page

	perPage, err := intParam(params, "per_page", ErrBadPerPage)
	if err != nil {
		return UserAccessLogQuery{}, err
	}
	if perPage != nil && (*perPage < 1 || *perPage > maxPerPageUserAccessLog) {
		return UserAccessLogQuery{}, ErrBadPerPage
	}
	q.PerPage = perPage

	return q, nil
}

// VisitQueryKeys is the v11 Visit index key whitelist.
var visitQueryKeys = map[string]bool{
	"user_id": true, "days": true, "referer": true, "page": true, "per_page": true,
}

// DecodeVisitQuery decodes GET /admin/visits query params.
func DecodeVisitQuery(params map[string]string) (VisitQuery, error) {
	if err := rejectUnknown(params, visitQueryKeys); err != nil {
		return VisitQuery{}, err
	}
	q := VisitQuery{}

	userID, err := int64Param(params, "user_id", ErrBadUserID)
	if err != nil {
		return VisitQuery{}, err
	}
	if userID != nil && *userID < 1 {
		return VisitQuery{}, ErrBadUserID
	}
	q.UserID = userID

	days, err := intParam(params, "days", ErrBadDays)
	if err != nil {
		return VisitQuery{}, err
	}
	if days != nil && (*days < 0 || *days > 36500) {
		return VisitQuery{}, ErrBadDays
	}
	q.Days = days

	if referer, ok := params["referer"]; ok {
		if len(referer) > 255 {
			return VisitQuery{}, ErrBadReferer
		}
		q.Referer = referer
		q.RefererSet = true
	}

	page, err := intParam(params, "page", ErrBadPage)
	if err != nil {
		return VisitQuery{}, err
	}
	if page != nil && *page < 1 {
		return VisitQuery{}, ErrBadPage
	}
	q.Page = page

	perPage, err := intParam(params, "per_page", ErrBadPerPage)
	if err != nil {
		return VisitQuery{}, err
	}
	if perPage != nil && (*perPage < 1 || *perPage > maxPerPageVisit) {
		return VisitQuery{}, ErrBadPerPage
	}
	q.PerPage = perPage

	return q, nil
}

// DecodeDeleteTarget decodes a user_access_log/visit batch-delete body, the
// v11 BatchDeleteTarget::parse shape: a JSON object with exactly one of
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

// boolParam parses an optional 0/1 query param into *bool. Absent means nil.
func boolParam(params map[string]string, key string) (*bool, error) {
	raw, ok := params[key]
	if !ok {
		return nil, nil
	}
	switch raw {
	case "0":
		b := false
		return &b, nil
	case "1":
		b := true
		return &b, nil
	default:
		return nil, ErrBadIsAdmin
	}
}
