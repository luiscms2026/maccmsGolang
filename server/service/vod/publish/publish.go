package publish

import (
	"errors"
	"strings"
	"time"
)

// Machine codes for the three precondition failures. They match v11
// ErrorCode strings so the HTTP adapter can map them 1:1 to 422 responses.
const (
	CodeRejectRemarkRequired = "vod_reject_remark_required"
	CodePublishTimeRequired  = "vod_publish_time_required"
	CodePublishTimeFuture    = "vod_publish_time_future"
)

// PreconditionError is a structured precondition failure. Code is one of the
// Code* constants.
type PreconditionError struct {
	Code string
}

func (e *PreconditionError) Error() string { return e.Code }

// PreconditionCode returns the machine code of a PreconditionError, or "" if
// err is not one. It is the cheap assertion hook for tests and HTTP adapters.
func PreconditionCode(err error) string {
	var pe *PreconditionError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// ValidatePreconditions enforces the three 422 checks that gate a reject or
// scheduled transition:
//
//   - status=2 (驳回) requires a non-empty audit_remark, else
//     CodeRejectRemarkRequired;
//   - status=4 (定时) requires published_at, else CodePublishTimeRequired;
//   - status=4 (定时) requires published_at strictly in the future, else
//     CodePublishTimeFuture.
//
// The checks run only when touched is true — i.e. the request explicitly
// submitted status or published_at. This mirrors v11's P2-1 gate: a
// status=4 row whose published_at has already elapsed must not fail these
// checks (or get silently downgraded) when an unrelated field such as name is
// edited before vod:publish-due runs.
func ValidatePreconditions(status Status, remark string, publishedAt *time.Time, now time.Time, touched bool) error {
	if !touched {
		return nil
	}
	if status == StatusRejected && strings.TrimSpace(remark) == "" {
		return &PreconditionError{Code: CodeRejectRemarkRequired}
	}
	if status == StatusScheduled {
		if publishedAt == nil {
			return &PreconditionError{Code: CodePublishTimeRequired}
		}
		if !publishedAt.After(now) {
			return &PreconditionError{Code: CodePublishTimeFuture}
		}
	}
	return nil
}

// Normalize mirrors v11 normalizePublish: the mutual correction between
// status and published_at. Call ValidatePreconditions first; this only
// corrects, it does not re-report. The returned published_at pointer may
// alias the input pointer.
func Normalize(status Status, publishedAt *time.Time, now time.Time) (Status, *time.Time) {
	switch status {
	case StatusApproved, StatusRejected, StatusDraft:
		// Approved/rejected/draft never carry a scheduled time.
		return status, nil
	}
	if publishedAt != nil && publishedAt.After(now) {
		// Any non-scheduled status with a future time is promoted to 定时.
		return StatusScheduled, publishedAt
	}
	if status == StatusScheduled {
		if publishedAt == nil {
			// A scheduled row without a time degrades to draft.
			return StatusDraft, nil
		}
		return StatusScheduled, publishedAt
	}
	// Pending (0) keeps its status; a past or absent time is dropped.
	return status, nil
}

// NormalizeTouched composes ValidatePreconditions and Normalize in the exact
// persist() order, so callers cannot forget the touched gate: when touched,
// the three checks run first, then the correction; when not touched, the
// identity (status, published_at) is returned untouched.
func NormalizeTouched(status Status, remark string, publishedAt *time.Time, now time.Time, touched bool) (Status, *time.Time, error) {
	if !touched {
		return status, publishedAt, nil
	}
	if err := ValidatePreconditions(status, remark, publishedAt, now, true); err != nil {
		return status, publishedAt, err
	}
	s, p := Normalize(status, publishedAt, now)
	return s, p, nil
}
