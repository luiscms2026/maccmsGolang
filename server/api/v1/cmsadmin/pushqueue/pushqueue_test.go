package pushqueue

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/webpush"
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

// spyStore wraps a MemoryStore and counts each persistence call, so tests can
// assert that a denied request never reaches the store (the "permission before
// sensitive read/write" invariant).
type spyStore struct {
	*webpush.MemoryStore
	createCalls int
	listCalls   int
	findCalls   int
}

func newSpyStore(seed ...webpush.Queue) *spyStore {
	return &spyStore{MemoryStore: webpush.NewMemoryStore(seed...)}
}

func (s *spyStore) Create(c context.Context, q webpush.Queue) (int64, error) {
	s.createCalls++
	return s.MemoryStore.Create(c, q)
}

func (s *spyStore) List(c context.Context, o, l int) ([]webpush.Queue, int64, error) {
	s.listCalls++
	return s.MemoryStore.List(c, o, l)
}

func (s *spyStore) Find(c context.Context, id int64) (*webpush.Queue, bool, error) {
	s.findCalls++
	return s.MemoryStore.Find(c, id)
}

var (
	readSet  = permissions.NewSet(pushQueueActionList, pushQueueActionShow)
	writeSet = permissions.NewSet(pushQueueActionCreate)
	readAll  = permissions.NewSet(permissions.Wildcard)
)

func newRouter(api *PushQueueApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitPushQueueRouter(r.Group("/admin"), api)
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

func seedQueue(id int64, title string, status webpush.Status) webpush.Queue {
	return webpush.Queue{
		ID:        id,
		Title:     title,
		Body:      "body-" + title,
		URL:       "https://example.com/" + title,
		Icon:      "icon-" + title,
		Sent:      int64(id * 10),
		Failed:    int64(id),
		LastID:    int64(id * 100),
		Status:    status,
		CreatedAt: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC),
	}
}

// --- 验收 V35435: POST /admin/push-queues ---

func TestCreateSuccessPersistsSinglePendingRow(t *testing.T) {
	store := newSpyStore()
	api := NewPushQueueApi(store, fakeActor{id: 1, set: writeSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/push-queues", `{"title":"合成推送","body":"正文","url":"https://example.com/x","icon":"ic"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if env.Data["id"] != float64(1) {
		t.Fatalf("id = %#v, want 1", env.Data["id"])
	}

	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("push_queue rows = %d, want exactly 1", len(rows))
	}
	r0 := rows[0]
	if r0.Status != webpush.StatusPending {
		t.Fatalf("status = %v, want StatusPending(0)", r0.Status)
	}
	if r0.Sent != 0 || r0.Failed != 0 || r0.LastID != 0 {
		t.Fatalf("counts/cursor = sent %d failed %d last_id %d, want 0/0/0", r0.Sent, r0.Failed, r0.LastID)
	}
	if r0.Title != "合成推送" || r0.Body != "正文" || r0.URL != "https://example.com/x" || r0.Icon != "ic" {
		t.Fatalf("payload fields wrong: %+v", r0)
	}
	// zero network / single side effect: exactly one store write.
	if store.createCalls != 1 || store.listCalls != 0 || store.findCalls != 0 {
		t.Fatalf("store calls = create %d list %d find %d, want create=1 only", store.createCalls, store.listCalls, store.findCalls)
	}
}

