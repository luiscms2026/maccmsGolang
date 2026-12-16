package task

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
)

// listRow is the in-memory task_log row the list slice reads.
type listRow struct {
	progress int64
	status   Status
}

// memListStore is an in-memory ListStore. ListEnabledTasks returns the enabled
// tasks ordered by sort asc then id asc (the store's own contract, standing in
// for the SQL ORDER BY), and FindLog returns the stored progress row.
type memListStore struct {
	mu      sync.Mutex
	tasks   map[int64]Task
	enabled map[int64]bool
	sortVal map[int64]int
	logs    map[string]*listRow

	listErr error
	findErr error
}

func newMemListStore() *memListStore {
	return &memListStore{
		tasks:   map[int64]Task{},
		enabled: map[int64]bool{},
		sortVal: map[int64]int{},
		logs:    map[string]*listRow{},
	}
}

func (m *memListStore) addTask(t Task, enabled bool, sortVal int) {
	m.tasks[t.ID] = t
	m.enabled[t.ID] = enabled
	m.sortVal[t.ID] = sortVal
}

func (m *memListStore) setLog(userID, taskID int64, logDate string, progress int64, status Status) {
	m.logs[logKey(userID, taskID, logDate)] = &listRow{progress: progress, status: status}
}

func (m *memListStore) ListEnabledTasks(_ context.Context) ([]Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listErr != nil {
		return nil, m.listErr
	}
	var out []Task
	for id, t := range m.tasks {
		if m.enabled[id] {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if m.sortVal[out[i].ID] != m.sortVal[out[j].ID] {
			return m.sortVal[out[i].ID] < m.sortVal[out[j].ID]
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *memListStore) FindLog(_ context.Context, userID, taskID int64, logDate string) (*TaskLog, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.findErr != nil {
		return nil, false, m.findErr
	}
	r, ok := m.logs[logKey(userID, taskID, logDate)]
	if !ok {
		return nil, false, nil
	}
	return &TaskLog{Status: r.status, Progress: r.progress}, true, nil
}

// newListSvc builds a Service wired claim-only via the in-memory repo/ledger
// and with the given ListStore so ListForUser is available. The claim side is
// never exercised by these tests.
func newListSvc(store *memListStore) *Service {
	return NewWithList(newMemRepo(), newMemLedger(), store)
}

// TestListForUserOnlyEnabledTasks locks the A4 gate: disabled tasks
// (status=0) are excluded from GET /api/tasks; only enabled (status=1) tasks
// are returned.
func TestListForUserOnlyEnabledTasks(t *testing.T) {
	store := newMemListStore()
	store.addTask(Task{ID: 1, Type: TypeDaily, Name: "每日评论", Action: "comment", Points: 10, Target: 3}, true, 0)
	store.addTask(Task{ID: 2, Type: TypeDaily, Name: "每日分享", Action: "share", Points: 5, Target: 1}, false, 1)
	svc := newListSvc(store)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	items, err := svc.ListForUser(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListForUser() error = %v", err)
	}
	if len(items) != 1 || items[0].ID != 1 {
		t.Fatalf("items = %+v, want only enabled task 1", items)
	}
}

// TestListForUserDailyUsesTodayRow locks the daily-task rule: a type=1 task
// reads the task_log row keyed to today's date.
func TestListForUserDailyUsesTodayRow(t *testing.T) {
	store := newMemListStore()
	store.addTask(Task{ID: 1, Type: TypeDaily, Name: "每日评论", Action: "comment", Points: 10, Target: 3}, true, 0)
	store.setLog(1, 1, "2026-12-15", 2, StatusInProgress)
	svc := newListSvc(store)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	items, err := svc.ListForUser(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListForUser() error = %v", err)
	}
	if items[0].Progress != 2 || items[0].Status != StatusInProgress {
		t.Fatalf("item = %+v, want progress=2 status=in_progress", items[0])
	}
	if items[0].Points != 10 || items[0].Target != 3 || items[0].Action != "comment" {
		t.Fatalf("item = %+v, want the task's points/target/action to ride along", items[0])
	}
}

// TestListForUserDailyIgnoresStaleRow is the negative case: a daily task's
// row dated yesterday must not leak into today's list (today has no row, so it
// reads progress=0 status=0).
func TestListForUserDailyIgnoresStaleRow(t *testing.T) {
	store := newMemListStore()
	store.addTask(Task{ID: 1, Type: TypeDaily, Name: "每日评论", Action: "comment", Points: 10, Target: 3}, true, 0)
	store.setLog(1, 1, "2026-12-14", 2, StatusClaimed)
	svc := newListSvc(store)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	items, err := svc.ListForUser(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListForUser() error = %v", err)
	}
	if items[0].Progress != 0 || items[0].Status != StatusInProgress {
		t.Fatalf("item = %+v, want progress=0 status=in_progress (today has no row)", items[0])
	}
}

// TestListForUserOnboardingSingleRow locks the onboarding rule: a type=2 task
// reads the single task_log row keyed to the sentinel 1970-01-01, regardless
// of the clock.
func TestListForUserOnboardingSingleRow(t *testing.T) {
	store := newMemListStore()
	store.addTask(Task{ID: 1, Type: TypeOnboarding, Name: "新手任务", Action: "comment", Points: 20, Target: 2}, true, 0)
	store.setLog(1, 1, OnboardingLogDate, 1, StatusInProgress)
	svc := newListSvc(store)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	items, err := svc.ListForUser(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListForUser() error = %v", err)
	}
	if items[0].Progress != 1 || items[0].Status != StatusInProgress {
		t.Fatalf("item = %+v, want onboarding sentinel row progress=1 status=in_progress", items[0])
	}
}

// TestListForUserNoRowDefaults locks the A4 empty-period gate: when no
// task_log row exists for the current period, the task is reported with
// status=0 (in progress) and progress=0 for both task types.
func TestListForUserNoRowDefaults(t *testing.T) {
	store := newMemListStore()
	store.addTask(Task{ID: 1, Type: TypeDaily, Name: "每日", Action: "comment", Points: 10, Target: 3}, true, 0)
	store.addTask(Task{ID: 2, Type: TypeOnboarding, Name: "新手", Action: "share", Points: 20, Target: 1}, true, 1)
	svc := newListSvc(store)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	items, err := svc.ListForUser(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListForUser() error = %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(items))
	}
	for _, it := range items {
		if it.Progress != 0 || it.Status != StatusInProgress {
			t.Fatalf("item = %+v, want progress=0 status=in_progress", it)
		}
	}
}

// TestListForUserOrdering verifies the enabled tasks come back ordered by sort
// asc then id asc (the store's contract standing in for the SQL ORDER BY).
func TestListForUserOrdering(t *testing.T) {
	store := newMemListStore()
	store.addTask(Task{ID: 3, Type: TypeDaily, Name: "c", Points: 1}, true, 10)
	store.addTask(Task{ID: 1, Type: TypeDaily, Name: "a", Points: 1}, true, 0)
	store.addTask(Task{ID: 2, Type: TypeDaily, Name: "b", Points: 1}, true, 0)
	svc := newListSvc(store)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	items, err := svc.ListForUser(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListForUser() error = %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("len(items) = %d, want 3", len(items))
	}
	for i, want := range []int64{1, 2, 3} {
		if items[i].ID != want {
			t.Fatalf("items[%d].ID = %d, want %d (sort asc, id asc)", i, items[i].ID, want)
		}
	}
}

// TestListForUserErrListUnavailable covers the claim-only wiring: a Service
// built with New (no ListStore) reports ErrListUnavailable rather than a panic
// or an empty list.
func TestListForUserErrListUnavailable(t *testing.T) {
	svc := New(newMemRepo(), newMemLedger())
	if _, err := svc.ListForUser(context.Background(), 1); !errors.Is(err, ErrListUnavailable) {
		t.Fatalf("ListForUser() error = %v, want ErrListUnavailable", err)
	}
}

// TestListForUserListErrorPropagates covers the first failure branch: a list
// query error (e.g. DB down) propagates unchanged.
func TestListForUserListErrorPropagates(t *testing.T) {
	store := newMemListStore()
	store.listErr = context.Canceled
	svc := newListSvc(store)

	if _, err := svc.ListForUser(context.Background(), 1); err != context.Canceled {
		t.Fatalf("ListForUser() error = %v, want context.Canceled", err)
	}
}

// TestListForUserFindLogErrorPropagates covers the per-task failure branch: a
// progress-row read error propagates unchanged (and does not fabricate a
// zero-progress entry for the failed row).
func TestListForUserFindLogErrorPropagates(t *testing.T) {
	store := newMemListStore()
	store.addTask(Task{ID: 1, Type: TypeDaily, Name: "每日", Points: 1}, true, 0)
	store.findErr = context.Canceled
	svc := newListSvc(store)

	if _, err := svc.ListForUser(context.Background(), 1); err != context.Canceled {
		t.Fatalf("ListForUser() error = %v, want context.Canceled", err)
	}
}
