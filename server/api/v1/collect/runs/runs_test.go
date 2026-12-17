package runs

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
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/run"
	"github.com/gin-gonic/gin"
)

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

// memStore is the synthetic in-memory persistence for the run lifecycle and the
// adapter's read boundary. It implements both run.Repository (driving a real
// run.Service through the HTTP adapter) and Store (run history/detail). A
// single mutex stands in for v11's row-level FOR UPDATE serialization.
type memStore struct {
	mu       sync.Mutex
	nextID   int64
	collects map[int64]string
	runs     map[int64]*run.Run
}

func newMemStore() *memStore {
	return &memStore{nextID: 1, collects: map[int64]string{}, runs: map[int64]*run.Run{}}
}

func (m *memStore) seedCollect(id int64, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.collects[id] = name
}

func (m *memStore) seedRun(r run.Run) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := r
	if cp.ID >= m.nextID {
		m.nextID = cp.ID + 1
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	}
	if cp.UpdatedAt.IsZero() {
		cp.UpdatedAt = cp.CreatedAt
	}
	m.runs[r.ID] = &cp
}

// --- run.Repository ---

func (m *memStore) TransactStart(_ context.Context, collectID int64, decide func([]run.ActiveRun) (*run.Run, error)) (*run.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.collects[collectID]; !ok {
		return nil, run.ErrNotFound
	}
	var active []run.ActiveRun
	for _, r := range m.runs {
		if r.CollectID == collectID && (r.Status == progress.Queued || r.Status == progress.Running) {
			active = append(active, run.ActiveRun{ID: r.ID, Param: r.Param})
		}
	}
	out, err := decide(active)
	if err != nil || out == nil {
		return nil, err
	}
	out.ID = m.nextID
	m.nextID++
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if out.CreatedAt.IsZero() {
		out.CreatedAt = now
	}
	if out.UpdatedAt.IsZero() {
		out.UpdatedAt = now
	}
	m.runs[out.ID] = out
	return cloneRun(out), nil
}

func (m *memStore) TransactCancel(_ context.Context, runID int64, decide func(progress.Status) (bool, error)) (*run.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return nil, run.ErrNotFound
	}
	cancel, err := decide(r.Status)
	if err != nil {
		return nil, err
	}
	if cancel {
		r.Status = progress.Cancelled
		r.UpdatedAt = time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC)
	}
	return cloneRun(r), nil
}

func (m *memStore) TransactResume(_ context.Context, runID int64, decide func(run.ResumeView) (int, error)) (*run.Run, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return nil, 0, run.ErrNotFound
	}
	if _, ok := m.collects[r.CollectID]; !ok {
		return nil, 0, run.ErrNotFound
	}
	var active []run.ActiveRun
	for id, other := range m.runs {
		if id != runID && other.CollectID == r.CollectID &&
			(other.Status == progress.Queued || other.Status == progress.Running) {
			active = append(active, run.ActiveRun{ID: other.ID, Param: other.Param})
		}
	}
	next, err := decide(run.ResumeView{
		Status:      r.Status,
		Param:       r.Param,
		CurrentPage: r.CurrentPage,
		Active:      active,
	})
	if err != nil {
		return nil, 0, err
	}
	r.Status = progress.Running
	r.LastError = ""
	r.UpdatedAt = time.Date(2026, 1, 2, 3, 4, 7, 0, time.UTC)
	return cloneRun(r), next, nil
}

