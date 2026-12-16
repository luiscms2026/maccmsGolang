package task

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// progressRow is the in-memory task_log row for the progress slice.
type progressRow struct {
	action   string
	progress int64
	status   Status
}

// memProgressStore is an in-memory ProgressStore. BumpProgress runs under a
// single lock, standing in for the guarded atomic write (INSERT first-touch +
// conditional UPDATE ... WHERE status=0) the GORM adapter must perform, so the
// concurrency semantics tested here match the production contract.
type memProgressStore struct {
	mu    sync.Mutex
	tasks map[string][]Task
	rows  map[string]*progressRow

	findCalls int
	bumpCalls int
	findErr   error
	bumpErr   error
}

func newMemProgressStore() *memProgressStore {
	return &memProgressStore{
		tasks: map[string][]Task{},
		rows:  map[string]*progressRow{},
	}
}

func (m *memProgressStore) addTask(t Task) {
	m.tasks[t.Action] = append(m.tasks[t.Action], t)
}

func (m *memProgressStore) FindTasksByAction(_ context.Context, action string) ([]Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.findCalls++
	if m.findErr != nil {
		return nil, m.findErr
	}
	out := make([]Task, len(m.tasks[action]))
	copy(out, m.tasks[action])
	return out, nil
}

func (m *memProgressStore) BumpProgress(_ context.Context, userID, taskID int64, action, logDate string, target int64, step int) (int64, Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bumpCalls++
	if m.bumpErr != nil {
		return 0, 0, m.bumpErr
	}

	key := logKey(userID, taskID, logDate)
	row, ok := m.rows[key]
	if !ok {
		p := min(int64(step), target)
		st := StatusInProgress
		if p >= target {
			st = StatusClaimable
		}
		m.rows[key] = &progressRow{action: action, progress: p, status: st}
		return p, st, nil
	}

	if row.status != StatusInProgress {
		return row.progress, row.status, nil
	}

	p := min(row.progress+int64(step), target)
	st := StatusInProgress
	if p >= target {
		st = StatusClaimable
	}
	row.progress = p
	row.status = st
	return p, st, nil
}

func (m *memProgressStore) row(userID, taskID int64, logDate string) (progressRow, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[logKey(userID, taskID, logDate)]
	if !ok {
		return progressRow{}, false
	}
	return *r, true
}

func (m *memProgressStore) rowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// TestIncrementStepBelowOneNoop locks the v11 `if ($step < 1) return` guard:
// a non-positive step performs no store reads or writes.
func TestIncrementStepBelowOneNoop(t *testing.T) {
	store := newMemProgressStore()
	store.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Action: "comment", Points: 10, Target: 3})
	svc := NewProgressService(store)

	for _, step := range []int{0, -1, -100} {
		if err := svc.Increment(context.Background(), 1, "comment", step); err != nil {
			t.Fatalf("Increment(step=%d) error = %v, want nil", step, err)
		}
	}
	if store.findCalls != 0 || store.bumpCalls != 0 || store.rowCount() != 0 {
		t.Fatalf("step<1 must be a no-op: find=%d bump=%d rows=%d",
			store.findCalls, store.bumpCalls, store.rowCount())
	}
}

// TestIncrementReachTargetSetsClaimable drives the 0→1 leg: below target the
// row stays status=0, reaching target flips it to status=1, and further
// increments are no-ops (v11 「不重复触发」).
func TestIncrementReachTargetSetsClaimable(t *testing.T) {
	store := newMemProgressStore()
	store.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日评论", Action: "comment", Points: 10, Target: 3})
	svc := NewProgressService(store)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	for i, want := range []struct {
		progress int64
		status   Status
	}{
		{1, StatusInProgress},
		{2, StatusInProgress},
		{3, StatusClaimable},
	} {
		if err := svc.Increment(context.Background(), 1, "comment", 1); err != nil {
			t.Fatalf("Increment #%d error = %v", i+1, err)
		}
		row, ok := store.row(1, 7, "2026-12-15")
		if !ok {
			t.Fatalf("Increment #%d: row missing", i+1)
		}
		if row.progress != want.progress || row.status != want.status {
			t.Fatalf("Increment #%d: progress=%d status=%v, want progress=%d status=%v",
				i+1, row.progress, row.status, want.progress, want.status)
		}
	}

	// A fourth increment after claimable must not advance or reset the row.
	if err := svc.Increment(context.Background(), 1, "comment", 1); err != nil {
		t.Fatalf("Increment (post-claimable) error = %v", err)
	}
	row, ok := store.row(1, 7, "2026-12-15")
	if !ok || row.progress != 3 || row.status != StatusClaimable {
		t.Fatalf("post-claimable row = %+v (ok=%v), want progress=3 status=claimable", row, ok)
	}
}

