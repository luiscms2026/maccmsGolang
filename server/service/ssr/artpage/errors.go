package artpage

import "errors"

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP/resolve adapter can map them 1:1 (not_found -> 404,
// validation_failed -> 422, forbidden -> 403, dependency_unavailable -> 503).
const (
	CodeNotFound              = "not_found"
	CodeValidationFailed      = "validation_failed"
	CodeForbidden             = "forbidden"
	CodeDependencyUnavailable = "dependency_unavailable"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrNotFound corresponds to v11 `not_found`: a missing or publicly
	// invisible article, or an out-of-range read page.
	ErrNotFound = errors.New("artpage: not_found")
	// ErrValidationFailed corresponds to v11 `validation_failed`: an unknown
	// query key, an out-of-range list parameter or an invalid tid/sub/by.
	ErrValidationFailed = errors.New("artpage: validation_failed")
	// ErrForbidden corresponds to v11 `forbidden`: a member-group list
	// permission denied the request (explicit type_id filter).
	ErrForbidden = errors.New("artpage: forbidden")
	// ErrDependencyUnavailable corresponds to v11 `dependency_unavailable`
	// (503): a required boundary — the read permission gate, the password
	// unlock or the purchase check — is not wired, and the request is refused
	// rather than defaulting to allow.
	ErrDependencyUnavailable = errors.New("artpage: dependency_unavailable")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	default:
		return ""
	}
}
