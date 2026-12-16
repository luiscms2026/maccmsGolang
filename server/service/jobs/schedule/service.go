package schedule

import (
	"context"
	"fmt"
	"time"
)

// Enqueuer pushes one schedule.run job after a successful trigger transaction
// commits. The trigger never executes the command synchronously: the queue
// consumer (v11 RunJob) does, reading the already-committed running row. The
// production adapter is ValkeyEnqueuer (a real RPUSH onto the `schedule.run`
// list, see valkey_enqueue.go); a nil enqueuer makes Trigger fail closed
// (ErrEnqueueUnavailable) instead of silently succeeding.
type Enqueuer func(ctx context.Context, runID int64, key string) error

// ScheduleService implements the D16 manual-trigger slice. It validates the key
// against the explicit registry, delegates the locked trigger transaction to
// the Store, then enqueues the run after commit.
type ScheduleService struct {
	registry *Registry
	store    Store
	enqueue  Enqueuer
	now      func() time.Time
	watchdog time.Duration
}

// NewService returns a ScheduleService backed by the given registry, store and
// enqueuer. The watchdog defaults to v11 WATCHDOG_TIMEOUT_SECONDS (1800s);
// tests in this package may override the unexported fields.
//
// enqueue is a required dependency: a nil enqueuer makes every successful
// trigger fail closed (ErrEnqueueUnavailable) and recover the already-committed
// running run, so a trigger can never report success while no worker will ever
// execute the queued command (缺依赖绝不返回假成功).
func NewService(registry *Registry, store Store, enqueue Enqueuer) *ScheduleService {
	return &ScheduleService{
		registry: registry,
		store:    store,
		enqueue:  enqueue,
		now:      time.Now,
		watchdog: WatchdogTimeoutSeconds * time.Second,
	}
}

// Trigger implements POST /admin/schedules/{key}/run. An unregistered key is
// not_found; the store transaction then returns schedule_disabled for a
// disabled toggleable task, schedule_already_running for a non-stuck running
// task, or a fresh running run view after a watchdog reset. On success it
// enqueues the run and returns the run view without executing the command.
func (s *ScheduleService) Trigger(ctx context.Context, key string, adminID int64) (Run, error) {
	if !s.registry.IsKnown(key) {
		return Run{}, ErrNotFound
	}
	toggleable := s.registry.IsToggleable(key)
	run, err := s.store.TriggerRun(ctx, key, adminID, toggleable, s.now(), s.watchdog)
	if err != nil {
		return Run{}, err
	}

	// The trigger transaction is committed (running schedule_run row + lock
	// pointing at it). Queue delivery is the second half of the contract and
	// must never be silently skipped: a missing enqueuer or a failed push
	// recovers the committed run (mark failed + reset the lock) and returns an
	// error, so the caller reports 500 rather than a false 201 success. The
	// recovery runs on a context detached from the request (the enqueue may
	// have failed *because* the request was canceled), so the compensation
	// transaction itself cannot be canceled mid-flight.
	if s.enqueue == nil {
		if recErr := s.recoverEnqueueFailure(ctx, key, run.ID, "enqueue schedule.run failed: enqueuer not wired"); recErr != nil {
			return Run{}, fmt.Errorf("%w (recovery failed: %v)", ErrEnqueueUnavailable, recErr)
		}
		return Run{}, ErrEnqueueUnavailable
	}
	if err := s.enqueue(ctx, run.ID, key); err != nil {
		if recErr := s.recoverEnqueueFailure(ctx, key, run.ID, "enqueue schedule.run failed: "+err.Error()); recErr != nil {
			return Run{}, fmt.Errorf("schedule: enqueue run %d for %q: %w (recovery failed: %v)", run.ID, key, err, recErr)
		}
		return Run{}, fmt.Errorf("schedule: enqueue run %d for %q: %w", run.ID, key, err)
	}
	return run, nil
}

// recoveryTimeout bounds the compensation transaction that recovers a run whose
// queue delivery failed. It is long enough for a normal database round trip but
// short enough to never block a request's teardown indefinitely.
const recoveryTimeout = 5 * time.Second

// recoverEnqueueFailure compensates a trigger whose queue delivery failed after
// the trigger transaction already committed. It marks the run failed and resets
// the schedule_lock to idle (conditional on the lock still pointing at this
// run), mirroring RunJob's finally reset, so the key never stays stuck running
// until the watchdog.
//
// The compensation runs on a context detached from the request: the enqueue may
// have failed because the request was canceled (client disconnect), and reusing
// the canceled ctx would make FailRun's transaction fail immediately and leave
// the run stuck running until the watchdog. The detached context is bounded by
// recoveryTimeout so a wedged database cannot block the teardown indefinitely.
// A recovery failure is returned (not swallowed) so Trigger can surface it in
// its error; the watchdog remains the backstop for a run the compensation could
// not reach.
func (s *ScheduleService) recoverEnqueueFailure(ctx context.Context, key string, runID int64, output string) error {
	recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recoveryTimeout)
	defer cancel()
	return s.store.FailRun(recoverCtx, key, runID, s.now(), output)
}

// SetEnabled implements PUT /admin/schedules/{key}/enabled. Only toggleable
// tasks may be disabled (schedule_not_toggleable otherwise); an unregistered
// key is not_found.
func (s *ScheduleService) SetEnabled(ctx context.Context, key string, enabled bool) error {
	if !s.registry.IsKnown(key) {
		return ErrNotFound
	}
	if !s.registry.IsToggleable(key) {
		return ErrScheduleNotToggleable
	}
	return s.store.SetEnabled(ctx, key, enabled, s.now())
}

// ListRuns implements GET /admin/schedules/{key}/runs; an unregistered key is
// not_found.
func (s *ScheduleService) ListRuns(ctx context.Context, key string, page, perPage int) (RunPage, error) {
	if !s.registry.IsKnown(key) {
		return RunPage{}, ErrNotFound
	}
	return s.store.ListRuns(ctx, key, page, perPage)
}

// ScheduleItem decorates one registry entry with its effective enabled state
// and latest manual run, for GET /admin/schedules.
type ScheduleItem struct {
	Entry   Entry
	Enabled bool
	LastRun *Run
}

// List implements GET /admin/schedules: the explicit registry list decorated
// with the latest manual run and the effective enabled state. Non-toggleable
// tasks are always enabled regardless of the stored schedule_lock.enabled
// column (v11 ScheduleService::list).
func (s *ScheduleService) List(ctx context.Context) ([]ScheduleItem, error) {
	entries := s.registry.All()

	disabled, err := s.store.DisabledKeys(ctx)
	if err != nil {
		return nil, err
	}
	latest, err := s.store.LatestRunsByKey(ctx)
	if err != nil {
		return nil, err
	}

	disabledSet := toSet(disabled)
	items := make([]ScheduleItem, 0, len(entries))
	for _, e := range entries {
		_, isDisabled := disabledSet[e.Key]
		item := ScheduleItem{
			Entry:   e,
			Enabled: !e.Toggleable || !isDisabled,
		}
		if r, ok := latest[e.Key]; ok {
			rr := r
			item.LastRun = &rr
		}
		items = append(items, item)
	}
	return items, nil
}
