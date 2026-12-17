package mangas

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	mangasvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/manga"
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

// failingMangaService returns a fixed error from every method, simulating a
// store-level sentinel (e.g. ErrDuplicateChapter) for the 422 mapping test.
type failingMangaService struct{ err error }

func (f failingMangaService) List(context.Context, mangasvc.ListFilter, int, int) ([]mangasvc.Manga, int64, error) {
	return nil, 0, f.err
}
func (f failingMangaService) Detail(context.Context, int32) (*mangasvc.Manga, error) {
	return nil, f.err
}
func (f failingMangaService) Create(context.Context, mangasvc.MangaInput) (*mangasvc.Manga, error) {
	return nil, f.err
}
func (f failingMangaService) Update(context.Context, int32, mangasvc.MangaInput) (*mangasvc.Manga, error) {
	return nil, f.err
}

// ——— helpers ———

var (
	readSet   = permissions.NewSet(mangaListAction, mangaShowAction)
	createSet = permissions.NewSet(mangaCreateAction)
	updateSet = permissions.NewSet(mangaUpdateAction, mangaRecycleAction, mangaRestoreAction)
	deleteSet = permissions.NewSet(mangaDeleteAction)
	allSet    = permissions.NewSet(permissions.Wildcard)
)

// catRow is a synthetic `type` row for the TypeLookup hook.
type catRow struct {
	mid int8
	pid int32
}

func typeLookup(rows map[int32]catRow) mangasvc.TypeLookup {
	return func(_ context.Context, id int32) (int8, int32, bool, error) {
		r, ok := rows[id]
		if !ok {
			return 0, 0, false, nil
		}
		return r.mid, r.pid, true, nil
	}
}

// validTypes is a synthetic `type` catalogue with manga (mid=12) categories and
// one non-manga category (mid=1) for the wrong-mid negative case.
func validTypes() map[int32]catRow {
	return map[int32]catRow{
		1: {mid: 12, pid: 0},
		2: {mid: 12, pid: 1},
		3: {mid: 1, pid: 0}, // a vod category, not manga
	}
}

// harness wires the adapter over a real manga service (in-memory store) and a
// real recycle-bin service (in-memory store), both seeded from synthetic rows.
type harness struct {
	api     *MangasApi
	manga   *mangasvc.MangaMemoryStore
	recycle *content.MemoryStore
	router  *gin.Engine
}

func newHarness(mangaSeed []mangasvc.Manga, recycleSeed []content.Row) *harness {
	mstore := mangasvc.NewMangaMemoryStore(mangaSeed...)
	msvc := mangasvc.NewMangaService(mstore, typeLookup(validTypes()))
	cstore := content.NewMemoryStore()
	cstore.Add("manga", recycleSeed...)
	csvc := content.New(cstore)
	return newHarnessWith(NewMangasApi(msvc, csvc, fakeActor{id: 1, set: allSet}), mstore, cstore)
}

func newHarnessWith(api *MangasApi, mstore *mangasvc.MangaMemoryStore, cstore *content.MemoryStore) *harness {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMangasRouter(r.Group("/admin"), api)
	return &harness{api: api, manga: mstore, recycle: cstore, router: r}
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

func listTotal(env envelope) int64 {
	p, _ := env.Data["pagination"].(map[string]any)
	if p == nil {
		return 0
	}
	n, _ := p["total"].(float64)
	return int64(n)
}

// ——— permission gate ———

func TestListUnauthenticated(t *testing.T) {
	api := NewMangasApi(failingMangaService{}, content.New(content.NewMemoryStore()), fakeActor{id: 1, set: allSet, err: context.DeadlineExceeded})
	h := newHarnessWith(api, mangasvc.NewMangaMemoryStore(), content.NewMemoryStore())
	w, env := do(t, h.router, http.MethodGet, "/admin/mangas", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("got %d/%q, want 401/unauthorized", w.Code, errData(env))
	}
}

func TestCreateForbiddenWithoutPermission(t *testing.T) {
	api := NewMangasApi(failingMangaService{}, content.New(content.NewMemoryStore()), fakeActor{id: 1, set: readSet})
	h := newHarnessWith(api, mangasvc.NewMangaMemoryStore(), content.NewMemoryStore())
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", `{"type_id":1,"name":"x"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("got %d/%q, want 403/forbidden", w.Code, errData(env))
	}
}

