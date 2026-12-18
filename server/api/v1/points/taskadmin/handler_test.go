package taskadmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	taskadminsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/taskadmin"
	"github.com/gin-gonic/gin"
)

// ---- fakes --------------------------------------------------------------

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// fakeStore is a synthetic in-memory taskadminsvc.AdminStore + LogStore double.
// It never persists real data and is per-test. taskLogs counts task_log rows
// per task id (the reference-protection input for delete).
type fakeStore struct {
	mu         sync.Mutex
	nextTaskID int64
	nextLogID  int64
	tasks      map[int64]*taskadminsvc.AdminTask
	logs       map[int64]*taskadminsvc.AdminTaskLog
	i18n       map[int64]map[string]taskadminsvc.TaskI18nText
	userNames  map[int64]string

	// Fault injection (test-only).
	listErr      error
	findErr      error
	createErr    error
	saveErr      error
	deleteErr    error
	logListErr   error
	logDeleteErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		nextTaskID: 1,
		nextLogID:  1,
		tasks:      map[int64]*taskadminsvc.AdminTask{},
		logs:       map[int64]*taskadminsvc.AdminTaskLog{},
		i18n:       map[int64]map[string]taskadminsvc.TaskI18nText{},
		userNames:  map[int64]string{},
	}
}

// ——— taskadminsvc.AdminStore ———

func (s *fakeStore) List(_ context.Context) ([]taskadminsvc.AdminTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]taskadminsvc.AdminTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		cp := *t
		cp.I18n = nil // adminList carries no i18n
		out = append(out, cp)
	}
	return out, nil
}

func (s *fakeStore) Find(_ context.Context, id int64) (*taskadminsvc.AdminTask, bool, error) {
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

func (s *fakeStore) Create(_ context.Context, t taskadminsvc.AdminTask, i18n taskadminsvc.TaskI18nWrite) (*taskadminsvc.AdminTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createErr != nil {
		return nil, s.createErr
	}
	if s.actionTakenByOther(t.Action, 0) {
		return nil, taskadminsvc.ErrTaskActionDuplicate
	}
	t.ID = s.nextTaskID
	s.nextTaskID++
	s.tasks[t.ID] = &t
	s.applyI18nLocked(t.ID, i18n)
	cp := t
	cp.I18n = cloneI18n(s.i18n[t.ID])
	return &cp, nil
}

func (s *fakeStore) Save(_ context.Context, id int64, t taskadminsvc.AdminTask, i18n taskadminsvc.TaskI18nWrite) (*taskadminsvc.AdminTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return nil, s.saveErr
	}
	if _, ok := s.tasks[id]; !ok {
		return nil, taskadminsvc.ErrAdminNotFound
	}
	if s.actionTakenByOther(t.Action, id) {
		return nil, taskadminsvc.ErrTaskActionDuplicate
	}
	t.ID = id
	s.tasks[id] = &t
	s.applyI18nLocked(id, i18n)
	cp := t
	cp.I18n = cloneI18n(s.i18n[id])
	return &cp, nil
}

