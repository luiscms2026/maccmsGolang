package migratestate

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/task"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newRunner opens a temp-file SQLite database, migrates the jobs_task table and
// returns a TaskRunner. `_txlock=immediate` acquires the write lock at BEGIN
// (the closest SQLite analogue to MySQL row locks) and busy_timeout makes
// contenders wait, so the single-flight semantics are exercised for real under
// concurrency. All data is synthetic.
func newRunner(t *testing.T) *TaskRunner {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "migrate.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&task.Task{}); err != nil {
		t.Fatalf("migrate jobs_task: %v", err)
	}
	return NewTaskRunner(db)
}

func ctx() context.Context { return context.Background() }

// enqueueSpec is the fixed run spec used across tests.
func enqueueSpec() task.EnqueueSpec {
	return task.EnqueueSpec{Key: runKey, Queue: queueName, Payload: `{}`, Recover: task.RecoverFail}
}

func taskRowCount(t *testing.T, r *TaskRunner) int64 {
	t.Helper()
	var n int64
	if err := r.db.Table("jobs_task").Count(&n).Error; err != nil {
		t.Fatalf("count jobs_task: %v", err)
	}
	return n
}

// TestConcurrentTriggerSingleFlight is the acceptance "并发 run 仅一次入队、另一
// 422": two goroutines trigger concurrently; exactly one enqueues a queued row,
// the other observes ErrMigrationAlreadyRunning (422), and exactly one jobs_task
// row exists.
func TestConcurrentTriggerSingleFlight(t *testing.T) {
	r := newRunner(t)

	start := make(chan struct{})
	type result struct {
		view RunView
		err  error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			v, err := r.Trigger(ctx())
			results <- result{view: v, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	var ok, rejected int
	for res := range results {
		if res.err == nil {
			if res.view.Status != "queued" {
				t.Fatalf("successful trigger status = %q, want queued", res.view.Status)
			}
			ok++
			continue
		}
		if !errors.Is(res.err, ErrMigrationAlreadyRunning) {
			t.Fatalf("unexpected trigger error: %v", res.err)
		}
		if Code(res.err) != CodeMigrationAlreadyRunning || HTTPStatus(res.err) != 422 {
			t.Fatalf("rejection = code %q status %d, want migration_already_running/422",
				Code(res.err), HTTPStatus(res.err))
		}
		rejected++
	}
	if ok != 1 || rejected != 1 {
		t.Fatalf("want exactly 1 enqueue + 1 422, got ok=%d rejected=%d", ok, rejected)
	}
	if n := taskRowCount(t, r); n != 1 {
		t.Fatalf("want exactly 1 jobs_task row, got %d", n)
	}
}

// TestTriggerRunningReturnsAlreadyRunning locks the running branch: once a run
// is claimed to running, a trigger observes 422 migration_already_running and no
// new row is created.
func TestTriggerRunningReturnsAlreadyRunning(t *testing.T) {
	r := newRunner(t)

	tk, err := r.tasks.Enqueue(ctx(), enqueueSpec())
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if outcome, _, err := r.tasks.Claim(ctx(), tk.ID); err != nil || outcome != task.ClaimedFresh {
		t.Fatalf("claim = %v, %v; want ClaimedFresh", outcome, err)
	}

	_, err = r.Trigger(ctx())
	if !errors.Is(err, ErrMigrationAlreadyRunning) {
		t.Fatalf("Trigger(running) = %v, want ErrMigrationAlreadyRunning", err)
	}
	if Code(err) != CodeMigrationAlreadyRunning {
		t.Fatalf("Code = %q, want %q", Code(err), CodeMigrationAlreadyRunning)
	}
	if n := taskRowCount(t, r); n != 1 {
		t.Fatalf("want exactly 1 jobs_task row after running rejection, got %d", n)
	}
}

// TestTriggerQueuedReturnsAlreadyRunning locks the queued branch: a freshly
// enqueued (not yet claimed) run also blocks a second trigger.
func TestTriggerQueuedReturnsAlreadyRunning(t *testing.T) {
	r := newRunner(t)

	if _, err := r.tasks.Enqueue(ctx(), enqueueSpec()); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := r.Trigger(ctx()); !errors.Is(err, ErrMigrationAlreadyRunning) {
		t.Fatalf("Trigger(queued) = %v, want ErrMigrationAlreadyRunning", err)
	}
}

// TestTriggerAfterTerminalReruns locks the re-trigger-after-completion path: a
// done run is reset in place to queued (fresh run), with output/error cleared.
func TestTriggerAfterTerminalReruns(t *testing.T) {
	r := newRunner(t)

	tk, err := r.tasks.Enqueue(ctx(), enqueueSpec())
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, _, err := r.tasks.Claim(ctx(), tk.ID); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := r.tasks.Finish(ctx(), tk.ID, `{"applied":3}`); err != nil {
		t.Fatalf("finish: %v", err)
	}

	v, err := r.Trigger(ctx())
	if err != nil {
		t.Fatalf("Trigger(after done) = %v, want success", err)
	}
	if v.Status != "queued" {
		t.Fatalf("Trigger(after done) status = %q, want queued", v.Status)
	}

	got, err := r.tasks.Get(ctx(), tk.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != task.StatusQueued {
		t.Fatalf("row status = %s, want queued", got.Status)
	}
	if got.Result != "" || got.ErrorCode != "" || got.ErrorMessage != "" {
		t.Fatalf("stale run output not cleared: result=%q err=%q/%q", got.Result, got.ErrorCode, got.ErrorMessage)
	}
	if got.StartedAt != nil || got.FinishedAt != nil {
		t.Fatalf("stale run timestamps not cleared: started=%v finished=%v", got.StartedAt, got.FinishedAt)
	}
	if n := taskRowCount(t, r); n != 1 {
		t.Fatalf("re-run must reuse the singleton row, got %d rows", n)
	}
}

// TestTriggerUnknownStatusRejected locks the "未知状态拒绝" guard: a jobs_task
// row carrying a status outside queued/running/done/failed is rejected, never
// silently treated as finished.
func TestTriggerUnknownStatusRejected(t *testing.T) {
	r := newRunner(t)

	row := map[string]any{
		"key": runKey, "queue": queueName, "payload": "{}",
		"status": int8(99), "attempts": 0, "max_attempts": 3, "recover": 0,
	}
	if err := r.db.Table("jobs_task").Create(row).Error; err != nil {
		t.Fatalf("seed unknown-status row: %v", err)
	}

	_, err := r.Trigger(ctx())
	if !errors.Is(err, ErrUnknownRunState) {
		t.Fatalf("Trigger(unknown) = %v, want ErrUnknownRunState", err)
	}
	if Code(err) != CodeUnknownRunState {
		t.Fatalf("Code = %q, want %q", Code(err), CodeUnknownRunState)
	}
	// No new row was created (the unknown row was rejected, not enqueued over).
	if n := taskRowCount(t, r); n != 1 {
		t.Fatalf("unknown-status rejection must not enqueue, got %d rows", n)
	}
}

// TestEnqueueFreshKeyConflictMapsToAlreadyRunning locks the TOCTOU closing:
// when two triggers both observe no run and race on the unique key, the loser's
// Enqueue surfaces task.ErrKeyConflict (the unique nonce payload differs from
// the winner's), which is mapped to ErrMigrationAlreadyRunning (422) rather than
// a false success.
func TestEnqueueFreshKeyConflictMapsToAlreadyRunning(t *testing.T) {
	r := newRunner(t)

	// Seed a row with a fixed payload that differs from any fresh nonce, so
	// enqueueFresh's Enqueue collides on the unique key with a different payload.
	if err := r.db.Table("jobs_task").Create(map[string]any{
		"key": runKey, "queue": queueName, "payload": "{}", "status": int8(task.StatusQueued),
		"attempts": 0, "max_attempts": 3, "recover": int8(task.RecoverFail),
	}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	_, err := r.enqueueFresh(ctx())
	if !errors.Is(err, ErrMigrationAlreadyRunning) {
		t.Fatalf("enqueueFresh = %v, want ErrMigrationAlreadyRunning", err)
	}
	if Code(err) != CodeMigrationAlreadyRunning {
		t.Fatalf("Code = %q, want %q", Code(err), CodeMigrationAlreadyRunning)
	}
}

// TestRunReportsCurrentState locks Run: nil when none, queued after enqueue,
// and the terminal view after finish.
func TestRunReportsCurrentState(t *testing.T) {
	r := newRunner(t)

	got, err := r.Run(ctx())
	if err != nil || got != nil {
		t.Fatalf("Run(empty) = %+v, %v; want nil", got, err)
	}

	tk, err := r.tasks.Enqueue(ctx(), enqueueSpec())
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	got, err = r.Run(ctx())
	if err != nil || got == nil || got.Status != "queued" || got.ID != tk.ID {
		t.Fatalf("Run(queued) = %+v, %v; want queued id %d", got, err, tk.ID)
	}

	if _, _, err := r.tasks.Claim(ctx(), tk.ID); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := r.tasks.Finish(ctx(), tk.ID, `{"applied":1}`); err != nil {
		t.Fatalf("finish: %v", err)
	}
	got, err = r.Run(ctx())
	if err != nil || got == nil || got.Status != "done" || got.Output != `{"applied":1}` {
		t.Fatalf("Run(done) = %+v, %v; want done with result", got, err)
	}
}

// TestRunUnknownStatusRejected locks Run's unknown-status guard.
func TestRunUnknownStatusRejected(t *testing.T) {
	r := newRunner(t)
	if err := r.db.Table("jobs_task").Create(map[string]any{
		"key": runKey, "queue": queueName, "payload": "{}", "status": int8(7),
	}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := r.Run(ctx()); !errors.Is(err, ErrUnknownRunState) {
		t.Fatalf("Run(unknown) = %v, want ErrUnknownRunState", err)
	}
}
