package templatefile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

const testDir = "mydir"

// staticActor is a synthetic ActorResolver returning a fixed permission set and
// optional error, mirroring the test stand-ins of the sibling cmsadmin and
// openapp adapters.
type staticActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, s.err
}

// errResolve is a sentinel error for the identity counter-example.
var errResolve = errors.New("templatefile: resolve failed")

func wildcardSet() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func readSet() *permissions.Set {
	return permissions.NewSet(templateFileReadTree, templateFileReadShow, templateFileReadHistory)
}

func writeSet() *permissions.Set {
	return permissions.NewSet(templateFileWriteSave, templateFileWriteDelete, templateFileWriteRollback)
}

// newTestAPI wires the real templatepkg.Service over an in-memory object store
// and wraps it in the HTTP adapter (防空跑: the handler must actually reach the
// service + object store, never fabricate a response).
func newTestAPI(store storage.ObjectStore, actor ActorResolver) *TemplateFileApi {
	return NewTemplateFileApi(templatepkg.New(store), actor)
}

// newRouter builds a test engine with the endpoint family mounted on the
// /admin group, exactly the prefix the integrator owns.
func newRouter(api *TemplateFileApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitTemplateFileRouter(r.Group("/admin"), api)
	return r
}

// installBaseline installs a package as the current version via the storage
// publish path, so the dir exists with an active current.json pointer.
func installBaseline(t *testing.T, store storage.ObjectStore, files map[string]string) {
	t.Helper()
	if _, err := storage.New(store).RebuildPageBuilderTheme(context.Background(), testDir, files, nil); err != nil {
		t.Fatalf("install baseline: %v", err)
	}
}

// do drives the real handler through a gin engine. body is an optional JSON
// request body; it is always sent with a JSON content type.
func do(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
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
	return w
}

// errEnvelope decodes the GVA error envelope {code:7,data:{error},msg}.
type errEnvelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// decodeErr decodes an error envelope and returns the v11 machine code.
func decodeErr(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var env errEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error body %q: %v", w.Body.String(), err)
	}
	if env.Code != responseERROR {
		t.Fatalf("code = %d, want %d (%s)", env.Code, responseERROR, w.Body.String())
	}
	code, _ := env.Data["error"].(string)
	return code
}

// dataOf decodes the GVA success envelope {code:0,data:...} into a generic map.
func dataOf(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var env struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%s)", env.Code, w.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

