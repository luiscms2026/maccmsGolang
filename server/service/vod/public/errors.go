package public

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
	// ErrNotFound mirrors v11 ErrorCode::NotFound (404). The public detail read
	// does not distinguish "does not exist" from "exists but invisible" — both
	// are rejected with a single not_found, exactly like the counter hit path.
	ErrNotFound = errors.New("vodpublic: not_found")

	// ErrValidationFailed mirrors v11 ErrorCode::ValidationFailed (422): an
	// unknown query key, an out-of-range page/per_page, or a malformed filter
	// value.
	ErrValidationFailed = errors.New("vodpublic: validation_failed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}
