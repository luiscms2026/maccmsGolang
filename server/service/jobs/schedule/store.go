package schedule

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// timeLayout is the v11 datetime format used for schedule_run.started_at /
// finished_at (PHP date('Y-m-d H:i:s')).
const timeLayout = "2006-01-02 15:04:05"

// Run status values (v11 integer enum surfaced as strings by ScheduleService;
// the worker also writes the terminal success status, mirroring v11 RunJob).
const (
	RunStatusRunning = "running"
	RunStatusSuccess = "success"
	RunStatusFailed  = "failed"
)

// ErrRunNotFound is returned by Store.GetRun when no schedule_run row matches
// the id. The worker treats it as an already-acked duplicate delivery (BLPop is
// destructive, so there is nothing left to do).
var ErrRunNotFound = errors.New("schedule: run not found")

// triggerTypeManual is the only trigger_type written by this slice: v11 records
// only manual triggers in schedule_run (the scheduler's automatic runs are not).
const triggerTypeManual = "manual"

// WatchdogTimeoutSeconds is the stuck-run watchdog threshold (v11
// ScheduleService::WATCHDOG_TIMEOUT_SECONDS): a run still running this long
// after it started is treated as wedged (its worker died without delete or
// release) and reset to failed so a new trigger can proceed.
const WatchdogTimeoutSeconds = 1800

// Run is the view of one schedule_run row. StartedAt is non-null; FinishedAt
// and Output are null until the run leaves running.
type Run struct {
	ID          int64
	ScheduleKey string
	TriggerType string
	Status      string
	AdminID     *int64
	StartedAt   time.Time
	FinishedAt  *time.Time
	Output      *string
}

// RunPage is one page of ListRuns.
type RunPage struct {
	Items []Run
	Total int64
}

// Store is the persistence boundary for this slice. Each method mirrors one v11
// ScheduleService operation. A GORM adapter implements Store in production
// against `schedule_lock` and `schedule_run`; MemoryStore backs tests and local
// dev. TriggerRun owns the surrounding transaction and the schedule_lock row
// lock (SELECT ... FOR UPDATE), exactly as v11 ScheduleService::trigger().
type Store interface {
	// TriggerRun performs the whole trigger transaction: lock the schedule_lock
	// row for key, reject a disabled toggleable task, reject an already-running
	// non-stuck task, reset a watchdog-stuck run, insert a new running
	// schedule_run row and point the lock at it. It returns the new run view.
	// Sentinel errors: ErrLockRowMissing, ErrScheduleDisabled,
	// ErrScheduleAlreadyRunning.
	TriggerRun(ctx context.Context, key string, adminID int64, toggleable bool, now time.Time, watchdog time.Duration) (Run, error)

	// SetEnabled persists schedule_lock.enabled for key. It is the raw write —
	// the toggleable guard lives in ScheduleService. Returns ErrLockRowMissing
	// when the lock row does not exist.
	SetEnabled(ctx context.Context, key string, enabled bool, now time.Time) error

	// ListRuns returns one page of schedule_run rows for key, newest first.
	ListRuns(ctx context.Context, key string, page, perPage int) (RunPage, error)

	// DisabledKeys returns the keys whose schedule_lock.enabled = 0 (the raw
	// stored value; the tick runner applies the toggleable filter itself).
	DisabledKeys(ctx context.Context) ([]string, error)

	// LatestRunsByKey returns the newest schedule_run row per key (for List).
	LatestRunsByKey(ctx context.Context) (map[string]Run, error)

	// FailRun compensates a trigger whose queue delivery failed after the
	// trigger transaction already committed: it marks the run failed (output =
	// the given message) and resets the schedule_lock to idle, both conditional
	// on the lock still pointing at this run (WHERE current_run_id = runID). It
	// mirrors RunJob's finally reset, so a late compensation can never clobber a
	// run a subsequent watchdog trigger has already superseded.
	FailRun(ctx context.Context, key string, runID int64, now time.Time, output string) error

	// GetRun returns the schedule_run row for runID, or ErrRunNotFound when no
	// row matches. The worker reads the run before executing to skip duplicate
	// deliveries and watchdog-reset runs (v11 RunJob's first guard).
	GetRun(ctx context.Context, runID int64) (Run, error)

	// FinishRun marks a running run as the given terminal status (success or
	// failed) with output, and resets the schedule_lock to idle — the worker's
	// equivalent of v11 RunJob's status update plus its finally lock reset. Both
	// writes are conditional: the run update is guarded by status='running', and
	// the lock reset by current_run_id=runID, so a late FinishRun can never
	// clobber a superseding run or a lock another trigger already took over.
	FinishRun(ctx context.Context, key string, runID int64, status string, output string, now time.Time) error
}

