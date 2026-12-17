package seopush

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	seopushsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seopush"
	"github.com/gin-gonic/gin"
)

// TestD05 is the D05 domain entry for the /admin/seo-push HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD05$'). It
// runs the four acceptance endpoints V42455 (single register), V42530 (list),
// V42595 (detail) and V42629 (batch) from reference/raw/trace.tsv (lines
// 708-711) as named subtests, each with a success assertion plus the
// identity/permission/validation counter-example the trace row demands — no
// skip, no empty run. Every subtest uses the real seopush.Service over the
// in-memory store and recording queue, so the assertions prove the enqueue
// contract (queue name seo.push) without any network call (无真实外发).
func TestD05(t *testing.T) {
	t.Run("V42455", testV42455Create)
	t.Run("V42530", testV42530List)
	t.Run("V42595", testV42595Detail)
	t.Run("V42629", testV42629Batch)
}

func testV42455Create(t *testing.T) {
	svc, store, queue := newSvc(t, 100)
	api := NewSeoPushApi(svc, wildcardActor())
	r := newRouter(api)

	// success: 201, formatted task, one enqueue on seo.push, admin_id recorded.
	w, env := doJSON(t, r, http.MethodPost, "/admin/seo-push", `{"endpoint":"baidu","url":"https://a.example/vod/1.html"}`)
	if w.Code != http.StatusCreated || env.Code != 0 {
		t.Fatalf("create = %d / %+v, want 201 code=0", w.Code, env)
	}
	if env.Data["endpoint"] != "baidu" || env.Data["status"] != "queued" || env.Data["domain"] != "a.example" {
		t.Fatalf("create data = %#v, want endpoint=baidu status=queued domain=a.example", env.Data)
	}
	if queue.Count() != 1 || queue.Pushes()[0].Queue != "seo.push" {
		t.Fatalf("enqueue = %d/%v, want one job on seo.push", queue.Count(), queue.Pushes())
	}
	var p seopushsvc.PushPayload
	if err := json.Unmarshal(queue.Pushes()[0].Payload, &p); err != nil || p.TaskID < 1 {
		t.Fatalf("payload = %v err=%v, want task_id set", p, err)
	}
	rows := store.Tasks()
	if len(rows) != 1 || rows[0].AdminID == nil || *rows[0].AdminID != 1 {
		t.Fatalf("stored rows = %+v, want one row with admin_id=1", rows)
	}

	// validation counter-examples: unknown key, unregistered endpoint, bad url
	// → 422, no side effect.
	before := store.TaskCount()
	for _, body := range []string{
		`{"endpoint":"baidu","url":"https://a.example/x","extra":1}`,
		`{"endpoint":"google","url":"https://a.example/x"}`,
		`{"endpoint":"baidu","url":"ftp://a.example/x"}`,
		`{"endpoint":"baidu"}`,
		`{"endpoint":123,"url":"https://a.example/x"}`,
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/seo-push", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
	if store.TaskCount() != before || queue.Count() != 1 {
		t.Fatalf("invalid create had side effects: rows=%d enqueues=%d", store.TaskCount(), queue.Count())
	}

	// identity counter-example: resolving actor fails → 401.
	if w, _ := doJSON(t, newRouter(NewSeoPushApi(svc, errActor{})), http.MethodPost, "/admin/seo-push", `{"endpoint":"baidu","url":"https://a.example/x"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("create with failing actor = %d, want 401", w.Code)
	}
	// permission counter-example: nil actor (default deny) → 403.
	if w, _ := doJSON(t, newRouter(NewSeoPushApi(svc, nil)), http.MethodPost, "/admin/seo-push", `{"endpoint":"baidu","url":"https://a.example/x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("create with nil actor = %d, want 403", w.Code)
	}
	// read-only actor must not create → 403.
	ro := actorWith(act("/admin/seo-push", http.MethodGet), act("/admin/seo-push/:id", http.MethodGet))
	if w, _ := doJSON(t, newRouter(NewSeoPushApi(svc, ro)), http.MethodPost, "/admin/seo-push", `{"endpoint":"baidu","url":"https://a.example/x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("create without seo_push.create = %d, want 403", w.Code)
	}

	// quota counter-example: same-domain daily quota exhausted → 429 with
	// Retry-After, no row, no enqueue.
	exSvc, exStore, exQueue := newSvc(t, 1)
	mustSeed(t, exStore, seopushsvc.Task{Endpoint: "baidu", URL: "https://a.example/1", Domain: "a.example", Status: seopushsvc.StatusQueued, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	exAPI := NewSeoPushApi(exSvc, wildcardActor())
	w, env = doJSON(t, newRouter(exAPI), http.MethodPost, "/admin/seo-push", `{"endpoint":"baidu","url":"https://a.example/2"}`)
	if w.Code != http.StatusTooManyRequests || errCode(env) != "too_many_requests" {
		t.Fatalf("quota-exhausted create = %d/%q, want 429 too_many_requests", w.Code, errCode(env))
	}
	if ra := w.Header().Get("Retry-After"); ra == "" {
		t.Fatalf("429 create missing Retry-After header")
	}
	if exStore.TaskCount() != 1 || exQueue.Count() != 0 {
		t.Fatalf("429 create had side effects: rows=%d enqueues=%d", exStore.TaskCount(), exQueue.Count())
	}
}

func testV42595Detail(t *testing.T) {
	svc, store, _ := newSvc(t, 10)
	row := mustSeed(t, store, seopushsvc.Task{Endpoint: "bing", URL: "https://a.example/x", Domain: "a.example", Status: seopushsvc.StatusDone, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	api := NewSeoPushApi(svc, wildcardActor())
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/seo-push/"+itoa(row.ID), "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("detail = %d / %+v, want 200", w.Code, env)
	}
	if env.Data["id"] != float64(row.ID) || env.Data["status"] != "done" {
		t.Fatalf("detail data = %#v, want id=%d status=done", env.Data, row.ID)
	}

	// not found counter-example → 404.
	w, env = doJSON(t, r, http.MethodGet, "/admin/seo-push/999999", "")
	if w.Code != http.StatusNotFound || errCode(env) != "not_found" {
		t.Fatalf("missing detail = %d/%q, want 404 not_found", w.Code, errCode(env))
	}
	// non-numeric id → 422 (Go :id always matches; see pathID).
	if w, _ := doJSON(t, r, http.MethodGet, "/admin/seo-push/abc", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("non-numeric detail id = %d, want 422", w.Code)
	}
	// identity/permission counter-examples.
	if w, _ := doJSON(t, newRouter(NewSeoPushApi(svc, errActor{})), http.MethodGet, "/admin/seo-push/"+itoa(row.ID), ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("detail with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewSeoPushApi(svc, nil)), http.MethodGet, "/admin/seo-push/"+itoa(row.ID), ""); w.Code != http.StatusForbidden {
		t.Fatalf("detail with nil actor = %d, want 403", w.Code)
	}
}

func testV42530List(t *testing.T) {
	svc, store, _ := newSvc(t, 10)
	mustSeed(t, store, seopushsvc.Task{Endpoint: "baidu", URL: "https://a.example/1", Domain: "a.example", Status: seopushsvc.StatusQueued, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	mustSeed(t, store, seopushsvc.Task{Endpoint: "baidu", URL: "https://a.example/2", Domain: "a.example", Status: seopushsvc.StatusQueued, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	api := NewSeoPushApi(svc, wildcardActor())
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/seo-push", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = %d / %+v, want 200", w.Code, env)
	}
	items, _ := env.Data["items"].([]any)
	pagination, _ := env.Data["pagination"].(map[string]any)
	quota, _ := env.Data["quota"].(map[string]any)
	if len(items) != 2 || pagination == nil || quota == nil {
		t.Fatalf("list shape = %#v, want items=2 pagination+quota present", env.Data)
	}
	if pagination["total"] != float64(2) || pagination["page"] != float64(1) || pagination["per_page"] != float64(20) {
		t.Fatalf("pagination = %#v, want total=2 page=1 per_page=20", pagination)
	}
	if quota["daily_quota"] != float64(10) || quota["used_today"] != float64(2) || quota["remaining"] != float64(8) {
		t.Fatalf("quota = %#v, want daily=10 used=2 remaining=8", quota)
	}

	// query-boundary counter-examples: unknown key, bad page, bad per_page,
	// bad status, bad endpoint → 422.
	for _, q := range []string{"foo=1", "page=0", "per_page=101", "status=running", "endpoint=google", "status="} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/seo-push?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", q, w.Code, errCode(env))
		}
	}
	// valid filter: status=queued and endpoint=baidu both accepted.
	if w, env := doJSON(t, r, http.MethodGet, "/admin/seo-push?status=queued&endpoint=baidu", ""); w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("valid filters = %d / %+v, want 200", w.Code, env)
	}

	// identity/permission counter-examples.
	if w, _ := doJSON(t, newRouter(NewSeoPushApi(svc, errActor{})), http.MethodGet, "/admin/seo-push", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("list with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewSeoPushApi(svc, nil)), http.MethodGet, "/admin/seo-push", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with nil actor = %d, want 403", w.Code)
	}
}

func testV42629Batch(t *testing.T) {
	targets := []seopushsvc.Target{{SiteID: nil, Domain: "main.example", Scheme: "https"}}
	svc, store, queue := newBatchSvc(t, 2, targets, contentRows(5))
	api := NewSeoPushApi(svc, wildcardActor())
	r := newRouter(api)

	// success: over-quota rows counted skipped, never an error.
	w, env := doJSON(t, r, http.MethodPost, "/admin/seo-push/batch", `{"endpoint":"baidu","module":"vod"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("batch = %d / %+v, want 200", w.Code, env)
	}
	if env.Data["accepted"] != float64(2) || env.Data["skipped"] != float64(3) || env.Data["quota_left"] != float64(0) {
		t.Fatalf("batch data = %#v, want accepted=2 skipped=3 quota_left=0", env.Data)
	}
	sites, _ := env.Data["sites"].([]any)
	if len(sites) != 1 {
		t.Fatalf("sites = %#v, want one fan-out site", env.Data["sites"])
	}
	if store.TaskCount() != 2 || queue.Count() != 2 {
		t.Fatalf("rows=%d enqueues=%d, want 2/2 (over-quota skipped, never errored)", store.TaskCount(), queue.Count())
	}

	// validation counter-examples: unknown key, bad module, bad endpoint,
	// bad scope, empty ids, non-bool all_pages → 422, no side effect.
	before := store.TaskCount()
	for _, body := range []string{
		`{"endpoint":"baidu","module":"vod","extra":1}`,
		`{"endpoint":"baidu","module":"live"}`,
		`{"endpoint":"google","module":"vod"}`,
		`{"endpoint":"baidu","module":"vod","scope":"yesterday"}`,
		`{"endpoint":"baidu","module":"vod","ids":[]}`,
		`{"endpoint":"baidu","module":"vod","ids":[0]}`,
		`{"endpoint":"baidu","module":"vod","ids":"1,2"}`,
		`{"endpoint":"baidu","module":"vod","all_pages":"yes"}`,
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/seo-push/batch", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
	if store.TaskCount() != before || queue.Count() != 2 {
		t.Fatalf("invalid batch had side effects: rows=%d enqueues=%d", store.TaskCount(), queue.Count())
	}

	// identity/permission counter-examples.
	if w, _ := doJSON(t, newRouter(NewSeoPushApi(svc, errActor{})), http.MethodPost, "/admin/seo-push/batch", `{"endpoint":"baidu","module":"vod"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("batch with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewSeoPushApi(svc, nil)), http.MethodPost, "/admin/seo-push/batch", `{"endpoint":"baidu","module":"vod"}`); w.Code != http.StatusForbidden {
		t.Fatalf("batch with nil actor = %d, want 403", w.Code)
	}
}

// --- synthetic service + actor helpers ---

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 1, f.set, f.err
}

func wildcardActor() fakeActor {
	return fakeActor{set: permissions.NewSet(permissions.Wildcard)}
}

func actorWith(actions ...permissions.Action) fakeActor {
	return fakeActor{set: permissions.NewSet(actions...)}
}

type errActor struct{}

func (errActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 0, nil, errors.New("seopush: resolve failed")
}

// newSvc builds the real seopush.Service over the in-memory store + recording
// queue with a fixed daily quota and no batch dependencies (Register/Detail/
// List only).
func newSvc(t *testing.T, quota int) (*seopushsvc.Service, *seopushsvc.MemoryStore, *seopushsvc.RecordingQueue) {
	t.Helper()
	store := seopushsvc.NewMemoryStore()
	queue := seopushsvc.NewRecordingQueue()
	svc := seopushsvc.New(store, queue, seopushsvc.StaticQuota(quota), nil, nil, nil)
	return svc, store, queue
}

// newBatchSvc builds the real seopush.Service with the batch fan-out
// dependencies (fixed targets, synthetic content rows, deterministic URL
// builder) so RegisterBatch runs end-to-end against the in-memory store.
func newBatchSvc(t *testing.T, quota int, targets []seopushsvc.Target, rows []seopushsvc.ContentRow) (*seopushsvc.Service, *seopushsvc.MemoryStore, *seopushsvc.RecordingQueue) {
	t.Helper()
	store := seopushsvc.NewMemoryStore()
	queue := seopushsvc.NewRecordingQueue()
	svc := seopushsvc.New(store, queue, seopushsvc.StaticQuota(quota), fakeTargets{targets: targets}, fakeContent{rows: rows}, fakeURLs{})
	return svc, store, queue
}

type fakeTargets struct {
	targets []seopushsvc.Target
	err     error
}

func (f fakeTargets) Resolve(context.Context) ([]seopushsvc.Target, error) {
	return f.targets, f.err
}

type fakeContent struct {
	rows []seopushsvc.ContentRow
	err  error
}

func (f fakeContent) List(context.Context, string, seopushsvc.ContentListOptions) ([]seopushsvc.ContentRow, error) {
	return f.rows, f.err
}

type fakeURLs struct{}

func (fakeURLs) Build(_ context.Context, scheme, domain, _ string, row seopushsvc.ContentRow) (string, error) {
	return fmt.Sprintf("%s://%s/vod/%d.html", scheme, domain, row.ID), nil
}

func contentRows(n int) []seopushsvc.ContentRow {
	rows := make([]seopushsvc.ContentRow, n)
	for i := range rows {
		rows[i] = seopushsvc.ContentRow{ID: int64(i + 1)}
	}
	return rows
}

func mustSeed(t *testing.T, store *seopushsvc.MemoryStore, row seopushsvc.Task) seopushsvc.Task {
	t.Helper()
	return store.SeedTask(row)
}

func newRouter(api *SeoPushApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitSeoPushRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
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

func errCode(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func act(path, method string) permissions.Action {
	return permissions.Action{Path: path, Method: method}
}