func TestDeleteForbiddenWithoutPermission(t *testing.T) {
	api := NewMangasApi(failingMangaService{}, content.New(content.NewMemoryStore()), fakeActor{id: 1, set: updateSet})
	h := newHarnessWith(api, mangasvc.NewMangaMemoryStore(), content.NewMemoryStore())
	w, env := do(t, h.router, http.MethodDelete, "/admin/mangas", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("got %d/%q, want 403/forbidden", w.Code, errData(env))
	}
}

// ——— list ———

func TestListExcludesRecycledRows(t *testing.T) {
	recycledAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	older := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)

	h := newHarness([]mangasvc.Manga{
		{ID: 1, Name: "live-a", UpdatedAt: older},
		{ID: 2, Name: "live-b", UpdatedAt: newer},
		{ID: 3, Name: "recycled", RecycledAt: &recycledAt, UpdatedAt: older},
	}, nil)

	w, env := do(t, h.router, http.MethodGet, "/admin/mangas", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list status=%d env=%+v", w.Code, env)
	}
	items := listItems(t, env)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2 (recycled excluded)", len(items))
	}
	if listTotal(env) != 2 {
		t.Fatalf("total = %d, want 2", listTotal(env))
	}
	for _, it := range items {
		m := it.(map[string]any)
		if m["recycled_at"] != nil {
			t.Fatalf("list returned a recycled row: %v", m)
		}
	}
	// Default order: updated_at DESC, id DESC → [2, 1].
	first := items[0].(map[string]any)["id"].(float64)
	if first != 2 {
		t.Fatalf("first id = %v, want 2", first)
	}
}

func TestListRecycleDimension(t *testing.T) {
	recycledAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	h := newHarness([]mangasvc.Manga{
		{ID: 1, Name: "live"},
		{ID: 3, Name: "recycled", RecycledAt: &recycledAt},
	}, nil)

	w, env := do(t, h.router, http.MethodGet, "/admin/mangas?recycle=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	items := listItems(t, env)
	if len(items) != 1 || items[0].(map[string]any)["id"].(float64) != 3 {
		t.Fatalf("recycle=1 items = %#v, want only id 3", items)
	}
}

func TestListRejectsUnknownQueryKey(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodGet, "/admin/mangas?order=hits", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

func TestListRejectsInvalidPage(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodGet, "/admin/mangas?page=0", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

// ——— show ———

func TestShowNotFound(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodGet, "/admin/mangas/99", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("got %d/%q, want 404/not_found", w.Code, errData(env))
	}
}

func TestShowReadsRecycledRow(t *testing.T) {
	recycledAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	h := newHarness([]mangasvc.Manga{{ID: 5, Name: "r", RecycledAt: &recycledAt}}, nil)
	w, env := do(t, h.router, http.MethodGet, "/admin/mangas/5", "")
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
	body := `{"type_id":2,"name":"  我的漫画  ","status":1,"level":3,"chapter_sources":[
		{"name":"a","chapters":[{"nid":1,"name":"c1","url":"https://x/i.jpg","pages":["https://x/p1.jpg"]}]}
	]}`
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", body)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create status=%d env=%+v", w.Code, env)
	}
	m := env.Data
	if m["name"] != "我的漫画" || m["type_id"].(float64) != 2 || m["type_id_1"].(float64) != 1 {
		t.Fatalf("create detail = %#v", m)
	}
	if m["status"].(float64) != 1 || m["level"].(float64) != 3 {
		t.Fatalf("create fields = %#v", m)
	}
}

func TestCreateNonexistentTypeID(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", `{"type_id":999,"name":"x"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "manga_type_invalid" {
		t.Fatalf("got %d/%q, want 422/manga_type_invalid", w.Code, errData(env))
	}
}

func TestCreateWrongMidTypeID(t *testing.T) {
	h := newHarness(nil, nil)
	// type 3 exists but is a vod category (mid=1), not manga.
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", `{"type_id":3,"name":"x"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "manga_type_invalid" {
		t.Fatalf("got %d/%q, want 422/manga_type_invalid", w.Code, errData(env))
	}
}