// evaluateTriggerLock applies the v11 trigger decision against an already-locked
// schedule_lock row and its current run (nil when there is none). It returns the
// sentinel error when the trigger must be rejected, or (nil, reset) where reset
// means the stuck current run must be reset to failed before proceeding. The
// rule (v11 ScheduleService::trigger):
//
//   - a disabled toggleable task is rejected (schedule_disabled);
//   - a running task is rejected (schedule_already_running) unless its current
//     run has been running longer than the watchdog — then it is reset;
//   - an idle task proceeds.
func evaluateTriggerLock(toggleable bool, enabled bool, status string, current *Run, now time.Time, watchdog time.Duration) (abortErr error, reset bool) {
	if toggleable && !enabled {
		return ErrScheduleDisabled, false
	}
	if status == RunStatusRunning {
		stuck := current != nil &&
			current.Status == RunStatusRunning &&
			now.Sub(current.StartedAt) > watchdog
		if !stuck {
			return ErrScheduleAlreadyRunning, false
		}
		return nil, true
	}
	return nil, false
}

// watchdogOutput is the output written to a watchdog-reset run (v11 "看门狗判定
// 超时：运行记录超过 N 秒无进展，自动置为失败").
func watchdogOutput(d time.Duration) string {
	return fmt.Sprintf("watchdog timeout: run exceeded %d seconds without progress, auto-failed", int(d.Seconds()))
}

// normalizePage clamps page/perPage to the v11 Pagination defaults (page>=1,
// perPage default 20).
func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	return page, perPage
}

// toSet converts a key slice to a set.
func toSet(keys []string) map[string]struct{} {
	out := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		out[k] = struct{}{}
	}
	return out
}

// lockRow is the in-memory schedule_lock row.
type lockRow struct {
	status       string // "idle" or RunStatusRunning
	currentRunID *int64
	enabled      bool
}

// MemoryStore is an in-memory Store for tests and local dev. It faithfully
// emulates the atomic semantics the GORM adapter must provide: a single mutex
// serializes TriggerRun exactly as a SELECT ... FOR UPDATE row lock serializes
// concurrent triggers against the same key, and the disabled/running/watchdog
// decisions run inside that critical section.
type MemoryStore struct {
	mu        sync.Mutex
	locks     map[string]*lockRow
	runs      map[int64]Run
	nextRunID int64
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		locks:     make(map[string]*lockRow),
		runs:      make(map[int64]Run),
		nextRunID: 1,
	}
}

// SeedLock inserts (or overwrites) a schedule_lock row. It is a test/dev helper
// mirroring the migration that seeds one row per registry key. currentRunID 0
// means null. enabled defaults to true for idle tasks.
func (m *MemoryStore) SeedLock(key, status string, currentRunID int64, enabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lk := &lockRow{status: status, enabled: enabled}
	if currentRunID != 0 {
		id := currentRunID
		lk.currentRunID = &id
	}
	m.locks[key] = lk
}

// SeedRun inserts (or overwrites) a schedule_run row. It is a test/dev helper.
// When run.ID is 0 an id is assigned and returned.
func (m *MemoryStore) SeedRun(run Run) Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	if run.ID == 0 {
		run.ID = m.nextRunID
		m.nextRunID++
	} else if run.ID >= m.nextRunID {
		m.nextRunID = run.ID + 1
	}
	m.runs[run.ID] = run
	return run
}

// TriggerRun implements Store.
func (m *MemoryStore) TriggerRun(_ context.Context, key string, adminID int64, toggleable bool, now time.Time, watchdog time.Duration) (Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	lk, ok := m.locks[key]
	if !ok {
		return Run{}, ErrLockRowMissing
	}

	var current *Run
	if lk.currentRunID != nil {
		if cur, ok := m.runs[*lk.currentRunID]; ok {
			current = &cur
		}
	}

	abortErr, reset := evaluateTriggerLock(toggleable, lk.enabled, lk.status, current, now, watchdog)
	if abortErr != nil {
		return Run{}, abortErr
	}
	if reset {
		m.resetStuckLocked(lk, now, watchdog)
	}

	id := m.nextRunID
	m.nextRunID++
	run := Run{
		ID:          id,
		ScheduleKey: key,
		TriggerType: triggerTypeManual,
		Status:      RunStatusRunning,
		AdminID:     &adminID,
		StartedAt:   now,
	}
	m.runs[id] = run
	lk.status = RunStatusRunning
	lk.currentRunID = &id
	return run, nil
}

