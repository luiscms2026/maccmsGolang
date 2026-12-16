// Package follow implements the D11 social follow slice: the mutual-state
// maintenance and duplicate-follow idempotency of POST /api/follow/{id} and
// DELETE /api/follow/{id}, mirroring v11 FollowService::follow()/unfollow()
// (app/common/service/social/FollowService.php:120,251).
//
// The core invariant is the `mutual` double-entry consistency: user_follow is
// keyed by the composite primary key (user_id, follow_uid) (no surrogate key),
// so re-following is naturally idempotent; when A follows B and B already
// follows A, both rows get mutual=1 in the same transaction, and when either
// side unfollows both rows fall back to mutual=0. Counting (follow_count /
// fans_count) only changes on a real state transition — re-following or
// re-unfollowing an already-active/cancelled row does not double-count.
//
// The package is self-contained and side-effect free: persistence is expressed
// through the Repository interface (a GORM adapter later wraps the `user_follow`
// table and the `user` existence check), the async counter delta is expressed
// through the injected Counters contract (v11 CounterBuffer), and tests run
// against a synthetic in-memory repository. No database, network or real data
// is touched.
//
// The read slice (following/followers lists, mutual/status relations and the
// per-user real-time counts) lives in query.go behind the separate Querier
// interface, so the write-only fixtures continue to satisfy Repository
// unchanged.
//
// Out of scope for this slice (left to the integrator / later slices): the
// per-action rate limit (v11 follow_action/unfollow_action via SocialRateLimiter
// and config.follow.timespan), the follow.created SSE broadcast, the type=follow
// dynamic record, the new-follower notify, and the admin endpoints (profile,
// adminList, adminBatchDelete, adminSetStatus) plus all HTTP wiring. The
// in-request transaction + lockPair ordering + DeadlockRetry belong to the GORM
// adapter behind Repository.
package follow

import (
	"context"
	"errors"
)

// Status is the follow state of a user_follow row, mirroring v11 `status`:
// the three-state migration 未关注(无行) → 已关注(status=1) → 已取消(status=0).
// Re-following an already-cancelled (status=0) row re-activates it to 1.
type Status int8

// The two user_follow.status states.
const (
	// StatusCancelled is 0: a soft-unfollowed row (v11 keeps the row, sets
	// status=0 and mutual=0; admin physical delete is a separate operation).
	StatusCancelled Status = 0
	// StatusActive is 1: currently following.
	StatusActive Status = 1
)

// Valid reports whether the status is one of the two defined states.
func (s Status) Valid() bool {
	return s == StatusCancelled || s == StatusActive
}

// String returns a stable name for the status, used only in error/test output.
func (s Status) String() string {
	switch s {
	case StatusCancelled:
		return "cancelled"
	case StatusActive:
		return "active"
	default:
		return "invalid"
	}
}

// Row is one direction of a follow relationship: the row (UserID, FollowUID)
// in the `user_follow` table (composite primary key). UserID is the follower,
// FollowUID the followed account.
type Row struct {
	UserID    int64
	FollowUID int64
	Status    Status
	// Mutual is the denormalized two-way flag on this row. It is maintained
	// bidirectionally in the same transaction: A→B and B→A rows are both 1 when
	// the relationship is mutual, and both 0 after either side unfollows.
	Mutual bool
	// CreatedAt is the v11 `date('Y-m-d H:i:s')` string, refreshed on every
	// (re-)follow but left untouched by unfollow.
	CreatedAt string
}

// Result is the outcome of Follow, mirroring v11 follow()'s return plus the
// transition flag it computes internally (and the legacy adapter consumes).
type Result struct {
	// Mutual is whether the follow is mutual after the write (the reverse row
	// was active). v11 returns exactly this as `['mutual' => bool]`.
	Mutual bool
	// NewlyActive is true only when the forward row transitioned from absent /
	// cancelled to active. It gates the +1 counters, the dynamic record and the
	// follower notify; a duplicate follow reports false and none of those run.
	NewlyActive bool
}

// Counters is the injected async counter sink (v11 CounterBuffer). It is
// invoked outside the request transaction, exactly once per real transition,
// and never on a duplicate follow/unfollow.
type Counters interface {
	// IncrFollow applies delta (+1 on a real follow, -1 on a real unfollow) to
	// the two denormalized counters: userID's follow_count and targetID's
	// fans_count — v11's two CounterBuffer::incr calls.
	IncrFollow(ctx context.Context, userID, targetID int64, delta int)
}

// PairView is the locked snapshot of both directions of a (a,b) pair, handed to
// a mutate callback. A nil *Row means that direction has no row (yet).
type PairView struct {
	// Forward is the row (a, b): a follows b. nil when absent.
	Forward *Row
	// Reverse is the row (b, a): b follows a. nil when absent.
	Reverse *Row
}

// Mutation describes the writes a transition wants to apply to the pair. A nil
// *Row means "leave that direction unchanged"; a non-nil *Row is upserted (the
// row's own UserID/FollowUID are its key).
type Mutation struct {
	Forward *Row
	Reverse *Row
}

// State is the outcome of a transition, returned by the mutate callback and
// surfaced by Repository.TransactPair after the writes commit.
type State struct {
	// Mutual is the post-write mutual flag (v11 follow returns it).
	Mutual bool
	// NewlyActive reports a real absent/cancelled → active transition.
	NewlyActive bool
	// WasActive reports a real active → cancelled transition (unfollow).
	WasActive bool
}

// Repository is the persistence boundary for the follow slice. The integrator
// implements it against the `user_follow` table and the `user` table; tests use
// the in-memory implementation in follow_test.go.
type Repository interface {
	// UserExists reports whether the user id exists (v11 assertUserExists on the
	// target before any write). false maps to ErrNotFound.
	UserExists(ctx context.Context, userID int64) (bool, error)
	// TransactPair runs mutate inside a single transaction that holds both rows
	// of the (a,b) pair, locked in deterministic ascending key order (v11
	// lockPair), applies the returned Mutation atomically, and returns the State
	// after commit. The integrator wraps this call in the shared deadlock-retry
	// (v11 DeadlockRetry, up to 3 attempts); the in-memory implementation needs
	// no retry because a single mutex serializes every pair.
	TransactPair(ctx context.Context, a, b int64, mutate func(PairView) (Mutation, State)) (State, error)
}

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodeValidationFailed mirrors v11 validation_failed (422): self-follow /
	// self-unfollow.
	CodeValidationFailed = "validation_failed"
	// CodeNotFound mirrors v11 not_found (404): the target user does not exist.
	CodeNotFound = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("follow: validation_failed")
	ErrNotFound         = errors.New("follow: not_found")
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

// CreatedAtFormat is the v11 `date('Y-m-d H:i:s')` layout used for the
// user_follow.created_at column on follow.
const CreatedAtFormat = "2006-01-02 15:04:05"
