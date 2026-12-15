package dispatch

import (
	"context"
	"time"
)

// Repository is the persistence boundary for the dispatch slice. The integrator
// implements it against the `push_queue` and `push_subscription` tables; tests
// use an in-memory implementation. Every mutation is a conditional update that
// returns the number of rows affected, so the optimistic-lock semantics of v11
// (`WHERE id=? AND status=? AND last_id=?`) are expressed here, not re-derived
// in the service.
type Repository interface {
	// FindQueue returns the queue row by id, or found=false when missing.
	FindQueue(ctx context.Context, id int64) (*Queue, bool, error)

	// NextSubscription returns the subscription with id > lastID ordered by id
	// ascending, or found=false when no more rows exist.
	NextSubscription(ctx context.Context, lastID int64) (*Subscription, bool, error)

	// DeleteSubscription deletes one subscription row (404/410 or blocked/
	// malformed payload — the row is unreachable and must not linger).
	DeleteSubscription(ctx context.Context, id int64) error

	// AdvanceCursor conditionally advances the cursor: on the row matching
	// id=id AND status=StatusSending AND last_id=before, it sets last_id=subID,
	// sent += sent and failed += failed, stamping updated_at with now. It returns
	// the rows affected: 0 means another execution already advanced the cursor
	// (a concurrent or replayed job), which the service treats as a stop signal.
	AdvanceCursor(ctx context.Context, id, before, subID, sent, failed int64, now time.Time) (int64, error)

	// CompleteQueue conditionally sets status=StatusCompleted on the row matching
	// id=id AND status=StatusSending AND last_id=lastID. Rows affected returned.
	CompleteQueue(ctx context.Context, id, lastID int64, now time.Time) (int64, error)

	// FailQueue conditionally sets status=StatusFailed on the row matching
	// id=id AND status=StatusSending. Rows affected returned.
	FailQueue(ctx context.Context, id int64, now time.Time) (int64, error)

	// ListPending returns the ids of status=StatusPending queues ordered by id
	// ascending, limited to limit rows.
	ListPending(ctx context.Context, limit int) ([]int64, error)

	// ClaimQueue conditionally sets status=StatusPending -> StatusSending on the
	// row matching id=id AND status=StatusPending. Rows affected returned
	// (1 = claimed; 0 = already claimed by a concurrent run).
	ClaimQueue(ctx context.Context, id int64, now time.Time) (int64, error)

	// ResetStuck sets status=StatusSending -> StatusPending on rows with
	// status=StatusSending and updated_at older than threshold, stamping
	// updated_at with now. Rows affected returned.
	ResetStuck(ctx context.Context, threshold, now time.Time) (int64, error)
}

// Sender delivers one push. It has two distinct failure surfaces mirroring v11
// WebPushSender::send()/assertVapidConfigured():
//   - AssertConfigured validates the shared (batch-level) configuration once,
//     before the batch loop. A non-nil error aborts the WHOLE batch (status=-1);
//     it must never be treated as a per-subscription problem (v11 P0 返工: a
//     misconfigured VAPID key must not delete every healthy subscription).
//   - Send returns a SendResult classifying the per-subscription outcome; a
//     non-nil error is an unexpected batch-level failure (the fire() top-level
//     catch) and also aborts the whole batch.
type Sender interface {
	AssertConfigured(ctx context.Context) error
	Send(ctx context.Context, sub Subscription, p Payload) (SendResult, error)
}

// Dispatch implements the D12 batch delivery slice: ClaimDue (claim pending
// queues + watchdog-reset stuck queues) and SendBatch (cursor replay).
type Dispatch struct {
	repo   Repository
	sender Sender
}

// New returns a Dispatch backed by repo and sender.
func New(repo Repository, sender Sender) *Dispatch {
	return &Dispatch{repo: repo, sender: sender}
}