func TestCreateMissingTypeID(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", `{"name":"x"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

func TestCreateEmptyName(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", `{"type_id":1,"name":"   "}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

func TestCreateRejectsUnknownField(t *testing.T) {
	h := newHarness(nil, nil)
	// `sub` is a valid v11 field the manga service slice does not persist; it
	// must be rejected rather than silently dropped.
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", `{"type_id":1,"name":"x","sub":"no"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

func TestCreateRejectsNonIntegerSid(t *testing.T) {
	h := newHarness(nil, nil)
	// sid as a string must be rejected (v11 strict JSON int).
	body := `{"type_id":1,"name":"x","chapter_sources":[{"sid":"1","name":"a","chapters":[{"name":"c","url":"","pages":[]}]}]}`
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", body)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

// TestCreateDuplicateSidRollsBackMainTable is the acceptance case "章节 (sid,nid)
// 重复 → 422 且主表回滚": two sources claiming the same line number must reject
// the create with 422 and leave the main table empty.
func TestCreateDuplicateSidRollsBackMainTable(t *testing.T) {
	h := newHarness(nil, nil)
	body := `{"type_id":1,"name":"dup","chapter_sources":[
		{"sid":1,"name":"a","chapters":[{"name":"c1","url":"","pages":[]}]},
		{"sid":1,"name":"b","chapters":[{"name":"c2","url":"","pages":[]}]}
	]}`
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", body)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}

	// Main table must be empty (rolled back / never written).
	w2, env2 := do(t, h.router, http.MethodGet, "/admin/mangas", "")
	if w2.Code != http.StatusOK {
		t.Fatalf("list status = %d", w2.Code)
	}
	if listTotal(env2) != 0 {
		t.Fatalf("main rows after rejected create = %d, want 0", listTotal(env2))
	}
}

// TestCreateDuplicateNidRollsBackMainTable covers the nid-duplicate variant of
// the same acceptance: two chapters claiming the same episode number within one
// source.
func TestCreateDuplicateNidRollsBackMainTable(t *testing.T) {
	h := newHarness(nil, nil)
	body := `{"type_id":1,"name":"dup","chapter_sources":[
		{"name":"a","chapters":[
			{"nid":1,"name":"c1","url":"","pages":[]},
			{"nid":1,"name":"c2","url":"","pages":[]}
		]}
	]}`
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", body)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
	_, env2 := do(t, h.router, http.MethodGet, "/admin/mangas", "")
	if listTotal(env2) != 0 {
		t.Fatalf("main rows after rejected create = %d, want 0", listTotal(env2))
	}
}

// TestCreateStoreDuplicateChapterMaps422 injects the store-level unique-key
// sentinel (ErrDuplicateChapter) through a spy service and asserts the adapter
// maps it to 422 validation_failed. The main-table rollback guarantee itself is
// the manga service store's contract (see service/catalog/manga
// TestMangaCreateDuplicateChapterNoSideEffect).
func TestCreateStoreDuplicateChapterMaps422(t *testing.T) {
	api := NewMangasApi(failingMangaService{err: mangasvc.ErrDuplicateChapter}, content.New(content.NewMemoryStore()), fakeActor{id: 1, set: allSet})
	h := newHarnessWith(api, mangasvc.NewMangaMemoryStore(), content.NewMemoryStore())
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas", `{"type_id":1,"name":"x"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
}

// ——— update ———

func TestUpdateSuccess(t *testing.T) {
	h := newHarness([]mangasvc.Manga{{ID: 4, TypeID: 1, TypeID1: 0, Name: "old"}}, nil)
	w, env := do(t, h.router, http.MethodPut, "/admin/mangas/4", `{"name":"new","status":1}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("update status=%d env=%+v", w.Code, env)
	}
	if env.Data["name"] != "new" || env.Data["status"].(float64) != 1 {
		t.Fatalf("update detail = %#v", env.Data)
	}
	// type kept when absent (existing type 1, type_id_1 0).
	if env.Data["type_id"].(float64) != 1 {
		t.Fatalf("type_id = %#v, want 1 (kept)", env.Data["type_id"])
	}
}

func TestUpdateNotFound(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPut, "/admin/mangas/99", `{"name":"x"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("got %d/%q, want 404/not_found", w.Code, errData(env))
	}
}

func TestUpdateRecycledNotFound(t *testing.T) {
	recycledAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	h := newHarness([]mangasvc.Manga{{ID: 7, Name: "r", RecycledAt: &recycledAt}}, nil)
	w, env := do(t, h.router, http.MethodPut, "/admin/mangas/7", `{"name":"x"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("got %d/%q, want 404/not_found", w.Code, errData(env))
	}
}

func TestUpdateInvalidType(t *testing.T) {
	h := newHarness([]mangasvc.Manga{{ID: 8, TypeID: 1, TypeID1: 0, Name: "m"}}, nil)
	w, env := do(t, h.router, http.MethodPut, "/admin/mangas/8", `{"type_id":999}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "manga_type_invalid" {
		t.Fatalf("got %d/%q, want 422/manga_type_invalid", w.Code, errData(env))
	}
}

// ——— recycle / restore ———

func TestRecycleRestoreRoundTrip(t *testing.T) {
	h := newHarness(nil, []content.Row{{ID: 1, Status: 1}, {ID: 2, Status: 1}})

	w, env := do(t, h.router, http.MethodPost, "/admin/mangas/recycle", `{"ids":[1,2]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("recycle status = %d", w.Code)
	}
	if env.Data["updated"].(float64) != 2 {
		t.Fatalf("recycle updated = %#v, want 2", env.Data["updated"])
	}

	// Idempotent: a second recycle over the same ids changes nothing.
	w, env = do(t, h.router, http.MethodPost, "/admin/mangas/recycle", `{"ids":[1,2]}`)
	if env.Data["updated"].(float64) != 0 {
		t.Fatalf("recycle replay updated = %#v, want 0", env.Data["updated"])
	}

	w, env = do(t, h.router, http.MethodPost, "/admin/mangas/restore", `{"ids":[1]}`)
	if env.Data["updated"].(float64) != 1 {
		t.Fatalf("restore updated = %#v, want 1", env.Data["updated"])
	}
}

func TestRecycleRejectsBadIDs(t *testing.T) {
	h := newHarness(nil, nil)
	w, env := do(t, h.router, http.MethodPost, "/admin/mangas/recycle", `{"ids":[]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed", w.Code, errData(env))
	}
	w, env = do(t, h.router, http.MethodPost, "/admin/mangas/recycle", `{"ids":"1"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("got %d/%q, want 422/validation_failed (ids not a list)", w.Code, errData(env))
	}
}

// ——— delete ———

func TestDeleteRecycledOnly(t *testing.T) {
	recycledAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	h := newHarness(nil, []content.Row{
		{ID: 1, Status: 1, RecycledAt: &recycledAt},
		{ID: 2, Status: 1},
	})

	// A live row among ids → 422 manga_not_in_recycle, nothing deleted.
	w, env := do(t, h.router, http.MethodDelete, "/admin/mangas", `{"ids":[1,2]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "manga_not_in_recycle" {
		t.Fatalf("got %d/%q, want 422/manga_not_in_recycle", w.Code, errData(env))
	}

	// Only the recycled id → deleted=1.
	w, env = do(t, h.router, http.MethodDelete, "/admin/mangas", `{"ids":[1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("delete status = %d", w.Code)
	}
	if env.Data["deleted"].(float64) != 1 {
		t.Fatalf("deleted = %#v, want 1", env.Data["deleted"])
	}
}

// ——— error mapping (500) ———

func TestInternalErrorOnUnknownError(t *testing.T) {
	api := NewMangasApi(failingMangaService{err: context.DeadlineExceeded}, content.New(content.NewMemoryStore()), fakeActor{id: 1, set: allSet})
	h := newHarnessWith(api, mangasvc.NewMangaMemoryStore(), content.NewMemoryStore())
	w, env := do(t, h.router, http.MethodGet, "/admin/mangas", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("got %d/%q, want 500/internal_error", w.Code, errData(env))
	}
}
