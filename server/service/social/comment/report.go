package comment

import (
	"context"
	"strconv"
)

// This file implements the D11 comment report (举报) slice, mirroring v11
// CommentService::report() (app/common/service/social/CommentService.php:437).
//
// v11 keeps only a counter (取舍第 9 条): a report never creates a report row
// and never enters an admin queue; it just accumulates comment.report. The
// dedup is the stateless equivalent of v10's comment-report-<id> cookie —
// SocialRateLimiter::acquireWindow('comment_report:<id>', identity, 86400) —
// so one (identity, comment id) pair reports at most once per 86400 seconds.
// The window is claimed *before* the existence check, exactly like v11, so even
// a report on a non-existent comment consumes its dedup slot (the second report
// in the window is too_many_requests). No login is required: the identity is
// the member id for logged-in users and the source-IP bucket for guests.
//
// The comment_disabled (config.comment.status) gate and the optional per-IP
// report_max/report_window burst limiter (v11 report_max=0 default off) are
// outside this slice: the former is the HTTP adapter's concern, the latter is
// an integrator-wired SocialRateLimiter::assert on the "comment_report" domain
// and is deliberately not re-implemented here.

// ReportWindowSeconds is the report dedup window (v11
// CommentService::REPORT_WINDOW_SECONDS = 86400).
const ReportWindowSeconds = 86400

// reportWindowDomain builds the dedup-window domain for a comment id (v11
// SocialRateLimiter::acquireWindow('comment_report:<id>', identity, 86400)).
// The injected window joins it with the identity into its slot key.
func reportWindowDomain(id int64) string {
	return "comment_report:" + strconv.FormatInt(id, 10)
}

// ReportWindow is the injected (identity, comment id) dedup window, mirroring
// v11 SocialRateLimiter::acquireWindow. A non-nil error means the identity
// already reported this comment within the window (or the store failed,
// fail-closed) and maps to too_many_requests. The shared
// ratelimit.SocialRateLimiter satisfies this interface directly.
type ReportWindow interface {
	AcquireWindow(domain, identity string, windowSec int) error
}

// ReportCounter accumulates the async report counter delta, mirroring v11
// CounterBuffer::incr("comment_report", id, "report", 1). The production
// adapter wires buffer.CounterBuffer.Incr with name "comment_report".
type ReportCounter interface {
	Incr(ctx context.Context, id int64, by int) error
}

// Report implements POST /api/comments/{id}/report (the HTTP adapter maps a nil
// return to 204). It mirrors v11 CommentService::report(): no login required,
// one report per (identity, comment id) per 86400 seconds, the report counter
// incremented only when the comment exists (regardless of status), and a
// non-existent comment is a silent success with zero delta.
func (s *Service) Report(ctx context.Context, id int64, identity string) error {
	if s.reportWindow == nil {
		return ErrDependencyUnavailable
	}
	if err := s.reportWindow.AcquireWindow(reportWindowDomain(id), identity, ReportWindowSeconds); err != nil {
		return ErrTooManyRequests
	}

	if s.exists == nil {
		return ErrDependencyUnavailable
	}
	exists, err := s.exists.Exists(ctx, id)
	if err != nil {
		return err
	}
	if !exists {
		// v11: setInc is a no-op on a missing comment id — silent success, zero
		// delta. The dedup slot above is already claimed.
		return nil
	}

	if s.reportCounter == nil {
		return ErrDependencyUnavailable
	}
	return s.reportCounter.Incr(ctx, id, 1)
}