// SendBatch processes up to batchSize subscriptions of queueID, one at a time,
// advancing the `push_queue.last_id` cursor with an optimistic lock after every
// subscription. It mirrors v11 PushJob::process(): the cursor is read fresh from
// the row (not from the job payload), each subscription is sent and immediately
// committed via a `WHERE id=? AND status=1 AND last_id=<before>` guard, so a
// replayed or concurrent execution skips already-advanced subscriptions and
// never double-counts sent/failed.
//
// attempts is the job's 1-based attempt count (>= 1); a ResultRetryable while
// attempts < MaxAttempts yields OutcomeRetry with RetryDelay = 30s * attempts,
// leaving the cursor on the last advanced subscription so the next attempt
// resumes there. batchSize must be >= 1 (config.webpush.batch_size enforces a
// min of 1).
//
// now stamps the updated_at on each mutation; it does not affect the optimistic
// lock.
func (d *Dispatch) SendBatch(ctx context.Context, queueID int64, attempts, batchSize int, now time.Time) (*BatchResult, error) {
	q, found, err := d.repo.FindQueue(ctx, queueID)
	if err != nil {
		return nil, err
	}
	if !found || q.Status != StatusSending {
		// Not in "advanceable by this job" state (completed/failed/never
		// claimed): discard the message without touching anything.
		return &BatchResult{Outcome: OutcomeDrop}, nil
	}

	// Shared-config check runs once before the loop (v11 assertVapidConfigured):
	// a config error fails the whole batch here, never inside the per-item path.
	if err := d.sender.AssertConfigured(ctx); err != nil {
		if _, ferr := d.repo.FailQueue(ctx, queueID, now); ferr != nil {
			return nil, ferr
		}
		return &BatchResult{Outcome: OutcomeFailed}, err
	}

	payload := q.Payload()
	lastID := q.LastID

	for processed := 0; processed < batchSize; processed++ {
		sub, found, err := d.repo.NextSubscription(ctx, lastID)
		if err != nil {
			return nil, err
		}
		if !found {
			// No more subscriptions: conditionally mark completed.
			if _, err := d.repo.CompleteQueue(ctx, queueID, lastID, now); err != nil {
				return nil, err
			}
			return &BatchResult{Outcome: OutcomeCompleted, Processed: processed}, nil
		}

		result, sendErr := d.sender.Send(ctx, *sub, payload)
		if sendErr != nil {
			// Unexpected batch-level failure mid-loop (v11 fire() top-level
			// catch): the whole batch fails, never the individual subscription.
			if _, err := d.repo.FailQueue(ctx, queueID, now); err != nil {
				return nil, err
			}
			return &BatchResult{Outcome: OutcomeFailed, Processed: processed}, sendErr
		}

		sent, failed, gone, retry, retryDelay := classify(result, attempts)
		if retry {
			// Retryable network error before any cursor advance: cursor stays on
			// lastID; the next attempt re-reads it and resumes at this very
			// subscription (never re-pushing already-succeeded ones).
			return &BatchResult{Outcome: OutcomeRetry, RetryDelay: retryDelay, Processed: processed}, nil
		}

		if gone {
			if err := d.repo.DeleteSubscription(ctx, sub.ID); err != nil {
				return nil, err
			}
		}

		affected, err := d.repo.AdvanceCursor(ctx, queueID, lastID, sub.ID, sent, failed, now)
		if err != nil {
			return nil, err
		}
		if affected == 0 {
			// Another execution advanced the cursor first (concurrent/replayed
			// delivery): stop, do not double-push.
			return &BatchResult{Outcome: OutcomeConcurrent, Processed: processed}, nil
		}
		lastID = sub.ID
	}

	// A full batch was processed; more subscriptions may remain. The caller
	// enqueues the next notify.push job, which re-reads last_id from the row.
	return &BatchResult{Outcome: OutcomeNextBatch, Processed: batchSize}, nil
}

// ClaimDue claims up to opts.MaxDispatch pending queues (status 0 -> 1, each
// guarded by a `WHERE status=0` conditional update so a concurrent run cannot
// double-claim), then watchdog-resets stuck StatusSending queues whose
// updated_at is older than opts.Now-opts.StuckTimeout back to StatusPending.
// It mirrors v11 PushDispatchDue::dispatchPendingQueues()/resetStuckQueues().
//
// The readiness gate (webpush.enabled + vapid_public_key non-empty) is the
// caller's responsibility (command handler), matching v11's early return before
// any dispatch or reset.
func (d *Dispatch) ClaimDue(ctx context.Context, opts ClaimOptions) (*ClaimResult, error) {
	max := opts.MaxDispatch
	if max <= 0 {
		max = MaxDispatchBatch
	}
	if max > MaxOverride {
		max = MaxOverride
	}

	ids, err := d.repo.ListPending(ctx, max)
	if err != nil {
		return nil, err
	}

	claimed := make([]int64, 0, len(ids))
	for _, id := range ids {
		affected, err := d.repo.ClaimQueue(ctx, id, opts.Now)
		if err != nil {
			return nil, err
		}
		if affected > 0 {
			claimed = append(claimed, id)
		}
	}

	threshold := opts.Now.Add(-opts.StuckTimeout)
	reset, err := d.repo.ResetStuck(ctx, threshold, opts.Now)
	if err != nil {
		return nil, err
	}

	return &ClaimResult{Claimed: claimed, Reset: reset}, nil
}

// classify turns a SendResult plus the job attempt count into the per-item
// bookkeeping (sent/failed) and the control signals (gone=delete, retry=release)
// exactly as v11 PushJob::process() does per subscription.
func classify(r SendResult, attempts int) (sent, failed int64, gone, retry bool, retryDelay time.Duration) {
	switch r {
	case ResultSent:
		return 1, 0, false, false, 0
	case ResultGone:
		return 0, 1, true, false, 0
	case ResultFailed:
		return 0, 1, false, false, 0
	case ResultRetryable:
		if attempts < MaxAttempts {
			return 0, 0, false, true, time.Duration(RetryDelaySeconds*attempts) * time.Second
		}
		return 0, 1, false, false, 0
	default:
		return 0, 0, false, false, 0
	}
}
