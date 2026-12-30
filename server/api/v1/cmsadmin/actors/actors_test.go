package actors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	actorsvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/actor"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// ——— fakes ———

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

// failingActorService returns a fixed error from every method, simulating a
// store-level sentinel or a storage failure for the error-mapping tests.
type failingActorService struct{ err error }

func (fake failingActorService) Batch(context.Context, []int32, map[string]any) (content.BatchResult, error) {
	return content.BatchResult{}, fake.err
}

func (f failingActorService) List(context.Context, actorsvc.Filter, actorsvc.Query) ([]actorsvc.ListItem, int64, error) {
	return nil, 0, f.err
}
func (f failingActorService) Detail(context.Context, int32) (*actorsvc.Actor, error) {
	return nil, f.err
}
func (f failingActorService) Create(context.Context, actorsvc.Input) (*actorsvc.Actor, error) {
	return nil, f.err
}
func (f failingActorService) Update(context.Context, int32, actorsvc.Input) (*actorsvc.Actor, error) {
	return nil, f.err
}

// ——— helpers ———

var (
	readSet   = permissions.NewSet(actorListAction, actorDetailAction)
	createSet = permissions.NewSet(actorCreateAction)
	updateSet = permissions.NewSet(actorUpdateAction, actorRecycleAction, actorRestoreAction, permissions.ContentBatchAction("actors"))
	deleteSet = permissions.NewSet(actorDeleteAction)
	allSet    = permissions.NewSet(permissions.Wildcard)
)

func fixedNow() time.Time {
	return time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)
}

func at(t time.Time) *time.Time { return &t }

// typeLookup builds a synthetic actor.TypeLookup from an id -> TypeRef table.
func typeLookup(rows map[int32]actorsvc.TypeRef) actorsvc.TypeLookup {
	return func(_ context.Context, id int32) (*actorsvc.TypeRef, error) {
		t, ok := rows[id]
		if !ok {
			return nil, nil
		}
		return &t, nil
	}
}

// validTypes is a synthetic `type` catalogue with actor (mid=8) categories and
// one non-actor category (mid=1) for the wrong-mid negative case.
func validTypes() map[int32]actorsvc.TypeRef {
	return map[int32]actorsvc.TypeRef{
		1: {ID: 1, Mid: actorsvc.MID, Pid: 0},
		2: {ID: 2, Mid: actorsvc.MID, Pid: 1},
		3: {ID: 3, Mid: 1, Pid: 0}, // a vod category, not actor
	}
}

// harness wires the adapter over a real actor manager (in-memory store, type
// lookup wired) and a real recycle-bin service (in-memory store), both seeded
// from synthetic rows.
type harness struct {
	api     *ActorsApi
	actors  *actorsvc.MemoryStore
	recycle *content.MemoryStore
	router  *gin.Engine
}

func newHarness(actorSeed []actorsvc.Actor, recycleSeed []content.Row) *harness {
	astore := actorsvc.NewMemoryStore(actorSeed...)
	asvc := actorsvc.NewManager(astore, actorsvc.WithNow(fixedNow), actorsvc.WithTypes(typeLookup(validTypes())))
	cstore := content.NewMemoryStore()
	cstore.Add("actor", recycleSeed...)
	csvc := content.New(cstore)
	return newHarnessWith(NewActorsApi(asvc, csvc, fakeActor{id: 1, set: allSet}), astore, cstore)
}

