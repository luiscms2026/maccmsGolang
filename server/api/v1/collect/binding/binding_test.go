package binding

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	collectbinding "github.com/flipped-aurora/gin-vue-admin/server/service/collect/binding"
	collectsource "github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/synctypes"
	"github.com/gin-gonic/gin"
)

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err maps
// to 401.
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// fixedFetcher is a canned synctypes.RemoteFetcher.
type fixedFetcher struct {
	remote map[string]string
	err    error
}

func (f fixedFetcher) FetchCategories(context.Context, int64) (map[string]string, error) {
	return f.remote, f.err
}

// pinyinTable is a synthetic v10-style pinyin fallback so the en aliases are
// deterministic in tests.
func pinyinTable(name string, maxLen int) string {
	switch name {
	case "动作":
		return "dongzuo"
	case "动画":
		return "donghua"
	case "喜剧":
		return "xiju"
	case "剧情":
		return "juqing"
	}
	return ""
}

// newStore seeds a fresh in-memory synctypes store (which also satisfies
// binding.Store) and returns it together with the two composed services and the
// adapter.
func newAPI(fetcher synctypes.RemoteFetcher, actor ActorResolver) (*BindingApi, *synctypes.MemoryStore) {
	store := synctypes.NewMemoryStore()
	bind := collectbinding.New(store)
	sync := synctypes.New(store, fetcher, synctypes.WithPinyin(pinyinTable))
	return NewBindingApi(bind, sync, actor), store
}

// seedVodCollect registers a vod(mid=1) collect with no initial binding.
func seedVodCollect(store *synctypes.MemoryStore, id int64) {
	store.SeedCollect(id, 1, nil)
}

// seedRoleCollect registers a role(mid=9) collect.
func seedRoleCollect(store *synctypes.MemoryStore, id int64) {
	store.SeedCollect(id, 9, nil)
}

// newRouter mounts the binding route family under /admin.
func newRouter(api *BindingApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitBindingRouter(r.Group("/admin"), api)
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

func errData(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func wildcardActor() fakeActor {
	return fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)}
}

// --- POST /admin/collects/:id/categories/sync ---

func TestSyncCategoriesCreatesByMid(t *testing.T) {
	api, store := newAPI(fixedFetcher{}, wildcardActor())
	seedVodCollect(store, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/categories/sync", `{"names":["动作","动画"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body %s", w.Code, w.Body.String())
	}
	added, _ := env.Data["added"].(float64)
	skipped, _ := env.Data["skipped"].(float64)
	msg, _ := env.Data["message"].(string)
	if added != 2 || skipped != 0 {
		t.Fatalf("result = added %v skipped %v message %q, want added=2 skipped=0", added, skipped, msg)
	}

	types, err := store.ListTypes(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListTypes: %v", err)
	}
	if len(types) != 2 {
		t.Fatalf("local types = %d, want 2", len(types))
	}
	for _, tp := range types {
		if tp.Mid != 1 {
			t.Fatalf("type %d mid = %d, want 1", tp.ID, tp.Mid)
		}
	}
}

func TestSyncCategoriesFetchesRemoteWhenNamesAbsent(t *testing.T) {
	fetcher := fixedFetcher{remote: map[string]string{"3": "动作", "4": "喜剧"}}
	api, store := newAPI(fetcher, wildcardActor())
	seedVodCollect(store, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/categories/sync", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body %s", w.Code, w.Body.String())
	}
	added, _ := env.Data["added"].(float64)
	if added != 2 {
		t.Fatalf("added = %v, want 2 (remote categories)", added)
	}
}

func TestSyncCategoriesRoleRejected(t *testing.T) {
	api, store := newAPI(fixedFetcher{}, wildcardActor())
	seedRoleCollect(store, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/categories/sync", `{"names":["演员"]}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", errData(env))
	}
	types, _ := store.ListTypes(context.Background(), 9)
	if len(types) != 0 {
		t.Fatalf("role sync must not create types, got %d", len(types))
	}
}

func TestSyncCategoriesValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"empty names", `{"names":[]}`},
		{"null names", `{"names":null}`},
		{"non-list names", `{"names":{"a":"b"}}`},
		{"non-string name", `{"names":[1,2]}`},
		{"over max names", `{"names":[` + strings.Repeat(`"x",`, 501) + `"x"]}`},
		{"bad pid string", `{"names":["a"],"pid":"01"}`},
		{"bad pid float", `{"names":["a"],"pid":1.5}`},
		{"null pid", `{"names":["a"],"pid":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api, store := newAPI(fixedFetcher{}, wildcardActor())
			seedVodCollect(store, 1)
			r := newRouter(api)
			w, env := do(t, r, http.MethodPost, "/admin/collects/1/categories/sync", tc.body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body %s", w.Code, w.Body.String())
			}
			if errData(env) != "validation_failed" {
				t.Fatalf("error = %q, want validation_failed", errData(env))
			}
		})
	}
}

func TestSyncCategoriesParentInvalid(t *testing.T) {
	api, store := newAPI(fixedFetcher{}, wildcardActor())
	seedVodCollect(store, 1)
	// A same-mid child (pid != 0) is not a legal top-level parent.
	store.SeedType(synctypes.Type{ID: 5, Name: "子类", En: "zilei", Mid: 1, Pid: 3})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/categories/sync", `{"names":["动作"],"pid":5}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "type_parent_invalid" {
		t.Fatalf("error = %q, want type_parent_invalid", errData(env))
	}
}

func TestSyncCategoriesNoRemoteTypes(t *testing.T) {
	api, store := newAPI(fixedFetcher{remote: map[string]string{}}, wildcardActor())
	seedVodCollect(store, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/categories/sync", "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "collect_no_remote_types" {
		t.Fatalf("error = %q, want collect_no_remote_types", errData(env))
	}
}

func TestSyncCategoriesUnreachable(t *testing.T) {
	api, store := newAPI(fixedFetcher{err: collectsource.ErrUnreachable}, wildcardActor())
	seedVodCollect(store, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/categories/sync", "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "collect_source_unreachable" {
		t.Fatalf("error = %q, want collect_source_unreachable", errData(env))
	}
}

// --- POST /admin/collects/:id/binding/auto ---

func TestAutoBindThreeLevelDoesNotOverwriteBound(t *testing.T) {
	fetcher := fixedFetcher{remote: map[string]string{"1": "动作", "2": "喜剧", "3": "剧情"}}
	api, store := newAPI(fetcher, wildcardActor())
	store.SeedCollect(1, 1, map[string]int64{"1": 999})
	store.SeedType(synctypes.Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
	store.SeedType(synctypes.Type{ID: 11, Name: "喜剧", En: "xiju", Mid: 1})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/binding/auto", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body %s", w.Code, w.Body.String())
	}
	bound, _ := env.Data["bound"].(float64)
	total, _ := env.Data["total"].(float64)
	if bound != 2 || total != 3 {
		t.Fatalf("result = bound %v total %v, want bound=2 total=3", bound, total)
	}

	_, binding, err := store.Collect(context.Background(), 1)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if binding["1"] != 999 {
		t.Fatalf("already-bound remote 1 = %d, want 999 (never overwritten)", binding["1"])
	}
	if binding["2"] != 11 {
		t.Fatalf("newly-bound remote 2 = %d, want 11", binding["2"])
	}
	if _, exists := binding["3"]; exists {
		t.Fatalf("remote 3 must stay unbound, got %d", binding["3"])
	}
}

func TestAutoBindRoleRejected(t *testing.T) {
	api, store := newAPI(fixedFetcher{remote: map[string]string{"1": "演员"}}, wildcardActor())
	seedRoleCollect(store, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/binding/auto", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", errData(env))
	}
}

