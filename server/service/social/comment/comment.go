// Package comment implements the D11 social comment slice: the parent/child
// (楼中楼) hierarchy on list and create, and the two-state audit status
// (0=待审/屏蔽, 1=通过). Semantics mirror v11 CommentService::list()/create()
// and the admin audit()/block() transitions
// (app/common/service/social/CommentService.php).
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface (see service.go) so a later GORM adapter can
// plug the `comment` table without editing this package; tests run against a
// synthetic in-memory repository. No database, network or real content is
// touched.
//
// Out of scope here and left to the integrator: the login/guest gate and
// guest-name default (游客), the word filter (incl. black keywords), the
// per-identity post rate limiter, the captcha gate, the reply_count
// denormalized counter (CounterBuffer async, not in-request), the
// comment_disabled (config.comment.status) and vote-window
// (config.comment.updown_start/updown_end) gates, plus the notify/counter
// side-effects of an immediately-visible reply. Those layers wrap this slice in
// the HTTP adapter and map the returned error codes 1:1 to responses.
//
// The vote (顶踩) and report (举报) slices are implemented in vote.go and
// report.go: Vote mirrors v11 CommentService::vote() delegating to
// ContentVoteService::digg('comment', …) with one-identity-one-vote semantics
// (up/down/cancel), and Report mirrors the 86400s per-(identity, comment id)
// dedup window with a comment-existence gate.
package comment

import (
	"errors"
	"time"
)

// Status is the two-state review state of a comment row. v11 deliberately
// reuses a single column for both "pending review" and "blocked": the two
// states are indistinguishable on the row (comment migration note). For the
// public list only StatusApproved rows are visible.
type Status int8

// The two comment.status states.
const (
	// StatusHidden is 0: 待审/屏蔽 (pending review or blocked — indistinguishable).
	StatusHidden Status = 0
	// StatusApproved is 1: 通过 (visible on the public list).
	StatusApproved Status = 1
)

// Valid reports whether the status is one of the two defined states.
func (s Status) Valid() bool {
	return s == StatusHidden || s == StatusApproved
}

// String returns a stable name for the status, used only in error output.
func (s Status) String() string {
	switch s {
	case StatusHidden:
		return "hidden"
	case StatusApproved:
		return "approved"
	default:
		return "invalid"
	}
}

// Comment is the minimal view of a comment row needed by the hierarchy and
// audit rules, mirroring the `comment` table columns
// (database/migrations/20260910000011_create_social_tables.php).
type Comment struct {
	ID         int64     // comment.id (biginteger)
	Mid        int8      // comment.mid (tinyinteger): 1=vod 2=art 3=topic …
	Rid        int32     // comment.rid (integer): content id in the Mid module
	PID        int64     // comment.pid (biginteger): 0 = top-level, >0 = reply parent id
	UserID     int64     // comment.user_id
	Status     Status    // comment.status: 0=待审/屏蔽, 1=通过
	Name       string    // comment.name: display name (guest default applied by the adapter)
	Content    string    // comment.content
	Up         int32     // comment.up
	Down       int32     // comment.down
	ReplyCount int32     // comment.reply_count (denormalized; maintained async by CounterBuffer)
	Report     int32     // comment.report
	CreatedAt  time.Time // comment.created_at
}

// CommentItem is the public list DTO for one comment: the row's display fields
// plus its in-thread replies. Only StatusApproved rows reach the public list.
type CommentItem struct {
	ID         int64
	Mid        int8
	Rid        int32
	PID        int64
	UserID     int64
	Name       string
	Content    string
	Up         int32
	Down       int32
	ReplyCount int32
	CreatedAt  time.Time
	// Replies are the direct children of this top-level comment, in
	// chronological (id ascending) order. Always nil/empty for reply items.
	Replies []CommentItem
}

// CreateRequest is the service-level input for CommentService.Create. The HTTP
// adapter resolves the viewer identity, guest name, config.comment.login gate,
// word filter and rate limit before calling this; the service owns only the
// parent/child rule and the initial audit status.
type CreateRequest struct {
	Mid     int8
	Rid     int32
	PID     int64 // 0 = top-level, >0 = reply to that parent
	UserID  int64
	Name    string
	Content string
	// Audit mirrors config.comment.audit: true stores the row as StatusHidden
	// (待审), false stores it as StatusApproved (直接通过).
	Audit bool
}

// Page is a paginated public comment list: the approved top-level comments
// with their assembled replies, plus the total approved top-level count for
// the target.
type Page struct {
	Total int
	Items []CommentItem
}

// Error is a structured comment failure. Code is one of the Code* constants
// and mirrors a v11 ErrorCode machine name so the HTTP adapter maps it 1:1.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the machine code of an Error, or "" if err is not one. It is
// the cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Machine codes returned by this slice, mirroring v11 ErrorCode strings.
const (
	// CodeValidationFailed mirrors v11 `validation_failed` (422): unknown mid,
	// empty content after trim, a negative pid, or an unrecognized vote
	// direction.
	CodeValidationFailed = "validation_failed"
	// CodeCommentParentInvalid mirrors v11 `comment_parent_invalid` (422): a
	// reply's parent does not exist in the same mid/rid, is not approved, or is
	// itself a reply.
	CodeCommentParentInvalid = "comment_parent_invalid"
	// CodeTooManyRequests mirrors v11 `too_many_requests` (429): the identity
	// exceeded the vote attempt limit or the report dedup window (or the Valkey
	// backing those failed, fail-closed).
	CodeTooManyRequests = "too_many_requests"
	// CodeDependencyUnavailable mirrors v11 `dependency_unavailable` (503): a
	// Vote/Report dependency (vote state, counter, limiter, window) is not
	// wired into the Service.
	CodeDependencyUnavailable = "dependency_unavailable"
)

// Sentinel errors for the vote/report slices. They are *Error values so the
// package Code() (errors.As on *Error) maps them back to their v11 machine
// codes; tests assert Code(err).
var (
	ErrTooManyRequests       = &Error{Code: CodeTooManyRequests}
	ErrDependencyUnavailable = &Error{Code: CodeDependencyUnavailable}
)

// KnownMIDs is the mid whitelist enforced on list and create, mirroring v11
// CommentService::MID_LIST.
var KnownMIDs = []int8{1, 2, 3, 8, 9, 11, 12}

// IsKnownMid reports whether mid is a supported comment target module,
// mirroring v11 CommentService::assertKnownMid().
func IsKnownMid(mid int8) bool {
	for _, m := range KnownMIDs {
		if m == mid {
			return true
		}
	}
	return false
}
