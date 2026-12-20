package collectdispatchdue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// fixedNow is the wall clock the tests pin the threshold to.
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)

// fixedNowStr is fixedNow in the v11 datetime layout.
var fixedNowStr = fixedNow.Format(timeLayout)

func strPtr(s string) *string { return &s }

func newTestService(store Store, enqueue Enqueuer) *Service {
	s := New(store, enqueue)
	s.now = func() time.Time { return fixedNow }
	return s
}

// errStore fails every Store call with a fixed error, for store-failure
// negative cases.
type errStore struct{ err error }

func (e errStore) DueSyncJobs(context.Context, string, int) ([]SyncJobRow, error) {
	return nil, e.err
}
func (e errStore) Claim(context.Context, int64, string, string, string) (bool, error) {
	return false, e.err
}
func (e errStore) ResetStuckCollectRuns(context.Context, string, string) (int, error) {
	return 0, e.err
}

// recordingEnqueuer appends the dispatched ids in order.
func recordingEnqueuer(ids *[]int64) Enqueuer {
	return func(_ context.Context, id int64) error {
		*ids = append(*ids, id)
		return nil
	}
}

// TestRunDispatchesDueJobsInIDOrder covers the positive dispatch path: due
// enabled non-federation rows are claimed and enqueued in id order, their
// next_run_at advanced by interval_sec; future, disabled and federation rows
// are excluded.
func TestRunDispatchesDueJobsInIDOrder(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-2 * time.Hour).Format(timeLayout)
	future := fixedNow.Add(2 * time.Hour).Format(timeLayout)
	store.SeedSyncJob(1, "feed_recent", 1, 300, strPtr(past))
	store.SeedSyncJob(2, "feed_recent", 1, 600, strPtr(past))
	store.SeedSyncJob(3, "feed_recent", 1, 900, strPtr(future))   // future: not due
	store.SeedSyncJob(4, "feed_recent", 0, 300, strPtr(past))     // disabled
	store.SeedSyncJob(5, federationJobType, 1, 300, strPtr(past)) // federation: excluded
	store.SeedSyncJob(6, "full_sync", 1, 120, nil)                // NULL next_run_at: not due

	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched))

	res, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Dispatched != 2 || res.ResetRuns != 0 {
		t.Fatalf("result = %+v, want Dispatched=2 ResetRuns=0", res)
	}
	want := []int64{1, 2}
	if fmt.Sprint(dispatched) != fmt.Sprint(want) {
		t.Fatalf("dispatched = %v, want %v", dispatched, want)
	}

	_, nr1, _ := store.SyncJobAfter(1)
	if nr1 == nil || *nr1 != fixedNow.Add(300*time.Second).Format(timeLayout) {
		t.Fatalf("job 1 next_run_at = %v, want now+300s", nr1)
	}
	_, nr2, _ := store.SyncJobAfter(2)
	if nr2 == nil || *nr2 != fixedNow.Add(600*time.Second).Format(timeLayout) {
		t.Fatalf("job 2 next_run_at = %v, want now+600s", nr2)
	}
	// Excluded rows were not advanced.
	_, nr3, _ := store.SyncJobAfter(3)
	if nr3 == nil || *nr3 != future {
		t.Fatalf("job 3 next_run_at = %v, want unchanged %q", nr3, future)
	}
}

