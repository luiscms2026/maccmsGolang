package comment

import (
	"context"
	"strconv"
)

// This file implements the D11 comment vote (顶踩) slice, mirroring v11
// CommentService::vote() delegating to ContentVoteService::digg('comment', id,
// direction, viewer, identity, nil, forceUnique=true)
// (app/common/service/social/CommentService.php:408,
// app/common/service/ContentVoteService.php::digg).
//
// forceUnique=true means the new /api/comments/{id}/vote endpoint always runs
// one-identity-one-vote (一人一票): there is no v10 30-second accumulate window,
// a repeat vote in the same direction is idempotent (no delta), a direction
// change swaps the vote (old field -1, new field +1 in one request), and
// "cancel" removes the previous vote. The vote state is atomic read-old-write-new
// (the member user_record row via SELECT ... FOR UPDATE, or the guest Valkey
// key via a Lua swap) so two concurrent votes cannot both read "never voted" —
// that atomicity is the VoteState adapter's contract, exactly like v11
// swapMemberVote / atomicGuestSwap.
//
// A vote on a non-existent comment is a silent success with zero delta (v11
// D42): ContentVoteService::isVisible('comment', id) collapses to "the row
// exists regardless of status" because comment has no recycled_at column, and a
// missing row returns the zero delta instead of not_found.
//
// The comment_disabled (config.comment.status) and vote-window
// (config.comment.updown_start/updown_end hour band) gates are the HTTP
// adapter's concern, exactly like Create/List's comment_disabled; this slice
// owns only the digg semantics.

// Vote directions accepted by the endpoint (v11 digg: up/down/cancel).
const (
	// DirectionUp is a vote for the comment (顶).
	DirectionUp = "up"
	// DirectionDown is a vote against the comment (踩).
	DirectionDown = "down"
	// DirectionCancel removes the identity's previous vote (撤票).
	DirectionCancel = "cancel"
)

// Vote attempt rate-limit parameters (v11 ContentVoteService::ATTEMPT_WINDOW /
// ATTEMPT_MAX, force-enabled for comment: issue #2304). At most 20 vote
// attempts per identity per comment per 300 seconds, guarding up↔cancel
// interface hammering.
const (
	voteAttemptWindow = 300
	voteAttemptMax    = 20
)

// voteAttemptDomain builds the attempt-counter domain for a comment id. The
// injected limiter joins it with the identity into its fixed-window counter key
// (v11 `voteattempt:digg:comment:<id>:<identity>`).
func voteAttemptDomain(id int64) string {
	return "voteattempt:digg:comment:" + strconv.FormatInt(id, 10)
}

// VoteValue is the stored one-identity-one-vote state for a comment vote,
// mirroring v11 user_record.points for type=6 (0=踩 down, 1=顶 up). The
// concrete state is never a boolean: 0 means "voted down", not "never voted".
type VoteValue int8

// The two comment vote values.
const (
	// VoteDown is 0: the identity voted against the comment (踩).
	VoteDown VoteValue = 0
	// VoteUp is 1: the identity voted for the comment (顶).
	VoteUp VoteValue = 1
)

// diggField returns the comment_digg counter field name for a vote value
// ("up"/"down"), mirroring v11 ContentVoteService's buffer field mapping.
func diggField(v VoteValue) string {
	if v == VoteUp {
		return "up"
	}
	return "down"
}

// Viewer is the vote identity. ID > 0 is a logged-in member (one-identity-one-vote
// state persisted in user_record, keyed by ID); ID == 0 or a nil *Viewer is a
// guest (state keyed by identity in Valkey). The VoteState adapter routes
// member vs guest, mirroring v11 ContentVoteService::swapVote.
type Viewer struct {
	ID int64
}

// VoteState is the injected one-identity-one-vote state store, mirroring v11
// ContentVoteService::swapVote/clearVote (the member user_record row
// mid=13/type=6 or the guest Valkey key `vote:13:6:<id>:<identity>`). Both
// operations are atomic read-old-write-new: Swap returns the value it replaced
// (nil = never voted) so the caller computes the exact counter delta, and two
// concurrent votes of the same identity cannot both observe "never voted".
type VoteState interface {
	// Swap atomically replaces the current vote with newVal and returns the
	// previous value (nil = never voted). Members are keyed by viewer.ID,
	// guests by identity.
	Swap(ctx context.Context, id int64, viewer *Viewer, identity string, newVal VoteValue) (old *VoteValue, err error)
	// Clear atomically removes the current vote and returns the previous value
	// (nil = never voted). It is the cancel (撤票) primitive.
	Clear(ctx context.Context, id int64, viewer *Viewer, identity string) (old *VoteValue, err error)
}

