package actorpage

import "errors"

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP/resolve adapter can map them 1:1 (not_found -> 404,
// validation_failed -> 422, forbidden -> 403, content_list_disabled /
// content_list_verification_required -> 403, dependency_unavailable -> 503).
const (
	CodeNotFound              = "not_found"
	CodeValidationFailed      = "validation_failed"
	CodeForbidden             = "forbidden"
	CodeContentListDisabled   = "content_list_disabled"
	CodeVerificationRequired  = "content_list_verification_required"
	CodeDependencyUnavailable = "dependency_unavailable"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrNotFound corresponds to v11 `not_found`: a missing or publicly
	// invisible actor row, or an invalid detail id.
	ErrNotFound = errors.New("actorpage: not_found")
	// ErrValidationFailed corresponds to v11 `validation_failed`: an unknown
	// query key or an out-of-range list parameter.
	ErrValidationFailed = errors.New("actorpage: validation_failed")
	// ErrForbidden corresponds to v11 `forbidden`: the member-group detail
	// permission (assertPopedom) denied the request.
	ErrForbidden = errors.New("actorpage: forbidden")
	// ErrContentListDisabled corresponds to v11 `content_list_disabled`: the
	// content-list show gate is switched off, so filtered list requests are
	// refused.
	ErrContentListDisabled = errors.New("actorpage: content_list_disabled")
	// ErrVerificationRequired corresponds to v11
	// `content_list_verification_required`: a filtered ("show") list request
	// must pass the verification wall first.
	ErrVerificationRequired = errors.New("actorpage: content_list_verification_required")
	// ErrDependencyUnavailable corresponds to v11 `dependency_unavailable`
	// (503): a required dependency — the detail permission gate, the identity,
	// the site language configuration or the show gate — is not wired, and the
	// request is therefore refused rather than defaulting to "allow".
	ErrDependencyUnavailable = errors.New("actorpage: dependency_unavailable")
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
	case errors.Is(err, ErrContentListDisabled):
		return CodeContentListDisabled
	case errors.Is(err, ErrVerificationRequired):
		return CodeVerificationRequired
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	default:
		return ""
	}
}
