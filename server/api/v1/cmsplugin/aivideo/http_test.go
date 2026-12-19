package aivideo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	svcaivideo "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/aivideo"
	"github.com/gin-gonic/gin"
)

// fixedClock is a controllable clock for deterministic tests.
type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

// testConfig returns a configured plugin.aivideo scope with a known 26-char
// cron token (synthetic only; no real credential).
func testConfig() svcaivideo.ConfigProvider {
	return svcaivideo.ConfigFunc(func(context.Context) (svcaivideo.Config, error) {
		c := svcaivideo.DefaultConfig()
		c.APIBase = "http://mpt.example.invalid"
		c.APIKey = "test-api-key"
		c.CronToken = "0123456789abcdef0123456789"
		return c, nil
	})
}

// newStack wires a real *svcaivideo.AdminService over memory doubles with a
// fixed clock and a deterministic result-key generator. It returns the doubles
// so tests can seed rows and assert side effects.
func newStack(t *testing.T) (*svcaivideo.AdminService, *svcaivideo.MemoryRepo, *svcaivideo.MemoryClient, *svcaivideo.MemoryObjectStore, *svcaivideo.MemoryLimiter) {
	t.Helper()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := &fixedClock{t: now}
	repo := svcaivideo.NewMemoryRepo(clock.Now)
	client := svcaivideo.NewMemoryClient()
	store := svcaivideo.NewMemoryObjectStore()
	lock := svcaivideo.NewMemoryLock()
	limiter := svcaivideo.NewMemoryLimiter()
	svc := svcaivideo.New(repo, testConfig(), client, store,
		svcaivideo.WithLock(lock),
		svcaivideo.WithNow(clock.Now),
		svcaivideo.WithKeyGen(func(objID int32) string {
			return fmt.Sprintf("upload/mpt/20260101/key%d.mp4", objID)
		}),
	)
	return svcaivideo.NewAdminService(svc, limiter), repo, client, store, limiter
}

// submitOK makes the MoneyPrinterTurbo submit succeed with a scripted remote id.
func submitOK(client *svcaivideo.MemoryClient, remoteID string) {
	client.SetSubmit(func(map[string]any) (string, error) { return remoteID, nil })
}

// seedVod seeds one vod row for the picker/preview.
func seedVod(repo *svcaivideo.MemoryRepo) {
	repo.SeedVod(svcaivideo.Vod{ID: 1, Name: "测试影片", Sub: "副标题", Year: "2024", Area: "内地", Class: "动作,剧情", Blurb: "简介"})
}

// fakeAdmin is a synthetic AdminResolver.
type fakeAdmin struct{ id int64 }

func (f fakeAdmin) ResolveAdmin(*gin.Context) (int64, bool) { return f.id, true }

// newAdminRouter mounts the admin route family under /admin.
func newAdminRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAdminRouter(r.Group("/admin"), api)
	return r
}

// newCronRouter mounts the public cron route under /api.
func newCronRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCronRouter(r.Group("/api"), api)
	return r
}

