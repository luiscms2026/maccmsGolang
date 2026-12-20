package pushdispatchdue

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/dispatch"
)

// fixedNow pins the watchdog threshold comparisons.
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// ——— in-memory dispatch.Repository (claim/reset only) ———

// memRepo implements dispatch.Repository. Only ListPending / ClaimQueue /
// ResetStuck are exercised by ClaimDue; the SendBatch methods are stubs that
// fail if ever reached (the command must never deliver).
type memRepo struct {
	queues map[int64]*dispatch.Queue
}

func newMemRepo(queues ...dispatch.Queue) *memRepo {
	m := &memRepo{queues: map[int64]*dispatch.Queue{}}
	for _, q := range queues {
		cp := q
		m.queues[q.ID] = &cp
	}
	return m
}

func (m *memRepo) queue(id int64) *dispatch.Queue {
	if q, ok := m.queues[id]; ok {
		cp := *q
		return &cp
	}
	return nil
}

func (m *memRepo) ListPending(_ context.Context, limit int) ([]int64, error) {
	ids := make([]int64, 0)
	for id, q := range m.queues {
		if q.Status == dispatch.StatusPending {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if limit >= 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	return ids, nil
}

func (m *memRepo) ClaimQueue(_ context.Context, id int64, now time.Time) (int64, error) {
	q, ok := m.queues[id]
	if !ok || q.Status != dispatch.StatusPending {
		return 0, nil
	}
	q.Status = dispatch.StatusSending
	q.UpdatedAt = now
	return 1, nil
}

func (m *memRepo) ResetStuck(_ context.Context, threshold, now time.Time) (int64, error) {
	n := int64(0)
	for _, q := range m.queues {
		if q.Status == dispatch.StatusSending && q.UpdatedAt.Before(threshold) {
			q.Status = dispatch.StatusPending
			q.UpdatedAt = now
			n++
		}
	}
	return n, nil
}

// SendBatch-side stubs: the command must never reach them.
func (m *memRepo) FindQueue(context.Context, int64) (*dispatch.Queue, bool, error) {
	return nil, false, errors.New("pushdispatchdue test: FindQueue must not be called by the command")
}
func (m *memRepo) NextSubscription(context.Context, int64) (*dispatch.Subscription, bool, error) {
	return nil, false, errors.New("pushdispatchdue test: NextSubscription must not be called by the command")
}
func (m *memRepo) DeleteSubscription(context.Context, int64) error {
	return errors.New("pushdispatchdue test: DeleteSubscription must not be called by the command")
}
func (m *memRepo) AdvanceCursor(context.Context, int64, int64, int64, int64, int64, time.Time) (int64, error) {
	return 0, errors.New("pushdispatchdue test: AdvanceCursor must not be called by the command")
}
func (m *memRepo) CompleteQueue(context.Context, int64, int64, time.Time) (int64, error) {
	return 0, errors.New("pushdispatchdue test: CompleteQueue must not be called by the command")
}
func (m *memRepo) FailQueue(context.Context, int64, time.Time) (int64, error) {
	return 0, errors.New("pushdispatchdue test: FailQueue must not be called by the command")
}

// ——— test doubles ———

type staticConfig Config

func (s staticConfig) Get(context.Context) (Config, error) { return Config(s), nil }

// recordingEnqueuer records every (queueID, batchSize) delivered, in order.
type recordingEnqueuer struct {
	calls []enqueueCall
	err   error
}

type enqueueCall struct {
	queueID   int64
	batchSize int
}

func (r *recordingEnqueuer) Enqueue(_ context.Context, queueID int64, batchSize int) error {
	r.calls = append(r.calls, enqueueCall{queueID: queueID, batchSize: batchSize})
	return r.err
}

func intPtr(v int) *int { return &v }

func readyConfig() Config {
	return Config{Enabled: true, VapidPublicKey: "pub-key", BatchSize: 7, StuckTimeoutSeconds: 60}
}

func newTestCommand(repo dispatch.Repository, cfg Config, enq *recordingEnqueuer) *Command {
	c := New(repo, staticConfig(cfg), enq.Enqueue)
	c.now = func() time.Time { return fixedNow }
	return c
}

// ——— acceptance tests (mirroring v11 PushDispatchDueTest) ———

// TestRunClaimsAndEnqueuesEachPendingQueueOnce locks the claim contract: a
// status=0 queue is claimed (status→1) and its first notify.push job is enqueued
// with the configured batch_size; a second run does not re-claim the already
// status=1 queue, so it delivers each pending batch exactly once.
func TestRunClaimsAndEnqueuesEachPendingQueueOnce(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(
		dispatch.Queue{ID: 1, Status: dispatch.StatusPending, UpdatedAt: fixedNow},
		dispatch.Queue{ID: 2, Status: dispatch.StatusPending, UpdatedAt: fixedNow},
	)
	enq := &recordingEnqueuer{}
	cmd := newTestCommand(repo, readyConfig(), enq)

	res, err := cmd.Run(ctx, Options{})
	if err != nil {
		t.Fatalf("Run #1 error = %v", err)
	}
	if res.NotReady || res.Dispatched != 2 || res.Reset != 0 {
		t.Fatalf("Run #1 = %+v, want NotReady=false Dispatched=2 Reset=0", res)
	}
	if repo.queue(1).Status != dispatch.StatusSending || repo.queue(2).Status != dispatch.StatusSending {
		t.Fatalf("claim states = %v/%v, want sending/sending", repo.queue(1).Status, repo.queue(2).Status)
	}
	if len(enq.calls) != 2 || enq.calls[0] != (enqueueCall{1, 7}) || enq.calls[1] != (enqueueCall{2, 7}) {
		t.Fatalf("enqueued = %+v, want [(1,7) (2,7)]", enq.calls)
	}

	// Second run: both queues are now status=1, so no new claim, no new job.
	res, err = cmd.Run(ctx, Options{})
	if err != nil {
		t.Fatalf("Run #2 error = %v", err)
	}
	if res.Dispatched != 0 {
		t.Fatalf("Run #2 Dispatched = %d, want 0 (no double-dispatch)", res.Dispatched)
	}
	if len(enq.calls) != 2 {
		t.Fatalf("enqueued after Run #2 = %d, want still 2", len(enq.calls))
	}
}

// TestRunWatchdogResetsStuckButDoesNotReclaimInSamePass locks the watchdog
// contract (v11 execute() order): a status=1 queue stale past stuck_timeout is
// reset back to status=0 but NOT claimed in the same pass; the next pass claims
// and enqueues it.
func TestRunWatchdogResetsStuckButDoesNotReclaimInSamePass(t *testing.T) {
	ctx := context.Background()
	stale := fixedNow.Add(-time.Hour)
	repo := newMemRepo(
		dispatch.Queue{ID: 1, Status: dispatch.StatusSending, UpdatedAt: stale},
	)
	enq := &recordingEnqueuer{}
	cmd := newTestCommand(repo, readyConfig(), enq)

	res, err := cmd.Run(ctx, Options{})
	if err != nil {
		t.Fatalf("Run #1 error = %v", err)
	}
	if res.Reset != 1 || res.Dispatched != 0 {
		t.Fatalf("Run #1 = %+v, want Reset=1 Dispatched=0", res)
	}
	if repo.queue(1).Status != dispatch.StatusPending {
		t.Fatalf("stuck queue status = %v, want pending (reset, not claimed)", repo.queue(1).Status)
	}
	if len(enq.calls) != 0 {
		t.Fatalf("enqueued = %+v, want none (reset is not a claim)", enq.calls)
	}

	// Next pass claims the reset queue.
	res, err = cmd.Run(ctx, Options{})
	if err != nil {
		t.Fatalf("Run #2 error = %v", err)
	}
	if res.Dispatched != 1 || res.Reset != 0 {
		t.Fatalf("Run #2 = %+v, want Dispatched=1 Reset=0", res)
	}
	if repo.queue(1).Status != dispatch.StatusSending {
		t.Fatalf("queue status after re-claim = %v, want sending", repo.queue(1).Status)
	}
	if len(enq.calls) != 1 || enq.calls[0] != (enqueueCall{1, 7}) {
		t.Fatalf("enqueued = %+v, want [(1,7)]", enq.calls)
	}
}

// TestRunDoesNotResetFreshSendingQueue locks the watchdog boundary: a status=1
// queue newer than the threshold is untouched.
func TestRunDoesNotResetFreshSendingQueue(t *testing.T) {
	ctx := context.Background()
	fresh := fixedNow.Add(-5 * time.Second)
	repo := newMemRepo(
		dispatch.Queue{ID: 1, Status: dispatch.StatusSending, UpdatedAt: fresh},
	)
	enq := &recordingEnqueuer{}
	cmd := newTestCommand(repo, readyConfig(), enq)

	res, err := cmd.Run(ctx, Options{})
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	if res.Reset != 0 || res.Dispatched != 0 {
		t.Fatalf("Run = %+v, want Reset=0 Dispatched=0", res)
	}
	if repo.queue(1).Status != dispatch.StatusSending {
		t.Fatalf("fresh queue status = %v, want sending (untouched)", repo.queue(1).Status)
	}
}

// TestRunLeavesTerminalQueuesAlone locks that status=2/-1 queues are neither
// claimed nor reset.
func TestRunLeavesTerminalQueuesAlone(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(
		dispatch.Queue{ID: 1, Status: dispatch.StatusCompleted, UpdatedAt: fixedNow.Add(-2 * time.Hour)},
		dispatch.Queue{ID: 2, Status: dispatch.StatusFailed, UpdatedAt: fixedNow.Add(-2 * time.Hour)},
	)
	enq := &recordingEnqueuer{}
	cmd := newTestCommand(repo, readyConfig(), enq)

	res, err := cmd.Run(ctx, Options{})
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	if res.Dispatched != 0 || res.Reset != 0 {
		t.Fatalf("Run = %+v, want Dispatched=0 Reset=0", res)
	}
	if repo.queue(1).Status != dispatch.StatusCompleted || repo.queue(2).Status != dispatch.StatusFailed {
		t.Fatalf("terminal states mutated: %v/%v", repo.queue(1).Status, repo.queue(2).Status)
	}
}

// TestRunBatchOverrideCarriesIntoPayload locks the --batch override: the
// enqueued job's batch_size equals the override, not config.webpush.batch_size.
func TestRunBatchOverrideCarriesIntoPayload(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(dispatch.Queue{ID: 1, Status: dispatch.StatusPending, UpdatedAt: fixedNow})
	enq := &recordingEnqueuer{}
	cmd := newTestCommand(repo, readyConfig(), enq)

	res, err := cmd.Run(ctx, Options{BatchSize: intPtr(42)})
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	if res.Dispatched != 1 {
		t.Fatalf("Dispatched = %d, want 1", res.Dispatched)
	}
	if len(enq.calls) != 1 || enq.calls[0] != (enqueueCall{1, 42}) {
		t.Fatalf("enqueued = %+v, want [(1,42)] (batch override carried into payload)", enq.calls)
	}
}

// TestRunMaxOverrideLimitsClaims locks the --max override: at most --max
// pending queues are claimed in one pass; the rest stay pending for the next.
func TestRunMaxOverrideLimitsClaims(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(
		dispatch.Queue{ID: 1, Status: dispatch.StatusPending, UpdatedAt: fixedNow},
		dispatch.Queue{ID: 2, Status: dispatch.StatusPending, UpdatedAt: fixedNow},
		dispatch.Queue{ID: 3, Status: dispatch.StatusPending, UpdatedAt: fixedNow},
	)
	enq := &recordingEnqueuer{}
	cmd := newTestCommand(repo, readyConfig(), enq)

	res, err := cmd.Run(ctx, Options{MaxDispatch: intPtr(2)})
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	if res.Dispatched != 2 {
		t.Fatalf("Dispatched = %d, want 2 (--max=2)", res.Dispatched)
	}
	if repo.queue(1).Status != dispatch.StatusSending || repo.queue(2).Status != dispatch.StatusSending || repo.queue(3).Status != dispatch.StatusPending {
		t.Fatalf("states = %v/%v/%v, want sending/sending/pending", repo.queue(1).Status, repo.queue(2).Status, repo.queue(3).Status)
	}
	if len(enq.calls) != 2 {
		t.Fatalf("enqueued = %d, want 2", len(enq.calls))
	}
}

// TestRunOverrideOutOfRangeFailsClosed locks the --batch/--max bounds: an
// out-of-range override (1001) returns ErrInvalidOverride, enqueues nothing and
// claims nothing (validation runs before any mutation).
func TestRunOverrideOutOfRangeFailsClosed(t *testing.T) {
	ctx := context.Background()
	for _, opt := range []string{"batch", "max"} {
		t.Run(opt, func(t *testing.T) {
			repo := newMemRepo(dispatch.Queue{ID: 1, Status: dispatch.StatusPending, UpdatedAt: fixedNow})
			enq := &recordingEnqueuer{}
			cmd := newTestCommand(repo, readyConfig(), enq)

			opts := Options{}
			if opt == "batch" {
				opts.BatchSize = intPtr(1001)
			} else {
				opts.MaxDispatch = intPtr(1001)
			}
			_, err := cmd.Run(ctx, opts)
			if !errors.Is(err, ErrInvalidOverride) {
				t.Fatalf("Run(--%s=1001) err = %v, want ErrInvalidOverride", opt, err)
			}
			if len(enq.calls) != 0 {
				t.Fatalf("enqueued = %+v, want none (validation before claim)", enq.calls)
			}
			if repo.queue(1).Status != dispatch.StatusPending {
				t.Fatalf("queue status = %v, want pending (unchanged on invalid override)", repo.queue(1).Status)
			}
		})
	}
}

// TestRunOverrideValidationRunsBeforeReadinessGate locks the v11 execute()
// ordering: an out-of-range override fails (ErrInvalidOverride) even when push
// is not ready — a loud failure, never a silent not-ready skip.
func TestRunOverrideValidationRunsBeforeReadinessGate(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(dispatch.Queue{ID: 1, Status: dispatch.StatusPending, UpdatedAt: fixedNow})
	enq := &recordingEnqueuer{}
	cmd := newTestCommand(repo, Config{Enabled: false, VapidPublicKey: "", BatchSize: 7, StuckTimeoutSeconds: 60}, enq)

	_, err := cmd.Run(ctx, Options{BatchSize: intPtr(1001)})
	if !errors.Is(err, ErrInvalidOverride) {
		t.Fatalf("Run(--batch=1001, not ready) err = %v, want ErrInvalidOverride (validation before gate)", err)
	}
	if len(enq.calls) != 0 {
		t.Fatalf("enqueued = %+v, want none", enq.calls)
	}
}

// TestRunNotReadySkips locks the issue #818 readiness gate: enabled off or no
// public key → NotReady=true, no claim, no enqueue, no reset, batches stay
// status=0.
func TestRunNotReadySkips(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		cfg  Config
	}{
		{"enabled_off", Config{Enabled: false, VapidPublicKey: "pub-key", BatchSize: 7, StuckTimeoutSeconds: 60}},
		{"no_public_key", Config{Enabled: true, VapidPublicKey: "", BatchSize: 7, StuckTimeoutSeconds: 60}},
		{"blank_public_key", Config{Enabled: true, VapidPublicKey: "   ", BatchSize: 7, StuckTimeoutSeconds: 60}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newMemRepo(dispatch.Queue{ID: 1, Status: dispatch.StatusPending, UpdatedAt: fixedNow})
			enq := &recordingEnqueuer{}
			cmd := newTestCommand(repo, tc.cfg, enq)

			res, err := cmd.Run(ctx, Options{})
			if err != nil {
				t.Fatalf("Run error = %v", err)
			}
			if !res.NotReady || res.Dispatched != 0 || res.Reset != 0 {
				t.Fatalf("Run = %+v, want NotReady=true Dispatched=0 Reset=0", res)
			}
			if len(enq.calls) != 0 {
				t.Fatalf("enqueued = %+v, want none (not ready)", enq.calls)
			}
			if repo.queue(1).Status != dispatch.StatusPending {
				t.Fatalf("queue status = %v, want pending (left for next ready pass)", repo.queue(1).Status)
			}
		})
	}
}

