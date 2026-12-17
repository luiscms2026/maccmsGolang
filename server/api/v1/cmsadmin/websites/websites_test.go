package websites

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/website"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/websiterepeat"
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

// failingCRUD returns a fixed error from every CRUD method, simulating a
// storage failure for the 500 mapping test.
type failingCRUD struct{ err error }

func (f failingCRUD) List(context.Context, website.Filter, int, int, string) (*website.ListResult, error) {
	return nil, f.err
}
func (f failingCRUD) Detail(context.Context, int32) (*website.Website, error) {
	return nil, f.err
}
func (f failingCRUD) Create(context.Context, website.Input) (*website.Website, error) {
	return nil, f.err
}
func (f failingCRUD) Update(context.Context, int32, website.Input) (*website.Website, error) {
	return nil, f.err
}

// ---- helpers ------------------------------------------------------------

var fixedTime = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

var (
	readSet    = permissions.NewSet(websiteListAction, websiteShowAction)
	createSet  = permissions.NewSet(websiteCreateAction)
	updateSet  = permissions.NewSet(websiteUpdateAction, websiteRecycleAction, websiteRestoreAction)
	deleteSet  = permissions.NewSet(websiteDeleteAction, websiteRepeatDeleteAction)
	allSet     = permissions.NewSet(permissions.Wildcard)
	recycledAt = time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
)

// newRepo returns a CRUD repository seeded with the given websites and the
// `type` rows the type_id validation reads. Type ids 1 and 2 belong to mid=11;
// type id 3 belongs to mid=1 (wrong module); id 99 does not exist.
func newRepo(seed ...website.Website) *website.MemRepo {
	repo := website.NewMemRepo(seed...)
	repo.SeedType(
		website.TypeRef{ID: 1, Mid: website.MID, Pid: 0},
		website.TypeRef{ID: 2, Mid: website.MID, Pid: 0},
		website.TypeRef{ID: 3, Mid: 1, Pid: 0},
	)
	return repo
}

func buildAPI(repo *website.MemRepo, recycle *content.MemoryStore, repeat *websiterepeat.MemoryStore, actor ActorResolver) *WebsitesApi {
	return NewWebsitesApi(
		website.NewManager(repo, func() time.Time { return fixedTime }),
		content.New(recycle),
		websiterepeat.New(repeat),
		actor,
	)
}

type fixture struct {
	api     *WebsitesApi
	repo    *website.MemRepo
	recycle *content.MemoryStore
	repeat  *websiterepeat.MemoryStore
}

// newFixture wires the three in-memory stores with an all-permitting actor.
func newFixture(crudSeed ...website.Website) *fixture {
	repo := newRepo(crudSeed...)
	recycle := content.NewMemoryStore()
	repeat := websiterepeat.NewMemoryStore()
	return &fixture{
		api:     buildAPI(repo, recycle, repeat, fakeActor{id: 1, set: allSet}),
		repo:    repo,
		recycle: recycle,
		repeat:  repeat,
	}
}

// newRecycleFixture wires a recycle store seeded with the given website rows.
func newRecycleFixture(seed ...content.Row) *fixture {
	repo := newRepo()
	recycle := content.NewMemoryStore()
	recycle.Add(content.Website.Name, seed...)
	repeat := websiterepeat.NewMemoryStore()
	return &fixture{
		api:     buildAPI(repo, recycle, repeat, fakeActor{id: 1, set: allSet}),
		repo:    repo,
		recycle: recycle,
		repeat:  repeat,
	}
}

// newRepeatFixture wires a repeat store seeded with the given rows.
func newRepeatFixture(seed ...websiterepeat.Row) *fixture {
	repo := newRepo()
	recycle := content.NewMemoryStore()
	repeat := websiterepeat.NewMemoryStore(seed...)
	return &fixture{
		api:     buildAPI(repo, recycle, repeat, fakeActor{id: 1, set: allSet}),
		repo:    repo,
		recycle: recycle,
		repeat:  repeat,
	}
}