// gvaEnv is the GVA code/data/msg envelope for decoding admin responses.
type gvaEnv struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// statusEnv is the frontend status/error/message/trace_id envelope.
type statusEnv struct {
	Status  string         `json:"status"`
	Error   string         `json:"error"`
	Message string         `json:"message"`
	TraceID string         `json:"trace_id"`
	Data    map[string]any `json:"data"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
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
	return w
}

func decodeGVA(t *testing.T, w *httptest.ResponseRecorder) gvaEnv {
	t.Helper()
	var env gvaEnv
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode GVA response %q: %v", w.Body.String(), err)
	}
	return env
}

func decodeStatus(t *testing.T, w *httptest.ResponseRecorder) statusEnv {
	t.Helper()
	var env statusEnv
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode status response %q: %v", w.Body.String(), err)
	}
	return env
}

func gvaErr(env gvaEnv) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

// ---- authorization (no side effect) ----

// TestAdminEndpointsAllRequirePoint asserts every admin endpoint is gated by
// its permission point (aivideo.read/create/delete/test): a request without the
// point is 403 forbidden and never reaches the service (no side effect). This
// is the permission counter-example for V48487/V48562/V48655/V48746/V48848/
// V48936/V49024/V49098/V49182/V49226/V49270.
func TestAdminEndpointsAllRequirePoint(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		auth   Authorizer
	}{
		{"vods read", http.MethodGet, "/admin/plugins/aivideo/vods?wd=x", "", NewPointAuthorizer(PointCreate)},
		{"preview create", http.MethodPost, "/admin/plugins/aivideo/preview", `{"vod_id":1}`, NewPointAuthorizer(PointRead)},
		{"tasks read", http.MethodGet, "/admin/plugins/aivideo/tasks", "", NewPointAuthorizer(PointCreate)},
		{"store create", http.MethodPost, "/admin/plugins/aivideo/tasks", `{"vod_id":1}`, NewPointAuthorizer(PointRead)},
		{"retry create", http.MethodPost, "/admin/plugins/aivideo/tasks/1/retry", "", NewPointAuthorizer(PointDelete)},
		{"destroy delete", http.MethodDelete, "/admin/plugins/aivideo/tasks/1", "", NewPointAuthorizer(PointCreate)},
		{"cleanup delete", http.MethodPost, "/admin/plugins/aivideo/cleanup", `{}`, NewPointAuthorizer(PointCreate)},
		{"advance create", http.MethodPost, "/admin/plugins/aivideo/advance", "", NewPointAuthorizer(PointTest)},
		{"ping test", http.MethodPost, "/admin/plugins/aivideo/ping", "", NewPointAuthorizer(PointDelete)},
		{"status read", http.MethodGet, "/admin/plugins/aivideo/status", "", NewPointAuthorizer(PointCreate)},
		{"cron-url create", http.MethodGet, "/admin/plugins/aivideo/cron-url", "", NewPointAuthorizer(PointRead)},
	}
	for _, tc := range cases {
		svc, repo, _, _, _ := newStack(t)
		repo.SetEnabled(true)
		api := NewApi(svc, tc.auth, fakeAdmin{id: 1})
		r := newAdminRouter(api)
		w := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d (body %s)", tc.name, w.Code, w.Body.String())
		}
		if gvaErr(decodeGVA(t, w)) != "forbidden" {
			t.Fatalf("%s: expected forbidden envelope, got %#v", tc.name, decodeGVA(t, w))
		}
		if n := repoTasks(t, repo); n != 0 {
			t.Fatalf("%s: permission denial must have no side effect, repo has %d tasks", tc.name, n)
		}
	}
}

// TestNilAuthorizerDenies asserts a nil authorizer denies every admin route.
func TestNilAuthorizerDenies(t *testing.T) {
	svc, _, _, _, _ := newStack(t)
	api := NewApi(svc, nil, fakeAdmin{id: 1})
	r := newAdminRouter(api)
	w := do(t, r, http.MethodGet, "/admin/plugins/aivideo/status", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 with nil authorizer, got %d", w.Code)
	}
}

// ---- V48487 GET /admin/plugins/aivideo/vods ----

func TestVodsSuccess(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	seedVod(repo)
	api := NewApi(svc, NewPointAuthorizer(PointRead), fakeAdmin{id: 1})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodGet, "/admin/plugins/aivideo/vods?wd=测试", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("expected 1 item, got %#v", env.Data["items"])
	}
	first := items[0].(map[string]any)
	if first["id"] != float64(1) || first["name"] != "测试影片" || first["year"] != float64(2024) || first["class"] != "动作,剧情" {
		t.Fatalf("unexpected hit %#v", first)
	}
}

func TestVodsRejectsInvalidQuery(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	seedVod(repo)
	api := NewApi(svc, NewPointAuthorizer(PointRead), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	for _, q := range []string{"", "?wd=", "?wd=%20", "?bogus=1", "?wd=" + strings.Repeat("长", 101)} {
		w := do(t, r, http.MethodGet, "/admin/plugins/aivideo/vods"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: expected 422, got %d", q, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("query %q: expected validation_failed, got %#v", q, decodeGVA(t, w))
		}
	}
}

// ---- V48562 POST /admin/plugins/aivideo/preview (not persisted) ----

func TestPreviewDoesNotPersist(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	seedVod(repo)
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 1})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/preview", `{"vod_id":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["vod_name"] != "测试影片" || env.Data["subject"] == "" {
		t.Fatalf("preview = %#v", env.Data)
	}
	// preview must never write a task row.
	if n := repoTasks(t, repo); n != 0 {
		t.Fatalf("preview must not persist a task, repo has %d tasks", n)
	}
}

func TestPreviewRejectsInvalidBody(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	seedVod(repo)
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	for _, body := range []string{`{}`, `{"vod_id":0}`, `{"vod_id":-1}`, `{"vod_id":"x"}`, `{"vod_id":1,"extra":2}`, `{"vod_id":1.5}`} {
		w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/preview", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, decodeGVA(t, w))
		}
	}
}

