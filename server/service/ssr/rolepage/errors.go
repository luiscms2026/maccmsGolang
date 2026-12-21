package rolepage

import "errors"

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP/resolve adapter can map them 1:1.
const (
	CodeNotFound              = "not_found"
	CodeValidationFailed      = "validation_failed"
	CodeContentListDisabled   = "content_list_disabled"
	CodeVerificationRequired  = "content_list_verification_required"
	CodeDependencyUnavailable = "dependency_unavailable"
)

var (
	// ErrNotFound corresponds to v11 `not_found`: a missing or publicly
	// invisible role row.
	ErrNotFound = errors.New("rolepage: not_found")
	// ErrValidationFailed corresponds to v11 `validation_failed`: an unknown
	// query key or an out-of-range list parameter.
	ErrValidationFailed = errors.New("rolepage: validation_failed")
	// ErrContentListDisabled / ErrVerificationRequired mirror v11
	// ContentListGateService (the show wall).
	ErrContentListDisabled  = errors.New("rolepage: content_list_disabled")
	ErrVerificationRequired = errors.New("rolepage: content_list_verification_required")
	// ErrDependencyUnavailable (503): a required boundary is not wired.
	ErrDependencyUnavailable = errors.New("rolepage: dependency_unavailable")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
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
