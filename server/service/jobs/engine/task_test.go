package engine

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"
)

// memRepo is a synthetic in-memory Repository for the task engine. It is
// mutex-protected so the concurrent-trigger test exercises real goroutine
// interleaving without data races; the same guarantees (atomic Insert against
// the key's single active slot, conditional Transition, overdue sweep) are the
// contract a GORM adapter must reproduce with row locks / partial unique
// indexes and affected-row checks.
type memRepo struct {
	mu   sync.Mutex
	seq  int64
	runs map[int64]Run
}

func newMemRepo() *memRepo {
	return &memRepo{runs: map[int64]Run{}}
}

func (r *memRepo) Insert(_ context.Context, key string, actor uint, status Status, now time.Time) (Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, run := range r.runs {
		if run.Key == key && run.Status.Active() {
			return Run{}, ErrTaskAlreadyActive
		}
	}
	r.seq++
	run := Run{ID: r.seq, Key: key, Status: status, Actor: actor}
	if status == Running {
		run.StartedAt = now
	}
	r.runs[r.seq] = run
	return run, nil
}

func (r *memRepo) Transition(_ context.Context, runID int64, from, to Status, now time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[runID]
	if !ok || run.Status != from {
		return false, nil
	}
	run.Status = to
	if from == Queued && to == Running {
		run.StartedAt = now
	}
	if to == Done || to == Failed {
		run.FinishedAt = now
	}
	r.runs[runID] = run
	return true, nil
}