// ---- V48655 GET /admin/plugins/aivideo/tasks ----

func TestTasksPaginatedAndFiltered(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo.SeedTask(svcaivideo.Task{ID: 1, Mid: 1, ObjID: 10, ObjName: "A", Subject: "A", Params: `{}`, Status: svcaivideo.StatusDone, CreatedAt: now, UpdatedAt: now})
	repo.SeedTask(svcaivideo.Task{ID: 2, Mid: 1, ObjID: 20, ObjName: "B", Subject: "B", Params: `{}`, Status: svcaivideo.StatusFailed, CreatedAt: now, UpdatedAt: now})
	api := NewApi(svc, NewPointAuthorizer(PointRead), fakeAdmin{id: 1})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodGet, "/admin/plugins/aivideo/tasks", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["total"] != float64(2) || env.Data["page"] != float64(1) {
		t.Fatalf("list = %#v", env.Data)
	}
	items, _ := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %#v", env.Data["items"])
	}
	// id DESC
	if items[0].(map[string]any)["task_id"] != float64(2) {
		t.Fatalf("expected id-desc order, first = %#v", items[0])
	}
	// filter by vod_id
	w = do(t, r, http.MethodGet, "/admin/plugins/aivideo/tasks?vod_id=10", "")
	env = decodeGVA(t, w)
	items, _ = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["task_id"] != float64(1) {
		t.Fatalf("vod_id filter = %#v", env.Data)
	}
	// filter by task_id (takes precedence over vod_id)
	w = do(t, r, http.MethodGet, "/admin/plugins/aivideo/tasks?task_id=2&vod_id=10", "")
	env = decodeGVA(t, w)
	items, _ = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["task_id"] != float64(2) {
		t.Fatalf("task_id precedence = %#v", env.Data)
	}
}

