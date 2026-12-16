package annextool

import (
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// Status is the tool/task lifecycle state, integer-encoded to match v11
// queued(0) → running(1) → done(2) | failed(3).
type Status int8

const (
	StatusQueued  Status = 0
	StatusRunning Status = 1
	StatusDone    Status = 2
	StatusFailed  Status = 3
)

// String returns the stable status name used in views and diagnostics.
func (s Status) String() string {
	switch s {
	case StatusQueued:
		return "queued"
	case StatusRunning:
		return "running"
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// Active reports whether the status is queued or running (i.e. still occupies
// the single-flight slot).
func (s Status) Active() bool { return s == StatusQueued || s == StatusRunning }

// ClaimOutcome is the result of claiming a preview task / execution / localize
// task row (v11 ClaimOutcome): this call won queued→running, the row is
// already terminal/missing, or it is running with a previous execution that
// did not finish.
type ClaimOutcome int8

const (
	// ClaimedFresh: this call won the queued→running transition.
	ClaimedFresh ClaimOutcome = iota
	// AlreadyFinished: the row is done/failed or does not exist.
	AlreadyFinished
	// RecoveredFromCrash: the row is running but a previous execution did not
	// finish (single-consumer queue semantics treat running as "the last
	// execution died").
	RecoveredFromCrash
)

// Machine codes carried by this package's errors, mirroring v11 ErrorCode
// strings so the HTTP adapter maps them 1:1.
const (
	CodeNotFound               = "not_found"
	CodeValidationFailed       = "validation_failed"
	CodeStorageUnreachable     = "integrity_storage_unreachable"
	CodeToolAlreadyRunning     = "annex_tool_already_running"
	CodePreviewNotDone         = "annex_tool_preview_not_done"
	CodeFingerprintStale       = "annex_tool_fingerprint_stale"
	CodeLocalizeAlreadyRunning = "image_localize_already_running"
)

// Sentinel errors. They are returned directly (unwrapped where possible) so
// callers can use errors.Is; Code maps them back to their machine codes.
var (
	ErrNotFound               = errors.New("annextool: not_found")
	ErrValidation             = errors.New("annextool: validation_failed")
	ErrStorageUnreachable     = errors.New("annextool: integrity_storage_unreachable")
	ErrToolAlreadyRunning     = errors.New("annextool: annex_tool_already_running")
	ErrPreviewNotDone         = errors.New("annextool: annex_tool_preview_not_done")
	ErrFingerprintStale       = errors.New("annextool: annex_tool_fingerprint_stale")
	ErrLocalizeAlreadyRunning = errors.New("annextool: image_localize_already_running")
)

// Code returns the machine code for err, or "" when err is not one of this
// package's (or the annex package's) known errors. It is the cheap assertion
// hook for tests and HTTP adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidation):
		return CodeValidationFailed
	case errors.Is(err, ErrStorageUnreachable):
		return CodeStorageUnreachable
	case errors.Is(err, ErrToolAlreadyRunning):
		return CodeToolAlreadyRunning
	case errors.Is(err, ErrPreviewNotDone):
		return CodePreviewNotDone
	case errors.Is(err, ErrFingerprintStale):
		return CodeFingerprintStale
	case errors.Is(err, ErrLocalizeAlreadyRunning):
		return CodeLocalizeAlreadyRunning
	case errors.Is(err, annex.ErrNotFound):
		return annex.CodeNotFound
	case errors.Is(err, annex.ErrInUse):
		return annex.CodeInUse
	default:
		return ""
	}
}
