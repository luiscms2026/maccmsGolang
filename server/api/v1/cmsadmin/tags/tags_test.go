package tags

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	tagssvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tags"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// ---- fakes --------------------------------------------------------------

// slugFake is a deterministic stand-in for v11 Pinyin::slug (same shape as the
// service test's pinyinFake). It maps the few inputs these tests need and
// returns "" (→ hash fallback) for anything else without a Latin form.
func slugFake(name string) string {
	switch name {
	case "好":
		return "hao"
	case "hao":
		return "hao"
	case "café":
		return "cafe"
	case "cafe":
		return "cafe"
	case "热血":
		return "re-xue"
	default:
		return ""
	}
}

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

// fakeLister is a synthetic TagLister that paginates a fixed slice, mirroring
// the v11 TagService::list read model (id ASC, page/per_page window).
type fakeLister struct {
	items []tagssvc.Tag
	err   error
}

func (f *fakeLister) List(_ context.Context, page, perPage int) (TagPage, error) {
	if f.err != nil {
		return TagPage{}, f.err
	}
	total := len(f.items)
	start := (page - 1) * perPage
	if start < 0 {
		start = 0
	}
	if start > total {
		start = total
	}
	end := start + perPage
	if end > total {
		end = total
	}
	return TagPage{Items: f.items[start:end], Total: total}, nil
}

// failingLister returns a fixed error from List, simulating a storage failure
// for the 500 mapping test.
type failingLister struct{ err error }

func (f failingLister) List(context.Context, int, int) (TagPage, error) {
	return TagPage{}, f.err
}

// failingService returns a fixed error from every write method, simulating a
// storage failure for the 500 mapping test.
type failingService struct{ err error }

func (f failingService) Create(context.Context, string) (*tagssvc.Tag, error) { return nil, f.err }
func (f failingService) Update(context.Context, int32, string) (*tagssvc.Tag, error) {
	return nil, f.err
}
func (f failingService) Delete(context.Context, []int32) error { return f.err }

// ---- helpers ------------------------------------------------------------

var (
	readSet   = permissions.NewSet(tagListAction)
	createSet = permissions.NewSet(tagCreateAction)
	updateSet = permissions.NewSet(tagUpdateAction)
	deleteSet = permissions.NewSet(tagDeleteAction)
	allSet    = permissions.NewSet(permissions.Wildcard)
)

func newAPI(seed ...tagssvc.Tag) (*TagsApi, *tagssvc.MemoryStore) {
	store := tagssvc.NewMemoryStore(seed...)
	svc := tagssvc.New(store, slugFake)
	lister := &fakeLister{items: append([]tagssvc.Tag(nil), seed...)}
	return NewTagsApi(lister, svc, fakeActor{id: 1, set: allSet}), store
}

func newRouter(api *TagsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitTagsRouter(r.Group("/admin"), api)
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

func TestListReturnsPaginatedTags(t *testing.T) {
	api, _ := newAPI(
		tagssvc.Tag{ID: 1, Name: "热血", Slug: "re-xue", UseCount: 3},
		tagssvc.Tag{ID: 2, Name: "动作", Slug: "dong-zuo", UseCount: 0},
		tagssvc.Tag{ID: 3, Name: "喜剧", Slug: "xi-ju", UseCount: 1},
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tags", "")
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
	first := items[0].(map[string]any)
	if first["id"].(float64) != 1 || first["name"] != "热血" || first["slug"] != "re-xue" || first["use_count"].(float64) != 3 {
		t.Fatalf("first item = %#v", first)
	}
	pagination, ok := env.Data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination missing: %#v", env.Data)
	}
	if pagination["total"].(float64) != 3 || pagination["total_pages"].(float64) != 1 ||
		pagination["page"].(float64) != 1 || pagination["per_page"].(float64) != 20 {
		t.Fatalf("pagination = %#v", pagination)
	}
}

func TestListPaginates(t *testing.T) {
	seed := make([]tagssvc.Tag, 0, 3)
	for i, name := range []string{"a", "b", "c"} {
		seed = append(seed, tagssvc.Tag{ID: int32(i + 1), Name: name, Slug: name, UseCount: 0})
	}
	api, _ := newAPI(seed...)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tags?page=1&per_page=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	items := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("page 1 items = %#v, want 2", items)
	}
	pagination := env.Data["pagination"].(map[string]any)
	if pagination["total"].(float64) != 3 || pagination["total_pages"].(float64) != 2 {
		t.Fatalf("pagination = %#v", pagination)
	}

	_, env2 := do(t, r, http.MethodGet, "/admin/tags?page=2&per_page=2", "")
	items2 := env2.Data["items"].([]any)
	if len(items2) != 1 || items2[0].(map[string]any)["name"] != "c" {
		t.Fatalf("page 2 items = %#v, want [c]", items2)
	}
}

