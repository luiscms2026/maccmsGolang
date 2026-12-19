package taskworker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
	aitask "github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
	jobstask "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/task"
)

// fakePopClient scripts the narrow Valkey BLPop surface: it returns one canned
// *redis.StringSliceCmd per call and records how many times it was invoked, so
// the worker's state machine and fail-closed branches can be asserted without a
// real Valkey. The production path (real BLPop) is the integrator's.
type fakePopClient struct {
	cmd   *redis.StringSliceCmd
	calls int
}

func (f *fakePopClient) BLPop(_ context.Context, _ time.Duration, _ ...string) *redis.StringSliceCmd {
	f.calls++
	return f.cmd
}

// popTask builds a BLPop command returning [key, {task_id}] for id.
func popTask(t *testing.T, key string, id int64) *redis.StringSliceCmd {
	t.Helper()
	b, err := json.Marshal(taskPayload{TaskID: id})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	cmd := redis.NewStringSliceCmd(context.Background())
	cmd.SetVal([]string{key, string(b)})
	return cmd
}

// popNil builds a BLPop command returning redis.Nil (idle timeout, no task).
func popNil() *redis.StringSliceCmd {
	cmd := redis.NewStringSliceCmd(context.Background())
	cmd.SetErr(redis.Nil)
	return cmd
}

// fakeBudget is the in-memory BudgetGuard stand-in (预算替身). It lets tests
// control HasSpendBudgetRemaining precisely and records every RecordSpend cost,
// so the worker's budget wiring (pre-call stop + post-call CostForOutputTokens
// accounting) is asserted without a Valkey counter.
type fakeBudget struct {
	mu           sync.Mutex
	remaining    bool
	remainingErr error
	costFactor   int   // CostForOutputTokens returns outputTokens * costFactor
	spends       []int // RecordSpend costCents arguments, in order
	recordErr    error // optional RecordSpend failure
}

func (f *fakeBudget) HasSpendBudgetRemaining(_ context.Context, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.remaining, f.remainingErr
}

func (f *fakeBudget) CostForOutputTokens(_ string, outputTokens int) int {
	return outputTokens * f.costFactor
}

func (f *fakeBudget) RecordSpend(_ context.Context, _ string, costCents int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.recordErr != nil {
		return f.recordErr
	}
	f.spends = append(f.spends, costCents)
	return nil
}

func (f *fakeBudget) spendCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.spends)
}

// driverExecutor adapts a driver.Driver to aitask.Executor, mapping the
// driver.Request/Result shapes and (critically) driver.ErrorKind →
// aitask.ErrorKind so retryable upstream failures keep their retryability.
// It serializes the driver call under a mutex: driver.FakeDriver is documented
// as not concurrency-safe, and the worker can race two deliveries of the same
// task across goroutines.
type driverExecutor struct {
	mu    sync.Mutex
	drv   driver.Driver
	calls int
}

func (d *driverExecutor) Complete(_ context.Context, req aitask.Request) (aitask.Result, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls++

	dr := driver.Request{
		Driver:          req.Driver,
		Model:           req.Model,
		Prompt:          req.Prompt,
		MaxOutputTokens: req.MaxOutputTokens,
		SystemPrompt:    req.SystemPrompt,
	}
	res, err := d.drv.Complete(context.Background(), dr)
	if err != nil {
		var ne *driver.NetworkError
		if errors.As(err, &ne) {
			return aitask.Result{}, &aitask.NetworkError{Kind: mapDriverKind(ne.Kind), Err: ne}
		}
		return aitask.Result{}, err
	}
	return aitask.Result{Text: res.Text, OutputTokens: res.OutputTokens}, nil
}

func (d *driverExecutor) callCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

// seqDriver is a thread-safe driver.Driver that returns a programmed result /
// per-call error sequence (for retry scenarios).
type seqDriver struct {
	mu     sync.Mutex
	calls  int
	result driver.Result
	errFn  func(call int) error
}

func (s *seqDriver) Complete(_ context.Context, _ driver.Request) (driver.Result, error) {
	s.mu.Lock()
	s.calls++
	n := s.calls
	s.mu.Unlock()
	if s.errFn != nil {
		return s.result, s.errFn(n)
	}
	return s.result, nil
}

