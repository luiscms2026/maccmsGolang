package topicpage

import "errors"

const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
)

var (
	// ErrNotFound corresponds to v11 `not_found`: a missing or publicly
	// invisible topic.
	ErrNotFound = errors.New("topicpage: not_found")
	// ErrValidationFailed corresponds to v11 `validation_failed`: an unknown
	// query key or an out-of-range list parameter.
	ErrValidationFailed = errors.New("topicpage: validation_failed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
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