func TestTasksRejectsInvalidQuery(t *testing.T) {
	svc, _, _, _, _ := newStack(t)
	api := NewApi(svc, NewPointAuthorizer(PointRead), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	for _, q := range []string{"?page=0", "?task_id=0", "?vod_id=-1", "?bogus=1"} {
		w := do(t, r, http.MethodGet, "/admin/plugins/aivideo/tasks"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: expected 422, got %d", q, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("query %q: expected validation_failed, got %#v", q, decodeGVA(t, w))
		}
	}
}

// ---- V48746 POST /admin/plugins/aivideo/tasks (store) ----

func TestStoreCreatesTask(t *testing.T) {
	svc, repo, client, _, _ := newStack(t)
	repo.SetEnabled(true)
	seedVod(repo)
	submitOK(client, "remote-1")
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 7})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/tasks", `{"vod_id":1,"subject":"主题","script":"脚本","terms":["a","b"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["task_id"] != float64(1) {
		t.Fatalf("task_id = %#v, want 1", env.Data["task_id"])
	}
	task, _ := repo.FindTask(context.Background(), 1)
	if task == nil || task.AdminID != 7 || task.Status != svcaivideo.StatusRunning {
		t.Fatalf("task = %#v", task)
	}
	// string terms are split on comma/fullwidth-comma/newline
	w = do(t, r, http.MethodPost, "/admin/plugins/aivideo/tasks", `{"vod_id":1,"subject":"主题2","terms":"x，y\nz"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("string terms: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	task2, _ := repo.FindTask(context.Background(), 2)
	if task2 == nil || task2.Terms != "x,y,z" {
		t.Fatalf("string terms not split: task2.Terms = %q", task2.Terms)
	}
}

func TestStoreRejectsInvalidBody(t *testing.T) {
	svc, repo, client, _, _ := newStack(t)
	repo.SetEnabled(true)
	seedVod(repo)
	submitOK(client, "remote-1")
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	longSubject := strings.Repeat("长", 1001)
	longScript := strings.Repeat("长", 5001)
	longTerm := strings.Repeat("长", 201)
	longTermStr := strings.Repeat("长", 2001)
	for _, body := range []string{
		`{}`,
		`{"vod_id":0}`,
		`{"vod_id":1,"subject":123}`,
		`{"vod_id":1,"subject":"` + longSubject + `"}`,
		`{"vod_id":1,"script":"` + longScript + `"}`,
		`{"vod_id":1,"terms":"` + longTermStr + `"}`,
		`{"vod_id":1,"terms":["` + longTerm + `"]}`,
		`{"vod_id":1,"terms":5}`,
		`{"vod_id":1,"terms":["a",5]}`,
		`{"vod_id":1,"terms":{"0":"a"}}`,
		`{"vod_id":1,"extra":1}`,
	} {
		w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/tasks", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, decodeGVA(t, w))
		}
	}
}

// ---- V48848 POST /admin/plugins/aivideo/tasks/:id/retry ----

func TestRetryResetsAndResubmits(t *testing.T) {
	svc, repo, client, _, _ := newStack(t)
	repo.SetEnabled(true)
	submitOK(client, "remote-2")
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo.SeedTask(svcaivideo.Task{ID: 1, Mid: 1, ObjID: 10, ObjName: "A", Subject: "A", Params: `{"video_subject":"A"}`, Status: svcaivideo.StatusFailed, CreatedAt: now, UpdatedAt: now})
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 1})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/tasks/1/retry", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if decodeGVA(t, w).Data["task_id"] != float64(1) {
		t.Fatalf("retry task_id = %#v", decodeGVA(t, w).Data)
	}
	task, _ := repo.FindTask(context.Background(), 1)
	if task.Status != svcaivideo.StatusRunning || task.RemoteID != "remote-2" {
		t.Fatalf("task after retry = %#v", task)
	}
}

func TestRetryInvalidID422(t *testing.T) {
	svc, _, _, _, _ := newStack(t)
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/tasks/abc/retry", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", decodeGVA(t, w))
	}
}

// ---- V48936 DELETE /admin/plugins/aivideo/tasks/:id ----

func TestDestroyTask(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo.SeedTask(svcaivideo.Task{ID: 1, Mid: 1, ObjID: 10, ObjName: "A", Subject: "A", Params: `{}`, Status: svcaivideo.StatusDone, CreatedAt: now, UpdatedAt: now})
	api := NewApi(svc, NewPointAuthorizer(PointDelete), fakeAdmin{id: 1})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/plugins/aivideo/tasks/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if _, err := repo.FindTask(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if n := repoTasks(t, repo); n != 0 {
		t.Fatalf("task must be deleted, %d remain", n)
	}
	// deleting a missing task → 422 aivideo_failed (v11 unwrap of err_task_not_found)
	w = do(t, r, http.MethodDelete, "/admin/plugins/aivideo/tasks/1", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second delete: expected 422, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "aivideo_failed" {
		t.Fatalf("expected aivideo_failed, got %#v", decodeGVA(t, w))
	}
}

// ---- V49024 POST /admin/plugins/aivideo/cleanup ----

func TestCleanupRemovesOldTasks(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-60 * 24 * time.Hour)
	repo.SeedTask(svcaivideo.Task{ID: 1, Mid: 1, ObjID: 10, ObjName: "A", Subject: "A", Params: `{}`, Status: svcaivideo.StatusDone, CreatedAt: old, UpdatedAt: old})
	repo.SeedTask(svcaivideo.Task{ID: 2, Mid: 1, ObjID: 20, ObjName: "B", Subject: "B", Params: `{}`, Status: svcaivideo.StatusFailed, CreatedAt: old, UpdatedAt: old})
	repo.SeedTask(svcaivideo.Task{ID: 3, Mid: 1, ObjID: 30, ObjName: "C", Subject: "C", Params: `{}`, Status: svcaivideo.StatusDone, CreatedAt: now, UpdatedAt: now})
	api := NewApi(svc, NewPointAuthorizer(PointDelete), fakeAdmin{id: 1})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/cleanup", `{"days":30}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["removed"] != float64(2) {
		t.Fatalf("removed = %#v, want 2", env.Data["removed"])
	}
	if env.Data["message"] == "" {
		t.Fatalf("cleanup message missing: %#v", env.Data)
	}
	if _, err := repo.FindTask(context.Background(), 3); err != nil {
		t.Fatalf("fresh task must survive: %v", err)
	}
}

