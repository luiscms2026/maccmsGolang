package progress

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestStatusHelpers(t *testing.T) {
	for s := Queued; s <= Cancelled; s++ {
		if !s.Valid() {
			t.Fatalf("Status(%d).Valid() = false, want true", s)
		}
	}
	if Status(-1).Valid() || Status(5).Valid() {
		t.Fatal("out-of-range status must be invalid")
	}
	if Queued.Terminal() || Running.Terminal() {
		t.Fatal("queued/running must not be terminal")
	}
	for _, s := range []Status{Done, Failed, Cancelled} {
		if !s.Terminal() {
			t.Fatalf("Status(%d).Terminal() = false, want true", s)
		}
	}
	want := map[Status]string{Queued: "queued", Running: "running", Done: "done", Failed: "failed", Cancelled: "cancelled"}
	for s, name := range want {
		if got := s.String(); got != name {
			t.Fatalf("Status(%d).String() = %q, want %q", s, got, name)
		}
	}
	if Status(9).String() != "unknown" {
		t.Fatalf("Status(9).String() = %q, want %q", Status(9).String(), "unknown")
	}
}

// memRepo is an in-memory Repository. It models exactly the rows this slice
// needs and, critically, reproduces the atomic conditional-update semantics of
// the v11 SQL guards under a mutex: an operation only applies when the row is
// in the matching state at the moment the lock is taken, and counters are
// bumped in place.
type memRepo struct {
	mu  sync.Mutex
	now time.Time
	// runs is keyed by run id.
	runs map[int64]*Run
}

func newMemRepo(now time.Time) *memRepo {
	return &memRepo{now: now, runs: map[int64]*Run{}}
}

// seed inserts a run with an explicit id so tests can drive exact ids.
func (m *memRepo) seed(r Run) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := r
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = m.now
	}
	if cp.UpdatedAt.IsZero() {
		cp.UpdatedAt = m.now
	}
	m.runs[r.ID] = &cp
}

func (m *memRepo) CompletePage(_ context.Context, runID int64, page, inserted, updated, skipped, failed int) (bool, Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.Status != Running || r.CurrentPage != page-1 {
		if ok {
			return false, r.Status, nil
		}
		return false, 0, nil
	}
	r.CurrentPage = page
	r.SuccessCount += inserted + updated
	r.SkippedCount += skipped
	r.FailedCount += failed
	if r.TotalPages > 0 && r.TotalPages <= page {
		r.Status = Done
	} else {
		r.Status = Running
	}
	r.UpdatedAt = m.now
	return true, r.Status, nil
}

func (m *memRepo) MarkFailed(_ context.Context, runID int64, message string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.Status != Running {
		return false, nil
	}
	r.Status = Failed
	r.LastError = message
	r.UpdatedAt = m.now
	return true, nil
}

func (m *memRepo) RecordTransientError(_ context.Context, runID int64, message string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.Status != Running {
		return false, nil
	}
	r.LastError = message
	r.UpdatedAt = m.now
	return true, nil
}

func (m *memRepo) SetTotalPages(_ context.Context, runID int64, totalPages int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[runID]; ok {
		r.TotalPages = totalPages
		r.UpdatedAt = m.now
	}
	return nil
}

func (m *memRepo) Status(_ context.Context, runID int64) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return 0, ErrNotFound
	}
	return r.Status, nil
}

// get is a test helper reading the stored run (not part of the interface).
func (m *memRepo) get(runID int64) Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[runID]; ok {
		return *r
	}
	return Run{}
}

func TestCompletePageAdvancesBreakpointOnce(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()
	repo.seed(Run{ID: 1, CollectID: 10, Status: Running, CurrentPage: 2})

	applied, err := svc.CompletePage(ctx, 1, 3, 4, 5, 6, 7)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if !applied {
		t.Fatal("first CompletePage(page=3) applied = false, want true")
	}
	got := repo.get(1)
	if got.CurrentPage != 3 {
		t.Fatalf("current_page = %d, want 3", got.CurrentPage)
	}
	// success = inserted+updated; the other two counters add directly.
	if got.SuccessCount != 9 || got.SkippedCount != 6 || got.FailedCount != 7 {
		t.Fatalf("counts = (%d,%d,%d), want (9,6,7)", got.SuccessCount, got.SkippedCount, got.FailedCount)
	}
	if got.Status != Running {
		t.Fatalf("status = %v, want running (total_pages still 0)", got.Status)
	}

	// Replay the same page: no double count.
	applied, err = svc.CompletePage(ctx, 1, 3, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("replay CompletePage() error = %v", err)
	}
	if applied {
		t.Fatal("replayed CompletePage(page=3) applied = true, want false")
	}
	got = repo.get(1)
	if got.CurrentPage != 3 || got.SuccessCount != 9 || got.SkippedCount != 6 || got.FailedCount != 7 {
		t.Fatalf("replay mutated run: %+v", got)
	}
}

