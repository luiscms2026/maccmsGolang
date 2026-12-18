package annex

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

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobannex "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annextool"
	"github.com/gin-gonic/gin"
)

var fixedNow = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)

func fixedClock() func() time.Time { return func() time.Time { return fixedNow } }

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

// fakeLister is a synthetic Lister that records the filter/page/per_page it was
// given and returns fixed rows.
type fakeLister struct {
	rows       []jobannex.Record
	total      int64
	err        error
	gotFilter  ListFilter
	gotPage    int
	gotPerPage int
}

func (f *fakeLister) List(_ context.Context, filter ListFilter, page, perPage int) ([]jobannex.Record, int64, error) {
	f.gotFilter = filter
	f.gotPage = page
	f.gotPerPage = perPage
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.rows, f.total, nil
}

// newTestAPI builds an AnnexApi over real annex/annextool services backed by
// in-memory dependencies, plus the given Lister and actor.
func newTestAPI(lister Lister, actor ActorResolver) (*AnnexApi, *jobannex.MemoryStore, *jobannex.MemoryObjectStore, *annextool.MemoryLedger, *annextool.MemoryLister) {
	store := jobannex.NewMemoryStore()
	objects := jobannex.NewMemoryObjectStore()
	ledger := annextool.NewMemoryLedger()
	probe := annextool.NewMemoryProbe()
	content := annextool.NewMemoryContentStore()
	toolstore := annextool.NewMemoryToolStore()
	dirLister := annextool.NewMemoryLister()

	annexSvc := jobannex.New(store, objects, jobannex.WithNow(fixedClock()))
	toolSvc := annextool.NewToolService(ledger, objects, probe, content, toolstore,
		annextool.WithToolNow(fixedClock()),
		annextool.WithDefaultDisk("s3"),
	)
	browseSvc := annextool.NewBrowseService(dirLister, ledger)

	api := NewAnnexApi(store, annexSvc, toolSvc, browseSvc, lister, actor)
	return api, store, objects, ledger, dirLister
}

// newRouter builds a test engine with the /admin/annexes route family mounted.
func newRouter(api *AnnexApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAnnexRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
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
	var m map[string]string
	if err := json.Unmarshal(env.Data, &m); err != nil {
		return ""
	}
	return m["error"]
}

func dataMap(t *testing.T, env envelope) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

// readSet is a permission set holding the three annex.read GET actions.
func readSet() *permissions.Set {
	return permissions.NewSet(annexActionIndex, annexActionShow, annexActionFiles)
}

// deleteSet is a permission set holding the two destructive actions.
func deleteSet() *permissions.Set {
	return permissions.NewSet(annexActionDestroy, annexActionBatchDelete)
}

// seedReferenced creates a real-referenced annex row (object + ledger) via the
// annex service and returns its id.
func seedReferenced(t *testing.T, svc *jobannex.Service) int64 {
	t.Helper()
	rec, err := svc.Create(context.Background(), jobannex.NewInput{MIME: "image/jpeg", Ext: "jpg", MID: jobannex.MidVod, RID: 5}, []byte("cover"))
	if err != nil {
		t.Fatalf("seed referenced: %v", err)
	}
	return rec.ID
}

// ---- acceptance: identity & permission separation (401/403) ----

func TestAllEndpointsUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/annexes", ""},
		{http.MethodGet, "/admin/annexes/1", ""},
		{http.MethodDelete, "/admin/annexes/1", ""},
		{http.MethodPost, "/admin/annexes/delete", `{"ids":[1]}`},
		{http.MethodGet, "/admin/annexes/files", ""},
	}
	for _, tc := range cases {
		w, env := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: expected 401, got %d", tc.method, tc.path, w.Code)
		}
		if env.Code != 7 || errData(env) != "unauthorized" {
			t.Fatalf("%s %s: expected unauthorized envelope, got %#v", tc.method, tc.path, env)
		}
	}
}

func TestReadEndpointsForbiddenWithoutAnnexRead(t *testing.T) {
	// Only the destructive actions are granted — none of the annex.read GETs.
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	cases := []struct{ method, path string }{
		{http.MethodGet, "/admin/annexes"},
		{http.MethodGet, "/admin/annexes/1"},
		{http.MethodGet, "/admin/annexes/files"},
	}
	for _, tc := range cases {
		w, env := do(t, r, tc.method, tc.path, "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: expected 403, got %d", tc.method, tc.path, w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("%s %s: expected forbidden envelope, got %#v", tc.method, tc.path, env)
		}
	}
}

func TestDeleteEndpointsForbiddenWithoutManageOrDelete(t *testing.T) {
	// Only annex.read is granted — neither annex.manage nor annex.delete.
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: readSet()})
	r := newRouter(api)

	cases := []struct{ method, path, body string }{
		{http.MethodDelete, "/admin/annexes/1", ""},
		{http.MethodPost, "/admin/annexes/delete", `{"ids":[1]}`},
	}
	for _, tc := range cases {
		w, env := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: expected 403, got %d", tc.method, tc.path, w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("%s %s: expected forbidden envelope, got %#v", tc.method, tc.path, env)
		}
	}
}

