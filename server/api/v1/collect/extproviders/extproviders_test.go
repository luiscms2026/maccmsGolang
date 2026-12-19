package extproviders

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/extprovider"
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

// countingService wraps an ExtProviderService and counts every call, proving
// whether a handler reached the store-backed service.
type countingService struct {
	inner ExtProviderService
	mu    sync.Mutex
	calls int
}

func (s *countingService) List(ctx context.Context, page, perPage int) (*extprovider.Page, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.List(ctx, page, perPage)
}

func (s *countingService) Detail(ctx context.Context, id int64) (*extprovider.Item, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Detail(ctx, id)
}

func (s *countingService) Create(ctx context.Context, w extprovider.Write) (*extprovider.Item, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Create(ctx, w)
}

func (s *countingService) Update(ctx context.Context, id int64, w extprovider.Write) (*extprovider.Item, error) {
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

// fixture is a real MemoryStore-backed extprovider.Service plus the store so
// tests can assert on persisted plaintext appkey and row counts.
type fixture struct {
	svc   *extprovider.Service
	store *extprovider.MemoryStore
}

func newFixture() *fixture {
	store := extprovider.NewMemoryStore()
	return &fixture{svc: extprovider.New(store), store: store}
}

func newRouter(api *ExtProvidersApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitExtProvidersRouter(r.Group("/admin"), api)
	return r
}

func wildcard() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func readSet() *permissions.Set   { return permissions.NewSet(extActionList, extActionDetail) }
func createSet() *permissions.Set { return permissions.NewSet(extActionCreate) }
func updateSet() *permissions.Set { return permissions.NewSet(extActionUpdate) }
func deleteSet() *permissions.Set { return permissions.NewSet(extActionDelete) }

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

func strp(s string) *string { return &s }
func intp(i int) *int       { return &i }

// validProviderBody is a minimal valid create body (code + name + api type +
// conf with url and mid=1 vod). It is also the seed code, so permission-matrix
// create cases that must actually persist use matrixCreateBody (a distinct
// code) to avoid the uk_code duplicate.
const validProviderBody = `{"code":"maccms-1","name":"测试源","type":"api","conf":{"url":"http://api.example.com/api.php/provide/vod/","mid":1}}`

// matrixCreateBody is a valid create body with a code distinct from the seeded
// "maccms-1" row, so a create case in the permission matrix can persist a row
// instead of tripping the uk_code unique key.
const matrixCreateBody = `{"code":"maccms-2","name":"测试源","type":"api","conf":{"url":"http://api.example.com/api.php/provide/vod/","mid":1}}`

// seedProvider creates a synthetic ext_provider row id=1 through the real
// service and returns its stored appkey.
func seedProvider(t *testing.T, f *fixture) {
	t.Helper()
	if _, err := f.svc.Create(context.Background(), extprovider.Write{
		Code: strp("maccms-1"),
		Name: strp("测试源"),
		Type: strp(extprovider.TypeAPI),
		Conf: &extprovider.ConfWrite{
			URL: strp("http://api.example.com/api.php/provide/vod/"),
			Mid: intp(1),
		},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

// storeTotal returns the number of rows currently held by the store.
func storeTotal(t *testing.T, f *fixture) int64 {
	t.Helper()
	_, total, err := f.store.List(context.Background(), 1, 20)
	if err != nil {
		t.Fatalf("store.List: %v", err)
	}
	return total
}

// TestD10 is the D10 domain entry for the external data-source provider HTTP
// slice. It runs the acceptance slices this package owns: the five CRUD
// endpoints (V28603/V28644/V28710/V28738/V28777), the coarse permission-point
// matrix, the 权限拒绝不查库 property, appkey desensitization and
// placeholder-write-is-unchanged, the type=scrape/federation 422 + zero-write
// property, and the whitelist/strict-integer/conf-object validation.
func TestD10(t *testing.T) {
	t.Run("V28603_list", testV28603List)
	t.Run("V28644_create", testV28644Create)
	t.Run("V28710_detail", testV28710Detail)
	t.Run("V28738_update", testV28738Update)
	t.Run("V28777_delete", testV28777Delete)
	t.Run("permission", func(t *testing.T) {
		t.Run("denied_does_not_query_store", testPermissionDeniedNoQuery)
		t.Run("point_matrix", testPermissionMatrix)
	})
	t.Run("appkey", func(t *testing.T) {
		t.Run("masked_on_read", testAppKeyMaskedOnRead)
		t.Run("placeholder_write_is_unchanged", testAppKeyPlaceholderNonOverwrite)
	})
	t.Run("type_unsupported", testTypeUnsupported)
	t.Run("validation", testValidation)
}

// testV28603List verifies GET /admin/ext-providers: id-asc paginated list with
// the appkey masked, page/per_page bounds enforced, and read-point required.
func testV28603List(t *testing.T) {
	f := newFixture()
	api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	for i := 0; i < 3; i++ {
		code := "src-" + string(rune('A'+i))
		if _, err := f.svc.Create(context.Background(), extprovider.Write{
			Code: strp(code),
			Name: strp("数据源" + string(rune('A'+i))),
			Type: strp(extprovider.TypeAPI),
			Conf: &extprovider.ConfWrite{
				URL: strp("http://api.example.com/api.php/provide/vod/"),
				Mid: intp(1),
			},
		}); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	w, env := doRequest(t, r, http.MethodGet, "/admin/ext-providers", "")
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
	if got := pag["per_page"]; got != float64(20) {
		t.Fatalf("list: pagination.per_page = %v, want 20", got)
	}

	// id asc: the first item must be the first-created row (id=1).
	first := items[0].(map[string]any)
	if first["id"] != float64(1) {
		t.Fatalf("list: first item id = %v, want 1 (id asc)", first["id"])
	}

	// page/per_page bounds.
	if w, _ := doRequest(t, r, http.MethodGet, "/admin/ext-providers?page=0", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("page=0: status = %d, want 422", w.Code)
	}
	if w, _ := doRequest(t, r, http.MethodGet, "/admin/ext-providers?per_page=101", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("per_page=101: status = %d, want 422", w.Code)
	}
	if w, _ := doRequest(t, r, http.MethodGet, "/admin/ext-providers?page=1000000001", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("page=1e9+1: status = %d, want 422", w.Code)
	}

	// Without the read point the list is refused.
	noRead := NewExtProvidersApi(f.svc, staticActor{id: 1, set: createSet()})
	rr := newRouter(noRead)
	if w, env := doRequest(t, rr, http.MethodGet, "/admin/ext-providers", ""); w.Code != http.StatusForbidden || dataString(env, "error") != "forbidden" {
		t.Fatalf("list without read: status=%d error=%q, want 403 forbidden", w.Code, dataString(env, "error"))
	}
}

// testV28644Create verifies POST /admin/ext-providers: success persists the row
// and returns the masked appkey; invalid mid/type/url/code map to 422.
func testV28644Create(t *testing.T) {
	f := newFixture()
	api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: createSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPost, "/admin/ext-providers",
		`{"code":"maccms-1","name":"测试源","type":"api","conf":{"url":"http://api.example.com/api.php/provide/vod/","mid":1,"appkey":"secret-abc"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "code") != "maccms-1" {
		t.Fatalf("create: code = %q, want maccms-1", dataString(env, "code"))
	}
	conf, _ := env.Data["conf"].(map[string]any)
	if conf["appkey"] != extprovider.SecretMask {
		t.Fatalf("create: conf.appkey = %v, want SecretMask", conf["appkey"])
	}
	if conf["mid"] != float64(1) {
		t.Fatalf("create: conf.mid = %v, want 1", conf["mid"])
	}

	// The store holds the plaintext key, never the mask.
	row, err := f.store.Find(context.Background(), 1)
	if err != nil {
		t.Fatalf("Find after create: %v", err)
	}
	if row.Conf.AppKey != "secret-abc" {
		t.Fatalf("stored conf.appkey = %q, want secret-abc", row.Conf.AppKey)
	}

	// Invalid mid → 422 validation_failed.
	w, env = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":5}}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("invalid mid: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}

	// Invalid url (not absolute http(s)) → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":{"url":"relative/path","mid":1}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid url: status = %d, want 422", w.Code)
	}

	// Invalid code (bad chars) → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"bad code!","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":1}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid code: status = %d, want 422", w.Code)
	}
}

// testV28710Detail verifies GET /admin/ext-providers/:id: masked detail, 404 on
// a missing row, and read-point required.
func testV28710Detail(t *testing.T) {
	f := newFixture()
	seedProvider(t, f)
	api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodGet, "/admin/ext-providers/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "code") != "maccms-1" {
		t.Fatalf("detail: code = %q, want maccms-1", dataString(env, "code"))
	}
	conf, _ := env.Data["conf"].(map[string]any)
	if conf["appkey"] == "secret-abc" {
		t.Fatal("detail leaked the plaintext appkey")
	}

	w, env = doRequest(t, r, http.MethodGet, "/admin/ext-providers/999", "")
	if w.Code != http.StatusNotFound || dataString(env, "error") != "not_found" {
		t.Fatalf("missing row: status=%d error=%q, want 404 not_found", w.Code, dataString(env, "error"))
	}
}

// testV28738Update verifies PUT /admin/ext-providers/:id: partial update, 404
// on a missing row, and 422 on invalid fields.
func testV28738Update(t *testing.T) {
	f := newFixture()
	seedProvider(t, f)
	api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: updateSet()})
	r := newRouter(api)

	// Partial update: only name changes; code/conf stay.
	w, env := doRequest(t, r, http.MethodPut, "/admin/ext-providers/1", `{"name":"改名"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "name") != "改名" {
		t.Fatalf("update: name = %q, want 改名", dataString(env, "name"))
	}
	if dataString(env, "code") != "maccms-1" {
		t.Fatalf("update: code = %q, want unchanged maccms-1", dataString(env, "code"))
	}

	// Code is immutable: a different code → 422.
	w, env = doRequest(t, r, http.MethodPut, "/admin/ext-providers/1", `{"code":"other"}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("code immutable: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}

	// Missing row → 404.
	w, _ = doRequest(t, r, http.MethodPut, "/admin/ext-providers/999", `{"name":"x"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing row update: status = %d, want 404", w.Code)
	}
}

// testV28777Delete verifies DELETE /admin/ext-providers/:id: hard delete, 404
// on a missing row, and delete-point required.
func testV28777Delete(t *testing.T) {
	f := newFixture()
	seedProvider(t, f)
	api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodDelete, "/admin/ext-providers/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if _, ok := env.Data["error"]; ok {
		t.Fatalf("delete: unexpected error key: %#v", env.Data)
	}
	if got := storeTotal(t, f); got != 0 {
		t.Fatalf("post-delete store total = %d, want 0", got)
	}

	// Delete a missing row → 404.
	w, _ = doRequest(t, r, http.MethodDelete, "/admin/ext-providers/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing row delete: status = %d, want 404", w.Code)
	}
}

// testTypeUnsupported proves the v11 取舍 11: a scrape/federation type is 422
// ext_provider_type_unsupported and nothing is persisted (Store 零写入).
func testTypeUnsupported(t *testing.T) {
	f := newFixture()
	api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: createSet()})
	r := newRouter(api)

	for _, typ := range []string{"scrape", "federation"} {
		body := `{"code":"x-` + typ + `","name":"x","type":"` + typ + `","conf":{"url":"http://api.example.com/x","mid":1}}`
		w, env := doRequest(t, r, http.MethodPost, "/admin/ext-providers", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("type=%s: status = %d, want 422 (body %s)", typ, w.Code, w.Body.String())
		}
		if dataString(env, "error") != "ext_provider_type_unsupported" {
			t.Fatalf("type=%s: error = %q, want ext_provider_type_unsupported", typ, dataString(env, "error"))
		}
	}
	if got := storeTotal(t, f); got != 0 {
		t.Fatalf("type=scrape/federation wrote %d rows; want 0 (Store 零写入)", got)
	}

	// A duplicate code (already created via a valid api create) → 422
	// validation_failed (service maps uk_code conflict back).
	w, _ := doRequest(t, r, http.MethodPost, "/admin/ext-providers", validProviderBody)
	if w.Code != http.StatusOK {
		t.Fatalf("prime create: status = %d, want 200", w.Code)
	}
	w, env := doRequest(t, r, http.MethodPost, "/admin/ext-providers", validProviderBody)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("duplicate code: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}
	if got := storeTotal(t, f); got != 1 {
		t.Fatalf("duplicate code wrote %d rows; want 1", got)
	}
}

// testPermissionDeniedNoQuery proves 权限拒绝不查库: an actor holding only an
// unrelated point is refused 403 on every ext-providers route and the
// store-backed service is never invoked.
func testPermissionDeniedNoQuery(t *testing.T) {
	f := newFixture()
	counting := &countingService{inner: f.svc}
	api := NewExtProvidersApi(counting, staticActor{id: 1, set: permissions.NewSet(permissions.Action{Path: "/admin/admins", Method: http.MethodGet})})
	r := newRouter(api)

	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/ext-providers", ""},
		{http.MethodPost, "/admin/ext-providers", validProviderBody},
		{http.MethodGet, "/admin/ext-providers/1", ""},
		{http.MethodPut, "/admin/ext-providers/1", `{"name":"x"}`},
		{http.MethodDelete, "/admin/ext-providers/1", ""},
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
		{"read_lists", readSet(), http.MethodGet, "/admin/ext-providers", "", http.StatusOK},
		{"read_detail", readSet(), http.MethodGet, "/admin/ext-providers/1", "", http.StatusOK},
		{"read_cannot_create", readSet(), http.MethodPost, "/admin/ext-providers", validProviderBody, http.StatusForbidden},
		{"read_cannot_delete", readSet(), http.MethodDelete, "/admin/ext-providers/1", "", http.StatusForbidden},

		{"create_posts", createSet(), http.MethodPost, "/admin/ext-providers", matrixCreateBody, http.StatusOK},
		{"create_cannot_read", createSet(), http.MethodGet, "/admin/ext-providers", "", http.StatusForbidden},
		{"create_cannot_update", createSet(), http.MethodPut, "/admin/ext-providers/1", `{"name":"y"}`, http.StatusForbidden},

		{"update_puts", updateSet(), http.MethodPut, "/admin/ext-providers/1", `{"name":"y"}`, http.StatusOK},
		{"update_cannot_create", updateSet(), http.MethodPost, "/admin/ext-providers", validProviderBody, http.StatusForbidden},
		{"update_cannot_delete", updateSet(), http.MethodDelete, "/admin/ext-providers/1", "", http.StatusForbidden},

		{"delete_deletes", deleteSet(), http.MethodDelete, "/admin/ext-providers/1", "", http.StatusOK},
		{"delete_cannot_read", deleteSet(), http.MethodGet, "/admin/ext-providers", "", http.StatusForbidden},

		{"wildcard_reads", wildcard(), http.MethodGet, "/admin/ext-providers", "", http.StatusOK},
		{"wildcard_creates", wildcard(), http.MethodPost, "/admin/ext-providers", matrixCreateBody, http.StatusOK},
		{"wildcard_deletes", wildcard(), http.MethodDelete, "/admin/ext-providers/1", "", http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			seedProvider(t, f)
			api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: tc.set})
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
	api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	w, _ := doRequest(t, r, http.MethodPost, "/admin/ext-providers",
		`{"code":"maccms-1","name":"测试源","type":"api","conf":{"url":"http://api.example.com/x","mid":1,"appkey":"supersecret"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/admin/ext-providers", ""},
		{http.MethodGet, "/admin/ext-providers/1", ""},
		{http.MethodPut, "/admin/ext-providers/1", `{"name":"renamed"}`},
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
	api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	w, _ := doRequest(t, r, http.MethodPost, "/admin/ext-providers",
		`{"code":"maccms-1","name":"测试源","type":"api","conf":{"url":"http://api.example.com/x","mid":1,"appkey":"secret-abc"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200", w.Code)
	}

	// Resubmit the mask (the admin form round-trips it back).
	w, env := doRequest(t, r, http.MethodPut, "/admin/ext-providers/1",
		`{"conf":{"url":"http://api.example.com/x","mid":1,"appkey":"********"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update with mask: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	conf, _ := env.Data["conf"].(map[string]any)
	if conf["appkey"] != extprovider.SecretMask {
		t.Fatalf("update with mask: conf.appkey = %v, want SecretMask", conf["appkey"])
	}

	row, err := f.store.Find(context.Background(), 1)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if row.Conf.AppKey != "secret-abc" {
		t.Fatalf("mask write-back overwrote the stored key: got %q, want secret-abc", row.Conf.AppKey)
	}
}

// testValidation verifies the v11 whitelist-key, strict-integer, null, conf-
// object and id strictness: unknown keys (top-level and conf), explicit nulls,
// floats, negatives, a non-object conf, and bad ids all map to 422
// validation_failed.
func testValidation(t *testing.T) {
	f := newFixture()
	api := NewExtProvidersApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	// Unknown top-level key → 422.
	w, env := doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":1},"evil":true}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("unknown create key: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}

	// Unknown conf key → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":1,"evil":1}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown conf key: status = %d, want 422", w.Code)
	}

	// Explicit JSON null for a present key → 422 (top-level and conf).
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":1},"enabled":null}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create enabled=null: status = %d, want 422", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":null}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create conf.mid=null: status = %d, want 422", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodPut, "/admin/ext-providers/1", `{"name":null}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("update name=null: status = %d, want 422", w.Code)
	}

	// Float / negative / leading-zero / exponent strings → 422.
	for _, body := range []string{
		`{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":1},"enabled":1.5}`,
		`{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":-1}}`,
		`{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":"01"}}`,
		`{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":1,"collect_type":"1e3"}}`,
	} {
		w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s: status = %d, want 422", body, w.Code)
		}
	}

	// A non-object conf (JSON array / list) → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":[1,2]}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("conf list: status = %d, want 422", w.Code)
	}

	// Digit-only string int is accepted (strictUint, v11 ctype_digit form).
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x","mid":"1"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("digit-string ints: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	// Bad id → 422.
	w, _ = doRequest(t, r, http.MethodGet, "/admin/ext-providers/not-a-number", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad id: status = %d, want 422", w.Code)
	}

	// Empty create body (missing required fields) → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty create: status = %d, want 422", w.Code)
	}

	// conf missing url → 422; conf missing mid → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":{"mid":1}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("conf missing url: status = %d, want 422", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodPost, "/admin/ext-providers", `{"code":"x","name":"x","type":"api","conf":{"url":"http://a.example.com/x"}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("conf missing mid: status = %d, want 422", w.Code)
	}
}
