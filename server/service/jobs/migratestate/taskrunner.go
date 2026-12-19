package migratestate

import (
	"context"
	crand "crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/task"
	"gorm.io/gorm"
)

const (
	// runKey is the singleton business key of the migrate run in jobs_task. It
	// is fixed so the unique index on jobs_task.key is the concurrency guard:
	// at most one row ever carries this key, and it is either the in-flight run
	// or (after reset) the run being re-queued.
	runKey = "system.migrate"
	// queueName is the registered queue name (task.Registry, role queue-db).
	queueName = "system.migrate"
)

// TaskRunner adapts the generic task foundation (the jobs_task table plus the
// registered system.migrate queue) to the migrate-run Runner contract. It owns
// the single-flight rule:
//
//   - no run exists → enqueue a fresh queued row;
//   - a queued/running run exists → ErrMigrationAlreadyRunning (422);
//   - a terminal (done/failed) run exists → reset it in place to queued for a
//     fresh run (the v11 "re-trigger after completion" path);
//   - an unrecognized status → ErrUnknownRunState (reject, never proceed).
type TaskRunner struct {
	db    *gorm.DB
	tasks *task.Service
}

// NewTaskRunner returns a TaskRunner over db. It reuses task.Service (built from
// the same db) for Enqueue and Get; the single-flight status check and the
// terminal reset are expressed directly over the jobs_task table.
func NewTaskRunner(db *gorm.DB) *TaskRunner {
	return &TaskRunner{db: db, tasks: task.New(db)}
}

// nextRunPayload returns a cryptographically random, process-independent payload
// nonce. Each enqueue therefore differs from any other (including across
// processes), so a concurrent fresh enqueue onto the same unique key surfaces as
// task.ErrKeyConflict (payload mismatch) rather than silently returning the
// winner's row — that is what lets the loser observe 422 instead of a false
// success.
func nextRunPayload() string {
	b := make([]byte, 16)
	_, _ = crand.Read(b) // crypto/rand never returns an error (crashes otherwise)
	return fmt.Sprintf(`{"nonce":"%x"}`, b)
}

// Trigger implements Runner.
func (r *TaskRunner) Trigger(ctx context.Context) (RunView, error) {
	cur, err := r.current(ctx)
	if err != nil {
		return RunView{}, err
	}
	if cur == nil {
		return r.enqueueFresh(ctx)
	}
	switch cur.Status {
	case task.StatusQueued, task.StatusRunning:
		return RunView{}, ErrMigrationAlreadyRunning
	case task.StatusDone, task.StatusFailed:
		t, err := r.reset(ctx, cur.ID)
		if err != nil {
			return RunView{}, err
		}
		return viewFromTask(t), nil
	default:
		return RunView{}, ErrUnknownRunState
	}
}

// enqueueFresh creates a new queued run. The unique payload nonce makes a
// concurrent enqueue of the same key fail with task.ErrKeyConflict, which is
// mapped to ErrMigrationAlreadyRunning (422).
func (r *TaskRunner) enqueueFresh(ctx context.Context) (RunView, error) {
	tk, err := r.tasks.Enqueue(ctx, task.EnqueueSpec{
		Key:     runKey,
		Queue:   queueName,
		Payload: nextRunPayload(),
		Recover: task.RecoverFail,
	})
	if err != nil {
		if errors.Is(err, task.ErrKeyConflict) {
			return RunView{}, ErrMigrationAlreadyRunning
		}
		return RunView{}, err
	}
	return viewFromTask(tk), nil
}

// current finds the singleton migrate task by key, returning nil when none.
func (r *TaskRunner) current(ctx context.Context) (*task.Task, error) {
	var t task.Task
	err := r.db.WithContext(ctx).Where("`key` = ?", runKey).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// reset returns a terminal run to queued in place (one conditional update),
// clearing the previous run's output/error and timestamps so the next delivery
// starts clean. The affected-row count is deliberately ignored: a concurrent
// reset has already won, and both callers then observe the same queued row —
// the v11 "re-trigger after completion" is idempotent at the state level, with
// the worker's execution lock (out of scope) preventing double application.
func (r *TaskRunner) reset(ctx context.Context, id uint64) (task.Task, error) {
	res := r.db.WithContext(ctx).
		Model(&task.Task{}).
		Where("id = ? AND status IN ?", id, []task.Status{task.StatusDone, task.StatusFailed}).
		Updates(map[string]any{
			"status":        task.StatusQueued,
			"attempts":      0,
			"result":        "",
			"error_code":    "",
			"error_message": "",
			"started_at":    gorm.Expr("NULL"),
			"finished_at":   gorm.Expr("NULL"),
			"updated_at":    time.Now(),
		})
	if res.Error != nil {
		return task.Task{}, res.Error
	}
	return r.tasks.Get(ctx, id)
}

// Run implements Runner: the current run view, nil when none.
func (r *TaskRunner) Run(ctx context.Context) (*RunView, error) {
	cur, err := r.current(ctx)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, nil
	}
	if !validStatus(cur.Status) {
		return nil, ErrUnknownRunState
	}
	v := viewFromTask(*cur)
	return &v, nil
}

// validStatus reports whether s is one of the four recognized task statuses.
func validStatus(s task.Status) bool {
	return s == task.StatusQueued || s == task.StatusRunning ||
		s == task.StatusDone || s == task.StatusFailed
}

// viewFromTask maps a jobs_task row to the public RunView.
func viewFromTask(t task.Task) RunView {
	v := RunView{
		ID:         t.ID,
		Status:     t.Status.String(),
		StartedAt:  t.StartedAt,
		FinishedAt: t.FinishedAt,
		ErrorCode:  t.ErrorCode,
	}
	switch t.Status {
	case task.StatusDone:
		v.Output = t.Result
	case task.StatusFailed:
		v.Output = t.ErrorMessage
	}
	return v
}
