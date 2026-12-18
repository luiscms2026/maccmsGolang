package metricseries

import (
	"errors"
	"fmt"
)

// CodeValidationFailed is the v11 machine code carried by every 422 rejection
// this package produces (v11 ApiException(ErrorCode::ValidationFailed)). The
// HTTP adapter maps it 1:1 to HTTP 422; tests assert it via Code.
const CodeValidationFailed = "validation_failed"

// ErrValidationFailed is the base sentinel for every 422 rejection. More
// specific rejections wrap it so callers can assert a precise rule with
// errors.Is while Code still collapses to validation_failed.
var ErrValidationFailed = errors.New("metricseries: validation_failed")

// wrapValidation returns a validation_failed error carrying msg.
func wrapValidation(msg string) error {
	return fmt.Errorf("metricseries: %s: %w", msg, ErrValidationFailed)
}

// Code returns the v11 machine code for err ("validation_failed"), or "" when
// err is not one of this package's known errors. It is the cheap assertion hook
// for tests and HTTP adapters.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}