func TestCompletePageDoneTransition(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()
	repo.seed(Run{ID: 1, CollectID: 10, Status: Running, CurrentPage: 4, TotalPages: 5})

	applied, err := svc.CompletePage(ctx, 1, 5, 1, 0, 0, 0)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if !applied {
		t.Fatal("CompletePage(page=5) applied = false, want true")
	}
	if got := repo.get(1); got.Status != Done {
		t.Fatalf("status = %v, want done after last page", got.Status)
	}
}

// TestCompletePageTotalPagesLessThanPageDone covers the `<` branch of the v11
// done CASE (`total_pages > 0 AND total_pages <= page`): a run that is still
// running but whose learned total_pages is smaller than the page being
// completed still flips to done (the `<=`, not just `==`, reaches done). This
// arises when total_pages is learned late — after current_page already reached
// it while total_pages was still 0 — so the done flip only happens on the next
// CompletePage, whose page number exceeds the under-reported total.
func TestCompletePageTotalPagesLessThanPageDone(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()
	// current_page=3 with total_pages=3: pages 1..3 already processed, and the
	// done CASE can only fire on a later CompletePage. page=4 > total_pages=3
	// exercises the `<` branch and must still reach done.
	repo.seed(Run{ID: 1, CollectID: 10, Status: Running, CurrentPage: 3, TotalPages: 3})

	applied, err := svc.CompletePage(ctx, 1, 4, 1, 0, 0, 0)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if !applied {
		t.Fatal("CompletePage(page=4) applied = false, want true")
	}
	if got := repo.get(1); got.Status != Done {
		t.Fatalf("status = %v, want done when total_pages(3) < page(4)", got.Status)
	}
}

func TestCompletePageTotalPagesZeroStaysRunning(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()
	repo.seed(Run{ID: 1, CollectID: 10, Status: Running, CurrentPage: 2})

	applied, err := svc.CompletePage(ctx, 1, 3, 1, 0, 0, 0)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if !applied {
		t.Fatal("CompletePage() applied = false, want true")
	}
	if got := repo.get(1); got.Status != Running {
		t.Fatalf("status = %v, want running when total_pages unknown (0)", got.Status)
	}
}

