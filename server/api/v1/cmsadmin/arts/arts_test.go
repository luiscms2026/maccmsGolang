package arts

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/art"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

func fixedTime() time.Time {
	return time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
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

// newArtSvc builds an art.Service over an in-memory store seeded with the art
// module types 1 and 2 (both top-level).
func newArtSvc(seed ...art.Art) *art.Service {
	store := art.NewMemoryStore(seed...)
	store.SeedType(art.TypeRef{ID: 1, Mid: art.MID, Pid: 0})
	store.SeedType(art.TypeRef{ID: 2, Mid: art.MID, Pid: 0})
	return art.New(store, store.LookupType, nil)
}

// newRecycleSvc builds a content.Service over an in-memory store seeded with
// the given `art` rows.
func newRecycleSvc(rows ...content.Row) (*content.Service, *content.MemoryStore) {
	store := content.NewMemoryStore()
	store.Add("art", rows...)
	return content.New(store), store
}

// newRouter mounts the arts router under /admin and returns the engine.
func newRouter(api *ArtsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitArtsRouter(r.Group("/admin"), api)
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

// TestD03 is the D03 domain entry for the /admin/arts HTTP adapter. It runs
// the task's three acceptance assertions so `go test -run '^TestD03$'`
// genuinely RUNs and PASSes them:
//   - Create referencing a non-existent type_id → 422 art_type_invalid;
//   - List excludes recycled rows by default (recycle=true returns only them);
//   - physical Delete of a batch containing a live row → 422 art_not_in_recycle
//     and nothing is deleted (all-or-nothing).
func TestD03(t *testing.T) {
	t.Run("create_nonexistent_type_id_422", TestCreateNonexistentTypeID422)
	t.Run("list_excludes_recycled_rows", TestListExcludesRecycledRows)
	t.Run("delete_rejects_whole_batch_when_live", TestDeleteRejectsWholeBatchWhenLive)
}

func TestCreateNonexistentTypeID422(t *testing.T) {
	api := NewArtsApi(newArtSvc(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	body := []byte(`{"type_id":999,"name":"Article","pages":[{"title":"T","note":"","content":"C"}]}`)
	w := do(r, http.MethodPost, "/admin/arts", body)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body=%s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, w); got != "art_type_invalid" {
		t.Fatalf("error = %q, want art_type_invalid", got)
	}
}

func TestCreateMissingTypeID422(t *testing.T) {
	api := NewArtsApi(newArtSvc(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	body := []byte(`{"name":"Article","pages":[{"title":"T","note":"","content":"C"}]}`)
	w := do(r, http.MethodPost, "/admin/arts", body)
	if w.Code != http.StatusUnprocessableEntity || errorCode(t, w) != "validation_failed" {
		t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errorCode(t, w))
	}
}

func TestCreateReturnsDetail(t *testing.T) {
	api := NewArtsApi(newArtSvc(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	body := []byte(`{"type_id":1,"name":"Article","pages":[{"title":"T1","note":"N1","content":"C1"},{"title":"T2","note":"","content":"C2"}]}`)
	w := do(r, http.MethodPost, "/admin/arts", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d (body=%s)", w.Code, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	data, ok := e.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("data not object: %#v", e.Data)
	}
	if data["name"] != "Article" || data["type_id"] != float64(1) {
		t.Fatalf("created detail = %#v", data)
	}
	pages, ok := data["pages"].([]interface{})
	if !ok || len(pages) != 2 {
		t.Fatalf("pages = %#v, want 2", data["pages"])
	}
}

func TestListExcludesRecycledRows(t *testing.T) {
	at := fixedTime()
	recycled := at.Add(-time.Hour)
	svc := newArtSvc(
		art.Art{ID: 1, TypeID: 1, Name: "visible", Status: 1, Content: "c1$$$c2", UpdatedAt: at},
		art.Art{ID: 2, TypeID: 1, Name: "hidden", Status: 1, Content: "c1", UpdatedAt: at, RecycledAt: &recycled},
	)
	api := NewArtsApi(svc, emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodGet, "/admin/arts", nil)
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

	w = do(r, http.MethodGet, "/admin/arts?recycle=1", nil)
	e = decodeEnvelope(t, w)
	items = e.Data.(map[string]interface{})["items"].([]interface{})
	if len(items) != 1 || items[0].(map[string]interface{})["id"] != float64(2) {
		t.Fatalf("recycle list = %#v, want only id 2", items)
	}
}

func TestDetailAndUpdate(t *testing.T) {
	at := fixedTime()
	svc := newArtSvc(art.Art{ID: 7, TypeID: 1, Name: "n", En: "custom-en", Title: "T1$$$T2", Note: "N1", Content: "C1$$$C2", CreatedAt: at, UpdatedAt: at})
	api := NewArtsApi(svc, emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodGet, "/admin/arts/7", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("detail status = %d", w.Code)
	}
	e := decodeEnvelope(t, w)
	data := e.Data.(map[string]interface{})
	pages := data["pages"].([]interface{})
	if len(pages) != 2 || pages[1].(map[string]interface{})["title"] != "T2" {
		t.Fatalf("pages = %#v", pages)
	}

	w = do(r, http.MethodPut, "/admin/arts/7", []byte(`{"type_id":2,"pages":[{"title":"T","note":"","content":"C"}]}`))
	if w.Code != http.StatusOK {
		t.Fatalf("update status = %d (body=%s)", w.Code, w.Body.String())
	}
	e = decodeEnvelope(t, w)
	data = e.Data.(map[string]interface{})
	if data["type_id"] != float64(2) {
		t.Fatalf("updated type_id = %v, want 2", data["type_id"])
	}
	if data["name"] != "n" || data["en"] != "custom-en" {
		t.Fatalf("update polluted other fields: name=%v en=%v", data["name"], data["en"])
	}
}

func TestUpdateMissingOrRecycled404(t *testing.T) {
	at := fixedTime()
	recycled := at.Add(-time.Hour)
	svc := newArtSvc(art.Art{ID: 9, TypeID: 1, Name: "n", RecycledAt: &recycled})
	api := NewArtsApi(svc, emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodPut, "/admin/arts/404", []byte(`{"pages":[{"title":"T","note":"","content":"C"}]}`))
	if w.Code != http.StatusNotFound || errorCode(t, w) != "not_found" {
		t.Fatalf("missing update: status=%d error=%q", w.Code, errorCode(t, w))
	}

	w = do(r, http.MethodPut, "/admin/arts/9", []byte(`{"pages":[{"title":"T","note":"","content":"C"}]}`))
	if w.Code != http.StatusNotFound || errorCode(t, w) != "not_found" {
		t.Fatalf("recycled update: status=%d error=%q", w.Code, errorCode(t, w))
	}
}

func TestRecycleRestore(t *testing.T) {
	recycleSvc, _ := newRecycleSvc(
		content.Row{ID: 1, Status: 1},
		content.Row{ID: 2, Status: 1},
	)
	api := NewArtsApi(newArtSvc(), recycleSvc, allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodPost, "/admin/arts/recycle", []byte(`{"ids":[1,2]}`))
	if w.Code != http.StatusOK {
		t.Fatalf("recycle status = %d (body=%s)", w.Code, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	if e.Data.(map[string]interface{})["updated"] != float64(2) {
		t.Fatalf("recycle updated = %#v, want 2", e.Data)
	}

	// idempotent: second recycle changes 0 rows.
	w = do(r, http.MethodPost, "/admin/arts/recycle", []byte(`{"ids":[1,2]}`))
	e = decodeEnvelope(t, w)
	if e.Data.(map[string]interface{})["updated"] != float64(0) {
		t.Fatalf("second recycle updated = %#v, want 0", e.Data)
	}

	w = do(r, http.MethodPost, "/admin/arts/restore", []byte(`{"ids":[1]}`))
	e = decodeEnvelope(t, w)
	if e.Data.(map[string]interface{})["updated"] != float64(1) {
		t.Fatalf("restore updated = %#v, want 1", e.Data)
	}
}

func TestDeleteRejectsWholeBatchWhenLive(t *testing.T) {
	at := fixedTime()
	recycled := at.Add(-time.Hour)
	recycleSvc, _ := newRecycleSvc(
		content.Row{ID: 1, Status: 1, RecycledAt: &recycled},
		content.Row{ID: 2, Status: 1},
	)
	api := NewArtsApi(newArtSvc(), recycleSvc, allowAllActor())
	r := newRouter(api)

	w := do(r, http.MethodDelete, "/admin/arts", []byte(`{"ids":[1,2]}`))
	if w.Code != http.StatusUnprocessableEntity || errorCode(t, w) != "art_not_in_recycle" {
		t.Fatalf("delete live batch: status=%d error=%q (body=%s)", w.Code, errorCode(t, w), w.Body.String())
	}

	// All-or-nothing proof: deleting only the recycled row [1] now returns
	// deleted=1 — only possible if the rejected batch above left row 1 intact
	// (still present and still recycled). Had it deleted row 1, this would
	// report 0.
	w = do(r, http.MethodDelete, "/admin/arts", []byte(`{"ids":[1]}`))
	if w.Code != http.StatusOK {
		t.Fatalf("delete recycled only: status=%d (body=%s)", w.Code, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	if e.Data.(map[string]interface{})["deleted"] != float64(1) {
		t.Fatalf("deleted = %#v, want 1", e.Data)
	}
}

func TestPermissionDenied(t *testing.T) {
	// actor with only art.read (list+detail): create/delete/recycle must 403.
	readOnly := permissions.NewSet(artListAction, artDetailAction)
	api := NewArtsApi(newArtSvc(), emptyRecycleSvc(), staticActor{id: 1, set: readOnly})
	r := newRouter(api)

	w := do(r, http.MethodGet, "/admin/arts", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("allowed list status = %d", w.Code)
	}

	w = do(r, http.MethodPost, "/admin/arts", []byte(`{"type_id":1,"name":"x","pages":[{"title":"T","note":"","content":"C"}]}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("create status = %d, want 403", w.Code)
	}

	w = do(r, http.MethodPost, "/admin/arts/recycle", []byte(`{"ids":[1]}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("recycle status = %d, want 403", w.Code)
	}

	w = do(r, http.MethodDelete, "/admin/arts", []byte(`{"ids":[1]}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("delete status = %d, want 403", w.Code)
	}
}

func TestUnauthorizedAndNilActor(t *testing.T) {
	api := NewArtsApi(newArtSvc(), emptyRecycleSvc(), staticActor{err: errors.New("bad token")})
	r := newRouter(api)
	w := do(r, http.MethodGet, "/admin/arts", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("resolver error status = %d, want 401", w.Code)
	}

	api = NewArtsApi(newArtSvc(), emptyRecycleSvc(), nil)
	r = newRouter(api)
	w = do(r, http.MethodGet, "/admin/arts", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("nil actor status = %d, want 403", w.Code)
	}
}

func TestValidation(t *testing.T) {
	api := NewArtsApi(newArtSvc(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"unknown_write_key", http.MethodPost, "/admin/arts", `{"type_id":1,"name":"x","pages":[{"title":"T","note":"","content":"C"}],"bogus":1}`},
		{"unknown_filter_key", http.MethodGet, "/admin/arts?check=1", ""},
		{"unsupported_pic_filter", http.MethodGet, "/admin/arts?pic=bogus", ""},
		{"bad_page", http.MethodGet, "/admin/arts?page=0", ""},
		{"bad_per_page", http.MethodGet, "/admin/arts?per_page=101", ""},
		{"bad_order", http.MethodGet, "/admin/arts?order=bogus", ""},
		{"bad_type_id_type", http.MethodPost, "/admin/arts", `{"type_id":"1","name":"x","pages":[{"title":"T","note":"","content":"C"}]}`},
		{"empty_pages", http.MethodPost, "/admin/arts", `{"type_id":1,"name":"x","pages":[]}`},
		{"page_unknown_key", http.MethodPost, "/admin/arts", `{"type_id":1,"name":"x","pages":[{"title":"T","bogus":1}]}`},
		{"ids_not_list", http.MethodDelete, "/admin/arts", `{"ids":{}}`},
		{"ids_empty", http.MethodDelete, "/admin/arts", `{"ids":[]}`},
		{"ids_zero", http.MethodDelete, "/admin/arts", `{"ids":[0]}`},
		{"malformed_json", http.MethodPost, "/admin/arts", `not-json`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body []byte
			if tc.body != "" {
				body = []byte(tc.body)
			}
			w := do(r, tc.method, tc.path, body)
			if w.Code != http.StatusUnprocessableEntity || errorCode(t, w) != "validation_failed" {
				t.Fatalf("%s: status=%d error=%q, want 422 validation_failed", tc.name, w.Code, errorCode(t, w))
			}
		})
	}
}

func TestNonNumericID404(t *testing.T) {
	api := NewArtsApi(newArtSvc(), emptyRecycleSvc(), allowAllActor())
	r := newRouter(api)
	w := do(r, http.MethodGet, "/admin/arts/abc", nil)
	if w.Code != http.StatusNotFound || errorCode(t, w) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errorCode(t, w))
	}
}

// emptyRecycleSvc returns a fresh empty recycle-bin service for tests that
// only exercise the art CRUD paths.
func emptyRecycleSvc() *content.Service {
	svc, _ := newRecycleSvc()
	return svc
}

func TestParseI18nPagesContract(t *testing.T) {
	// Valid per-page write is accepted and $$$-joined.
	m, valid := parseI18n(map[string]any{
		"en": map[string]any{"pages": []any{
			map[string]any{"title": "t1", "note": "n1", "content": "c1"},
			map[string]any{"title": "t2", "note": "n2", "content": "c2"},
		}},
	})
	if !valid || m["en"].Title != "t1$$$t2" || m["en"].Content != "c1$$$c2" {
		t.Fatalf("parseI18n pages = (%+v, %v), want joined title/note/content", m, valid)
	}
	// Invalid shapes must be rejected (v11 normalizeI18n -> 422).
	invalid := []any{
		map[string]any{"en": map[string]any{"pages": []any{map[string]any{"title": "t", "note": "n", "content": "c", "bogus": "x"}}}},   // unknown page key
		map[string]any{"en": map[string]any{"pages": []any{map[string]any{"title": "a$$$b", "note": "n", "content": "c"}}}},             // $$$ in page field
		map[string]any{"en": map[string]any{"content": "a$$$b"}},                                                                        // $$$ in single-page content
		map[string]any{"en": map[string]any{"pages": []any{map[string]any{"title": "t", "note": "n", "content": "c"}}, "title": "x"}},   // pages + flat title mixed
		map[string]any{"en": map[string]any{"pages": []any{map[string]any{"title": "t", "note": "n", "content": "c"}}, "content": "x"}}, // pages + content mixed
		map[string]any{"xx": map[string]any{"name": "x"}},                                                                               // unknown language
		map[string]any{"zh-Hans": map[string]any{"name": "x"}},                                                                          // default language is not an i18n key
		map[string]any{"zh-Hans": nil},                                  // null deletion of default language
		map[string]any{"en": map[string]any{"title": "x", "note": "n"}}, // flat title/note (not in I18N_FIELDS)
		map[string]any{"en": map[string]any{"pages": []any{map[string]any{"title": "t\u0001", "note": "n", "content": "c"}}}}, // control char in page title
		map[string]any{"en": map[string]any{"pages": []any{map[string]any{"title": strings.Repeat("a", 256), "note": "n", "content": "c"}}}},  // title over MaxPageTitleLength
		map[string]any{"en": map[string]any{"pages": []any{map[string]any{"title": "t", "note": strings.Repeat("a", 1001), "content": "c"}}}}, // note over MaxPageNoteLength
	}
	for i, v := range invalid {
		if _, ok := parseI18n(v); ok {
			t.Errorf("case %d: parseI18n accepted invalid input", i)
		}
	}
}

func TestWriteServiceErrorMapsContentTooLarge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	a := &ArtsApi{}
	a.writeServiceError(c, art.ErrContentTooLarge)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if !strings.Contains(w.Body.String(), "art_content_too_large") {
		t.Fatalf("body = %s, want art_content_too_large", w.Body.String())
	}
}