func TestDeleteEndpointsAllowedWithAnnexDeleteOnly(t *testing.T) {
	// annex.delete alone (no annex.read) authorizes the destructive endpoints.
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/annexes/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 (past auth), got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "annex_not_found" {
		t.Fatalf("expected annex_not_found envelope, got %#v", env)
	}
}

// ---- acceptance: index pagination & filters ----

func TestIndexPaginatesAndPassesMidRidFilters(t *testing.T) {
	fl := &fakeLister{
		rows: []jobannex.Record{{
			ID: 2, Disk: "s3", Path: "uploads/2026/a.jpg", Hash: "h", Size: 3,
			MIME: "image/jpeg", Ext: "jpg", MID: jobannex.MidVod, RID: 5, CreatedAt: fixedNow,
		}},
		total: 1,
	}
	api, _, _, _, _ := newTestAPI(fl, fakeActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/annexes?mid=1&rid=5&page=2&per_page=10", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if fl.gotPage != 2 || fl.gotPerPage != 10 {
		t.Fatalf("lister got page=%d per_page=%d, want 2/10", fl.gotPage, fl.gotPerPage)
	}
	if fl.gotFilter.MID == nil || *fl.gotFilter.MID != jobannex.MidVod {
		t.Fatalf("lister filter MID = %v, want 1", fl.gotFilter.MID)
	}
	if fl.gotFilter.RID == nil || *fl.gotFilter.RID != 5 {
		t.Fatalf("lister filter RID = %v, want 5", fl.gotFilter.RID)
	}

	d := dataMap(t, env)
	items, ok := d["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("items = %#v, want one item", d["items"])
	}
	pag, ok := d["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination = %#v, want object", d["pagination"])
	}
	if pag["page"] != float64(2) || pag["per_page"] != float64(10) || pag["total"] != float64(1) || pag["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v", pag)
	}
}

func TestIndexRejectsUnknownQueryKey(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/annexes?foo=bar", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for unknown key, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "validation_failed" {
		t.Fatalf("expected validation_failed envelope, got %#v", env)
	}
}

func TestIndexRejectsBadMid(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: readSet()})
	r := newRouter(api)

	// mid=0 is the "unreferenced" sentinel and is not in the AnnexMid whitelist.
	// mid=4294967297 overflows int32 (P2-1: must not wrap back to 1).
	for _, q := range []string{"mid=0", "mid=abc", "mid=4294967297", "rid=0", "referenced=2", "per_page=101", "page=0"} {
		w, env := do(t, r, http.MethodGet, "/admin/annexes?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q: expected 422, got %d", q, w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("%q: expected validation_failed envelope, got %#v", q, env)
		}
	}
}

// ---- acceptance: show ----

func TestShowReturnsRecord(t *testing.T) {
	api, store, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: readSet()})
	rec, err := store.Create(context.Background(), &jobannex.Record{
		Disk: "s3", Path: "uploads/2026/a.jpg", Hash: "h", Size: 3, MIME: "image/jpeg",
		Ext: "jpg", OriginalName: "a.jpg", MID: jobannex.MidVod, RID: 5, CreatedAt: fixedNow,
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/annexes/"+itoa(rec.ID), "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["id"] != float64(rec.ID) || d["mid"] != float64(jobannex.MidVod) || d["rid"] != float64(5) || d["path"] != "uploads/2026/a.jpg" {
		t.Fatalf("record view = %#v", d)
	}
}

func TestShowNotFound(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/annexes/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "annex_not_found" {
		t.Fatalf("expected annex_not_found envelope, got %#v", env)
	}
}

// ---- acceptance: destroy reference guard & force ----

func TestDestroyReferencedWithoutForce422RowAndObjectStay(t *testing.T) {
	api, store, objects, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	// Rebuild the annex service over the same store/objects to seed a row.
	svc := jobannex.New(store, objects, jobannex.WithNow(fixedClock()))
	id := seedReferenced(t, svc)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/annexes/"+itoa(id), "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for referenced delete without force, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "annex_in_use" {
		t.Fatalf("expected annex_in_use envelope, got %#v", env)
	}
	if rec, err := store.FindByID(context.Background(), id); err != nil || rec == nil {
		t.Fatalf("ledger row mutated on refused delete: (%v, %v)", rec, err)
	}
	row, _ := store.FindByID(context.Background(), id)
	if !objects.Has(row.Path) {
		t.Fatal("object deleted on refused delete")
	}
}

func TestDestroyForceDeletesObjectAndRow(t *testing.T) {
	api, store, objects, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	svc := jobannex.New(store, objects, jobannex.WithNow(fixedClock()))
	id := seedReferenced(t, svc)
	row, _ := store.FindByID(context.Background(), id)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/annexes/"+itoa(id)+"?force=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for force delete, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if rec, _ := store.FindByID(context.Background(), id); rec != nil {
		t.Fatal("ledger row still present after force delete")
	}
	if objects.Has(row.Path) {
		t.Fatal("object still present after force delete")
	}
}

func TestDestroyRejectsEmptyForce(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	// ?force present-but-empty (and the bare ?force) must be 422, not silently
	// treated as force=false (P2-2): only the literal "0"/"1" are accepted.
	for _, q := range []string{"?force=", "?force", "?force=2"} {
		w, env := do(t, r, http.MethodDelete, "/admin/annexes/1"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q: expected 422, got %d", q, w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("%q: expected validation_failed envelope, got %#v", q, env)
		}
	}
}

func TestDestroyNotFound404(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/annexes/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "annex_not_found" {
		t.Fatalf("expected annex_not_found envelope, got %#v", env)
	}
}

func TestDestroyRejectsUnknownQueryKey(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/annexes/1?foo=1", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for unknown key, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "validation_failed" {
		t.Fatalf("expected validation_failed envelope, got %#v", env)
	}
}

