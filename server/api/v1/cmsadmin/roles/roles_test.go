package roles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	rolesvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/roles"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

func fixedTime() time.Time {
	return time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
}

func timePtr(t time.Time) *time.Time { return &t }

// vodOK / actorOK are synthetic existence hooks. All ids are synthetic: only
// vod_id=1 and actor_id=1 exist.
func vodOK(id uint32) rolesvc.VodExists {
	return func(_ context.Context, got uint32) (bool, error) { return got == id, nil }
}

func actorOK(id uint32) rolesvc.ActorExists {
	return func(_ context.Context, got uint32) (bool, error) { return got == id, nil }
}

// staticActor is a synthetic ActorResolver.
type staticActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, s.err
}

func allowAllActor() staticActor {
	return staticActor{id: 1, set: permissions.NewSet(permissions.Wildcard)}
}

// newRoleManager builds a rolesvc.Manager over an in-memory store with
// synthetic existence hooks (vod_id=1 / actor_id=1 exist).
func newRoleManager(seed ...rolesvc.Role) *rolesvc.Manager {
	store := rolesvc.NewMemoryStore(seed...)
	svc := rolesvc.New(vodOK(1), actorOK(1))
	return rolesvc.NewManager(svc, store, rolesvc.WithNow(fixedTime))
}

// newRecycleSvc builds a content.Service over an in-memory store seeded with
// the given `role` rows.
func newRecycleSvc(rows ...content.Row) (*content.Service, *content.MemoryStore) {
	store := content.NewMemoryStore()
	store.Add("role", rows...)
	return content.New(store), store
}

// emptyRecycleSvc returns a fresh empty recycle-bin service for tests that
// only exercise the role CRUD paths.
func emptyRecycleSvc() *content.Service {
	svc, _ := newRecycleSvc()
	return svc
}

// newRouter mounts the roles router under /admin and returns the engine.
func newRouter(api *RolesApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRolesRouter(r.Group("/admin"), api)
	return r
}

// do performs a request and returns the recorder.
func do(r http.Handler, method, path string, body []byte) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// envelope is the GVA code/data/msg envelope.
type envelope struct {
	Code int         `json:"code"`
	Data interface{} `json:"data"`
	Msg  string      `json:"msg"`
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var e envelope
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode envelope: %v (body=%s)", err, w.Body.String())
	}
	return e
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	e := decodeEnvelope(t, w)
	m, ok := e.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("data not object: %#v", e.Data)
	}
	c, _ := m["error"].(string)
	return c
}

// TestD03 is the D03 domain entry for the /admin/roles HTTP adapter. It runs
// the task's acceptance assertions so `go test -run '^TestD03$'` genuinely
// RUNs and PASSes them:
//   - Create missing vod_id → 422 validation_failed (V19650);
//   - Create vod_id / actor_id not hitting the tables → 422 role_vod_invalid /
//     role_actor_invalid (V19650);
//   - List excludes recycled rows by default, recycle=1 returns only them
//     (V19576).
func TestD03(t *testing.T) {
	t.Run("create_missing_vod_id_422", TestCreateMissingVodID422)
	t.Run("create_vod_id_not_found_422", TestCreateVodIDNotFound422)
	t.Run("create_actor_id_not_found_422", TestCreateActorIDNotFound422)
	t.Run("list_excludes_recycled_rows", TestListExcludesRecycledRows)
}

