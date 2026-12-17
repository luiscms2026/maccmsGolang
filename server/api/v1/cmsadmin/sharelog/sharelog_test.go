package sharelog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	sharesvc "github.com/flipped-aurora/gin-vue-admin/server/service/social/share"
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

// memRepo is an in-memory share.Repository for tests only. It is not shared
// across processes and must not be used to persist real data. It models the
// SQL semantics the adapter relies on: List orders created_at DESC, id DESC
// with offset/limit; the delete methods return the rows affected; the upsert
// assigns a fresh id. It also counts each list/delete call so tests can assert
// that a denied request never reaches the store (the "permission before
// sensitive read/write" invariant).
type memRepo struct {
	mu   sync.RWMutex
	rows map[int64]sharesvc.Row
	next int64

	listCalls            int
	deleteByIDsCalls     int
	deleteByFiltersCalls int
}

func newMemRepo() *memRepo {
	return &memRepo{rows: make(map[int64]sharesvc.Row), next: 1}
}

func (m *memRepo) touches() int {
	return m.listCalls + m.deleteByIDsCalls + m.deleteByFiltersCalls
}

// UpsertShare implements sharesvc.Repository (simple insert for seeding; the
// adapter never exercises dedup, that is service/share's own concern).
func (m *memRepo) UpsertShare(_ context.Context, row *sharesvc.Row) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *row
	cp.ID = m.next
	m.next++
	m.rows[cp.ID] = cp
	row.ID = cp.ID
	return true, nil
}

// List implements sharesvc.Repository: filters, then orders created_at DESC, id
// DESC, then offset/limit; it also returns the total matching count.
func (m *memRepo) List(_ context.Context, q sharesvc.ListQuery) ([]sharesvc.Row, int, error) {
	m.mu.Lock()
	m.listCalls++
	m.mu.Unlock()

	m.mu.RLock()
	defer m.mu.RUnlock()

	var matched []sharesvc.Row
	for _, r := range m.rows {
		if !matchList(r, q) {
			continue
		}
		matched = append(matched, r)
	}
	total := len(matched)

	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].CreatedAt != matched[j].CreatedAt {
			return matched[i].CreatedAt > matched[j].CreatedAt
		}
		return matched[i].ID > matched[j].ID
	})

	offset := (q.Page - 1) * q.PerPage
	if offset >= len(matched) {
		return nil, total, nil
	}
	end := offset + q.PerPage
	if end > len(matched) {
		end = len(matched)
	}
	return matched[offset:end], total, nil
}

func matchList(r sharesvc.Row, q sharesvc.ListQuery) bool {
	if q.MID != nil && r.MID != *q.MID {
		return false
	}
	if q.RID != nil && r.RID != *q.RID {
		return false
	}
	if q.UserID != nil && r.UserID != *q.UserID {
		return false
	}
	if q.Platform != nil && *q.Platform != "" && r.Platform != *q.Platform {
		return false
	}
	return true
}

// DeleteByIDs implements sharesvc.Repository: physical delete by ids.
func (m *memRepo) DeleteByIDs(_ context.Context, ids []int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deleteByIDsCalls++

	n := 0
	for _, id := range ids {
		if _, ok := m.rows[id]; ok {
			delete(m.rows, id)
			n++
		}
	}
	return n, nil
}

// DeleteByFilters implements sharesvc.Repository: physical delete with the
// id>0 guard semantics (empty filters clear the whole table).
func (m *memRepo) DeleteByFilters(_ context.Context, f sharesvc.DeleteFilters) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deleteByFiltersCalls++

	n := 0
	for id, r := range m.rows {
		if id <= 0 {
			continue
		}
		if f.MID != nil && r.MID != *f.MID {
			continue
		}
		if f.RID != nil && r.RID != *f.RID {
			continue
		}
		if f.UserID != nil && r.UserID != *f.UserID {
			continue
		}
		if f.Platform != nil && *f.Platform != "" && r.Platform != *f.Platform {
			continue
		}
		delete(m.rows, id)
		n++
	}
	return n, nil
}

// Snapshot returns every stored row in ascending id order (test helper).
func (m *memRepo) Snapshot() []sharesvc.Row {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]sharesvc.Row, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

var (
	readSet   = permissions.NewSet(shareListAction)
	deleteSet = permissions.NewSet(shareDeleteAction)
)

