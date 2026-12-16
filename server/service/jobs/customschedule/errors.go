package customschedule

import "errors"

// Machine codes carried by this package's errors, mirroring the v11 ErrorCode
// strings verbatim so the HTTP adapter maps them 1:1 (not_found→404,
// validation_failed→422, custom_schedule_task_name_duplicate→422,
// custom_schedule_task_busy→422).
const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
	CodeNameDuplicate    = "custom_schedule_task_name_duplicate"
	CodeBusy             = "custom_schedule_task_busy"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrNotFound         = errors.New("customschedule: not_found")
	ErrValidationFailed = errors.New("customschedule: validation_failed")
	ErrNameDuplicate    = errors.New("customschedule: custom_schedule_task_name_duplicate")
	ErrBusy             = errors.New("customschedule: custom_schedule_task_busy")
	// ErrEnqueueUnavailable is returned by Run when no Enqueuer is wired or the
	// enqueue push failed. It maps to a 500 (internal_error) at the HTTP
	// adapter, never to a success response.
	ErrEnqueueUnavailable = errors.New("customschedule: enqueuer not wired (missing dependency)")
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
	case errors.Is(err, ErrNameDuplicate):
		return CodeNameDuplicate
	case errors.Is(err, ErrBusy):
		return CodeBusy
	default:
		return ""
	}
}
