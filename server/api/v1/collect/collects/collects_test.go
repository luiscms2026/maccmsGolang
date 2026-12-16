package collects

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	"github.com/gin-gonic/gin"
)

// staticActor is a synthetic ActorResolver returning a fixed permission set.
type staticActor struct {
	id  uint
	set *permissions.Set
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, nil
}

// countingService wraps a CollectService and counts every call, proving whether
// a handler reached the store-backed service.
type countingService struct {
	inner CollectService
	mu    sync.Mutex
	calls int
}

func (s *countingService) List(ctx context.Context, page, perPage int) (*collectcfg.Page, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.List(ctx, page, perPage)
}

func (s *countingService) Detail(ctx context.Context, id int64) (*collectcfg.Item, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Detail(ctx, id)
}

func (s *countingService) Create(ctx context.Context, w collectcfg.Write) (*collectcfg.Item, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Create(ctx, w)
}

func (s *countingService) Update(ctx context.Context, id int64, w collectcfg.Write) (*collectcfg.Item, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Update(ctx, id, w)
}

func (s *countingService) Delete(ctx context.Context, id int64) error {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Delete(ctx, id)
}

// fixture is a real MemoryStore-backed collectcfg.Service plus the store so
// tests can assert on persisted plaintext appkey.
type fixture struct {
	svc   *collectcfg.Service
	store *collectcfg.MemoryStore
}

func newFixture() *fixture {
	store := collectcfg.NewMemoryStore()
	return &fixture{svc: collectcfg.New(store, collectcfg.Options{}), store: store}
}

func newRouter(api *CollectApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCollectRouter(r.Group("/admin"), api)
	return r
}