func (r *memRepo) RecoverOverdue(_ context.Context, key string, deadline, now time.Time) ([]Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Run
	for id, run := range r.runs {
		if run.Key == key && run.Status == Running && !run.StartedAt.After(deadline) {
			run.Status = Failed
			run.FinishedAt = now
			r.runs[id] = run
			out = append(out, run)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *memRepo) Get(_ context.Context, runID int64) (Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[runID]
	if !ok {
		return Run{}, ErrRunNotFound
	}
	return run, nil
}

func (r *memRepo) ListByKey(_ context.Context, key string) ([]Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Run
	for _, run := range r.runs {
		if run.Key == key {
			out = append(out, run)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func ctx() context.Context { return context.Background() }

// fixedClock returns a Service pinned to t for deterministic timestamps.
func fixedClock(t time.Time) *Service {
	svc := New(newMemRepo())
	svc.now = func() time.Time { return t }
	return svc
}

func TestTriggerCreatesRunningRun(t *testing.T) {
	base := time.Unix(1700000000, 0)
	svc := fixedClock(base)
	run, err := svc.Trigger(ctx(), "key-a", 7)
	if err != nil {
		t.Fatalf("Trigger() err = %v, want nil", err)
	}
	if run.Status != Running {
		t.Fatalf("Trigger() status = %v, want running", run.Status)
	}
	if !run.StartedAt.Equal(base) {
		t.Fatalf("Trigger() StartedAt = %v, want %v", run.StartedAt, base)
	}
	if run.Actor != 7 {
		t.Fatalf("Trigger() Actor = %d, want 7", run.Actor)
	}
}

func TestTriggerConcurrentDedupe(t *testing.T) {
	svc := New(newMemRepo())
	const n = 50
	type result struct {
		run Run
		err error
	}
	results := make(chan result, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(actor uint) {
			defer wg.Done()
			run, err := svc.Trigger(ctx(), "shared", actor)
			results <- result{run: run, err: err}
		}(uint(i))
	}
	wg.Wait()
	close(results)

	var winners, losers int
	var winner Run
	for r := range results {
		if r.err == nil {
			winners++
			winner = r.run
		} else if errors.Is(r.err, ErrTaskAlreadyActive) {
			losers++
		} else {
			t.Fatalf("Trigger() unexpected err = %v", r.err)
		}
	}
	if winners != 1 {
		t.Fatalf("winners = %d, want exactly 1", winners)
	}
	if losers != n-1 {
		t.Fatalf("losers = %d, want %d", losers, n-1)
	}
	if winner.Status != Running {
		t.Fatalf("winner status = %v, want running", winner.Status)
	}
	if Code(ErrTaskAlreadyActive) != CodeTaskAlreadyActive {
		t.Fatalf("Code(ErrTaskAlreadyActive) = %q", Code(ErrTaskAlreadyActive))
	}
	// Exactly one run row exists for the key.
	runs, err := svc.ListByKey(ctx(), "shared")
	if err != nil {
		t.Fatalf("ListByKey() err = %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("ListByKey() len = %d, want 1", len(runs))
	}
}

func TestTriggerSecondSequentialReturnsAlreadyActive(t *testing.T) {
	svc := fixedClock(time.Unix(1700000000, 0))
	if _, err := svc.Trigger(ctx(), "key-a", 1); err != nil {
		t.Fatalf("first Trigger() err = %v", err)
	}
	_, err := svc.Trigger(ctx(), "key-a", 2)
	if !errors.Is(err, ErrTaskAlreadyActive) {
		t.Fatalf("second Trigger() err = %v, want ErrTaskAlreadyActive", err)
	}
	if Code(err) != CodeTaskAlreadyActive {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeTaskAlreadyActive)
	}
}

func TestEnqueueThenStartLifecycle(t *testing.T) {
	base := time.Unix(1700000000, 0)
	svc := fixedClock(base)
	run, err := svc.Enqueue(ctx(), "key-b", 3)
	if err != nil {
		t.Fatalf("Enqueue() err = %v", err)
	}
	if run.Status != Queued {
		t.Fatalf("Enqueue() status = %v, want queued", run.Status)
	}
	if !run.StartedAt.IsZero() {
		t.Fatalf("Enqueue() StartedAt = %v, want zero", run.StartedAt)
	}

	applied, err := svc.Start(ctx(), run.ID)
	if err != nil {
		t.Fatalf("Start() err = %v", err)
	}
	if !applied {
		t.Fatalf("Start() applied = false, want true")
	}
	got, err := svc.Get(ctx(), run.ID)
	if err != nil {
		t.Fatalf("Get() err = %v", err)
	}
	if got.Status != Running || !got.StartedAt.Equal(base) {
		t.Fatalf("after Start: status=%v StartedAt=%v, want running/%v", got.Status, got.StartedAt, base)
	}

	// Re-claim is a no-op (already running).
	applied, err = svc.Start(ctx(), run.ID)
	if err != nil {
		t.Fatalf("second Start() err = %v", err)
	}
	if applied {
		t.Fatalf("second Start() applied = true, want false")
	}
}

func TestStartNonQueuedNoOp(t *testing.T) {
	svc := fixedClock(time.Unix(1700000000, 0))
	run, _ := svc.Trigger(ctx(), "key-c", 1)
	applied, err := svc.Start(ctx(), run.ID)
	if err != nil {
		t.Fatalf("Start() err = %v", err)
	}
	if applied {
		t.Fatalf("Start() on running run applied = true, want false")
	}
	applied, err = svc.Start(ctx(), 9999)
	if err != nil {
		t.Fatalf("Start() missing err = %v", err)
	}
	if applied {
		t.Fatalf("Start() on missing run applied = true, want false")
	}
}

func TestMarkDoneThenLateCallbacksDoNotRewind(t *testing.T) {
	svc := fixedClock(time.Unix(1700000000, 0))
	run, _ := svc.Trigger(ctx(), "key-d", 1)

	applied, err := svc.MarkDone(ctx(), run.ID)
	if err != nil || !applied {
		t.Fatalf("MarkDone() = (%v, %v), want (true, nil)", applied, err)
	}
	// Late failure callback must not rewind done.
	applied, err = svc.MarkFailed(ctx(), run.ID)
	if err != nil {
		t.Fatalf("late MarkFailed() err = %v", err)
	}
	if applied {
		t.Fatalf("late MarkFailed() applied = true, want false")
	}
	// Late success callback must not rewind done.
	applied, err = svc.MarkDone(ctx(), run.ID)
	if err != nil {
		t.Fatalf("late MarkDone() err = %v", err)
	}
	if applied {
		t.Fatalf("late MarkDone() applied = true, want false")
	}
	got, _ := svc.Get(ctx(), run.ID)
	if got.Status != Done {
		t.Fatalf("final status = %v, want done", got.Status)
	}
}

func TestMarkFailedThenLateDoneDoesNotRewind(t *testing.T) {
	svc := fixedClock(time.Unix(1700000000, 0))
	run, _ := svc.Trigger(ctx(), "key-e", 1)

	applied, err := svc.MarkFailed(ctx(), run.ID)
	if err != nil || !applied {
		t.Fatalf("MarkFailed() = (%v, %v), want (true, nil)", applied, err)
	}
	applied, err = svc.MarkDone(ctx(), run.ID)
	if err != nil {
		t.Fatalf("late MarkDone() err = %v", err)
	}
	if applied {
		t.Fatalf("late MarkDone() applied = true, want false")
	}
	got, _ := svc.Get(ctx(), run.ID)
	if got.Status != Failed {
		t.Fatalf("final status = %v, want failed", got.Status)
	}
	if got.FinishedAt.IsZero() {
		t.Fatalf("FinishedAt = zero, want set on failed")
	}
}

func TestRecoverOverdueMarksVisibleFailed(t *testing.T) {
	base := time.Unix(1700000000, 0)
	svc := fixedClock(base)
	run, _ := svc.Trigger(ctx(), "key-f", 1)

	// Advance the clock past the watchdog timeout: the run is now overdue.
	svc.now = func() time.Time { return base.Add(2 * time.Hour) }
	recovered, err := svc.RecoverOverdue(ctx(), "key-f", time.Hour)
	if err != nil {
		t.Fatalf("RecoverOverdue() err = %v", err)
	}
	if len(recovered) != 1 || recovered[0].ID != run.ID {
		t.Fatalf("RecoverOverdue() = %+v, want exactly the run %d", recovered, run.ID)
	}
	if recovered[0].Status != Failed {
		t.Fatalf("RecoverOverdue() status = %v, want failed", recovered[0].Status)
	}

	// The failure is visible via Get and ListByKey.
	got, err := svc.Get(ctx(), run.ID)
	if err != nil || got.Status != Failed {
		t.Fatalf("Get() = (%v, %v), want failed", got.Status, err)
	}
	runs, _ := svc.ListByKey(ctx(), "key-f")
	if len(runs) != 1 || runs[0].Status != Failed {
		t.Fatalf("ListByKey() = %+v, want one failed run", runs)
	}
}

func TestRecoverOverdueLeavesFreshRunning(t *testing.T) {
	base := time.Unix(1700000000, 0)
	svc := fixedClock(base)
	run, _ := svc.Trigger(ctx(), "key-g", 1)

	// Immediately after trigger the run is not overdue.
	recovered, err := svc.RecoverOverdue(ctx(), "key-g", time.Hour)
	if err != nil {
		t.Fatalf("RecoverOverdue() err = %v", err)
	}
	if len(recovered) != 0 {
		t.Fatalf("RecoverOverdue() = %+v, want none", recovered)
	}
	got, _ := svc.Get(ctx(), run.ID)
	if got.Status != Running {
		t.Fatalf("status = %v, want still running", got.Status)
	}
}

func TestRecoverOverdueIgnoresTerminal(t *testing.T) {
	base := time.Unix(1700000000, 0)
	svc := fixedClock(base)
	run, _ := svc.Trigger(ctx(), "key-h", 1)
	if _, err := svc.MarkDone(ctx(), run.ID); err != nil {
		t.Fatalf("MarkDone() err = %v", err)
	}
	svc.now = func() time.Time { return base.Add(2 * time.Hour) }
	recovered, err := svc.RecoverOverdue(ctx(), "key-h", time.Hour)
	if err != nil {
		t.Fatalf("RecoverOverdue() err = %v", err)
	}
	if len(recovered) != 0 {
		t.Fatalf("RecoverOverdue() = %+v, want none for terminal run", recovered)
	}
	got, _ := svc.Get(ctx(), run.ID)
	if got.Status != Done {
		t.Fatalf("status = %v, want done untouched", got.Status)
	}
}

func TestRecoverOverdueIsKeyScoped(t *testing.T) {
	base := time.Unix(1700000000, 0)
	svc := fixedClock(base)
	svc.Trigger(ctx(), "key-1", 1)
	svc.Trigger(ctx(), "key-2", 1)
	svc.now = func() time.Time { return base.Add(2 * time.Hour) }

	recovered, err := svc.RecoverOverdue(ctx(), "key-1", time.Hour)
	if err != nil {
		t.Fatalf("RecoverOverdue() err = %v", err)
	}
	if len(recovered) != 1 {
		t.Fatalf("RecoverOverdue(key-1) = %d runs, want 1", len(recovered))
	}
	other, _ := svc.ListByKey(ctx(), "key-2")
	if len(other) != 1 || other[0].Status != Running {
		t.Fatalf("key-2 runs = %+v, want one still-running", other)
	}
}

func TestGetMissingReturnsNotFound(t *testing.T) {
	svc := fixedClock(time.Unix(1700000000, 0))
	if _, err := svc.Get(ctx(), 9999); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("Get() err = %v, want ErrRunNotFound", err)
	}
	if Code(ErrRunNotFound) != CodeRunNotFound {
		t.Fatalf("Code(ErrRunNotFound) = %q", Code(ErrRunNotFound))
	}
}

func TestCodeUnknown(t *testing.T) {
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(unknown) = %q, want empty", got)
	}
}
