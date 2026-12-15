// Package playfail implements the D02 「播放失败反馈」 shared-validation and
// event-normalization slice for the two native report entries:
//
//   - POST /api/play-fails          (app/api/controller/PlayFail::report)
//   - POST /api/vods/{id}/play-fail (app/api/controller/Vod::playFail,
//     deprecated compatibility entry)
//
// Both converge on v11 PlayFailReportService::report
// (app/common/service/playfail/PlayFailReportService.php): the legacy
// controller merges the URL-path vod_id back into the request body and then
// calls the same report() as the top-level endpoint, so there is no path that
// bypasses the shared rules through the old entry (stage-12 task-12C audit
// ruling). This package owns exactly the two parts named in the task — the
// shared shape validation (report()'s unknown-key / required-key / strict-uint
// / event / reason checks) and the event normalization (fail → fail_count +
// last_fail_ip, switch → switch_count, keyed by "vod_id:sid:nid") — and
// nothing else. It is a pure, self-contained slice with no database, cache or
// network.
//
// Out of scope, injected by the caller and not yet built in Go: the IP rate
// limits (SocialRateLimiter: 60s/30 per IP, 300s/1 per IP per route), the
// playback-route existence check (routeExists: nid=0 checks sid only), the
// CounterBuffer incr and the reason logging. The caller applies them, in that
// order, after a successful Normalize/NormalizeLegacy.
package playfail

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
)

// Event is the reported playback event, normalized from the wire value.
type Event string

// The two events accepted by v11 report(). fail increments fail_count (and
// remembers the client IP as last_fail_ip); switch increments switch_count.
const (
	EventFail   Event = "fail"
	EventSwitch Event = "switch"
)

// Reason codes accepted for the optional reason field (v11 REASONS).
const (
	ReasonError      = "error"
	ReasonTimeout    = "timeout"
	ReasonScriptLoad = "script_load"
)

// CodeValidationFailed is the single 422 machine code for every rejection in
// this slice (v11 ErrorCode::ValidationFailed).
const CodeValidationFailed = "validation_failed"

// Column-width caps. They bound the legacy entry's VodPlayFailValidate range
// checks (sid 0..255, nid 0..65535). The top-level endpoint's report() does
// not range-check in v11 — out-of-range values fail the routeExists check
// instead — so these caps are enforced by NormalizeLegacy only, not Normalize.
const (
	MaxSID = 255
	MaxNID = 65535
)

// maxIPLen is the varchar(45) width of vod_play_fail.last_fail_ip
// (model/VodPlayFail.php:95). fail events truncate the client IP to this many
// runes before storing it.
const maxIPLen = 45

// requiredKeys is v11 REQUIRED_KEYS, in report() order.
var requiredKeys = []string{"vod_id", "sid", "nid", "event"}

// request is a raw report request body decoded as a JSON object. Values stay
// as json.RawMessage so presence (key exists) stays distinguishable from null,
// and number-vs-string stays distinguishable for the strict-integer rules.
type request map[string]json.RawMessage

// Report is the validated, normalized outcome of one report request — the
// canonical shape both entries produce before the caller applies rate limits,
// the route-existence check and the counter write.
type Report struct {
	VodID int
	SID   int
	NID   int
	Event Event
	// Reason is the optional client-reported cause; "" when absent. Normalize
	// only ever returns a reason from {error, timeout, script_load}, so a
	// non-empty value means "should log".
	Reason string
}

// Member returns the vod_play_fail CounterBuffer member key "vod_id:sid:nid"
// under which the event is counted (v11 "{$vodId}:{$sid}:{$nid}").
func (r Report) Member() string {
	return strconv.Itoa(r.VodID) + ":" + strconv.Itoa(r.SID) + ":" + strconv.Itoa(r.NID)
}

// CounterField returns the counter column the event increments: fail_count for
// fail, switch_count for switch.
func (r Report) CounterField() string {
	if r.Event == EventFail {
		return "fail_count"
	}
	return "switch_count"
}

// RecordsFail reports whether the event is a fail. Only fail events remember
// the client IP (last_fail_ip) before the counter flush — v11 recordFail stores
// the IP first, then increments fail_count, so a synchronous buffer flush can
// already read the IP.
func (r Report) RecordsFail() bool {
	return r.Event == EventFail
}

// TruncateIP mirrors the last_fail_ip column width: the client IP is cut to 45
// characters (v11 mb_substr($ip, 0, 45)). IP addresses are ASCII, so rune
// length equals byte length in practice; rune-based truncation keeps the
// mb_substr character semantics.
func TruncateIP(ip string) string {
	runes := []rune(ip)
	if len(runes) <= maxIPLen {
		return ip
	}
	return string(runes[:maxIPLen])
}

// ValidationError is a structured playfail-validation failure. Code is always
// CodeValidationFailed for this slice (v11 normalizes every rule here to the
// same 422 code).
type ValidationError struct {
	Code string
}

func (e *ValidationError) Error() string { return e.Code }

// ValidationCode returns the machine code of a ValidationError, or "" if err
// is not one. It is the cheap assertion hook for tests and HTTP adapters.
func ValidationCode(err error) string {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Code
	}
	return ""
}

// Normalize validates and normalizes the top-level entry POST /api/play-fails:
// body carries vod_id together with sid/nid/event(/reason). It implements
// report()'s shared validation and returns the canonical Report.
func Normalize(body json.RawMessage) (Report, error) {
	req, err := decodeRequest(body)
	if err != nil {
		return Report{}, err
	}
	return normalize(req)
}