func mapDriverKind(k driver.ErrorKind) aitask.ErrorKind {
	switch k {
	case driver.KindTimeout:
		return aitask.KindTimeout
	case driver.KindClientError:
		return aitask.KindClientError
	case driver.KindServerError:
		return aitask.KindServerError
	case driver.KindConnectionFailed:
		return aitask.KindConnectionFailed
	default:
		return aitask.ErrorKind(k)
	}
}

// newTestWorker wires a Worker over an in-memory repository, a fake driver
// executor and a fake budget, with a recorded sleep. queueName defaults to
// QueueNameAITask.
func newTestWorker(t *testing.T, queueName string, drv driver.Driver, bdg *fakeBudget, queue queuePopClient) (*Worker, *aitask.MemoryRepository, *driverExecutor, *fakeBudget, *[]time.Duration) {
	t.Helper()
	if queueName == "" {
		queueName = QueueNameAITask
	}
	repo := aitask.NewMemoryRepository()
	exec := &driverExecutor{drv: drv}
	if bdg == nil {
		bdg = &fakeBudget{remaining: true, costFactor: 2}
	}
	sleeps := &[]time.Duration{}
	w := NewWorker(queueName, repo, exec, bdg, queue, "")
	w.sleep = func(_ context.Context, d time.Duration) error {
		*sleeps = append(*sleeps, d)
		return nil
	}
	return w, repo, exec, bdg, sleeps
}

// enqueue writes a queued ai_task row and returns its id.
func enqueue(t *testing.T, repo *aitask.MemoryRepository) int64 {
	t.Helper()
	id, err := aitask.New(repo, nil).Enqueue(context.Background(), aitask.EnqueueInput{
		Prompt: "hello", PromptVersion: "v1", Scope: "ai",
		Driver: driver.DriverOpenAICompatible, Model: "gpt-4o-mini",
		MaxOutputTokens: 100,
	})
	if err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}
	return id
}

// forceTerminal moves a task into a terminal status via the public guarded
// transitions (no executor call), for late-delivery tests.
func forceTerminal(t *testing.T, repo *aitask.MemoryRepository, id int64, status aitask.Status) {
	t.Helper()
	if ok, err := repo.MarkProcessing(context.Background(), id); err != nil || !ok {
		t.Fatalf("MarkProcessing() = (%v, %v), want (true, nil)", ok, err)
	}
	switch status {
	case aitask.StatusDone:
		if ok, err := repo.MarkDone(context.Background(), id, aitask.DoneInput{Output: "late", OutputTokens: 1, CostCents: 2}); err != nil || !ok {
			t.Fatalf("MarkDone() = (%v, %v), want (true, nil)", ok, err)
		}
	case aitask.StatusFailed:
		if ok, err := repo.MarkFailed(context.Background(), id, "late"); err != nil || !ok {
			t.Fatalf("MarkFailed() = (%v, %v), want (true, nil)", ok, err)
		}
	default:
		t.Fatalf("forceTerminal: unsupported status %s", status.String())
	}
}

// TestBudgetServiceSatisfiesBudgetGuard pins the production budget service to
// the worker's BudgetGuard contract.
func TestBudgetServiceSatisfiesBudgetGuard(t *testing.T) {
	var _ BudgetGuard = (*budget.Service)(nil)
}

// TestQueueRegistryRoles pins the dual-role isolation contract against the
// authoritative registry (jobs/task/registry.go): ai.task → RoleQueue,
// ai.task.member → RoleQueueAIMember.
func TestQueueRegistryRoles(t *testing.T) {
	e, err := jobstask.Registry.Get(QueueNameAITask)
	if err != nil {
		t.Fatalf("Get(ai.task): %v", err)
	}
	if e.Role != jobstask.RoleQueue {
		t.Fatalf("ai.task role = %q, want %q", e.Role, jobstask.RoleQueue)
	}
	e, err = jobstask.Registry.Get(QueueNameAITaskMember)
	if err != nil {
		t.Fatalf("Get(ai.task.member): %v", err)
	}
	if e.Role != jobstask.RoleQueueAIMember {
		t.Fatalf("ai.task.member role = %q, want %q", e.Role, jobstask.RoleQueueAIMember)
	}
}

