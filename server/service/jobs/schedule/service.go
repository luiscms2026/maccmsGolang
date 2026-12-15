package schedule

import (
	"context"
	"time"
)

// Enqueuer pushes one schedule.run job after a successful trigger transaction
// commits. The trigger never executes the command synchronously: the queue
// consumer (v11 RunJob) does, reading the already-committed running row. A
// production adapter wires the Valkey `schedule.run` push; tests inject a
// recorder.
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

// NewService returns a ScheduleService backed by the given registry and store.
// The watchdog defaults to v11 WATCHDOG_TIMEOUT_SECONDS (1800s); tests in this
// package may override the unexported fields. enqueue defaults to a no-op when
// nil.
func NewService(registry *Registry, store Store) *ScheduleService {
	return &ScheduleService{
		registry: registry,
		store:    store,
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
	if s.enqueue != nil {
		if err := s.enqueue(ctx, run.ID, key); err != nil {
			return Run{}, err
		}
	}
	return run, nil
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