// fileContentOf reads a file's content through the HTTP Show endpoint and
// returns it (so the "read back" assertions go through the real handler, not
// the service directly).
func fileContentOf(t *testing.T, r *gin.Engine, relpath string) string {
	t.Helper()
	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/files/"+relpath, "")
	if w.Code != http.StatusOK {
		t.Fatalf("read-back status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	content, _ := m["content"].(string)
	return content
}

const responseERROR = 7

// TestD06 is the D06 domain entry for the template-file online-edit HTTP
// slice. It runs the six acceptance IDs (trace.tsv V40210/V40273/V40334/
// V40414/V40453/V40533): success structures, the path-traversal / non-editable
// extension / unregistered-filter rejection counter-examples, the two-snapshot
// rollback, and the identity + permission counter-examples. The service-level
// rules are covered in service/builder/templatepkg; these subtests assert the
// HTTP mapping only (status codes, envelope shape, error-code mapping, and the
// permission gate before any store access).
func TestD06(t *testing.T) {
	t.Run("V40210", func(t *testing.T) {
		t.Run("success_structure", testV40210Success)
		t.Run("missing_dir_template_invalid_422", testV40210MissingDir)
		t.Run("permission_read_required", testV40210Permission)
	})
	t.Run("V40273", func(t *testing.T) {
		t.Run("success_snapshots_newest_first", testV40273Success)
		t.Run("empty_path_422", testV40273EmptyPath)
		t.Run("permission_read_required", testV40273Permission)
	})
	t.Run("V40334", func(t *testing.T) {
		t.Run("rollback_earliest_restores_first", testV40334Rollback)
		t.Run("invalid_timestamp_422", testV40334InvalidTimestamp)
		t.Run("bad_body_422", testV40334BadBody)
		t.Run("permission_write_required", testV40334Permission)
	})
	t.Run("V40414", func(t *testing.T) {
		t.Run("success_read_content", testV40414Success)
		t.Run("not_found_404", testV40414NotFound)
		t.Run("invalid_relpath_422", testV40414InvalidRelpath)
		t.Run("permission_read_required", testV40414Permission)
	})
	t.Run("V40453", func(t *testing.T) {
		t.Run("save_and_read_back", testV40453SaveReadBack)
		t.Run("unregistered_filter_rejected_unchanged", testV40453Rejected)
		t.Run("path_traversal_zero_write", testV40453Traversal)
		t.Run("bad_body_422", testV40453BadBody)
		t.Run("permission_write_required", testV40453Permission)
	})
	t.Run("V40533", func(t *testing.T) {
		t.Run("delete_success", testV40533Delete)
		t.Run("not_found_404", testV40533NotFound)
		t.Run("permission_write_required", testV40533Permission)
	})
}

func testV40210Success(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{
		"index.twig":  "<h1>hello</h1>",
		"asset/a.css": "body{}",
		"info.ini":    "name=My",
	})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/files", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	items, ok := m["items"].([]any)
	if !ok {
		t.Fatalf("items = %T, want array (%v)", m["items"], m)
	}
	if len(items) != 3 {
		t.Fatalf("items len = %d, want 3 (%v)", len(items), items)
	}
	byPath := map[string]map[string]any{}
	for _, it := range items {
		entry, _ := it.(map[string]any)
		byPath[entry["path"].(string)] = entry
	}
	if byPath["index.twig"]["editable"] != true {
		t.Errorf("index.twig editable = %v, want true", byPath["index.twig"]["editable"])
	}
	if byPath["asset/a.css"]["editable"] != true {
		t.Errorf("asset/a.css editable = %v, want true", byPath["asset/a.css"]["editable"])
	}
	if byPath["info.ini"]["editable"] != false {
		t.Errorf("info.ini editable = %v, want false", byPath["info.ini"]["editable"])
	}
}

func testV40210MissingDir(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/does-not-exist/files", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "template_invalid" {
		t.Fatalf("error code = %q, want template_invalid", code)
	}
}

func testV40210Permission(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})

	// A write-only actor (template.file.write) must be denied the read.
	api := newTestAPI(store, staticActor{id: 1, set: writeSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/files", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("write-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}

	// Default deny (nil actor).
	api2 := newTestAPI(store, nil)
	r2 := newRouter(api2)
	w2 := do(t, r2, http.MethodGet, "/admin/templates/"+testDir+"/files", "")
	if w2.Code != http.StatusForbidden {
		t.Fatalf("nil-actor status = %d, want 403 (body %s)", w2.Code, w2.Body.String())
	}

	// Identity failure → 401.
	api3 := newTestAPI(store, staticActor{id: 1, err: errResolve})
	r3 := newRouter(api3)
	w3 := do(t, r3, http.MethodGet, "/admin/templates/"+testDir+"/files", "")
	if w3.Code != http.StatusUnauthorized {
		t.Fatalf("resolve-error status = %d, want 401 (body %s)", w3.Code, w3.Body.String())
	}

	// Read actor authorizes.
	api4 := newTestAPI(store, staticActor{id: 1, set: readSet()})
	r4 := newRouter(api4)
	w4 := do(t, r4, http.MethodGet, "/admin/templates/"+testDir+"/files", "")
	if w4.Code != http.StatusOK {
		t.Fatalf("read actor status = %d, want 200 (body %s)", w4.Code, w4.Body.String())
	}
}

