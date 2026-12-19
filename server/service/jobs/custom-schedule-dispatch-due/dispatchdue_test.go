package customscheduledispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// fixedNow is the wall clock the tests pin the threshold to (2026-09-24 is a
// Thursday, dow=4).
var fixedNow = time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC)

func int64Ptr(v int64) *int64 { return &v }
func strPtr(s string) *string { return &s }

func newTestService(store Store, enqueue Enqueuer) *Service {
	s := New(store, enqueue)
	s.now = func() time.Time { return fixedNow }
	return s
}

// errStore fails every Store call with a fixed error, for store-failure
// negative cases.
type errStore struct{ err error }

func (e errStore) DueTasks(context.Context, time.Time, int) ([]DueTask, error) {
	return nil, e.err
}
func (e errStore) Claim(context.Context, int64, time.Time, time.Time, time.Time) (bool, error) {
	return false, e.err
}

// recordingEnqueuer appends the dispatched ids in order.
func recordingEnqueuer(ids *[]int64) Enqueuer {
	return func(_ context.Context, id int64) error {
		*ids = append(*ids, id)
		return nil
	}
}

// TestRunDispatchesDueTasksInIDOrder covers the positive dispatch path: due
// enabled tasks are claimed and enqueued in id order, their next_run_at
// advanced per the schedule_type (interval and weekly_hourly); future and
// disabled rows are excluded, and every successful claim bumps claim_seq.
func TestRunDispatchesDueTasksInIDOrder(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-2 * time.Hour)
	future := fixedNow.Add(2 * time.Hour)
	store.Seed(1, "a", "interval", taskStatusEnabled, int64Ptr(3600), nil, nil, past)
	store.Seed(2, "b", "interval", taskStatusEnabled, int64Ptr(600), nil, nil, past)
	store.Seed(3, "c", "interval", taskStatusEnabled, int64Ptr(3600), nil, nil, future) // future: not due
	store.Seed(4, "d", "interval", 0, int64Ptr(3600), nil, nil, past)                   // disabled
	store.Seed(5, "e", "weekly_hourly", taskStatusEnabled, nil, strPtr("4"), strPtr("14"), past)

	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched))

	res, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Dispatched != 3 {
		t.Fatalf("result = %+v, want Dispatched=3", res)
	}
	want := []int64{1, 2, 5}
	if fmt.Sprint(dispatched) != fmt.Sprint(want) {
		t.Fatalf("dispatched = %v, want %v", dispatched, want)
	}

	// interval: next_run_at = now + interval_sec.
	_, nr1, _, seq1 := store.TaskAfter(1)
	if !nr1.Equal(fixedNow.Add(3600 * time.Second)) {
		t.Fatalf("task 1 next_run_at = %v, want now+3600s", nr1)
	}
	if seq1 != 1 {
		t.Fatalf("task 1 claim_seq = %d, want 1", seq1)
	}
	_, nr2, _, _ := store.TaskAfter(2)
	if !nr2.Equal(fixedNow.Add(600 * time.Second)) {
		t.Fatalf("task 2 next_run_at = %v, want now+600s", nr2)
	}
	// weekly_hourly: next full hour (Thu) with hour 14 → same-day 14:00.
	_, nr5, _, _ := store.TaskAfter(5)
	if !nr5.Equal(time.Date(2026, 9, 24, 14, 0, 0, 0, time.UTC)) {
		t.Fatalf("task 5 next_run_at = %v, want Thu 14:00", nr5)
	}
	// Excluded rows were not advanced.
	_, nr3, _, seq3 := store.TaskAfter(3)
	if !nr3.Equal(future) || seq3 != 0 {
		t.Fatalf("task 3 next_run_at = %v claim_seq = %d, want unchanged future/0", nr3, seq3)
	}
	_, nr4, _, seq4 := store.TaskAfter(4)
	if !nr4.Equal(past) || seq4 != 0 {
		t.Fatalf("task 4 next_run_at = %v claim_seq = %d, want unchanged past/0", nr4, seq4)
	}
}

// TestRunLimitBounds covers the --limit option: a smaller limit dispatches at
// most that many rows (lowest ids first), the legal upper bound 1000 is
// accepted, and out-of-range limits fail closed.
func TestRunLimitBounds(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour)
	for id := int64(1); id <= 5; id++ {
		store.Seed(id, fmt.Sprintf("t%d", id), "interval", taskStatusEnabled, int64Ptr(300), nil, nil, past)
	}

	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched))
	res, err := svc.Run(context.Background(), 2)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Dispatched != 2 {
		t.Fatalf("Dispatched = %d, want 2", res.Dispatched)
	}
	if fmt.Sprint(dispatched) != fmt.Sprint([]int64{1, 2}) {
		t.Fatalf("dispatched = %v, want [1 2]", dispatched)
	}

	// Legal upper bound 1000 dispatches all remaining due rows.
	var rest []int64
	svc2 := newTestService(store, recordingEnqueuer(&rest))
	res2, err := svc2.Run(context.Background(), MaxLimit)
	if err != nil {
		t.Fatalf("Run(MaxLimit) returned error: %v", err)
	}
	if res2.Dispatched != 3 {
		t.Fatalf("Dispatched(MaxLimit) = %d, want 3", res2.Dispatched)
	}
	if fmt.Sprint(rest) != fmt.Sprint([]int64{3, 4, 5}) {
		t.Fatalf("dispatched(MaxLimit) = %v, want [3 4 5]", rest)
	}

	for _, lim := range []int{0, -1, 1001} {
		svc3 := newTestService(NewMemoryStore(), recordingEnqueuer(&[]int64{}))
		_, err := svc3.Run(context.Background(), lim)
		if !errors.Is(err, ErrInvalidLimit) {
			t.Fatalf("limit %d: Run error = %v, want ErrInvalidLimit", lim, err)
		}
	}
}

