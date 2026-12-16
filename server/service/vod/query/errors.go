package query

import "errors"

// Machine codes carried by this package's errors. They match the v11 error
// strings (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1:
// validation_failed -> 422, not_found -> 404.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
)

// Service-level sentinel errors. They are returned directly (unwrapped) so
// callers can use errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("vodquery: validation_failed")
	ErrNotFound         = errors.New("vodquery: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}
