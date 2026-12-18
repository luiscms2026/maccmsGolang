package customschedule

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobscustomschedule "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/customschedule"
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

// readSet is the custom_schedule_task.read point's action set (index/show/
// action-types).
func readSet() *permissions.Set {
	return permissions.NewSet(
		customScheduleActionReadList,
		customScheduleActionReadDetail,
		customScheduleActionReadTypes,
	)
}

// superSet is the super-admin Wildcard set.
func superSet() *permissions.Set {
	return permissions.NewSet(permissions.Wildcard)
}

// newService builds a real customschedule.Service over an in-memory store with
// a recording enqueuer (records task ids). The real Valkey delivery and its
// failure semantics are covered in the service package (enqueue.go /
// service_test.go); the HTTP adapter tests exercise the mapping layer.
func newService() (*jobscustomschedule.Service, *jobscustomschedule.MemoryStore, *[]int64) {
	store := jobscustomschedule.NewMemoryStore()
	var enqueued []int64
	svc := jobscustomschedule.NewService(jobscustomschedule.DefaultActionRegistry(), store, func(_ context.Context, id int64) error {
		enqueued = append(enqueued, id)
		return nil
	})
	return svc, store, &enqueued
}

// busyStore is a Store decorator whose ClaimRun always loses (dispatcher or a
// concurrent run already claimed), surfacing custom_schedule_task_busy.
type busyStore struct {
	jobscustomschedule.Store
}

func (busyStore) ClaimRun(context.Context, int64, time.Time, int64, time.Time, time.Time) (jobscustomschedule.Task, error) {
	return jobscustomschedule.Task{}, jobscustomschedule.ErrBusy
}

// newRouter builds a test engine with the /admin/custom-schedule-tasks route
// family mounted under /admin.
func newRouter(api *CustomScheduleApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCustomScheduleRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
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
	var m map[string]string
	if err := json.Unmarshal(env.Data, &m); err != nil {
		return ""
	}
	return m["error"]
}

// dataMap decodes the success data object for field assertions.
func dataMap(t *testing.T, env envelope) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

// validIntervalBody / validWeeklyBody are synthetic create payloads.
const validIntervalBody = `{"name":"collect daily","description":"daily collect","action_type":"collect_run","param":{"collect_id":1,"ac":"all"},"schedule_type":"interval","interval_sec":3600}`

const validWeeklyBody = `{"name":"push weekly","action_type":"push_broadcast_dispatch","param":{},"schedule_type":"weekly_hourly","weeks":"1,3","hours":"09,18"}`

// validCreateInput mirrors validIntervalBody as a CreateInput for direct
// service seeding in the busy-store test.
func validCreateInput() jobscustomschedule.CreateInput {
	i := int64(3600)
	return jobscustomschedule.CreateInput{
		Name:         "collect daily",
		Description:  "daily collect",
		ActionType:   "collect_run",
		Param:        map[string]any{"collect_id": float64(1), "ac": "all"},
		ScheduleType: jobscustomschedule.ScheduleTypeInterval,
		IntervalSec:  &i,
	}
}

// ---- TestD16 domain entry (V39220/V39270/V39321/V39384/V39412/V39452/V39480/V39531) ----

func TestD16(t *testing.T) {
	t.Run("V39220_index", testIndex)
	t.Run("V39270_store", testStore)
	t.Run("V39321_batch_status", testBatchStatus)
	t.Run("V39384_show", testShow)
	t.Run("V39412_update", testUpdate)
	t.Run("V39452_destroy", testDestroy)
	t.Run("V39480_run", testRun)
	t.Run("V39531_action_types", testActionTypes)
	t.Run("auth", testAuth)
}

// ---- auth: 无 token 401 / 缺权限 403 / 无 actor 默认拒绝 ----

func testAuth(t *testing.T) {
	t.Run("no_actor_403", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, nil)
		r := newRouter(api)

		for _, tc := range []struct{ method, path string }{
			{http.MethodGet, "/admin/custom-schedule-tasks"},
			{http.MethodPost, "/admin/custom-schedule-tasks"},
			{http.MethodGet, "/admin/custom-schedule-action-types"},
		} {
			w, env := do(t, r, tc.method, tc.path, validIntervalBody)
			if w.Code != http.StatusForbidden {
				t.Fatalf("%s %s: status = %d, want 403", tc.method, tc.path, w.Code)
			}
			if env.Code != 7 || errData(env) != "forbidden" {
				t.Fatalf("%s %s: expected forbidden, got %#v", tc.method, tc.path, env)
			}
		}
	})

	t.Run("unresolved_identity_401", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{err: errors.New("no identity")})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-tasks", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
		if env.Code != 7 || errData(env) != "unauthorized" {
			t.Fatalf("expected unauthorized, got %#v", env)
		}
	})

	t.Run("read_point_does_not_authorize_store", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks", validIntervalBody)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("expected forbidden, got %#v", env)
		}
	})

	t.Run("create_point_does_not_authorize_run", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionCreate)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks/1/run", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("expected forbidden, got %#v", env)
		}
	})

	t.Run("update_point_does_not_authorize_delete", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionUpdate, customScheduleActionBatch)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodDelete, "/admin/custom-schedule-tasks/1", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("expected forbidden, got %#v", env)
		}
	})
}

