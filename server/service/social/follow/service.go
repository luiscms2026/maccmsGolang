package follow

import (
	"context"
	"time"
)

// Service implements the D11 follow/unfollow write slice (the mutual-state
// transition and duplicate-follow idempotency) and the read/query slice
// (following/followers lists, mutual/status relations and per-user counts).
type Service struct {
	repo     Repository
	queries  Querier
	counters Counters
	now      func() time.Time
}

// New returns a Service backed by repo. A nil counters falls back to a no-op so
// the pure state machine can be exercised without the async counter sink. now
// defaults to time.Now and is overridable for tests.
//
// The read slice (Following/Followers/Mutual/Status/counts) is available only
// when repo also implements Querier — the GORM Store does. A bare Repository
// (as in the wave-6 cross-package fixture, which supplies only
// UserExists/TransactPair) still supports the write slice; the read methods
// return errNoQuerier in that case.
func New(repo Repository, counters Counters) *Service {
	if counters == nil {
		counters = noopCounters{}
	}
	svc := &Service{repo: repo, counters: counters, now: time.Now}
	if q, ok := repo.(Querier); ok {
		svc.queries = q
	}
	return svc
}

// Follow implements POST /api/follow/{id}. It mirrors v11 FollowService::follow:
// self-follow is validation_failed, a missing target is not_found, and an
// already-active follow is idempotent success (the created_at is refreshed and
// mutual is recomputed from the reverse row, but no counter delta, dynamic or
// notify runs). Mutual is maintained bidirectionally in the pair transaction.
func (s *Service) Follow(ctx context.Context, userID, targetID int64) (*Result, error) {
	if userID == targetID {
		return nil, ErrValidationFailed
	}

	exists, err := s.repo.UserExists(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}

	state, err := s.repo.TransactPair(ctx, userID, targetID, func(v PairView) (Mutation, State) {
		wasActive := v.Forward != nil && v.Forward.Status == StatusActive
		reverseActive := v.Reverse != nil && v.Reverse.Status == StatusActive
		mutual := reverseActive

		// issue #819: re-following refreshes created_at and recomputes mutual
		// from the reverse row, but does not re-count.
		forward := &Row{
			UserID:    userID,
			FollowUID: targetID,
			Status:    StatusActive,
			Mutual:    mutual,
			CreatedAt: s.now().Format(CreatedAtFormat),
		}

		// When the reverse row is active but not yet marked mutual, flip its
		// mutual flag to 1 so both rows agree.
		var reverse *Row
		if reverseActive && !v.Reverse.Mutual {
			rv := *v.Reverse
			rv.Mutual = true
			reverse = &rv
		}

		return Mutation{Forward: forward, Reverse: reverse}, State{
			Mutual:      mutual,
			NewlyActive: !wasActive,
		}
	})
	if err != nil {
		return nil, err
	}

	if state.NewlyActive {
		s.counters.IncrFollow(ctx, userID, targetID, +1)
	}

	return &Result{Mutual: state.Mutual, NewlyActive: state.NewlyActive}, nil
}

// Unfollow implements DELETE /api/follow/{id}. It mirrors v11
// FollowService::unfollow: self-unfollow is validation_failed, a missing target
// is not_found, and an already-cancelled/absent follow is idempotent success
// (no write, no counter delta). It returns true only when a real
// active → cancelled transition happened, and in that case the reverse row's
// mutual flag is also reset to 0.
func (s *Service) Unfollow(ctx context.Context, userID, targetID int64) (bool, error) {
	if userID == targetID {
		return false, ErrValidationFailed
	}

	exists, err := s.repo.UserExists(ctx, targetID)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, ErrNotFound
	}

	state, err := s.repo.TransactPair(ctx, userID, targetID, func(v PairView) (Mutation, State) {
		if v.Forward == nil || v.Forward.Status != StatusActive {
			return Mutation{}, State{} // idempotent: nothing to do
		}

		forward := *v.Forward
		forward.Status = StatusCancelled
		forward.Mutual = false

		var reverse *Row
		if v.Reverse != nil && v.Reverse.Mutual {
			rv := *v.Reverse
			rv.Mutual = false
			reverse = &rv
		}

		return Mutation{Forward: &forward, Reverse: reverse}, State{WasActive: true}
	})
	if err != nil {
		return false, err
	}

	if state.WasActive {
		s.counters.IncrFollow(ctx, userID, targetID, -1)
	}

	return state.WasActive, nil
}

// noopCounters is the nil-counters fallback: never records a delta.
type noopCounters struct{}

func (noopCounters) IncrFollow(context.Context, int64, int64, int) {}