func newHarnessWith(api *ActorsApi, astore *actorsvc.MemoryStore, cstore *content.MemoryStore) *harness {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitActorsRouter(r.Group("/admin"), api)
	return &harness{api: api, actors: astore, recycle: cstore, router: r}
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

func listItems(t *testing.T, env envelope) []any {
	t.Helper()
	items, ok := env.Data["items"].([]any)
	if !ok {
		t.Fatalf("items missing or wrong type: %#v", env.Data)
	}
	return items
}

func pagination(env envelope) map[string]any {
	p, _ := env.Data["pagination"].(map[string]any)
	return p
}

func itemID(m map[string]any) int32 {
	if m == nil || m["id"] == nil {
		return 0
	}
	return int32(m["id"].(float64))
}

// ——— permission gate ———

func TestListUnauthenticated(t *testing.T) {
	api := NewActorsApi(failingActorService{}, content.New(content.NewMemoryStore()), fakeActor{id: 1, set: allSet, err: context.DeadlineExceeded})
	h := newHarnessWith(api, actorsvc.NewMemoryStore(), content.NewMemoryStore())
	w, env := do(t, h.router, http.MethodGet, "/admin/actors", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("got %d/%q, want 401/unauthorized", w.Code, errData(env))
	}
}

func TestCreateForbiddenWithoutPermission(t *testing.T) {
	api := NewActorsApi(failingActorService{}, content.New(content.NewMemoryStore()), fakeActor{id: 1, set: readSet})
	h := newHarnessWith(api, actorsvc.NewMemoryStore(), content.NewMemoryStore())
	w, env := do(t, h.router, http.MethodPost, "/admin/actors", `{"type_id":1,"name":"x"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("got %d/%q, want 403/forbidden", w.Code, errData(env))
	}
}

func TestDeleteForbiddenWithoutPermission(t *testing.T) {
	api := NewActorsApi(failingActorService{}, content.New(content.NewMemoryStore()), fakeActor{id: 1, set: updateSet})
	h := newHarnessWith(api, actorsvc.NewMemoryStore(), content.NewMemoryStore())
	w, env := do(t, h.router, http.MethodDelete, "/admin/actors", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("got %d/%q, want 403/forbidden", w.Code, errData(env))
	}
}

// ——— list ———

// TestListExcludesRecycledRows is the acceptance case "List 不含已回收行": the
// default list must not contain recycle-bin rows.
func TestListExcludesRecycledRows(t *testing.T) {
	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	h := newHarness([]actorsvc.Actor{
		{ID: 1, Name: "live-a", Status: 1, UpdatedAt: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)},
		{ID: 2, Name: "live-b", Status: 1, UpdatedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)},
		{ID: 3, Name: "recycled", Status: 1, UpdatedAt: time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC), RecycledAt: at(recycledAt)},
	}, nil)

	w, env := do(t, h.router, http.MethodGet, "/admin/actors", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list status=%d env=%+v", w.Code, env)
	}
	items := listItems(t, env)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2 (recycled excluded)", len(items))
	}
	for _, it := range items {
		m := it.(map[string]any)
		if m["recycled_at"] != nil {
			t.Fatalf("list returned a recycled row: %v", m)
		}
	}
	// Default order: updated_at DESC, id DESC → [2, 1].
	if first := itemID(items[0].(map[string]any)); first != 2 {
		t.Fatalf("first id = %d, want 2", first)
	}
	// pagination present with total.
	if p := pagination(env); p == nil || p["total"].(float64) != 2 || p["per_page"].(float64) != 20 {
		t.Fatalf("pagination = %#v, want total=2 per_page=20", p)
	}
}

func TestListRecycleDimension(t *testing.T) {
	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	h := newHarness([]actorsvc.Actor{
		{ID: 1, Name: "live", Status: 1, UpdatedAt: fixedNow()},
		{ID: 3, Name: "recycled", Status: 1, UpdatedAt: fixedNow(), RecycledAt: at(recycledAt)},
	}, nil)

	w, env := do(t, h.router, http.MethodGet, "/admin/actors?recycle=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	items := listItems(t, env)
	if len(items) != 1 || itemID(items[0].(map[string]any)) != 3 {
		t.Fatalf("recycle=1 items = %#v, want only id 3", items)
	}
}

func TestListFilters(t *testing.T) {
	h := newHarness([]actorsvc.Actor{
		{ID: 1, Name: "alpha", En: "alpha-en", Status: 1, Level: 2, UpdatedAt: fixedNow()},
		{ID: 2, Name: "beta", Status: 0, Level: 3, Pic: "https://x/b.jpg", UpdatedAt: fixedNow().Add(time.Minute)},
	}, nil)

	// status=1 → only alpha.
	w, env := do(t, h.router, http.MethodGet, "/admin/actors?status=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	items := listItems(t, env)
	if len(items) != 1 || itemID(items[0].(map[string]any)) != 1 {
		t.Fatalf("status=1 items = %#v, want [1]", items)
	}

	// wd=ALPHA → only alpha (case-insensitive substring).
	w, env = do(t, h.router, http.MethodGet, "/admin/actors?wd=ALPHA", "")
	items = listItems(t, env)
	if len(items) != 1 || itemID(items[0].(map[string]any)) != 1 {
		t.Fatalf("wd=ALPHA items = %#v, want [1]", items)
	}

	// pic=empty → only alpha (beta has a pic).
	w, env = do(t, h.router, http.MethodGet, "/admin/actors?pic=empty", "")
	items = listItems(t, env)
	if len(items) != 1 || itemID(items[0].(map[string]any)) != 1 {
		t.Fatalf("pic=empty items = %#v, want [1]", items)
	}
}

func TestListRejectsUnknownQueryKey(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodGet, "/admin/actors?order=id", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

func TestListRejectsUnsupportedPicFilter(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodGet, "/admin/actors?pic=bogus", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

func TestListRejectsBadRecycle(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodGet, "/admin/actors?recycle=2", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

// ——— detail ———

func TestDetailNotFound(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodGet, "/admin/actors/99", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("got %d/%q, want 404/not_found", w.Code, errData(env))
	}
}

func TestDetailReadsRecycledRow(t *testing.T) {
	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	h := newHarness([]actorsvc.Actor{{ID: 5, Name: "r", Status: 1, UpdatedAt: fixedNow(), RecycledAt: at(recycledAt)}}, nil)
	w, env := do(t, h.router, http.MethodGet, "/admin/actors/5", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (recycled still readable)", w.Code)
	}
	m := env.Data
	if m["id"].(float64) != 5 || m["recycled_at"] == nil {
		t.Fatalf("detail = %#v, want id 5 with recycled_at set", m)
	}
}

// ——— create ———

func TestCreateSuccess(t *testing.T) {
	h := newHarness(nil, nil)
	body := `{"type_id":2,"name":"  张三  ","en":"zhangsan","alias":"阿三","sex":"女","level":3,"status":1}`
	w, env := do(t, h.router, http.MethodPost, "/admin/actors", body)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create status=%d env=%+v", w.Code, env)
	}
	m := env.Data
	if m["name"] != "张三" || m["type_id"].(float64) != 2 || m["type_id_1"].(float64) != 1 {
		t.Fatalf("create detail = %#v", m)
	}
	if m["alias"] != "阿三" || m["sex"] != "女" || m["level"].(float64) != 3 || m["status"].(float64) != 1 {
		t.Fatalf("create fields = %#v", m)
	}
	// letter derived from en "zhangsan" -> "Z".
	if m["letter"] != "Z" {
		t.Fatalf("create letter = %#v, want Z", m["letter"])
	}
}

// TestCreateNonexistentTypeID is the acceptance case "Create 引用不存在 type_id
// → 422": a type_id that does not hit the `type` table maps to
// actor_type_invalid.
func TestCreateNonexistentTypeID(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPost, "/admin/actors", `{"type_id":999,"name":"x"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "actor_type_invalid" {
		t.Fatalf("got %d/%q, want 422/actor_type_invalid", w.Code, errData(env))
	}
}

func TestCreateWrongMidTypeID(t *testing.T) {
	h := newHarness(nil, nil)
	// type 3 exists but is a vod category (mid=1), not actor.
	w, env := do(t, h.router, http.MethodPost, "/admin/actors", `{"type_id":3,"name":"x"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "actor_type_invalid" {
		t.Fatalf("got %d/%q, want 422/actor_type_invalid", w.Code, errData(env))
	}
}

func TestCreateMissingTypeID(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPost, "/admin/actors", `{"name":"x"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

func TestCreateEmptyName(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPost, "/admin/actors", `{"type_id":1,"name":"   "}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

func TestCreateRejectsUnknownField(t *testing.T) {
	h := newHarness(nil, nil)
	// a genuinely unknown key must be rejected rather than silently dropped.
	w, env := do(t, h.router, http.MethodPost, "/admin/actors", `{"type_id":1,"name":"x","nonsense":["a"]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

func TestCreateAcceptsTagsClassesI18n(t *testing.T) {
	h := newHarness(nil, nil)
	// tags/classes/i18n are valid v11 keys and must now be accepted.
	w, env := do(t, h.router, http.MethodPost, "/admin/actors", `{"type_id":1,"name":"x","tags":["a"],"classes":["b"],"i18n":{"en":{"name":"X"}}}`)
	if w.Code == http.StatusUnprocessableEntity {
		t.Fatalf("tags/classes/i18n must be accepted, got 422: %v", env)
	}
}

func TestCreateRejectsInvalidI18n(t *testing.T) {
	h := newHarness(nil, nil)
	cases := []string{
		`{"type_id":1,"name":"x","i18n":{"zh-Hans":{"name":"X"}}}`, // default lang
		`{"type_id":1,"name":"x","i18n":{"en":{"bogus":"X"}}}`,     // unknown field
		`{"type_id":1,"name":"x","i18n":{"xx":{"name":"X"}}}`,      // unsupported lang
		`{"type_id":1,"name":"x","i18n":{"en":{"name":42}}}`,       // non-string
		`{"type_id":1,"name":"x","tags":["a","b","c"]}`,            // (valid, tags ≤ 50)
	}
	for i, body := range cases {
		w, _ := do(t, h.router, http.MethodPost, "/admin/actors", body)
		if i == 4 {
			if w.Code == http.StatusUnprocessableEntity {
				t.Fatalf("case %d tags must be accepted, got 422", i)
			}
			continue
		}
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("case %d got %d, want 422", i, w.Code)
		}
	}
}

func TestCreateRejectsNonIntegerTypeID(t *testing.T) {
	h := newHarness(nil, nil)
	// type_id as a string must be rejected (v11 strict JSON int).
	w, env := do(t, h.router, http.MethodPost, "/admin/actors", `{"type_id":"1","name":"x"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

// ——— update ———

func TestUpdateSuccessAndIdempotent(t *testing.T) {
	h := newHarness([]actorsvc.Actor{{ID: 4, TypeID: 1, TypeID1: 0, Name: "old", En: "old", Status: 1, UpdatedAt: fixedNow()}}, nil)
	w, env := do(t, h.router, http.MethodPut, "/admin/actors/4", `{"name":"new","status":1}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("update status=%d env=%+v", w.Code, env)
	}
	m := env.Data
	if m["name"] != "new" || m["status"].(float64) != 1 {
		t.Fatalf("update detail = %#v", m)
	}
	if m["type_id"].(float64) != 1 || m["en"] != "old" {
		t.Fatalf("update must keep unsubmitted fields: %#v", m)
	}

	// Re-applying the same patch is idempotent.
	w, env = do(t, h.router, http.MethodPut, "/admin/actors/4", `{"name":"new","status":1}`)
	if w.Code != http.StatusOK || env.Data["name"] != "new" {
		t.Fatalf("update replay status=%d data=%#v", w.Code, env.Data)
	}
}

func TestUpdateNotFound(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPut, "/admin/actors/99", `{"name":"x"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("got %d/%q, want 404/not_found", w.Code, errData(env))
	}
}

func TestUpdateRecycledNotFound(t *testing.T) {
	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	h := newHarness([]actorsvc.Actor{{ID: 7, TypeID: 1, TypeID1: 0, Name: "r", UpdatedAt: fixedNow(), RecycledAt: at(recycledAt)}}, nil)
	w, env := do(t, h.router, http.MethodPut, "/admin/actors/7", `{"name":"x"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("got %d/%q, want 404/not_found", w.Code, errData(env))
	}
}

func TestUpdateInvalidType(t *testing.T) {
	h := newHarness([]actorsvc.Actor{{ID: 8, TypeID: 1, TypeID1: 0, Name: "m", UpdatedAt: fixedNow()}}, nil)
	w, env := do(t, h.router, http.MethodPut, "/admin/actors/8", `{"type_id":999}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "actor_type_invalid" {
		t.Fatalf("got %d/%q, want 422/actor_type_invalid", w.Code, errData(env))
	}
}

// ——— recycle / restore ———

func TestRecycleRestoreRoundTrip(t *testing.T) {
	h := newHarness(nil, []content.Row{{ID: 1, Status: 1}, {ID: 2, Status: 1}})

	w, env := do(t, h.router, http.MethodPost, "/admin/actors/recycle", `{"ids":[1,2]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("recycle status = %d", w.Code)
	}
	if env.Data["updated"].(float64) != 2 {
		t.Fatalf("recycle updated = %#v, want 2", env.Data["updated"])
	}

	// Idempotent: a second recycle over the same ids changes nothing.
	w, env = do(t, h.router, http.MethodPost, "/admin/actors/recycle", `{"ids":[1,2]}`)
	if env.Data["updated"].(float64) != 0 {
		t.Fatalf("recycle replay updated = %#v, want 0", env.Data["updated"])
	}

	w, env = do(t, h.router, http.MethodPost, "/admin/actors/restore", `{"ids":[1]}`)
	if env.Data["updated"].(float64) != 1 {
		t.Fatalf("restore updated = %#v, want 1", env.Data["updated"])
	}
}

// TestRestoreIdempotent is the acceptance case "restore 幂等": restoring an
// already-visible id changes zero rows.
func TestRestoreIdempotent(t *testing.T) {
	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	h := newHarness(nil, []content.Row{
		{ID: 1, Status: 1, RecycledAt: at(recycledAt)},
		{ID: 2, Status: 1},
	})

	w, env := do(t, h.router, http.MethodPost, "/admin/actors/restore", `{"ids":[1]}`)
	if w.Code != http.StatusOK || env.Data["updated"].(float64) != 1 {
		t.Fatalf("restore status=%d updated=%#v, want 1", w.Code, env.Data["updated"])
	}
	w, env = do(t, h.router, http.MethodPost, "/admin/actors/restore", `{"ids":[1]}`)
	if env.Data["updated"].(float64) != 0 {
		t.Fatalf("restore replay updated = %#v, want 0", env.Data["updated"])
	}
	w, env = do(t, h.router, http.MethodPost, "/admin/actors/restore", `{"ids":[2]}`)
	if env.Data["updated"].(float64) != 0 {
		t.Fatalf("restore visible updated = %#v, want 0", env.Data["updated"])
	}
}

func TestRecycleRejectsBadIDs(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPost, "/admin/actors/recycle", `{"ids":[]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
	w, env = do(t, h.router, http.MethodPost, "/admin/actors/recycle", `{"ids":"1"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed (ids not a list)", w.Code, errData(env))
	}
}

// ——— delete ———

func TestDeleteRecycledOnly(t *testing.T) {
	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	h := newHarness(nil, []content.Row{
		{ID: 1, Status: 1, RecycledAt: at(recycledAt)},
		{ID: 2, Status: 1},
	})

	// A live row among ids → 422 actor_not_in_recycle, nothing deleted.
	w, env := do(t, h.router, http.MethodDelete, "/admin/actors", `{"ids":[1,2]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "actor_not_in_recycle" {
		t.Fatalf("got %d/%q, want 422/actor_not_in_recycle", w.Code, errData(env))
	}

	// Only the recycled id → deleted=1.
	w, env = do(t, h.router, http.MethodDelete, "/admin/actors", `{"ids":[1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("delete status = %d", w.Code)
	}
	if env.Data["deleted"].(float64) != 1 {
		t.Fatalf("deleted = %#v, want 1", env.Data["deleted"])
	}
}

// ——— error mapping (500) ———

func TestInternalErrorOnUnknownError(t *testing.T) {
	api := NewActorsApi(failingActorService{err: context.DeadlineExceeded}, content.New(content.NewMemoryStore()), fakeActor{id: 1, set: allSet})
	h := newHarnessWith(api, actorsvc.NewMemoryStore(), content.NewMemoryStore())
	w, env := do(t, h.router, http.MethodGet, "/admin/actors", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("got %d/%q, want 500/internal_error", w.Code, errData(env))
	}
}