func TestListInvalidQuery(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	for _, q := range []string{"page=0", "page=-1", "page=1.5", "per_page=0", "per_page=101", "per_page=abc"} {
		w, env := do(t, r, http.MethodGet, "/admin/tags?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d, want 422", q, w.Code)
		}
		if errData(env) != "validation_failed" {
			t.Fatalf("%s error = %q, want validation_failed", q, errData(env))
		}
	}
}

func TestListRequiresReadPermission(t *testing.T) {
	api, _ := newAPI(tagssvc.Tag{ID: 1, Name: "热血", Slug: "re-xue"})
	// No permission point -> 403.
	api.actor = fakeActor{id: 1, set: permissions.NewSet()}
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tags", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

func TestListUnauthenticated(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 0, set: nil, err: errors.New("no token")}
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tags", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errData(env))
	}
}

// ---- create -------------------------------------------------------------

func TestCreateSucceedsAndNormalizes(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/tags", `{"name":"  热血   番剧  "}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	data := env.Data
	if data["id"].(float64) <= 0 || data["name"] != "热血 番剧" || data["use_count"].(float64) != 0 {
		t.Fatalf("create response = %#v", data)
	}
	// Slug falls back to t-<sha1[:10]> for a name without a Latin form.
	if slug, _ := data["slug"].(string); !regexp.MustCompile(`^t-[0-9a-f]{10}$`).MatchString(slug) {
		t.Fatalf("create slug = %q, want t-<10 hex>", slug)
	}
	// Side effect: exactly one row persisted with the normalized name.
	if found, ok, _ := store.FindByName(context.Background(), "热血 番剧"); !ok || found == nil {
		t.Fatalf("store has no normalized row; found=%v", found)
	}
}

func TestCreateProducesSlug(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/tags", `{"name":"café"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["slug"] != "cafe" {
		t.Fatalf("slug = %#v, want cafe", env.Data["slug"])
	}
	if found, ok, _ := store.FindByName(context.Background(), "café"); !ok || found.Slug != "cafe" {
		t.Fatalf("store row = %+v", found)
	}
}

func TestCreateDuplicateName(t *testing.T) {
	api, _ := newAPI(tagssvc.Tag{ID: 1, Name: "热血", Slug: "re-xue"})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/tags", `{"name":"热血"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "tag_name_duplicate" {
		t.Fatalf("status=%d error=%q, want 422 tag_name_duplicate", w.Code, errData(env))
	}
}

