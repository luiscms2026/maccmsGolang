package datareplace

import (
	"errors"
	"net/http"
)

// Machine codes carried by this package's errors (v11 ErrorCode strings):
// data_replace_fingerprint_stale → 409, data_replace_target_invalid /
// validation_failed → 422, forbidden → 403, not_found → 404.
const (
	CodeFingerprintStale = "data_replace_fingerprint_stale"
	CodeTargetInvalid    = "data_replace_target_invalid"
	CodeValidationFailed = "validation_failed"
	CodeForbidden        = "forbidden"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrFingerprintStale is the submit-time rejection when the recomputed
	// fingerprint does not hash_equals the client's (v11 409).
	ErrFingerprintStale = errors.New("datareplace: data_replace_fingerprint_stale")
	// ErrTargetInvalid rejects a table/field outside the whitelist (and outside
	// the super-admin arbitrary-text-column path), or a malformed identifier.
	ErrTargetInvalid = errors.New("datareplace: data_replace_target_invalid")
	// ErrValidationFailed rejects malformed filters (id range, unknown keys, …).
	ErrValidationFailed = errors.New("datareplace: validation_failed")
	// ErrForbidden rejects a non-super admin targeting a non-whitelisted table.
	ErrForbidden = errors.New("datareplace: forbidden")
	// ErrNotFound is returned when a task id does not exist.
	ErrNotFound = errors.New("datareplace: not_found")
	// ErrNotRunning is returned by a state transition that requires running.
	ErrNotRunning = errors.New("datareplace: task is not running")
	// ErrEnqueueUnavailable is returned when a submit creates the task row but no
	// enqueuer is wired — fail closed, never a false success.
	ErrEnqueueUnavailable = errors.New("datareplace: enqueuer not wired (missing dependency)")
	// ErrWhereUnsupported is returned when the super-admin-only arbitrary WHERE
	// filter is requested: it requires the v11 LegacyDataFilterParser which has
	// no Go port yet (缺前置不强行实现).
	ErrWhereUnsupported = errors.New("datareplace: arbitrary where filter requires LegacyDataFilterParser (not yet ported)")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors (infrastructure errors surface as 500, not a business
// rejection).
func Code(err error) string {
	switch {
	case errors.Is(err, ErrFingerprintStale):
		return CodeFingerprintStale
	case errors.Is(err, ErrTargetInvalid):
		return CodeTargetInvalid
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// HTTPStatus maps the package's known errors to their HTTP status; unknown
// errors map to 500.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrFingerprintStale):
		return http.StatusConflict // 409
	case errors.Is(err, ErrTargetInvalid), errors.Is(err, ErrValidationFailed):
		return http.StatusUnprocessableEntity // 422
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden // 403
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound // 404
	default:
		return http.StatusInternalServerError
	}
}