func TestWorkerRunOnceDeliversDone(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "ok", OutputTokens: 7}}
	w, repo, exec, bdg, _ := newTestWorker(t, QueueNameAITask, fake, nil, nil)
	id := enqueue(t, repo)

	queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}
	w.queue = queue

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}
	if queue.calls != 1 {
		t.Fatalf("BLPop calls = %d, want 1", queue.calls)
	}
	if exec.callCount() != 1 {
		t.Fatalf("executor calls = %d, want 1", exec.callCount())
	}

	row, found, err := repo.Find(context.Background(), id)
	if err != nil || !found {
		t.Fatalf("Find(%d) = (found=%v, err=%v)", id, found, err)
	}
	if row.Status != aitask.StatusDone {
		t.Fatalf("status = %s, want done", row.Status.String())
	}
	if row.Output != "ok" || row.OutputTokens != 7 {
		t.Fatalf("output=%q tokens=%d, want ok/7", row.Output, row.OutputTokens)
	}
	// SetCostFor(budget.CostForOutputTokens) must have written cost_cents =
	// outputTokens * costFactor (7*2), and RecordSpend must have received the
	// exact same value once.
	if row.CostCents != 14 {
		t.Fatalf("cost_cents = %d, want 14 (7 tokens * factor 2)", row.CostCents)
	}
	if bdg.spendCount() != 1 || len(bdg.spends) != 1 || bdg.spends[0] != 14 {
		t.Fatalf("RecordSpend calls = %v, want exactly [14]", bdg.spends)
	}
}

func TestWorkerRunOnceDeliversDoneForMemberQueue(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "img", OutputTokens: 3}}
	w, repo, exec, bdg, _ := newTestWorker(t, QueueNameAITaskMember, fake, nil, nil)
	id := enqueue(t, repo)

	queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task.member}", id)}
	w.queue = queue

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}
	if exec.callCount() != 1 {
		t.Fatalf("executor calls = %d, want 1", exec.callCount())
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != aitask.StatusDone {
		t.Fatalf("status = %s, want done", row.Status.String())
	}
	if row.CostCents != 6 || bdg.spendCount() != 1 || bdg.spends[0] != 6 {
		t.Fatalf("cost_cents=%d spends=%v, want 6/[6]", row.CostCents, bdg.spends)
	}
}

func TestWorkerConcurrentSingleClaim(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "ok", OutputTokens: 5}}
	bdg := &fakeBudget{remaining: true, costFactor: 2}
	repo := aitask.NewMemoryRepository()
	exec := &driverExecutor{drv: fake}
	id := enqueue(t, repo)

	// Two workers, each consuming the same task_id (at-least-once duplicate
	// delivery), sharing one repo / executor / budget.
	const n = 2
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		w := NewWorker(QueueNameAITask, repo, exec, bdg, &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}, "")
		w.sleep = func(_ context.Context, _ time.Duration) error { return nil }
		go func() { _, err := w.RunOnce(context.Background()); results <- err }()
	}
	for i := 0; i < n; i++ {
		if err := <-results; err != nil {
			t.Fatalf("RunOnce() error = %v", err)
		}
	}

	if exec.callCount() != 1 {
		t.Fatalf("executor calls = %d, want exactly 1 (one worker claims)", exec.callCount())
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != aitask.StatusDone {
		t.Fatalf("status = %s, want done", row.Status.String())
	}
	if bdg.spendCount() != 1 {
		t.Fatalf("RecordSpend calls = %d, want exactly 1", bdg.spendCount())
	}
}

func TestWorkerBudgetExhaustedMarksFailedWithoutModelCall(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "ok", OutputTokens: 5}}
	bdg := &fakeBudget{remaining: false, costFactor: 2}
	w, repo, exec, _, _ := newTestWorker(t, QueueNameAITask, fake, bdg, nil)
	id := enqueue(t, repo)

	queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}
	w.queue = queue

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}

	if exec.callCount() != 0 {
		t.Fatalf("executor calls = %d, want 0 (model must not be called)", exec.callCount())
	}
	if bdg.spendCount() != 0 {
		t.Fatalf("RecordSpend calls = %d, want 0 (no spend on a refused call)", bdg.spendCount())
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != aitask.StatusFailed {
		t.Fatalf("status = %s, want failed", row.Status.String())
	}
	if row.Error != budget.ReasonDailySpendLimitReached {
		t.Fatalf("error = %q, want %q", row.Error, budget.ReasonDailySpendLimitReached)
	}
}

