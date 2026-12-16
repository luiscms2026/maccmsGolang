package schedule

import "errors"

// Machine codes carried by this package's errors, mirroring v11 ErrorCode
// strings so the HTTP adapter maps them 1:1 (404 for not_found, 422 for
// schedule_disabled / schedule_already_running / schedule_not_toggleable).
// CodeLockRowMissing is internal: it is not a v11 machine code and maps to a
// 500 (a migration-vs-registry divergence), never a client-facing error.
const (
	CodeNotFound               = "not_found"
	CodeScheduleDisabled       = "schedule_disabled"
	CodeScheduleAlreadyRunning = "schedule_already_running"
	CodeScheduleNotToggleable  = "schedule_not_toggleable"
	CodeLockRowMissing         = "schedule_lock_row_missing"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrNotFound               = errors.New("schedule: not_found")
	ErrScheduleDisabled       = errors.New("schedule: schedule_disabled")
	ErrScheduleAlreadyRunning = errors.New("schedule: schedule_already_running")
	ErrScheduleNotToggleable  = errors.New("schedule: schedule_not_toggleable")
	ErrLockRowMissing         = errors.New("schedule: schedule_lock row missing (migration/registry mismatch)")
	// ErrEnqueueUnavailable is returned by Trigger when no Enqueuer is wired
	// (missing dependency). It maps to a 500 (internal_error) at the HTTP
	// adapter, never to a success response.
	ErrEnqueueUnavailable = errors.New("schedule: enqueuer not wired (missing dependency)")
	// ErrTickFailed is returned by ScheduleTickRunner.Tick when at least one
	// entry failed or was dirty this round; it maps to a non-zero overall exit
	// code (v11 ScheduleTick::execute returns 1 when hasFailure).
	ErrTickFailed = errors.New("schedule: tick reported failures")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrScheduleDisabled):
		return CodeScheduleDisabled
	case errors.Is(err, ErrScheduleAlreadyRunning):
		return CodeScheduleAlreadyRunning
	case errors.Is(err, ErrScheduleNotToggleable):
		return CodeScheduleNotToggleable
	case errors.Is(err, ErrLockRowMissing):
		return CodeLockRowMissing
	default:
		return ""
	}
}