// TestIncrementOnboardingSingleRow checks the sentinel-date keying: an
// onboarding task (type=2) accumulates into exactly one row keyed by
// log_date=1970-01-01 for the member's whole life, regardless of the clock.
func TestIncrementOnboardingSingleRow(t *testing.T) {
	store := newMemProgressStore()
	store.addTask(Task{ID: 8, Type: TypeOnboarding, Name: "新手评论", Action: "comment", Points: 20, Target: 2})
	svc := NewProgressService(store)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	for i := 0; i < 2; i++ {
		if err := svc.Increment(context.Background(), 1, "comment", 1); err != nil {
			t.Fatalf("Increment #%d error = %v", i+1, err)
		}
	}

	if got := store.rowCount(); got != 1 {
		t.Fatalf("onboarding rows = %d, want exactly 1", got)
	}
	row, ok := store.row(1, 8, OnboardingLogDate)
	if !ok {
		t.Fatalf("onboarding row missing for log_date=%q", OnboardingLogDate)
	}
	if row.progress != 2 || row.status != StatusClaimable || row.action != "comment" {
		t.Fatalf("onboarding row = %+v, want progress=2 status=claimable action=comment", row)
	}
	// The sentinel date must not depend on the clock: no today-dated row exists.
	if _, ok := store.row(1, 8, "2026-12-15"); ok {
		t.Fatalf("onboarding task must not key by today's date")
	}
}

// TestIncrementBumpsAllMatchingTasks checks the v11 loop semantics: one
// Increment call advances every enabled task sharing the action.
func TestIncrementBumpsAllMatchingTasks(t *testing.T) {
	store := newMemProgressStore()
	store.addTask(Task{ID: 1, Type: TypeDaily, Name: "A", Action: "comment", Points: 10, Target: 2})
	store.addTask(Task{ID: 2, Type: TypeDaily, Name: "B", Action: "comment", Points: 5, Target: 1})
	store.addTask(Task{ID: 3, Type: TypeDaily, Name: "C", Action: "share_vod", Points: 5, Target: 1})
	svc := NewProgressService(store)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	if err := svc.Increment(context.Background(), 1, "comment", 1); err != nil {
		t.Fatalf("Increment error = %v", err)
	}

	// task 1 (target=2): progress 1, status 0.
	a, ok := store.row(1, 1, "2026-12-15")
	if !ok || a.progress != 1 || a.status != StatusInProgress {
		t.Fatalf("task 1 row = %+v (ok=%v), want progress=1 status=0", a, ok)
	}
	// task 2 (target=1): first touch already reaches target → status 1.
	b, ok := store.row(1, 2, "2026-12-15")
	if !ok || b.progress != 1 || b.status != StatusClaimable {
		t.Fatalf("task 2 row = %+v (ok=%v), want progress=1 status=1", b, ok)
	}
	// task 3 has a different action and must be untouched.
	if store.rowCount() != 2 {
		t.Fatalf("rows = %d, want 2 (only the two comment tasks)", store.rowCount())
	}
	if _, ok := store.row(1, 3, "2026-12-15"); ok {
		t.Fatalf("task 3 must not be bumped by action=comment")
	}
}

// TestIncrementConcurrentSameKeyNoDoubleCount is the D18 acceptance for
// progress: N concurrent increments of the same (user, task, log_date) key each
// register exactly once (no lost update, no double application) and the capped
// increment never exceeds target.
func TestIncrementConcurrentSameKeyNoDoubleCount(t *testing.T) {
	const n = 100

	t.Run("no lost update", func(t *testing.T) {
		store := newMemProgressStore()
		store.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日评论", Action: "comment", Points: 10, Target: 1000})
		svc := NewProgressService(store)
		svc.now = fixedClock(2026, 12, 15, 10, 0)

		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := svc.Increment(context.Background(), 1, "comment", 1); err != nil {
					t.Errorf("Increment error = %v", err)
				}
			}()
		}
		wg.Wait()

		row, ok := store.row(1, 7, "2026-12-15")
		if !ok {
			t.Fatalf("row missing after %d concurrent increments", n)
		}
		if row.progress != n || row.status != StatusInProgress {
			t.Fatalf("progress=%d status=%v after %d increments, want progress=%d status=0",
				row.progress, row.status, n, n)
		}
	})

	t.Run("capped at target", func(t *testing.T) {
		store := newMemProgressStore()
		store.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日评论", Action: "comment", Points: 10, Target: 3})
		svc := NewProgressService(store)
		svc.now = fixedClock(2026, 12, 15, 10, 0)

		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := svc.Increment(context.Background(), 1, "comment", 1); err != nil {
					t.Errorf("Increment error = %v", err)
				}
			}()
		}
		wg.Wait()

		row, ok := store.row(1, 7, "2026-12-15")
		if !ok || row.progress != 3 || row.status != StatusClaimable {
			t.Fatalf("row = %+v (ok=%v) after %d increments, want progress=3 status=1", row, ok, n)
		}
	})
}

