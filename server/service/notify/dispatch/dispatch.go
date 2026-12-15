// Package dispatch implements the D12 Web Push batch-delivery slice: claiming
// due `push_queue` rows and the cursor-replay loop that advances each batch
// through its subscriptions idempotently.
//
// Semantics mirror v11 `PushDispatchDue` (app/common/command/PushDispatchDue.php)
// and `PushJob` (app/common/job/Notify/PushJob.php), which are authoritative for
// business rules. The slice is self-contained and side-effect free: persistence
// is expressed through the Repository interface and outbound delivery through
// the Sender interface (both replaced by test doubles here; the integrator wires
// GORM and the real Web Push transport). No database, network or real content is
// touched.
//
// The `notify.push` job's enqueue/release/delete side effects are the caller's
// responsibility (16 jobs domain): SendBatch returns a BatchResult whose Outcome
// tells the job wrapper what to do next, and ClaimDue returns the ids it claimed
// so the caller can enqueue the first job for each.
package dispatch

import "time"

// Status is the push_queue.status state machine: 0 待推送 → 1 推送中 →
// 2 已完成 / -1 失败. It is the only explicit state machine in the D12 domain.
type Status int8

// The four push_queue.status states.
const (
	// StatusPending is 0: 待推送, awaiting claim by push:dispatch-due.
	StatusPending Status = 0
	// StatusSending is 1: 推送中, claimed and being advanced by a PushJob.
	StatusSending Status = 1
	// StatusCompleted is 2: 已完成, cursor exhausted the subscription set.
	StatusCompleted Status = 2
	// StatusFailed is -1: 失败, a batch-level (non-subscription) error aborted it.
	StatusFailed Status = -1
)

// String returns a stable name for the status, used only in diagnostics.
func (s Status) String() string {
	switch s {
	case StatusPending:
		return "pending"
	case StatusSending:
		return "sending"
	case StatusCompleted:
		return "completed"
	case StatusFailed:
		return "failed"
	default:
		return "invalid"
	}
}

// Queue is the minimal `push_queue` row view needed by the dispatch slice,
// mirroring database/migrations/20260910000010_create_notify_tables.php.
type Queue struct {
	ID     int64  // push_queue.id (biginteger)
	Title  string // push_queue.title
	Body   string // push_queue.body
	URL    string // push_queue.url
	Icon   string // push_queue.icon
	Sent   int64  // push_queue.sent
	Failed int64  // push_queue.failed
	// LastID is the delivery cursor (push_queue.last_id): the id of the last
	// subscription already advanced past. It is the authoritative progress and
	// is always read fresh from the row — never trusted from a job payload.
	LastID    int64
	Status    Status
	UpdatedAt time.Time // push_queue.updated_at
}

// Payload derives the per-subscription push payload from a queue row.
func (q Queue) Payload() Payload {
	return Payload{Title: q.Title, Body: q.Body, URL: q.URL, Icon: q.Icon}
}

// Payload is the push payload assembled once per batch from the queue row.
type Payload struct {
	Title string
	Body  string
	URL   string
	Icon  string
}

// Subscription is the minimal `push_subscription` row view needed for delivery.
type Subscription struct {
	ID       int64  // push_subscription.id (biginteger)
	UserID   int64  // push_subscription.user_id (0=匿名)
	Endpoint string // push_subscription.endpoint
	P256DH   string // push_subscription.p256dh
	Auth     string // push_subscription.auth
}

// SendResult classifies a single send attempt, mirroring the three typed
// exceptions and the success path of v11 WebPushSender::send().
type SendResult int8

const (
	// ResultSent is a delivered 2xx response (sent++).
	ResultSent SendResult = iota
	// ResultGone covers 404/410 (PushSubscriptionGoneException) and the
	// subscription-level unrecoverable errors (BlockedUrlException /
	// malformed p256dh/auth RuntimeException): the subscription is deleted and
	// failed++ — never left behind as a mine for the next batch.
	ResultGone
	// ResultRetryable is a Timeout/ServerError/ConnectionFailed network error:
	// release the job (cursor stays put) while attempts < MaxAttempts, otherwise
	// give up on this one subscription (failed++, no delete).
	ResultRetryable
	// ResultFailed is an other-4xx ClientError: failed++, no delete, no retry.
	ResultFailed
)

// BatchOutcome tells the job wrapper what to do after SendBatch returns,
// mirroring the delete()/release()/push() branches of v11 PushJob::process().
type BatchOutcome int8

const (
	// OutcomeDrop: the queue is missing or not in StatusSending (already
	// completed/failed/never claimed). The job message is discarded.
	OutcomeDrop BatchOutcome = iota
	// OutcomeFailed: a batch-level error (e.g. VAPID config invalid) aborted the
	// batch; the queue was marked StatusFailed. The job message is discarded.
	OutcomeFailed
	// OutcomeRetry: a retryable network error stopped the batch before the
	// cursor advanced; the job should be released after RetryDelay.
	OutcomeRetry
	// OutcomeCompleted: no more subscriptions; the queue was marked
	// StatusCompleted. The job message is discarded.
	OutcomeCompleted
	// OutcomeConcurrent: the cursor was advanced by a concurrent/replayed
	// execution (optimistic-lock miss); stop and discard the job message.
	OutcomeConcurrent
	// OutcomeNextBatch: a full batch of subscriptions was processed and more may
	// remain; the caller should enqueue the next notify.push job for this queue.
	OutcomeNextBatch
)

// BatchResult reports the outcome of one SendBatch call.
type BatchResult struct {
	Outcome BatchOutcome
	// RetryDelay is set when Outcome == OutcomeRetry: the delay to release with
	// (v11 RETRY_DELAY_SECONDS * attempts).
	RetryDelay time.Duration
	// Processed is the number of subscriptions advanced in this call (0 when the
	// batch was dropped, retried before any advancement, or aborted by a
	// batch-level error on the first subscription).
	Processed int
}

// ClaimOptions parametrises ClaimDue.
type ClaimOptions struct {
	// MaxDispatch is the maximum number of pending queues to claim in one run.
	// <= 0 means MaxDispatchBatch. v11 accepts 1..MaxOverride via --max.
	MaxDispatch int
	// StuckTimeout is the watchdog threshold: a StatusSending queue whose
	// updated_at is older than Now-StuckTimeout is reset back to StatusPending.
	StuckTimeout time.Duration
	// Now is the clock used to compute the stuck threshold.
	Now time.Time
}

// ClaimResult reports what ClaimDue did.
type ClaimResult struct {
	// Claimed are the queue ids that transitioned StatusPending -> StatusSending
	// in this run, in ascending id order. The caller enqueues one notify.push job
	// per id.
	Claimed []int64
	// Reset is the number of stuck queues (StatusSending, stale updated_at) reset
	// back to StatusPending.
	Reset int64
}

// Tuning constants mirroring v11 PushJob / PushDispatchDue.
const (
	// MaxAttempts is the retryable-network-error attempt cap (inclusive). A
	// ResultRetryable on the MaxAttempts-th attempt is given up instead of released.
	MaxAttempts = 3
	// RetryDelaySeconds is the linear backoff unit (30/60/90s).
	RetryDelaySeconds = 30
	// MaxDispatchBatch is the default single-run claim limit.
	MaxDispatchBatch = 200
	// MinOverride / MaxOverride bound the explicit --batch/--max override range
	// validated by the command handler (not re-validated here).
	MinOverride = 1
	MaxOverride = 1000
)
