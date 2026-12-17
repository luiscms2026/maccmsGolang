package classes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	classessvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/classes"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// ---- fakes --------------------------------------------------------------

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

// failingService returns a fixed error from every method, simulating a storage
// failure for the 500 mapping test.
type failingService struct{ err error }

func (f failingService) List(context.Context, classessvc.ListQuery) (classessvc.Page, error) {
	return classessvc.Page{}, f.err
}
func (f failingService) Create(context.Context, string, classessvc.Mid) (*classessvc.Class, error) {
	return nil, f.err
}
func (f failingService) Update(context.Context, int32, string, classessvc.Mid) (*classessvc.Class, error) {
	return nil, f.err
}
func (f failingService) Delete(context.Context, []int32) error { return f.err }

// ---- helpers ------------------------------------------------------------

var (
	readSet   = permissions.NewSet(classListAction)
	createSet = permissions.NewSet(classCreateAction)
	updateSet = permissions.NewSet(classUpdateAction)
	deleteSet = permissions.NewSet(classDeleteAction)
	allSet    = permissions.NewSet(permissions.Wildcard)
)

func newAPI(seed ...classessvc.Class) (*ClassesApi, *classessvc.MemoryStore) {
	store := classessvc.NewMemoryStore(seed...)
	return NewClassesApi(classessvc.New(store), fakeActor{id: 1, set: allSet}), store
}

func newRouter(api *ClassesApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitClassesRouter(r.Group("/admin"), api)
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

// ---- list ---------------------------------------------------------------

func TestListReturnsPaginatedClasses(t *testing.T) {
	api, _ := newAPI(
		classessvc.Class{ID: 1, Name: "通用", Mid: classessvc.Mid(0)},
		classessvc.Class{ID: 2, Name: "动作", Mid: classessvc.Mid(1)},
		classessvc.Class{ID: 3, Name: "喜剧", Mid: classessvc.Mid(1)},
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/classes", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("items = %#v, want 3", env.Data["items"])
	}
	pagination, ok := env.Data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination missing: %#v", env.Data)
	}
	if pagination["total"].(float64) != 3 || pagination["total_pages"].(float64) != 1 {
		t.Fatalf("pagination = %#v", pagination)
	}
}

func TestListFiltersByMid(t *testing.T) {
	api, _ := newAPI(
		classessvc.Class{ID: 1, Name: "通用", Mid: classessvc.Mid(0)},
		classessvc.Class{ID: 2, Name: "动作", Mid: classessvc.Mid(1)},
		classessvc.Class{ID: 3, Name: "喜剧", Mid: classessvc.Mid(1)},
	)
	r := newRouter(api)

	_, env := do(t, r, http.MethodGet, "/admin/classes?mid=1", "")
	items := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("mid=1 items = %#v, want 2", items)
	}
	for _, it := range items {
		m := it.(map[string]any)["mid"].(float64)
		if m != 1 {
			t.Fatalf("mid=1 list leaked mid=%v row %#v", m, it)
		}
	}
}

func TestListInvalidQuery(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	for _, q := range []string{"mid=99", "mid=abc", "mid=1.5", "page=0", "page=-1", "per_page=0", "per_page=101"} {
		w, env := do(t, r, http.MethodGet, "/admin/classes?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d, want 422", q, w.Code)
		}
		if errData(env) != "validation_failed" {
			t.Fatalf("%s error = %q, want validation_failed", q, errData(env))
		}
	}
}

func TestListRequiresReadPermission(t *testing.T) {
	api, _ := newAPI(classessvc.Class{ID: 1, Name: "动作", Mid: classessvc.Mid(1)})
	// No permission point -> 403.
	api.actor = fakeActor{id: 1, set: permissions.NewSet()}
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/classes", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

func TestListUnauthenticated(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 0, set: nil, err: errors.New("no token")}
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/classes", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errData(env))
	}
}

// ---- create -------------------------------------------------------------

func TestCreateSucceeds(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/classes", `{"name":"  热血   动作  ","mid":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	data := env.Data
	if data["id"].(float64) <= 0 || data["name"] != "热血 动作" || data["mid"].(float64) != 1 || data["use_count"].(float64) != 0 {
		t.Fatalf("create response = %#v", data)
	}
	// Side effect: exactly one row persisted with the normalized name.
	all, _ := store.List(context.Background(), nil)
	if len(all) != 1 || all[0].Name != "热血 动作" {
		t.Fatalf("store rows = %+v, want 1 normalized row", all)
	}
}