// TestRunNilEnqueuerFailsClosedBeforeClaim locks the fail-closed contract: a
// missing enqueuer returns ErrEnqueueUnavailable and claims nothing, so a
// claimed-but-undeliverable queue is never created.
func TestRunNilEnqueuerFailsClosedBeforeClaim(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(dispatch.Queue{ID: 1, Status: dispatch.StatusPending, UpdatedAt: fixedNow})
	cmd := New(repo, staticConfig(readyConfig()), nil)
	cmd.now = func() time.Time { return fixedNow }

	_, err := cmd.Run(ctx, Options{})
	if !errors.Is(err, ErrEnqueueUnavailable) {
		t.Fatalf("Run err = %v, want ErrEnqueueUnavailable", err)
	}
	if repo.queue(1).Status != dispatch.StatusPending {
		t.Fatalf("queue status = %v, want pending (no claim on missing enqueuer)", repo.queue(1).Status)
	}
}

// TestRunEnqueueErrorSurfaces locks that a mid-loop enqueue failure surfaces
// verbatim (the run fails closed; the already-claimed queue falls back via the
// watchdog next pass).
func TestRunEnqueueErrorSurfaces(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(dispatch.Queue{ID: 1, Status: dispatch.StatusPending, UpdatedAt: fixedNow})
	boom := errors.New("valkey down")
	enq := &recordingEnqueuer{err: boom}
	cmd := newTestCommand(repo, readyConfig(), enq)

	_, err := cmd.Run(ctx, Options{})
	if !errors.Is(err, boom) {
		t.Fatalf("Run err = %v, want the enqueue error", err)
	}
}

