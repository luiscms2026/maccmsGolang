package types

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tree"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typebatch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typeextend"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// ——— fixtures ———

// allTypeSet is a permission set holding every type.* action.
func allTypeSet() *permissions.Set {
	return permissions.NewSet(
		typeListAction, typeShowAction, typeExtendAction, typeDuplicatesAction,
		typeCreateAction, typeUpdateAction, typeBatchAction, typeStatusAction,
		typeMoveAction, typeI18nAction, typeDeleteAction, typeCleanAction,
	)
}

// fixedActor resolves a fixed identity + permission set (or a fixed error).
type fixedActor struct {
	set *permissions.Set
	err error
}

func (a fixedActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	if a.err != nil {
		return 0, nil, a.err
	}
	return 1, a.set, nil
}

// newRouter builds a gin engine with the /admin/types routes mounted.
func newRouter(api *TypesApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitTypesRouter(r.Group("/admin"), api)
	return r
}

// doJSON performs an HTTP request against the router.
func doJSON(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

// errorData is the data payload of a failed (code=7) envelope.
type errorData struct {
	Error string `json:"error"`
}

func decode(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var e envelope
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode envelope: %v (body=%s)", err, w.Body.String())
	}
	return e
}

func dataError(t *testing.T, e envelope) string {
	t.Helper()
	var d errorData
	if err := json.Unmarshal(e.Data, &d); err != nil {
		t.Fatalf("decode error data: %v", err)
	}
	return d.Error
}

// wantErr asserts the failure envelope shape (code=7, data.error, HTTP status).
func wantErr(t *testing.T, w *httptest.ResponseRecorder, status int, machineCode string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body=%s)", w.Code, status, w.Body.String())
	}
	e := decode(t, w)
	if e.Code != 7 {
		t.Fatalf("code = %d, want 7 (body=%s)", e.Code, w.Body.String())
	}
	if got := dataError(t, e); got != machineCode {
		t.Fatalf("error = %q, want %q", got, machineCode)
	}
}

// ——— permission gate ———

func TestPermissionGate(t *testing.T) {
	r := newRouter(NewTypesApi(nil, nil, nil, nil, nil, nil, nil))
	wantErr(t, doJSON(r, http.MethodGet, "/admin/types", ""), http.StatusForbidden, "forbidden")

	r = newRouter(NewTypesApi(nil, nil, nil, nil, nil, nil, fixedActor{err: errors.New("no identity")}))
	wantErr(t, doJSON(r, http.MethodGet, "/admin/types", ""), http.StatusUnauthorized, "unauthorized")

	r = newRouter(NewTypesApi(nil, nil, nil, nil, nil, nil, fixedActor{set: permissions.NewSet()}))
	wantErr(t, doJSON(r, http.MethodGet, "/admin/types", ""), http.StatusForbidden, "forbidden")
}

// ——— V08044 / G01: create + duplicate en ———