// TestIncrementSwallowsStoreErrors locks the v11 11B P1-1 bypass-degradation
// ruling: task progress is never part of the main business, so any repository
// error must be swallowed (logged, then nil) and must not propagate.
func TestIncrementSwallowsStoreErrors(t *testing.T) {
	t.Run("list error", func(t *testing.T) {
		store := newMemProgressStore()
		store.findErr = errors.New("db down")
		var logged []string
		svc := NewProgressService(store)
		svc.logf = func(format string, args ...any) {
			logged = append(logged, format)
		}

		if err := svc.Increment(context.Background(), 1, "comment", 1); err != nil {
			t.Fatalf("Increment error = %v, want nil (swallowed)", err)
		}
		if len(logged) != 1 {
			t.Fatalf("logged messages = %d, want 1 (the failure was observed)", len(logged))
		}
	})

	t.Run("bump error swallows and aborts remaining loop", func(t *testing.T) {
		store := newMemProgressStore()
		// Three matching tasks; the second bump fails. Mirroring v11's single
		// try/catch around select+foreach: task 1 stays committed, task 2's
		// error is logged/swallowed, and task 3 is not attempted.
		store.addTask(Task{ID: 1, Type: TypeDaily, Name: "A", Action: "comment", Points: 10, Target: 5})
		store.addTask(Task{ID: 2, Type: TypeDaily, Name: "B", Action: "comment", Points: 10, Target: 5})
		store.addTask(Task{ID: 3, Type: TypeDaily, Name: "C", Action: "comment", Points: 10, Target: 5})
		svc := NewProgressService(store)
		svc.now = fixedClock(2026, 12, 15, 10, 0)
		var logged int
		svc.logf = func(string, ...any) { logged++ }

		svc.store = &failingSecondBump{memProgressStore: store}
		if err := svc.Increment(context.Background(), 1, "comment", 1); err != nil {
			t.Fatalf("Increment error = %v, want nil (swallowed)", err)
		}
		if logged != 1 {
			t.Fatalf("logged failures = %d, want 1", logged)
		}
		if _, ok := store.row(1, 1, "2026-12-15"); !ok {
			t.Fatalf("task 1 must stay committed when task 2 fails")
		}
		if _, ok := store.row(1, 3, "2026-12-15"); ok {
			t.Fatalf("task 3 must not be bumped after task 2 fails (v11 aborts remaining loop)")
		}
	})
}

// failingSecondBump delegates to memProgressStore but errors on exactly the
// second BumpProgress call, simulating a DB failure mid-loop.
type failingSecondBump struct {
	*memProgressStore
	calls int
}

func (f *failingSecondBump) BumpProgress(ctx context.Context, userID, taskID int64, action, logDate string, target int64, step int) (int64, Status, error) {
	f.calls++
	if f.calls == 2 {
		return 0, 0, errors.New("injected bump failure")
	}
	return f.memProgressStore.BumpProgress(ctx, userID, taskID, action, logDate, target, step)
}

// TestD18 is the D18 domain entry for the task progress + claim slice. The
// A4 acceptance assertions (server-side increment, concurrent same-key no
// double count, target→status 1, onboarding sentinel date, claim 1→2 mutual
// exclusion) are aggregated here so `go test -run '^TestD18$'` never succeeds
// vacuously.
func TestD18(t *testing.T) {
	t.Run("A4", func(t *testing.T) {
		t.Run("ResolveLogDate", TestResolveLogDate)
		t.Run("StepBelowOneNoop", TestIncrementStepBelowOneNoop)
		t.Run("ReachTargetSetsClaimable", TestIncrementReachTargetSetsClaimable)
		t.Run("OnboardingSingleRow", TestIncrementOnboardingSingleRow)
		t.Run("BumpsAllMatchingTasks", TestIncrementBumpsAllMatchingTasks)
		t.Run("ConcurrentSameKeyNoDoubleCount", TestIncrementConcurrentSameKeyNoDoubleCount)
		t.Run("SwallowsStoreErrors", TestIncrementSwallowsStoreErrors)
		t.Run("ClaimFresh", TestClaimFresh)
		t.Run("ClaimRacedLoser", TestClaimRacedLoser)
		t.Run("ClaimConcurrentMutualExclusion", TestClaimConcurrentMutualExclusion)
		t.Run("ListForUserOnlyEnabled", TestListForUserOnlyEnabledTasks)
		t.Run("ListForUserDailyToday", TestListForUserDailyUsesTodayRow)
		t.Run("ListForUserOnboardingSingleRow", TestListForUserOnboardingSingleRow)
		t.Run("ListForUserNoRowDefaults", TestListForUserNoRowDefaults)
	})
}
