package taskadmin

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/task"
)

// memoryStore is a synthetic in-memory store implementing the taskadmin
// AdminStore and LogStore interfaces, plus the task package's ListStore, so the
// "disable a task → Service.ListForUser no longer returns it" composition can
// be exercised against one shared row set. It is not shared across processes
// and must not persist real data.
type memoryStore struct {
	mu         sync.Mutex
	nextTaskID int64
	nextLogID  int64
	tasks      map[int64]*AdminTask
	logs       map[int64]*memoryLog
	// i18n maps task_id → lang → translation text (the in-memory analogue of
	// the task_i18n table).
	i18n map[int64]map[string]TaskI18nText
	// userNames maps user_id → display name (nick_name if set, else name), the
	// same resolution the GORM adapter does against the user table.
	userNames map[int64]string

	// Fault injection (test-only). When non-nil, the matching method returns
	// this error instead of doing its work.
	listErr      error
	findErr      error
	createErr    error
	saveErr      error
	deleteErr    error
	logListErr   error
	logDeleteErr error
}

// memoryLog is one task_log row (the in-memory analogue of taskLogRow).
type memoryLog struct {
	ID        int64
	UserID    int64
	TaskID    int64
	Action    string
	Progress  int64
	Status    int
	Points    int64
	LogDate   string
	ClaimedAt *string
	CreatedAt *string
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		nextTaskID: 1,
		nextLogID:  1,
		tasks:      map[int64]*AdminTask{},
		logs:       map[int64]*memoryLog{},
		i18n:       map[int64]map[string]TaskI18nText{},
		userNames:  map[int64]string{},
	}
}

// ——— taskadmin.AdminStore ———

func (s *memoryStore) List(_ context.Context) ([]AdminTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]AdminTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		cp := *t
		cp.I18n = nil // adminList carries no i18n
		out = append(out, cp)
	}
	return out, nil
}

func (s *memoryStore) Find(_ context.Context, id int64) (*AdminTask, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.findErr != nil {
		return nil, false, s.findErr
	}
	t, ok := s.tasks[id]
	if !ok {
		return nil, false, nil
	}
	cp := *t
	cp.I18n = cloneI18n(s.i18n[id])
	return &cp, true, nil
}

func (s *memoryStore) Create(_ context.Context, t AdminTask, i18n TaskI18nWrite) (*AdminTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createErr != nil {
		return nil, s.createErr
	}
	if s.actionTakenByOther(t.Action, 0) {
		return nil, ErrTaskActionDuplicate
	}
	t.ID = s.nextTaskID
	s.nextTaskID++
	s.tasks[t.ID] = &t
	s.applyI18nLocked(t.ID, i18n)
	cp := t
	cp.I18n = cloneI18n(s.i18n[t.ID])
	return &cp, nil
}

func (s *memoryStore) Save(_ context.Context, id int64, t AdminTask, i18n TaskI18nWrite) (*AdminTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return nil, s.saveErr
	}
	if _, ok := s.tasks[id]; !ok {
		return nil, ErrAdminNotFound
	}
	if s.actionTakenByOther(t.Action, id) {
		return nil, ErrTaskActionDuplicate
	}
	t.ID = id
	s.tasks[id] = &t
	s.applyI18nLocked(id, i18n)
	cp := t
	cp.I18n = cloneI18n(s.i18n[id])
	return &cp, nil
}

// applyI18nLocked applies the normalized i18n write to a task's translations
// (nil entry deletes, non-nil upserts). Callers hold the lock.
func (s *memoryStore) applyI18nLocked(id int64, i18n TaskI18nWrite) {
	if len(i18n) == 0 {
		return
	}
	cur := s.i18n[id]
	if cur == nil {
		cur = map[string]TaskI18nText{}
	}
	for lang, entry := range i18n {
		if entry == nil {
			delete(cur, lang)
			continue
		}
		cur[lang] = *entry
	}
	if len(cur) == 0 {
		delete(s.i18n, id)
	} else {
		s.i18n[id] = cur
	}
}

// cloneI18n returns a copy of the i18n map (non-nil, possibly empty) so
// callers never mutate the store's state.
func cloneI18n(src map[string]TaskI18nText) map[string]TaskI18nText {
	out := make(map[string]TaskI18nText, len(src))
	for lang, t := range src {
		out[lang] = t
	}
	return out
}

// actionTakenByOther reports whether another task row (id != self) already uses
// the given action, the in-memory analogue of the task.uk_action unique index.
// Callers hold the lock.
func (s *memoryStore) actionTakenByOther(action string, self int64) bool {
	for id, t := range s.tasks {
		if id != self && t.Action == action {
			return true
		}
	}
	return false
}

// Delete implements the atomic AdminStore.Delete contract: the existence check,
// the task_log reference check and the delete happen under one lock (the
// in-memory analogue of a single transaction), so not_found takes priority
// over in_use and no partial state is observable. The task_i18n rows are
// cascaded with the task, mirroring v11 delete().
func (s *memoryStore) Delete(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if _, ok := s.tasks[id]; !ok {
		return ErrAdminNotFound
	}
	for _, l := range s.logs {
		if l.TaskID == id {
			return ErrTaskInUse
		}
	}
	delete(s.tasks, id)
	delete(s.i18n, id)
	return nil
}

// ——— taskadmin.LogStore ———