func newRouter(api *WebsitesApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitWebsitesRouter(r.Group("/admin"), api)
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

// crudSeed is the shared three-website seed: id=2 is recycled.
func crudSeed() []website.Website {
	return []website.Website{
		{ID: 1, TypeID: 1, TypeID1: 0, Name: "alpha", En: "alpha", Status: website.StatusApproved, Sort: 1, Level: 1, IsLocked: 0, JumpURL: "https://alpha.example", UpdatedAt: fixedTime},
		{ID: 2, TypeID: 2, TypeID1: 0, Name: "beta", En: "beta", Status: website.StatusPending, Sort: 2, Level: 2, IsLocked: 1, UpdatedAt: fixedTime, RecycledAt: &recycledAt},
		{ID: 3, TypeID: 1, TypeID1: 0, Name: "gamma", En: "gamma", Status: website.StatusApproved, Sort: 3, Level: 3, IsLocked: 0, UpdatedAt: fixedTime},
	}
}

// ---- list ---------------------------------------------------------------

func TestListReturnsPaginatedWebsitesExcludingRecycled(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodGet, "/admin/websites", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v, want 2 (recycled id=2 excluded)", env.Data["items"])
	}
	pagination, ok := env.Data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination missing: %#v", env.Data)
	}
	if pagination["total"].(float64) != 2 || pagination["total_pages"].(float64) != 1 {
		t.Fatalf("pagination = %#v", pagination)
	}
}

func TestListRecycleParamIncludesRecycled(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodGet, "/admin/websites?recycle=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	items := env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("recycle=1 items = %#v, want exactly the recycled row", env.Data["items"])
	}
	if items[0].(map[string]any)["id"].(float64) != 2 {
		t.Fatalf("recycle=1 returned %#v, want id=2", items[0])
	}
}

func TestListFiltersByAuditStatus(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	// audit → website.status (0=待审, 1=已审).
	_, env := do(t, r, http.MethodGet, "/admin/websites?audit=1", "")
	items := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("audit=1 items = %#v, want 2 (id=1,3)", env.Data["items"])
	}
	for _, it := range items {
		if it.(map[string]any)["status"].(float64) != 1 {
			t.Fatalf("audit=1 leaked non-approved row %#v", it)
		}
	}

	_, env = do(t, r, http.MethodGet, "/admin/websites?audit=0", "")
	items = env.Data["items"].([]any)
	if len(items) != 0 {
		t.Fatalf("audit=0 items = %#v, want 0 (id=2 is recycled, not visible)", env.Data["items"])
	}
}

func TestListFiltersByLockedStatus(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	// status → website.is_locked (v11's confusingly-named `status` param).
	_, env := do(t, r, http.MethodGet, "/admin/websites?status=1", "")
	items := env.Data["items"].([]any)
	if len(items) != 0 {
		t.Fatalf("status=1 items = %#v, want 0 (only id=2 locked, and it is recycled)", env.Data["items"])
	}

	_, env = do(t, r, http.MethodGet, "/admin/websites?status=0", "")
	items = env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("status=0 items = %#v, want 2 (id=1,3)", env.Data["items"])
	}
}

func TestListInvalidQuery(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	for _, q := range []string{
		"page=0", "page=-1", "page=1.5", "page=abc",
		"per_page=0", "per_page=101",
		"order=bogus",
		"recycle=2", "recycle=abc",
		"repeat=2",
		"type_id=0", "type_id=65536", "type_id=01",
		"level=10", "level=abc",
		"status=2",
		"audit=2",
		"pic=bogus",
		"unknown=1",
	} {
		w, env := do(t, r, http.MethodGet, "/admin/websites?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d, want 422", q, w.Code)
		}
		if errData(env) != "validation_failed" {
			t.Fatalf("%s error = %q, want validation_failed", q, errData(env))
		}
	}
}

func TestListRequiresReadPermission(t *testing.T) {
	fx := newFixture(crudSeed()...)
	fx.api.actor = fakeActor{id: 1, set: permissions.NewSet()}
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodGet, "/admin/websites", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- show ---------------------------------------------------------------

func TestShowReturnsDetail(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodGet, "/admin/websites/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["id"].(float64) != 1 || env.Data["name"] != "alpha" {
		t.Fatalf("show data = %#v", env.Data)
	}
	if env.Data["pic_screenshot"] == nil {
		t.Fatalf("pic_screenshot should be [], got nil")
	}
	if env.Data["tags"] == nil || env.Data["classes"] == nil || env.Data["i18n"] == nil {
		t.Fatalf("deferred tags/classes/i18n should be empty containers, got %#v", env.Data)
	}
}

func TestShowNotFound(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	for _, path := range []string{"/admin/websites/999", "/admin/websites/abc", "/admin/websites/0"} {
		w, env := do(t, r, http.MethodGet, path, "")
		if w.Code != http.StatusNotFound || errData(env) != "not_found" {
			t.Fatalf("%s status=%d error=%q, want 404 not_found", path, w.Code, errData(env))
		}
	}
}

// ---- create -------------------------------------------------------------