// TestRunLimitBounds covers the --limit option: a smaller limit dispatches at
// most that many rows (lowest ids first), and out-of-range limits fail closed.
func TestRunLimitBounds(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour).Format(timeLayout)
	for id := int64(1); id <= 5; id++ {
		store.SeedSyncJob(id, "feed_recent", 1, 300, strPtr(past))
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

	for _, lim := range []int{0, -1, 1001} {
		svc2 := newTestService(NewMemoryStore(), recordingEnqueuer(&[]int64{}))
		_, err := svc2.Run(context.Background(), lim)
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
	past := fixedNow.Add(-1 * time.Hour).Format(timeLayout)
	store.SeedSyncJob(1, "feed_recent", 1, 300, strPtr(past))

	nextRunAt := fixedNow.Add(300 * time.Second).Format(timeLayout)
	claimed, err := store.Claim(context.Background(), 1, past, fixedNowStr, nextRunAt)
	if err != nil || !claimed {
		t.Fatalf("first claim = %v/%v, want true", claimed, err)
	}
	// Stale reader retries with the same old snapshot: must not re-claim.
	claimed, err = store.Claim(context.Background(), 1, past, fixedNowStr, nextRunAt)
	if err != nil {
		t.Fatalf("stale claim returned error: %v", err)
	}
	if claimed {
		t.Fatalf("stale claim succeeded, want false (already advanced)")
	}
	// A missing row is a 0-row update, never an error.
	claimed, err = store.Claim(context.Background(), 999, past, fixedNowStr, nextRunAt)
	if err != nil || claimed {
		t.Fatalf("claim of missing row = %v/%v, want false/nil", claimed, err)
	}
}

// TestRunSkipsUnclaimedRow covers the command-level skip: when the store's
// claim reports the row was already advanced by a concurrent scan (false), the
// command enqueues nothing and does not count it as dispatched.
func TestRunSkipsUnclaimedRow(t *testing.T) {
	store := &neverClaimStore{rows: []SyncJobRow{{ID: 7, NextRunAt: fixedNowStr, IntervalSec: 300}}}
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
	rows []SyncJobRow
}

func (n *neverClaimStore) DueSyncJobs(context.Context, string, int) ([]SyncJobRow, error) {
	return n.rows, nil
}
func (n *neverClaimStore) Claim(context.Context, int64, string, string, string) (bool, error) {
	return false, nil
}
func (n *neverClaimStore) ResetStuckCollectRuns(context.Context, string, string) (int, error) {
	return 0, nil
}

// TestRunSecondPassDoesNotRedispatch covers the end-to-end replay: after one
// successful pass advances next_run_at, a second pass (same clock) selects
// nothing and dispatches nothing.
func TestRunSecondPassDoesNotRedispatch(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour).Format(timeLayout)
	store.SeedSyncJob(1, "feed_recent", 1, 300, strPtr(past))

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

// TestRunWatchdogResetsStuckRuns covers the watchdog: running runs older than
// 30 minutes are flipped to failed with the fixed message and a fresh
// updated_at; fresh running runs and non-running runs are untouched.
func TestRunWatchdogResetsStuckRuns(t *testing.T) {
	store := NewMemoryStore()
	stale := fixedNow.Add(-40 * time.Minute).Format(timeLayout)
	fresh := fixedNow.Add(-10 * time.Minute).Format(timeLayout)
	store.SeedCollectRun(1, collectRunStatusRunning, stale) // stuck
	store.SeedCollectRun(2, collectRunStatusRunning, fresh) // still fresh
	store.SeedCollectRun(3, collectRunStatusDone, stale)    // not running
	store.SeedCollectRun(4, collectRunStatusFailed, stale)  // already terminal

	svc := newTestService(store, recordingEnqueuer(&[]int64{}))
	res, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.ResetRuns != 1 {
		t.Fatalf("ResetRuns = %d, want 1", res.ResetRuns)
	}
	st, lastErr, upd := store.CollectRunAfter(1)
	if st != collectRunStatusFailed {
		t.Fatalf("run 1 status = %d, want failed(3)", st)
	}
	if lastErr == nil || *lastErr != watchdogMessage {
		t.Fatalf("run 1 last_error = %v, want watchdog message", lastErr)
	}
	if upd != fixedNowStr {
		t.Fatalf("run 1 updated_at = %q, want %q", upd, fixedNowStr)
	}
	// Untouched rows keep their status.
	for id, wantStatus := range map[int64]int{2: collectRunStatusRunning, 3: collectRunStatusDone, 4: collectRunStatusFailed} {
		st, _, _ := store.CollectRunAfter(id)
		if st != wantStatus {
			t.Fatalf("run %d status = %d, want %d", id, st, wantStatus)
		}
	}
}

// TestRunSummaryMatchesV11Output pins the two v11 command output lines.
func TestRunSummaryMatchesV11Output(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour).Format(timeLayout)
	stale := fixedNow.Add(-40 * time.Minute).Format(timeLayout)
	store.SeedSyncJob(1, "feed_recent", 1, 300, strPtr(past))
	store.SeedCollectRun(9, collectRunStatusRunning, stale)

	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched))
	res, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	got := res.Summary()
	want := "已投递 1 个到期的外部数据源同步任务\n看门狗已重置 1 条卡死超过 30 分钟的采集运行记录"
	if got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
}