func TestAutoBindNoRemoteTypes(t *testing.T) {
	api, store := newAPI(fixedFetcher{remote: map[string]string{}}, wildcardActor())
	seedVodCollect(store, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/1/binding/auto", "")
	if w.Code != http.StatusBadGateway || errData(env) != "collect_no_remote_types" {
		t.Fatalf("status=%d error=%q, want 502 collect_no_remote_types", w.Code, errData(env))
	}
}

// --- PUT /admin/collects/:id/binding ---

func TestBindSuccess(t *testing.T) {
	api, store := newAPI(fixedFetcher{}, wildcardActor())
	seedVodCollect(store, 1)
	store.SeedType(synctypes.Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/collects/1/binding", `{"bindings":{"3":10}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body %s", w.Code, w.Body.String())
	}
	binding, _ := env.Data["binding"].(map[string]any)
	if v, _ := binding["3"].(float64); v != 10 {
		t.Fatalf("binding[3] = %v, want 10", binding["3"])
	}

	_, persisted, err := store.Collect(context.Background(), 1)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if persisted["3"] != 10 {
		t.Fatalf("persisted binding[3] = %d, want 10", persisted["3"])
	}
}

func TestBindTargetMidMismatch(t *testing.T) {
	api, store := newAPI(fixedFetcher{}, wildcardActor())
	seedVodCollect(store, 1) // collect mid = 1
	// target type exists but belongs to a different mid (art=2).
	store.SeedType(synctypes.Type{ID: 20, Name: "动作", En: "dongzuo", Mid: 2})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/collects/1/binding", `{"bindings":{"3":20}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "collect_binding_type_invalid" {
		t.Fatalf("error = %q, want collect_binding_type_invalid", errData(env))
	}
}

func TestBindTargetTypeMissing(t *testing.T) {
	api, store := newAPI(fixedFetcher{}, wildcardActor())
	seedVodCollect(store, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/collects/1/binding", `{"bindings":{"3":30}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "collect_binding_type_invalid" {
		t.Fatalf("error = %q, want collect_binding_type_invalid", errData(env))
	}
}