func (s *memoryStore) ListLogs(_ context.Context, f LogFilter, page, perPage int) ([]AdminTaskLog, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logListErr != nil {
		return nil, 0, s.logListErr
	}

	var rows []*memoryLog
	for _, l := range s.logs {
		if f.UserID != nil && l.UserID != *f.UserID {
			continue
		}
		if f.TaskID != nil && l.TaskID != *f.TaskID {
			continue
		}
		if f.Status != nil && l.Status != *f.Status {
			continue
		}
		if f.From != "" && (l.LogDate < f.From || l.LogDate > f.To) {
			continue
		}
		rows = append(rows, l)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })

	total := len(rows)
	start := (page - 1) * perPage
	if page < 1 || perPage < 1 || start >= len(rows) {
		return []AdminTaskLog{}, total, nil
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}

	items := make([]AdminTaskLog, 0, end-start)
	for _, l := range rows[start:end] {
		items = append(items, AdminTaskLog{
			ID:        l.ID,
			UserID:    l.UserID,
			UserName:  s.userNames[l.UserID],
			TaskID:    l.TaskID,
			TaskName:  s.taskNameLocked(l.TaskID),
			Action:    l.Action,
			Progress:  l.Progress,
			Status:    l.Status,
			Points:    l.Points,
			LogDate:   l.LogDate,
			ClaimedAt: l.ClaimedAt,
			CreatedAt: l.CreatedAt,
		})
	}
	return items, total, nil
}

// taskNameLocked resolves a task name (empty when the referenced task is gone).
// Callers hold the lock.
func (s *memoryStore) taskNameLocked(id int64) string {
	if t, ok := s.tasks[id]; ok {
		return t.Name
	}
	return ""
}

func (s *memoryStore) DeleteLogs(_ context.Context, ids []int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logDeleteErr != nil {
		return 0, s.logDeleteErr
	}
	deleted := 0
	for _, id := range ids {
		if _, ok := s.logs[id]; ok {
			delete(s.logs, id)
			deleted++
		}
	}
	return deleted, nil
}

// ——— task.ListStore (for the disable → ListForUser composition) ———

func (s *memoryStore) ListEnabledTasks(_ context.Context) ([]task.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]task.Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		if t.Status != StatusEnabled {
			continue
		}
		out = append(out, task.Task{
			ID:     t.ID,
			Type:   task.TaskType(t.Type),
			Name:   t.Name,
			Action: t.Action,
			Points: t.Points,
			Target: t.Target,
		})
	}
	return out, nil
}

func (s *memoryStore) FindLog(_ context.Context, userID, taskID int64, logDate string) (*task.TaskLog, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.logs {
		if l.UserID == userID && l.TaskID == taskID && l.LogDate == logDate {
			return &task.TaskLog{Status: task.Status(l.Status), Progress: l.Progress, Points: l.Points}, true, nil
		}
	}
	return nil, false, nil
}

// ——— test helpers ———

func strp(s string) *string { return &s }
func intp(i int) *int       { return &i }
func i64p(i int64) *int64   { return &i }

// seedTask inserts a full task row directly into the store, bypassing the
// service validation, for tests that need a pre-existing row.
func (s *memoryStore) seedTask(t AdminTask) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.ID == 0 {
		t.ID = s.nextTaskID
		s.nextTaskID++
	}
	if t.I18n != nil {
		s.i18n[t.ID] = cloneI18n(t.I18n)
	}
	t.I18n = nil
	s.tasks[t.ID] = &t
}

// seedI18n records a translation directly into the store, for detail/i18n tests.
func (s *memoryStore) seedI18n(id int64, lang, name, description string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.i18n[id] == nil {
		s.i18n[id] = map[string]TaskI18nText{}
	}
	s.i18n[id][lang] = TaskI18nText{Name: name, Description: description}
}

// seedLog inserts a task_log row directly, for the reference-protection and
// list tests.
func (s *memoryStore) seedLog(l memoryLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.ID == 0 {
		l.ID = s.nextLogID
		s.nextLogID++
	}
	s.logs[l.ID] = &l
}

func (s *memoryStore) seedUserName(id int64, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.userNames[id] = name
}

// writeInput builds a full valid WriteInput with defaults for the required
// fields, overlaid by the caller's non-nil fields.
func writeInput(name, action string, typ, points, target int64) WriteInput {
	return WriteInput{
		Name:   strp(name),
		Type:   intp(int(typ)),
		Action: strp(action),
		Points: i64p(points),
		Target: i64p(target),
	}
}

// ——— task CRUD ———