// DiggCounter accumulates the async up/down counter deltas, mirroring v11
// CounterBuffer::incr("comment_digg", id, "up"|"down", ±1). The production
// adapter wires buffer.CounterBuffer.Incr with name "comment_digg".
type DiggCounter interface {
	Incr(ctx context.Context, id int64, field string, by int) error
}

// VoteLimiter is the injected per-identity vote attempt limiter, mirroring v11
// ContentVoteService::assertRateLimit(force=true for comment). A non-nil error
// means the identity exceeded the window (or the store failed, fail-closed) and
// maps to too_many_requests. The shared ratelimit.SocialRateLimiter satisfies
// this interface directly.
type VoteLimiter interface {
	Assert(domain, identity string, max, windowSec int) error
}

// Vote implements POST /api/comments/{id}/vote (the HTTP adapter maps a nil
// return to 204). It mirrors v11 CommentService::vote() delegating to
// ContentVoteService::digg with one-identity-one-vote semantics: a repeat vote
// is idempotent, a direction change swaps the vote, cancel removes it, and a
// vote on a non-existent comment is a silent success with zero delta.
//
// The comment_disabled and vote-window gates are the HTTP adapter's concern,
// not this slice.
func (s *Service) Vote(ctx context.Context, id int64, direction string, viewer *Viewer, identity string) error {
	return s.digg(ctx, id, direction, viewer, identity)
}

// digg is the comment vote core. It mirrors ContentVoteService::digg with
// forceUnique=true in v11 order: direction validation → attempt rate limit →
// existence check (silent zero on missing) → cancel or one-identity-one-vote
// swap with the exact counter delta.
func (s *Service) digg(ctx context.Context, id int64, direction string, viewer *Viewer, identity string) error {
	switch direction {
	case DirectionUp, DirectionDown, DirectionCancel:
	default:
		return &Error{Code: CodeValidationFailed}
	}

	// The attempt rate limit is always on for comment votes (v11 force=true)
	// and runs before the existence check, so even a vote on a missing comment
	// consumes a slot — matching v11's ordering.
	if s.voteLimiter == nil {
		return ErrDependencyUnavailable
	}
	if err := s.voteLimiter.Assert(voteAttemptDomain(id), identity, voteAttemptMax, voteAttemptWindow); err != nil {
		return ErrTooManyRequests
	}

	// v11 isVisible('comment', id): comment has no recycled_at, so "visible"
	// collapses to "exists regardless of status". A missing comment is a silent
	// zero-delta success (D42), not an error.
	if s.exists == nil {
		return ErrDependencyUnavailable
	}
	exists, err := s.exists.Exists(ctx, id)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	if direction == DirectionCancel {
		return s.cancelVote(ctx, id, viewer, identity)
	}

	if s.voteState == nil {
		return ErrDependencyUnavailable
	}
	newVal := VoteUp
	if direction == DirectionDown {
		newVal = VoteDown
	}
	old, err := s.voteState.Swap(ctx, id, viewer, identity, newVal)
	if err != nil {
		return err
	}
	if old != nil && *old == newVal {
		// Idempotent repeat vote (including a concurrent duplicate): no state
		// change, no buffer write.
		return nil
	}
	if s.diggCounter == nil {
		return ErrDependencyUnavailable
	}
	if old != nil {
		// Direction change: remove the old direction then add the new one, both
		// in this one request (v11 swap semantics).
		if err := s.diggCounter.Incr(ctx, id, diggField(*old), -1); err != nil {
			return err
		}
	}
	return s.diggCounter.Incr(ctx, id, diggField(newVal), 1)
}

// cancelVote implements the cancel (撤票) direction: clear the identity's vote
// and decrement the removed direction. Clearing a never-voted identity is an
// idempotent zero-delta success.
func (s *Service) cancelVote(ctx context.Context, id int64, viewer *Viewer, identity string) error {
	if s.voteState == nil {
		return ErrDependencyUnavailable
	}
	old, err := s.voteState.Clear(ctx, id, viewer, identity)
	if err != nil {
		return err
	}
	if old == nil {
		return nil
	}
	if s.diggCounter == nil {
		return ErrDependencyUnavailable
	}
	return s.diggCounter.Incr(ctx, id, diggField(*old), -1)
}