func TestCompletePageLatePageDoesNotRewindDone(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()
	repo.seed(Run{ID: 1, CollectID: 10, Status: Done, CurrentPage: 5, TotalPages: 5})

	// A late completion for an earlier page (or a replayed last page) arriving
	// after done must not revert the state or counters.
	applied, err := svc.CompletePage(ctx, 1, 2, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if applied {
		t.Fatal("CompletePage on done run applied = true, want false")
	}
	got := repo.get(1)
	if got.Status != Done || got.CurrentPage != 5 || got.SuccessCount != 0 {
		t.Fatalf("done run was rewound: %+v", got)
	}
}

// TestCompletePageStatusGuardTerminal exercises the status=running half of the
// completePage guard in isolation. The late-page test above drives a done run
// with current_page=5 receiving page=2, which is already rejected by the
// current_page=page-1 half (5 != 1). Here a terminal run still has
// current_page=2, so CompletePage(page=3) satisfies current_page=page-1 and
// would apply (rewinding the terminal state and double-counting) if the
// status=running half were dropped — v11 completePage() guards with
// `WHERE status=running AND current_page=page-1`, never a read-then-write.
func TestCompletePageStatusGuardTerminal(t *testing.T) {
	for _, st := range []Status{Done, Failed, Cancelled} {
		t.Run(st.String(), func(t *testing.T) {
			repo := newMemRepo(time.Now())
			svc := New(repo)
			ctx := context.Background()
			repo.seed(Run{ID: 1, CollectID: 10, Status: st, CurrentPage: 2, SuccessCount: 7, SkippedCount: 3, FailedCount: 2})

			applied, err := svc.CompletePage(ctx, 1, 3, 1, 1, 1, 1)
			if err != nil {
				t.Fatalf("CompletePage() error = %v", err)
			}
			if applied {
				t.Fatalf("CompletePage(%s, page=3) applied = true, want false", st)
			}
			got := repo.get(1)
			if got.Status != st || got.CurrentPage != 2 || got.SuccessCount != 7 || got.SkippedCount != 3 || got.FailedCount != 2 {
				t.Fatalf("terminal %s run was rewound/mutated: %+v", st, got)
			}
		})
	}
}

func TestCompletePageOutOfOrderPageSkipped(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()
	repo.seed(Run{ID: 1, CollectID: 10, Status: Running, CurrentPage: 2})

	// Page 4 completing while current_page=2 (page 3 not yet done) must not apply.
	applied, err := svc.CompletePage(ctx, 1, 4, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if applied {
		t.Fatal("out-of-order CompletePage(page=4) applied = true, want false")
	}
	got := repo.get(1)
	if got.CurrentPage != 2 || got.SuccessCount != 0 {
		t.Fatalf("out-of-order page mutated run: %+v", got)
	}
}

func TestCompletePageUnknownRun(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	applied, err := svc.CompletePage(context.Background(), 999, 1, 1, 0, 0, 0)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if applied {
		t.Fatal("CompletePage(unknown) applied = true, want false")
	}
}

func TestMarkFailedTerminalProtection(t *testing.T) {
	ctx := context.Background()

	t.Run("running transitions to failed", func(t *testing.T) {
		repo := newMemRepo(time.Now())
		svc := New(repo)
		repo.seed(Run{ID: 1, CollectID: 10, Status: Running})
		applied, err := svc.MarkFailed(ctx, 1, "timeout")
		if err != nil {
			t.Fatalf("MarkFailed() error = %v", err)
		}
		if !applied {
			t.Fatal("MarkFailed(running) applied = false, want true")
		}
		got := repo.get(1)
		if got.Status != Failed || got.LastError != "timeout" {
			t.Fatalf("run = %+v, want failed/timeout", got)
		}
	})

	// A late failure callback for an already-terminal run must not rewind it.
	for _, st := range []Status{Done, Failed, Cancelled} {
		t.Run("late callback on "+st.String(), func(t *testing.T) {
			repo := newMemRepo(time.Now())
			svc := New(repo)
			repo.seed(Run{ID: 1, CollectID: 10, Status: st, LastError: "old"})
			applied, err := svc.MarkFailed(ctx, 1, "late")
			if err != nil {
				t.Fatalf("MarkFailed() error = %v", err)
			}
			if applied {
				t.Fatalf("MarkFailed(%s) applied = true, want false", st)
			}
			got := repo.get(1)
			if got.Status != st || got.LastError != "old" {
				t.Fatalf("terminal %s run was rewound: %+v", st, got)
			}
		})
	}

	t.Run("unknown run", func(t *testing.T) {
		repo := newMemRepo(time.Now())
		svc := New(repo)
		applied, err := svc.MarkFailed(ctx, 999, "x")
		if err != nil {
			t.Fatalf("MarkFailed() error = %v", err)
		}
		if applied {
			t.Fatal("MarkFailed(unknown) applied = true, want false")
		}
	})
}

func TestRecordTransientError(t *testing.T) {
	ctx := context.Background()

	t.Run("running records last_error without status change", func(t *testing.T) {
		repo := newMemRepo(time.Now())
		svc := New(repo)
		repo.seed(Run{ID: 1, CollectID: 10, Status: Running, CurrentPage: 2})
		applied, err := svc.RecordTransientError(ctx, 1, "server error")
		if err != nil {
			t.Fatalf("RecordTransientError() error = %v", err)
		}
		if !applied {
			t.Fatal("RecordTransientError(running) applied = false, want true")
		}
		got := repo.get(1)
		if got.Status != Running || got.CurrentPage != 2 || got.LastError != "server error" {
			t.Fatalf("run = %+v, want running/2/server error", got)
		}
	})

	for _, st := range []Status{Done, Failed, Cancelled} {
		t.Run("terminal "+st.String()+" ignored", func(t *testing.T) {
			repo := newMemRepo(time.Now())
			svc := New(repo)
			repo.seed(Run{ID: 1, CollectID: 10, Status: st, LastError: "old"})
			applied, err := svc.RecordTransientError(ctx, 1, "late")
			if err != nil {
				t.Fatalf("RecordTransientError() error = %v", err)
			}
			if applied {
				t.Fatalf("RecordTransientError(%s) applied = true, want false", st)
			}
			if got := repo.get(1); got.LastError != "old" {
				t.Fatalf("terminal %s run last_error changed to %q", st, got.LastError)
			}
		})
	}

	t.Run("unknown run", func(t *testing.T) {
		repo := newMemRepo(time.Now())
		svc := New(repo)
		applied, err := svc.RecordTransientError(ctx, 999, "x")
		if err != nil {
			t.Fatalf("RecordTransientError() error = %v", err)
		}
		if applied {
			t.Fatal("RecordTransientError(unknown) applied = true, want false")
		}
	})
}

// TestQueuedRejectedByGuardedOperations locks the v11 predicate shape: the
// progress callbacks guard with `status = running` (not the wider
// `status IN (queued, running)` that cancel() uses). A queued(0) run must
// therefore reject CompletePage, MarkFailed and RecordTransientError even when
// the page/breakpoint predicate would otherwise match.
func TestQueuedRejectedByGuardedOperations(t *testing.T) {
	ctx := context.Background()

	t.Run("complete_page", func(t *testing.T) {
		repo := newMemRepo(time.Now())
		svc := New(repo)
		repo.seed(Run{ID: 1, CollectID: 10, Status: Queued, CurrentPage: 2})

		applied, err := svc.CompletePage(ctx, 1, 3, 1, 1, 1, 1)
		if err != nil {
			t.Fatalf("CompletePage() error = %v", err)
		}
		if applied {
			t.Fatal("CompletePage(queued) applied = true, want false")
		}
		if got := repo.get(1); got.Status != Queued || got.CurrentPage != 2 {
			t.Fatalf("queued run mutated: %+v", got)
		}
	})

	t.Run("mark_failed", func(t *testing.T) {
		repo := newMemRepo(time.Now())
		svc := New(repo)
		repo.seed(Run{ID: 1, CollectID: 10, Status: Queued})

		applied, err := svc.MarkFailed(ctx, 1, "x")
		if err != nil {
			t.Fatalf("MarkFailed() error = %v", err)
		}
		if applied {
			t.Fatal("MarkFailed(queued) applied = true, want false")
		}
		if got := repo.get(1); got.Status != Queued || got.LastError != "" {
			t.Fatalf("queued run mutated: %+v", got)
		}
	})

	t.Run("record_transient_error", func(t *testing.T) {
		repo := newMemRepo(time.Now())
		svc := New(repo)
		repo.seed(Run{ID: 1, CollectID: 10, Status: Queued})

		applied, err := svc.RecordTransientError(ctx, 1, "x")
		if err != nil {
			t.Fatalf("RecordTransientError() error = %v", err)
		}
		if applied {
			t.Fatal("RecordTransientError(queued) applied = true, want false")
		}
		if got := repo.get(1); got.Status != Queued || got.LastError != "" {
			t.Fatalf("queued run mutated: %+v", got)
		}
	})
}

func TestSetTotalPages(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()
	repo.seed(Run{ID: 1, CollectID: 10, Status: Running})

	if err := svc.SetTotalPages(ctx, 1, 12); err != nil {
		t.Fatalf("SetTotalPages() error = %v", err)
	}
	if got := repo.get(1); got.TotalPages != 12 {
		t.Fatalf("total_pages = %d, want 12", got.TotalPages)
	}

	// Unknown id is a no-op, not an error (v11 unconditional update by id).
	if err := svc.SetTotalPages(ctx, 999, 5); err != nil {
		t.Fatalf("SetTotalPages(unknown) error = %v", err)
	}
}

func TestIsCancelled(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()

	repo.seed(Run{ID: 1, CollectID: 10, Status: Cancelled})
	repo.seed(Run{ID: 2, CollectID: 10, Status: Running})

	got, err := svc.IsCancelled(ctx, 1)
	if err != nil {
		t.Fatalf("IsCancelled(1) error = %v", err)
	}
	if !got {
		t.Fatal("IsCancelled(cancelled) = false, want true")
	}

	got, err = svc.IsCancelled(ctx, 2)
	if err != nil {
		t.Fatalf("IsCancelled(2) error = %v", err)
	}
	if got {
		t.Fatal("IsCancelled(running) = true, want false")
	}

	// Missing run → false, not an error.
	got, err = svc.IsCancelled(ctx, 999)
	if err != nil {
		t.Fatalf("IsCancelled(999) error = %v", err)
	}
	if got {
		t.Fatal("IsCancelled(missing) = true, want false")
	}
}
