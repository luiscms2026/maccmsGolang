package topics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/topic"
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

func (f failingCRUD) List(context.Context, topic.Filter, int, int) (*topic.ListResult, error) {
	return nil, f.err
}
func (f failingCRUD) Detail(context.Context, int32) (*topic.Detail, error) {
	return nil, f.err
}
func (f failingCRUD) Create(context.Context, topic.Input) (*topic.Detail, error) {
	return nil, f.err
}
func (f failingCRUD) Update(context.Context, int32, topic.Input) (*topic.Detail, error) {
	return nil, f.err
}

// ---- helpers ------------------------------------------------------------

var fixedTime = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

var (
	readSet    = permissions.NewSet(topicListAction, topicDetailAction)
	createSet  = permissions.NewSet(topicCreateAction)
	updateSet  = permissions.NewSet(topicUpdateAction, topicRecycleAction, topicRestoreAction)
	deleteSet  = permissions.NewSet(topicDeleteAction)
	allSet     = permissions.NewSet(permissions.Wildcard)
	recycledAt = time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
)

// relationExists is a synthetic RelationExists hook that reports exactly the
// dst_ids present in the map as existing (regardless of dst_mid).
func relationExists(ids map[int32]bool) topic.RelationExists {
	return func(_ context.Context, _ int8, dstID int32) (bool, error) {
		return ids[dstID], nil
	}
}

// buildAPI wires the topic CRUD manager (with the given relation-existence
// hook) plus the shared recycle-bin service onto one adapter.
func buildAPI(store *topic.MemoryStore, recycle *content.MemoryStore, exists topic.RelationExists, actor ActorResolver) *TopicsApi {
	var m *topic.Manager
	if exists != nil {
		m = topic.NewManagerWithExists(store, func() time.Time { return fixedTime }, exists)
	} else {
		m = topic.NewManager(store, func() time.Time { return fixedTime })
	}
	return NewTopicsApi(m, content.New(recycle), actor)
}

type fixture struct {
	api     *TopicsApi
	crud    *topic.MemoryStore
	recycle *content.MemoryStore
}

// newFixture wires the in-memory CRUD + recycle stores with an all-permitting
// actor and no relation-existence hook.
func newFixture(crudSeed ...topic.Topic) *fixture {
	crud := topic.NewMemoryStore(crudSeed...)
	recycle := content.NewMemoryStore()
	return &fixture{
		api:     buildAPI(crud, recycle, nil, fakeActor{id: 1, set: allSet}),
		crud:    crud,
		recycle: recycle,
	}
}

// newExistsFixture wires the CRUD manager with a relation-existence hook
// reporting the given ids as existing.
func newExistsFixture(existing map[int32]bool, crudSeed ...topic.Topic) *fixture {
	crud := topic.NewMemoryStore(crudSeed...)
	recycle := content.NewMemoryStore()
	return &fixture{
		api:     buildAPI(crud, recycle, relationExists(existing), fakeActor{id: 1, set: allSet}),
		crud:    crud,
		recycle: recycle,
	}
}

// newRecycleFixture wires a recycle store seeded with the given topic rows.
func newRecycleFixture(seed ...content.Row) *fixture {
	crud := topic.NewMemoryStore()
	recycle := content.NewMemoryStore()
	recycle.Add(content.Topic.Name, seed...)
	return &fixture{
		api:     buildAPI(crud, recycle, nil, fakeActor{id: 1, set: allSet}),
		crud:    crud,
		recycle: recycle,
	}
}

func newRouter(api *TopicsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitTopicsRouter(r.Group("/admin"), api)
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

// crudSeed is the shared three-topic seed: id=2 is recycled.
func crudSeed() []topic.Topic {
	return []topic.Topic{
		{ID: 1, Name: "alpha", En: "alpha", Status: 1, Sort: 1, Level: 1, Hits: 10, UpdatedAt: fixedTime},
		{ID: 2, Name: "beta", En: "beta", Status: 1, Sort: 2, Level: 2, Hits: 20, UpdatedAt: fixedTime, RecycledAt: &recycledAt},
		{ID: 3, Name: "gamma", En: "gamma", Status: 0, Sort: 3, Level: 3, Hits: 30, UpdatedAt: fixedTime},
	}
}

// ---- list ---------------------------------------------------------------

func TestListExcludesRecycled(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodGet, "/admin/topics", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v, want 2 (recycled id=2 excluded)", env.Data["items"])
	}
	for _, it := range items {
		if it.(map[string]any)["id"].(float64) == 2 {
			t.Fatalf("list leaked recycled id=2: %#v", it)
		}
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

	w, env := do(t, r, http.MethodGet, "/admin/topics?recycle=1", "")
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

func TestListFiltersByStatus(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	_, env := do(t, r, http.MethodGet, "/admin/topics?status=1", "")
	items := env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("status=1 items = %#v, want 1 (id=1; id=2 recycled)", env.Data["items"])
	}
	if items[0].(map[string]any)["id"].(float64) != 1 {
		t.Fatalf("status=1 returned %#v, want id=1", items[0])
	}

	_, env = do(t, r, http.MethodGet, "/admin/topics?status=0", "")
	items = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"].(float64) != 3 {
		t.Fatalf("status=0 items = %#v, want [id=3]", env.Data["items"])
	}
}