func (s *fakeStore) applyI18nLocked(id int64, i18n taskadminsvc.TaskI18nWrite) {
	if len(i18n) == 0 {
		return
	}
	cur := s.i18n[id]
	if cur == nil {
		cur = map[string]taskadminsvc.TaskI18nText{}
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

func cloneI18n(src map[string]taskadminsvc.TaskI18nText) map[string]taskadminsvc.TaskI18nText {
	out := make(map[string]taskadminsvc.TaskI18nText, len(src))
	for lang, t := range src {
		out[lang] = t
	}
	return out
}

// actionTakenByOther reports whether another task row already uses the action.
func (s *fakeStore) actionTakenByOther(action string, self int64) bool {
	for id, t := range s.tasks {
		if id != self && t.Action == action {
			return true
		}
	}
	return false
}

// Delete implements the atomic AdminStore.Delete contract: existence check
// (ErrAdminNotFound) first, then the task_log reference check (ErrTaskInUse),
// then the delete + i18n cascade — all under one lock.
func (s *fakeStore) Delete(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if _, ok := s.tasks[id]; !ok {
		return taskadminsvc.ErrAdminNotFound
	}
	for _, l := range s.logs {
		if l.TaskID == id {
			return taskadminsvc.ErrTaskInUse
		}
	}
	delete(s.tasks, id)
	delete(s.i18n, id)
	return nil
}

// ——— taskadminsvc.LogStore ———

func (s *fakeStore) ListLogs(_ context.Context, f taskadminsvc.LogFilter, page, perPage int) ([]taskadminsvc.AdminTaskLog, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logListErr != nil {
		return nil, 0, s.logListErr
	}
	var rows []*taskadminsvc.AdminTaskLog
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
		return []taskadminsvc.AdminTaskLog{}, total, nil
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	items := make([]taskadminsvc.AdminTaskLog, 0, end-start)
	for _, l := range rows[start:end] {
		items = append(items, taskadminsvc.AdminTaskLog{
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

func (s *fakeStore) taskNameLocked(id int64) string {
	if t, ok := s.tasks[id]; ok {
		return t.Name
	}
	return ""
}

func (s *fakeStore) DeleteLogs(_ context.Context, ids []int64) (int, error) {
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

// ——— test helpers ———

func (s *fakeStore) seedTask(t taskadminsvc.AdminTask) {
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

func (s *fakeStore) seedI18n(id int64, lang, name, description string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.i18n[id] == nil {
		s.i18n[id] = map[string]taskadminsvc.TaskI18nText{}
	}
	s.i18n[id][lang] = taskadminsvc.TaskI18nText{Name: name, Description: description}
}

func (s *fakeStore) seedLog(l taskadminsvc.AdminTaskLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.ID == 0 {
		l.ID = s.nextLogID
		s.nextLogID++
	}
	l.UserName = ""
	l.TaskName = ""
	s.logs[l.ID] = &l
}

func (s *fakeStore) seedUserName(id int64, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.userNames[id] = name
}

// failingTaskService returns a fixed error from every admin method.
type failingTaskService struct{ err error }

func (f failingTaskService) List(context.Context, taskadminsvc.TaskFilter, int, int) ([]taskadminsvc.AdminTask, int, error) {
	return nil, 0, f.err
}
func (f failingTaskService) Detail(context.Context, int64) (*taskadminsvc.AdminTask, error) {
	return nil, f.err
}
func (f failingTaskService) Create(context.Context, taskadminsvc.WriteInput) (*taskadminsvc.AdminTask, error) {
	return nil, f.err
}
func (f failingTaskService) Update(context.Context, int64, taskadminsvc.WriteInput) (*taskadminsvc.AdminTask, error) {
	return nil, f.err
}
func (f failingTaskService) Delete(context.Context, int64) error { return f.err }

// failingLogService returns a fixed error from every log method.
type failingLogService struct{ err error }

func (f failingLogService) List(context.Context, taskadminsvc.LogFilter, int, int) ([]taskadminsvc.AdminTaskLog, int, error) {
	return nil, 0, f.err
}
func (f failingLogService) Delete(context.Context, []int64) (int, error) { return 0, f.err }

var (
	readSet      = permissions.NewSet(taskListAction, taskDetailAction)
	listOnlySet  = permissions.NewSet(taskListAction)
	createSet    = permissions.NewSet(taskCreateAction)
	logReadSet   = permissions.NewSet(taskLogListAction)
	logDeleteSet = permissions.NewSet(taskLogDeleteAction)
	allSet       = permissions.NewSet(permissions.Wildcard)
)

func newAPI(seed ...taskadminsvc.AdminTask) (*AdminApi, *fakeStore) {
	store := newFakeStore()
	for _, t := range seed {
		store.seedTask(t)
	}
	api := NewAdminApi(
		taskadminsvc.NewAdminService(store),
		taskadminsvc.NewLogService(store),
		fakeActor{id: 1, set: allSet},
	)
	return api, store
}

func newRouter(api *AdminApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAdminRouter(r.Group("/admin"), api)
	return r
}

type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errData(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func seededTask(id int64, name, action string, typ, points, target int64, status int) taskadminsvc.AdminTask {
	return taskadminsvc.AdminTask{
		ID: id, Name: name, Type: int(typ), Action: action,
		Icon: "task.png", Description: "desc", Points: points, Target: target,
		Sort: 0, Status: status, CreatedAt: "2026-12-01 00:00:00", UpdatedAt: "2026-12-01 00:00:00",
	}
}

// requireEmptyI18nObject asserts the data payload carries an "i18n" key whose
// value is an empty JSON object (v11 adminDetail always returns (object), so a
// task with no translations must still surface "i18n":{}).
func requireEmptyI18nObject(t *testing.T, data map[string]any, ctx string) {
	t.Helper()
	raw, present := data["i18n"]
	if !present {
		t.Fatalf("%s: i18n key missing from %#v", ctx, data)
	}
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("%s: i18n = %T (%#v), want object", ctx, raw, raw)
	}
	if len(m) != 0 {
		t.Fatalf("%s: i18n = %#v, want empty object", ctx, m)
	}
}

// ---- V35721 · GET /admin/tasks (list) ------------------------------------

func TestListTasksSuccessStructureAndOrder(t *testing.T) {
	store := newFakeStore()
	// Seed out of order: expected type asc, then sort asc, then id asc.
	store.seedTask(seededTask(1, "新手任务", "bind_phone", 2, 10, 1, taskadminsvc.StatusEnabled))
	store.seedTask(seededTask(2, "评论", "comment", 1, 5, 3, taskadminsvc.StatusEnabled))
	store.seedTask(seededTask(3, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	store.seedTask(seededTask(4, "分享", "share", 1, 5, 1, taskadminsvc.StatusEnabled))
	// Give ids 2/3/4 distinct sorts to pin the order deterministically.
	func() {
		store.mu.Lock()
		defer store.mu.Unlock()
		store.tasks[2].Sort = 5
		store.tasks[3].Sort = 0
		store.tasks[4].Sort = 0
	}()

	api := NewAdminApi(
		taskadminsvc.NewAdminService(store),
		taskadminsvc.NewLogService(store),
		fakeActor{id: 1, set: allSet},
	)
	r := newRouter(api)
	w, env := do(t, r, http.MethodGet, "/admin/tasks", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 4 {
		t.Fatalf("items = %#v, want 4", env.Data["items"])
	}
	// Order: type asc (1 before 2), sort asc (0 before 5), id asc → 3,4,2,1.
	want := []int64{3, 4, 2, 1}
	for i, id := range want {
		if got := items[i].(map[string]any)["id"].(float64); int64(got) != id {
			t.Fatalf("items[%d].id = %v, want %d (order %v)", i, got, id, want)
		}
	}
	pagination, ok := env.Data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination missing: %#v", env.Data)
	}
	if pagination["total"].(float64) != 4 || pagination["total_pages"].(float64) != 1 {
		t.Fatalf("pagination = %#v", pagination)
	}
	first := items[0].(map[string]any)
	for _, k := range []string{"id", "name", "type", "action", "icon", "description", "points", "target", "sort", "status", "created_at", "updated_at"} {
		if _, present := first[k]; !present {
			t.Fatalf("list item missing field %q: %#v", k, first)
		}
	}
	if _, hasI18n := first["i18n"]; hasI18n {
		t.Fatalf("list item must not carry i18n: %#v", first)
	}
}

func TestListTasksFiltersAndPagination(t *testing.T) {
	api, _ := newAPI(
		seededTask(1, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled),
		seededTask(2, "停用任务", "disabled_act", 1, 5, 1, taskadminsvc.StatusDisabled),
		seededTask(3, "新手", "bind_phone", 2, 10, 1, taskadminsvc.StatusEnabled),
	)
	r := newRouter(api)

	_, env := do(t, r, http.MethodGet, "/admin/tasks?status=1", "")
	if got := env.Data["items"].([]any); len(got) != 2 {
		t.Fatalf("status=1 items = %#v, want 2", got)
	}
	if got := env.Data["pagination"].(map[string]any)["total"].(float64); got != 2 {
		t.Fatalf("status=1 total = %v, want 2", got)
	}

	_, env = do(t, r, http.MethodGet, "/admin/tasks?status=0", "")
	if got := env.Data["items"].([]any); len(got) != 1 || got[0].(map[string]any)["id"].(float64) != 2 {
		t.Fatalf("status=0 items = %#v, want [id 2]", env.Data["items"])
	}

	_, env = do(t, r, http.MethodGet, "/admin/tasks?type=2", "")
	if got := env.Data["items"].([]any); len(got) != 1 || got[0].(map[string]any)["id"].(float64) != 3 {
		t.Fatalf("type=2 items = %#v, want [id 3]", env.Data["items"])
	}

	_, env = do(t, r, http.MethodGet, "/admin/tasks?wd=签", "")
	if got := env.Data["items"].([]any); len(got) != 1 || got[0].(map[string]any)["id"].(float64) != 1 {
		t.Fatalf("wd=签 items = %#v, want [id 1]", env.Data["items"])
	}

	// Pagination: page 2 per_page 2 over 3 rows → 1 item.
	_, env = do(t, r, http.MethodGet, "/admin/tasks?page=2&per_page=2", "")
	if got := env.Data["items"].([]any); len(got) != 1 {
		t.Fatalf("page=2 per_page=2 items = %#v, want 1", env.Data["items"])
	}
}

func TestListTasksInvalidQuery(t *testing.T) {
	api, _ := newAPI(seededTask(1, "a", "act", 1, 1, 1, taskadminsvc.StatusEnabled))
	r := newRouter(api)

	for _, q := range []string{
		"status=2", "status=abc", "status=-1",
		"type=0", "type=3", "type=abc",
		"page=0", "page=-1", "page=abc",
		"per_page=0", "per_page=101", "per_page=abc",
	} {
		w, env := do(t, r, http.MethodGet, "/admin/tasks?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d, want 422", q, w.Code)
		}
		if errData(env) != "validation_failed" {
			t.Fatalf("%s error = %q, want validation_failed", q, errData(env))
		}
	}
}

func TestListTasksRequiresReadPermission(t *testing.T) {
	api, _ := newAPI(seededTask(1, "a", "act", 1, 1, 1, taskadminsvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: createSet} // create only, no read
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tasks", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

func TestListTasksUnauthenticated(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 0, set: nil, err: errors.New("no token")}
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tasks", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errData(env))
	}
}

// ---- V35776 · POST /admin/tasks (create) ---------------------------------

func TestCreateTaskSucceedsWithDefaults(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/tasks",
		`{"name":"每日签到","type":1,"action":"sign_in","points":10,"target":1}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	data := env.Data
	if data["id"].(float64) <= 0 || data["name"] != "每日签到" || data["type"].(float64) != 1 ||
		data["action"] != "sign_in" || data["points"].(float64) != 10 || data["target"].(float64) != 1 {
		t.Fatalf("create response = %#v", data)
	}
	if data["icon"] != "" || data["description"] != "" || data["sort"].(float64) != 0 || data["status"].(float64) != 1 {
		t.Fatalf("create defaults = %#v, want icon/desc '' sort 0 status 1", data)
	}
	if data["created_at"] == "" || data["updated_at"] == "" {
		t.Fatalf("create timestamps empty: %#v", data)
	}
	if len(store.tasks) != 1 {
		t.Fatalf("store rows = %d, want 1", len(store.tasks))
	}
	// P1 fix: a create without i18n must still surface "i18n":{} (v11 adminDetail).
	requireEmptyI18nObject(t, data, "create without i18n")
}

func TestCreateTaskExplicitFields(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/tasks",
		`{"name":"分享","type":2,"action":"share","points":5,"target":3,"status":0,"icon":"s.png","description":"分享内容","sort":7}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["status"].(float64) != 0 || env.Data["icon"] != "s.png" || env.Data["sort"].(float64) != 7 || env.Data["description"] != "分享内容" {
		t.Fatalf("create explicit = %#v", env.Data)
	}
	if len(store.tasks) != 1 {
		t.Fatalf("store rows = %d, want 1", len(store.tasks))
	}
}

func TestCreateTaskDuplicateAction(t *testing.T) {
	api, _ := newAPI(seededTask(1, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/tasks",
		`{"name":"另一个签到","type":1,"action":"sign_in","points":1,"target":1}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "task_action_duplicate" {
		t.Fatalf("status=%d error=%q, want 422 task_action_duplicate", w.Code, errData(env))
	}
}

func TestCreateTaskInvalidInput(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	cases := []string{
		`{}`, // missing everything
		`{"type":1,"action":"a","points":1,"target":1}`,                                           // missing name
		`{"name":"x","action":"a","points":1,"target":1}`,                                         // missing type
		`{"name":"x","type":1,"points":1,"target":1}`,                                             // missing action
		`{"name":"x","type":1,"action":"a","target":1}`,                                           // missing points
		`{"name":"x","type":1,"action":"a","points":1}`,                                           // missing target
		`{"name":"","type":1,"action":"a","points":1,"target":1}`,                                 // empty name
		`{"name":"x","type":3,"action":"a","points":1,"target":1}`,                                // type out of range
		`{"name":"x","type":1,"action":"a-b","points":1,"target":1}`,                              // action invalid charset
		`{"name":"x","type":1,"action":"a","points":-1,"target":1}`,                               // points negative
		`{"name":"x","type":1,"action":"a","points":1,"target":0}`,                                // target below 1
		`{"name":"x","type":1,"action":"a","points":"1","target":1}`,                              // points string
		`{"name":"x","type":1,"action":"a","points":1.5,"target":1}`,                              // points non-integer
		`{"name":123,"type":1,"action":"a","points":1,"target":1}`,                                // name not string
		`{"name":"x","type":1,"action":"a","points":1,"target":1,"status":2}`,                     // status out of range
		`{"name":"` + strings.Repeat("名", 101) + `","type":1,"action":"a","points":1,"target":1}`, // name too long
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/tasks", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	if len(store.tasks) != 0 {
		t.Fatalf("rejected creates wrote %d rows, want 0", len(store.tasks))
	}
}

func TestCreateTaskRequiresCreatePermission(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/tasks",
		`{"name":"x","type":1,"action":"a","points":1,"target":1}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

func TestCreateTaskWithI18n(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/tasks",
		`{"name":"每日签到","type":1,"action":"sign_in","points":10,"target":1,"i18n":{"en":{"name":"Daily sign-in","description":"Sign in"}}}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	i18n, ok := env.Data["i18n"].(map[string]any)
	if !ok {
		t.Fatalf("create i18n missing: %#v", env.Data)
	}
	en, ok := i18n["en"].(map[string]any)
	if !ok || en["name"] != "Daily sign-in" || en["description"] != "Sign in" {
		t.Fatalf("create i18n[en] = %#v", i18n["en"])
	}
}

func TestCreateTaskInvalidI18n(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	cases := []string{
		`{"name":"x","type":1,"action":"a","points":1,"target":1,"i18n":["en"]}`,               // non-empty list
		`{"name":"x","type":1,"action":"a","points":1,"target":1,"i18n":{"en":[]}}`,            // entry list
		`{"name":"x","type":1,"action":"a","points":1,"target":1,"i18n":{"en":{"name":1}}}`,    // name not string
		`{"name":"x","type":1,"action":"a","points":1,"target":1,"i18n":{"en":{"name":null}}}`, // name null
		`{"name":"x","type":1,"action":"a","points":1,"target":1,"i18n":{"en":{"foo":"x"}}}`,   // unknown key
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/tasks", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
}

// ---- V35819 · GET /admin/tasks/:id (detail) ------------------------------

func TestDetailTaskSucceedsWithI18n(t *testing.T) {
	store := newFakeStore()
	store.seedTask(seededTask(7, "每日签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	store.seedI18n(7, "en", "Daily sign-in", "Sign in every day")
	api := NewAdminApi(taskadminsvc.NewAdminService(store), taskadminsvc.NewLogService(store), fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tasks/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["id"].(float64) != 7 || env.Data["name"] != "每日签到" || env.Data["action"] != "sign_in" {
		t.Fatalf("detail response = %#v", env.Data)
	}
	i18n, ok := env.Data["i18n"].(map[string]any)
	if !ok {
		t.Fatalf("detail i18n missing: %#v", env.Data)
	}
	en, ok := i18n["en"].(map[string]any)
	if !ok || en["name"] != "Daily sign-in" {
		t.Fatalf("detail i18n[en] = %#v", i18n["en"])
	}
}

func TestDetailTaskNoTranslationReturnsEmptyI18nObject(t *testing.T) {
	// P1 regression: a task with no translations must still carry "i18n":{} in
	// detail (v11 adminDetail returns (object) unconditionally).
	store := newFakeStore()
	store.seedTask(seededTask(7, "每日签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	api := NewAdminApi(taskadminsvc.NewAdminService(store), taskadminsvc.NewLogService(store), fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tasks/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	requireEmptyI18nObject(t, env.Data, "detail without i18n")
}

func TestDetailTaskNotFound(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tasks/99", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDetailTaskNonNumericID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tasks/abc", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDetailTaskRequiresReadPermission(t *testing.T) {
	api, _ := newAPI(seededTask(7, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: listOnlySet} // list read only, no :id read
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tasks/7", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V35852 · PUT /admin/tasks/:id (update) ------------------------------

func TestUpdateTaskFullReplace(t *testing.T) {
	api, store := newAPI(seededTask(7, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	r := newRouter(api)

	// A full replace: an unsubmitted optional field (icon/description/sort) resets.
	w, env := do(t, r, http.MethodPut, "/admin/tasks/7",
		`{"name":"签到改","type":1,"action":"sign_in","points":20,"target":2,"status":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["name"] != "签到改" || env.Data["points"].(float64) != 20 || env.Data["target"].(float64) != 2 || env.Data["status"].(float64) != 0 {
		t.Fatalf("update response = %#v", env.Data)
	}
	if env.Data["icon"] != "" || env.Data["description"] != "" || env.Data["sort"].(float64) != 0 {
		t.Fatalf("update must reset unsubmitted optional fields: %#v", env.Data)
	}
	requireEmptyI18nObject(t, env.Data, "update without i18n")
	got, found, _ := store.Find(context.Background(), 7)
	if !found || got.Status != taskadminsvc.StatusDisabled {
		t.Fatalf("stored status = %v, want disabled", got)
	}
}

func TestUpdateTaskInvalidInput(t *testing.T) {
	api, _ := newAPI(seededTask(7, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	r := newRouter(api)

	cases := []string{
		`{}`, // empty
		`{"type":1,"action":"a","points":1,"target":1}`,                       // missing name
		`{"name":"x","action":"a","points":1,"target":1}`,                     // missing type
		`{"name":"x","type":1,"points":1,"target":1}`,                         // missing action
		`{"name":"x","type":1,"action":"a","target":1}`,                       // missing points
		`{"name":"x","type":1,"action":"a","points":1}`,                       // missing target
		`{"name":"x","type":3,"action":"a","points":1,"target":1}`,            // type out of range
		`{"name":"x","type":1,"action":"a","points":-1,"target":1}`,           // points negative
		`{"name":"x","type":1,"action":"a","points":1,"target":0}`,            // target below 1
		`{"name":"x","type":1,"action":"a","points":1.5,"target":1}`,          // points non-integer
		`{"name":123,"type":1,"action":"a","points":1,"target":1}`,            // name not string
		`{"name":"x","type":1,"action":"a","points":1,"target":1,"status":2}`, // status out of range
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPut, "/admin/tasks/7", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
}

func TestUpdateTaskUnknownID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/tasks/99",
		`{"name":"x","type":1,"action":"a","points":1,"target":1}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestUpdateTaskInvalidValuePrecedesExistence(t *testing.T) {
	// v11 order: field validation runs before the service existence check, so
	// an unknown id with an invalid field returns 422, not 404.
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/tasks/99",
		`{"name":"x","type":3,"action":"a","points":1,"target":1}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errData(env))
	}
}

func TestUpdateTaskDuplicateAction(t *testing.T) {
	api, _ := newAPI(
		seededTask(7, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled),
		seededTask(8, "签到2", "other_act", 1, 10, 1, taskadminsvc.StatusEnabled),
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/tasks/8",
		`{"name":"签到2","type":1,"action":"sign_in","points":10,"target":1}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "task_action_duplicate" {
		t.Fatalf("status=%d error=%q, want 422 task_action_duplicate", w.Code, errData(env))
	}
}

func TestUpdateTaskRequiresUpdatePermission(t *testing.T) {
	api, _ := newAPI(seededTask(7, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/tasks/7",
		`{"name":"x","type":1,"action":"a","points":1,"target":1}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V35900 · DELETE /admin/tasks/:id (delete) ---------------------------

func TestDeleteTaskSucceeds(t *testing.T) {
	api, store := newAPI(seededTask(7, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tasks/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if len(env.Data) != 0 {
		t.Fatalf("delete data = %#v, want empty object", env.Data)
	}
	if _, found, _ := store.Find(context.Background(), 7); found {
		t.Fatalf("task 7 still present after delete")
	}
}

func TestDeleteTaskReferencedRejected(t *testing.T) {
	store := newFakeStore()
	store.seedTask(seededTask(7, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	store.seedLog(taskadminsvc.AdminTaskLog{UserID: 1, TaskID: 7, Action: "sign_in", Progress: 1, Status: 1, Points: 10, LogDate: "2026-12-01"})
	api := NewAdminApi(taskadminsvc.NewAdminService(store), taskadminsvc.NewLogService(store), fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tasks/7", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "task_in_use" {
		t.Fatalf("status=%d error=%q, want 422 task_in_use", w.Code, errData(env))
	}
	if _, found, _ := store.Find(context.Background(), 7); !found {
		t.Fatalf("referenced task must not be deleted")
	}
}

func TestDeleteTaskNotFound(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tasks/99", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDeleteTaskNonNumericID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tasks/abc", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDeleteTaskRequiresDeletePermission(t *testing.T) {
	api, _ := newAPI(seededTask(7, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tasks/7", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V35930 · GET /admin/task-logs (log list) ----------------------------

func TestListLogsSuccessStructureAndPagination(t *testing.T) {
	store := newFakeStore()
	store.seedTask(seededTask(1, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	store.seedUserName(100, "测试用户")
	claimed := "2026-12-01 10:00:00"
	created := "2026-12-01 00:00:00"
	store.seedLog(taskadminsvc.AdminTaskLog{UserID: 100, TaskID: 1, Action: "sign_in", Progress: 1, Status: 2, Points: 10, LogDate: "2026-12-01", ClaimedAt: &claimed, CreatedAt: &created})
	store.seedLog(taskadminsvc.AdminTaskLog{UserID: 100, TaskID: 1, Action: "sign_in", Progress: 0, Status: 0, Points: 0, LogDate: "2026-12-02"})
	api := NewAdminApi(taskadminsvc.NewAdminService(store), taskadminsvc.NewLogService(store), fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/task-logs", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	items := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %#v, want 2", env.Data["items"])
	}
	// id desc: seed order is id 1 then id 2, so first item is the id-2 row.
	first := items[0].(map[string]any)
	if first["id"].(float64) != 2 {
		t.Fatalf("first item id = %v, want 2 (id desc)", first["id"])
	}
	for _, k := range []string{"id", "user_id", "user_name", "task_id", "task_name", "action", "progress", "status", "points", "log_date", "claimed_at", "created_at"} {
		if _, present := first[k]; !present {
			t.Fatalf("log item missing field %q: %#v", k, first)
		}
	}
	// name resolution: task 1 → "签到", user 100 → "测试用户".
	second := items[1].(map[string]any)
	if second["task_name"] != "签到" || second["user_name"] != "测试用户" {
		t.Fatalf("name resolution = task_name %q user_name %q", second["task_name"], second["user_name"])
	}
	pagination := env.Data["pagination"].(map[string]any)
	if pagination["total"].(float64) != 2 {
		t.Fatalf("pagination = %#v", pagination)
	}
}

func TestListLogsFilter(t *testing.T) {
	store := newFakeStore()
	store.seedTask(seededTask(1, "签到", "sign_in", 1, 10, 1, taskadminsvc.StatusEnabled))
	store.seedTask(seededTask(2, "分享", "share", 1, 5, 1, taskadminsvc.StatusEnabled))
	store.seedLog(taskadminsvc.AdminTaskLog{ID: 1, UserID: 100, TaskID: 1, Status: 1, LogDate: "2026-12-01"})
	store.seedLog(taskadminsvc.AdminTaskLog{ID: 2, UserID: 101, TaskID: 2, Status: 2, LogDate: "2026-12-02"})
	store.seedLog(taskadminsvc.AdminTaskLog{ID: 3, UserID: 100, TaskID: 2, Status: 1, LogDate: "2026-12-03"})
	api := NewAdminApi(taskadminsvc.NewAdminService(store), taskadminsvc.NewLogService(store), fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	_, env := do(t, r, http.MethodGet, "/admin/task-logs?user_id=100", "")
	if got := env.Data["items"].([]any); len(got) != 2 {
		t.Fatalf("user_id=100 items = %#v, want 2", got)
	}

	_, env = do(t, r, http.MethodGet, "/admin/task-logs?task_id=2", "")
	if got := env.Data["items"].([]any); len(got) != 2 {
		t.Fatalf("task_id=2 items = %#v, want 2", got)
	}

	_, env = do(t, r, http.MethodGet, "/admin/task-logs?status=2", "")
	if got := env.Data["items"].([]any); len(got) != 1 || got[0].(map[string]any)["id"].(float64) != 2 {
		t.Fatalf("status=2 items = %#v, want [id 2]", got)
	}

	_, env = do(t, r, http.MethodGet, "/admin/task-logs?from=2026-12-02&to=2026-12-03", "")
	if got := env.Data["items"].([]any); len(got) != 2 {
		t.Fatalf("from/to items = %#v, want 2", got)
	}
}

func TestListLogsUnknownQueryKeyRejected(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/task-logs?foo=1", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errData(env))
	}
}

func TestListLogsInvalidQuery(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	for _, q := range []string{
		"user_id=-1", "user_id=abc",
		"task_id=-1", "task_id=abc",
		"status=3", "status=abc",
		"from=2026-12-01", // lone from (to missing) → service 422
		"to=2026-12-01",   // lone to → 422
		"page=0", "per_page=101",
	} {
		w, env := do(t, r, http.MethodGet, "/admin/task-logs?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("%s status=%d error=%q, want 422 validation_failed", q, w.Code, errData(env))
		}
	}
}

func TestListLogsRequiresReadPermission(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 1, set: logDeleteSet} // delete only, no read
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/task-logs", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V36000 · DELETE /admin/task-logs (batch delete) ---------------------

func TestDeleteLogsSucceeds(t *testing.T) {
	store := newFakeStore()
	store.seedLog(taskadminsvc.AdminTaskLog{ID: 1, UserID: 1, TaskID: 1, LogDate: "2026-12-01"})
	store.seedLog(taskadminsvc.AdminTaskLog{ID: 2, UserID: 1, TaskID: 1, LogDate: "2026-12-01"})
	store.seedLog(taskadminsvc.AdminTaskLog{ID: 3, UserID: 1, TaskID: 1, LogDate: "2026-12-01"})
	api := NewAdminApi(taskadminsvc.NewAdminService(store), taskadminsvc.NewLogService(store), fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/task-logs", `{"ids":[1,3,1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["deleted"].(float64) != 2 {
		t.Fatalf("deleted = %v, want 2 (deduped)", env.Data["deleted"])
	}
	if _, ok := store.logs[2]; !ok {
		t.Fatalf("log 2 must survive")
	}
}

func TestDeleteLogsInvalidInput(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	cases := []string{
		`{}`,            // missing ids
		`{"ids":[]}`,    // empty ids
		`{"ids":"1"}`,   // not an array
		`{"ids":[1.5]}`, // non-integer element
		`{"ids":["1"]}`, // string element
		`{"ids":[0]}`,   // non-positive element (service 422)
		`{"ids":[-1]}`,  // negative element (service 422)
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodDelete, "/admin/task-logs", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
}

func TestDeleteLogsRequiresDeletePermission(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 1, set: logReadSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/task-logs", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- error mapping / auth ------------------------------------------------

func TestStorageFailureMapsTo500(t *testing.T) {
	api := NewAdminApi(failingTaskService{err: errors.New("store unavailable")}, failingLogService{err: errors.New("store unavailable")}, fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tasks", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errData(env))
	}
}

func TestLogStorageFailureMapsTo500(t *testing.T) {
	api := NewAdminApi(taskadminsvc.NewAdminService(newFakeStore()), failingLogService{err: errors.New("store unavailable")}, fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/task-logs", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errData(env))
	}
}

func TestDefaultDenyWithoutActor(t *testing.T) {
	store := newFakeStore()
	api := NewAdminApi(taskadminsvc.NewAdminService(store), taskadminsvc.NewLogService(store), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tasks", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- domain entry --------------------------------------------------------

// TestD18 is the D18 domain entry owned by this package: the HTTP adapter for
// the /admin/tasks + /admin/task-logs route families. It runs the acceptance
// V35721/V35776/V35819/V35852/V35900/V35930/V36000 from reference/raw/trace.tsv
// plus the task's positive acceptances (duplicate action → 422
// task_action_duplicate; update status=0 disables the task, the adapter half of
// the "disable → ListForUser excludes" composition — the full composition is
// service-level TestAdminTaskDisableThenListForUserExcludes) and negative
// acceptances (referenced delete rejected 422 task_in_use; no-permission denied
// 403). The route mounting into the global router and the Casbin binding behind
// the real 401/403 remain the integrator's wiring-phase job.
func TestD18(t *testing.T) {
	t.Run("V35721_List", func(t *testing.T) {
		t.Run("success_structure_and_order", TestListTasksSuccessStructureAndOrder)
		t.Run("filters_and_pagination", TestListTasksFiltersAndPagination)
		t.Run("invalid_query_422", TestListTasksInvalidQuery)
		t.Run("requires_read_permission_403", TestListTasksRequiresReadPermission)
		t.Run("unauthenticated_401", TestListTasksUnauthenticated)
	})
	t.Run("V35776_Create", func(t *testing.T) {
		t.Run("success_201_defaults", TestCreateTaskSucceedsWithDefaults)
		t.Run("explicit_fields", TestCreateTaskExplicitFields)
		t.Run("duplicate_action_422", TestCreateTaskDuplicateAction)
		t.Run("invalid_input_422", TestCreateTaskInvalidInput)
		t.Run("with_i18n", TestCreateTaskWithI18n)
		t.Run("invalid_i18n_422", TestCreateTaskInvalidI18n)
		t.Run("requires_create_permission_403", TestCreateTaskRequiresCreatePermission)
	})
	t.Run("V35819_Detail", func(t *testing.T) {
		t.Run("success_with_i18n", TestDetailTaskSucceedsWithI18n)
		t.Run("no_translation_empty_i18n", TestDetailTaskNoTranslationReturnsEmptyI18nObject)
		t.Run("not_found_404", TestDetailTaskNotFound)
		t.Run("non_numeric_id_404", TestDetailTaskNonNumericID)
		t.Run("requires_read_permission_403", TestDetailTaskRequiresReadPermission)
	})
	t.Run("V35852_Update", func(t *testing.T) {
		t.Run("full_replace", TestUpdateTaskFullReplace)
		t.Run("invalid_input_422", TestUpdateTaskInvalidInput)
		t.Run("unknown_id_404", TestUpdateTaskUnknownID)
		t.Run("invalid_value_precedes_existence", TestUpdateTaskInvalidValuePrecedesExistence)
		t.Run("duplicate_action_422", TestUpdateTaskDuplicateAction)
		t.Run("requires_update_permission_403", TestUpdateTaskRequiresUpdatePermission)
	})
	t.Run("V35900_Delete", func(t *testing.T) {
		t.Run("success_200", TestDeleteTaskSucceeds)
		t.Run("referenced_rejected_422", TestDeleteTaskReferencedRejected)
		t.Run("not_found_404", TestDeleteTaskNotFound)
		t.Run("non_numeric_id_404", TestDeleteTaskNonNumericID)
		t.Run("requires_delete_permission_403", TestDeleteTaskRequiresDeletePermission)
	})
	t.Run("V35930_LogList", func(t *testing.T) {
		t.Run("success_structure_and_pagination", TestListLogsSuccessStructureAndPagination)
		t.Run("filter", TestListLogsFilter)
		t.Run("unknown_query_key_422", TestListLogsUnknownQueryKeyRejected)
		t.Run("invalid_query_422", TestListLogsInvalidQuery)
		t.Run("requires_read_permission_403", TestListLogsRequiresReadPermission)
	})
	t.Run("V36000_LogDelete", func(t *testing.T) {
		t.Run("success_batch", TestDeleteLogsSucceeds)
		t.Run("invalid_input_422", TestDeleteLogsInvalidInput)
		t.Run("requires_delete_permission_403", TestDeleteLogsRequiresDeletePermission)
	})
	t.Run("Positive_DuplicateAction", TestCreateTaskDuplicateAction)
	t.Run("Positive_DisableViaUpdate", TestUpdateTaskFullReplace)
	t.Run("Negative_DeleteProtection", TestDeleteTaskReferencedRejected)
	t.Run("Negative_NoPermissionRejected", TestDefaultDenyWithoutActor)
}
