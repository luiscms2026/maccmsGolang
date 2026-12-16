package schedule

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// newMemoryService builds a ScheduleService over an in-memory store seeded with
// the lock rows a well-formed migration would have created for the two
// acceptance keys.
func newMemoryService() (*ScheduleService, *MemoryStore) {
	store := NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	store.SeedLock("update_check", "idle", 0, true)
	// Default enqueuer is a real (successful) delivery; tests that assert the
	// delivery or its failure override svc.enqueue.
	svc := NewService(DefaultRegistry(), store, func(_ context.Context, _ int64, _ string) error { return nil })
	svc.now = func() time.Time {
		return time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC)
	}
	return svc, store
}

type enqueueCall struct {
	runID int64
	key   string
}

func recordingEnqueuer(calls *[]enqueueCall) Enqueuer {
	return func(_ context.Context, runID int64, key string) error {
		*calls = append(*calls, enqueueCall{runID: runID, key: key})
		return nil
	}
}

func TestTriggerUnknownKeyReturnsNotFound(t *testing.T) {
	svc, _ := newMemoryService()
	_, err := svc.Trigger(context.Background(), "not_a_real_key", 1)
	if Code(err) != CodeNotFound {
		t.Fatalf("Trigger(unknown) code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
}

func TestTriggerSuccessWritesRunAndEnqueues(t *testing.T) {
	svc, store := newMemoryService()
	var calls []enqueueCall
	svc.enqueue = recordingEnqueuer(&calls)

	run, err := svc.Trigger(context.Background(), "buffer_flush", 42)
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	if run.Status != RunStatusRunning {
		t.Fatalf("run status = %q, want running", run.Status)
	}
	if run.TriggerType != triggerTypeManual {
		t.Fatalf("trigger_type = %q, want manual", run.TriggerType)
	}
	if run.AdminID == nil || *run.AdminID != 42 {
		t.Fatalf("admin_id = %v, want 42", run.AdminID)
	}

	status, curID, _, ok := store.Lock("buffer_flush")
	if !ok || status != RunStatusRunning || curID != run.ID {
		t.Fatalf("lock after trigger = (%q, %d, %v), want (running, %d, true)", status, curID, ok, run.ID)
	}
	if len(calls) != 1 || calls[0].runID != run.ID || calls[0].key != "buffer_flush" {
		t.Fatalf("enqueue calls = %+v, want exactly one for (run=%d, buffer_flush)", calls, run.ID)
	}
}

// TestTriggerMissingEnqueuerFailsClosed pins the fail-closed rule: a service
// wired without an enqueuer (missing dependency) must not report success, and
// the already-committed running run must be recovered (marked failed + lock
// reset) so it never stays stuck until the watchdog.
func TestTriggerMissingEnqueuerFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	svc := NewService(DefaultRegistry(), store, nil)
	svc.now = func() time.Time { return time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC) }

	_, err := svc.Trigger(context.Background(), "buffer_flush", 42)
	if !errors.Is(err, ErrEnqueueUnavailable) {
		t.Fatalf("Trigger(nil enqueuer) error = %v, want ErrEnqueueUnavailable", err)
	}

	// The committed run is recovered: failed, not stuck running.
	runs := store.Runs()
	if len(runs) != 1 {
		t.Fatalf("run count = %d, want 1 (recovered failed run)", len(runs))
	}
	if runs[0].Status != RunStatusFailed || runs[0].FinishedAt == nil || runs[0].Output == nil {
		t.Fatalf("recovered run = %+v, want failed with finished_at and output", runs[0])
	}
	// The lock is reset to idle so a subsequent trigger can proceed.
	status, curID, _, ok := store.Lock("buffer_flush")
	if !ok || status != "idle" || curID != 0 {
		t.Fatalf("lock after recovery = (status=%q, cur=%d, ok=%v), want (idle, 0, true)", status, curID, ok)
	}
}