func TestCreateDuplicateNameSameMid(t *testing.T) {
	api, _ := newAPI(classessvc.Class{ID: 1, Name: "动作", Mid: classessvc.Mid(1)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/classes", `{"name":"动作","mid":1}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "class_name_duplicate" {
		t.Fatalf("status=%d error=%q, want 422 class_name_duplicate", w.Code, errData(env))
	}
}

func TestCreateSameNameDifferentMidAllowed(t *testing.T) {
	api, _ := newAPI(classessvc.Class{ID: 1, Name: "动作", Mid: classessvc.Mid(1)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/classes", `{"name":"动作","mid":2}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["mid"].(float64) != 2 {
		t.Fatalf("mid = %v, want 2", env.Data["mid"])
	}
}

func TestCreateInvalidInput(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	cases := []string{
		`{}`,                      // missing name/mid
		`{"name":"动作"}`,           // missing mid
		`{"mid":1}`,               // missing name
		`{"name":"动作","mid":99}`,  // mid out of set
		`{"name":"动作","mid":1.5}`, // non-integer mid
		`{"name":123,"mid":1}`,    // non-string name
		`{"name":"动作","mid":"1"}`, // string mid (strict uint rejects)
		`{"name":"   ","mid":1}`,  // normalizes to empty
		`{"name":"` + strings.Repeat("汉", 501) + `","mid":1}`, // raw name > 500
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/classes", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	// Rejection must not have written anything.
	if all, _ := store.List(context.Background(), nil); len(all) != 0 {
		t.Fatalf("rejected creates wrote %d rows, want 0", len(all))
	}
}

func TestCreateRequiresCreatePermission(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/classes", `{"name":"动作","mid":1}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- update -------------------------------------------------------------

func TestUpdateRenameSucceeds(t *testing.T) {
	api, store := newAPI(classessvc.Class{ID: 1, Name: "动作", Mid: classessvc.Mid(1)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/classes/1", `{"name":"喜剧","mid":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["name"] != "喜剧" || env.Data["mid"].(float64) != 1 {
		t.Fatalf("update response = %#v", env.Data)
	}
	if c, found, _ := store.FindByID(context.Background(), 1); !found || c.Name != "喜剧" {
		t.Fatalf("store row = %+v, want name=喜剧", c)
	}
}

func TestUpdateDuplicateName(t *testing.T) {
	api, _ := newAPI(
		classessvc.Class{ID: 1, Name: "动作", Mid: classessvc.Mid(1)},
		classessvc.Class{ID: 2, Name: "喜剧", Mid: classessvc.Mid(1)},
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/classes/1", `{"name":"喜剧","mid":1}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "class_name_duplicate" {
		t.Fatalf("status=%d error=%q, want 422 class_name_duplicate", w.Code, errData(env))
	}
}

func TestUpdateMidChangeReferencedRejected(t *testing.T) {
	api, store := newAPI(classessvc.Class{ID: 1, Name: "动作", Mid: classessvc.Mid(1)})
	store.Attach(1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/classes/1", `{"name":"动作","mid":2}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "class_mid_locked" {
		t.Fatalf("status=%d error=%q, want 422 class_mid_locked", w.Code, errData(env))
	}
	// Name-only rename on the same referenced row stays allowed.
	w2, _ := do(t, r, http.MethodPut, "/admin/classes/1", `{"name":"动作片","mid":1}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("rename-while-referenced status = %d, want 200", w2.Code)
	}
}

func TestUpdateMidChangeUnreferencedAllowed(t *testing.T) {
	api, _ := newAPI(classessvc.Class{ID: 1, Name: "动作", Mid: classessvc.Mid(1)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/classes/1", `{"name":"动作","mid":2}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["mid"].(float64) != 2 {
		t.Fatalf("mid = %v, want 2", env.Data["mid"])
	}
}

func TestUpdateUnknownID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/classes/70000", `{"name":"动作","mid":1}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestUpdateNonNumericID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/classes/abc", `{"name":"动作","mid":1}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

// ---- delete -------------------------------------------------------------

func TestDeleteSucceeds(t *testing.T) {
	api, store := newAPI(classessvc.Class{ID: 1, Name: "待删", Mid: classessvc.Mid(1)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/classes", `{"ids":[1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	// v11 returns an empty data object, not a deleted count.
	if len(env.Data) != 0 {
		t.Fatalf("delete data = %#v, want empty object", env.Data)
	}
	if _, found, _ := store.FindByID(context.Background(), 1); found {
		t.Fatalf("class 1 still present after delete")
	}
}

func TestDeleteReferencedRejected(t *testing.T) {
	api, store := newAPI(classessvc.Class{ID: 1, Name: "被引用", Mid: classessvc.Mid(1)})
	store.Attach(1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/classes", `{"ids":[1]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "class_in_use" {
		t.Fatalf("status=%d error=%q, want 422 class_in_use", w.Code, errData(env))
	}
	if _, found, _ := store.FindByID(context.Background(), 1); !found {
		t.Fatalf("referenced class must not be deleted")
	}
}

func TestDeleteBatchAllOrNothingWhenOneInUse(t *testing.T) {
	api, store := newAPI(
		classessvc.Class{ID: 1, Name: "a", Mid: classessvc.Mid(1)},
		classessvc.Class{ID: 2, Name: "b", Mid: classessvc.Mid(1)},
	)
	store.Attach(2)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/classes", `{"ids":[1,2]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "class_in_use" {
		t.Fatalf("status=%d error=%q, want 422 class_in_use", w.Code, errData(env))
	}
	if _, found, _ := store.FindByID(context.Background(), 1); !found {
		t.Fatalf("batch delete must be atomic: unreferenced class 1 was removed")
	}
}

func TestDeleteUnknownID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/classes", `{"ids":[70000]}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDeleteInvalidInput(t *testing.T) {
	api, store := newAPI(classessvc.Class{ID: 1, Name: "a", Mid: classessvc.Mid(1)})
	r := newRouter(api)

	cases := []string{
		`{}`,            // missing ids
		`{"ids":{}}`,    // object, not list
		`{"ids":[]}`,    // empty
		`{"ids":[0]}`,   // not positive
		`{"ids":[1.5]}`, // non-integer
		`{"ids":["1"]}`, // string element
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodDelete, "/admin/classes", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	// None of the invalid bodies may have deleted anything.
	if _, found, _ := store.FindByID(context.Background(), 1); !found {
		t.Fatalf("invalid deletes removed class 1")
	}
}

// ---- error mapping / auth -------------------------------------------------

func TestStorageFailureMapsTo500(t *testing.T) {
	api := NewClassesApi(failingService{err: errors.New("store unavailable")}, fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/classes", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errData(env))
	}
}

func TestDeleteRequiresDeletePermission(t *testing.T) {
	api, _ := newAPI(classessvc.Class{ID: 1, Name: "a", Mid: classessvc.Mid(1)})
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/classes", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}