// TestMemoryStoreClaimConditional covers the claim guard directly: Claim only
// advances a row whose next_run_at still equals the value the caller read; a
// stale reader retrying with the same old snapshot re-claims nothing.
func TestMemoryStoreClaimConditional(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour)
	store.Seed(1, "a", "interval", taskStatusEnabled, int64Ptr(300), nil, nil, past)

	nextRunAt := fixedNow.Add(300 * time.Second)
	claimed, err := store.Claim(context.Background(), 1, past, fixedNow, nextRunAt)
	if err != nil || !claimed {
		t.Fatalf("first claim = %v/%v, want true", claimed, err)
	}
	// Stale reader retries with the same old snapshot: must not re-claim.
	claimed, err = store.Claim(context.Background(), 1, past, fixedNow, nextRunAt)
	if err != nil {
		t.Fatalf("stale claim returned error: %v", err)
	}
	if claimed {
		t.Fatalf("stale claim succeeded, want false (already advanced)")
	}
	// A missing row is a 0-row update, never an error.
	claimed, err = store.Claim(context.Background(), 999, past, fixedNow, nextRunAt)
	if err != nil || claimed {
		t.Fatalf("claim of missing row = %v/%v, want false/nil", claimed, err)
	}
}

// TestRunSkipsUnclaimedRow covers the command-level skip: when the store's
// claim reports the row was already advanced by a concurrent scan (false), the
// command enqueues nothing and does not count it as dispatched.
func TestRunSkipsUnclaimedRow(t *testing.T) {
	store := &neverClaimStore{rows: []DueTask{{ID: 7, Name: "x", ScheduleType: "interval", IntervalSec: int64Ptr(300), NextRunAt: fixedNow}}}
	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched))
	res, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Dispatched != 0 || len(dispatched) != 0 {
		t.Fatalf("Dispatched = %d (%v), want 0", res.Dispatched, dispatched)
	}
}

// neverClaimStore returns one due row but never claims it (simulating a row
// already advanced by a concurrent scan between selection and claim).
type neverClaimStore struct {
	rows []DueTask
}

func (n *neverClaimStore) DueTasks(context.Context, time.Time, int) ([]DueTask, error) {
	return n.rows, nil
}
func (n *neverClaimStore) Claim(context.Context, int64, time.Time, time.Time, time.Time) (bool, error) {
	return false, nil
}

// TestRunSecondPassDoesNotRedispatch covers the end-to-end replay: after one
// successful pass advances next_run_at, a second pass (same clock) selects
// nothing and dispatches nothing.
func TestRunSecondPassDoesNotRedispatch(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour)
	store.Seed(1, "a", "interval", taskStatusEnabled, int64Ptr(300), nil, nil, past)

	var first, second []int64
	svc := newTestService(store, recordingEnqueuer(&first))
	if _, err := svc.Run(context.Background(), DefaultLimit); err != nil {
		t.Fatalf("first Run error: %v", err)
	}
	svc.enqueue = recordingEnqueuer(&second)
	res, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("second Run error: %v", err)
	}
	if res.Dispatched != 0 || len(second) != 0 {
		t.Fatalf("second pass dispatched %d (%v), want 0", res.Dispatched, second)
	}
}

// TestRunSummaryMatchesV11Output pins the v11 command output line.
func TestRunSummaryMatchesV11Output(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour)
	store.Seed(1, "a", "interval", taskStatusEnabled, int64Ptr(300), nil, nil, past)

	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched))
	res, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	got := res.Summary()
	want := "已投递 1 个到期的自定义定时任务"
	if got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
}

// TestRunEmptySelectionSucceeds covers the "nothing to do" success path: an
// empty due selection succeeds with Dispatched=0 and never calls the enqueuer
// (even with a nil enqueuer).
func TestRunEmptySelectionSucceeds(t *testing.T) {
	store := NewMemoryStore()
	future := fixedNow.Add(1 * time.Hour)
	store.Seed(1, "a", "interval", taskStatusEnabled, int64Ptr(300), nil, nil, future)

	svc := newTestService(store, nil)
	res, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Dispatched != 0 {
		t.Fatalf("result = %+v, want Dispatched=0", res)
	}
}

