package usergroups

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	memberadmin "github.com/flipped-aurora/gin-vue-admin/server/service/member/admin"
	"github.com/gin-gonic/gin"
)

// TestD08 is the D08 domain entry for the /admin/user-groups HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It runs
// the five acceptance endpoints V21848 (list), V21914 (create), V21962
// (detail), V21994 (update) and V22035 (delete) from reference/raw/trace.tsv
// (lines 319-323) as named subtests, each with a success assertion plus the
// identity/permission/validation counter-example the trace row demands — no
// skip, no empty run. Every subtest uses the real memberadmin.GroupService over
// the in-memory store, so the assertions prove the deletion-protection and
// write contracts with synthetic data only (no database or network).
func TestD08(t *testing.T) {
	t.Run("V21848", testV21848List)
	t.Run("V21914", testV21914Create)
	t.Run("V21962", testV21962Detail)
	t.Run("V21994", testV21994Update)
	t.Run("V22035", testV22035Delete)
}

func testV21848List(t *testing.T) {
	svc, _ := newSvc()
	api := NewUserGroupsApi(svc, wildcardActor())
	r := newRouter(api)

	// success: three seeded groups, id-ascending, pagination envelope.
	w, env := doJSON(t, r, http.MethodGet, "/admin/user-groups", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = %d / %+v, want 200 code=0", w.Code, env)
	}
	items, _ := env.Data["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3 (%#v)", len(items), env.Data)
	}
	for i, want := range []float64{1, 2, 3} {
		it := items[i].(map[string]any)
		if it["id"] != want {
			t.Fatalf("items[%d].id = %v, want %v", i, it["id"], want)
		}
	}
	pagination, _ := env.Data["pagination"].(map[string]any)
	if pagination["total"] != float64(3) || pagination["page"] != float64(1) || pagination["per_page"] != float64(20) || pagination["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v, want total=3 page=1 per_page=20 total_pages=1", pagination)
	}

	// pagination slice: per_page=2 page=2 → one item (id 3), total_pages=2.
	w, env = doJSON(t, r, http.MethodGet, "/admin/user-groups?per_page=2&page=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("paginated list = %d, want 200", w.Code)
	}
	items, _ = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != float64(3) {
		t.Fatalf("page 2 items = %#v, want [id=3]", items)
	}
	pagination, _ = env.Data["pagination"].(map[string]any)
	if pagination["total_pages"] != float64(2) {
		t.Fatalf("total_pages = %v, want 2", pagination["total_pages"])
	}

	// query-boundary counter-examples → 422.
	for _, q := range []string{"page=0", "per_page=101", "per_page=0", "page=abc", "page=01", "page=-1"} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/user-groups?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", q, w.Code, errCode(env))
		}
	}

	// identity/permission counter-examples.
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, errActor{})), http.MethodGet, "/admin/user-groups", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("list with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, nil)), http.MethodGet, "/admin/user-groups", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with nil actor = %d, want 403", w.Code)
	}
	// an actor with only user_group.delete must not list → 403.
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, actorWith(groupDeleteAction))), http.MethodGet, "/admin/user-groups", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list without user_group.read = %d, want 403", w.Code)
	}
}