func TestCreateSlugConflictAppendsSuffix(t *testing.T) {
	// "好" and "hao" transliterate to the same slug "hao"; the second create
	// must append a numeric suffix, not error (v11 TagService create).
	api, store := newAPI()
	r := newRouter(api)

	_, env1 := do(t, r, http.MethodPost, "/admin/tags", `{"name":"好"}`)
	if env1.Data["slug"] != "hao" {
		t.Fatalf("first slug = %#v, want hao", env1.Data["slug"])
	}
	w2, env2 := do(t, r, http.MethodPost, "/admin/tags", `{"name":"hao"}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("second status = %d, body = %s", w2.Code, w2.Body.String())
	}
	if env2.Data["slug"] != "hao-2" || env2.Data["name"] != "hao" {
		t.Fatalf("second = %#v, want slug hao-2 name hao", env2.Data)
	}
	if all := countTags(store); all != 2 {
		t.Fatalf("store rows = %d, want 2", all)
	}
}

func TestCreateInvalidInput(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	cases := []string{
		`{}`,             // missing name
		`{"name":123}`,   // non-string name
		`{"name":null}`,  // null name
		`{"name":"   "}`, // normalizes to empty
		`{"name":"` + strings.Repeat("汉", 501) + `"}`, // raw name > 500
		`not json`, // malformed body
		`["name"]`, // non-object top level
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/tags", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	if all := countTags(store); all != 0 {
		t.Fatalf("rejected creates wrote %d rows, want 0", all)
	}
}

func TestCreateRequiresCreatePermission(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/tags", `{"name":"热血"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- update -------------------------------------------------------------

func TestUpdateRenameSucceeds(t *testing.T) {
	api, store := newAPI(tagssvc.Tag{ID: 1, Name: "旧名", Slug: "jiu-ming"})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/tags/1", `{"name":"新名"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["name"] != "新名" {
		t.Fatalf("update response = %#v", env.Data)
	}
	if t2, found, _ := store.FindByID(context.Background(), 1); !found || t2.Name != "新名" {
		t.Fatalf("store row = %+v, want name=新名", t2)
	}
}

func TestUpdateDuplicateName(t *testing.T) {
	api, _ := newAPI(
		tagssvc.Tag{ID: 1, Name: "旧名", Slug: "jiu-ming"},
		tagssvc.Tag{ID: 2, Name: "新名", Slug: "xin-ming"},
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/tags/1", `{"name":"新名"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "tag_name_duplicate" {
		t.Fatalf("status=%d error=%q, want 422 tag_name_duplicate", w.Code, errData(env))
	}
}

func TestUpdateUnknownID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/tags/70000", `{"name":"新名"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestUpdateNonNumericID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/tags/abc", `{"name":"新名"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

// ---- delete -------------------------------------------------------------

func TestDeleteSucceeds(t *testing.T) {
	api, store := newAPI(tagssvc.Tag{ID: 1, Name: "待删", Slug: "dai-shan"})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tags", `{"ids":[1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	// v11 returns an empty data object, not a deleted count.
	if len(env.Data) != 0 {
		t.Fatalf("delete data = %#v, want empty object", env.Data)
	}
	if _, found, _ := store.FindByID(context.Background(), 1); found {
		t.Fatalf("tag 1 still present after delete")
	}
}

func TestDeleteReferencedRejected(t *testing.T) {
	api, store := newAPI(tagssvc.Tag{ID: 1, Name: "被引用", Slug: "bei-yin-yong"})
	store.Attach(1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tags", `{"ids":[1]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "tag_in_use" {
		t.Fatalf("status=%d error=%q, want 422 tag_in_use", w.Code, errData(env))
	}
	if _, found, _ := store.FindByID(context.Background(), 1); !found {
		t.Fatalf("referenced tag must not be deleted")
	}
}

func TestDeleteBatchAllOrNothingWhenOneInUse(t *testing.T) {
	api, store := newAPI(
		tagssvc.Tag{ID: 1, Name: "a", Slug: "a"},
		tagssvc.Tag{ID: 2, Name: "b", Slug: "b"},
	)
	store.Attach(2)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tags", `{"ids":[1,2]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "tag_in_use" {
		t.Fatalf("status=%d error=%q, want 422 tag_in_use", w.Code, errData(env))
	}
	if _, found, _ := store.FindByID(context.Background(), 1); !found {
		t.Fatalf("batch delete must be atomic: unreferenced tag 1 was removed")
	}
}

func TestDeleteUnknownID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tags", `{"ids":[70000]}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDeleteInvalidInput(t *testing.T) {
	api, store := newAPI(tagssvc.Tag{ID: 1, Name: "a", Slug: "a"})
	r := newRouter(api)

	cases := []string{
		`{}`,                   // missing ids
		`{"ids":{}}`,           // object, not list
		`{"ids":[]}`,           // empty
		`{"ids":[0]}`,          // not positive
		`{"ids":[1.5]}`,        // non-integer
		`{"ids":["1"]}`,        // string element
		`{"ids":[4294967296]}`, // > INT unsigned max
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodDelete, "/admin/tags", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	// None of the invalid bodies may have deleted anything.
	if _, found, _ := store.FindByID(context.Background(), 1); !found {
		t.Fatalf("invalid deletes removed tag 1")
	}
}

// ---- error mapping / auth -------------------------------------------------

func TestStorageFailureMapsTo500(t *testing.T) {
	api := NewTagsApi(
		failingLister{err: errors.New("store unavailable")},
		failingService{err: errors.New("store unavailable")},
		fakeActor{id: 1, set: allSet},
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/tags", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errData(env))
	}
}

func TestDeleteRequiresDeletePermission(t *testing.T) {
	api, _ := newAPI(tagssvc.Tag{ID: 1, Name: "a", Slug: "a"})
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/tags", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// countTags counts the rows remaining in the store. MemoryStore has no List,
// so this walks the id space (tests only create a handful of contiguous ids).
func countTags(store *tagssvc.MemoryStore) int {
	n := 0
	for id := int32(1); id < 10000; id++ {
		if _, found, _ := store.FindByID(context.Background(), id); found {
			n++
		}
	}
	return n
}