func TestAdminTaskCreateDefaults(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	created, err := svc.Create(context.Background(), writeInput("每日签到", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == 0 {
		t.Fatal("Create() id = 0, want assigned")
	}
	if created.Status != StatusEnabled || created.Sort != 0 || created.Icon != "" || created.Description != "" {
		t.Fatalf("Create() = %+v, want defaults status=1 sort=0 icon/description empty", created)
	}
	if created.CreatedAt == "" || created.UpdatedAt == "" {
		t.Fatalf("Create() timestamps empty: %+v", created)
	}
	if len(created.I18n) != 0 {
		t.Fatalf("Create() i18n = %+v, want empty (no translations submitted)", created.I18n)
	}
}

func TestAdminTaskCreateExplicitDisabled(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	created, err := svc.Create(context.Background(), WriteInput{
		Name: strp("每日签到"), Type: intp(1), Action: strp("sign_in"),
		Points: i64p(10), Target: i64p(1), Status: intp(StatusDisabled),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.Status != StatusDisabled {
		t.Fatalf("Create() status = %d, want %d", created.Status, StatusDisabled)
	}
}

func TestAdminTaskCreateValidation(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	cases := []struct {
		name string
		in   WriteInput
	}{
		{"missing name", WriteInput{Type: intp(1), Action: strp("a"), Points: i64p(0), Target: i64p(1)}},
		{"empty name", writeInput("", "a", 1, 0, 1)},
		{"bad type", writeInput("n", "a", 3, 0, 1)},
		{"missing action", WriteInput{Name: strp("n"), Type: intp(1), Points: i64p(0), Target: i64p(1)}},
		{"bad action chars", writeInput("n", "bad-action", 1, 0, 1)},
		{"negative points", writeInput("n", "a", 1, -1, 1)},
		{"zero target", writeInput("n", "a", 1, 0, 0)},
		{"bad status", WriteInput{Name: strp("n"), Type: intp(1), Action: strp("a"), Points: i64p(0), Target: i64p(1), Status: intp(2)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.Create(context.Background(), tc.in); AdminCode(err) != CodeAdminValidation {
				t.Fatalf("Create() error = %v, want validation_failed", err)
			}
		})
	}
}

func TestAdminTaskCreateDuplicateAction(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	if _, err := svc.Create(context.Background(), writeInput("任务A", "do_thing", 1, 10, 1)); err != nil {
		t.Fatalf("first Create() error = %v", err)
	}
	_, err := svc.Create(context.Background(), writeInput("任务B", "do_thing", 1, 20, 2))
	if AdminCode(err) != CodeTaskActionDuplicate {
		t.Fatalf("second Create() error = %v, want task_action_duplicate", err)
	}
}

func TestAdminTaskDetail(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	created, err := svc.Create(context.Background(), writeInput("每日签到", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	got, err := svc.Detail(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.ID != created.ID || got.Action != "sign_in" || got.Points != 10 {
		t.Fatalf("Detail() = %+v, want round-tripped row", got)
	}
}

func TestAdminTaskDetailNotFound(t *testing.T) {
	svc := NewAdminService(newMemoryStore())
	_, err := svc.Detail(context.Background(), 9999)
	if AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Detail() error = %v, want not_found", err)
	}
}

func TestAdminTaskUpdateFullReplace(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	created, err := svc.Create(context.Background(), WriteInput{
		Name: strp("任务A"), Type: intp(1), Action: strp("do_a"),
		Points: i64p(10), Target: i64p(1), Icon: strp("x"), Sort: intp(5), Status: intp(StatusDisabled),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// Full replace: unsubmitted optional fields reset to defaults (icon "",
	// sort 0, status 1).
	updated, err := svc.Update(context.Background(), created.ID, writeInput("任务A改", "do_a", 2, 30, 3))
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "任务A改" || updated.Type != 2 || updated.Points != 30 || updated.Target != 3 {
		t.Fatalf("Update() = %+v, want replaced required fields", updated)
	}
	if updated.Icon != "" || updated.Sort != 0 || updated.Status != StatusEnabled {
		t.Fatalf("Update() = %+v, want reset optional fields (icon '' sort 0 status 1)", updated)
	}
}

// TestAdminTaskUpdatePreservesCreatedAt locks the P1 fix: Update must keep the
// original created_at (v11 update only rewrites updated_at), never blank it out
// with the full-replace row.
func TestAdminTaskUpdatePreservesCreatedAt(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	created, err := svc.Create(context.Background(), writeInput("任务A", "do_a", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.CreatedAt == "" {
		t.Fatal("Create() CreatedAt empty, want a timestamp")
	}

	updated, err := svc.Update(context.Background(), created.ID, writeInput("任务A改", "do_a", 1, 20, 2))
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.CreatedAt != created.CreatedAt {
		t.Fatalf("Update() CreatedAt = %q, want preserved %q", updated.CreatedAt, created.CreatedAt)
	}
	// The re-read from the store must also carry the preserved value.
	got, err := svc.Detail(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.CreatedAt != created.CreatedAt {
		t.Fatalf("Detail() CreatedAt = %q, want preserved %q", got.CreatedAt, created.CreatedAt)
	}
}

func TestAdminTaskUpdateValidationPrecedesExistence(t *testing.T) {
	svc := NewAdminService(newMemoryStore())
	// Invalid field + unknown id: validation_failed wins (v11 controller
	// validates shape before the service existence check).
	_, err := svc.Update(context.Background(), 9999, WriteInput{Name: strp("n"), Type: intp(1), Action: strp("a"), Points: i64p(0), Target: i64p(0)})
	if AdminCode(err) != CodeAdminValidation {
		t.Fatalf("Update() error = %v, want validation_failed", err)
	}
}

func TestAdminTaskUpdateNotFound(t *testing.T) {
	svc := NewAdminService(newMemoryStore())
	_, err := svc.Update(context.Background(), 9999, writeInput("n", "a", 1, 0, 1))
	if AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Update() error = %v, want not_found", err)
	}
}

func TestAdminTaskUpdateDuplicateAction(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	a, err := svc.Create(context.Background(), writeInput("任务A", "do_a", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create(A) error = %v", err)
	}
	if _, err := svc.Create(context.Background(), writeInput("任务B", "do_b", 1, 10, 1)); err != nil {
		t.Fatalf("Create(B) error = %v", err)
	}

	_, err = svc.Update(context.Background(), a.ID, writeInput("任务A改", "do_b", 1, 10, 1))
	if AdminCode(err) != CodeTaskActionDuplicate {
		t.Fatalf("Update() error = %v, want task_action_duplicate", err)
	}
}

func TestAdminTaskListOrderingAndTotal(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	// Insert out of order; the list must sort type asc, sort asc, id asc.
	s.seedTask(AdminTask{ID: 1, Name: "c", Type: 2, Action: "c", Points: 1, Target: 1, Sort: 0, Status: 1})
	s.seedTask(AdminTask{ID: 2, Name: "a", Type: 1, Action: "a", Points: 1, Target: 1, Sort: 5, Status: 1})
	s.seedTask(AdminTask{ID: 3, Name: "b", Type: 1, Action: "b", Points: 1, Target: 1, Sort: 0, Status: 1})

	items, total, err := svc.List(context.Background(), TaskFilter{}, 1, 20)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 3 || len(items) != 3 {
		t.Fatalf("List() = total %d len %d, want 3/3", total, len(items))
	}
	if items[0].ID != 3 || items[1].ID != 2 || items[2].ID != 1 {
		t.Fatalf("List() order ids = %d,%d,%d, want 3,2,1 (type asc then sort asc then id asc)",
			items[0].ID, items[1].ID, items[2].ID)
	}
}

func TestAdminTaskListFilters(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	s.seedTask(AdminTask{ID: 1, Name: "签到任务", Type: 1, Action: "sign_in", Points: 1, Target: 1, Sort: 0, Status: 1})
	s.seedTask(AdminTask{ID: 2, Name: "评论任务", Type: 1, Action: "comment", Points: 1, Target: 1, Sort: 0, Status: 0})
	s.seedTask(AdminTask{ID: 3, Name: "新手分享", Type: 2, Action: "share", Points: 1, Target: 1, Sort: 0, Status: 1})

	// status filter includes disabled tasks (admin list "含停用").
	items, total, err := svc.List(context.Background(), TaskFilter{Status: intp(StatusDisabled)}, 1, 20)
	if err != nil || total != 1 || items[0].ID != 2 {
		t.Fatalf("List(status=0) = total %d items %+v err %v, want id 2", total, items, err)
	}

	// type filter.
	_, total, err = svc.List(context.Background(), TaskFilter{Type: intp(TypeOnboarding)}, 1, 20)
	if err != nil || total != 1 {
		t.Fatalf("List(type=2) total = %d err %v, want 1", total, err)
	}

	// wd keyword over name and action.
	_, total, err = svc.List(context.Background(), TaskFilter{WD: "签到"}, 1, 20)
	if err != nil || total != 1 {
		t.Fatalf("List(wd=签到) total = %d err %v, want 1", total, err)
	}
	_, total, err = svc.List(context.Background(), TaskFilter{WD: "share"}, 1, 20)
	if err != nil || total != 1 {
		t.Fatalf("List(wd=share) total = %d err %v, want 1 (action match)", total, err)
	}
}

func TestAdminTaskListStatusOutOfRange(t *testing.T) {
	svc := NewAdminService(newMemoryStore())
	_, _, err := svc.List(context.Background(), TaskFilter{Status: intp(2)}, 1, 20)
	if AdminCode(err) != CodeAdminValidation {
		t.Fatalf("List(status=2) error = %v, want validation_failed", err)
	}
}

func TestAdminTaskListPageOverflowDoesNotPanic(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)
	s.seedTask(AdminTask{ID: 1, Name: "n", Type: 1, Action: "a", Points: 1, Target: 1, Status: 1})

	items, total, err := svc.List(context.Background(), TaskFilter{}, 1<<30, 1<<30)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(items) != 0 || total != 1 {
		t.Fatalf("List(overflow) = len %d total %d, want empty page, total 1", len(items), total)
	}
}

func TestAdminTaskDeleteUnreferenced(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)
	created, err := svc.Create(context.Background(), writeInput("任务", "do_thing", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := svc.Delete(context.Background(), created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, found, _ := s.Find(context.Background(), created.ID); found {
		t.Fatal("Delete() left the row behind")
	}
}

func TestAdminTaskDeleteReferencedRejected(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)
	created, err := svc.Create(context.Background(), writeInput("任务", "do_thing", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	s.seedLog(memoryLog{UserID: 1, TaskID: created.ID, Action: "do_thing", LogDate: "2026-12-17"})

	if err := svc.Delete(context.Background(), created.ID); AdminCode(err) != CodeTaskInUse {
		t.Fatalf("Delete(referenced) error = %v, want task_in_use", err)
	}
	if _, found, _ := s.Find(context.Background(), created.ID); !found {
		t.Fatal("Delete(referenced) removed the row, want retained")
	}
}

func TestAdminTaskDeleteNotFoundPrecedesInUse(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)
	if err := svc.Delete(context.Background(), 9999); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Delete(missing) error = %v, want not_found", err)
	}
}

func TestAdminTaskStoreErrorsPropagate(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)
	boom := errors.New("boom")

	s.findErr = boom
	if _, err := svc.Detail(context.Background(), 1); !errors.Is(err, boom) {
		t.Fatalf("Detail() error = %v, want propagated boom", err)
	}
	s.findErr = nil

	s.listErr = boom
	if _, _, err := svc.List(context.Background(), TaskFilter{}, 1, 20); !errors.Is(err, boom) {
		t.Fatalf("List() error = %v, want propagated boom", err)
	}
	s.listErr = nil
}

// TestAdminTaskDisableThenListForUserExcludes is the task's positive acceptance
// "停用任务不再返回 ListForUser": after the admin service disables a task, the
// member task list (task.Service.ListForUser, which reads WHERE status=1)
// no longer returns it.
func TestAdminTaskDisableThenListForUserExcludes(t *testing.T) {
	s := newMemoryStore()
	admin := NewAdminService(s)
	userTasks := task.NewWithList(nil, nil, s)

	created, err := admin.Create(context.Background(), WriteInput{
		Name: strp("每日签到"), Type: intp(1), Action: strp("sign_in"),
		Points: i64p(10), Target: i64p(1), Status: intp(StatusEnabled),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	items, err := userTasks.ListForUser(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListForUser(enabled) error = %v", err)
	}
	if len(items) != 1 || items[0].ID != created.ID {
		t.Fatalf("ListForUser(enabled) = %+v, want the enabled task", items)
	}

	// Disable via the admin service (full replace must re-submit all required
	// fields and set status=0).
	_, err = admin.Update(context.Background(), created.ID, WriteInput{
		Name: strp("每日签到"), Type: intp(1), Action: strp("sign_in"),
		Points: i64p(10), Target: i64p(1), Status: intp(StatusDisabled),
	})
	if err != nil {
		t.Fatalf("Update(status=0) error = %v", err)
	}

	items, err = userTasks.ListForUser(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListForUser(disabled) error = %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("ListForUser(disabled) = %+v, want empty", items)
	}
}

// ——— task i18n ———

// TestAdminTaskCreateWithI18n drives the create-side i18n write: the submitted
// translations land in the returned row and are readable through Detail.
func TestAdminTaskCreateWithI18n(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	in := writeInput("每日签到", "sign_in", 1, 10, 1)
	in.I18n = TaskI18nWrite{
		"en": {Name: "Daily sign-in", Description: "Sign in every day"},
	}
	created, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if got := created.I18n["en"]; got.Name != "Daily sign-in" || got.Description != "Sign in every day" {
		t.Fatalf("Create() i18n[en] = %+v, want the submitted translation", got)
	}

	got, err := svc.Detail(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.I18n["en"].Name != "Daily sign-in" {
		t.Fatalf("Detail() i18n[en] = %+v, want round-tripped translation", got.I18n["en"])
	}
}

// TestAdminTaskUpdateI18nWrite drives the update-side i18n write: upsert,
// delete (nil entry) and preserve (absent language) all behave like v11.
func TestAdminTaskUpdateI18nWrite(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	in := writeInput("每日签到", "sign_in", 1, 10, 1)
	in.I18n = TaskI18nWrite{
		"en": {Name: "Daily sign-in", Description: "Sign in"},
		"ja": {Name: "毎日チェックイン", Description: "チェックイン"},
	}
	created, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	upd := writeInput("每日签到改", "sign_in", 1, 10, 1)
	upd.I18n = TaskI18nWrite{
		"en": {Name: "Daily sign-in v2", Description: "Sign in v2"}, // upsert
		"ja": nil,                                                   // delete
	}
	updated, err := svc.Update(context.Background(), created.ID, upd)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.I18n["en"].Name != "Daily sign-in v2" {
		t.Fatalf("Update() i18n[en] = %+v, want upserted translation", updated.I18n["en"])
	}
	if _, ok := updated.I18n["ja"]; ok {
		t.Fatalf("Update() i18n still has ja = %+v, want deleted", updated.I18n["ja"])
	}
}

// TestAdminTaskUpdateI18nAbsentPreserves mirrors v11: an update without an i18n
// key leaves existing translations untouched.
func TestAdminTaskUpdateI18nAbsentPreserves(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	in := writeInput("每日签到", "sign_in", 1, 10, 1)
	in.I18n = TaskI18nWrite{"en": {Name: "Daily sign-in", Description: "Sign in"}}
	created, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// No I18n key: translation must survive.
	updated, err := svc.Update(context.Background(), created.ID, writeInput("每日签到改", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.I18n["en"].Name != "Daily sign-in" {
		t.Fatalf("Update() i18n[en] = %+v, want preserved", updated.I18n["en"])
	}
}

// TestAdminTaskI18nValidation drives the i18n validation rules: default
// language, unknown language, over-long name/description and a disallowed
// control character are all validation_failed.
func TestAdminTaskI18nValidation(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	tooLongName := strings.Repeat("a", 101)
	tooLongDesc := strings.Repeat("b", 256)

	cases := []struct {
		name string
		i18n TaskI18nWrite
	}{
		{"default language", TaskI18nWrite{"zh-Hans": {Name: "x", Description: ""}}},
		{"unknown language", TaskI18nWrite{"xx": {Name: "x", Description: ""}}},
		{"name over 100", TaskI18nWrite{"en": {Name: tooLongName, Description: ""}}},
		{"description over 255", TaskI18nWrite{"en": {Name: "x", Description: tooLongDesc}}},
		{"control char", TaskI18nWrite{"en": {Name: "a\x00b", Description: ""}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := writeInput("任务", "do_thing", 1, 10, 1)
			in.I18n = tc.i18n
			if _, err := svc.Create(context.Background(), in); AdminCode(err) != CodeAdminValidation {
				t.Fatalf("Create() error = %v, want validation_failed", err)
			}
		})
	}
}

// TestAdminTaskI18nDefaultLangRejectedOnUpdate pins the v11 order: on update
// the existence check precedes i18n normalization, so an unknown id with a bad
// i18n write reports not_found.
func TestAdminTaskI18nUpdateExistencePrecedesI18nValidation(t *testing.T) {
	svc := NewAdminService(newMemoryStore())
	in := writeInput("任务", "do_thing", 1, 10, 1)
	in.I18n = TaskI18nWrite{"zh-Hans": {Name: "x", Description: ""}}
	_, err := svc.Update(context.Background(), 9999, in)
	if AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Update() error = %v, want not_found (existence precedes i18n validation)", err)
	}
}

// TestAdminTaskDeleteCascadesI18n drives the delete cascade: removing an
// unreferenced task also removes its translations.
func TestAdminTaskDeleteCascadesI18n(t *testing.T) {
	s := newMemoryStore()
	svc := NewAdminService(s)

	in := writeInput("每日签到", "sign_in", 1, 10, 1)
	in.I18n = TaskI18nWrite{"en": {Name: "Daily sign-in", Description: ""}}
	created, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if err := svc.Delete(context.Background(), created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, found, _ := s.Find(context.Background(), created.ID); found {
		t.Fatal("Delete() left the task behind")
	}
	if got := cloneI18n(s.i18n[created.ID]); len(got) != 0 {
		t.Fatalf("Delete() left task_i18n rows: %+v", got)
	}
}

// ——— task_log ———

func TestLogListFilterAndPagination(t *testing.T) {
	s := newMemoryStore()
	svc := NewLogService(s)

	s.seedLog(memoryLog{ID: 1, UserID: 1, TaskID: 10, Action: "a", Progress: 2, Status: 1, Points: 5, LogDate: "2026-12-10"})
	s.seedLog(memoryLog{ID: 2, UserID: 2, TaskID: 10, Action: "a", Progress: 3, Status: 2, Points: 5, LogDate: "2026-12-11"})
	s.seedLog(memoryLog{ID: 3, UserID: 1, TaskID: 11, Action: "b", Progress: 1, Status: 0, Points: 0, LogDate: "2026-12-12"})
	s.seedUserName(1, "alice")
	s.seedUserName(2, "bob")
	s.seedTask(AdminTask{ID: 10, Name: "任务十", Type: 1, Action: "a", Points: 5, Target: 3, Status: 1})
	s.seedTask(AdminTask{ID: 11, Name: "任务十一", Type: 1, Action: "b", Points: 5, Target: 3, Status: 1})

	// All rows, id desc.
	items, total, err := svc.List(context.Background(), LogFilter{}, 1, 20)
	if err != nil || total != 3 || len(items) != 3 {
		t.Fatalf("List() = total %d len %d err %v, want 3/3", total, len(items), err)
	}
	if items[0].ID != 3 || items[1].ID != 2 || items[2].ID != 1 {
		t.Fatalf("List() order ids = %d,%d,%d, want 3,2,1", items[0].ID, items[1].ID, items[2].ID)
	}
	if items[2].UserName != "alice" || items[2].TaskName != "任务十" {
		t.Fatalf("List() resolution = user %q task %q, want alice / 任务十", items[2].UserName, items[2].TaskName)
	}

	// user_id filter.
	uid := int64(1)
	_, total, err = svc.List(context.Background(), LogFilter{UserID: &uid}, 1, 20)
	if err != nil || total != 2 {
		t.Fatalf("List(user_id=1) total = %d err %v, want 2", total, err)
	}

	// status filter.
	st := 2
	_, total, err = svc.List(context.Background(), LogFilter{Status: &st}, 1, 20)
	if err != nil || total != 1 {
		t.Fatalf("List(status=2) total = %d err %v, want 1", total, err)
	}

	// from/to closed interval.
	_, total, err = svc.List(context.Background(), LogFilter{From: "2026-12-10", To: "2026-12-11"}, 1, 20)
	if err != nil || total != 2 {
		t.Fatalf("List(from/to) total = %d err %v, want 2", total, err)
	}

	// pagination: page 2 of per_page 2 → one row (id 1).
	items, total, err = svc.List(context.Background(), LogFilter{}, 2, 2)
	if err != nil || total != 3 || len(items) != 1 || items[0].ID != 1 {
		t.Fatalf("List(page=2,per_page=2) = total %d items %+v err %v, want 1 row id 1", total, items, err)
	}
}

// TestLogListNegativeUserTaskIDRejected pins the v11 AdminTaskLogsListValidate
// strict_uint rule: a negative user_id or task_id is validation_failed (422),
// not silently returned as a 200 with no rows — fixing the wave-12 S71802 P1.
func TestLogListNegativeUserTaskIDRejected(t *testing.T) {
	svc := NewLogService(newMemoryStore())
	neg := int64(-1)
	if _, _, err := svc.List(context.Background(), LogFilter{UserID: &neg}, 1, 20); AdminCode(err) != CodeAdminValidation {
		t.Fatalf("List(user_id=-1) error = %v, want validation_failed", err)
	}
	if _, _, err := svc.List(context.Background(), LogFilter{TaskID: &neg}, 1, 20); AdminCode(err) != CodeAdminValidation {
		t.Fatalf("List(task_id=-1) error = %v, want validation_failed", err)
	}
	// Zero is a valid non-negative id and must NOT be rejected.
	zero := int64(0)
	if _, _, err := svc.List(context.Background(), LogFilter{UserID: &zero}, 1, 20); err != nil {
		t.Fatalf("List(user_id=0) error = %v, want nil (0 is a valid strict_uint)", err)
	}
}

func TestLogListFromToValidation(t *testing.T) {
	svc := NewLogService(newMemoryStore())

	cases := []struct {
		name string
		f    LogFilter
	}{
		{"lone from", LogFilter{From: "2026-12-01"}},
		{"lone to", LogFilter{To: "2026-12-01"}},
		{"bad from", LogFilter{From: "not-a-date", To: "2026-12-01"}},
		{"to before from", LogFilter{From: "2026-12-10", To: "2026-12-01"}},
		{"span over 90 days", LogFilter{From: "2026-01-01", To: "2026-12-31"}},
		{"bad status", LogFilter{Status: intp(3)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := svc.List(context.Background(), tc.f, 1, 20); AdminCode(err) != CodeAdminValidation {
				t.Fatalf("List() error = %v, want validation_failed", err)
			}
		})
	}
}

func TestLogDeleteBatch(t *testing.T) {
	s := newMemoryStore()
	svc := NewLogService(s)

	s.seedLog(memoryLog{ID: 1, UserID: 1, TaskID: 10, LogDate: "2026-12-10"})
	s.seedLog(memoryLog{ID: 2, UserID: 1, TaskID: 10, LogDate: "2026-12-11"})
	s.seedLog(memoryLog{ID: 3, UserID: 1, TaskID: 10, LogDate: "2026-12-12"})

	// Duplicated ids dedupe to one delete.
	deleted, err := svc.Delete(context.Background(), []int64{1, 1, 2, 9999})
	if err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if deleted != 2 {
		t.Fatalf("Delete() = %d, want 2 (deduped, missing id ignored)", deleted)
	}
	if _, total, _ := svc.List(context.Background(), LogFilter{}, 1, 20); total != 1 {
		t.Fatalf("remaining rows = %d, want 1", total)
	}
}

func TestLogDeleteValidation(t *testing.T) {
	svc := NewLogService(newMemoryStore())

	if _, err := svc.Delete(context.Background(), nil); AdminCode(err) != CodeAdminValidation {
		t.Fatalf("Delete(nil) error = %v, want validation_failed", err)
	}
	if _, err := svc.Delete(context.Background(), []int64{0}); AdminCode(err) != CodeAdminValidation {
		t.Fatalf("Delete([0]) error = %v, want validation_failed", err)
	}
	tooMany := make([]int64, 1001)
	for i := range tooMany {
		tooMany[i] = int64(i + 1)
	}
	if _, err := svc.Delete(context.Background(), tooMany); AdminCode(err) != CodeAdminValidation {
		t.Fatalf("Delete(1001) error = %v, want validation_failed", err)
	}
}

// ——— permission points ———

func TestAdminTaskPermissionConstants(t *testing.T) {
	if PermTaskRead != "task.read" || PermTaskCreate != "task.create" ||
		PermTaskUpdate != "task.update" || PermTaskDelete != "task.delete" ||
		PermTaskLogRead != "task_log.read" || PermTaskLogDelete != "task_log.delete" {
		t.Fatalf("permission points = %q %q %q %q %q %q",
			PermTaskRead, PermTaskCreate, PermTaskUpdate, PermTaskDelete, PermTaskLogRead, PermTaskLogDelete)
	}
}

// TestAdminTaskPermissionPointsCatalogShape pins that PermissionPoints() returns
// the exact name→(path, method) mapping from routes.tsv V35721/V35776/V35819/
// V35852/V35900/V35930/V36000, so the integrator's DefaultCatalog() append is a
// drop-in.
func TestAdminTaskPermissionPointsCatalogShape(t *testing.T) {
	points := PermissionPoints()
	byName := map[string]permissions.Point{}
	for _, p := range points {
		if _, dup := byName[p.Name]; dup {
			t.Fatalf("duplicate point %q", p.Name)
		}
		byName[p.Name] = p
	}

	want := map[string]struct {
		group   string
		actions []permissions.Action
	}{
		PermTaskRead:      {"task", []permissions.Action{{Path: "/admin/tasks", Method: "GET"}, {Path: "/admin/tasks/:id", Method: "GET"}}},
		PermTaskCreate:    {"task", []permissions.Action{{Path: "/admin/tasks", Method: "POST"}}},
		PermTaskUpdate:    {"task", []permissions.Action{{Path: "/admin/tasks/:id", Method: "PUT"}}},
		PermTaskDelete:    {"task", []permissions.Action{{Path: "/admin/tasks/:id", Method: "DELETE"}}},
		PermTaskLogRead:   {"task_log", []permissions.Action{{Path: "/admin/task-logs", Method: "GET"}}},
		PermTaskLogDelete: {"task_log", []permissions.Action{{Path: "/admin/task-logs", Method: "DELETE"}}},
	}
	for name, spec := range want {
		p, ok := byName[name]
		if !ok {
			t.Fatalf("PermissionPoints() missing %q", name)
		}
		if p.Group != spec.group {
			t.Fatalf("point %q group = %q, want %q", name, p.Group, spec.group)
		}
		if len(p.Actions) != len(spec.actions) {
			t.Fatalf("point %q actions = %v, want %v", name, p.Actions, spec.actions)
		}
		for i, a := range spec.actions {
			if p.Actions[i] != a {
				t.Fatalf("point %q action[%d] = %+v, want %+v", name, i, p.Actions[i], a)
			}
		}
	}
	if len(points) != len(want) {
		t.Fatalf("PermissionPoints() returned %d points, want %d", len(points), len(want))
	}
}

// TestAdminTaskPermissionPointsAuthorizeAdminRoutes drives the real D01
// permissions.Set authorization judgment over the exported points: a role
// holding task.read authorizes the two GET endpoints but not the writes, and
// each write point authorizes exactly its own endpoint.
func TestAdminTaskPermissionPointsAuthorizeAdminRoutes(t *testing.T) {
	setFor := func(names ...string) *permissions.Set {
		s := permissions.NewSet()
		for _, p := range PermissionPoints() {
			for _, want := range names {
				if p.Name == want {
					for _, a := range p.Actions {
						s.Add(a)
					}
				}
			}
		}
		return s
	}

	read := setFor(PermTaskRead)
	if !read.AllowsRequest("/admin/tasks", "GET") || !read.AllowsRequest("/admin/tasks/1", "GET") {
		t.Fatal("task.read must authorize GET /admin/tasks and GET /admin/tasks/:id")
	}
	if read.AllowsRequest("/admin/tasks", "POST") || read.AllowsRequest("/admin/tasks/1", "PUT") || read.AllowsRequest("/admin/tasks/1", "DELETE") {
		t.Fatal("task.read must NOT authorize create/update/delete")
	}

	create := setFor(PermTaskCreate)
	if !create.AllowsRequest("/admin/tasks", "POST") {
		t.Fatal("task.create must authorize POST /admin/tasks")
	}
	if create.AllowsRequest("/admin/tasks", "GET") {
		t.Fatal("task.create must NOT authorize GET list")
	}

	update := setFor(PermTaskUpdate)
	if !update.AllowsRequest("/admin/tasks/1", "PUT") {
		t.Fatal("task.update must authorize PUT /admin/tasks/:id")
	}
	if update.AllowsRequest("/admin/tasks/1", "DELETE") {
		t.Fatal("task.update must NOT authorize DELETE")
	}

	del := setFor(PermTaskDelete)
	if !del.AllowsRequest("/admin/tasks/1", "DELETE") {
		t.Fatal("task.delete must authorize DELETE /admin/tasks/:id")
	}
	if del.AllowsRequest("/admin/tasks/1", "PUT") {
		t.Fatal("task.delete must NOT authorize PUT")
	}

	logRead := setFor(PermTaskLogRead)
	if !logRead.AllowsRequest("/admin/task-logs", "GET") {
		t.Fatal("task_log.read must authorize GET /admin/task-logs")
	}
	if logRead.AllowsRequest("/admin/task-logs", "DELETE") {
		t.Fatal("task_log.read must NOT authorize DELETE")
	}

	logDel := setFor(PermTaskLogDelete)
	if !logDel.AllowsRequest("/admin/task-logs", "DELETE") {
		t.Fatal("task_log.delete must authorize DELETE /admin/task-logs")
	}
	if logDel.AllowsRequest("/admin/task-logs", "GET") {
		t.Fatal("task_log.delete must NOT authorize GET")
	}
}

// TestAdminTaskNoPermissionRejected is the task's "无权限拒绝" negative
// acceptance at the component level: a role holding no task/task_log point
// authorizes none of the seven admin endpoints (the real
// permissions.Set.AllowsRequest judgment, which the HTTP/Casbin adapter uses to
// emit 403). The HTTP 401/403 mapping and the Casbin binding remain the
// integrator's wiring-phase job.
func TestAdminTaskNoPermissionRejected(t *testing.T) {
	empty := permissions.NewSet()
	all := []struct{ path, method string }{
		{"/admin/tasks", "GET"},
		{"/admin/tasks", "POST"},
		{"/admin/tasks/1", "GET"},
		{"/admin/tasks/1", "PUT"},
		{"/admin/tasks/1", "DELETE"},
		{"/admin/task-logs", "GET"},
		{"/admin/task-logs", "DELETE"},
	}
	for _, r := range all {
		if empty.AllowsRequest(r.path, r.method) {
			t.Fatalf("empty permission set authorized %s %s, want deny", r.method, r.path)
		}
	}

	// A non-empty set holding an unrelated point must not authorize the task
	// endpoints either.
	unrelated := permissions.NewSet(permissions.Action{Path: "/admin/admins", Method: "GET"})
	if unrelated.AllowsRequest("/admin/tasks", "GET") {
		t.Fatal("unrelated admin.read set authorized GET /admin/tasks, want deny")
	}
	if unrelated.AllowsRequest("/admin/task-logs", "GET") {
		t.Fatal("unrelated admin.read set authorized GET /admin/task-logs, want deny")
	}
}

// TestD18 is the D18 domain entry for the task/task_log admin CRUD slice. It
// aggregates the component-level acceptance assertions behind routes.tsv
// V35721 (task list), V35776 (create), V35819 (detail, 含译文), V35852
// (update), V35900 (delete), V35930 (task-log list) and V36000 (task-log batch
// delete), plus the task's positive acceptances (duplicate action →
// task_action_duplicate; disable → ListForUser excludes) and negative
// acceptances (referenced delete rejected; no-permission denied), so
// `go test -run '^TestD18$'` never passes with zero tests. It is deliberately
// the service-layer slice: the HTTP handler/route wiring, the Casbin
// registration and the real 401/403/404/422 mapping remain the integrator's
// wiring-phase job and are not simulated here.
func TestD18(t *testing.T) {
	t.Run("V35721_List", func(t *testing.T) {
		t.Run("OrderingAndTotal", TestAdminTaskListOrderingAndTotal)
		t.Run("Filters", TestAdminTaskListFilters)
		t.Run("StatusOutOfRange", TestAdminTaskListStatusOutOfRange)
	})
	t.Run("V35776_Create", func(t *testing.T) {
		t.Run("Defaults", TestAdminTaskCreateDefaults)
		t.Run("ExplicitDisabled", TestAdminTaskCreateExplicitDisabled)
		t.Run("Validation", TestAdminTaskCreateValidation)
		t.Run("DuplicateAction", TestAdminTaskCreateDuplicateAction)
		t.Run("WithI18n", TestAdminTaskCreateWithI18n)
		t.Run("I18nValidation", TestAdminTaskI18nValidation)
	})
	t.Run("V35819_Detail", func(t *testing.T) {
		t.Run("Found", TestAdminTaskDetail)
		t.Run("NotFound", TestAdminTaskDetailNotFound)
	})
	t.Run("V35852_Update", func(t *testing.T) {
		t.Run("FullReplace", TestAdminTaskUpdateFullReplace)
		t.Run("PreservesCreatedAt", TestAdminTaskUpdatePreservesCreatedAt)
		t.Run("I18nWrite", TestAdminTaskUpdateI18nWrite)
		t.Run("I18nAbsentPreserves", TestAdminTaskUpdateI18nAbsentPreserves)
		t.Run("NotFound", TestAdminTaskUpdateNotFound)
		t.Run("DuplicateAction", TestAdminTaskUpdateDuplicateAction)
	})
	t.Run("V35900_Delete", func(t *testing.T) {
		t.Run("Unreferenced", TestAdminTaskDeleteUnreferenced)
		t.Run("ReferencedRejected", TestAdminTaskDeleteReferencedRejected)
		t.Run("NotFound", TestAdminTaskDeleteNotFoundPrecedesInUse)
		t.Run("CascadesI18n", TestAdminTaskDeleteCascadesI18n)
	})
	t.Run("V35930_LogList", func(t *testing.T) {
		t.Run("FilterAndPagination", TestLogListFilterAndPagination)
		t.Run("FromToValidation", TestLogListFromToValidation)
		t.Run("NegativeUserTaskIDRejected", TestLogListNegativeUserTaskIDRejected)
	})
	t.Run("V36000_LogDelete", func(t *testing.T) {
		t.Run("Batch", TestLogDeleteBatch)
		t.Run("Validation", TestLogDeleteValidation)
	})
	t.Run("Positive_DuplicateAction", TestAdminTaskCreateDuplicateAction)
	t.Run("Positive_DisableExcludesListForUser", TestAdminTaskDisableThenListForUserExcludes)
	t.Run("Negative_DeleteProtection", TestAdminTaskDeleteReferencedRejected)
	t.Run("Negative_NoPermissionRejected", TestAdminTaskNoPermissionRejected)
}