// TestRunEmptySelectionSucceeds covers the "nothing to do" success path: an
// empty due selection and no stuck runs succeed with Dispatched=0/ResetRuns=0
// and never call the enqueuer (even with a nil enqueuer).
func TestRunEmptySelectionSucceeds(t *testing.T) {
	store := NewMemoryStore()
	future := fixedNow.Add(1 * time.Hour).Format(timeLayout)
	store.SeedSyncJob(1, "feed_recent", 1, 300, strPtr(future))

	svc := newTestService(store, nil)
	res, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Dispatched != 0 || res.ResetRuns != 0 {
		t.Fatalf("result = %+v, want Dispatched=0 ResetRuns=0", res)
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
	boom := errors.New("ext_sync_job table unreachable")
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
	past := fixedNow.Add(-1 * time.Hour).Format(timeLayout)
	store.SeedSyncJob(1, "feed_recent", 1, 300, strPtr(past))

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
	_, nr, _ := store.SyncJobAfter(1)
	if nr == nil || *nr != past {
		t.Fatalf("job 1 next_run_at = %v, want unchanged %q (no claim before enqueue)", nr, past)
	}
}

// TestRunEnqueueFailureFailsClosed: a failed dispatch is a visible failure
// that reports how many were dispatched before it, never a false success.
func TestRunEnqueueFailureFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	past := fixedNow.Add(-1 * time.Hour).Format(timeLayout)
	for id := int64(1); id <= 3; id++ {
		store.SeedSyncJob(id, "feed_recent", 1, 300, strPtr(past))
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
	if !strings.Contains(err.Error(), "sync job 3") {
		t.Fatalf("error %q should identify the failing sync job", err)
	}
}

// TestRunClaimErrorPropagates: a failed claim surfaces verbatim.
func TestRunClaimErrorPropagates(t *testing.T) {
	boom := errors.New("claim update failed")
	store := &claimErrStore{err: boom, rows: []SyncJobRow{{ID: 1, NextRunAt: fixedNowStr, IntervalSec: 300}}}
	svc := newTestService(store, recordingEnqueuer(&[]int64{}))
	_, err := svc.Run(context.Background(), DefaultLimit)
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want wrapped %v", err, boom)
	}
}

// claimErrStore returns one due row then fails Claim.
type claimErrStore struct {
	err  error
	rows []SyncJobRow
}

func (c *claimErrStore) DueSyncJobs(context.Context, string, int) ([]SyncJobRow, error) {
	return c.rows, nil
}
func (c *claimErrStore) Claim(context.Context, int64, string, string, string) (bool, error) {
	return false, c.err
}
func (c *claimErrStore) ResetStuckCollectRuns(context.Context, string, string) (int, error) {
	return 0, nil
}

// TestRunWatchdogErrorPropagates: a failed watchdog reset surfaces verbatim
// after the dispatch part, preserving the dispatched count.
func TestRunWatchdogErrorPropagates(t *testing.T) {
	boom := errors.New("collect_run table unreachable")
	store := &watchdogErrStore{err: boom, rows: []SyncJobRow{{ID: 1, NextRunAt: fixedNowStr, IntervalSec: 300}}}
	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched))
	res, err := svc.Run(context.Background(), DefaultLimit)
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want wrapped %v", err, boom)
	}
	if res.Dispatched != 1 {
		t.Fatalf("Dispatched = %d, want 1 (dispatch succeeded before watchdog failed)", res.Dispatched)
	}
}

// watchdogErrStore succeeds due selection + claim, then fails the watchdog.
type watchdogErrStore struct {
	err  error
	rows []SyncJobRow
}

func (w *watchdogErrStore) DueSyncJobs(context.Context, string, int) ([]SyncJobRow, error) {
	return w.rows, nil
}
func (w *watchdogErrStore) Claim(_ context.Context, _ int64, _, _, _ string) (bool, error) {
	return true, nil
}
func (w *watchdogErrStore) ResetStuckCollectRuns(context.Context, string, string) (int, error) {
	return 0, w.err
}
