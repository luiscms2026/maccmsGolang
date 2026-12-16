package schedules

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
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

// newScheduleSvc builds a real schedule.ScheduleService over an in-memory
// store seeded with the lock rows a well-formed migration would have created
// for the two acceptance keys (buffer_flush non-toggleable, update_check
// toggleable).
func newScheduleSvc() *schedule.ScheduleService {
	store := schedule.NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	store.SeedLock("update_check", "idle", 0, true)
	// The HTTP adapter tests exercise the mapping layer, not the queue: a
	// trivial successful enqueuer keeps Trigger on its happy path. The real
	// Valkey delivery and its failure semantics are covered in the schedule
	// package (valkey_enqueue_test.go).
	enqueue := func(_ context.Context, _ int64, _ string) error { return nil }
	return schedule.NewService(schedule.DefaultRegistry(), store, enqueue)
}

// newRouter builds a test engine with the /admin/schedules route family
// mounted under /admin.
func newRouter(api *ScheduleApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitScheduleRouter(r.Group("/admin"), api)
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

// ---- acceptance: manual-trigger HTTP adapter ----

func TestRunDefaultDenyWithoutActor(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/schedules/buffer_flush/run", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without actor, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestRunUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/schedules/buffer_flush/run", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on resolve error, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "unauthorized" {
		t.Fatalf("expected unauthorized envelope, got %#v", env)
	}
}

func TestRunForbiddenWithoutScheduleRunPoint(t *testing.T) {
	// schedule.read alone does not authorize the run endpoint.
	set := permissions.NewSet(scheduleActionReadList, scheduleActionReadRuns)
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 1, set: set})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/schedules/buffer_flush/run", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without schedule.run, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestRunMissingTaskReturns404(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/schedules/not_a_real_key/run", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unregistered key, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

func TestRunDuplicateTriggerReturns422(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 42, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	// First trigger succeeds (201).
	w1, env1 := do(t, r, http.MethodPost, "/admin/schedules/buffer_flush/run", "")
	if w1.Code != http.StatusCreated {
		t.Fatalf("first trigger: expected 201, got %d (body %s)", w1.Code, w1.Body.String())
	}
	if env1.Code != 0 {
		t.Fatalf("first trigger: expected code 0, got %#v", env1)
	}

	// Second trigger for the same key: already running -> 422.
	w2, env2 := do(t, r, http.MethodPost, "/admin/schedules/buffer_flush/run", "")
	if w2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second trigger: expected 422, got %d", w2.Code)
	}
	if env2.Code != 7 || errData(env2) != "schedule_already_running" {
		t.Fatalf("expected schedule_already_running envelope, got %#v", env2)
	}
}

func TestRunSuccessReturns201WithRunView(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 42, set: permissions.NewSet(scheduleActionRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/schedules/buffer_flush/run", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if env.Data["id"] == nil {
		t.Fatalf("run view missing id: %#v", env.Data)
	}
	if env.Data["schedule_key"] != "buffer_flush" {
		t.Fatalf("schedule_key = %#v, want buffer_flush", env.Data["schedule_key"])
	}
	if env.Data["status"] != "running" {
		t.Fatalf("status = %#v, want running", env.Data["status"])
	}
	if env.Data["trigger_type"] != "manual" {
		t.Fatalf("trigger_type = %#v, want manual", env.Data["trigger_type"])
	}
	if env.Data["admin_id"] != float64(42) {
		t.Fatalf("admin_id = %#v, want 42", env.Data["admin_id"])
	}
}

func TestRunDisabledToggleableReturns422(t *testing.T) {
	svc := newScheduleSvc()
	// Disable update_check via the store (simulating schedule_lock.enabled=0).
	if err := svc.SetEnabled(context.Background(), "update_check", false); err != nil {
		t.Fatalf("seed disable: %v", err)
	}
	api := NewScheduleApi(svc, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/schedules/update_check/run", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for disabled toggleable, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "schedule_disabled" {
		t.Fatalf("expected schedule_disabled envelope, got %#v", env)
	}
}

// ---- complementary route family coverage ----

func TestSetEnabledRequiresTogglePoint(t *testing.T) {
	// schedule.run alone does not authorize the toggle endpoint.
	set := permissions.NewSet(scheduleActionRun)
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 1, set: set})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/schedules/update_check/enabled", `{"enabled":false}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without schedule.toggle, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestSetEnabledRejectsNonBoolBody(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	for _, body := range []string{`{"enabled":"false"}`, `{"enabled":0}`, `{}`} {
		w, env := do(t, r, http.MethodPut, "/admin/schedules/update_check/enabled", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

func TestSetEnabledNonToggleableReturns422(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/schedules/buffer_flush/enabled", `{"enabled":false}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for non-toggleable, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "schedule_not_toggleable" {
		t.Fatalf("expected schedule_not_toggleable envelope, got %#v", env)
	}
}

func TestListRequiresReadPoint(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 1, set: permissions.NewSet(scheduleActionRun)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/schedules", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without schedule.read, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestListReturnsRegistryWithReadPoint(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 1, set: permissions.NewSet(scheduleActionReadList)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/schedules", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("expected non-empty items, got %#v", env.Data["items"])
	}
}

func TestListRunsMissingTaskReturns404(t *testing.T) {
	api := NewScheduleApi(newScheduleSvc(), fakeActor{id: 1, set: permissions.NewSet(scheduleActionReadRuns)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/schedules/nope/runs", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unregistered key, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}