func testV21914Create(t *testing.T) {
	svc, store := newSvc()
	api := NewUserGroupsApi(svc, wildcardActor())
	r := newRouter(api)

	// success: name only → defaults status=1, empty type_rules/popedom.
	w, env := doJSON(t, r, http.MethodPost, "/admin/user-groups", `{"name":"钻石会员"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create = %d / %+v, want 200 code=0", w.Code, env)
	}
	if env.Data["name"] != "钻石会员" || env.Data["status"] != float64(1) {
		t.Fatalf("create data = %#v, want name=钻石会员 status=1", env.Data)
	}
	if tr, _ := env.Data["type_rules"].([]any); len(tr) != 0 {
		t.Fatalf("type_rules = %#v, want []", env.Data["type_rules"])
	}
	if pd, ok := env.Data["popedom"].(map[string]any); !ok || len(pd) != 0 {
		t.Fatalf("popedom = %#v, want {}", env.Data["popedom"])
	}

	// success: full fields round-trip.
	w, env = doJSON(t, r, http.MethodPost, "/admin/user-groups", `{"name":"全开组","status":1,"type_rules":["*",2],"popedom":{"*":{"1":true,"2":false}}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("full create = %d / %+v, want 200", w.Code, env)
	}
	tr, _ := env.Data["type_rules"].([]any)
	if len(tr) != 2 {
		t.Fatalf("type_rules = %#v, want [\"*\",2]", tr)
	}
	pd, _ := env.Data["popedom"].(map[string]any)
	star, _ := pd["*"].(map[string]any)
	if star["1"] != true || star["2"] != false {
		t.Fatalf("popedom = %#v, want {\"*\":{\"1\":true,\"2\":false}}", env.Data["popedom"])
	}

	before := groupCount(store)

	// validation counter-examples → 422, no side effect.
	for _, body := range []string{
		`{}`,                                       // name required
		`{"name":""}`,                              // empty name
		`{"name":null}`,                            // null name
		`{"name":123}`,                             // non-string name
		`{"name":"x","status":2}`,                  // status out of range
		`{"name":"x","status":-1}`,                 // negative status
		`{"name":"x","status":"1"}`,                // string status
		`{"name":"x","status":1.5}`,                // fractional status
		`{"name":"x","type_rules":[0]}`,            // type_rules below range
		`{"name":"x","type_rules":[1.5]}`,          // fractional type rule
		`{"name":"x","type_rules":{"a":1}}`,        // type_rules not a list
		`{"name":"x","type_rules":null}`,           // null type_rules
		`{"name":"x","popedom":[]}`,                // popedom not an object
		`{"name":"x","popedom":{"1":{"9":true}}}`,  // popedom column out of range
		`{"name":"x","popedom":{"1":{"1":"yes"}}}`, // non-bool popedom value
		`{"name":"x","popedom":{"0":{"1":true}}}`,  // popedom key below range
		`{"name":"x","points_day":100}`,            // out-of-scope pricing key
		`{"name":"x","points_exempt":true}`,        // out-of-scope 19N key
		`{"name":"x","bogus":1}`,                   // unknown key
		`not-json`,                                 // malformed body
		`[]`,                                       // non-object top level
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/user-groups", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
	if groupCount(store) != before {
		t.Fatalf("invalid create had side effects: groups=%d, want %d", groupCount(store), before)
	}

	// permission counter-example: read-only actor must not create → 403.
	ro := actorWith(groupListAction, groupDetailAction)
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, ro)), http.MethodPost, "/admin/user-groups", `{"name":"x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("create without user_group.manage/edit = %d, want 403", w.Code)
	}
	// edit-only actor CAN create (manage|edit OR semantics).
	ed := actorWith(groupCreateAction)
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, ed)), http.MethodPost, "/admin/user-groups", `{"name":"编辑组"}`); w.Code != http.StatusOK {
		t.Fatalf("create with user_group.edit = %d, want 200", w.Code)
	}
}

func testV21962Detail(t *testing.T) {
	svc, _ := newSvc()
	api := NewUserGroupsApi(svc, wildcardActor())
	r := newRouter(api)

	// success.
	w, env := doJSON(t, r, http.MethodGet, "/admin/user-groups/3", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("detail = %d / %+v, want 200", w.Code, env)
	}
	if env.Data["id"] != float64(3) || env.Data["name"] != "VIP" || env.Data["status"] != float64(1) {
		t.Fatalf("detail data = %#v, want id=3 name=VIP status=1", env.Data)
	}

	// not-found / bad-id counter-examples → 404.
	for _, p := range []string{"/admin/user-groups/999", "/admin/user-groups/0", "/admin/user-groups/abc", "/admin/user-groups/65536"} {
		w, env := doJSON(t, r, http.MethodGet, p, "")
		if w.Code != http.StatusNotFound || errCode(env) != "not_found" {
			t.Fatalf("%s = %d/%q, want 404 not_found", p, w.Code, errCode(env))
		}
	}

	// identity/permission counter-examples.
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, errActor{})), http.MethodGet, "/admin/user-groups/3", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("detail with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, nil)), http.MethodGet, "/admin/user-groups/3", ""); w.Code != http.StatusForbidden {
		t.Fatalf("detail with nil actor = %d, want 403", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, actorWith(groupCreateAction))), http.MethodGet, "/admin/user-groups/3", ""); w.Code != http.StatusForbidden {
		t.Fatalf("detail without user_group.read = %d, want 403", w.Code)
	}
}

func testV21994Update(t *testing.T) {
	svc, _ := newSvc()
	api := NewUserGroupsApi(svc, wildcardActor())
	r := newRouter(api)

	// success: partial name update keeps status.
	w, env := doJSON(t, r, http.MethodPut, "/admin/user-groups/3", `{"name":"尊贵VIP"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("update = %d / %+v, want 200", w.Code, env)
	}
	if env.Data["name"] != "尊贵VIP" || env.Data["status"] != float64(1) {
		t.Fatalf("update data = %#v, want name=尊贵VIP status=1", env.Data)
	}

	// success: disable an unprotected group (status 0).
	w, env = doJSON(t, r, http.MethodPut, "/admin/user-groups/3", `{"status":0}`)
	if w.Code != http.StatusOK || env.Data["status"] != float64(0) {
		t.Fatalf("disable group 3 = %d / %#v, want 200 status=0", w.Code, env.Data)
	}

	// protected counter-example: disabling id 1 (游客) → 422 user_group_protected.
	w, env = doJSON(t, r, http.MethodPut, "/admin/user-groups/1", `{"status":0}`)
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "user_group_protected" {
		t.Fatalf("disable protected = %d/%q, want 422 user_group_protected", w.Code, errCode(env))
	}
	w, env = doJSON(t, r, http.MethodPut, "/admin/user-groups/2", `{"status":0}`)
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "user_group_protected" {
		t.Fatalf("disable protected id 2 = %d/%q, want 422 user_group_protected", w.Code, errCode(env))
	}

	// validation counter-examples → 422.
	for _, body := range []string{
		`{"status":2}`,
		`{"status":"0"}`,
		`{"type_rules":[0]}`,
		`{"points_free":1}`,
		`{"bogus":1}`,
	} {
		w, env := doJSON(t, r, http.MethodPut, "/admin/user-groups/3", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}

	// not-found counter-example → 404.
	w, env = doJSON(t, r, http.MethodPut, "/admin/user-groups/999", `{"name":"x"}`)
	if w.Code != http.StatusNotFound || errCode(env) != "not_found" {
		t.Fatalf("update missing = %d/%q, want 404 not_found", w.Code, errCode(env))
	}

	// permission counter-example: read-only actor must not update → 403.
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, actorWith(groupListAction, groupDetailAction))), http.MethodPut, "/admin/user-groups/3", `{"name":"x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("update without user_group.manage/edit = %d, want 403", w.Code)
	}
}

func testV22035Delete(t *testing.T) {
	svc, store := newSvc()
	api := NewUserGroupsApi(svc, wildcardActor())
	r := newRouter(api)

	// success: create an unreferenced group (id 4) then delete it.
	w, _ := doJSON(t, r, http.MethodPost, "/admin/user-groups", `{"name":"临时组"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("seed create = %d, want 200", w.Code)
	}
	w, env := doJSON(t, r, http.MethodDelete, "/admin/user-groups/4", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("delete = %d / %+v, want 200 code=0", w.Code, env)
	}
	w, env = doJSON(t, r, http.MethodGet, "/admin/user-groups/4", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("deleted group still reachable = %d, want 404", w.Code)
	}

	// protected counter-examples → 422 user_group_protected.
	for _, id := range []string{"1", "2"} {
		w, env := doJSON(t, r, http.MethodDelete, "/admin/user-groups/"+id, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "user_group_protected" {
			t.Fatalf("delete protected %s = %d/%q, want 422 user_group_protected", id, w.Code, errCode(env))
		}
	}

	// in-use counter-example → 422 user_group_in_use.
	store.SeedUser(memberadmin.User{ID: 1, Name: "a", Status: memberadmin.StatusActive})
	store.SetMapping(1, []memberadmin.MappedGroup{{GroupID: 3, Sort: 0}})
	w, env = doJSON(t, r, http.MethodDelete, "/admin/user-groups/3", "")
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "user_group_in_use" {
		t.Fatalf("delete in-use = %d/%q, want 422 user_group_in_use", w.Code, errCode(env))
	}

	// not-found counter-example → 404.
	w, env = doJSON(t, r, http.MethodDelete, "/admin/user-groups/999", "")
	if w.Code != http.StatusNotFound || errCode(env) != "not_found" {
		t.Fatalf("delete missing = %d/%q, want 404 not_found", w.Code, errCode(env))
	}

	// permission counter-examples: read-only → 403; edit-only (no delete) → 403.
	ro := actorWith(groupListAction, groupDetailAction)
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, ro)), http.MethodDelete, "/admin/user-groups/4", ""); w.Code != http.StatusForbidden {
		t.Fatalf("delete without user_group.manage/delete = %d, want 403", w.Code)
	}
	ed := actorWith(groupCreateAction, groupUpdateAction)
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, ed)), http.MethodDelete, "/admin/user-groups/4", ""); w.Code != http.StatusForbidden {
		t.Fatalf("delete with edit but no manage/delete = %d, want 403", w.Code)
	}
	// delete-only actor CAN delete (manage|delete OR semantics).
	del := actorWith(groupDeleteAction)
	if w, _ := doJSON(t, newRouter(NewUserGroupsApi(svc, del)), http.MethodDelete, "/admin/user-groups/3", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("delete with user_group.delete on in-use group = %d, want 422 (authorized, business rule applies)", w.Code)
	}
}