func testV40273Success(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	// Two saves → two snapshots (newest first).
	if w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/index.twig", `{"content":"version-a"}`); w.Code != http.StatusOK {
		t.Fatalf("save version-a: status = %d (body %s)", w.Code, w.Body.String())
	}
	time.Sleep(5 * time.Millisecond)
	if w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/index.twig", `{"content":"version-b"}`); w.Code != http.StatusOK {
		t.Fatalf("save version-b: status = %d (body %s)", w.Code, w.Body.String())
	}

	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/file-history?path=index.twig", "")
	if w.Code != http.StatusOK {
		t.Fatalf("history status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	items, _ := m["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("snapshots = %d, want 2 (%v)", len(items), items)
	}
	first := items[0].(map[string]any)["timestamp"].(string)
	second := items[1].(map[string]any)["timestamp"].(string)
	if first <= second {
		t.Fatalf("snapshots not newest-first: %q then %q", first, second)
	}
}

func testV40273EmptyPath(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/file-history", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "validation_failed" {
		t.Fatalf("error code = %q, want validation_failed", code)
	}
}

func testV40273Permission(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: writeSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/file-history?path=index.twig", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("write-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

func testV40334Rollback(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "baseline-content"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	if w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/index.twig", `{"content":"version-a"}`); w.Code != http.StatusOK {
		t.Fatalf("save version-a: status = %d", w.Code)
	}
	time.Sleep(5 * time.Millisecond)
	if w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/index.twig", `{"content":"version-b"}`); w.Code != http.StatusOK {
		t.Fatalf("save version-b: status = %d", w.Code)
	}

	// Read the snapshot list and pick the earliest timestamp.
	hw := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/file-history?path=index.twig", "")
	items, _ := dataOf(t, hw)["items"].([]any)
	if len(items) < 2 {
		t.Fatalf("snapshots = %d, want >= 2", len(items))
	}
	earliest := items[len(items)-1].(map[string]any)["timestamp"].(string)

	body := `{"path":"index.twig","timestamp":"` + earliest + `"}`
	w := do(t, r, http.MethodPost, "/admin/templates/"+testDir+"/file-history/rollback", body)
	if w.Code != http.StatusOK {
		t.Fatalf("rollback status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := fileContentOf(t, r, "index.twig"); got != "baseline-content" {
		t.Fatalf("content after rollback = %q, want %q (first content)", got, "baseline-content")
	}
}

func testV40334InvalidTimestamp(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	if w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/index.twig", `{"content":"seed"}`); w.Code != http.StatusOK {
		t.Fatalf("seed save: status = %d", w.Code)
	}

	for _, ts := range []string{"123", "2026121520390500", "202612152039050000", "not-a-timestamp"} {
		body := `{"path":"index.twig","timestamp":"` + ts + `"}`
		w := do(t, r, http.MethodPost, "/admin/templates/"+testDir+"/file-history/rollback", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("rollback(%q) status = %d, want 422 (body %s)", ts, w.Code, w.Body.String())
		}
		if code := decodeErr(t, w); code != "validation_failed" {
			t.Fatalf("rollback(%q) error code = %q, want validation_failed", ts, code)
		}
	}
}