func TestBindMissingCollect404(t *testing.T) {
	api, store := newAPI(fixedFetcher{}, wildcardActor())
	store.SeedType(synctypes.Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/collects/404/binding", `{"bindings":{"3":10}}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestBindNonNumericID404(t *testing.T) {
	api, _ := newAPI(fixedFetcher{}, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/collects/abc/binding", `{"bindings":{"3":10}}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestBindValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"empty body", ""},
		{"missing bindings", `{}`},
		{"null bindings", `{"bindings":null}`},
		{"empty bindings", `{"bindings":{}}`},
		{"array bindings", `{"bindings":[10]}`},
		{"zero type id", `{"bindings":{"3":0}}`},
		{"string leading-zero type id", `{"bindings":{"3":"010"}}`},
		{"float type id", `{"bindings":{"3":1.5}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api, store := newAPI(fixedFetcher{}, wildcardActor())
			seedVodCollect(store, 1)
			store.SeedType(synctypes.Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
			r := newRouter(api)
			w, env := do(t, r, http.MethodPut, "/admin/collects/1/binding", tc.body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body %s", w.Code, w.Body.String())
			}
			if errData(env) != "validation_failed" {
				t.Fatalf("error = %q, want validation_failed", errData(env))
			}
		})
	}
}

// --- DELETE /admin/collects/:id/binding ---

func TestUnbindRemoteIDs(t *testing.T) {
	api, store := newAPI(fixedFetcher{}, wildcardActor())
	store.SeedCollect(1, 1, map[string]int64{"3": 10, "4": 11})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/collects/1/binding", `{"remote_ids":["3"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body %s", w.Code, w.Body.String())
	}
	binding, _ := env.Data["binding"].(map[string]any)
	if _, exists := binding["3"]; exists {
		t.Fatalf("remote 3 must be unbound: %#v", binding)
	}
	if v, _ := binding["4"].(float64); v != 11 {
		t.Fatalf("binding[4] = %v, want 11", binding["4"])
	}
}

func TestUnbindAll(t *testing.T) {
	api, store := newAPI(fixedFetcher{}, wildcardActor())
	store.SeedCollect(1, 1, map[string]int64{"3": 10, "4": 11})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/collects/1/binding", `{"all":true,"remote_ids":["3"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body %s", w.Code, w.Body.String())
	}
	binding, _ := env.Data["binding"].(map[string]any)
	if len(binding) != 0 {
		t.Fatalf("all=true must clear binding, got %#v", binding)
	}
}

func TestUnbindValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"non-list remote_ids", `{"remote_ids":{"0":"3"}}`},
		{"non-string remote id", `{"remote_ids":[3]}`},
		{"non-bool all", `{"all":1}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api, store := newAPI(fixedFetcher{}, wildcardActor())
			store.SeedCollect(1, 1, map[string]int64{"3": 10})
			r := newRouter(api)
			w, env := do(t, r, http.MethodDelete, "/admin/collects/1/binding", tc.body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body %s", w.Code, w.Body.String())
			}
			if errData(env) != "validation_failed" {
				t.Fatalf("error = %q, want validation_failed", errData(env))
			}
		})
	}
}

func TestUnbindMissingCollect404(t *testing.T) {
	api, _ := newAPI(fixedFetcher{}, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/collects/9/binding", `{"all":true}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

// --- authorization ---

func TestAuthorizationDefaultDeny(t *testing.T) {
	fetcher := fixedFetcher{remote: map[string]string{"1": "动作"}}
	calls := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/admin/collects/1/categories/sync", `{"names":["动作"]}`},
		{http.MethodPost, "/admin/collects/1/binding/auto", ""},
		{http.MethodPut, "/admin/collects/1/binding", `{"bindings":{"3":10}}`},
		{http.MethodDelete, "/admin/collects/1/binding", `{"remote_ids":["3"]}`},
	}

	for _, tc := range calls {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			// nil actor denies every request (default deny).
			api, store := newAPI(fetcher, nil)
			seedVodCollect(store, 1)
			store.SeedType(synctypes.Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
			r := newRouter(api)
			w, env := do(t, r, tc.method, tc.path, tc.body)
			if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
				t.Fatalf("nil actor: status=%d error=%q, want 403 forbidden", w.Code, errData(env))
			}

			// an insufficient (empty) set denies and performs no write.
			api2, store2 := newAPI(fetcher, fakeActor{id: 1, set: permissions.NewSet()})
			seedVodCollect(store2, 1)
			store2.SeedType(synctypes.Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
			r2 := newRouter(api2)
			w2, env2 := do(t, r2, tc.method, tc.path, tc.body)
			if w2.Code != http.StatusForbidden || errData(env2) != "forbidden" {
				t.Fatalf("empty set: status=%d error=%q, want 403 forbidden", w2.Code, errData(env2))
			}
		})
	}
}

// collectActionWithUpdate authorizes exactly one endpoint's action, leaving the
// others denied — proves each endpoint checks its own (path, method) action.
func TestAuthorizationPerEndpoint(t *testing.T) {
	fetcher := fixedFetcher{remote: map[string]string{"1": "动作"}}

	api, store := newAPI(fetcher, fakeActor{id: 1, set: permissions.NewSet(collectActionSync)})
	seedVodCollect(store, 1)
	store.SeedType(synctypes.Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
	r := newRouter(api)

	// The sync endpoint is authorized; the bind endpoint is not.
	w, _ := do(t, r, http.MethodPost, "/admin/collects/1/categories/sync", `{"names":["动作"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("sync with collectActionSync: status = %d, want 200, body %s", w.Code, w.Body.String())
	}
	w2, env2 := do(t, r, http.MethodPut, "/admin/collects/1/binding", `{"bindings":{"3":10}}`)
	if w2.Code != http.StatusForbidden || errData(env2) != "forbidden" {
		t.Fatalf("bind without collectActionBind: status=%d error=%q, want 403 forbidden", w2.Code, errData(env2))
	}
}