// NormalizeLegacy validates and normalizes the deprecated compatibility entry
// POST /api/vods/{id}/play-fail. pathVodID is the URL-path id segment; it is
// merged over any vod_id in the body (v11 array_merge puts vod_id last, so the
// path always wins and the client cannot spoof it). The body is first checked
// with the legacy VodPlayFailValidate shape (sid 0..255, nid 0..65535,
// required event), then the merged request goes through the same shared
// normalize as the top-level entry.
func NormalizeLegacy(pathVodID int, body json.RawMessage) (Report, error) {
	req, err := decodeRequest(body)
	if err != nil {
		return Report{}, err
	}
	if err := validateLegacyShape(req); err != nil {
		return Report{}, err
	}
	req["vod_id"] = json.RawMessage(strconv.Itoa(pathVodID))
	return normalize(req)
}

// normalize implements v11 report()'s shared validation, in report() order:
// unknown keys → required keys → strict uint (vod_id/sid/nid) → reason → event.
func normalize(req request) (Report, error) {
	for k := range req {
		if !allowedKey(k) {
			return Report{}, &ValidationError{Code: CodeValidationFailed}
		}
	}
	for _, k := range requiredKeys {
		if _, ok := req[k]; !ok {
			return Report{}, &ValidationError{Code: CodeValidationFailed}
		}
	}

	vodID, ok := strictUint(req["vod_id"])
	if !ok {
		return Report{}, &ValidationError{Code: CodeValidationFailed}
	}
	sid, ok := strictUint(req["sid"])
	if !ok {
		return Report{}, &ValidationError{Code: CodeValidationFailed}
	}
	nid, ok := strictUint(req["nid"])
	if !ok {
		return Report{}, &ValidationError{Code: CodeValidationFailed}
	}

	reason := ""
	if raw, present := req["reason"]; present {
		s, ok := jsonStringValue(raw)
		if !ok || !isReason(s) {
			return Report{}, &ValidationError{Code: CodeValidationFailed}
		}
		reason = s
	}

	event, ok := jsonStringValue(req["event"])
	if !ok || (event != string(EventFail) && event != string(EventSwitch)) {
		return Report{}, &ValidationError{Code: CodeValidationFailed}
	}

	return Report{VodID: vodID, SID: sid, NID: nid, Event: Event(event), Reason: reason}, nil
}

// allowedKey mirrors v11 REQUIRED_KEYS plus the optional reason key.
func allowedKey(k string) bool {
	switch k {
	case "vod_id", "sid", "nid", "event", "reason":
		return true
	}
	return false
}

// validateLegacyShape mirrors VodPlayFailValidate (app/common/validate/
// VodPlayFailValidate.php): sid required strict_uint in [0,255], nid required
// strict_uint in [0,65535], event required in {fail,switch}. It runs before
// the path vod_id merge and before the shared normalize; the range caps are the
// only rule here that the shared normalize does not already enforce.
func validateLegacyShape(req request) error {
	if !legacyUint(req, "sid", MaxSID) {
		return &ValidationError{Code: CodeValidationFailed}
	}
	if !legacyUint(req, "nid", MaxNID) {
		return &ValidationError{Code: CodeValidationFailed}
	}
	event, ok := jsonStringValue(req["event"])
	if !ok || (event != string(EventFail) && event != string(EventSwitch)) {
		return &ValidationError{Code: CodeValidationFailed}
	}
	return nil
}

// legacyUint mirrors the VodPlayFailValidate `require|strict_uint|between` rule
// for one key: the key must be present, a strict uint, and within [0, max].
func legacyUint(req request, key string, max int) bool {
	raw, ok := req[key]
	if !ok {
		return false
	}
	v, ok := strictUint(raw)
	if !ok || v < 0 || v > max {
		return false
	}
	return true
}

// strictUint mirrors ConcernsStrictIntegers::strictUint and
// PlayFailReportService::isStrictUint: only a PHP int >= 0 (a JSON integer
// with no '.', 'e', 'E', '-', '+') or a pure-digit string without a leading
// zero ("0" itself included) qualifies.
func strictUint(raw json.RawMessage) (int, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, false
	}
	switch t[0] {
	case '"':
		var s string
		if err := json.Unmarshal(t, &s); err != nil {
			return 0, false
		}
		if !isDigits(s) || (len(s) > 1 && s[0] == '0') {
			return 0, false
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			return 0, false
		}
		return v, true
	case '-', '+', '.', 'e', 'E':
		return 0, false
	default:
		if !isDigits(string(t)) || (len(t) > 1 && t[0] == '0') {
			return 0, false
		}
		v, err := strconv.Atoi(string(t))
		if err != nil {
			return 0, false
		}
		return v, true
	}
}

// jsonStringValue decodes raw as a JSON string, rejecting null, numbers,
// booleans, arrays and objects (v11 is_string($value)).
func jsonStringValue(raw json.RawMessage) (string, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(t, &s); err != nil {
		return "", false
	}
	return s, true
}

// isDigits reports whether s is non-empty and every byte is an ASCII digit
// (PHP ctype_digit on a single-byte-safe subset).
func isDigits(s string) bool {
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

// isReason reports whether s is one of the three accepted reason codes.
func isReason(s string) bool {
	switch s {
	case ReasonError, ReasonTimeout, ReasonScriptLoad:
		return true
	}
	return false
}

// decodeRequest decodes a raw JSON object body into a request. Only a JSON
// object is accepted; arrays, scalars, null and empty bodies are rejected as
// validation_failed (v11 (array)post() yields integer keys for lists/scalars,
// which report() rejects via the is_string($key) guard).
func decodeRequest(body json.RawMessage) (request, error) {
	t := bytes.TrimSpace(body)
	if len(t) == 0 || t[0] != '{' {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	var req request
	if err := json.Unmarshal(t, &req); err != nil {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	return req, nil
}
