// Package taskworker implements the ai.task / ai.task.member queue consumers
// (v11 app/common/job/Ai/TaskJob.php + AiJobService::deliver). It is the
// at-least-once delivery loop that turns a popped {task_id} into a finished
// ai_task row: BLPop one task id, then run task.Service.Deliver with the three
// D14 budget/task boundaries wired in:
//
//   - pre-call spend ceiling (停止式): before the outbound call the worker asks
//     budget.HasSpendBudgetRemaining; false → the task is marked failed with
//     daily_spend_limit_reached and the model is never called. The check runs
//     inside the Executor boundary, i.e. after Deliver has claimed the task
//     (queued→processing), because MarkFailed only matches a processing row —
//     a pre-claim check would leave the task stuck queued.
//   - post-call spend accounting: on a successful completion the worker calls
//     budget.RecordSpend with the cost produced by budget.CostForOutputTokens,
//     which is the same function wired into task.Service.SetCostFor so the
//     task's cost_cents column and the accumulated daily spend agree exactly.
//   - retry classification: a retryable network failure surfaced by Deliver as
//     *task.RetryableError is re-delivered after RetryableError.Delay() (30s,
//     60s, then terminal), mirroring TaskJob::release(RETRY_DELAY_SECONDS *
//     attempts) with MAX_ATTEMPTS=3.
//
// Dual-role isolation follows jobs/task.QueueRegistry (issue #2010): ai.task is
// consumed by the default `queue` worker role and ai.task.member by the
// dedicated `queue-ai-member` role. The worker is constructed for exactly one
// of those two queue names and only BLPop's its own list key, so a long-running
// member image/playlist job can never head-of-line block a backend ai.task job
// (and vice versa).
//
// The package is pure orchestration over injected boundaries. The outbound
// call is a task.Executor (tests use driver.FakeDriver behind a mapping
// adapter), the budget guard is the BudgetGuard interface (satisfied by
// *budget.Service), persistence is task.Repository (tests use
// task.MemoryRepository) and the queue is a narrow BLPop command surface (tests
// use a scripted fake). No Valkey / MySQL / network / real model call is made
// here: tests run entirely in memory.
package taskworker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	aitask "github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
	jobstask "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/task"
)

// Queue names this worker consumes. They are the two AI task queues registered
// in jobs/task.QueueRegistry (RoleQueue / RoleQueueAIMember respectively); the
// worker pins them verbatim so the physical list key matches v11's
// `{queues:<name>}` shape written by the producer.
const (
	// QueueNameAITask is the backend AI call queue (role queue).
	QueueNameAITask = "ai.task"
	// QueueNameAITaskMember is the member AI async task queue (role
	// queue-ai-member, issue #2010).
	QueueNameAITaskMember = "ai.task.member"
)

// BudgetGuard is the narrow budget surface the worker needs (v11 AiBudgetGuard
// methods the job worker calls): the pre-call spend-ceiling read, the cost
// computation and the post-call spend accumulation. *budget.Service satisfies
// it; tests inject a stand-in.
type BudgetGuard interface {
	// HasSpendBudgetRemaining reports whether the day's accumulated spend is
	// still below the daily spend limit (read-only). false stops the worker
	// before the outbound call.
	HasSpendBudgetRemaining(ctx context.Context, scope string) (bool, error)
	// CostForOutputTokens converts a real output-token count into a cost in
	// cents for the task's scope (wired into task.Service.SetCostFor).
	CostForOutputTokens(scope string, outputTokens int) int
	// RecordSpend atomically accumulates costCents into the day's spend counter.
	RecordSpend(ctx context.Context, scope string, costCents int) error
}

// queuePopClient is the narrow Valkey command surface the consumer needs: BLPop
// (blocking destructive pop). There is deliberately no DEL/FLUSH, so a
// mis-wired consumer can never clear the queue.
type queuePopClient interface {
	BLPop(ctx context.Context, timeout time.Duration, keys ...string) *redis.StringSliceCmd
}

// popTimeout is the idle wait for RunOnce: BLPop blocks at most this long with
// no task before returning redis.Nil (no task). Short enough for the caller to
// poll/exit, long enough to avoid busy-waiting.
const popTimeout = 2 * time.Second

// taskPayload is the job payload a worker consumes (v11 TaskJob data
// ['task_id'=>int]).
type taskPayload struct {
	TaskID int64 `json:"task_id"`
}

// Worker consumes one AI task queue. It processes one task per RunOnce call;
// the long-running multi-task loop is the caller's (wave10 worker process)
// around RunOnce/Run, exactly like the schedule worker.
type Worker struct {
	queueName string
	repo      aitask.Repository
	exec      aitask.Executor
	budget    BudgetGuard
	queue     queuePopClient
	prefix    string
	sleep     func(ctx context.Context, d time.Duration) error
}