func TestWorkerLateDeliveryDoesNotOverwriteTerminal(t *testing.T) {
	for _, terminal := range []aitask.Status{aitask.StatusDone, aitask.StatusFailed} {
		t.Run(terminal.String(), func(t *testing.T) {
			fake := &driver.FakeDriver{Result: driver.Result{Text: "ok", OutputTokens: 5}}
			bdg := &fakeBudget{remaining: true, costFactor: 2}
			w, repo, exec, _, _ := newTestWorker(t, QueueNameAITask, fake, bdg, nil)
			id := enqueue(t, repo)
			forceTerminal(t, repo, id, terminal)

			queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}
			w.queue = queue

			processed, err := w.RunOnce(context.Background())
			if err != nil {
				t.Fatalf("RunOnce() error = %v", err)
			}
			if !processed {
				t.Fatal("RunOnce processed = false, want true (popped and acked)")
			}
			if exec.callCount() != 0 {
				t.Fatalf("executor calls = %d, want 0 (late delivery)", exec.callCount())
			}
			if bdg.spendCount() != 0 {
				t.Fatalf("RecordSpend calls = %d, want 0", bdg.spendCount())
			}
			row, _, _ := repo.Find(context.Background(), id)
			if row.Status != terminal {
				t.Fatalf("status = %s, want unchanged terminal %s", row.Status.String(), terminal.String())
			}
		})
	}
}

func TestWorkerRetryableThenSuccess(t *testing.T) {
	drv := &seqDriver{result: driver.Result{Text: "ok", OutputTokens: 4}}
	drv.errFn = func(call int) error {
		if call == 1 {
			return &driver.NetworkError{Kind: driver.KindServerError, StatusCode: 500}
		}
		return nil
	}
	bdg := &fakeBudget{remaining: true, costFactor: 2}
	w, repo, exec, _, sleeps := newTestWorker(t, QueueNameAITask, drv, bdg, nil)
	id := enqueue(t, repo)
	queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}
	w.queue = queue

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}
	if exec.callCount() != 2 {
		t.Fatalf("executor calls = %d, want 2 (retry then success)", exec.callCount())
	}
	if len(*sleeps) != 1 || (*sleeps)[0] != 30*time.Second {
		t.Fatalf("sleeps = %v, want [30s] (RetryableError.Delay on attempt 1)", *sleeps)
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != aitask.StatusDone {
		t.Fatalf("status = %s, want done", row.Status.String())
	}
	if row.CostCents != 8 || bdg.spendCount() != 1 || bdg.spends[0] != 8 {
		t.Fatalf("cost_cents=%d spends=%v, want 8/[8]", row.CostCents, bdg.spends)
	}
}

func TestWorkerRetryExhausted(t *testing.T) {
	drv := &seqDriver{}
	drv.errFn = func(int) error {
		return &driver.NetworkError{Kind: driver.KindConnectionFailed, Reason: "dial refused"}
	}
	bdg := &fakeBudget{remaining: true, costFactor: 2}
	w, repo, exec, _, sleeps := newTestWorker(t, QueueNameAITask, drv, bdg, nil)
	id := enqueue(t, repo)
	queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}
	w.queue = queue

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}
	if exec.callCount() != 3 {
		t.Fatalf("executor calls = %d, want 3 (MAX_ATTEMPTS)", exec.callCount())
	}
	if len(*sleeps) != 2 || (*sleeps)[0] != 30*time.Second || (*sleeps)[1] != 60*time.Second {
		t.Fatalf("sleeps = %v, want [30s 60s]", *sleeps)
	}
	if bdg.spendCount() != 0 {
		t.Fatalf("RecordSpend calls = %d, want 0 (never completed)", bdg.spendCount())
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != aitask.StatusFailed {
		t.Fatalf("status = %s, want failed", row.Status.String())
	}
	if !strings.HasPrefix(row.Error, "connection_failed: ") {
		t.Fatalf("error = %q, want the classified connection_failed reason", row.Error)
	}
}