// TestTriggerEnqueueFailureRecoversRun pins the enqueue-failure recovery: a
// failing enqueuer must return an error (never false success) and compensate
// the committed running run + lock.
func TestTriggerEnqueueFailureRecoversRun(t *testing.T) {
	svc, store := newMemoryService()
	svc.enqueue = func(_ context.Context, _ int64, _ string) error {
		return errors.New("valkey unreachable")
	}

	_, err := svc.Trigger(context.Background(), "buffer_flush", 42)
	if err == nil {
		t.Fatal("Trigger(enqueue failure) error = nil, want error (never false success)")
	}
	if errors.Is(err, ErrEnqueueUnavailable) {
		t.Fatalf("Trigger(enqueue failure) must not be ErrEnqueueUnavailable, got %v", err)
	}

	runs := store.Runs()
	if len(runs) != 1 {
		t.Fatalf("run count = %d, want 1 (recovered failed run)", len(runs))
	}
	if runs[0].Status != RunStatusFailed || runs[0].FinishedAt == nil {
		t.Fatalf("recovered run = %+v, want failed with finished_at", runs[0])
	}
	if runs[0].Output == nil || !strings.Contains(*runs[0].Output, "valkey unreachable") {
		t.Fatalf("recovered run output = %v, want to mention the enqueue error", runs[0].Output)
	}
	status, curID, _, ok := store.Lock("buffer_flush")
	if !ok || status != "idle" || curID != 0 {
		t.Fatalf("lock after recovery = (status=%q, cur=%d, ok=%v), want (idle, 0, true)", status, curID, ok)
	}

	// A subsequent trigger with a working enqueuer succeeds — proof the lock
	// was actually released.
	svc.enqueue = func(_ context.Context, _ int64, _ string) error { return nil }
	if _, err := svc.Trigger(context.Background(), "buffer_flush", 7); err != nil {
		t.Fatalf("Trigger after recovery error = %v, want success", err)
	}
}

// TestTriggerEnqueueFailureWithCanceledContextRecovers pins the compensation
// context fix: when the request context becomes canceled mid-flight (e.g. the
// client disconnected while the enqueue was in progress), the enqueue failure
// recovery must still mark the run failed and reset the lock — it must not
// reuse the canceled request context, which would fail the FailRun transaction
// immediately and leave the run stuck running until the watchdog.
func TestTriggerEnqueueFailureWithCanceledContextRecovers(t *testing.T) {
	db := openTestDB(t)
	seedLockRow(t, db, "buffer_flush", "idle", 1)
	ctx, cancel := context.WithCancel(context.Background())
	svc := NewService(DefaultRegistry(), NewGormStore(db), func(_ context.Context, _ int64, _ string) error {
		// Simulate the client disconnecting while the trigger is in flight:
		// the enqueue observes the cancelation and fails with context.Canceled.
		cancel()
		return context.Canceled
	})
	svc.now = func() time.Time { return time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC) }

	if _, err := svc.Trigger(ctx, "buffer_flush", 42); err == nil {
		t.Fatal("Trigger(canceled ctx + failing enqueue) error = nil, want error")
	}

	// The committed run must be recovered (failed + finished_at), not stuck
	// running.
	var row scheduleRunRow
	if err := db.Where("schedule_key = ?", "buffer_flush").First(&row).Error; err != nil {
		t.Fatalf("read run: %v", err)
	}
	if row.Status != RunStatusFailed || row.FinishedAt == nil {
		t.Fatalf("recovered run = %+v, want failed with finished_at", row)
	}

	// The lock must be reset to idle so a subsequent trigger can proceed.
	var lk scheduleLockRow
	if err := db.Where("schedule_key = ?", "buffer_flush").First(&lk).Error; err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if lk.Status != "idle" || lk.CurrentRunID != nil {
		t.Fatalf("lock = %+v, want idle with nil current_run_id", lk)
	}

	// A subsequent trigger with a healthy enqueuer + fresh context succeeds.
	svc.enqueue = func(_ context.Context, _ int64, _ string) error { return nil }
	if _, err := svc.Trigger(context.Background(), "buffer_flush", 7); err != nil {
		t.Fatalf("Trigger after recovery error = %v, want success", err)
	}
}