func TestListFiltersByWd(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	_, env := do(t, r, http.MethodGet, "/admin/topics?wd=alpha", "")
	items := env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"].(float64) != 1 {
		t.Fatalf("wd=alpha items = %#v, want [id=1]", env.Data["items"])
	}
}

func TestListInvalidQuery(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	for _, q := range []string{
		"page=0", "page=-1", "page=1.5", "page=abc",
		"per_page=0", "per_page=101", "per_page=abc",
		"recycle=2", "recycle=abc",
		"status=2", "status=01", "status=abc",
		"order=updated_at", // topic list has no order param
		"repeat=1",         // topic list has no repeat param
		"type_id=1",        // topic has no type_id column
		"unknown=1",
	} {
		w, env := do(t, r, http.MethodGet, "/admin/topics?"+q, "")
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

	w, env := do(t, r, http.MethodGet, "/admin/topics", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- show ---------------------------------------------------------------

func TestShowReturnsDetailWithRelations(t *testing.T) {
	crud := topic.NewMemoryStore(topic.Topic{ID: 7, Name: "x", En: "x", UpdatedAt: fixedTime})
	crud.SeedRelations(7,
		topic.Relation{DstMid: 2, DstID: 10, Sort: 1},
		topic.Relation{DstMid: 1, DstID: 5, Sort: 0},
	)
	recycle := content.NewMemoryStore()
	api := buildAPI(crud, recycle, nil, fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/topics/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["id"].(float64) != 7 || env.Data["name"] != "x" {
		t.Fatalf("show data = %#v", env.Data)
	}
	rels, ok := env.Data["relations"].([]any)
	if !ok || len(rels) != 2 {
		t.Fatalf("relations = %#v, want 2 sorted", env.Data["relations"])
	}
	first := rels[0].(map[string]any)
	if first["dst_mid"].(float64) != 1 || first["dst_id"].(float64) != 5 {
		t.Fatalf("relations[0] = %#v, want {dst_mid:1,dst_id:5}", first)
	}
	if env.Data["tags"] == nil || env.Data["i18n"] == nil || env.Data["extend"] == nil {
		t.Fatalf("deferred tags/i18n/extend should be empty containers, got %#v", env.Data)
	}
}

func TestShowNotFound(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	for _, path := range []string{"/admin/topics/999", "/admin/topics/abc", "/admin/topics/0", "/admin/topics/-1"} {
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

	w, env := do(t, r, http.MethodPost, "/admin/topics", `{"name":" 专题A ","en":"topic-a","status":1,"level":2}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["id"].(float64) <= 0 || env.Data["name"] != "专题A" || env.Data["en"] != "topic-a" {
		t.Fatalf("create response = %#v", env.Data)
	}
	if env.Data["status"].(float64) != 1 {
		t.Fatalf("status = %v, want 1", env.Data["status"])
	}
	// Side effect: exactly one row persisted.
	found, err := fx.crud.Find(context.Background(), int32(env.Data["id"].(float64)))
	if err != nil || found == nil || found.Name != "专题A" {
		t.Fatalf("persisted row = %+v (err=%v), want 专题A", found, err)
	}
}

// TestCreateRejectsTypeID covers the acceptance "Create 引用不存在 type_id →
// 422": topic has no type_id column (v10 专题没有分类), so submitting one is
// an unknown key and the service rejects it with validation_failed (v11
// TopicService::assertNoUnknownKeys).
func TestCreateRejectsTypeID(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	for _, body := range []string{
		`{"name":"x","type_id":7}`,
		`{"name":"x","type_id":99}`,
		`{"name":"x","type_id_1":1}`,
		`{"name":"x","classes":[1]}`,
	} {
		w, env := do(t, r, http.MethodPost, "/admin/topics", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	// Rejection must not have written anything.
	if got, _, _ := fx.crud.List(context.Background(), topic.Filter{}, 1, 100); len(got) != 0 {
		t.Fatalf("rejected creates wrote %d rows, want 0", len(got))
	}
}

func TestCreateRejectsNonexistentRelationTarget(t *testing.T) {
	fx := newExistsFixture(map[int32]bool{5: true})
	r := newRouter(fx.api)

	// dst_id=999 does not hit the vod/art table → 422 validation_failed.
	w, env := do(t, r, http.MethodPost, "/admin/topics", `{"name":"x","relations":[{"dst_mid":1,"dst_id":999}]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errData(env))
	}
}

func TestCreateValidationFailed(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	cases := []string{
		`{}`,                      // missing name
		`{"name":""}`,             // empty name
		`{"name":7}`,              // non-string name
		`{"name":"x","level":10}`, // level out of range
		`{"name":"x","status":2}`, // status out of range
		`{"name":"x","hits":1.5}`, // fractional counter
		`[]`,                      // non-object body
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/topics", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	if got, _, _ := fx.crud.List(context.Background(), topic.Filter{}, 1, 100); len(got) != 0 {
		t.Fatalf("rejected creates wrote %d rows, want 0", len(got))
	}
}

func TestCreateRequiresCreatePermission(t *testing.T) {
	fx := newFixture()
	fx.api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPost, "/admin/topics", `{"name":"x"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- update -------------------------------------------------------------

func TestUpdateSucceeds(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPut, "/admin/topics/1", `{"name":"renamed"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["name"] != "renamed" || env.Data["en"] != "alpha" {
		t.Fatalf("update response = %#v (en should be kept)", env.Data)
	}
}

// TestUpdatePreservesRelations covers the acceptance "Update 关联内容不丢
// (复用 content_relation 读)": an update that re-submits the same relations
// must not drop them, verified by re-reading via Detail (the content_relation
// read model).
func TestUpdatePreservesRelations(t *testing.T) {
	fx := newExistsFixture(map[int32]bool{5: true, 10: true})
	r := newRouter(fx.api)

	created, env := do(t, r, http.MethodPost, "/admin/topics", `{"name":"专题A","relations":[{"dst_mid":1,"dst_id":5},{"dst_mid":2,"dst_id":10}]}`)
	if created.Code != http.StatusOK {
		t.Fatalf("create status = %d, body = %s", created.Code, created.Body.String())
	}
	id := int32(env.Data["id"].(float64))

	updated, env2 := do(t, r, http.MethodPut, "/admin/topics/"+strconvID(id), `{"name":"专题B","relations":[{"dst_mid":1,"dst_id":5},{"dst_mid":2,"dst_id":10}]}`)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status = %d, body = %s", updated.Code, updated.Body.String())
	}
	if env2.Data["name"] != "专题B" {
		t.Fatalf("updated name = %#v", env2.Data["name"])
	}

	// Reuse the content_relation read (Detail) to verify relations were not lost.
	shown, env3 := do(t, r, http.MethodGet, "/admin/topics/"+strconvID(id), "")
	if shown.Code != http.StatusOK {
		t.Fatalf("show status = %d, body = %s", shown.Code, shown.Body.String())
	}
	rels := env3.Data["relations"].([]any)
	if len(rels) != 2 {
		t.Fatalf("relations lost on update: %#v, want 2", env3.Data["relations"])
	}
}

func TestUpdateRecycledRowNotFound(t *testing.T) {
	fx := newFixture(crudSeed()...)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPut, "/admin/topics/2", `{"name":"x"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestUpdateUnknownID(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPut, "/admin/topics/999", `{"name":"x"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestUpdateRequiresUpdatePermission(t *testing.T) {
	fx := newFixture(crudSeed()...)
	fx.api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPut, "/admin/topics/1", `{"name":"x"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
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

	w, env := do(t, r, http.MethodPost, "/admin/topics/recycle", `{"ids":[1,2,3]}`)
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

	w, env := do(t, r, http.MethodPost, "/admin/topics/restore", `{"ids":[1,2,3]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["updated"].(float64) != 2 {
		t.Fatalf("updated = %v, want 2 (id=3 not recycled)", env.Data["updated"])
	}
}

func TestRecycleRequiresUpdatePermission(t *testing.T) {
	fx := newRecycleFixture(content.Row{ID: 1, Status: 1})
	fx.api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodPost, "/admin/topics/recycle", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- delete -------------------------------------------------------------

func TestDeleteRemovesRecycledRows(t *testing.T) {
	fx := newRecycleFixture(
		content.Row{ID: 1, Status: 1, RecycledAt: &recycledAt},
		content.Row{ID: 2, Status: 1, RecycledAt: &recycledAt},
	)
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodDelete, "/admin/topics", `{"ids":[1,2]}`)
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

	w, env := do(t, r, http.MethodDelete, "/admin/topics", `{"ids":[1,2]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "topic_not_in_recycle" {
		t.Fatalf("status=%d error=%q, want 422 topic_not_in_recycle", w.Code, errData(env))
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
		w, env := do(t, r, http.MethodDelete, "/admin/topics", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
}

func TestDeleteRequiresDeletePermission(t *testing.T) {
	fx := newRecycleFixture(content.Row{ID: 1, Status: 1, RecycledAt: &recycledAt})
	fx.api.actor = fakeActor{id: 1, set: updateSet}
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodDelete, "/admin/topics", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- error mapping / auth -----------------------------------------------

func TestStorageFailureMapsTo500(t *testing.T) {
	api := NewTopicsApi(
		failingCRUD{err: errors.New("boom")},
		content.New(content.NewMemoryStore()),
		fakeActor{id: 1, set: allSet},
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/topics", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errData(env))
	}
}

func TestUnauthenticated(t *testing.T) {
	fx := newFixture()
	fx.api.actor = fakeActor{id: 0, set: nil, err: errors.New("no token")}
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodGet, "/admin/topics", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errData(env))
	}
}

func TestNilActorDeniesEverything(t *testing.T) {
	fx := newFixture()
	fx.api.actor = nil
	r := newRouter(fx.api)

	w, env := do(t, r, http.MethodGet, "/admin/topics", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// strconvID formats an int32 id as a path segment.
func strconvID(id int32) string {
	return strconv.FormatInt(int64(id), 10)
}