// failingGroupService returns a fixed error from every method, to prove
// non-sentinel errors surface as 500 rather than being mis-mapped.
type failingGroupService struct{ err error }

func (f failingGroupService) List(context.Context, int, int) ([]memberadmin.Group, int, error) {
	return nil, 0, f.err
}
func (f failingGroupService) Detail(context.Context, uint16) (*memberadmin.Group, error) {
	return nil, f.err
}
func (f failingGroupService) Create(context.Context, memberadmin.GroupWrite) (*memberadmin.Group, error) {
	return nil, f.err
}
func (f failingGroupService) Update(context.Context, uint16, memberadmin.GroupWrite) (*memberadmin.Group, error) {
	return nil, f.err
}
func (f failingGroupService) Delete(context.Context, uint16) error { return f.err }

func TestStoreFailureIs500(t *testing.T) {
	boom := errors.New("store down")
	api := NewUserGroupsApi(failingGroupService{err: boom}, wildcardActor())
	r := newRouter(api)
	w, env := doJSON(t, r, http.MethodGet, "/admin/user-groups", "")
	if w.Code != http.StatusInternalServerError || errCode(env) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errCode(env))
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
	return 0, nil, errors.New("usergroups: resolve failed")
}

// newSvc builds the real memberadmin.GroupService over the in-memory store,
// seeded with the v11 default three groups (id 1 游客 / 2 默认会员 / 3 VIP).
func newSvc() (*memberadmin.GroupService, *memberadmin.MemoryStore) {
	store := memberadmin.NewMemoryStore()
	store.SeedGroup(memberadmin.Group{ID: 1, Name: "游客", Status: 1})
	store.SeedGroup(memberadmin.Group{ID: 2, Name: "默认会员", Status: 1})
	store.SeedGroup(memberadmin.Group{ID: 3, Name: "VIP", Status: 1})
	return memberadmin.NewGroupService(store), store
}

// groupCount returns the current number of groups in the store.
func groupCount(store *memberadmin.MemoryStore) int {
	groups, _ := store.ListGroups(context.Background())
	return len(groups)
}

func newRouter(api *UserGroupsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUserGroupsRouter(r.Group("/admin"), api)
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