func TestWorkerNonRetryableFails(t *testing.T) {
	drv := &seqDriver{}
	drv.errFn = func(int) error {
		return &driver.NetworkError{Kind: driver.KindClientError, StatusCode: 400}
	}
	bdg := &fakeBudget{remaining: true, costFactor: 2}
	w, repo, exec, _, sleeps := newTestWorker(t, QueueNameAITask, drv, bdg, nil)
	id := enqueue(t, repo)
	queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}
	w.queue = queue

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}
	if exec.callCount() != 1 {
		t.Fatalf("executor calls = %d, want 1 (no retry for client error)", exec.callCount())
	}
	if len(*sleeps) != 0 {
		t.Fatalf("sleeps = %v, want none (non-retryable)", *sleeps)
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != aitask.StatusFailed {
		t.Fatalf("status = %s, want failed", row.Status.String())
	}
}

func TestWorkerBudgetCounterDownFailsClosed(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "ok", OutputTokens: 5}}
	bdg := &fakeBudget{remaining: true, remainingErr: budget.ErrDependencyUnavailable, costFactor: 2}
	w, repo, exec, _, _ := newTestWorker(t, QueueNameAITask, fake, bdg, nil)
	id := enqueue(t, repo)
	queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}
	w.queue = queue

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}
	if exec.callCount() != 0 {
		t.Fatalf("executor calls = %d, want 0 (fail closed before the call)", exec.callCount())
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != aitask.StatusFailed || row.Error != budget.CodeDependencyUnavailable {
		t.Fatalf("status=%s error=%q, want failed/dependency_unavailable", row.Status.String(), row.Error)
	}
}

func TestWorkerIdleNoJob(t *testing.T) {
	w, _, _, _, _ := newTestWorker(t, QueueNameAITask, &driver.FakeDriver{}, nil, nil)
	queue := &fakePopClient{cmd: popNil()}
	w.queue = queue

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if processed {
		t.Fatal("RunOnce processed = true, want false (no job)")
	}
	if queue.calls != 1 {
		t.Fatalf("BLPop calls = %d, want 1", queue.calls)
	}
}

func TestWorkerNilDepsFailClosed(t *testing.T) {
	repo := aitask.NewMemoryRepository()
	exec := &driverExecutor{drv: &driver.FakeDriver{}}
	bdg := &fakeBudget{remaining: true, costFactor: 2}
	pop := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", 1)}

	cases := []struct {
		name string
		w    *Worker
	}{
		{"nil repo", NewWorker(QueueNameAITask, nil, exec, bdg, pop, "")},
		{"nil exec", NewWorker(QueueNameAITask, repo, nil, bdg, pop, "")},
		{"nil budget", NewWorker(QueueNameAITask, repo, exec, nil, pop, "")},
		{"nil queue", NewWorker(QueueNameAITask, repo, exec, bdg, nil, "")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.w.RunOnce(context.Background()); err == nil {
				t.Fatalf("RunOnce() error = nil, want error (fail closed)")
			}
		})
	}
	// Missing deps must fail before any destructive pop.
	if pop.calls != 0 {
		t.Fatalf("BLPop calls = %d, want 0 (must not pop before dependency check)", pop.calls)
	}
}

func TestWorkerQueueValidation(t *testing.T) {
	repo := aitask.NewMemoryRepository()
	exec := &driverExecutor{drv: &driver.FakeDriver{}}
	bdg := &fakeBudget{remaining: true, costFactor: 2}

	// An unknown queue name fails closed.
	w := NewWorker("schedule.run", repo, exec, bdg, &fakePopClient{cmd: popNil()}, "")
	if _, err := w.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce(wrong queue) error = nil, want error")
	}

	// Both AI queue names validate (RunOnce with an idle queue returns no error).
	for _, name := range []string{QueueNameAITask, QueueNameAITaskMember} {
		w := NewWorker(name, repo, exec, bdg, &fakePopClient{cmd: popNil()}, "")
		processed, err := w.RunOnce(context.Background())
		if err != nil {
			t.Fatalf("RunOnce(%s) error = %v, want nil", name, err)
		}
		if processed {
			t.Fatalf("RunOnce(%s) processed = true, want false (idle)", name)
		}
	}
}