func TestCreateDefaultsOptionalURLIconEmpty(t *testing.T) {
	store := newSpyStore()
	api := NewPushQueueApi(store, fakeActor{id: 1, set: writeSet})
	r := newRouter(api)

	w, _ := do(t, r, http.MethodPost, "/admin/push-queues", `{"title":"t","body":"b"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (body %s)", w.Code, w.Body.String())
	}
	rows := store.Snapshot()
	if len(rows) != 1 || rows[0].URL != "" || rows[0].Icon != "" {
		t.Fatalf("url/icon not defaulted empty: %+v", rows)
	}
}

func TestCreateDefaultDenyWithoutActor(t *testing.T) {
	store := newSpyStore()
	api := NewPushQueueApi(store, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/push-queues", `{"title":"t","body":"b"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.createCalls != 0 || len(store.Snapshot()) != 0 {
		t.Fatalf("nil actor must write nothing")
	}
}

func TestCreateUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	store := newSpyStore()
	api := NewPushQueueApi(store, fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/push-queues", `{"title":"t","body":"b"}`)
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("expected 401 unauthorized, got %d %#v", w.Code, env)
	}
	if store.createCalls != 0 {
		t.Fatalf("unauthorized create reached the store")
	}
}

func TestCreateForbiddenWithoutPushCreate(t *testing.T) {
	// push.read alone does not authorize create.
	store := newSpyStore()
	api := NewPushQueueApi(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/push-queues", `{"title":"t","body":"b"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.createCalls != 0 || len(store.Snapshot()) != 0 {
		t.Fatalf("denied create must not reach/write the store")
	}
}

func TestCreateValidationRejectsInvalidInput(t *testing.T) {
	store := newSpyStore()
	api := NewPushQueueApi(store, fakeActor{id: 1, set: writeSet})
	r := newRouter(api)

	cases := map[string]string{
		"missing title":  `{"body":"b"}`,
		"empty title":    `{"title":"","body":"b"}`,
		"missing body":   `{"title":"t"}`,
		"empty body":     `{"title":"t","body":""}`,
		"title too long": `{"title":"` + strings.Repeat("长", 256) + `","body":"b"}`,
		"body too long":  `{"title":"t","body":"` + strings.Repeat("文", 256) + `"}`,
		"url too long":   `{"title":"t","body":"b","url":"` + strings.Repeat("u", 513) + `"}`,
		"icon too long":  `{"title":"t","body":"b","icon":"` + strings.Repeat("i", 256) + `"}`,
		"not json":       `{`,
	}
	for name, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/push-queues", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("case %q: expected 422 validation_failed, got %d %#v", name, w.Code, env)
		}
	}
	if store.createCalls != 0 || len(store.Snapshot()) != 0 {
		t.Fatalf("invalid input must not write the store")
	}
}

// --- 验收 V35394: GET /admin/push-queues ---

func TestListRequiresPushRead(t *testing.T) {
	store := newSpyStore(seedQueue(1, "a", webpush.StatusPending))
	api := NewPushQueueApi(store, fakeActor{id: 1, set: writeSet}) // push.create only
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/push-queues", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.listCalls != 0 {
		t.Fatalf("denied list reached the store")
	}
}

func TestListOrdersNewestFirstWithPagination(t *testing.T) {
	store := newSpyStore(
		seedQueue(1, "oldest", webpush.StatusPending),
		seedQueue(2, "mid", webpush.StatusSending),
		seedQueue(3, "newest", webpush.StatusCompleted),
	)
	api := NewPushQueueApi(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/push-queues", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("items = %#v, want 3", env.Data["items"])
	}
	first := items[0].(map[string]any)
	if first["id"] != float64(3) {
		t.Fatalf("items[0].id = %#v, want 3 (id DESC)", first["id"])
	}
	pag, ok := env.Data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination missing: %#v", env.Data)
	}
	if pag["page"] != float64(1) || pag["per_page"] != float64(20) || pag["total"] != float64(3) || pag["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v, want page 1 per_page 20 total 3 total_pages 1", pag)
	}
}