func TestCreateAndDuplicateEn(t *testing.T) {
	tax := taxonomy.New(taxonomy.NewMemoryStore(), nil)
	r := newRouter(NewTypesApi(tax, nil, nil, nil, nil, nil, fixedActor{set: allTypeSet()}))

	w := doJSON(r, http.MethodPost, "/admin/types", `{"name":"剧情","en":"drama","mid":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create status = %d (body=%s)", w.Code, w.Body.String())
	}
	e := decode(t, w)
	var created typeSummaryView
	if err := json.Unmarshal(e.Data, &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.ID <= 0 || created.En != "drama" || created.Mid != 1 || created.Name != "剧情" {
		t.Fatalf("created = %+v", created)
	}

	// same en again → 422 type_en_duplicate
	wantErr(t, doJSON(r, http.MethodPost, "/admin/types", `{"name":"剧情2","en":"drama","mid":1}`),
		http.StatusUnprocessableEntity, "type_en_duplicate")

	// case-insensitive duplicate (en is lower-cased by the service before check)
	wantErr(t, doJSON(r, http.MethodPost, "/admin/types", `{"name":"剧情3","en":"DRAMA","mid":1}`),
		http.StatusUnprocessableEntity, "type_en_duplicate")
}

// ——— V08044: create validation ———

func TestCreateValidation(t *testing.T) {
	tax := taxonomy.New(taxonomy.NewMemoryStore(), nil)
	r := newRouter(NewTypesApi(tax, nil, nil, nil, nil, nil, fixedActor{set: allTypeSet()}))

	cases := []struct {
		name string
		body string
	}{
		{"missing name", `{"en":"drama","mid":1}`},
		{"missing mid", `{"name":"剧情"}`},
		{"bad mid", `{"name":"剧情","mid":99}`},
		{"bad en charset", `{"name":"剧情","en":"drama!","mid":1}`},
		{"unknown key", `{"name":"剧情","mid":1,"nope":1}`},
	}
	for _, tc := range cases {
		wantErr(t, doJSON(r, http.MethodPost, "/admin/types", tc.body),
			http.StatusUnprocessableEntity, "validation_failed")
	}
}

// ——— P1 regression: mid must be validated before int8 narrowing ———

// TestCreateRejectsWrappingMid locks the fix for the int8-truncation bug: a
// mid like 257 used to pass uintInRange (0..65535), then int8(257)=1 matched
// the allowed set, so the row was wrongly accepted and persisted as mid=1.
// v11 TypeValidate's in:1,2,3,8,9,11,12 rejects 257 outright, so the adapter
// must return 422 validation_failed and persist nothing.
func TestCreateRejectsWrappingMid(t *testing.T) {
	store := taxonomy.NewMemoryStore()
	tax := taxonomy.New(store, nil)
	r := newRouter(NewTypesApi(tax, nil, nil, nil, nil, nil, fixedActor{set: allTypeSet()}))

	// Each of these truncates to a valid module under int8 narrowing
	// (257→1, 258→2, 259→3, 264→8, 265→9, 267→11, 268→12).
	for _, mid := range []int{257, 258, 259, 264, 265, 267, 268} {
		body := fmt.Sprintf(`{"name":"x","en":"wrap%d","mid":%d}`, mid, mid)
		wantErr(t, doJSON(r, http.MethodPost, "/admin/types", body),
			http.StatusUnprocessableEntity, "validation_failed")
	}

	// None of the rejected requests may have persisted a wrapped row.
	for _, mid := range []int{257, 258, 259, 264, 265, 267, 268} {
		got, err := store.FindByEn(context.Background(), fmt.Sprintf("wrap%d", mid))
		if err != nil {
			t.Fatalf("FindByEn wrap%d: %v", mid, err)
		}
		if got != nil {
			t.Fatalf("mid=%d persisted a wrapped type (id=%d mid=%d)", mid, got.ID, got.Mid)
		}
	}
}

// ——— V08155 / G02: delete has content ———

func TestDeleteHasContent(t *testing.T) {
	store := taxonomy.NewMemoryStore(taxonomy.Type{ID: 1, Name: "A", En: "a", Mid: 2})
	store.SeedContent("art", 1, 0)
	tax := taxonomy.New(store, nil)
	r := newRouter(NewTypesApi(tax, nil, nil, nil, nil, nil, fixedActor{set: allTypeSet()}))

	wantErr(t, doJSON(r, http.MethodDelete, "/admin/types", `{"ids":[1]}`),
		http.StatusUnprocessableEntity, "type_has_content")

	// move the content away, then the delete succeeds
	store.RemoveContent("art", 1)
	w := doJSON(r, http.MethodDelete, "/admin/types", `{"ids":[1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("delete status = %d (body=%s)", w.Code, w.Body.String())
	}
}

func TestDeleteMissing(t *testing.T) {
	tax := taxonomy.New(taxonomy.NewMemoryStore(taxonomy.Type{ID: 1, Name: "A", En: "a", Mid: 1}), nil)
	r := newRouter(NewTypesApi(tax, nil, nil, nil, nil, nil, fixedActor{set: allTypeSet()}))
	wantErr(t, doJSON(r, http.MethodDelete, "/admin/types", `{"ids":[999]}`),
		http.StatusNotFound, "not_found")
}

// ——— V08738 / G06: move replay idempotent ———

func TestMoveReplay(t *testing.T) {
	store := taxonomy.NewMemoryStore(
		taxonomy.Type{ID: 1, Name: "src", En: "src", Mid: 1},
		taxonomy.Type{ID: 2, Name: "dst", En: "dst", Mid: 1},
	)
	store.SeedContent("vod", 1, 0)
	tax := taxonomy.New(store, nil)
	r := newRouter(NewTypesApi(tax, nil, nil, nil, nil, nil, fixedActor{set: allTypeSet()}))

	first := doJSON(r, http.MethodPost, "/admin/types/move", `{"ids":[1],"target":2}`)
	if first.Code != http.StatusOK {
		t.Fatalf("move status = %d (body=%s)", first.Code, first.Body.String())
	}
	var moved struct {
		Moved int64 `json:"moved"`
	}
	if err := json.Unmarshal(decode(t, first).Data, &moved); err != nil {
		t.Fatalf("decode moved: %v", err)
	}
	if moved.Moved != 1 {
		t.Fatalf("first moved = %d, want 1", moved.Moved)
	}

	// replay → moved=0
	replay := doJSON(r, http.MethodPost, "/admin/types/move", `{"ids":[1],"target":2}`)
	if err := json.Unmarshal(decode(t, replay).Data, &moved); err != nil {
		t.Fatalf("decode replay moved: %v", err)
	}
	if moved.Moved != 0 {
		t.Fatalf("replay moved = %d, want 0", moved.Moved)
	}
}

// ——— V08569: batch illegal item rolls back the whole batch ———

func TestBatchRollsBackOnIllegalItem(t *testing.T) {
	store := typebatch.NewMemoryStore(
		typebatch.Type{ID: 1, Name: "A", En: "a", Mid: 1},
		typebatch.Type{ID: 2, Name: "B", En: "b", Mid: 1},
	)
	batch := typebatch.New(store)
	r := newRouter(NewTypesApi(nil, nil, batch, nil, nil, nil, fixedActor{set: allTypeSet()}))

	// item 2 renames its en to "a" (already owned by id=1) → whole batch fails
	body := `{"items":[{"id":1,"name":"renamed"},{"id":2,"en":"a"}]}`
	wantErr(t, doJSON(r, http.MethodPatch, "/admin/types/batch", body),
		http.StatusUnprocessableEntity, "type_en_duplicate")

	// no partial write: id=1 must keep its original name
	row, ok := store.Get(1)
	if !ok {
		t.Fatalf("type 1 vanished")
	}
	if row.Name != "A" {
		t.Fatalf("type 1 name = %q, want %q (partial write leaked)", row.Name, "A")
	}

	// a legal batch succeeds
	w := doJSON(r, http.MethodPatch, "/admin/types/batch", `{"items":[{"id":1,"name":"renamed"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("legal batch status = %d (body=%s)", w.Code, w.Body.String())
	}
	row, _ = store.Get(1)
	if row.Name != "renamed" {
		t.Fatalf("type 1 name = %q, want %q", row.Name, "renamed")
	}
}

// ——— V08668: batch status ———

func TestStatus(t *testing.T) {
	store := typebatch.NewMemoryStore(typebatch.Type{ID: 1, Name: "A", En: "a", Mid: 1, Status: 1})
	batch := typebatch.New(store)
	r := newRouter(NewTypesApi(nil, nil, batch, nil, nil, nil, fixedActor{set: allTypeSet()}))

	w := doJSON(r, http.MethodPatch, "/admin/types/status", `{"ids":[1],"status":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d (body=%s)", w.Code, w.Body.String())
	}
	row, _ := store.Get(1)
	if row.Status != 0 {
		t.Fatalf("status = %d, want 0", row.Status)
	}

	wantErr(t, doJSON(r, http.MethodPatch, "/admin/types/status", `{"ids":[999],"status":0}`),
		http.StatusNotFound, "not_found")
	wantErr(t, doJSON(r, http.MethodPatch, "/admin/types/status", `{"ids":[1],"status":5}`),
		http.StatusUnprocessableEntity, "validation_failed")
}

// ——— V07945: tree with content counts ———

func TestTreeWithCounts(t *testing.T) {
	store := tree.NewMemoryStore(
		tree.Type{ID: 1, Name: "top", En: "top", Mid: 1},
		tree.Type{ID: 2, Name: "child", En: "child", Mid: 1, Pid: 1},
	)
	store.SeedContent(1, tree.ContentItem{ID: 10, TypeID: 1, TypeID1: 0})
	store.SeedContent(1, tree.ContentItem{ID: 11, TypeID: 2, TypeID1: 1})
	tr := tree.New(store)
	r := newRouter(NewTypesApi(nil, tr, nil, nil, nil, nil, fixedActor{set: allTypeSet()}))

	w := doJSON(r, http.MethodGet, "/admin/types", "")
	if w.Code != http.StatusOK {
		t.Fatalf("tree status = %d (body=%s)", w.Code, w.Body.String())
	}
	var resp struct {
		Items []treeNodeView `json:"items"`
	}
	if err := json.Unmarshal(decode(t, w).Data, &resp); err != nil {
		t.Fatalf("decode tree: %v", err)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(resp.Items))
	}
	top := resp.Items[0]
	if top.Cc != 2 {
		t.Fatalf("top cc = %d, want 2", top.Cc)
	}
	if len(top.Children) != 1 || top.Children[0].Cc != 1 {
		t.Fatalf("children = %+v", top.Children)
	}
}

// ——— V08398: show detail with i18n grid ———

func TestShowDetail(t *testing.T) {
	store := tree.NewMemoryStore(tree.Type{ID: 1, Name: "top", En: "top", Mid: 1})
	tr := tree.New(store)
	i18nStore := i18n.NewMemoryStore()
	i18nStore.SetDefaultName(i18n.KindType, 1, "top")
	i18nSvc := i18n.New(i18nStore)
	r := newRouter(NewTypesApi(nil, tr, nil, nil, nil, i18nSvc, fixedActor{set: allTypeSet()}))

	w := doJSON(r, http.MethodGet, "/admin/types/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("show status = %d (body=%s)", w.Code, w.Body.String())
	}
	var resp showView
	if err := json.Unmarshal(decode(t, w).Data, &resp); err != nil {
		t.Fatalf("decode show: %v", err)
	}
	if resp.ID != 1 || resp.En != "top" {
		t.Fatalf("show = %+v", resp)
	}
	if len(resp.I18n) != 9 {
		t.Fatalf("i18n grid = %d langs, want 9", len(resp.I18n))
	}
	if len(resp.ParentOptions) != 0 {
		t.Fatalf("parent_options = %+v, want empty", resp.ParentOptions)
	}

	wantErr(t, doJSON(r, http.MethodGet, "/admin/types/999", ""), http.StatusNotFound, "not_found")
}

// ——— V08908: effective extend ———

func TestExtend(t *testing.T) {
	store := typeextend.NewMemoryStore(typeextend.TypeRow{
		ID: 1, Mid: 1, Pid: 0, Extend: map[string]any{"area": "大陆,香港"},
	})
	ext := typeextend.New(store)
	r := newRouter(NewTypesApi(nil, nil, nil, nil, ext, nil, fixedActor{set: allTypeSet()}))

	w := doJSON(r, http.MethodGet, "/admin/types/1/extend", "")
	if w.Code != http.StatusOK {
		t.Fatalf("extend status = %d (body=%s)", w.Code, w.Body.String())
	}
	var resp extendView
	if err := json.Unmarshal(decode(t, w).Data, &resp); err != nil {
		t.Fatalf("decode extend: %v", err)
	}
	if resp.Mid != 1 {
		t.Fatalf("mid = %d, want 1", resp.Mid)
	}
	area, ok := resp.Extend["area"].([]any)
	if !ok || len(area) != 2 || area[0] != "大陆" || area[1] != "香港" {
		t.Fatalf("extend.area = %#v", resp.Extend["area"])
	}

	// unknown query key → 422
	wantErr(t, doJSON(r, http.MethodGet, "/admin/types/1/extend?nope=1", ""),
		http.StatusUnprocessableEntity, "validation_failed")
	// missing id → 404
	wantErr(t, doJSON(r, http.MethodGet, "/admin/types/999/extend", ""), http.StatusNotFound, "not_found")
}

// ——— V08812: i18n upsert ———

func TestI18nUpsert(t *testing.T) {
	store := i18n.NewMemoryStore()
	store.SetDefaultName(i18n.KindType, 1, "top")
	i18nSvc := i18n.New(store)
	r := newRouter(NewTypesApi(nil, nil, nil, nil, nil, i18nSvc, fixedActor{set: allTypeSet()}))

	w := doJSON(r, http.MethodPut, "/admin/types/1/i18n/en", `{"name":"Top"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("i18n status = %d (body=%s)", w.Code, w.Body.String())
	}
	var resp i18nView
	if err := json.Unmarshal(decode(t, w).Data, &resp); err != nil {
		t.Fatalf("decode i18n: %v", err)
	}
	if resp.Lang != "en" || resp.Name != "Top" || resp.Status != 1 || resp.Source != "manual" {
		t.Fatalf("i18n = %+v", resp)
	}

	// default language write → 422 (deliberate divergence from v11's ignored row)
	wantErr(t, doJSON(r, http.MethodPut, "/admin/types/1/i18n/zh-Hans", `{"name":"X"}`),
		http.StatusUnprocessableEntity, "validation_failed")
	// unsupported lang → 422
	wantErr(t, doJSON(r, http.MethodPut, "/admin/types/1/i18n/xx", `{"name":"X"}`),
		http.StatusUnprocessableEntity, "validation_failed")
	// missing type → 404
	wantErr(t, doJSON(r, http.MethodPut, "/admin/types/999/i18n/en", `{"name":"X"}`),
		http.StatusNotFound, "not_found")
}

// ——— V08251 / V08320: duplicates preview + clean ———

func TestDuplicatesPreviewAndClean(t *testing.T) {
	store := typedupe.NewMemoryStore()
	store.AddType(typedupe.Type{ID: 1, Name: "dup", En: "dup1", Mid: 1})
	store.AddType(typedupe.Type{ID: 2, Name: "dup", En: "dup2", Mid: 1})
	dupe := typedupe.New(store)
	r := newRouter(NewTypesApi(nil, nil, nil, dupe, nil, nil, fixedActor{set: allTypeSet()}))

	w := doJSON(r, http.MethodGet, "/admin/types/duplicates", "")
	if w.Code != http.StatusOK {
		t.Fatalf("preview status = %d (body=%s)", w.Code, w.Body.String())
	}
	var resp struct {
		Groups []previewGroupView `json:"groups"`
	}
	if err := json.Unmarshal(decode(t, w).Data, &resp); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if len(resp.Groups) != 1 || resp.Groups[0].RecommendedKeep != 1 || len(resp.Groups[0].Items) != 2 {
		t.Fatalf("groups = %+v", resp.Groups)
	}

	w = doJSON(r, http.MethodPost, "/admin/types/duplicates/clean", `{"actions":[{"keep_id":1,"delete_ids":[2]}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clean status = %d (body=%s)", w.Code, w.Body.String())
	}
	var clean typedupe.CleanResult
	if err := json.Unmarshal(decode(t, w).Data, &clean); err != nil {
		t.Fatalf("decode clean: %v", err)
	}
	if clean.Deleted != 1 || clean.BackupID <= 0 {
		t.Fatalf("clean = %+v", clean)
	}

	// illegal clean (keep among delete_ids) → 422
	wantErr(t, doJSON(r, http.MethodPost, "/admin/types/duplicates/clean",
		`{"actions":[{"keep_id":1,"delete_ids":[1]}]}`),
		http.StatusUnprocessableEntity, "validation_failed")
}

// ——— V08468 / not_found mapping for update ———

func TestUpdateNotFound(t *testing.T) {
	tax := taxonomy.New(taxonomy.NewMemoryStore(taxonomy.Type{ID: 1, Name: "A", En: "a", Mid: 1}), nil)
	r := newRouter(NewTypesApi(tax, nil, nil, nil, nil, nil, fixedActor{set: allTypeSet()}))

	wantErr(t, doJSON(r, http.MethodPut, "/admin/types/999", `{"name":"x","en":"x","mid":1,"pid":0}`),
		http.StatusNotFound, "not_found")

	// update requires pid (v11 TypeUpdateValidate)
	wantErr(t, doJSON(r, http.MethodPut, "/admin/types/1", `{"name":"x","en":"x","mid":1}`),
		http.StatusUnprocessableEntity, "validation_failed")

	w := doJSON(r, http.MethodPut, "/admin/types/1", `{"name":"renamed","en":"a","mid":1,"pid":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update status = %d (body=%s)", w.Code, w.Body.String())
	}
}