func TestCleanupRejectsInvalidDays(t *testing.T) {
	svc, _, _, _, _ := newStack(t)
	api := NewApi(svc, NewPointAuthorizer(PointDelete), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	for _, body := range []string{`{"days":"abc"}`, `{"days":"1234567"}`, `{"days":1.5}`, `{"days":true}`, `{"days":1,"extra":2}`} {
		w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/cleanup", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, decodeGVA(t, w))
		}
	}
}

// ---- V49098 POST /admin/plugins/aivideo/advance ----

func TestAdvanceSuccess(t *testing.T) {
	svc, repo, client, _, _ := newStack(t)
	repo.SetEnabled(true)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo.SeedTask(svcaivideo.Task{ID: 1, Mid: 1, ObjID: 10, ObjName: "A", Subject: "A", Params: `{}`, RemoteID: "remote-1", Status: svcaivideo.StatusRunning, CreatedAt: now, UpdatedAt: now})
	client.SetQuery(func(string) (svcaivideo.QueryResult, error) {
		return svcaivideo.QueryResult{Progress: 50, Done: false}, nil
	})
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 1})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/advance", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["checked"] != float64(1) || env.Data["pending"] != float64(1) {
		t.Fatalf("advance = %#v", env.Data)
	}
}

func TestAdvanceDisabled422(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	repo.SetEnabled(false)
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/advance", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if gvaErr(decodeGVA(t, w)) != "plugin_not_enabled" {
		t.Fatalf("expected plugin_not_enabled, got %#v", decodeGVA(t, w))
	}
}

// ---- V49270 POST /admin/plugins/aivideo/ping ----

func TestPingSuccess(t *testing.T) {
	svc, _, client, _, _ := newStack(t)
	client.SetPingErr(nil)
	api := NewApi(svc, NewPointAuthorizer(PointTest), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/ping", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if decodeGVA(t, w).Data["message"] == "" {
		t.Fatalf("ping message missing: %#v", decodeGVA(t, w).Data)
	}
}

func TestPingFailure422(t *testing.T) {
	svc, _, _, _, _ := newStack(t)
	// default MemoryClient.Ping fails (unconfigured) → aivideo_failed 422.
	api := NewApi(svc, NewPointAuthorizer(PointTest), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/ping", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if gvaErr(decodeGVA(t, w)) != "aivideo_failed" {
		t.Fatalf("expected aivideo_failed, got %#v", decodeGVA(t, w))
	}
}