func (m *memStore) Resumable(_ context.Context, max int) ([]run.Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	latest := map[int64]int64{}
	for id, r := range m.runs {
		if cur, ok := latest[r.CollectID]; !ok || id > cur {
			latest[r.CollectID] = id
		}
	}
	var ids []int64
	for _, id := range latest {
		if r := m.runs[id]; r.Status == progress.Failed || r.Status == progress.Cancelled {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	if len(ids) > max {
		ids = ids[:max]
	}
	items := make([]run.Item, 0, len(ids))
	for _, id := range ids {
		r := m.runs[id]
		items = append(items, run.Item{Run: *cloneRun(r), CollectName: m.collects[r.CollectID]})
	}
	return items, nil
}

// --- Store (adapter read boundary) ---

func (m *memStore) List(_ context.Context, collectID int64, page, perPage int) ([]run.Run, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var all []*run.Run
	for _, r := range m.runs {
		if r.CollectID == collectID {
			all = append(all, r)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID > all[j].ID })
	total := len(all)
	start := (page - 1) * perPage
	if start > total {
		start = total
	}
	end := start + perPage
	if end > total {
		end = total
	}
	out := make([]run.Run, 0, end-start)
	for _, r := range all[start:end] {
		out = append(out, *cloneRun(r))
	}
	return out, total, nil
}

func (m *memStore) Detail(_ context.Context, runID int64) (*run.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return nil, run.ErrNotFound
	}
	return cloneRun(r), nil
}

// nilDetailStore is a Store double whose Detail returns (nil, nil) — a store
// bug the adapter must map to 404 rather than a 200 empty object.
type nilDetailStore struct{}

func (nilDetailStore) List(context.Context, int64, int, int) ([]run.Run, int, error) {
	return nil, 0, nil
}

func (nilDetailStore) Detail(context.Context, int64) (*run.Run, error) {
	return nil, nil
}

// spyStore counts read-boundary calls so denied-path tests can assert the store
// is never touched (权限拒绝不查库).
type spyStore struct{ listCalls, detailCalls int }

func (s *spyStore) List(context.Context, int64, int, int) ([]run.Run, int, error) {
	s.listCalls++
	return nil, 0, nil
}

func (s *spyStore) Detail(context.Context, int64) (*run.Run, error) {
	s.detailCalls++
	return nil, run.ErrNotFound
}

// spySvc counts lifecycle calls so denied-path tests can assert the service is
// never touched.
type spySvc struct{ startCalls, cancelCalls, resumeCalls, resumableCalls int }

func (s *spySvc) Start(context.Context, int64, run.StartParams, run.Trigger) (*run.Run, error) {
	s.startCalls++
	return nil, nil
}

func (s *spySvc) Cancel(context.Context, int64) (*run.Run, error) {
	s.cancelCalls++
	return nil, nil
}

func (s *spySvc) Resume(context.Context, int64) (*run.Run, int, error) {
	s.resumeCalls++
	return nil, 0, nil
}

func (s *spySvc) Resumable(context.Context) ([]run.Item, error) {
	s.resumableCalls++
	return nil, nil
}

// errStore is a Store double that always returns a non-sentinel error, for
// fault-injection of the read path (500 internal_error, no detail leak).
type errStore struct{ err error }

func (e errStore) List(context.Context, int64, int, int) ([]run.Run, int, error) {
	return nil, 0, e.err
}

func (e errStore) Detail(context.Context, int64) (*run.Run, error) {
	return nil, e.err
}

func cloneRun(r *run.Run) *run.Run {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Param.IDs = append([]string(nil), r.Param.IDs...)
	if r.Param.H != nil {
		h := *r.Param.H
		cp.Param.H = &h
	}
	return &cp
}

// newAPI builds a RunsApi over a real run.Service + the same in-memory store
// for the read boundary, with the given actor.
func newAPI(st *memStore, actor ActorResolver) *RunsApi {
	return NewRunsApi(run.New(st), st, actor)
}

// newRouter builds a test engine with the collect-run route family mounted
// under /admin.
func newRouter(api *RunsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRunsRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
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

// errData returns the data.error machine code from an error envelope.
func errData(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

// ---- authorization boundary ----

func TestStartDefaultDenyWithoutActor(t *testing.T) {
	api := newAPI(newMemStore(), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without actor, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestStartUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	api := newAPI(newMemStore(), fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on resolve error, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "unauthorized" {
		t.Fatalf("expected unauthorized envelope, got %#v", env)
	}
}

func TestStartForbiddenWithoutCollectRunPoint(t *testing.T) {
	// collect.read alone does not authorize the start endpoint.
	set := permissions.NewSet(collectActionListRuns, collectActionResumable, collectActionShowRun)
	api := newAPI(newMemStore(), fakeActor{id: 1, set: set})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without collect.run, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestListRunsForbiddenWithoutCollectReadPoint(t *testing.T) {
	set := permissions.NewSet(collectActionStartRun, collectActionCancelRun, collectActionResumeRun)
	api := newAPI(newMemStore(), fakeActor{id: 1, set: set})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collects/1/runs", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without collect.read, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestWildcardAuthorizesAll(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("wildcard start = %d %#v, want 200/0", w.Code, env)
	}
}

// TestDeniedStartDoesNotTouchServiceOrStore asserts the default-deny gate runs
// before any service/store call: a start without collect.run is 403 and the
// lifecycle service is never invoked.
func TestDeniedStartDoesNotTouchServiceOrStore(t *testing.T) {
	svc := &spySvc{}
	st := &spyStore{}
	api := NewRunsApi(svc, st, fakeActor{id: 1, set: permissions.NewSet(collectActionListRuns)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
	if svc.startCalls != 0 || svc.cancelCalls != 0 || svc.resumeCalls != 0 || svc.resumableCalls != 0 {
		t.Fatalf("denied start reached the lifecycle service: %+v", svc)
	}
	if st.listCalls != 0 || st.detailCalls != 0 {
		t.Fatalf("denied start reached the store: %+v", st)
	}
}

// TestDeniedReadDoesNotTouchStore asserts a list/detail without collect.read is
// 403 and the store is never invoked.
func TestDeniedReadDoesNotTouchStore(t *testing.T) {
	st := &spyStore{}
	api := NewRunsApi(run.New(newMemStore()), st, fakeActor{id: 1, set: permissions.NewSet(collectActionStartRun)})
	r := newRouter(api)

	w1, _ := do(t, r, http.MethodGet, "/admin/collects/1/runs", "")
	if w1.Code != http.StatusForbidden {
		t.Fatalf("list: expected 403, got %d", w1.Code)
	}
	w2, _ := do(t, r, http.MethodGet, "/admin/collect-runs/1", "")
	if w2.Code != http.StatusForbidden {
		t.Fatalf("detail: expected 403, got %d", w2.Code)
	}
	if st.listCalls != 0 || st.detailCalls != 0 {
		t.Fatalf("denied read reached the store: %+v", st)
	}
}

// ---- start (POST /admin/collects/:id/runs) ----

func TestStartSuccessReturnsRunView(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(collectActionStartRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if env.Data["collect_id"] != float64(1) {
		t.Fatalf("collect_id = %#v, want 1", env.Data["collect_id"])
	}
	if env.Data["status"] != "running" {
		t.Fatalf("status = %#v, want running", env.Data["status"])
	}
	if env.Data["current_page"] != float64(0) {
		t.Fatalf("current_page = %#v, want 0", env.Data["current_page"])
	}
	param, _ := env.Data["param"].(map[string]any)
	if param["ac"] != "all" || param["trigger"] != "admin" {
		t.Fatalf("param = %#v, want ac=all trigger=admin", env.Data["param"])
	}
}

func TestStartMissingCollectReturns404(t *testing.T) {
	api := newAPI(newMemStore(), fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/999/runs", `{"ac":"all"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

func TestStartInvalidBodyReturns422(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	for _, body := range []string{
		`{}`,                          // missing ac
		`{"ac":"bogus"}`,              // bad ac
		`{"ac":"hours"}`,              // hours missing h
		`{"ac":"hours","h":0}`,        // non-positive h
		`{"ac":"ids"}`,                // ids empty
		`{"ac":"ids","ids":[]}`,       // ids empty list
		`{"ac":"all","start_page":0}`, // non-positive start_page
	} {
		w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

func TestStartMalformedJSONReturns422(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{not json`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for malformed JSON, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", env)
	}
}

// TestStartIDsParamRoundTrips verifies the ac=ids body binds through the []any
// shape and normalizes to stringified ids (positive ints stringified, strings
// kept verbatim), plus the trigger snapshot.
func TestStartIDsParamRoundTrips(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"ids","ids":[1,2,"abc"],"start_page":3}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	param, _ := env.Data["param"].(map[string]any)
	if param["ac"] != "ids" || param["start_page"] != float64(3) {
		t.Fatalf("param = %#v, want ac=ids start_page=3", env.Data["param"])
	}
	ids, _ := param["ids"].([]any)
	if len(ids) != 3 || ids[0] != "1" || ids[1] != "2" || ids[2] != "abc" {
		t.Fatalf("ids = %#v, want [1 2 abc] stringified", param["ids"])
	}
}

// TestStartIgnoresDeferredKeys verifies the adapter is lenient about the keys
// the v11 controller accepts but that belong to later slices (auto_bind and the
// per-run ingest overrides): they never affect the run state machine and are
// silently ignored, matching v11 normalizeStartParams' key-sampling.
func TestStartIgnoresDeferredKeys(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all","auto_bind":true,"wd":"x","opt":2,"foo":"bar"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	param, _ := env.Data["param"].(map[string]any)
	if _, has := param["wd"]; has {
		t.Fatalf("param = %#v, deferred keys must not enter the snapshot", env.Data["param"])
	}
}

// TestStartDuplicateReturnsAlreadyActive is V26767: a second start with the
// same params while the first is still running is 422 collect_run_already_active.
func TestStartDuplicateReturnsAlreadyActive(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w1, env1 := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	if w1.Code != http.StatusOK || env1.Code != 0 {
		t.Fatalf("first start = %d %#v, want 200/0", w1.Code, env1)
	}

	w2, env2 := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	if w2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second start: expected 422, got %d", w2.Code)
	}
	if env2.Code != 7 || errData(env2) != "collect_run_already_active" {
		t.Fatalf("expected collect_run_already_active, got %#v", env2)
	}
}

// TestStartDifferentParamsParallel is D10/G01: different params for the same
// source may run in parallel (both 200).
func TestStartDifferentParamsParallel(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w1, _ := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	w2, _ := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"hours","h":24}`)
	if w1.Code != http.StatusOK || w2.Code != http.StatusOK {
		t.Fatalf("parallel starts = %d/%d, want both 200", w1.Code, w2.Code)
	}
}

// ---- list (GET /admin/collects/:id/runs) ----

func TestListRunsPaginated(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	for i := int64(1); i <= 3; i++ {
		st.seedRun(run.Run{ID: i, CollectID: 1, Status: progress.Running, Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})
	}
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(collectActionListRuns)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collects/1/runs?page=1&per_page=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v, want 2", env.Data["items"])
	}
	// id descending: 3, 2.
	first := items[0].(map[string]any)
	if first["id"] != float64(3) {
		t.Fatalf("items[0].id = %#v, want 3", first["id"])
	}
	pagination, _ := env.Data["pagination"].(map[string]any)
	if pagination["total"] != float64(3) || pagination["total_pages"] != float64(2) {
		t.Fatalf("pagination = %#v, want total 3 / total_pages 2", pagination)
	}
}

func TestListRunsInvalidPageReturns422(t *testing.T) {
	api := newAPI(newMemStore(), fakeActor{id: 1, set: permissions.NewSet(collectActionListRuns)})
	r := newRouter(api)

	for _, q := range []string{"page=0", "page=abc", "per_page=0", "per_page=101"} {
		w, env := do(t, r, http.MethodGet, "/admin/collects/1/runs?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: expected 422, got %d", q, w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("query %q: expected validation_failed, got %#v", q, env)
		}
	}
}

// ---- detail (GET /admin/collect-runs/:runId) ----

func TestDetailReturnsRunViewWithMaskedLastError(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	st.seedRun(run.Run{
		ID: 1, CollectID: 1, Status: progress.Failed,
		Param:       run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1},
		CurrentPage: 2,
		LastError:   "GET http://user:pass@src.example/api?ac=list&appkey=SECRET&token=TOK failed",
	})
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(collectActionShowRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collect-runs/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if env.Data["status"] != "failed" {
		t.Fatalf("status = %#v, want failed", env.Data["status"])
	}
	lastErr, _ := env.Data["last_error"].(string)
	if lastErr == "" || strings.Contains(lastErr, "SECRET") || strings.Contains(lastErr, "TOK") {
		t.Fatalf("last_error = %q, want masked without SECRET/TOK", lastErr)
	}
	if !strings.Contains(lastErr, "appkey=***") {
		t.Fatalf("last_error = %q, want appkey=***", lastErr)
	}
	if strings.Contains(lastErr, "user:pass@") {
		t.Fatalf("last_error = %q, userinfo not masked", lastErr)
	}
}

// TestNonNumericRunIDReturns404 verifies the v11 `\d+` route pinning: a
// non-numeric :runId is 404 (route does not match), never 422.
func TestNonNumericRunIDReturns404(t *testing.T) {
	api := newAPI(newMemStore(), fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collect-runs/abc", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

// TestNonNumericCollectIDReturns404 verifies the same `\d+` pinning for the
// collect-scoped :id.
func TestNonNumericCollectIDReturns404(t *testing.T) {
	api := newAPI(newMemStore(), fakeActor{id: 1, set: permissions.NewSet(collectActionListRuns)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collects/abc/runs", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

func TestDetailMissingReturns404(t *testing.T) {
	api := newAPI(newMemStore(), fakeActor{id: 1, set: permissions.NewSet(collectActionShowRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collect-runs/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

func TestDetailEmptyLastErrorIsNull(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	st.seedRun(run.Run{ID: 1, CollectID: 1, Status: progress.Running, Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(collectActionShowRun)})
	r := newRouter(api)

	_, env := do(t, r, http.MethodGet, "/admin/collect-runs/1", "")
	if v, present := env.Data["last_error"]; !present || v != nil {
		t.Fatalf("last_error = %#v, want null", env.Data["last_error"])
	}
}

// TestDetailNilRunReturns404 verifies a store returning (nil, nil) — a store
// bug — maps to 404, not a 200 empty object.
func TestDetailNilRunReturns404(t *testing.T) {
	api := NewRunsApi(run.New(newMemStore()), nilDetailStore{}, fakeActor{id: 1, set: permissions.NewSet(collectActionShowRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collect-runs/1", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nil run, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

// ---- resumable (GET /admin/collect-runs/resumable) ----

func TestResumableReturnsItemsWithCollectName(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "one")
	st.seedCollect(2, "two")
	st.seedRun(run.Run{ID: 1, CollectID: 1, Status: progress.Failed, Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})
	st.seedRun(run.Run{ID: 2, CollectID: 2, Status: progress.Cancelled, Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})

	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(collectActionResumable)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collect-runs/resumable", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v, want 2", env.Data["items"])
	}
	// id desc: 2 then 1.
	first := items[0].(map[string]any)
	if first["id"] != float64(2) || first["collect_name"] != "two" {
		t.Fatalf("items[0] = %#v, want id 2 / collect_name two", first)
	}
}

// ---- cancel (POST /admin/collect-runs/:runId/cancel) ----

func TestCancelRunningReturns200(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	st.seedRun(run.Run{ID: 1, CollectID: 1, Status: progress.Running, Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(collectActionCancelRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collect-runs/1/cancel", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 || env.Data["status"] != "cancelled" {
		t.Fatalf("expected cancelled status, got %#v", env)
	}
}

// TestCancelTerminalReturns422 is V26920: a done/failed/cancelled run is 422
// collect_run_not_cancellable.
func TestCancelTerminalReturns422(t *testing.T) {
	for _, stt := range []progress.Status{progress.Done, progress.Failed, progress.Cancelled} {
		t.Run(stt.String(), func(t *testing.T) {
			st := newMemStore()
			st.seedCollect(1, "site")
			st.seedRun(run.Run{ID: 1, CollectID: 1, Status: stt, Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})
			api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
			r := newRouter(api)

			w, env := do(t, r, http.MethodPost, "/admin/collect-runs/1/cancel", "")
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("expected 422, got %d", w.Code)
			}
			if env.Code != 7 || errData(env) != "collect_run_not_cancellable" {
				t.Fatalf("expected collect_run_not_cancellable, got %#v", env)
			}
		})
	}
}

func TestCancelMissingReturns404(t *testing.T) {
	api := newAPI(newMemStore(), fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collect-runs/999/cancel", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

// ---- resume (POST /admin/collect-runs/:runId/resume) ----

func TestResumeFailedReturns200Running(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	st.seedRun(run.Run{ID: 1, CollectID: 1, Status: progress.Failed, CurrentPage: 2, LastError: "boom", Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(collectActionResumeRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collect-runs/1/resume", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 || env.Data["status"] != "running" {
		t.Fatalf("expected running status, got %#v", env)
	}
	// last_error is cleared by resume -> null.
	if v, present := env.Data["last_error"]; !present || v != nil {
		t.Fatalf("last_error = %#v, want null after resume", env.Data["last_error"])
	}
}

// TestResumeInvalidStateReturns422 is V26974: queued/running/done is 422
// collect_run_not_resumable.
func TestResumeInvalidStateReturns422(t *testing.T) {
	for _, stt := range []progress.Status{progress.Queued, progress.Running, progress.Done} {
		t.Run(stt.String(), func(t *testing.T) {
			st := newMemStore()
			st.seedCollect(1, "site")
			st.seedRun(run.Run{ID: 1, CollectID: 1, Status: stt, Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})
			api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
			r := newRouter(api)

			w, env := do(t, r, http.MethodPost, "/admin/collect-runs/1/resume", "")
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("expected 422, got %d", w.Code)
			}
			if env.Code != 7 || errData(env) != "collect_run_not_resumable" {
				t.Fatalf("expected collect_run_not_resumable, got %#v", env)
			}
		})
	}
}

func TestResumeMissingReturns404(t *testing.T) {
	api := newAPI(newMemStore(), fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collect-runs/999/resume", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

// TestResumeSameParamsActiveReturnsAlreadyActive verifies resume passes through
// the same-params guard (issue #775): a cancelled run with the same params as
// an already-active run must not be resumed (422 collect_run_already_active).
func TestResumeSameParamsActiveReturnsAlreadyActive(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	st.seedRun(run.Run{ID: 1, CollectID: 1, Status: progress.Running, Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})
	st.seedRun(run.Run{ID: 2, CollectID: 1, Status: progress.Cancelled, CurrentPage: 3, Param: run.Params{AC: run.ACModeAll, IDs: []string{}, StartPage: 1}})
	api := newAPI(st, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collect-runs/2/resume", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "collect_run_already_active" {
		t.Fatalf("expected collect_run_already_active, got %#v", env)
	}
}

// ---- fault injection (500 mapping, no detail leak) ----

func TestDetailStoreErrorMaps500(t *testing.T) {
	st := newMemStore()
	api := NewRunsApi(run.New(st), errStore{err: errors.New("secret db detail")}, fakeActor{id: 1, set: permissions.NewSet(collectActionShowRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collect-runs/1", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "internal_error" {
		t.Fatalf("expected internal_error, got %#v", env)
	}
	if strings.Contains(w.Body.String(), "secret db detail") {
		t.Fatalf("internal error detail leaked into response: %s", w.Body.String())
	}
}

func TestListStoreErrorMaps500(t *testing.T) {
	st := newMemStore()
	api := NewRunsApi(run.New(st), errStore{err: errors.New("secret db detail")}, fakeActor{id: 1, set: permissions.NewSet(collectActionListRuns)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collects/1/runs", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "internal_error" {
		t.Fatalf("expected internal_error, got %#v", env)
	}
}

// TestNilStoreMaps500 verifies a nil store (programming error) maps to 500, not
// a panic.
func TestNilStoreMaps500(t *testing.T) {
	api := NewRunsApi(run.New(newMemStore()), nil, fakeActor{id: 1, set: permissions.NewSet(collectActionShowRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collect-runs/1", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "internal_error" {
		t.Fatalf("expected internal_error, got %#v", env)
	}
}

// TestNilSvcMaps500 verifies a nil service (programming error) maps to 500, not
// a panic.
func TestNilSvcMaps500(t *testing.T) {
	api := NewRunsApi(nil, newMemStore(), fakeActor{id: 1, set: permissions.NewSet(collectActionStartRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/runs", `{"ac":"all"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "internal_error" {
		t.Fatalf("expected internal_error, got %#v", env)
	}
}