func newAPI(store *memRepo, actor ActorResolver) *Api {
	svc := sharesvc.New(store, nil)
	return NewApi(svc, actor)
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitShareLogRouter(r.Group("/admin"), api)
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

// seed inserts n distinct rows and returns their ids in insertion order.
func seed(t *testing.T, store *memRepo, n int) []int64 {
	t.Helper()
	ids := make([]int64, 0, n)
	for i := 0; i < n; i++ {
		r := &sharesvc.Row{
			UserID:    int64(i + 1),
			MID:       1,
			RID:       int32(i + 1),
			Platform:  "weixin",
			IP:        "10.0.0.1",
			ShareDate: "2026-12-17",
			CreatedAt: "2026-12-17 10:00:00",
		}
		if _, err := store.UpsertShare(context.Background(), r); err != nil {
			t.Fatalf("seed: %v", err)
		}
		ids = append(ids, r.ID)
	}
	return ids
}

func itemsOf(env envelope) []any {
	if env.Data == nil {
		return nil
	}
	items, _ := env.Data["items"].([]any)
	return items
}

func paginationOf(env envelope) map[string]any {
	if env.Data == nil {
		return nil
	}
	p, _ := env.Data["pagination"].(map[string]any)
	return p
}

// --- V32938: GET /admin/share-logs ---

func TestListRequiresShareRead(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 2)
	api := newAPI(store, fakeActor{id: 1, set: deleteSet}) // share.delete only
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/share-logs", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.touches() != 0 {
		t.Fatalf("denied list reached the store (%d calls)", store.touches())
	}
}

func TestListEmptySetDenies(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 2)
	api := newAPI(store, fakeActor{id: 1, set: permissions.NewSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/share-logs", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.touches() != 0 {
		t.Fatalf("empty set must not reach the store")
	}
}

func TestListDefaultDenyWithoutActor(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 2)
	api := newAPI(store, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/share-logs", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.touches() != 0 {
		t.Fatalf("nil actor must read nothing")
	}
}