func wildcard() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func readSet() *permissions.Set   { return permissions.NewSet(collectActionList, collectActionDetail) }
func createSet() *permissions.Set { return permissions.NewSet(collectActionCreate) }
func updateSet() *permissions.Set { return permissions.NewSet(collectActionUpdate) }
func deleteSet() *permissions.Set { return permissions.NewSet(collectActionDelete) }

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doRequest(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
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
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

func dataString(env envelope, key string) string {
	s, _ := env.Data[key].(string)
	return s
}

// validVodBody is a minimal valid create body for mid=1 (vod).
const validVodBody = `{"name":"测试源","url":"http://api.example.com/api.php/provide/vod/?ac=list","type":1,"mid":1}`

// seedVod creates a synthetic collect row id=1 through the real service and
// returns its stored appkey.
func seedVod(t *testing.T, f *fixture) {
	t.Helper()
	if _, err := f.svc.Create(context.Background(), collectcfg.Write{
		Name:   strp("测试源"),
		URL:    strp("http://api.example.com/api.php/provide/vod/?ac=list"),
		Type:   intp(collectcfg.TypeJSON),
		Mid:    intp(1),
		AppKey: strp("secret-abc"),
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func strp(s string) *string { return &s }
func intp(i int) *int       { return &i }

// TestD10 is the D10 domain entry for the resource-station configuration HTTP
// slice. It runs the acceptance slices this package owns: the five CRUD
// endpoints (V25906/V25947/V25996/V26024/V26065), the coarse permission-point
// matrix, the 权限拒绝不查库 property, appkey desensitization and
// placeholder-write-is-unchanged, and the strict-integer/whitelist validation.
func TestD10(t *testing.T) {
	t.Run("V25906_list", testV25906List)
	t.Run("V25947_create", testV25947Create)
	t.Run("V25996_detail", testV25996Detail)
	t.Run("V26024_update", testV26024Update)
	t.Run("V26065_delete", testV26065Delete)
	t.Run("permission", func(t *testing.T) {
		t.Run("denied_does_not_query_store", testPermissionDeniedNoQuery)
		t.Run("point_matrix", testPermissionMatrix)
	})
	t.Run("appkey", func(t *testing.T) {
		t.Run("masked_on_read", testAppKeyMaskedOnRead)
		t.Run("placeholder_write_is_unchanged", testAppKeyPlaceholderNonOverwrite)
	})
	t.Run("validation", testValidation)
}

// testV25906List verifies GET /admin/collects: newest-first paginated list with
// the appkey masked, page/per_page bounds enforced, and read-point required.
func testV25906List(t *testing.T) {
	f := newFixture()
	api := NewCollectApi(f.svc, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	for i := 0; i < 3; i++ {
		if _, err := f.svc.Create(context.Background(), collectcfg.Write{
			Name: strp("源" + string(rune('A'+i))),
			URL:  strp("http://api.example.com/api.php/provide/vod/?ac=list"),
			Type: intp(collectcfg.TypeJSON),
			Mid:  intp(1),
		}); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	w, env := doRequest(t, r, http.MethodGet, "/admin/collects", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("list: items = %#v, want 3", env.Data["items"])
	}
	pag, ok := env.Data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("list: pagination missing: %#v", env.Data)
	}
	if got := pag["total"]; got != float64(3) {
		t.Fatalf("list: pagination.total = %v, want 3", got)
	}
	if got := pag["page"]; got != float64(1) {
		t.Fatalf("list: pagination.page = %v, want 1", got)
	}

	// Newest first: the first item must be the last-created row (id=3).
	first := items[0].(map[string]any)
	if first["id"] != float64(3) {
		t.Fatalf("list: first item id = %v, want 3 (newest first)", first["id"])
	}

	// page/per_page bounds.
	if w, _ := doRequest(t, r, http.MethodGet, "/admin/collects?page=0", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("page=0: status = %d, want 422", w.Code)
	}
	if w, _ := doRequest(t, r, http.MethodGet, "/admin/collects?per_page=101", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("per_page=101: status = %d, want 422", w.Code)
	}
	if w, _ := doRequest(t, r, http.MethodGet, "/admin/collects?page=1000000001", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("page=1e9+1: status = %d, want 422", w.Code)
	}

	// Without the read point the list is refused.
	noRead := NewCollectApi(f.svc, staticActor{id: 1, set: createSet()})
	rr := newRouter(noRead)
	if w, env := doRequest(t, rr, http.MethodGet, "/admin/collects", ""); w.Code != http.StatusForbidden || dataString(env, "error") != "forbidden" {
		t.Fatalf("list without read: status=%d error=%q, want 403 forbidden", w.Code, dataString(env, "error"))
	}
}

// testV25947Create verifies POST /admin/collects: success persists the row and
// returns the masked appkey; invalid mid/type/url map to 422 validation_failed.
func testV25947Create(t *testing.T) {
	f := newFixture()
	api := NewCollectApi(f.svc, staticActor{id: 1, set: createSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"测试源","url":"http://api.example.com/api.php/provide/vod/?ac=list","type":1,"mid":1,"appkey":"secret-abc"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "appkey") != collectcfg.SecretMask {
		t.Fatalf("create: appkey = %q, want SecretMask", dataString(env, "appkey"))
	}
	if dataString(env, "name") != "测试源" {
		t.Fatalf("create: name = %q", dataString(env, "name"))
	}

	// The store holds the plaintext key, never the mask.
	row, err := f.store.Find(context.Background(), 1)
	if err != nil {
		t.Fatalf("Find after create: %v", err)
	}
	if row.AppKey != "secret-abc" {
		t.Fatalf("stored appkey = %q, want secret-abc", row.AppKey)
	}

	// Invalid mid → 422 passthrough.
	w, env = doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"x","url":"http://a.example.com/x","type":1,"mid":5}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("invalid mid: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}

	// Invalid type → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"x","url":"http://a.example.com/x","type":3,"mid":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid type: status = %d, want 422", w.Code)
	}

	// Invalid url (not absolute http(s)) → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"x","url":"relative/path","type":1,"mid":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid url: status = %d, want 422", w.Code)
	}

	// Invalid rule letter → 422 (service passthrough).
	w, _ = doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"x","url":"http://a.example.com/x","type":1,"mid":1,"inrule":["x"]}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid inrule: status = %d, want 422", w.Code)
	}
}

// testV25996Detail verifies GET /admin/collects/:id: masked detail, 404 on a
// missing row, and read-point required.
func testV25996Detail(t *testing.T) {
	f := newFixture()
	seedVod(t, f)
	api := NewCollectApi(f.svc, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodGet, "/admin/collects/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "appkey") != collectcfg.SecretMask {
		t.Fatalf("detail: appkey = %q, want SecretMask", dataString(env, "appkey"))
	}
	if dataString(env, "appkey") == "secret-abc" {
		t.Fatal("detail leaked the plaintext appkey")
	}

	w, env = doRequest(t, r, http.MethodGet, "/admin/collects/999", "")
	if w.Code != http.StatusNotFound || dataString(env, "error") != "not_found" {
		t.Fatalf("missing row: status=%d error=%q, want 404 not_found", w.Code, dataString(env, "error"))
	}
}

// testV26024Update verifies PUT /admin/collects/:id: partial update, 422 on
// invalid letters, 404 on a missing row.
func testV26024Update(t *testing.T) {
	f := newFixture()
	seedVod(t, f)
	api := NewCollectApi(f.svc, staticActor{id: 1, set: updateSet()})
	r := newRouter(api)

	// Partial update: only name changes; url stays.
	w, env := doRequest(t, r, http.MethodPut, "/admin/collects/1", `{"name":"改名"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "name") != "改名" {
		t.Fatalf("update: name = %q, want 改名", dataString(env, "name"))
	}
	if dataString(env, "url") != "http://api.example.com/api.php/provide/vod/?ac=list" {
		t.Fatalf("update: url = %q, want unchanged", dataString(env, "url"))
	}

	// Invalid rule letter → 422.
	w, env = doRequest(t, r, http.MethodPut, "/admin/collects/1", `{"inrule":["z"]}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("invalid inrule: status=%d error=%q, want 422", w.Code, dataString(env, "error"))
	}

	// Missing row → 404.
	w, _ = doRequest(t, r, http.MethodPut, "/admin/collects/999", `{"name":"x"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing row update: status = %d, want 404", w.Code)
	}
}

// testV26065Delete verifies DELETE /admin/collects/:id: hard delete, 404 on a
// missing row, and delete-point required.
func testV26065Delete(t *testing.T) {
	f := newFixture()
	seedVod(t, f)
	api := NewCollectApi(f.svc, staticActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodDelete, "/admin/collects/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if _, ok := env.Data["error"]; ok {
		t.Fatalf("delete: unexpected error key: %#v", env.Data)
	}

	// Follow-up detail is 404 (hard delete).
	w, _ = doRequest(t, r, http.MethodGet, "/admin/collects/1", "")
	if w.Code != http.StatusForbidden { // delete actor lacks read point; verify row gone separately
		t.Fatalf("post-delete detail with delete-only actor: status = %d, want 403", w.Code)
	}
	if _, err := f.store.Find(context.Background(), 1); !errorsIsNotFound(err) {
		t.Fatalf("post-delete store.Find: err = %v, want not found", err)
	}

	// Delete a missing row → 404.
	w, _ = doRequest(t, r, http.MethodDelete, "/admin/collects/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing row delete: status = %d, want 404", w.Code)
	}
}

func errorsIsNotFound(err error) bool {
	return err != nil && collectcfg.Code(err) == collectcfg.CodeNotFound
}

// testPermissionDeniedNoQuery proves 权限拒绝不查库: an actor holding only an
// unrelated point is refused 403 on every collect route and the store-backed
// service is never invoked.
func testPermissionDeniedNoQuery(t *testing.T) {
	f := newFixture()
	counting := &countingService{inner: f.svc}
	api := NewCollectApi(counting, staticActor{id: 1, set: permissions.NewSet(permissions.Action{Path: "/admin/admins", Method: http.MethodGet})})
	r := newRouter(api)

	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/collects", ""},
		{http.MethodPost, "/admin/collects", validVodBody},
		{http.MethodGet, "/admin/collects/1", ""},
		{http.MethodPut, "/admin/collects/1", `{"name":"x"}`},
		{http.MethodDelete, "/admin/collects/1", ""},
	}
	for _, tc := range cases {
		w, env := doRequest(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: status = %d, want 403 (body %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if dataString(env, "error") != "forbidden" {
			t.Fatalf("%s %s: error = %q, want forbidden", tc.method, tc.path, dataString(env, "error"))
		}
	}
	counting.mu.Lock()
	defer counting.mu.Unlock()
	if counting.calls != 0 {
		t.Fatalf("denied requests triggered %d service calls; want 0 (权限拒绝不查库)", counting.calls)
	}
}

// testPermissionMatrix pins the coarse point split: read grants only
// list/detail; create only POST; update only PUT; delete only DELETE; wildcard
// grants everything.
func testPermissionMatrix(t *testing.T) {
	cases := []struct {
		name   string
		set    *permissions.Set
		method string
		path   string
		body   string
		want   int
	}{
		{"read_lists", readSet(), http.MethodGet, "/admin/collects", "", http.StatusOK},
		{"read_detail", readSet(), http.MethodGet, "/admin/collects/1", "", http.StatusOK},
		{"read_cannot_create", readSet(), http.MethodPost, "/admin/collects", validVodBody, http.StatusForbidden},
		{"read_cannot_delete", readSet(), http.MethodDelete, "/admin/collects/1", "", http.StatusForbidden},

		{"create_posts", createSet(), http.MethodPost, "/admin/collects", validVodBody, http.StatusOK},
		{"create_cannot_read", createSet(), http.MethodGet, "/admin/collects", "", http.StatusForbidden},
		{"create_cannot_update", createSet(), http.MethodPut, "/admin/collects/1", `{"name":"y"}`, http.StatusForbidden},

		{"update_puts", updateSet(), http.MethodPut, "/admin/collects/1", `{"name":"y"}`, http.StatusOK},
		{"update_cannot_create", updateSet(), http.MethodPost, "/admin/collects", validVodBody, http.StatusForbidden},
		{"update_cannot_delete", updateSet(), http.MethodDelete, "/admin/collects/1", "", http.StatusForbidden},

		{"delete_deletes", deleteSet(), http.MethodDelete, "/admin/collects/1", "", http.StatusOK},
		{"delete_cannot_read", deleteSet(), http.MethodGet, "/admin/collects", "", http.StatusForbidden},

		{"wildcard_reads", wildcard(), http.MethodGet, "/admin/collects", "", http.StatusOK},
		{"wildcard_creates", wildcard(), http.MethodPost, "/admin/collects", validVodBody, http.StatusOK},
		{"wildcard_deletes", wildcard(), http.MethodDelete, "/admin/collects/1", "", http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			seedVod(t, f)
			api := NewCollectApi(f.svc, staticActor{id: 1, set: tc.set})
			r := newRouter(api)
			w, _ := doRequest(t, r, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s: status = %d, want %d (body %s)", tc.method, tc.path, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// testAppKeyMaskedOnRead proves every read path masks the appkey and never
// leaks the plaintext.
func testAppKeyMaskedOnRead(t *testing.T) {
	f := newFixture()
	api := NewCollectApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	// Create with a secret.
	w, _ := doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"测试源","url":"http://api.example.com/x","type":1,"mid":1,"appkey":"supersecret"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/admin/collects", ""},
		{http.MethodGet, "/admin/collects/1", ""},
		{http.MethodPut, "/admin/collects/1", `{"name":"renamed"}`},
	} {
		w, _ := doRequest(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: status = %d, want 200 (body %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "supersecret") {
			t.Fatalf("%s %s: response leaked the plaintext appkey", tc.method, tc.path)
		}
	}
}

// testAppKeyPlaceholderNonOverwrite proves the v11 appkey mask round-trip: a
// write carrying the fixed mask keeps the stored key untouched.
func testAppKeyPlaceholderNonOverwrite(t *testing.T) {
	f := newFixture()
	api := NewCollectApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	w, _ := doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"测试源","url":"http://api.example.com/x","type":1,"mid":1,"appkey":"secret-abc"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200", w.Code)
	}

	// Resubmit the mask (the admin form round-trips it back).
	w, env := doRequest(t, r, http.MethodPut, "/admin/collects/1", `{"appkey":"********"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update with mask: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "appkey") != collectcfg.SecretMask {
		t.Fatalf("update with mask: appkey = %q, want SecretMask", dataString(env, "appkey"))
	}

	row, err := f.store.Find(context.Background(), 1)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if row.AppKey != "secret-abc" {
		t.Fatalf("mask write-back overwrote the stored key: got %q, want secret-abc", row.AppKey)
	}
}

// testValidation verifies the v11 whitelist-key, strict-integer, null and id
// strictness: unknown keys, explicit nulls, floats, leading-zero digit strings
// and bad ids all map to 422 validation_failed; a digit-only string int is
// accepted (strictUint).
func testValidation(t *testing.T) {
	f := newFixture()
	api := NewCollectApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	// Unknown top-level key → 422.
	w, env := doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"x","url":"http://a.example.com/x","type":1,"mid":1,"evil":true}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("unknown create key: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}

	// Explicit JSON null for a present key → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"x","url":"http://a.example.com/x","type":1,"mid":1,"appkey":null}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create appkey=null: status = %d, want 422", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodPut, "/admin/collects/1", `{"name":null}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("update name=null: status = %d, want 422", w.Code)
	}

	// Float / negative / leading-zero / exponent strings → 422.
	for _, body := range []string{
		`{"name":"x","url":"http://a.example.com/x","type":1.5,"mid":1}`,
		`{"name":"x","url":"http://a.example.com/x","type":1,"mid":-1}`,
		`{"name":"x","url":"http://a.example.com/x","type":1,"mid":"01"}`,
		`{"name":"x","url":"http://a.example.com/x","type":"1e3","mid":1}`,
	} {
		w, _ = doRequest(t, r, http.MethodPost, "/admin/collects", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s: status = %d, want 422", body, w.Code)
		}
	}

	// Digit-only string int is accepted (strictUint, v11 ctype_digit form).
	w, _ = doRequest(t, r, http.MethodPost, "/admin/collects", `{"name":"x","url":"http://a.example.com/x","type":"1","mid":"1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("digit-string ints: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	// Bad id → 422.
	w, _ = doRequest(t, r, http.MethodGet, "/admin/collects/not-a-number", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad id: status = %d, want 422", w.Code)
	}

	// Empty create body (missing required fields) → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/collects", `{}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty create: status = %d, want 422", w.Code)
	}
}