func testV40334BadBody(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	for name, body := range map[string]string{
		"empty":           `{}`,
		"missing_ts":      `{"path":"index.twig"}`,
		"missing_path":    `{"timestamp":"20261215203905000"}`,
		"null_ts":         `{"path":"index.twig","timestamp":null}`,
		"empty_path":      `{"path":"","timestamp":"20261215203905000"}`,
		"non_string_path": `{"path":1,"timestamp":"20261215203905000"}`,
		"not_json":        `not-json`,
	} {
		t.Run(name, func(t *testing.T) {
			w := do(t, r, http.MethodPost, "/admin/templates/"+testDir+"/file-history/rollback", body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if code := decodeErr(t, w); code != "validation_failed" {
				t.Fatalf("error code = %q, want validation_failed", code)
			}
		})
	}
}

func testV40334Permission(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPost, "/admin/templates/"+testDir+"/file-history/rollback", `{"path":"index.twig","timestamp":"20261215203905000"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

func testV40414Success(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "hello-content"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/files/index.twig", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	if m["path"] != "index.twig" {
		t.Fatalf("path = %v, want index.twig", m["path"])
	}
	if m["content"] != "hello-content" {
		t.Fatalf("content = %v, want hello-content", m["content"])
	}
	if m["editable"] != true {
		t.Fatalf("editable = %v, want true", m["editable"])
	}
	if m["size"] != float64(len("hello-content")) {
		t.Fatalf("size = %v, want %d", m["size"], len("hello-content"))
	}
}

func testV40414NotFound(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/files/nope.twig", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "not_found" {
		t.Fatalf("error code = %q, want not_found", code)
	}
}

func testV40414InvalidRelpath(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/files/index.php", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "validation_failed" {
		t.Fatalf("error code = %q, want validation_failed", code)
	}
}

func testV40414Permission(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: writeSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/files/index.twig", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("write-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

func testV40453SaveReadBack(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	// The Go equivalent of the acceptance's "合法 theme()/asset() 调用应 200".
	content := `{{ theme "logo" }}{{ asset "app.css" }}`
	body, err := json.Marshal(map[string]string{"content": content})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/index.twig", string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	if m["version"] == "" || m["version"] == nil {
		t.Fatalf("save result missing version (%v)", m)
	}
	if got := fileContentOf(t, r, "index.twig"); got != content {
		t.Fatalf("content = %q, want %q", got, content)
	}
}

func testV40453Rejected(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "safe-baseline"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/index.twig", `{"content":"{{ x|sort }}"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "template_file_rejected" {
		t.Fatalf("error code = %q, want template_file_rejected", code)
	}
	if got := fileContentOf(t, r, "index.twig"); got != "safe-baseline" {
		t.Fatalf("content after reject = %q, want %q (unchanged)", got, "safe-baseline")
	}
}

func testV40453Traversal(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	before := store.ObjectCount()
	// Non-editable extensions and a path-traversal segment both reach the
	// service through the catch-all and must be rejected validation_failed
	// with zero object-store writes (v11 TemplateFilePathGuard::isEditable /
	// isSafeRelpath; the `..` traversal is also locked at the service level in
	// service/builder/templatepkg G02).
	for _, relpath := range []string{"index.html", "index.js", "index.php", "../x.twig", "a/../x.twig"} {
		w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/"+relpath, `{"content":"x"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("save(%q) status = %d, want 422 (body %s)", relpath, w.Code, w.Body.String())
		}
		if code := decodeErr(t, w); code != "validation_failed" {
			t.Fatalf("save(%q) error code = %q, want validation_failed", relpath, code)
		}
	}
	if got := store.ObjectCount(); got != before {
		t.Fatalf("object count = %d, want %d (zero write on reject)", got, before)
	}
}

func testV40453BadBody(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	for name, body := range map[string]string{
		"empty":      `{}`,
		"null":       `{"content":null}`,
		"non_string": `{"content":1}`,
		"not_json":   `not-json`,
	} {
		t.Run(name, func(t *testing.T) {
			w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/index.twig", body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if code := decodeErr(t, w); code != "validation_failed" {
				t.Fatalf("error code = %q, want validation_failed", code)
			}
		})
	}
}

func testV40453Permission(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/files/index.twig", `{"content":"y"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

func testV40533Delete(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "index", "vod.twig": "vod"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/templates/"+testDir+"/files/vod.twig", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	// The deleted file is gone; the sibling survives.
	if w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/files/vod.twig", ""); w.Code != http.StatusNotFound {
		t.Fatalf("read deleted status = %d, want 404", w.Code)
	}
	if got := fileContentOf(t, r, "index.twig"); got != "index" {
		t.Fatalf("index.twig = %q, want %q (survives)", got, "index")
	}
}

func testV40533NotFound(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/templates/"+testDir+"/files/nope.twig", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "not_found" {
		t.Fatalf("error code = %q, want not_found", code)
	}
}

func testV40533Permission(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api := newTestAPI(store, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/templates/"+testDir+"/files/index.twig", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}
