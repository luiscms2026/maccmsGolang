package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	svctask "github.com/flipped-aurora/gin-vue-admin/server/service/points/task"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// fakeSvc is a Service double whose behavior is injected per test.
type fakeSvc struct {
	listFn  func(ctx context.Context, uid int64) ([]svctask.TaskWithProgress, error)
	claimFn func(ctx context.Context, uid, taskID int64) (*svctask.ClaimResult, error)
}

func (f *fakeSvc) ListForUser(ctx context.Context, uid int64) ([]svctask.TaskWithProgress, error) {
	return f.listFn(ctx, uid)
}

func (f *fakeSvc) Claim(ctx context.Context, uid, taskID int64) (*svctask.ClaimResult, error) {
	return f.claimFn(ctx, uid, taskID)
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// envelope is the frontend v11-native body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

// listData is the GET /api/tasks data payload.
type listData struct {
	Items []taskItem `json:"items"`
}

// doJSON drives the real handler through a gin engine and decodes the envelope.
func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

// doRaw drives the handler and returns only (status, body), safe to call from
// a non-test goroutine (no t.Fatal).
func doRaw(r *gin.Engine, method, path string) (int, string) {
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

// ——— in-memory svctask adapters (real service, real ListForUser/Claim) ———

func logKey(userID, taskID int64, logDate string) string {
	return fmt.Sprintf("%d:%d:%s", userID, taskID, logDate)
}

// logRow is the shared in-memory task_log row: progress (list), status and
// points (claim).
type logRow struct {
	progress int64
	status   svctask.Status
	points   int64
}

// memRepo implements svctask.Repository for the claim path. ClaimLog is a
// mutex-guarded conditional update — the concurrency mutex for the
// already-implemented service's 1→2 transition.
type memRepo struct {
	mu      sync.Mutex
	tasks   map[int64]svctask.Task
	enabled map[int64]bool
	logs    map[string]*logRow
}

func newMemRepo() *memRepo {
	return &memRepo{
		tasks:   map[int64]svctask.Task{},
		enabled: map[int64]bool{},
		logs:    map[string]*logRow{},
	}
}

func (m *memRepo) addTask(t svctask.Task, enabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tasks[t.ID] = t
	m.enabled[t.ID] = enabled
}

func (m *memRepo) setLog(userID, taskID int64, logDate string, status svctask.Status, points int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs[logKey(userID, taskID, logDate)] = &logRow{status: status, points: points}
}

func (m *memRepo) FindTask(_ context.Context, taskID int64) (*svctask.Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok || !m.enabled[taskID] {
		return nil, false, nil
	}
	tt := t
	return &tt, true, nil
}

func (m *memRepo) FindLog(_ context.Context, userID, taskID int64, logDate string) (*svctask.TaskLog, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.logs[logKey(userID, taskID, logDate)]
	if !ok {
		return nil, false, nil
	}
	return &svctask.TaskLog{Status: r.status, Points: r.points}, true, nil
}

func (m *memRepo) ClaimLog(_ context.Context, userID, taskID int64, logDate string, points int64, _ time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.logs[logKey(userID, taskID, logDate)]
	if !ok || r.status != svctask.StatusClaimable {
		return 0, nil
	}
	r.status = svctask.StatusClaimed
	r.points = points
	return 1, nil
}

// memLedger implements svctask.Ledger: it counts the task_reward records.
type memLedger struct {
	mu           sync.Mutex
	balanceAfter int64
	calls        int
}

func newMemLedger() *memLedger { return &memLedger{} }

func (m *memLedger) Record(_ context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	return m.balanceAfter, nil
}

func (m *memLedger) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// memListStore implements svctask.ListStore for the read-only list path.
type memListStore struct {
	mu      sync.Mutex
	tasks   map[int64]svctask.Task
	enabled map[int64]bool
	logs    map[string]*logRow
}

func newMemListStore() *memListStore {
	return &memListStore{
		tasks:   map[int64]svctask.Task{},
		enabled: map[int64]bool{},
		logs:    map[string]*logRow{},
	}
}

func (m *memListStore) addTask(t svctask.Task, enabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tasks[t.ID] = t
	m.enabled[t.ID] = enabled
}

func (m *memListStore) setLog(userID, taskID int64, logDate string, progress int64, status svctask.Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs[logKey(userID, taskID, logDate)] = &logRow{progress: progress, status: status}
}

func (m *memListStore) ListEnabledTasks(_ context.Context) ([]svctask.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []svctask.Task
	for id, t := range m.tasks {
		if m.enabled[id] {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memListStore) FindLog(_ context.Context, userID, taskID int64, logDate string) (*svctask.TaskLog, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.logs[logKey(userID, taskID, logDate)]
	if !ok {
		return nil, false, nil
	}
	return &svctask.TaskLog{Status: r.status, Progress: r.progress}, true, nil
}

// TestD18 is the D18 domain acceptance entry owned by this package: the
// frontend task endpoints GET /api/tasks (V35636) and
// POST /api/tasks/{id}/claim (V35673) from reference/raw/trace.tsv, plus the
// auth (401), no-progress-endpoint, concurrent-claim and enabled-only gates.
func TestD18(t *testing.T) {
	t.Run("V35636", testV35636List)
	t.Run("V35673", testV35673Claim)
	t.Run("auth", testAuth)
	t.Run("no_progress_endpoint", testNoProgressEndpoint)
	t.Run("concurrent_claim_exactly_one", testConcurrentClaimExactlyOne)
	t.Run("only_enabled_tasks", testOnlyEnabledTasks)
}

// TestErrorMapping locks the v11 task-domain machine-code → HTTP-status table
// (errors.tsv lines 124–126): task_not_found 404, task_not_ready and
// task_action_duplicate 422, anything else 500. task_action_duplicate is
// produced only by the admin task CRUD (out of scope here), but the mapping is
// required by the task card and must not regress.
func TestErrorMapping(t *testing.T) {
	cases := []struct {
		code string
		want int
	}{
		{"task_not_found", http.StatusNotFound},
		{"task_not_ready", http.StatusUnprocessableEntity},
		{"task_action_duplicate", http.StatusUnprocessableEntity},
		{"", http.StatusInternalServerError},
		{"unknown_code", http.StatusInternalServerError},
	}
	for _, c := range cases {
		if got := statusFor(c.code); got != c.want {
			t.Fatalf("statusFor(%q) = %d, want %d", c.code, got, c.want)
		}
	}

	if got := messageFor("task_action_duplicate"); got != "任务动作标识已被占用" {
		t.Fatalf("messageFor(task_action_duplicate) = %q", got)
	}
}

// ——— V35636 GET /api/tasks ———

func testV35636List(t *testing.T) {
	t.Run("success_shape", testListSuccessShape)
	t.Run("query_param_rejected", testListQueryParamRejected)
	t.Run("service_error_500", testListServiceError500)
	t.Run("claim_only_wiring_500", testListClaimOnlyWiring500)
}

func testListSuccessShape(t *testing.T) {
	var gotUID int64
	api := NewApi(&fakeSvc{
		listFn: func(_ context.Context, uid int64) ([]svctask.TaskWithProgress, error) {
			gotUID = uid
			return []svctask.TaskWithProgress{
				{
					Task:     svctask.Task{ID: 1, Type: svctask.TypeDaily, Name: "每日评论", Action: "comment", Points: 10, Target: 3},
					Progress: 2,
					Status:   svctask.StatusInProgress,
				},
				{
					Task:     svctask.Task{ID: 2, Type: svctask.TypeOnboarding, Name: "新手任务", Action: "share", Points: 20, Target: 1},
					Progress: 1,
					Status:   svctask.StatusClaimable,
				},
			}, nil
		},
	}, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/tasks", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
	if gotUID != 7 {
		t.Fatalf("ListForUser uid = %d, want 7", gotUID)
	}

	var data listData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if len(data.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(data.Items))
	}
	first := data.Items[0]
	if first.ID != 1 || first.Name != "每日评论" || first.Type != 1 || first.Action != "comment" ||
		first.Points != 10 || first.Target != 3 || first.Progress != 2 || first.Status != 0 {
		t.Fatalf("items[0] = %+v, want the daily task with progress=2 status=0", first)
	}
	second := data.Items[1]
	if second.ID != 2 || second.Type != 2 || second.Progress != 1 || second.Status != 1 {
		t.Fatalf("items[1] = %+v, want the onboarding task with progress=1 status=1", second)
	}
}

func testListQueryParamRejected(t *testing.T) {
	api := NewApi(&fakeSvc{
		listFn: func(_ context.Context, _ int64) ([]svctask.TaskWithProgress, error) {
			return nil, nil
		},
	}, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	// v11 Task::index throws validation_failed whenever any query key is
	// present, even a harmless page parameter.
	for _, q := range []string{"?page=1", "?foo", "?x="} {
		w, env := doJSON(t, r, http.MethodGet, "/api/tasks"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Error != "validation_failed" {
			t.Fatalf("query %q error = %q, want validation_failed", q, env.Error)
		}
	}
}

func testListServiceError500(t *testing.T) {
	api := NewApi(&fakeSvc{
		listFn: func(_ context.Context, _ int64) ([]svctask.TaskWithProgress, error) {
			return nil, context.Canceled
		},
	}, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/tasks", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Error != "internal_error" {
		t.Fatalf("error = %q, want internal_error", env.Error)
	}
}

func testListClaimOnlyWiring500(t *testing.T) {
	// A service wired claim-only (svctask.New, no ListStore) reports
	// ErrListUnavailable from ListForUser — the adapter must fail closed
	// (500), never fabricate an empty list.
	svc := svctask.New(newMemRepo(), newMemLedger())
	api := NewApi(svc, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/tasks", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Error != "internal_error" {
		t.Fatalf("error = %q, want internal_error", env.Error)
	}
}

// ——— V35673 POST /api/tasks/{id}/claim ———

func testV35673Claim(t *testing.T) {
	t.Run("fresh_success", testClaimFreshSuccess)
	t.Run("already_claimed_idempotent", testClaimAlreadyClaimed)
	t.Run("task_not_found_404", testClaimTaskNotFound)
	t.Run("task_not_ready_422", testClaimTaskNotReady)
	t.Run("invalid_id_404", testClaimInvalidID)
}

func newClaimAPI(t *testing.T, fn func(ctx context.Context, uid, taskID int64) (*svctask.ClaimResult, error)) (*Api, *[]int64) {
	t.Helper()
	var seen []int64
	api := NewApi(&fakeSvc{
		listFn: func(_ context.Context, _ int64) ([]svctask.TaskWithProgress, error) { return nil, nil },
		claimFn: func(ctx context.Context, uid, taskID int64) (*svctask.ClaimResult, error) {
			seen = append(seen, uid, taskID)
			return fn(ctx, uid, taskID)
		},
	}, stubResolver{userID: 7, ok: true})
	return api, &seen
}

func testClaimFreshSuccess(t *testing.T) {
	ba := int64(110)
	api, seen := newClaimAPI(t, func(_ context.Context, uid, taskID int64) (*svctask.ClaimResult, error) {
		return &svctask.ClaimResult{TaskID: taskID, Points: 10, AlreadyClaimed: false, BalanceAfter: &ba}, nil
	})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/tasks/7/claim", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if len(*seen) != 2 || (*seen)[0] != 7 || (*seen)[1] != 7 {
		t.Fatalf("Claim called with (uid, taskID) = %v, want (7, 7)", *seen)
	}

	var cr claimResponse
	if err := json.Unmarshal(env.Data, &cr); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if cr.TaskID != 7 || cr.Points != 10 || cr.AlreadyClaimed {
		t.Fatalf("claim = %+v, want task_id=7 points=10 already_claimed=false", cr)
	}
	if cr.BalanceAfter == nil || *cr.BalanceAfter != 110 {
		t.Fatalf("balance_after = %v, want 110", cr.BalanceAfter)
	}
}

func testClaimAlreadyClaimed(t *testing.T) {
	api, _ := newClaimAPI(t, func(_ context.Context, uid, taskID int64) (*svctask.ClaimResult, error) {
		return &svctask.ClaimResult{TaskID: taskID, Points: 10, AlreadyClaimed: true, BalanceAfter: nil}, nil
	})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/tasks/7/claim", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var cr claimResponse
	if err := json.Unmarshal(env.Data, &cr); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if !cr.AlreadyClaimed {
		t.Fatalf("already_claimed = false, want true")
	}
	// balance_after must be absent from the idempotent branch (v11 omits it).
	if bytes := w.Body.String(); strings.Contains(bytes, "balance_after") {
		t.Fatalf("already-claimed body must not carry balance_after: %s", bytes)
	}
}

func testClaimTaskNotFound(t *testing.T) {
	api, _ := newClaimAPI(t, func(_ context.Context, uid, taskID int64) (*svctask.ClaimResult, error) {
		return nil, &svctask.Error{Code: svctask.CodeTaskNotFound}
	})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/tasks/999/claim", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Error != "task_not_found" {
		t.Fatalf("error = %q, want task_not_found", env.Error)
	}
}

func testClaimTaskNotReady(t *testing.T) {
	api, _ := newClaimAPI(t, func(_ context.Context, uid, taskID int64) (*svctask.ClaimResult, error) {
		return nil, &svctask.Error{Code: svctask.CodeTaskNotReady}
	})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/tasks/7/claim", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Error != "task_not_ready" {
		t.Fatalf("error = %q, want task_not_ready", env.Error)
	}
}

func testClaimInvalidID(t *testing.T) {
	api, _ := newClaimAPI(t, func(_ context.Context, uid, taskID int64) (*svctask.ClaimResult, error) {
		return nil, errors.New("should not be called")
	})
	r := newRouter(api)

	for _, id := range []string{"abc", "1.5", "-1", "0"} {
		w, env := doJSON(t, r, http.MethodPost, "/api/tasks/"+id+"/claim", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("id %q status = %d, want 404 (body %s)", id, w.Code, w.Body.String())
		}
		if env.Error != "not_found" {
			t.Fatalf("id %q error = %q, want not_found", id, env.Error)
		}
	}
}

// ——— auth ———

func testAuth(t *testing.T) {
	t.Run("nil_resolver_401", func(t *testing.T) {
		api := NewApi(&fakeSvc{
			listFn:  func(_ context.Context, _ int64) ([]svctask.TaskWithProgress, error) { return nil, nil },
			claimFn: func(_ context.Context, _, _ int64) (*svctask.ClaimResult, error) { return nil, nil },
		}, nil)
		r := newRouter(api)

		w, env := doJSON(t, r, http.MethodGet, "/api/tasks", "")
		if w.Code != http.StatusUnauthorized || env.Error != "unauthenticated" {
			t.Fatalf("list: status=%d error=%q, want 401 unauthenticated", w.Code, env.Error)
		}
		w, env = doJSON(t, r, http.MethodPost, "/api/tasks/7/claim", "")
		if w.Code != http.StatusUnauthorized || env.Error != "unauthenticated" {
			t.Fatalf("claim: status=%d error=%q, want 401 unauthenticated", w.Code, env.Error)
		}
	})

	t.Run("resolver_not_ok_401", func(t *testing.T) {
		api := NewApi(&fakeSvc{
			listFn:  func(_ context.Context, _ int64) ([]svctask.TaskWithProgress, error) { return nil, nil },
			claimFn: func(_ context.Context, _, _ int64) (*svctask.ClaimResult, error) { return nil, nil },
		}, stubResolver{userID: 0, ok: false})
		r := newRouter(api)

		w, env := doJSON(t, r, http.MethodGet, "/api/tasks", "")
		if w.Code != http.StatusUnauthorized || env.Error != "unauthenticated" {
			t.Fatalf("list: status=%d error=%q, want 401 unauthenticated", w.Code, env.Error)
		}
	})
}

// ——— no progress endpoint ———

// testNoProgressEndpoint locks the v11 "no client progress report" contract
// (Task.php:32 class note): InitRouter mounts exactly the two query/claim
// routes and nothing that could advance progress client-side.
func testNoProgressEndpoint(t *testing.T) {
	api := NewApi(&fakeSvc{
		listFn:  func(_ context.Context, _ int64) ([]svctask.TaskWithProgress, error) { return nil, nil },
		claimFn: func(_ context.Context, _, _ int64) (*svctask.ClaimResult, error) { return nil, nil },
	}, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	routes := r.Routes()
	if len(routes) != 2 {
		t.Fatalf("registered routes = %d, want exactly 2 (GET tasks, POST tasks/:id/claim): %+v", len(routes), routes)
	}
	got := map[string]bool{}
	for _, rt := range routes {
		got[rt.Method+" "+rt.Path] = true
	}
	if !got["GET /api/tasks"] || !got["POST /api/tasks/:id/claim"] {
		t.Fatalf("routes = %+v, want GET /api/tasks and POST /api/tasks/:id/claim only", routes)
	}

	// A POST to /api/tasks (no :id) is not a registered route — there is no
	// progress-report endpoint.
	if code, _ := doRaw(r, http.MethodPost, "/api/tasks"); code != http.StatusNotFound {
		t.Fatalf("POST /api/tasks status = %d, want 404 (no progress endpoint)", code)
	}
}

// ——— real-service acceptance (concurrent claim, enabled-only list) ———

// testConcurrentClaimExactlyOne is the D18 acceptance for task claims at the
// HTTP boundary: two concurrent POST /api/tasks/{id}/claim against the real
// svctask.Service (mutex-guarded conditional update) yield exactly one fresh
// claim and one already-claimed loser, and the ledger records the reward once.
func testConcurrentClaimExactlyOne(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	ledger.balanceAfter = 500
	svc := svctask.New(repo, ledger)

	// Onboarding tasks key to the sentinel 1970-01-01, so the claim date is
	// independent of the wall clock.
	repo.addTask(svctask.Task{ID: 7, Type: svctask.TypeOnboarding, Name: "新手任务", Points: 50}, true)
	repo.setLog(1, 7, svctask.OnboardingLogDate, svctask.StatusClaimable, 0)

	api := NewApi(svc, stubResolver{userID: 1, ok: true})
	r := newRouter(api)

	const n = 2
	type outcome struct {
		code int
		body string
	}
	ch := make(chan outcome, n)
	for i := 0; i < n; i++ {
		go func() {
			code, body := doRaw(r, http.MethodPost, "/api/tasks/7/claim")
			ch <- outcome{code: code, body: body}
		}()
	}

	fresh, claimed := 0, 0
	for i := 0; i < n; i++ {
		o := <-ch
		if o.code != http.StatusOK {
			t.Fatalf("concurrent claim status = %d, want 200 (body %s)", o.code, o.body)
		}
		var env envelope
		if err := json.Unmarshal([]byte(o.body), &env); err != nil {
			t.Fatalf("decode %q: %v", o.body, err)
		}
		var cr claimResponse
		if err := json.Unmarshal(env.Data, &cr); err != nil {
			t.Fatalf("decode data %q: %v", env.Data, err)
		}
		if cr.AlreadyClaimed {
			claimed++
		} else {
			fresh++
		}
	}
	if fresh != 1 || claimed != 1 {
		t.Fatalf("fresh=%d claimed=%d, want exactly 1 fresh and 1 already-claimed", fresh, claimed)
	}
	if c := ledger.callCount(); c != 1 {
		t.Fatalf("ledger records = %d, want exactly 1", c)
	}
}

// testOnlyEnabledTasks is the A4 gate at the HTTP boundary: GET /api/tasks over
// the real service returns only enabled tasks (the disabled one is filtered by
// ListForUser's ListEnabledTasks).
func testOnlyEnabledTasks(t *testing.T) {
	store := newMemListStore()
	store.addTask(svctask.Task{ID: 1, Type: svctask.TypeDaily, Name: "每日评论", Action: "comment", Points: 10, Target: 3}, true)
	store.addTask(svctask.Task{ID: 2, Type: svctask.TypeDaily, Name: "禁用任务", Action: "share", Points: 5, Target: 1}, false)
	svc := svctask.NewWithList(newMemRepo(), newMemLedger(), store)

	api := NewApi(svc, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/tasks", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data listData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if len(data.Items) != 1 {
		t.Fatalf("items = %d, want only 1 enabled task (disabled task 2 filtered)", len(data.Items))
	}
	if data.Items[0].ID != 1 {
		t.Fatalf("items[0].ID = %d, want 1", data.Items[0].ID)
	}
}