func TestListPaginated(t *testing.T) {
	store := newMemRepo()
	// Three rows, distinct created_at to pin ordering.
	for _, r := range []*sharesvc.Row{
		{UserID: 1, MID: 1, RID: 10, Platform: "weixin", IP: "a", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"},
		{UserID: 2, MID: 1, RID: 20, Platform: "qq", IP: "b", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 12:00:00"},
		{UserID: 3, MID: 2, RID: 30, Platform: "weixin", IP: "c", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 11:00:00"},
	} {
		if _, err := store.UpsertShare(context.Background(), r); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	api := newAPI(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/share-logs", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	items := itemsOf(env)
	if len(items) != 3 {
		t.Fatalf("items = %#v, want 3 rows newest-first", items)
	}
	// created_at desc: 12:00 (rid 20), 11:00 (rid 30), 10:00 (rid 10).
	first := items[0].(map[string]any)
	if first["rid"] != float64(20) || first["platform"] != "qq" {
		t.Fatalf("items[0] = %#v, want rid 20 platform qq", first)
	}
	if first["share_date"] != "2026-12-17" || first["id"] != float64(2) {
		t.Fatalf("items[0] = %#v, want id 2 share_date 2026-12-17", first)
	}
	pag := paginationOf(env)
	if pag["page"] != float64(1) || pag["per_page"] != float64(20) || pag["total"] != float64(3) || pag["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v, want page 1 per_page 20 total 3 total_pages 1", pag)
	}
}

func TestListFiltersAndPagination(t *testing.T) {
	store := newMemRepo()
	for _, r := range []*sharesvc.Row{
		{UserID: 1, MID: 1, RID: 10, Platform: "weixin", IP: "a", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"},
		{UserID: 2, MID: 1, RID: 20, Platform: "qq", IP: "b", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 12:00:00"},
		{UserID: 3, MID: 2, RID: 10, Platform: "weixin", IP: "c", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 11:00:00"},
	} {
		if _, err := store.UpsertShare(context.Background(), r); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	api := newAPI(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	// mid=1 → 2 rows.
	w, env := do(t, r, http.MethodGet, "/admin/share-logs?mid=1", "")
	if w.Code != http.StatusOK || paginationOf(env)["total"] != float64(2) {
		t.Fatalf("mid=1: got %d %#v, want total 2", w.Code, env)
	}

	// platform=weixin → 2 rows (rid 10 mid 1 and rid 10 mid 2).
	w, env = do(t, r, http.MethodGet, "/admin/share-logs?platform=weixin", "")
	if w.Code != http.StatusOK || paginationOf(env)["total"] != float64(2) {
		t.Fatalf("platform=weixin: got %d %#v, want total 2", w.Code, env)
	}

	// user_id=2 → 1 row.
	w, env = do(t, r, http.MethodGet, "/admin/share-logs?user_id=2", "")
	if w.Code != http.StatusOK || paginationOf(env)["total"] != float64(1) {
		t.Fatalf("user_id=2: got %d %#v, want total 1", w.Code, env)
	}
	if it := itemsOf(env); len(it) != 1 || it[0].(map[string]any)["rid"] != float64(20) {
		t.Fatalf("user_id=2 items = %#v, want single rid 20 row", itemsOf(env))
	}

	// per_page=1 page=2 → the second-newest row (rid 10, user 3, mid 2).
	w, env = do(t, r, http.MethodGet, "/admin/share-logs?per_page=1&page=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("pagination: got %d", w.Code)
	}
	it := itemsOf(env)
	if len(it) != 1 || it[0].(map[string]any)["rid"] != float64(10) || it[0].(map[string]any)["mid"] != float64(2) {
		t.Fatalf("page 2 items = %#v, want single rid 10 mid 2 row", it)
	}
	if pag := paginationOf(env); pag["total"] != float64(3) || pag["total_pages"] != float64(3) {
		t.Fatalf("page 2 pagination = %#v, want total 3 total_pages 3", pag)
	}
}

func TestListRejectsUnknownQueryKey(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 2)
	api := newAPI(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/share-logs?foo=bar", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("expected 422 validation_failed, got %d %#v", w.Code, env)
	}
	if store.touches() != 0 {
		t.Fatalf("unknown query key must not reach the store (%d calls)", store.touches())
	}
}

func TestListRejectsBadPaginationAndFilters(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 2)
	api := newAPI(store, fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	for _, q := range []string{
		"?page=0",
		"?page=-1",
		"?page=abc",
		"?page=1000000001",
		"?per_page=0",
		"?per_page=101",
		"?per_page=abc",
		"?mid=0",
		"?mid=99",
		"?mid=abc",
		"?rid=0",
		"?rid=-1",
		"?rid=abc",
		"?rid=2147483648",
		"?user_id=0",
		"?user_id=-1",
		"?user_id=abc",
		"?platform=" + strings.Repeat("p", 31),
	} {
		w, env := do(t, r, http.MethodGet, "/admin/share-logs"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("query %q: expected 422 validation_failed, got %d %#v", q, w.Code, env)
		}
	}
	if store.touches() != 0 {
		t.Fatalf("invalid query must not reach the store (%d calls)", store.touches())
	}
}

// --- V32997: DELETE /admin/share-logs ---

func TestDestroyRequiresShareDelete(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 2)
	api := newAPI(store, fakeActor{id: 1, set: readSet}) // share.read only
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/share-logs", `{"all":true}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.touches() != 0 {
		t.Fatalf("denied delete reached the store (%d calls)", store.touches())
	}
}

func TestDestroyEmptySetDenies(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 2)
	api := newAPI(store, fakeActor{id: 1, set: permissions.NewSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/share-logs", `{"all":true}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.touches() != 0 {
		t.Fatalf("empty set must not reach the store")
	}
}

func TestDestroyUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 2)
	api := newAPI(store, fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/share-logs", `{"all":true}`)
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("expected 401 unauthorized, got %d %#v", w.Code, env)
	}
	if store.touches() != 0 {
		t.Fatalf("unauthorized delete reached the store")
	}
}

func TestDestroyByIDs(t *testing.T) {
	store := newMemRepo()
	ids := seed(t, store, 3)
	api := newAPI(store, fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/share-logs", `{"ids":[`+idsStr(ids[0], ids[1])+`]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["deleted"] != float64(2) {
		t.Fatalf("deleted = %#v, want 2", env.Data["deleted"])
	}
	got := store.Snapshot()
	if len(got) != 1 || got[0].ID != ids[2] {
		t.Fatalf("rows after delete = %+v, want only id %d", got, ids[2])
	}
}

func TestDestroyByIDsIdempotent(t *testing.T) {
	store := newMemRepo()
	ids := seed(t, store, 3)
	api := newAPI(store, fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	body := `{"ids":[` + idsStr(ids[0], ids[1]) + `]}`
	w, env := do(t, r, http.MethodDelete, "/admin/share-logs", body)
	if w.Code != http.StatusOK || env.Data["deleted"] != float64(2) {
		t.Fatalf("first delete: got %d %#v, want deleted 2", w.Code, env)
	}
	// Re-run the same delete: already-deleted rows are absent → deleted=0, no error.
	w, env = do(t, r, http.MethodDelete, "/admin/share-logs", body)
	if w.Code != http.StatusOK || env.Data["deleted"] != float64(0) {
		t.Fatalf("second delete: got %d %#v, want deleted 0 (idempotent)", w.Code, env)
	}
	if got := store.Snapshot(); len(got) != 1 || got[0].ID != ids[2] {
		t.Fatalf("rows after idempotent delete = %+v, want only id %d", got, ids[2])
	}
}

func TestDestroyByIDsDedup(t *testing.T) {
	store := newMemRepo()
	ids := seed(t, store, 3)
	api := newAPI(store, fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	// Duplicate ids collapse: [0,0,1] deletes exactly 2 rows.
	body := `{"ids":[` + idsStr(ids[0], ids[0], ids[1]) + `]}`
	w, env := do(t, r, http.MethodDelete, "/admin/share-logs", body)
	if w.Code != http.StatusOK || env.Data["deleted"] != float64(2) {
		t.Fatalf("dedup delete: got %d %#v, want deleted 2", w.Code, env)
	}
	if got := store.Snapshot(); len(got) != 1 || got[0].ID != ids[2] {
		t.Fatalf("rows after dedup delete = %+v, want only id %d", got, ids[2])
	}
}

func TestDestroyAll(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 3)
	api := newAPI(store, fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/share-logs", `{"all":true}`)
	if w.Code != http.StatusOK || env.Data["deleted"] != float64(3) {
		t.Fatalf("delete all: got %d %#v, want deleted 3", w.Code, env)
	}
	if got := store.Snapshot(); len(got) != 0 {
		t.Fatalf("rows after all = %+v, want 0", got)
	}
}

func TestDestroyAllWithFilter(t *testing.T) {
	store := newMemRepo()
	for _, r := range []*sharesvc.Row{
		{UserID: 1, MID: 1, RID: 10, Platform: "weixin", IP: "a", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"},
		{UserID: 2, MID: 1, RID: 20, Platform: "qq", IP: "b", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 11:00:00"},
		{UserID: 3, MID: 2, RID: 30, Platform: "weixin", IP: "c", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 12:00:00"},
	} {
		if _, err := store.UpsertShare(context.Background(), r); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	api := newAPI(store, fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/share-logs", `{"all":true,"mid":1}`)
	if w.Code != http.StatusOK || env.Data["deleted"] != float64(2) {
		t.Fatalf("delete all mid=1: got %d %#v, want deleted 2", w.Code, env)
	}
	got := store.Snapshot()
	if len(got) != 1 || got[0].MID != 2 {
		t.Fatalf("rows after filtered all = %+v, want only the mid=2 row", got)
	}
}

func TestDestroyInvalidBody(t *testing.T) {
	store := newMemRepo()
	seed(t, store, 2)
	api := newAPI(store, fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	cases := map[string]string{
		"empty object":     `{}`,
		"both ids and all": `{"ids":[1],"all":true}`,
		"all false":        `{"all":false}`,
		"all zero":         `{"all":0}`,
		"all null":         `{"all":null}`,
		"all string":       `{"all":"true"}`,
		"ids empty":        `{"ids":[]}`,
		"ids null":         `{"ids":null}`,
		"ids not array":    `{"ids":1}`,
		"ids zero":         `{"ids":[0]}`,
		"ids negative":     `{"ids":[-1]}`,
		"ids string":       `{"ids":["1"]}`,
		"ids float":        `{"ids":[1.5]}`,
		"unknown key":      `{"ids":[1],"x":2}`,
		"all unknown key":  `{"all":true,"x":2}`,
		"all bad mid":      `{"all":true,"mid":99}`,
		"all bad rid":      `{"all":true,"rid":0}`,
		"all bad user_id":  `{"all":true,"user_id":"x"}`,
		"all bad platform": `{"all":true,"platform":` + jsonQuote(strings.Repeat("p", 31)) + `}`,
		"not json":         `{`,
		"json array":       `[1,2]`,
	}
	for name, body := range cases {
		w, env := do(t, r, http.MethodDelete, "/admin/share-logs", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("case %q: expected 422 validation_failed, got %d %#v", name, w.Code, env)
		}
	}
	if store.touches() != 0 {
		t.Fatalf("invalid body must not reach the store (%d calls)", store.touches())
	}
}

// idsStr renders the given ids as a JSON array string.
func idsStr(ids ...int64) string {
	var b strings.Builder
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(id, 10))
	}
	return b.String()
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
