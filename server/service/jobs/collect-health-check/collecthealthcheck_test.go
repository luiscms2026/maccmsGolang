package collecthealthcheck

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

func newTestService(store Store, enqueue Enqueuer, interval IntervalHours) *Service {
	s := New(store, enqueue, interval)
	s.now = func() time.Time { return fixedNow }
	return s
}

// errStore fails every DueIDs call with a fixed error, for the store-failure
// negative case.
type errStore struct{ err error }

func (e errStore) DueIDs(context.Context, string) ([]int64, error) { return nil, e.err }

// recordingEnqueuer appends the dispatched ids in order.
func recordingEnqueuer(ids *[]int64) Enqueuer {
	return func(_ context.Context, id int64) error {
		*ids = append(*ids, id)
		return nil
	}
}

// intervalConst is a fixed interval provider.
func intervalConst(h int) IntervalHours {
	return func(context.Context) (int, error) { return h, nil }
}

// TestRunSelectsNullAndStaleDispatchesNullFirst covers the positive path: a
// never-checked row (NULL) and a stale-checked row are both due and dispatched
// in NULL-first order; a fresh row is excluded.
func TestRunSelectsNullAndStaleDispatchesNullFirst(t *testing.T) {
	store := NewMemoryStore()
	stale := fixedNow.Add(-2 * time.Hour).Format(timeLayout)
	fresh := fixedNow.Add(-30 * time.Minute).Format(timeLayout)
	store.Seed(1, nil) // never checked
	store.Seed(2, &stale)
	store.Seed(3, &fresh) // fresh: not due with interval 1h

	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched), intervalConst(1))

	res, err := svc.Run(context.Background())
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Dispatched != 2 || res.IntervalHours != 1 {
		t.Fatalf("result = %+v, want Dispatched=2 IntervalHours=1", res)
	}
	want := []int64{1, 2} // NULL (1) before stale (2); fresh (3) excluded
	if len(dispatched) != len(want) {
		t.Fatalf("dispatched = %v, want %v", dispatched, want)
	}
	for i := range want {
		if dispatched[i] != want[i] {
			t.Fatalf("dispatched = %v, want %v", dispatched, want)
		}
	}
}

// TestRunSummaryMatchesV11Output pins the v11 command output line.
func TestRunSummaryMatchesV11Output(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(7, nil)
	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched), intervalConst(6))

	res, err := svc.Run(context.Background())
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	got := res.Summary()
	want := "已投递 1 个到期未检测的资源站健康检测任务（间隔 6 小时）"
	if got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
}

// TestRunStaleOrderingOldestFirst pins the ORDER BY checked_at ASC selection:
// among stale rows the oldest checked_at is dispatched first.
func TestRunStaleOrderingOldestFirst(t *testing.T) {
	store := NewMemoryStore()
	a := fixedNow.Add(-3 * time.Hour).Format(timeLayout)
	b := fixedNow.Add(-5 * time.Hour).Format(timeLayout)
	store.Seed(10, &a) // newer stale
	store.Seed(11, &b) // older stale

	var dispatched []int64
	svc := newTestService(store, recordingEnqueuer(&dispatched), intervalConst(1))

	if _, err := svc.Run(context.Background()); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	want := []int64{11, 10} // oldest checked_at first
	if fmt.Sprint(dispatched) != fmt.Sprint(want) {
		t.Fatalf("dispatched = %v, want %v", dispatched, want)
	}
}

// TestRunEmptySelectionSucceeds covers the "nothing to do" success path: an
// empty due selection succeeds with Dispatched=0 and never calls the enqueuer
// (even with a nil enqueuer — no work means no missing-enqueuer failure).
func TestRunEmptySelectionSucceeds(t *testing.T) {
	store := NewMemoryStore()
	fresh := fixedNow.Add(-30 * time.Minute).Format(timeLayout)
	store.Seed(1, &fresh)

	svc := newTestService(store, nil, intervalConst(1))
	res, err := svc.Run(context.Background())
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Dispatched != 0 {
		t.Fatalf("Dispatched = %d, want 0", res.Dispatched)
	}
}