// ---- V39220 GET /admin/custom-schedule-tasks ----

func testIndex(t *testing.T) {
	t.Run("requires_read_point", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionRun)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-tasks", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("expected forbidden, got %#v", env)
		}
	})

	t.Run("returns_paginated_items", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		// Seed two tasks via the service so the list is non-empty.
		if _, err := svc.Create(context.Background(), validCreateInput(), 7); err != nil {
			t.Fatalf("seed create: %v", err)
		}
		in := validCreateInput()
		in.Name = "second"
		if _, err := svc.Create(context.Background(), in, 7); err != nil {
			t.Fatalf("seed create 2: %v", err)
		}

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-tasks", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		d := dataMap(t, env)
		items, ok := d["items"].([]any)
		if !ok || len(items) != 2 {
			t.Fatalf("items = %#v, want 2", d["items"])
		}
		pag, ok := d["pagination"].(map[string]any)
		if !ok {
			t.Fatalf("pagination missing: %#v", d)
		}
		if pag["total"] != float64(2) || pag["page"] != float64(1) || pag["per_page"] != float64(20) {
			t.Fatalf("pagination = %#v, want total=2 page=1 per_page=20", pag)
		}
	})

	t.Run("unknown_query_key_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-tasks?bogus=1", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})

	t.Run("unknown_action_type_query_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-tasks?action_type=nope", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})

	t.Run("invalid_status_query_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-tasks?status=2", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})
}

// ---- V39270 POST /admin/custom-schedule-tasks ----

func testStore(t *testing.T) {
	t.Run("creates_interval_201", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 42, set: permissions.NewSet(customScheduleActionCreate)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks", validIntervalBody)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
		if env.Code != 0 {
			t.Fatalf("code = %d, want 0", env.Code)
		}
		d := dataMap(t, env)
		if d["name"] != "collect daily" || d["action_type"] != "collect_run" || d["schedule_type"] != "interval" {
			t.Fatalf("created task = %#v", d)
		}
		if d["status"] != float64(jobscustomschedule.StatusEnabled) {
			t.Fatalf("status = %#v, want 1", d["status"])
		}
		if d["interval_sec"] != float64(3600) {
			t.Fatalf("interval_sec = %#v, want 3600", d["interval_sec"])
		}
		if d["created_by"] != float64(42) {
			t.Fatalf("created_by = %#v, want 42", d["created_by"])
		}
		if d["next_run_at"] == nil || d["next_run_at"] == "" {
			t.Fatalf("next_run_at missing: %#v", d)
		}
		if _, ok := d["param"].(map[string]any); !ok {
			t.Fatalf("param = %#v, want object", d["param"])
		}
	})

	t.Run("creates_weekly_hourly_201", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionCreate)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks", validWeeklyBody)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
		d := dataMap(t, env)
		if d["weeks"] != "1,3" || d["hours"] != "09,18" {
			t.Fatalf("weeks/hours = %#v/%#v, want 1,3 / 09,18", d["weeks"], d["hours"])
		}
		if d["interval_sec"] != nil {
			t.Fatalf("interval_sec = %#v, want null", d["interval_sec"])
		}
	})

	t.Run("duplicate_name_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionCreate)})
		r := newRouter(api)

		w1, _ := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks", validIntervalBody)
		if w1.Code != http.StatusCreated {
			t.Fatalf("first create status = %d, want 201 (body %s)", w1.Code, w1.Body.String())
		}
		w2, env2 := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks", validIntervalBody)
		if w2.Code != http.StatusUnprocessableEntity {
			t.Fatalf("second create status = %d, want 422", w2.Code)
		}
		if env2.Code != 7 || errData(env2) != "custom_schedule_task_name_duplicate" {
			t.Fatalf("expected custom_schedule_task_name_duplicate, got %#v", env2)
		}
	})

	t.Run("unknown_action_type_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionCreate)})
		r := newRouter(api)

		body := `{"name":"bad","action_type":"not_a_real_action","schedule_type":"interval","interval_sec":60}`
		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})

	t.Run("unknown_body_key_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionCreate)})
		r := newRouter(api)

		body := `{"name":"x","action_type":"collect_run","schedule_type":"interval","interval_sec":60,"evil":1}`
		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})

	t.Run("missing_name_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionCreate)})
		r := newRouter(api)

		body := `{"action_type":"collect_run","schedule_type":"interval","interval_sec":60}`
		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})
}

