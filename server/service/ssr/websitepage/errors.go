package websitepage

import "errors"

const (
	CodeNotFound              = "not_found"
	CodeValidationFailed      = "validation_failed"
	CodeForbidden             = "forbidden"
	CodeContentListDisabled   = "content_list_disabled"
	CodeVerificationRequired  = "content_list_verification_required"
	CodeDependencyUnavailable = "dependency_unavailable"
)

var (
	// ErrNotFound corresponds to v11 `not_found`: a missing or publicly
	// invisible website row.
	ErrNotFound = errors.New("websitepage: not_found")
	// ErrValidationFailed corresponds to v11 `validation_failed`.
	ErrValidationFailed = errors.New("websitepage: validation_failed")
	// ErrForbidden corresponds to v11 `forbidden`: the member-group detail
	// permission denied the request.
	ErrForbidden = errors.New("websitepage: forbidden")
	// ErrContentListDisabled / ErrVerificationRequired mirror v11
	// ContentListGateService (the show wall).
	ErrContentListDisabled  = errors.New("websitepage: content_list_disabled")
	ErrVerificationRequired = errors.New("websitepage: content_list_verification_required")
	// ErrDependencyUnavailable (503): a required boundary is not wired.
	ErrDependencyUnavailable = errors.New("websitepage: dependency_unavailable")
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