// TestRunNilStoreFailsClosed: a missing store is a visible failure.
func TestRunNilStoreFailsClosed(t *testing.T) {
	svc := newTestService(nil, recordingEnqueuer(&[]int64{}))
	_, err := svc.Run(context.Background(), DefaultLimit)
	if !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("Run error = %v, want ErrStoreUnavailable", err)
	}
}

// TestRunStoreErrorPropagates: a failed due selection surfaces verbatim.
func TestRunStoreErrorPropagates(t *testing.T) {
	boom := errors.New("custom_schedule_task table unreachable")
	svc := newTestService(errStore{err: boom}, recordingEnqueuer(&[]int64{}))
	_, err := svc.Run(context.Background(), DefaultLimit)
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want wrapped %v", err, boom)
	}
}

// TestRunNilEnqueuerFailsClosed: when there is due work but no enqueuer, the
// command reports ErrEnqueueUnavailable instead of a false "已投递 N 个", and
// must not advance the row's next_run_at (no job would ever be delivered).
func TestRunNilEnqueuerFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour)
	store.Seed(1, "a", "interval", taskStatusEnabled, int64Ptr(300), nil, nil, past)

	svc := newTestService(store, nil)
	res, err := svc.Run(context.Background(), DefaultLimit)
	if !errors.Is(err, ErrEnqueueUnavailable) {
		t.Fatalf("Run error = %v, want ErrEnqueueUnavailable", err)
	}
	if res.Dispatched != 0 {
		t.Fatalf("Dispatched = %d, want 0", res.Dispatched)
	}
	// The claim must not have happened (next_run_at unchanged), so a later
	// wiring fix re-dispatches the same row rather than silently dropping it.
	_, nr, _, seq := store.TaskAfter(1)
	if !nr.Equal(past) || seq != 0 {
		t.Fatalf("task 1 next_run_at = %v claim_seq = %d, want unchanged %v/0 (no claim before enqueue)", nr, seq, past)
	}
}

// TestRunEnqueueFailureFailsClosed: a failed dispatch is a visible failure
// that reports how many were dispatched before it, never a false success.
func TestRunEnqueueFailureFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour)
	for id := int64(1); id <= 3; id++ {
		store.Seed(id, fmt.Sprintf("t%d", id), "interval", taskStatusEnabled, int64Ptr(300), nil, nil, past)
	}

	boom := errors.New("valkey down")
	failOn := int64(3)
	enq := func(_ context.Context, id int64) error {
		if id == failOn {
			return boom
		}
		return nil
	}
	svc := newTestService(store, enq)

	res, err := svc.Run(context.Background(), DefaultLimit)
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want wrapped %v", err, boom)
	}
	if res.Dispatched != 2 {
		t.Fatalf("Dispatched = %d, want 2 (ids 1 and 2 succeeded before 3 failed)", res.Dispatched)
	}
	if !strings.Contains(err.Error(), "task 3") {
		t.Fatalf("error %q should identify the failing task", err)
	}
}

// TestRunClaimErrorPropagates: a failed claim surfaces verbatim.
func TestRunClaimErrorPropagates(t *testing.T) {
	boom := errors.New("claim update failed")
	store := &claimErrStore{err: boom, rows: []DueTask{{ID: 1, Name: "a", ScheduleType: "interval", IntervalSec: int64Ptr(300), NextRunAt: fixedNow}}}
	svc := newTestService(store, recordingEnqueuer(&[]int64{}))
	_, err := svc.Run(context.Background(), DefaultLimit)
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want wrapped %v", err, boom)
	}
}

// claimErrStore returns one due row then fails Claim.
type claimErrStore struct {
	err  error
	rows []DueTask
}

func (c *claimErrStore) DueTasks(context.Context, time.Time, int) ([]DueTask, error) {
	return c.rows, nil
}
func (c *claimErrStore) Claim(context.Context, int64, time.Time, time.Time, time.Time) (bool, error) {
	return false, c.err
}

// TestRunUnknownScheduleTypeFailsClosed: an unknown schedule_type is dirty
// data — the command fails visibly (never silently skips the row) and must not
// claim or enqueue it.
func TestRunUnknownScheduleTypeFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour)
	store.Seed(1, "a", "not_a_real_type", taskStatusEnabled, nil, nil, nil, past)

	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched))
	res, err := svc.Run(context.Background(), DefaultLimit)
	if err == nil {
		t.Fatalf("Run error = nil, want error for unknown schedule_type")
	}
	if res.Dispatched != 0 || len(dispatched) != 0 {
		t.Fatalf("Dispatched = %d (%v), want 0", res.Dispatched, dispatched)
	}
	// The row must not be advanced.
	_, nr, _, seq := store.TaskAfter(1)
	if !nr.Equal(past) || seq != 0 {
		t.Fatalf("task 1 next_run_at = %v claim_seq = %d, want unchanged %v/0", nr, seq, past)
	}
}