// TestD14 is the D14 domain acceptance entry for the AI task worker slice
// (docs/AGENTS.md TestDxx). It covers the G03 replay-idempotency behaviours and
// the daily-spend-ceiling stop: a task is advanced exactly once under duplicate
// delivery, the spend ceiling refuses the model call and records the terminal
// reason, and a late delivery never overwrites a terminal state.
func TestD14(t *testing.T) {
	t.Run("G03/concurrent_workers_advance_once_fake_driver_called_once_done", func(t *testing.T) {
		fake := &driver.FakeDriver{Result: driver.Result{Text: "ok", OutputTokens: 5}}
		bdg := &fakeBudget{remaining: true, costFactor: 2}
		repo := aitask.NewMemoryRepository()
		exec := &driverExecutor{drv: fake}
		id := enqueue(t, repo)

		const n = 2
		results := make(chan error, n)
		for i := 0; i < n; i++ {
			w := NewWorker(QueueNameAITask, repo, exec, bdg, &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}, "")
			w.sleep = func(_ context.Context, _ time.Duration) error { return nil }
			go func() { _, err := w.RunOnce(context.Background()); results <- err }()
		}
		for i := 0; i < n; i++ {
			if err := <-results; err != nil {
				t.Fatalf("RunOnce() error = %v", err)
			}
		}
		if exec.callCount() != 1 {
			t.Fatalf("executor calls = %d, want 1", exec.callCount())
		}
		row, _, _ := repo.Find(context.Background(), id)
		if row.Status != aitask.StatusDone {
			t.Fatalf("status = %s, want done", row.Status.String())
		}
		if bdg.spendCount() != 1 {
			t.Fatalf("RecordSpend calls = %d, want 1", bdg.spendCount())
		}
	})

	t.Run("G03/spend_ceiling_exhausted_fails_without_model_call", func(t *testing.T) {
		fake := &driver.FakeDriver{Result: driver.Result{Text: "ok", OutputTokens: 5}}
		bdg := &fakeBudget{remaining: false, costFactor: 2}
		w, repo, exec, _, _ := newTestWorker(t, QueueNameAITask, fake, bdg, nil)
		id := enqueue(t, repo)
		queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}
		w.queue = queue

		if _, err := w.RunOnce(context.Background()); err != nil {
			t.Fatalf("RunOnce() error = %v", err)
		}
		if exec.callCount() != 0 {
			t.Fatalf("executor calls = %d, want 0", exec.callCount())
		}
		row, _, _ := repo.Find(context.Background(), id)
		if row.Status != aitask.StatusFailed || row.Error != budget.ReasonDailySpendLimitReached {
			t.Fatalf("status=%s error=%q, want failed/daily_spend_limit_reached", row.Status.String(), row.Error)
		}
	})

	t.Run("G03/late_delivery_does_not_overwrite_terminal", func(t *testing.T) {
		fake := &driver.FakeDriver{Result: driver.Result{Text: "ok", OutputTokens: 5}}
		bdg := &fakeBudget{remaining: true, costFactor: 2}
		w, repo, exec, _, _ := newTestWorker(t, QueueNameAITask, fake, bdg, nil)
		id := enqueue(t, repo)
		forceTerminal(t, repo, id, aitask.StatusDone)
		queue := &fakePopClient{cmd: popTask(t, "{queues:ai.task}", id)}
		w.queue = queue

		if _, err := w.RunOnce(context.Background()); err != nil {
			t.Fatalf("RunOnce() error = %v", err)
		}
		if exec.callCount() != 0 {
			t.Fatalf("executor calls = %d, want 0", exec.callCount())
		}
		row, _, _ := repo.Find(context.Background(), id)
		if row.Status != aitask.StatusDone {
			t.Fatalf("status = %s, want unchanged done", row.Status.String())
		}
	})
}