func TestCreateSucceeds(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPost, "/admin/websites", `{"type_id":1,"name":"New Site","en":"new-site","status":1,"jump_url":"https://new.example"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["id"].(float64) <= 0 || env.Data["name"] != "New Site" || env.Data["en"] != "new-site" {
		t.Fatalf("create response = %#v", env.Data)
	}
	if env.Data["status"].(float64) != 1 {
		t.Fatalf("status = %v, want 1", env.Data["status"])
	}
	// Side effect: exactly one row persisted.
	found, err := fx.repo.Find(context.Background(), int32(env.Data["id"].(float64)))
	if err != nil || found == nil || found.Name != "New Site" {
		t.Fatalf("persisted row = %+v (err=%v), want New Site", found, err)
	}
}

func TestCreateInvalidType(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	// type_id=3 belongs to mid=1 (wrong module); type_id=99 does not exist.
	for _, body := range []string{
		`{"type_id":3,"name":"x"}`,
		`{"type_id":99,"name":"x"}`,
	} {
		w, env := do(t, r, http.MethodPost, "/admin/websites", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "website_type_invalid" {
			t.Fatalf("body %s: status=%d error=%q, want 422 website_type_invalid", body, w.Code, errData(env))
		}
	}
}

func TestCreateInvalidURLScheme(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	for _, body := range []string{
		`{"type_id":1,"name":"x","jump_url":"javascript:alert(1)"}`,
		`{"type_id":1,"name":"x","jump_url":"ftp://x.example"}`,
		`{"type_id":1,"name":"x","pic":"javascript:alert(1)"}`,
		`{"type_id":1,"name":"x","logo":"ftp://x.example"}`,
	} {
		w, env := do(t, r, http.MethodPost, "/admin/websites", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	// Rejection must not have written anything.
	if all, _, _ := fx.repo.List(context.Background(), website.Filter{}, 1, 100, "updated_at"); len(all) != 0 {
		t.Fatalf("rejected creates wrote %d rows, want 0", len(all))
	}
}

func TestCreateValidationFailed(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	cases := []string{
		`{}`,                                // missing name/type_id
		`{"name":"x"}`,                      // missing type_id
		`{"type_id":1}`,                     // missing name
		`{"type_id":1,"name":""}`,           // empty name
		`{"type_id":1,"name":"x","hits":7}`, // unknown read-only key
		`{"type_id":1.5,"name":"x"}`,        // fractional type_id
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/websites", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	if all, _, _ := fx.repo.List(context.Background(), website.Filter{}, 1, 100, "updated_at"); len(all) != 0 {
		t.Fatalf("rejected creates wrote %d rows, want 0", len(all))
	}
}

func TestCreateRequiresCreatePermission(t *testing.T) {
	fx := newFixture()
	fx.api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPost, "/admin/websites", `{"type_id":1,"name":"x"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- update -------------------------------------------------------------

func TestUpdateSucceeds(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPut, "/admin/websites/1", `{"name":"renamed"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["name"] != "renamed" || env.Data["en"] != "alpha" {
		t.Fatalf("update response = %#v (en should be kept)", env.Data)
	}
}

func TestUpdateRecycledRowNotFound(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPut, "/admin/websites/2", `{"name":"x"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestUpdateUnknownID(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPut, "/admin/websites/999", `{"name":"x"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

// ---- recycle / restore --------------------------------------------------

func TestRecycleMovesRowsToRecycleBin(t *testing.T) {
	fx := newRecycleFixture(
		content.Row{ID: 1, Status: 1},
		content.Row{ID: 2, Status: 1},
		content.Row{ID: 3, Status: 1, RecycledAt: &recycledAt},
	)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPost, "/admin/websites/recycle", `{"ids":[1,2,3]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["updated"].(float64) != 2 {
		t.Fatalf("updated = %v, want 2 (id=3 already recycled)", env.Data["updated"])
	}
}

func TestRestoreClearsRecycleBin(t *testing.T) {
	fx := newRecycleFixture(
		content.Row{ID: 1, Status: 1, RecycledAt: &recycledAt},
		content.Row{ID: 2, Status: 1, RecycledAt: &recycledAt},
		content.Row{ID: 3, Status: 1},
	)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPost, "/admin/websites/restore", `{"ids":[1,2,3]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["updated"].(float64) != 2 {
		t.Fatalf("updated = %v, want 2 (id=3 not recycled)", env.Data["updated"])
	}
}

// ---- delete -------------------------------------------------------------

func TestDeleteRemovesRecycledRows(t *testing.T) {
	fx := newRecycleFixture(
		content.Row{ID: 1, Status: 1, RecycledAt: &recycledAt},
		content.Row{ID: 2, Status: 1, RecycledAt: &recycledAt},
	)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodDelete, "/admin/websites", `{"ids":[1,2]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["deleted"].(float64) != 2 {
		t.Fatalf("deleted = %v, want 2", env.Data["deleted"])
	}
}

func TestDeleteRejectsLiveRow(t *testing.T) {
	fx := newRecycleFixture(
		content.Row{ID: 1, Status: 1, RecycledAt: &recycledAt},
		content.Row{ID: 2, Status: 1}, // live (not recycled)
	)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodDelete, "/admin/websites", `{"ids":[1,2]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "website_not_in_recycle" {
		t.Fatalf("status=%d error=%q, want 422 website_not_in_recycle", w.Code, errData(env))
	}
}

func TestDeleteInvalidInput(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	for _, body := range []string{
		`{}`,            // missing ids
		`{"ids":[]}`,    // empty
		`{"ids":"x"}`,   // non-list
		`{"ids":[0]}`,   // non-positive
		`{"ids":[1.5]}`, // fractional
		`{"ids":["1"]}`, // string element
	} {
		w, env := do(t, r, http.MethodDelete, "/admin/websites", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
}

// ---- repeat/delete ------------------------------------------------------

func TestRepeatDeleteKeepsMinID(t *testing.T) {
	fx := newRepeatFixture(
		websiterepeat.Row{ID: 1, Name: "alpha", TypeID: 1},
		websiterepeat.Row{ID: 2, Name: "alpha", TypeID: 1},
		websiterepeat.Row{ID: 3, Name: "beta", TypeID: 1},
	)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPost, "/admin/websites/repeat/delete", `{"retain":"min"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["deleted"].(float64) != 1 || env.Data["groups"].(float64) != 1 {
		t.Fatalf("repeat/delete min = %#v, want {deleted:1 groups:1}", env.Data)
	}
	// id=2 (max) physically deleted, id=1 (min) kept.
	if remaining, _ := fx.repeat.NonRecycled(context.Background()); len(remaining) != 2 {
		t.Fatalf("remaining rows = %#v, want 2 (id=1,3)", remaining)
	}
}

func TestRepeatDeleteKeepsMaxID(t *testing.T) {
	fx := newRepeatFixture(
		websiterepeat.Row{ID: 1, Name: "alpha", TypeID: 1},
		websiterepeat.Row{ID: 2, Name: "alpha", TypeID: 1},
		websiterepeat.Row{ID: 3, Name: "beta", TypeID: 1},
	)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPost, "/admin/websites/repeat/delete", `{"retain":"max"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["deleted"].(float64) != 1 || env.Data["groups"].(float64) != 1 {
		t.Fatalf("repeat/delete max = %#v, want {deleted:1 groups:1}", env.Data)
	}
	// id=1 (min) physically deleted, id=2 (max) kept.
	remaining, _ := fx.repeat.NonRecycled(context.Background())
	for _, r := range remaining {
		if r.ID == 1 {
			t.Fatalf("min id=1 should have been deleted, remaining = %#v", remaining)
		}
	}
}

func TestRepeatDeleteInvalidRetain(t *testing.T) {
	fx := newRepeatFixture()
	r := newRouter(fx.api)

	for _, body := range []string{
		`{"retain":"bogus"}`,         // not min/max
		`{"retain":123}`,             // non-string
		`{}`,                         // missing retain
		`{"retain":"min","extra":1}`, // unknown key
		`{"other":"min"}`,            // wrong key
	} {
		w, env := do(t, r, http.MethodPost, "/admin/websites/repeat/delete", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
}

func TestRepeatDeleteRequiresDeletePermission(t *testing.T) {
	fx := newRepeatFixture()
	fx.api.actor = fakeActor{id: 1, set: updateSet}
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPost, "/admin/websites/repeat/delete", `{"retain":"min"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- error mapping / auth -----------------------------------------------

func TestStorageFailureMapsTo500(t *testing.T) {
	api := NewWebsitesApi(
		failingCRUD{err: errors.New("boom")},
		content.New(content.NewMemoryStore()),
		websiterepeat.New(websiterepeat.NewMemoryStore()),
		fakeActor{id: 1, set: allSet},
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/websites", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errData(env))
	}
}

func TestUnauthenticated(t *testing.T) {
	fx := newFixture()
	fx.api.actor = fakeActor{id: 0, set: nil, err: errors.New("no token")}
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodGet, "/admin/websites", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errData(env))
	}
}

func TestNilActorDeniesEverything(t *testing.T) {
	fx := newFixture()
	fx.api.actor = nil
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodGet, "/admin/websites", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}