// TestRunNilIntervalFailsClosed: a missing config provider is a visible
// failure, never a guessed default.
func TestRunNilIntervalFailsClosed(t *testing.T) {
	svc := newTestService(NewMemoryStore(), recordingEnqueuer(&[]int64{}), nil)
	_, err := svc.Run(context.Background())
	if !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("Run error = %v, want ErrConfigUnavailable", err)
	}
}

// TestRunIntervalErrorPropagates: a config read failure surfaces verbatim.
func TestRunIntervalErrorPropagates(t *testing.T) {
	boom := errors.New("config db down")
	svc := newTestService(NewMemoryStore(), recordingEnqueuer(&[]int64{}), func(context.Context) (int, error) {
		return 0, boom
	})
	_, err := svc.Run(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want wrapped %v", err, boom)
	}
}

// TestRunInvalidIntervalFailsClosed: an out-of-range interval (0, negative,
// over 168) is a visible failure rather than a silent sweep or no-op.
func TestRunInvalidIntervalFailsClosed(t *testing.T) {
	for _, h := range []int{0, -1, 169} {
		svc := newTestService(NewMemoryStore(), recordingEnqueuer(&[]int64{}), intervalConst(h))
		_, err := svc.Run(context.Background())
		if !errors.Is(err, ErrInvalidInterval) {
			t.Fatalf("interval %d: Run error = %v, want ErrInvalidInterval", h, err)
		}
	}
}

// TestRunNilStoreFailsClosed: a missing store is a visible failure.
func TestRunNilStoreFailsClosed(t *testing.T) {
	svc := newTestService(nil, recordingEnqueuer(&[]int64{}), intervalConst(1))
	_, err := svc.Run(context.Background())
	if !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("Run error = %v, want ErrStoreUnavailable", err)
	}
}

// TestRunStoreErrorPropagates: a failed due selection surfaces verbatim.
func TestRunStoreErrorPropagates(t *testing.T) {
	boom := errors.New("collect table unreachable")
	svc := newTestService(errStore{err: boom}, recordingEnqueuer(&[]int64{}), intervalConst(1))
	_, err := svc.Run(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want wrapped %v", err, boom)
	}
}

// TestRunNilEnqueuerFailsClosed: when there is due work but no enqueuer, the
// command reports ErrEnqueueUnavailable instead of a false "已投递 N 个".
func TestRunNilEnqueuerFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(1, nil)
	svc := newTestService(store, nil, intervalConst(1))
	res, err := svc.Run(context.Background())
	if !errors.Is(err, ErrEnqueueUnavailable) {
		t.Fatalf("Run error = %v, want ErrEnqueueUnavailable", err)
	}
	if res.Dispatched != 0 {
		t.Fatalf("Dispatched = %d, want 0 before the failure", res.Dispatched)
	}
}

// TestRunEnqueueFailureFailsClosed: a failed dispatch is a visible failure
// that reports how many were dispatched before it, never a false success.
func TestRunEnqueueFailureFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(1, nil)
	store.Seed(2, nil)
	store.Seed(3, nil)

	boom := errors.New("valkey down")
	failOn := int64(3)
	enq := func(_ context.Context, id int64) error {
		if id == failOn {
			return boom
		}
		return nil
	}
	svc := newTestService(store, enq, intervalConst(1))

	res, err := svc.Run(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want wrapped %v", err, boom)
	}
	if res.Dispatched != 2 {
		t.Fatalf("Dispatched = %d, want 2 (ids 1 and 2 succeeded before 3 failed)", res.Dispatched)
	}
	if !strings.Contains(err.Error(), "collect_id 3") {
		t.Fatalf("error %q should identify the failing collect_id", err)
	}
}