// ---- V39321 PUT /admin/custom-schedule-tasks/batch-status ----

func testBatchStatus(t *testing.T) {
	t.Run("disables_existing_only", func(t *testing.T) {
		svc, _, _ := newService()
		a, _ := svc.Create(context.Background(), validCreateInput(), 7)
		in := validCreateInput()
		in.Name = "second"
		b, _ := svc.Create(context.Background(), in, 7)

		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionBatch)})
		r := newRouter(api)

		body := `{"ids":[` + itoa(a.ID) + `,` + itoa(b.ID) + `,99999],"status":0}`
		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/batch-status", body)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		if env.Code != 0 {
			t.Fatalf("code = %d, want 0", env.Code)
		}
		d := dataMap(t, env)
		if d["updated"] != float64(2) {
			t.Fatalf("updated = %#v, want 2", d["updated"])
		}
		if ta, _ := svc.Get(context.Background(), a.ID); ta.Status != jobscustomschedule.StatusDisabled {
			t.Fatalf("task %d status = %d, want disabled", a.ID, ta.Status)
		}
	})

	t.Run("requires_update_point", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/batch-status", `{"ids":[1],"status":0}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("expected forbidden, got %#v", env)
		}
	})

	t.Run("invalid_status_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionBatch)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/batch-status", `{"ids":[1],"status":2}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionBatch)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/batch-status", `{"ids":[1],"status":0,"extra":1}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})

	t.Run("empty_ids_422", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionBatch)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/batch-status", `{"ids":[],"status":0}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})
}

// ---- V39384 GET /admin/custom-schedule-tasks/:id ----

func testShow(t *testing.T) {
	t.Run("returns_task", func(t *testing.T) {
		svc, _, _ := newService()
		created, _ := svc.Create(context.Background(), validCreateInput(), 7)

		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-tasks/"+itoa(created.ID), "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		d := dataMap(t, env)
		if d["id"] != float64(created.ID) || d["name"] != "collect daily" {
			t.Fatalf("task = %#v", d)
		}
	})

	t.Run("missing_404", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-tasks/999", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		if env.Code != 7 || errData(env) != "not_found" {
			t.Fatalf("expected not_found, got %#v", env)
		}
	})

	t.Run("non_numeric_id_404", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-tasks/abc", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		if env.Code != 7 || errData(env) != "not_found" {
			t.Fatalf("expected not_found, got %#v", env)
		}
	})
}

// ---- V39412 PUT /admin/custom-schedule-tasks/:id ----