func (m *MemoryStore) resetStuckLocked(lk *lockRow, now time.Time, watchdog time.Duration) {
	if lk.currentRunID == nil {
		return
	}
	cur, ok := m.runs[*lk.currentRunID]
	if !ok {
		return
	}
	finished := now
	out := watchdogOutput(watchdog)
	cur.Status = RunStatusFailed
	cur.FinishedAt = &finished
	cur.Output = &out
	m.runs[*lk.currentRunID] = cur
}

// FailRun implements Store. It delegates to FinishRun with the failed status
// (the enqueue-failure compensation path).
func (m *MemoryStore) FailRun(ctx context.Context, key string, runID int64, now time.Time, output string) error {
	return m.FinishRun(ctx, key, runID, RunStatusFailed, output, now)
}

// GetRun implements Store.
func (m *MemoryStore) GetRun(_ context.Context, runID int64) (Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return Run{}, ErrRunNotFound
	}
	return r, nil
}

// FinishRun implements Store: mark the run terminal (success/failed) and reset
// the lock to idle, both conditional on the lock still pointing at this run.
func (m *MemoryStore) FinishRun(_ context.Context, key string, runID int64, status string, output string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	lk, ok := m.locks[key]
	if !ok {
		return ErrLockRowMissing
	}
	if lk.currentRunID == nil || *lk.currentRunID != runID {
		// The lock no longer points at this run (already superseded); nothing
		// to compensate.
		return nil
	}
	if cur, ok := m.runs[runID]; ok && cur.Status == RunStatusRunning {
		finished := now
		out := output
		cur.Status = status
		cur.FinishedAt = &finished
		cur.Output = &out
		m.runs[runID] = cur
	}
	lk.status = "idle"
	lk.currentRunID = nil
	return nil
}

// SetEnabled implements Store.
func (m *MemoryStore) SetEnabled(_ context.Context, key string, enabled bool, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	lk, ok := m.locks[key]
	if !ok {
		return ErrLockRowMissing
	}
	lk.enabled = enabled
	return nil
}

// ListRuns implements Store.
func (m *MemoryStore) ListRuns(_ context.Context, key string, page, perPage int) (RunPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	page, perPage = normalizePage(page, perPage)
	var all []Run
	for _, r := range m.runs {
		if r.ScheduleKey == key {
			all = append(all, r)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID > all[j].ID })

	total := int64(len(all))
	start := (page - 1) * perPage
	if start >= len(all) {
		return RunPage{Items: []Run{}, Total: total}, nil
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	items := make([]Run, end-start)
	copy(items, all[start:end])
	return RunPage{Items: items, Total: total}, nil
}

// DisabledKeys implements Store.
func (m *MemoryStore) DisabledKeys(_ context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var keys []string
	for k, lk := range m.locks {
		if !lk.enabled {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys, nil
}

// LatestRunsByKey implements Store.
func (m *MemoryStore) LatestRunsByKey(_ context.Context) (map[string]Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]Run)
	for _, r := range m.runs {
		cur, ok := out[r.ScheduleKey]
		if !ok || r.ID > cur.ID {
			out[r.ScheduleKey] = r
		}
	}
	return out, nil
}

// RunCount returns the number of persisted schedule_run rows (test helper).
func (m *MemoryStore) RunCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.runs)
}

// Runs returns a defensive copy of every persisted run in ascending id order
// (test helper).
func (m *MemoryStore) Runs() []Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Run, 0, len(m.runs))
	for _, r := range m.runs {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Lock returns the schedule_lock state for key (test helper): status,
// currentRunID (0 when null), enabled and whether the row exists.
func (m *MemoryStore) Lock(key string) (status string, currentRunID int64, enabled bool, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lk, ok := m.locks[key]
	if !ok {
		return "", 0, false, false
	}
	if lk.currentRunID != nil {
		currentRunID = *lk.currentRunID
	}
	return lk.status, currentRunID, lk.enabled, true
}