// ---- acceptance: batch delete ----

func TestBatchDeleteReferencedRefused422NothingDeleted(t *testing.T) {
	api, _, objects, ledger, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	used, err := ledger.Create(context.Background(), &jobannex.Record{
		Disk: "s3", Path: "uploads/used.jpg", Hash: "h", Size: 1, MIME: "image/jpeg",
		Ext: "jpg", MID: jobannex.MidArt, RID: 9, CreatedAt: fixedNow,
	})
	if err != nil {
		t.Fatalf("seed used: %v", err)
	}
	if err := objects.Put(context.Background(), used.Path, []byte("u"), ""); err != nil {
		t.Fatal(err)
	}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/annexes/delete", `{"ids":[`+itoa(used.ID)+`]}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for whole-batch refusal, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "annex_in_use" {
		t.Fatalf("expected annex_in_use envelope, got %#v", env)
	}
	if ledger.RowCount() != 1 || !objects.Has(used.Path) {
		t.Fatalf("whole-batch refusal deleted data: rows=%d object=%v", ledger.RowCount(), objects.Has(used.Path))
	}
}

func TestBatchDeleteSucceeds(t *testing.T) {
	api, _, objects, ledger, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	free, err := ledger.Create(context.Background(), &jobannex.Record{
		Disk: "s3", Path: "uploads/free.jpg", Hash: "h", Size: 1, MIME: "image/jpeg",
		Ext: "jpg", CreatedAt: fixedNow,
	})
	if err != nil {
		t.Fatalf("seed free: %v", err)
	}
	if err := objects.Put(context.Background(), free.Path, []byte("f"), ""); err != nil {
		t.Fatal(err)
	}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/annexes/delete", `{"ids":[`+itoa(free.ID)+`]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	deleted, ok := d["deleted"].([]any)
	if !ok || len(deleted) != 1 {
		t.Fatalf("deleted = %#v, want one", d["deleted"])
	}
	if ledger.RowCount() != 0 || objects.Has(free.Path) {
		t.Fatalf("batch delete left rows=%d object=%v", ledger.RowCount(), objects.Has(free.Path))
	}
}

func TestBatchDeleteRejectsBadBody(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	cases := []struct{ name, body string }{
		{"unknown key", `{"ids":[1],"x":1}`},
		{"zero count", `{}`},
		{"bad id", `{"ids":[0]}`},
		{"bad id string", `{"ids":["abc"]}`},
		{"empty path", `{"paths":[""]}`},
		{"non-bool force", `{"ids":[1],"force":"yes"}`},
	}
	for _, tc := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/annexes/delete", tc.body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: expected 422, got %d (body %s)", tc.name, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("%s: expected validation_failed envelope, got %#v", tc.name, env)
		}
	}
}

// ---- acceptance: files browse path validation ----

func TestFilesRejectsInvalidPath(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: readSet()})
	r := newRouter(api)

	// v11 assertValidPath: must start with upload/ or uploads/, end with "/",
	// no .././empty/backslash segments.
	for _, q := range []string{"etc/", "uploads/../etc/", "upload", "uploads/a\\b/"} {
		w, env := do(t, r, http.MethodGet, "/admin/annexes/files?path="+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("path=%q: expected 422, got %d (body %s)", q, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("path=%q: expected validation_failed envelope, got %#v", q, env)
		}
	}
}

func TestFilesListsRoots(t *testing.T) {
	api, _, _, _, dirLister := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: readSet()})
	dirLister.PutDir("upload")
	dirLister.PutDir("uploads")
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/annexes/files", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["path"] != "" {
		t.Fatalf("path = %#v, want ''", d["path"])
	}
	dirs, ok := d["dirs"].([]any)
	if !ok || len(dirs) != 2 {
		t.Fatalf("dirs = %#v, want two roots", d["dirs"])
	}
}

func TestFilesRejectsUnknownQueryKey(t *testing.T) {
	api, _, _, _, _ := newTestAPI(&fakeLister{}, fakeActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/annexes/files?foo=1", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for unknown key, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "validation_failed" {
		t.Fatalf("expected validation_failed envelope, got %#v", env)
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