func testUpdate(t *testing.T) {
	t.Run("partial_update_200", func(t *testing.T) {
		svc, _, _ := newService()
		created, _ := svc.Create(context.Background(), validCreateInput(), 7)

		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionUpdate)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/"+itoa(created.ID), `{"description":"changed"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		d := dataMap(t, env)
		if d["description"] != "changed" {
			t.Fatalf("description = %#v, want changed", d["description"])
		}
		if d["name"] != "collect daily" {
			t.Fatalf("name = %#v, want preserved", d["name"])
		}
	})

	t.Run("duplicate_name_422", func(t *testing.T) {
		svc, _, _ := newService()
		a, _ := svc.Create(context.Background(), validCreateInput(), 7)
		in := validCreateInput()
		in.Name = "second"
		b, _ := svc.Create(context.Background(), in, 7)

		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionUpdate)})
		r := newRouter(api)

		body := `{"name":"` + a.Name + `"}`
		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/"+itoa(b.ID), body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "custom_schedule_task_name_duplicate" {
			t.Fatalf("expected custom_schedule_task_name_duplicate, got %#v", env)
		}
	})

	t.Run("unknown_action_type_422", func(t *testing.T) {
		svc, _, _ := newService()
		created, _ := svc.Create(context.Background(), validCreateInput(), 7)

		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionUpdate)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/"+itoa(created.ID), `{"action_type":"nope"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
	})

	t.Run("missing_404", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionUpdate)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/999", `{"description":"x"}`)
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		if env.Code != 7 || errData(env) != "not_found" {
			t.Fatalf("expected not_found, got %#v", env)
		}
	})

	t.Run("requires_update_point", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPut, "/admin/custom-schedule-tasks/1", `{"description":"x"}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("expected forbidden, got %#v", env)
		}
	})
}

// ---- V39452 DELETE /admin/custom-schedule-tasks/:id ----

func testDestroy(t *testing.T) {
	t.Run("deletes_task", func(t *testing.T) {
		svc, _, _ := newService()
		created, _ := svc.Create(context.Background(), validCreateInput(), 7)

		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionDelete)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodDelete, "/admin/custom-schedule-tasks/"+itoa(created.ID), "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		if env.Code != 0 {
			t.Fatalf("code = %d, want 0", env.Code)
		}
		if _, err := svc.Get(context.Background(), created.ID); jobscustomschedule.Code(err) != jobscustomschedule.CodeNotFound {
			t.Fatalf("task still readable after delete: %v", err)
		}
	})

	t.Run("missing_404", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionDelete)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodDelete, "/admin/custom-schedule-tasks/999", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		if env.Code != 7 || errData(env) != "not_found" {
			t.Fatalf("expected not_found, got %#v", env)
		}
	})

	t.Run("requires_delete_point", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodDelete, "/admin/custom-schedule-tasks/1", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("expected forbidden, got %#v", env)
		}
	})
}

// ---- V39480 POST /admin/custom-schedule-tasks/:id/run ----

func testRun(t *testing.T) {
	t.Run("enqueues_once_201", func(t *testing.T) {
		svc, _, enqueued := newService()
		created, _ := svc.Create(context.Background(), validCreateInput(), 7)

		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionRun)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks/"+itoa(created.ID)+"/run", "")
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
		if env.Code != 0 {
			t.Fatalf("code = %d, want 0", env.Code)
		}
		d := dataMap(t, env)
		if d["queued"] != true {
			t.Fatalf("queued = %#v, want true", d["queued"])
		}
		if d["task_id"] != float64(created.ID) {
			t.Fatalf("task_id = %#v, want %d", d["task_id"], created.ID)
		}
		if d["next_run_at"] == nil || d["next_run_at"] == "" {
			t.Fatalf("next_run_at missing: %#v", d)
		}
		if len(*enqueued) != 1 || (*enqueued)[0] != created.ID {
			t.Fatalf("enqueued = %v, want exactly [%d]", *enqueued, created.ID)
		}
	})

	t.Run("busy_422", func(t *testing.T) {
		svc, store, _ := newService()
		created, err := svc.Create(context.Background(), validCreateInput(), 7)
		if err != nil {
			t.Fatalf("seed create: %v", err)
		}

		busy := jobscustomschedule.NewService(jobscustomschedule.DefaultActionRegistry(), busyStore{store}, func(_ context.Context, id int64) error {
			t.Fatal("enqueuer must not be called on a busy claim")
			return nil
		})
		api := NewCustomScheduleApi(busy, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionRun)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks/"+itoa(created.ID)+"/run", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "custom_schedule_task_busy" {
			t.Fatalf("expected custom_schedule_task_busy, got %#v", env)
		}
	})

	t.Run("disabled_422", func(t *testing.T) {
		svc, _, enqueued := newService()
		in := validCreateInput()
		status := jobscustomschedule.StatusDisabled
		in.Status = &status
		created, _ := svc.Create(context.Background(), in, 7)

		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionRun)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks/"+itoa(created.ID)+"/run", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("expected validation_failed, got %#v", env)
		}
		if len(*enqueued) != 0 {
			t.Fatalf("enqueued = %v, want none", *enqueued)
		}
	})

	t.Run("missing_404", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionRun)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks/999/run", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		if env.Code != 7 || errData(env) != "not_found" {
			t.Fatalf("expected not_found, got %#v", env)
		}
	})

	t.Run("requires_run_point", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodPost, "/admin/custom-schedule-tasks/1/run", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("expected forbidden, got %#v", env)
		}
	})
}

// ---- V39531 GET /admin/custom-schedule-action-types ----

func testActionTypes(t *testing.T) {
	t.Run("returns_directory", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: readSet()})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-action-types", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		if env.Code != 0 {
			t.Fatalf("code = %d, want 0", env.Code)
		}
		d := dataMap(t, env)
		items, ok := d["items"].([]any)
		if !ok || len(items) == 0 {
			t.Fatalf("items = %#v, want non-empty list", d["items"])
		}
		first := items[0].(map[string]any)
		if first["action_type"] == nil || first["description"] == nil {
			t.Fatalf("first entry missing fields: %#v", first)
		}
	})

	t.Run("requires_read_point", func(t *testing.T) {
		svc, _, _ := newService()
		api := NewCustomScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(customScheduleActionRun)})
		r := newRouter(api)

		w, env := do(t, r, http.MethodGet, "/admin/custom-schedule-action-types", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("expected forbidden, got %#v", env)
		}
	})
}

// itoa renders an int64 as a decimal string for URL/body building.
func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