func TestTriggerRunningReturnsAlreadyRunning(t *testing.T) {
	svc, store := newMemoryService()
	now := svc.now()
	run := store.SeedRun(Run{
		ScheduleKey: "buffer_flush",
		TriggerType: triggerTypeManual,
		Status:      RunStatusRunning,
		StartedAt:   now.Add(-10 * time.Second),
	})
	store.SeedLock("buffer_flush", RunStatusRunning, run.ID, true)

	_, err := svc.Trigger(context.Background(), "buffer_flush", 1)
	if Code(err) != CodeScheduleAlreadyRunning {
		t.Fatalf("Trigger(running) code = %q, want %q (err=%v)", Code(err), CodeScheduleAlreadyRunning, err)
	}
	if n := store.RunCount(); n != 1 {
		t.Fatalf("run count = %d, want 1 (no new run)", n)
	}
}

func TestTriggerDisabledToggleableReturnsDisabled(t *testing.T) {
	svc, store := newMemoryService()
	store.SeedLock("update_check", "idle", 0, false)

	_, err := svc.Trigger(context.Background(), "update_check", 1)
	if Code(err) != CodeScheduleDisabled {
		t.Fatalf("Trigger(disabled toggleable) code = %q, want %q (err=%v)", Code(err), CodeScheduleDisabled, err)
	}
	if n := store.RunCount(); n != 0 {
		t.Fatalf("run count = %d, want 0", n)
	}
}

// TestTriggerNonToggleableIgnoresEnabledZero pins the issue #395 rule at the
// service level: flipping buffer_flush.enabled to 0 directly must not block a
// manual trigger, because only toggleable tasks consult the enabled column.
func TestTriggerNonToggleableIgnoresEnabledZero(t *testing.T) {
	svc, store := newMemoryService()
	store.SeedLock("buffer_flush", "idle", 0, false) // direct DB flip to enabled=0

	run, err := svc.Trigger(context.Background(), "buffer_flush", 1)
	if err != nil {
		t.Fatalf("Trigger(non-toggleable enabled=0) error = %v, want success", err)
	}
	if run.Status != RunStatusRunning {
		t.Fatalf("run status = %q, want running", run.Status)
	}
}

// TestWatchdogResetsStuckRun covers the C-section watchdog (1800s): a run still
// running beyond the threshold is reset to failed in the same trigger
// transaction, and the new trigger proceeds.
func TestWatchdogResetsStuckRun(t *testing.T) {
	svc, store := newMemoryService()
	now := svc.now()
	stuck := store.SeedRun(Run{
		ScheduleKey: "buffer_flush",
		TriggerType: triggerTypeManual,
		Status:      RunStatusRunning,
		StartedAt:   now.Add(-2 * time.Hour),
	})
	store.SeedLock("buffer_flush", RunStatusRunning, stuck.ID, true)

	run, err := svc.Trigger(context.Background(), "buffer_flush", 7)
	if err != nil {
		t.Fatalf("Trigger(stuck) error = %v, want success", err)
	}

	runs := store.Runs()
	if len(runs) != 2 {
		t.Fatalf("run count = %d, want 2 (stuck reset + new)", len(runs))
	}
	var old Run
	for _, r := range runs {
		if r.ID == stuck.ID {
			old = r
		}
	}
	if old.Status != RunStatusFailed {
		t.Fatalf("stuck run status = %q, want failed", old.Status)
	}
	if old.FinishedAt == nil {
		t.Fatal("stuck run finished_at = nil, want set")
	}
	if old.Output == nil || *old.Output == "" {
		t.Fatal("stuck run output = nil/empty, want watchdog message")
	}

	status, curID, _, _ := store.Lock("buffer_flush")
	if status != RunStatusRunning || curID != run.ID {
		t.Fatalf("lock after watchdog reset = (status=%q, cur=%d), want (running, %d)", status, curID, run.ID)
	}
}