// TestRunConfigErrorSurfaces locks that a config read failure surfaces verbatim
// (fail closed), never treated as "not ready".
func TestRunConfigErrorSurfaces(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("config store unavailable")
	cfg := errConfigSource{err: boom}
	cmd := New(newMemRepo(), cfg, (&recordingEnqueuer{}).Enqueue)

	_, err := cmd.Run(ctx, Options{})
	if !errors.Is(err, boom) {
		t.Fatalf("Run err = %v, want the config error", err)
	}
}

type errConfigSource struct{ err error }

func (e errConfigSource) Get(context.Context) (Config, error) { return Config{}, e.err }

// TestResultSummaryDocumentsNotReadyAndDispatchedOutputs pins the run-log
// summary text for both the skip and the dispatched/reset outcomes.
func TestResultSummaryDocumentsNotReadyAndDispatchedOutputs(t *testing.T) {
	if got := (Result{NotReady: true}).Summary(); got == "" {
		t.Fatal("not-ready Summary() = empty, want the skip line")
	}
	got := (Result{Dispatched: 3, Reset: 2}).Summary()
	if got == "" {
		t.Fatal("dispatched Summary() = empty")
	}
}

// TestValkeyEnqueuerSerializesPayload locks the production enqueuer's payload
// shape {queue_id, batch_size} onto the {queues:notify.push} list, with a nil
// client failing closed.
func TestValkeyEnqueuerSerializesPayload(t *testing.T) {
	ctx := context.Background()
	var pushedKey string
	var pushedVal any
	v := NewValkeyEnqueuer(rpushFunc(func(_ context.Context, key string, values ...any) error {
		pushedKey = key
		if len(values) > 0 {
			pushedVal = values[0]
		}
		return nil
	}), "pre:")
	if err := v.Enqueue(ctx, 12, 42); err != nil {
		t.Fatalf("Enqueue error = %v", err)
	}
	if pushedKey != "pre:{queues:notify.push}" {
		t.Fatalf("queue key = %q, want %q", pushedKey, "pre:{queues:notify.push}")
	}
	if string(pushedVal.([]byte)) != `{"queue_id":12,"batch_size":42}` {
		t.Fatalf("payload = %q, want %q", pushedVal, `{"queue_id":12,"batch_size":42}`)
	}

	// Nil client fails closed.
	if err := (&ValkeyEnqueuer{}).Enqueue(ctx, 1, 1); err == nil {
		t.Fatal("nil-client Enqueue err = nil, want a fail-closed error")
	}
}

type rpushFunc func(ctx context.Context, key string, values ...any) error

func (f rpushFunc) RPush(ctx context.Context, key string, values ...any) error {
	return f(ctx, key, values...)
}