// ---- V49182 GET /admin/plugins/aivideo/status ----

func TestStatus(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	repo.SetEnabled(true)
	api := NewApi(svc, NewPointAuthorizer(PointRead), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	w := do(t, r, http.MethodGet, "/admin/plugins/aivideo/status", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["enabled"] != true || env.Data["configured"] != true {
		t.Fatalf("status = %#v", env.Data)
	}
}

// ---- V49226 GET /admin/plugins/aivideo/cron-url ----

func TestCronURL(t *testing.T) {
	svc, _, _, _, _ := newStack(t)
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	w := do(t, r, http.MethodGet, "/admin/plugins/aivideo/cron-url", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["token"] != "0123456789abcdef0123456789" {
		t.Fatalf("token = %#v", env.Data["token"])
	}
	path, _ := env.Data["path"].(string)
	if !strings.HasPrefix(path, "/api/plugins/aivideo/cron?token=") {
		t.Fatalf("path = %q", path)
	}
}

// ---- V49353 GET /api/plugins/aivideo/cron ----

func TestCronTokenEmptyShortWrong403(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	repo.SetEnabled(true)
	api := NewApi(svc, NewPointAuthorizer(), nil)
	r := newCronRouter(api)
	for _, tc := range []struct {
		name    string
		path    string
		headers map[string]string
	}{
		{"empty", "/api/plugins/aivideo/cron", nil},
		{"short", "/api/plugins/aivideo/cron?token=short", nil},
		{"wrong", "/api/plugins/aivideo/cron?token=wrong-token-000000000", nil},
		{"header short", "/api/plugins/aivideo/cron", map[string]string{"x-mpt-token": "short"}},
	} {
		w := doWithHeaders(t, r, http.MethodGet, tc.path, tc.headers)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d (body %s)", tc.name, w.Code, w.Body.String())
		}
		env := decodeStatus(t, w)
		if env.Status != "error" || env.Error != "forbidden" {
			t.Fatalf("%s: expected forbidden envelope, got %#v", tc.name, env)
		}
	}
}

func TestCronCorrectTokenAdvancesOnce(t *testing.T) {
	svc, repo, client, store, _ := newStack(t)
	repo.SetEnabled(true)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo.SeedTask(svcaivideo.Task{ID: 1, Mid: 1, ObjID: 10, ObjName: "A", Subject: "A", Params: `{}`, RemoteID: "remote-1", Status: svcaivideo.StatusRunning, CreatedAt: now, UpdatedAt: now})
	client.SetQuery(func(string) (svcaivideo.QueryResult, error) {
		return svcaivideo.QueryResult{Progress: 100, Done: true, Path: "tasks/final.mp4"}, nil
	})
	client.SetDownload(func(string) ([]byte, error) { return []byte("synthetic bytes"), nil })
	api := NewApi(svc, NewPointAuthorizer(), nil)
	r := newCronRouter(api)

	// header token takes precedence and works.
	w := doWithHeaders(t, r, http.MethodGet, "/api/plugins/aivideo/cron", map[string]string{"x-mpt-token": "0123456789abcdef0123456789"})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeStatus(t, w)
	if env.Status != "ok" || env.Data["done"] != float64(1) {
		t.Fatalf("cron result = %#v", env)
	}
	task, _ := repo.FindTask(context.Background(), 1)
	if task.Status != svcaivideo.StatusDone {
		t.Fatalf("task status = %d, want DONE", task.Status)
	}
	if len(store.Objects()) != 1 {
		t.Fatalf("stored objects = %v, want 1", store.Objects())
	}

	// Re-advance: the same task is DONE and must not be advanced again.
	w = do(t, r, http.MethodGet, "/api/plugins/aivideo/cron?token=0123456789abcdef0123456789", "")
	if w.Code != http.StatusOK {
		t.Fatalf("re-advance: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env = decodeStatus(t, w)
	if env.Data["done"] != float64(0) {
		t.Fatalf("re-advance must not re-advance a done task: %#v", env.Data)
	}
}

func TestCronDisabled404(t *testing.T) {
	svc, repo, _, _, _ := newStack(t)
	repo.SetEnabled(false)
	api := NewApi(svc, NewPointAuthorizer(), nil)
	r := newCronRouter(api)
	w := do(t, r, http.MethodGet, "/api/plugins/aivideo/cron?token=0123456789abcdef0123456789", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeStatus(t, w)
	if env.Status != "error" || env.Error != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

func TestCronRateLimited429(t *testing.T) {
	svc, repo, _, _, limiter := newStack(t)
	repo.SetEnabled(true)
	limiter.SetErr(svcaivideo.ErrTooManyRequests)
	api := NewApi(svc, NewPointAuthorizer(), nil)
	r := newCronRouter(api)
	w := do(t, r, http.MethodGet, "/api/plugins/aivideo/cron?token=0123456789abcdef0123456789", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeStatus(t, w)
	if env.Error != "too_many_requests" {
		t.Fatalf("expected too_many_requests, got %#v", env)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429")
	}
}

// TestAdminRateLimited429 asserts admin actions surface 429 too_many_requests
// from the service limiter.
func TestAdminRateLimited429(t *testing.T) {
	svc, repo, _, _, limiter := newStack(t)
	repo.SetEnabled(true)
	limiter.SetErr(svcaivideo.ErrTooManyRequests)
	api := NewApi(svc, NewPointAuthorizer(PointRead), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	// vods consumes the search quota bucket, so the limiter error surfaces 429.
	w := do(t, r, http.MethodGet, "/admin/plugins/aivideo/vods?wd=x", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d (body %s)", w.Code, w.Body.String())
	}
	if gvaErr(decodeGVA(t, w)) != "too_many_requests" {
		t.Fatalf("expected too_many_requests, got %#v", decodeGVA(t, w))
	}
}

// TestSubmitDisabled422 asserts an admin submit on a disabled plugin is 422
// plugin_not_enabled (distinct from the cron path's 404 not_found).
func TestSubmitDisabled422(t *testing.T) {
	svc, repo, client, _, _ := newStack(t)
	repo.SetEnabled(false)
	seedVod(repo)
	submitOK(client, "remote-1")
	api := NewApi(svc, NewPointAuthorizer(PointCreate), fakeAdmin{id: 1})
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/plugins/aivideo/tasks", `{"vod_id":1,"subject":"主题"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if gvaErr(decodeGVA(t, w)) != "plugin_not_enabled" {
		t.Fatalf("expected plugin_not_enabled, got %#v", decodeGVA(t, w))
	}
}

func TestPointAuthorizerWildcard(t *testing.T) {
	a := NewPointAuthorizer("*")
	for _, act := range []string{ActionRead, ActionCreate, ActionDelete, ActionTest} {
		if !a.Authorize(nil, act) {
			t.Fatalf("wildcard must authorize %s", act)
		}
	}
	// Without the wildcard, only the held point authorizes; sibling and unknown
	// actions are denied.
	readOnly := NewPointAuthorizer(PointRead)
	if readOnly.Authorize(nil, ActionCreate) || readOnly.Authorize(nil, "bogus") {
		t.Fatal("read-only authorizer must deny create and unknown actions")
	}
	var nilA *PointAuthorizer
	if nilA.Authorize(nil, ActionRead) {
		t.Fatal("nil authorizer must deny")
	}
}

// ---- helpers ----

// doWithHeaders performs a request with optional extra headers.
func doWithHeaders(t *testing.T, r *gin.Engine, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// repoTasks returns the number of tasks in the repo (asserts the repo is a
// *MemoryRepo, which all tests use).
func repoTasks(t *testing.T, repo *svcaivideo.MemoryRepo) int {
	t.Helper()
	// Count via ListTasks with a large page.
	_, total, _, _, err := repo.ListTasks(context.Background(), 1, 1000, 0, 0)
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	return total
}