func TestSetEnabledNotToggleable(t *testing.T) {
	svc, _ := newMemoryService()
	err := svc.SetEnabled(context.Background(), "buffer_flush", false)
	if Code(err) != CodeScheduleNotToggleable {
		t.Fatalf("SetEnabled(buffer_flush) code = %q, want %q (err=%v)", Code(err), CodeScheduleNotToggleable, err)
	}
}

func TestSetEnabledUnknownKey(t *testing.T) {
	svc, _ := newMemoryService()
	err := svc.SetEnabled(context.Background(), "nope", true)
	if Code(err) != CodeNotFound {
		t.Fatalf("SetEnabled(unknown) code = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestSetEnabledToggleable(t *testing.T) {
	svc, store := newMemoryService()
	if err := svc.SetEnabled(context.Background(), "update_check", false); err != nil {
		t.Fatalf("SetEnabled(update_check, false) error = %v", err)
	}
	keys, err := store.DisabledKeys(context.Background())
	if err != nil {
		t.Fatalf("DisabledKeys error = %v", err)
	}
	if len(keys) != 1 || keys[0] != "update_check" {
		t.Fatalf("DisabledKeys = %v, want [update_check]", keys)
	}
}

func TestListRunsUnknownKey(t *testing.T) {
	svc, _ := newMemoryService()
	if _, err := svc.ListRuns(context.Background(), "nope", 1, 20); Code(err) != CodeNotFound {
		t.Fatalf("ListRuns(unknown) code = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestListRunsPaginationAndOrder(t *testing.T) {
	svc, store := newMemoryService()
	now := svc.now()
	for i := 0; i < 5; i++ {
		store.SeedRun(Run{
			ScheduleKey: "buffer_flush",
			TriggerType: triggerTypeManual,
			Status:      RunStatusRunning,
			StartedAt:   now.Add(time.Duration(i) * time.Second),
		})
	}
	page, err := svc.ListRuns(context.Background(), "buffer_flush", 1, 2)
	if err != nil {
		t.Fatalf("ListRuns error = %v", err)
	}
	if page.Total != 5 {
		t.Fatalf("total = %d, want 5", page.Total)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(page.Items))
	}
	if page.Items[0].ID <= page.Items[1].ID {
		t.Fatalf("runs not newest-first: %d then %d", page.Items[0].ID, page.Items[1].ID)
	}
}

func TestListDecoratesEnabledAndLastRun(t *testing.T) {
	svc, store := newMemoryService()
	run := store.SeedRun(Run{
		ScheduleKey: "buffer_flush",
		TriggerType: triggerTypeManual,
		Status:      RunStatusRunning,
		StartedAt:   svc.now(),
	})
	// Direct DB flip: buffer_flush enabled=0 must not read as disabled because
	// it is non-toggleable; update_check enabled=0 reads as disabled.
	store.SeedLock("buffer_flush", "idle", 0, false)
	store.SeedLock("update_check", "idle", 0, false)

	items, err := svc.List(context.Background())
	if err != nil {
		t.Fatalf("List error = %v", err)
	}
	byKey := map[string]ScheduleItem{}
	for _, it := range items {
		byKey[it.Entry.Key] = it
	}
	if bf := byKey["buffer_flush"]; !bf.Enabled {
		t.Fatal("buffer_flush reported disabled despite non-toggleable")
	} else if bf.LastRun == nil || bf.LastRun.ID != run.ID {
		t.Fatalf("buffer_flush last run = %+v, want id %d", bf.LastRun, run.ID)
	}
	if uc := byKey["update_check"]; uc.Enabled {
		t.Fatal("update_check reported enabled despite enabled=0")
	}
}