func TestListPaginationPageTwo(t *testing.T) {
	seed := make([]webpush.Queue, 0, 5)
	for i := 1; i <= 5; i++ {
		seed = append(seed, seedQueue(int64(i), "t", webpush.StatusPending))
	}
	store := newSpyStore(seed...)
	api := NewPushQueueApi(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/push-queues?page=2&per_page=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	items := env.Data["items"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["id"] != float64(3) || items[1].(map[string]any)["id"] != float64(2) {
		t.Fatalf("page 2 items = %#v, want ids [3 2]", items)
	}
	pag := env.Data["pagination"].(map[string]any)
	if pag["total"] != float64(5) || pag["total_pages"] != float64(3) {
		t.Fatalf("pagination = %#v, want total 5 total_pages 3", pag)
	}
}

func TestListRejectsOutOfRangePagination(t *testing.T) {
	store := newSpyStore()
	api := NewPushQueueApi(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	for _, q := range []string{
		"?page=0",
		"?page=-1",
		"?page=1000000001",
		"?page=abc",
		"?per_page=0",
		"?per_page=101",
		"?per_page=abc",
	} {
		w, env := do(t, r, http.MethodGet, "/admin/push-queues"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("query %q: expected 422 validation_failed, got %d %#v", q, w.Code, env)
		}
	}
	if store.listCalls != 0 {
		t.Fatalf("invalid pagination must not reach the store")
	}
}

// --- 验收 V35477: GET /admin/push-queues/:id ---

func TestShowReturnsRowView(t *testing.T) {
	store := newSpyStore(seedQueue(7, "batch", webpush.StatusSending))
	api := NewPushQueueApi(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/push-queues/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	d := env.Data
	if d["id"] != float64(7) || d["title"] != "batch" || d["status"] != float64(1) {
		t.Fatalf("show view = %#v, want id 7 title batch status 1", d)
	}
	if d["sent"] != float64(70) || d["failed"] != float64(7) || d["last_id"] != float64(700) {
		t.Fatalf("counts/cursor = %#v, want sent 70 failed 7 last_id 700", d)
	}
	if d["created_at"] != "2026-12-15 10:00:00" || d["updated_at"] != "2026-12-15 11:00:00" {
		t.Fatalf("times = %v/%v, want v11 datetime strings", d["created_at"], d["updated_at"])
	}
}

func TestShowNotFound(t *testing.T) {
	store := newSpyStore(seedQueue(1, "a", webpush.StatusPending))
	api := NewPushQueueApi(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/push-queues/999", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("expected 404 not_found, got %d %#v", w.Code, env)
	}
}

func TestShowForbiddenWithoutPushRead(t *testing.T) {
	store := newSpyStore(seedQueue(1, "a", webpush.StatusPending))
	api := NewPushQueueApi(store, fakeActor{id: 1, set: writeSet}) // push.create only
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/push-queues/1", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.findCalls != 0 {
		t.Fatalf("denied show reached the store")
	}
}

func TestShowInvalidID(t *testing.T) {
	store := newSpyStore()
	api := NewPushQueueApi(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	for _, path := range []string{"/admin/push-queues/0", "/admin/push-queues/abc", "/admin/push-queues/-1"} {
		w, env := do(t, r, http.MethodGet, path, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("path %q: expected 422 validation_failed, got %d %#v", path, w.Code, env)
		}
	}
	if store.findCalls != 0 {
		t.Fatalf("invalid id must not reach the store")
	}
}

// --- 权限在 Store 访问前校验（正反例） ---

func TestReadAllWildcardAuthorizesEverything(t *testing.T) {
	store := newSpyStore(seedQueue(1, "a", webpush.StatusPending))
	api := NewPushQueueApi(store, fakeActor{id: 1, set: readAll})
	r := newRouter(api)

	if w, _ := do(t, r, http.MethodGet, "/admin/push-queues", ""); w.Code != http.StatusOK {
		t.Fatalf("wildcard list: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodGet, "/admin/push-queues/1", ""); w.Code != http.StatusOK {
		t.Fatalf("wildcard show: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodPost, "/admin/push-queues", `{"title":"t","body":"b"}`); w.Code != http.StatusCreated {
		t.Fatalf("wildcard create: expected 201, got %d", w.Code)
	}
}