// NewWorker returns a Worker consuming queueName (one of QueueNameAITask /
// QueueNameAITaskMember). repo drives the ai_task state machine, exec performs
// the outbound call, budget enforces the spend ceilings, queue is the BLPop
// command surface and prefix is the queue-list key prefix (empty = bare v11
// key). All dependencies are required and validated fail-closed at RunOnce
// (never panic, never pop before the dependencies are known to be present).
func NewWorker(queueName string, repo aitask.Repository, exec aitask.Executor, budget BudgetGuard, queue queuePopClient, prefix string) *Worker {
	return &Worker{
		queueName: queueName,
		repo:      repo,
		exec:      exec,
		budget:    budget,
		queue:     queue,
		prefix:    prefix,
		sleep:     defaultSleep,
	}
}

// NewValkeyWorker returns a Worker over a go-redis command surface (*redis.Client
// / *redis.ClusterClient / redis.UniversalClient). It is the production wiring;
// the list it consumes is the same key the ai.task/ai.task.member producer
// pushes onto.
func NewValkeyWorker(queueName string, repo aitask.Repository, exec aitask.Executor, budget BudgetGuard, cmd redis.Cmdable, prefix string) *Worker {
	return NewWorker(queueName, repo, exec, budget, redisPopClient{cmd: cmd}, prefix)
}

// RunOnce pops and processes at most one task. processed=true means a task was
// popped (whether it finished, failed or was skipped); error reports only
// infrastructure failures (queue read/decode failure, missing dependency,
// repository/budget plumbing). A task's own terminal failure is recorded on the
// ai_task row, not returned here.
func (w *Worker) RunOnce(ctx context.Context) (bool, error) {
	if err := w.validateDeps(); err != nil {
		return false, err
	}
	if err := w.validateQueue(); err != nil {
		return false, err
	}
	taskID, popped, err := w.pop(ctx)
	if err != nil {
		return false, err
	}
	if !popped {
		return false, nil
	}
	if err := w.deliver(ctx, taskID); err != nil {
		return true, err
	}
	return true, nil
}

// Run loops until ctx is cancelled. With no task it idles for popTimeout (no
// busy-wait); any infrastructure error aborts the loop (the caller decides to
// retry or exit).
func (w *Worker) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := w.RunOnce(ctx); err != nil {
			return err
		}
	}
}

// validateDeps checks every required dependency before any destructive pop, so
// a mis-wired worker can never consume a task it cannot process (BLPop is a
// destructive read; popping before the deps are known present would drop the
// job and leave the ai_task row stuck queued).
func (w *Worker) validateDeps() error {
	switch {
	case w.repo == nil:
		return errors.New("taskworker: repository not wired (missing dependency)")
	case w.exec == nil:
		return errors.New("taskworker: executor not wired (missing dependency)")
	case w.budget == nil:
		return errors.New("taskworker: budget guard not wired (missing dependency)")
	case w.queue == nil:
		return errors.New("taskworker: queue client not wired (missing dependency)")
	default:
		return nil
	}
}

// validateQueue pins the worker's queue name to the two registered AI task
// queues and their QueueRegistry roles (the dual-role isolation contract). A
// worker misconfigured with any other name fails closed instead of silently
// consuming the wrong list.
func (w *Worker) validateQueue() error {
	switch w.queueName {
	case QueueNameAITask, QueueNameAITaskMember:
	default:
		return fmt.Errorf("taskworker: unsupported queue name %q (want %q or %q)", w.queueName, QueueNameAITask, QueueNameAITaskMember)
	}

	entry, err := jobstask.Registry.Get(w.queueName)
	if err != nil {
		return fmt.Errorf("taskworker: queue %q not registered: %w", w.queueName, err)
	}
	wantRole := jobstask.RoleQueue
	if w.queueName == QueueNameAITaskMember {
		wantRole = jobstask.RoleQueueAIMember
	}
	if entry.Role != wantRole {
		return fmt.Errorf("taskworker: queue %q registered role %q, want %q", w.queueName, entry.Role, wantRole)
	}
	return nil
}

// pop blocks on the worker's list and decodes one {task_id} payload.
func (w *Worker) pop(ctx context.Context) (int64, bool, error) {
	res := w.queue.BLPop(ctx, popTimeout, w.queueKey())
	if err := res.Err(); err != nil {
		if errors.Is(err, redis.Nil) {
			return 0, false, nil // idle timeout, no task
		}
		return 0, false, fmt.Errorf("taskworker: blpop %s: %w", w.queueKey(), err)
	}
	vals, err := res.Result()
	if err != nil {
		return 0, false, fmt.Errorf("taskworker: blpop result: %w", err)
	}
	if len(vals) < 2 {
		return 0, false, fmt.Errorf("taskworker: blpop returned %d elements, want [key, value]", len(vals))
	}
	var p taskPayload
	if err := json.Unmarshal([]byte(vals[1]), &p); err != nil {
		return 0, false, fmt.Errorf("taskworker: decode payload %q: %w", vals[1], err)
	}
	if p.TaskID <= 0 {
		return 0, false, fmt.Errorf("taskworker: payload has invalid task_id %d", p.TaskID)
	}
	return p.TaskID, true, nil
}