func TestCreateMissingVodID422(t *testing.T) {
	api := NewRolesApi(newRoleManager(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodPost, "/admin/roles", []byte(`{"name":"主角"}`))
	if w.Code != http.StatusUnprocessableEntity || errorCode(t, w) != "validation_failed" {
		t.Fatalf("status=%d error=%q, want 422 validation_failed (body=%s)", w.Code, errorCode(t, w), w.Body.String())
	}
}

func TestCreateVodIDNotFound422(t *testing.T) {
	api := NewRolesApi(newRoleManager(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	// only vod_id=1 exists in the synthetic hooks.
	w := do(r, http.MethodPost, "/admin/roles", []byte(`{"vod_id":42,"name":"主角"}`))
	if w.Code != http.StatusUnprocessableEntity || errorCode(t, w) != "role_vod_invalid" {
		t.Fatalf("status=%d error=%q, want 422 role_vod_invalid (body=%s)", w.Code, errorCode(t, w), w.Body.String())
	}
}

func TestCreateActorIDNotFound422(t *testing.T) {
	api := NewRolesApi(newRoleManager(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	// only actor_id=1 exists in the synthetic hooks.
	w := do(r, http.MethodPost, "/admin/roles", []byte(`{"vod_id":1,"actor_id":42,"name":"主角"}`))
	if w.Code != http.StatusUnprocessableEntity || errorCode(t, w) != "role_actor_invalid" {
		t.Fatalf("status=%d error=%q, want 422 role_actor_invalid (body=%s)", w.Code, errorCode(t, w), w.Body.String())
	}
}

func TestCreateReturnsDetail(t *testing.T) {
	api := NewRolesApi(newRoleManager(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	body := []byte(`{"vod_id":1,"actor_id":1,"name":"主角","status":1,"sort":3}`)
	w := do(r, http.MethodPost, "/admin/roles", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d (body=%s)", w.Code, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	data, ok := e.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("data not object: %#v", e.Data)
	}
	if data["name"] != "主角" || data["vod_id"] != float64(1) || data["actor_id"] != float64(1) {
		t.Fatalf("created detail = %#v", data)
	}
	if data["status"] != float64(1) || data["sort"] != float64(3) {
		t.Fatalf("created status/sort = %#v", data)
	}
}

func TestListExcludesRecycledRows(t *testing.T) {
	at := fixedTime()
	recycled := at.Add(-time.Hour)
	m := newRoleManager(
		rolesvc.Role{ID: 1, Name: "可见", VodID: 1, Status: 1, UpdatedAt: at},
		rolesvc.Role{ID: 2, Name: "已回收", VodID: 1, Status: 1, UpdatedAt: at, RecycledAt: timePtr(recycled)},
	)
	api := NewRolesApi(m, emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodGet, "/admin/roles", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	e := decodeEnvelope(t, w)
	data := e.Data.(map[string]interface{})
	items := data["items"].([]interface{})
	if len(items) != 1 || items[0].(map[string]interface{})["id"] != float64(1) {
		t.Fatalf("visible list = %#v, want only id 1", items)
	}
	pagination := data["pagination"].(map[string]interface{})
	if pagination["total"] != float64(1) {
		t.Fatalf("total = %v, want 1", pagination["total"])
	}

	w = do(r, http.MethodGet, "/admin/roles?recycle=1", nil)
	e = decodeEnvelope(t, w)
	items = e.Data.(map[string]interface{})["items"].([]interface{})
	if len(items) != 1 || items[0].(map[string]interface{})["id"] != float64(2) {
		t.Fatalf("recycle list = %#v, want only id 2", items)
	}
}

func TestDetailAndUpdate(t *testing.T) {
	at := fixedTime()
	m := newRoleManager(rolesvc.Role{ID: 7, VodID: 1, ActorID: 1, Name: "n", En: "custom-en", Status: 1, CreatedAt: at, UpdatedAt: at})
	api := NewRolesApi(m, emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodGet, "/admin/roles/7", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("detail status = %d", w.Code)
	}
	e := decodeEnvelope(t, w)
	data := e.Data.(map[string]interface{})
	if data["name"] != "n" || data["en"] != "custom-en" || data["status"] != float64(1) {
		t.Fatalf("detail = %#v", data)
	}

	// Partial update: change only the name; vod_id/actor_id/en must be kept.
	w = do(r, http.MethodPut, "/admin/roles/7", []byte(`{"name":"新名字"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("update status = %d (body=%s)", w.Code, w.Body.String())
	}
	e = decodeEnvelope(t, w)
	data = e.Data.(map[string]interface{})
	if data["name"] != "新名字" {
		t.Fatalf("updated name = %v, want 新名字", data["name"])
	}
	if data["en"] != "custom-en" || data["vod_id"] != float64(1) || data["actor_id"] != float64(1) {
		t.Fatalf("update polluted other fields: en=%v vod_id=%v actor_id=%v", data["en"], data["vod_id"], data["actor_id"])
	}
}

func TestUpdateMissingOrRecycled404(t *testing.T) {
	at := fixedTime()
	recycled := at.Add(-time.Hour)
	m := newRoleManager(rolesvc.Role{ID: 9, VodID: 1, Name: "n", RecycledAt: timePtr(recycled)})
	api := NewRolesApi(m, emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodPut, "/admin/roles/404", []byte(`{"name":"x"}`))
	if w.Code != http.StatusNotFound || errorCode(t, w) != "not_found" {
		t.Fatalf("missing update: status=%d error=%q", w.Code, errorCode(t, w))
	}

	w = do(r, http.MethodPut, "/admin/roles/9", []byte(`{"name":"x"}`))
	if w.Code != http.StatusNotFound || errorCode(t, w) != "not_found" {
		t.Fatalf("recycled update: status=%d error=%q", w.Code, errorCode(t, w))
	}
}

func TestRecycleRestore(t *testing.T) {
	recycleSvc, _ := newRecycleSvc(
		content.Row{ID: 1, Status: 1},
		content.Row{ID: 2, Status: 1},
	)
	api := NewRolesApi(newRoleManager(), recycleSvc, allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodPost, "/admin/roles/recycle", []byte(`{"ids":[1,2]}`))
	if w.Code != http.StatusOK {
		t.Fatalf("recycle status = %d (body=%s)", w.Code, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	if e.Data.(map[string]interface{})["updated"] != float64(2) {
		t.Fatalf("recycle updated = %#v, want 2", e.Data)
	}

	// idempotent: second recycle changes 0 rows.
	w = do(r, http.MethodPost, "/admin/roles/recycle", []byte(`{"ids":[1,2]}`))
	e = decodeEnvelope(t, w)
	if e.Data.(map[string]interface{})["updated"] != float64(0) {
		t.Fatalf("second recycle updated = %#v, want 0", e.Data)
	}

	w = do(r, http.MethodPost, "/admin/roles/restore", []byte(`{"ids":[1]}`))
	e = decodeEnvelope(t, w)
	if e.Data.(map[string]interface{})["updated"] != float64(1) {
		t.Fatalf("restore updated = %#v, want 1", e.Data)
	}
}

func TestDeleteRejectsWholeBatchWhenLive(t *testing.T) {
	at := fixedTime()
	recycled := at.Add(-time.Hour)
	recycleSvc, _ := newRecycleSvc(
		content.Row{ID: 1, Status: 1, RecycledAt: timePtr(recycled)},
		content.Row{ID: 2, Status: 1},
	)
	api := NewRolesApi(newRoleManager(), recycleSvc, allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodDelete, "/admin/roles", []byte(`{"ids":[1,2]}`))
	if w.Code != http.StatusUnprocessableEntity || errorCode(t, w) != "role_not_in_recycle" {
		t.Fatalf("delete live batch: status=%d error=%q (body=%s)", w.Code, errorCode(t, w), w.Body.String())
	}

	// All-or-nothing proof: deleting only the recycled row [1] now returns
	// deleted=1 — only possible if the rejected batch above left row 1 intact.
	w = do(r, http.MethodDelete, "/admin/roles", []byte(`{"ids":[1]}`))
	if w.Code != http.StatusOK {
		t.Fatalf("delete recycled only: status=%d (body=%s)", w.Code, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	if e.Data.(map[string]interface{})["deleted"] != float64(1) {
		t.Fatalf("deleted = %#v, want 1", e.Data)
	}
}

func TestPermissionDenied(t *testing.T) {
	// actor with only role.read (list+detail): create/recycle/delete must 403.
	readOnly := permissions.NewSet(roleListAction, roleDetailAction)
	api := NewRolesApi(newRoleManager(), emptyRecycleSvc(), staticActor{id: 1, set: readOnly})
	r := newRouter(api)

	w := do(r, http.MethodGet, "/admin/roles", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("allowed list status = %d", w.Code)
	}

	w = do(r, http.MethodPost, "/admin/roles", []byte(`{"vod_id":1,"name":"x"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("create status = %d, want 403", w.Code)
	}

	w = do(r, http.MethodPost, "/admin/roles/recycle", []byte(`{"ids":[1]}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("recycle status = %d, want 403", w.Code)
	}

	w = do(r, http.MethodDelete, "/admin/roles", []byte(`{"ids":[1]}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("delete status = %d, want 403", w.Code)
	}
}

func TestUnauthorizedAndNilActor(t *testing.T) {
	api := NewRolesApi(newRoleManager(), emptyRecycleSvc(), staticActor{err: errors.New("bad token")})
	r := newRouter(api)
	w := do(r, http.MethodGet, "/admin/roles", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("resolver error status = %d, want 401", w.Code)
	}

	api = NewRolesApi(newRoleManager(), emptyRecycleSvc(), nil)
	r = newRouter(api)
	w = do(r, http.MethodGet, "/admin/roles", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("nil actor status = %d, want 403", w.Code)
	}
}

func TestValidation(t *testing.T) {
	api := NewRolesApi(newRoleManager(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"unknown_write_key", http.MethodPost, "/admin/roles", `{"vod_id":1,"name":"x","bogus":1}`},
		{"i18n_unknown_field", http.MethodPost, "/admin/roles", `{"vod_id":1,"name":"x","i18n":{"en":{"bogus":"x"}}}`},
		{"pic_filter_unsupported", http.MethodGet, "/admin/roles?pic=empty", ""},
		{"wd_filter_unsupported", http.MethodGet, "/admin/roles?wd=x", ""},
		{"bad_page", http.MethodGet, "/admin/roles?page=0", ""},
		{"bad_per_page", http.MethodGet, "/admin/roles?per_page=101", ""},
		{"bad_vod_id", http.MethodGet, "/admin/roles?vod_id=0", ""},
		{"bad_vod_id_leading_zero", http.MethodGet, "/admin/roles?vod_id=01", ""},
		{"bad_status", http.MethodGet, "/admin/roles?status=2", ""},
		{"bad_recycle", http.MethodGet, "/admin/roles?recycle=2", ""},
		{"vod_id_wrong_type", http.MethodPost, "/admin/roles", `{"vod_id":"1","name":"x"}`},
		{"vod_id_float", http.MethodPost, "/admin/roles", `{"vod_id":1.5,"name":"x"}`},
		{"null_name", http.MethodPost, "/admin/roles", `{"vod_id":1,"name":null}`},
		{"bad_made_at", http.MethodPost, "/admin/roles", `{"vod_id":1,"name":"x","made_at":"not-a-date"}`},
		{"ids_not_list", http.MethodDelete, "/admin/roles", `{"ids":{}}`},
		{"ids_empty", http.MethodDelete, "/admin/roles", `{"ids":[]}`},
		{"ids_zero", http.MethodDelete, "/admin/roles", `{"ids":[0]}`},
		{"malformed_json", http.MethodPost, "/admin/roles", `not-json`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body []byte
			if tc.body != "" {
				body = []byte(tc.body)
			}
			w := do(r, tc.method, tc.path, body)
			if w.Code != http.StatusUnprocessableEntity || errorCode(t, w) != "validation_failed" {
				t.Fatalf("%s: status=%d error=%q, want 422 validation_failed (body=%s)", tc.name, w.Code, errorCode(t, w), w.Body.String())
			}
		})
	}
}

func TestNonNumericID404(t *testing.T) {
	api := NewRolesApi(newRoleManager(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)
	w := do(r, http.MethodGet, "/admin/roles/abc", nil)
	if w.Code != http.StatusNotFound || errorCode(t, w) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errorCode(t, w))
	}
}

// failingRoleService returns a fixed error from every CRUD method, to prove
// non-sentinel errors surface as 500 rather than being mis-mapped.
type failingRoleService struct{ err error }

func (f failingRoleService) List(context.Context, rolesvc.ListQuery) (*rolesvc.ListPage, error) {
	return nil, f.err
}
func (f failingRoleService) Detail(context.Context, uint32) (*rolesvc.Detail, error) {
	return nil, f.err
}
func (f failingRoleService) Create(context.Context, rolesvc.RoleInput) (*rolesvc.Role, error) {
	return nil, f.err
}
func (f failingRoleService) Update(context.Context, uint32, rolesvc.RoleInput) (*rolesvc.Role, error) {
	return nil, f.err
}

func TestStoreFailureIs500(t *testing.T) {
	boom := errors.New("store down")
	api := NewRolesApi(failingRoleService{err: boom}, emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)
	w := do(r, http.MethodGet, "/admin/roles", nil)
	if w.Code != http.StatusInternalServerError || errorCode(t, w) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errorCode(t, w))
	}
}
