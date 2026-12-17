package task

import (
	"context"
	"errors"
)

// ErrListUnavailable is returned by Service.ListForUser when the service was
// constructed with New (claim-only) and no ListStore was wired via NewWithList.
var ErrListUnavailable = errors.New("task: task list store not wired")

// TaskWithProgress is one enabled task plus the member's current-period
// progress and claim status, mirroring the per-task shape returned by v11
// TaskService::listForUser (GET /api/tasks). The task's reward points, target,
// action, name and type ride along on the embedded Task.
type TaskWithProgress struct {
	Task
	// Progress is the task_log.progress count for the current period (0 when
	// no task_log row exists yet).
	Progress int64
	// Status is the task_log.status claim state for the current period
	// (StatusInProgress when no task_log row exists yet).
	Status Status
}

// ListStore is the persistence boundary for the read-only task list
// (GET /api/tasks). It is separate from Repository (the claim-side boundary)
// so a claim-only adapter need not change. The integrator implements it against
// the task / task_log tables; tests use an in-memory implementation.
type ListStore interface {
	// ListEnabledTasks loads every enabled task (WHERE status=1), ordered by
	// sort asc then id asc, mirroring v11 listForUser()'s first query
	// `... WHERE status = 1 ORDER BY sort ASC, id ASC`. Disabled tasks
	// (status=0) are excluded.
	ListEnabledTasks(ctx context.Context) ([]Task, error)

	// FindLog loads the task_log row for this user/task/period
	// (WHERE user_id=? AND task_id=? AND log_date=?), mirroring listForUser()'s
	// per-task lookup. It returns the row's progress and status. A missing row
	// returns found=false.
	FindLog(ctx context.Context, userID, taskID int64, logDate string) (*TaskLog, bool, error)
}

// ListForUser returns every enabled task with the member's current-period
// progress and claim status, mirroring v11 TaskService::listForUser
// (GET /api/tasks).
//
// For each enabled task the period date is resolved with ResolveLogDate: a
// daily task (type=1) keys to today's date and gets a fresh row each day, while
// an onboarding task (type=2) keys to the sentinel 1970-01-01 (one row for the
// member's whole life). A missing progress row is reported as Progress=0 and
// Status=StatusInProgress (0), matching v11's defaults; a daily row dated
// before today is simply not found and therefore also reads as the zero state.
//
// There is no client progress-report endpoint: the list only reads progress the
// server already wrote (TaskProgressService.Increment) and never mutates it
// (v11 Task.php:32 class note).
func (s *Service) ListForUser(ctx context.Context, uid int64) ([]TaskWithProgress, error) {
	if s.list == nil {
		return nil, ErrListUnavailable
	}

	tasks, err := s.list.ListEnabledTasks(ctx)
	if err != nil {
		return nil, err
	}

	now := s.now()
	items := make([]TaskWithProgress, 0, len(tasks))
	for _, t := range tasks {
		logDate := ResolveLogDate(t.Type, now)
		row, found, err := s.list.FindLog(ctx, uid, t.ID, logDate)
		if err != nil {
			return nil, err
		}

		item := TaskWithProgress{Task: t, Progress: 0, Status: StatusInProgress}
		if found && row != nil {
			item.Progress = row.Progress
			item.Status = row.Status
		}
		items = append(items, item)
	}
	return items, nil
}