// deliver runs the full delivery of one task to a terminal state (done /
// failed / no-op). It mirrors v11 TaskJob.process over task.Service.Deliver:
// capture the task's budget scope once (immutable after enqueue), then Deliver;
// a *task.RetryableError re-delivers after its Delay(), anything else either
// returns the infrastructure error or (on nil) records the spend for a task
// this attempt actually completed.
func (w *Worker) deliver(ctx context.Context, taskID int64) error {
	row, found, err := w.repo.Find(ctx, taskID)
	if err != nil {
		return err
	}
	if !found {
		return nil // late delivery of a deleted task: no-op
	}
	scope := row.Scope

	for {
		// A fresh budget-aware executor per attempt: the pre-call spend check
		// and the "did this attempt complete a model call" signal are
		// per-attempt state and must not leak across retries.
		exec := &budgetExecutor{inner: w.exec, budget: w.budget, scope: scope}
		svc := aitask.New(w.repo, exec)
		svc.SetCostFor(w.budget.CostForOutputTokens)

		err := svc.Deliver(ctx, taskID)
		var re *aitask.RetryableError
		if errors.As(err, &re) {
			if serr := w.sleep(ctx, re.Delay()); serr != nil {
				return serr
			}
			continue
		}
		if err != nil {
			return err
		}
		if exec.completed {
			// The task reached done on this attempt; accumulate the spend once
			// with the cost CostForOutputTokens produced (the same value
			// SetCostFor wrote into the task's cost_cents column).
			return w.budget.RecordSpend(ctx, scope, exec.costCents)
		}
		return nil
	}
}

// budgetExecutor is the pre-call spend ceiling + completion signal. It is the
// Executor boundary Deliver invokes after claiming the task and before the real
// outbound call: HasSpendBudgetRemaining false (or the counter failing) stops
// the call and surfaces a failure Deliver turns into MarkFailed; a successful
// inner call records the cost for the worker's post-delivery RecordSpend.
type budgetExecutor struct {
	inner  aitask.Executor
	budget BudgetGuard
	scope  string

	completed bool
	costCents int
}

// Complete implements aitask.Executor.
func (b *budgetExecutor) Complete(ctx context.Context, req aitask.Request) (aitask.Result, error) {
	ok, err := b.budget.HasSpendBudgetRemaining(ctx, b.scope)
	if err != nil {
		// Budget counter unavailable → fail closed (no call, task failed with
		// the budget error's machine reason, e.g. dependency_unavailable).
		return aitask.Result{}, err
	}
	if !ok {
		// Spend ceiling reached → the task is marked failed with
		// daily_spend_limit_reached (budget.ReasonDailySpendLimitReached) and
		// the model is never called.
		return aitask.Result{}, errSpendLimitReached
	}

	result, err := b.inner.Complete(ctx, req)
	if err != nil {
		return aitask.Result{}, err
	}
	b.completed = true
	b.costCents = b.budget.CostForOutputTokens(b.scope, result.OutputTokens)
	return result, nil
}

// errSpendLimitReached is the Executor signal for "daily spend ceiling reached".
// Its Error() string is exactly the v11 failure reason, so task.Service.Deliver's
// error classification stores it verbatim on the ai_task.error column.
var errSpendLimitReached = errors.New(budget.ReasonDailySpendLimitReached)

// queueKey returns the physical list key, matching the producer's
// `{queues:<name>}` hash-tag shape (the tag keeps the list and its
// :delayed/:reserved siblings on one cluster slot).
func (w *Worker) queueKey() string {
	return w.prefix + "{queues:" + w.queueName + "}"
}

// defaultSleep waits d or until ctx is cancelled, returning ctx.Err() on
// cancellation.
func defaultSleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// redisPopClient adapts a go-redis command surface to queuePopClient. The zero
// value is unusable; construct via NewValkeyWorker.
type redisPopClient struct {
	cmd redis.Cmdable
}

// BLPop implements queuePopClient. A nil command surface fails closed: it
// returns a command carrying an error, never panics.
func (r redisPopClient) BLPop(ctx context.Context, timeout time.Duration, keys ...string) *redis.StringSliceCmd {
	if r.cmd == nil {
		cmd := redis.NewStringSliceCmd(ctx)
		cmd.SetErr(errNilRedisClient)
		return cmd
	}
	return r.cmd.BLPop(ctx, timeout, keys...)
}

// errNilRedisClient mirrors the schedule worker's fail-closed producer/consumer
// symmetric sentinel.
var errNilRedisClient = errors.New("taskworker: nil redis client")
