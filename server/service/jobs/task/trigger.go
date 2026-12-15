package task

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// CodeScheduleAlreadyRunning is the v11 422 machine code for a manual trigger
// while the same schedule task is already running.
const CodeScheduleAlreadyRunning = "schedule_already_running"

// ErrScheduleAlreadyRunning is returned by Trigger when another execution
// already holds the task (the foundation-level analogue of v11
// ScheduleService::trigger returning 422 schedule_already_running).
var ErrScheduleAlreadyRunning = errors.New("task: " + CodeScheduleAlreadyRunning)

// Code maps the foundation errors to their HTTP machine codes. It returns ""
// for infrastructure errors so adapters surface them as 500 rather than
// misclassifying them as business rejections.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrScheduleAlreadyRunning):
		return CodeScheduleAlreadyRunning
	case errors.Is(err, ErrUnknownQueue):
		return "validation_failed"
	case errors.Is(err, ErrKeyConflict):
		return "idempotency_conflict"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrNotRunning):
		return "conflict"
	default:
		return ""
	}
}

// HTTPStatus maps the foundation errors to their HTTP status; unknown
// infrastructure errors map to 500.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrScheduleAlreadyRunning):
		return http.StatusUnprocessableEntity
	case errors.Is(err, ErrUnknownQueue), errors.Is(err, ErrKeyConflict):
		return http.StatusUnprocessableEntity
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrNotRunning):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

// Trigger performs the manual-trigger contract on top of the persistent task
// foundation: enqueue the key idempotently, claim it exclusively, and return
// the running task. A concurrent second trigger for the same key observes the
// live running execution, creates no extra row, and gets
// ErrScheduleAlreadyRunning (422 schedule_already_running).
func (s *Service) Trigger(ctx context.Context, spec EnqueueSpec, watchdog time.Duration) (Task, error) {
	tk, err := s.Enqueue(ctx, spec)
	if err != nil {
		return Task{}, err
	}
	outcome, cur, err := s.ClaimExclusive(ctx, tk.ID, watchdog)
	if err != nil {
		return Task{}, err
	}
	switch outcome {
	case ClaimedFresh:
		return cur, nil
	case ClaimedRunning:
		return Task{}, ErrScheduleAlreadyRunning
	case RecoveredFromCrash:
		// A stuck execution is reclaimed by the caller's recovery path; the
		// trigger result is the existing running row, not a duplicate insert.
		return cur, nil
	case AlreadyFinished:
		return cur, nil
	default:
		return cur, nil
	}
}
