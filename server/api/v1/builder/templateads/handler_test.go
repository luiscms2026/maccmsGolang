package templateads

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	adssvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/templateads"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

const (
	testDir    = "mydir"
	testAdsDir = "ads"
)

// staticAdsDir is a fixed ads_dir resolver double (the production wiring reads
// scope "template" key "ads_dir" through the 01-admin ConfigService; the
// adapter passes it straight through to the service).
type staticAdsDir string

func (d staticAdsDir) AdsDir(context.Context) (string, error) { return string(d), nil }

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
var errResolve = errors.New("templateads: resolve failed")

func wildcardSet() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func readSet() *permissions.Set {
	return permissions.NewSet(templateAdsReadList)
}

func writeSet() *permissions.Set {
	return permissions.NewSet(templateAdsWriteSave, templateAdsWriteDelete)
}

// newTestAPI wires the real templateads.Service over an in-memory object store
// (with a fixed ads_dir resolver and no public-URL resolver) and wraps it in
// the HTTP adapter (防空跑: the handler must actually reach the service +
// object store, never fabricate a response). The store is returned so tests
// can assert zero-write and read stored bytes directly.
func newTestAPI(store storage.ObjectStore, adsDir string, actor ActorResolver) (*TemplateAdsApi, *storage.MemoryObjectStore) {
	svc := adssvc.New(templatepkg.New(store), staticAdsDir(adsDir), nil)
	return NewTemplateAdsApi(svc, actor), store.(*storage.MemoryObjectStore)
}

// newRouter builds a test engine with the endpoint family mounted on the
// /admin group, exactly the prefix the integrator owns.
func newRouter(api *TemplateAdsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitTemplateAdsRouter(r.Group("/admin"), api)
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

const responseERROR = 7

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

// listAds drives the real List endpoint and returns the decoded items array.
func listAds(t *testing.T, r *gin.Engine) []any {
	t.Helper()
	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/ads", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	items, ok := m["items"].([]any)
	if !ok {
		t.Fatalf("items = %T, want array (%v)", m["items"], m)
	}
	return items
}

// readStored reads the current version's stored bytes for relpath directly from
// the object store, so the "byte-for-byte static resource" assertions reach the
// real storage layer rather than a fabricated response.
func readStored(t *testing.T, store storage.ObjectStore, relpath string) string {
	t.Helper()
	version, err := storage.New(store).CurrentVersion(context.Background(), testDir)
	if err != nil {
		t.Fatalf("CurrentVersion: %v", err)
	}
	if version == "" {
		t.Fatal("CurrentVersion = \"\", want a current pointer")
	}
	b, err := store.Get(context.Background(), storage.FileKey(testDir, version, relpath))
	if err != nil {
		t.Fatalf("read stored %q: %v", relpath, err)
	}
	return string(b)
}

// TestD06 is the D06 domain entry for the template-ads HTTP slice. It runs the
// three acceptance IDs (trace.tsv V40570/V40633/V40692): success structures,
// the server-code / invalid-name rejection counter-examples, the object-store
// fault injection, and the identity + permission counter-examples. The
// service-level rules are covered in service/builder/templateads; these
// subtests assert the HTTP mapping only (status codes, envelope shape,
// error-code mapping, and the permission gate before any store access).
func TestD06(t *testing.T) {
	t.Run("V40570", func(t *testing.T) {
		t.Run("list_success_structure", testV40570Success)
		t.Run("missing_dir_template_invalid_422", testV40570MissingDir)
		t.Run("permission_read_required", testV40570Permission)
	})
	t.Run("V40633", func(t *testing.T) {
		t.Run("save_and_list_readback", testV40633SaveReadBack)
		t.Run("server_code_rejected_unchanged", testV40633ServerCodeRejected)
		t.Run("invalid_name_422", testV40633InvalidName)
		t.Run("bad_body_422", testV40633BadBody)
		t.Run("object_store_failure_500_preserves_old", testV40633StoreFailure)
		t.Run("permission_write_required", testV40633Permission)
	})
	t.Run("V40692", func(t *testing.T) {
		t.Run("delete_success", testV40692Delete)
		t.Run("not_found_404", testV40692NotFound)
		t.Run("invalid_name_422", testV40692InvalidName)
		t.Run("permission_write_required", testV40692Permission)
	})
}

func testV40570Success(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{
		"index.twig":              "<h1>hello</h1>",
		"asset/ads/banner.js":     "console.log('banner');",
		"asset/ads/popup.js":      "console.log('popup');",
		"asset/other/not-ad.js":   "console.log('other');",
		"asset/ads/not-js.css":    "body{}",
		"asset/ads/sub/nested.js": "console.log('nested');",
	})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/ads", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	if m["ads_dir"] != testAdsDir {
		t.Fatalf("ads_dir = %v, want %q", m["ads_dir"], testAdsDir)
	}
	items, ok := m["items"].([]any)
	if !ok {
		t.Fatalf("items = %T, want array (%v)", m["items"], m)
	}
	if len(items) != 2 {
		t.Fatalf("items len = %d, want 2 (%v)", len(items), items)
	}
	names := make([]string, 0, len(items))
	for _, it := range items {
		entry, _ := it.(map[string]any)
		names = append(names, entry["name"].(string))
		if !strings.HasPrefix(entry["path"].(string), "asset/ads/") || !strings.HasSuffix(entry["path"].(string), ".js") {
			t.Errorf("item path %v outside asset/ads/*.js", entry["path"])
		}
		if entry["url"] != nil {
			t.Errorf("url = %v, want nil (no public URL resolver)", entry["url"])
		}
		script, _ := entry["script"].(string)
		if !strings.Contains(script, entry["name"].(string)+".js") {
			t.Errorf("script %q does not reference %s.js", script, entry["name"])
		}
	}
	if names[0] != "banner" || names[1] != "popup" {
		t.Fatalf("names = %v, want [banner popup] sorted", names)
	}
	if items[0].(map[string]any)["size"] != float64(len("console.log('banner');")) {
		t.Errorf("banner size = %v, want %d", items[0].(map[string]any)["size"], len("console.log('banner');"))
	}
}

func testV40570MissingDir(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/templates/does-not-exist/ads", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "template_invalid" {
		t.Fatalf("error code = %q, want template_invalid", code)
	}
}

func testV40570Permission(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"asset/ads/banner.js": "x"})

	// A write-only actor (template.ads.write) must be denied the read.
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: writeSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/templates/"+testDir+"/ads", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("write-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}

	// Default deny (nil actor).
	api2, _ := newTestAPI(store, testAdsDir, nil)
	r2 := newRouter(api2)
	w2 := do(t, r2, http.MethodGet, "/admin/templates/"+testDir+"/ads", "")
	if w2.Code != http.StatusForbidden {
		t.Fatalf("nil-actor status = %d, want 403 (body %s)", w2.Code, w2.Body.String())
	}

	// Identity failure → 401.
	api3, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, err: errResolve})
	r3 := newRouter(api3)
	w3 := do(t, r3, http.MethodGet, "/admin/templates/"+testDir+"/ads", "")
	if w3.Code != http.StatusUnauthorized {
		t.Fatalf("resolve-error status = %d, want 401 (body %s)", w3.Code, w3.Body.String())
	}

	// Read actor authorizes.
	api4, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: readSet()})
	r4 := newRouter(api4)
	w4 := do(t, r4, http.MethodGet, "/admin/templates/"+testDir+"/ads", "")
	if w4.Code != http.StatusOK {
		t.Fatalf("read actor status = %d, want 200 (body %s)", w4.Code, w4.Body.String())
	}
}

func testV40633SaveReadBack(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	const content = "console.log('hello from banner');"
	w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/ads/banner", `{"content":"`+content+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	// The body is stored byte-for-byte as a static resource (never executed).
	if got := readStored(t, store, "asset/ads/banner.js"); got != content {
		t.Fatalf("stored content = %q, want %q", got, content)
	}

	// It shows up in the list with the right size and script snippet.
	items := listAds(t, r)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "banner" {
		t.Fatalf("items = %v, want [banner]", items)
	}
	if items[0].(map[string]any)["size"] != float64(len(content)) {
		t.Fatalf("size = %v, want %d", items[0].(map[string]any)["size"], len(content))
	}

	// Overwrite in place is a plain success and stores the new bytes.
	w2 := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/ads/banner", `{"content":"v2"}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("overwrite status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	if got := readStored(t, store, "asset/ads/banner.js"); got != "v2" {
		t.Fatalf("stored content after overwrite = %q, want %q", got, "v2")
	}

	// A .js body that the template gate would reject (Twig tag + unregistered
	// function) is stored byte-for-byte: ad scripts are static resources, never
	// template-parsed or executed server-side.
	static := `{% if x %}y{% endif %} {{ evil() }}`
	raw, _ := json.Marshal(map[string]string{"content": static})
	w3 := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/ads/widget", string(raw))
	if w3.Code != http.StatusOK {
		t.Fatalf("static-script save status = %d, want 200 (body %s)", w3.Code, w3.Body.String())
	}
	if got := readStored(t, store, "asset/ads/widget.js"); got != static {
		t.Fatalf("stored static content = %q, want %q (byte-for-byte)", got, static)
	}
}

func testV40633ServerCodeRejected(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"asset/ads/banner.js": "safe"})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	bodies := []string{
		"<?php echo 1; ?>",
		"<% evil %>",
		"{php}evil{/php}",
		`<script language="php">evil</script>`,
	}
	for _, body := range bodies {
		before := store.ObjectCount()
		raw, err := json.Marshal(map[string]string{"content": body})
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/ads/banner", string(raw))
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("save(%q) status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if code := decodeErr(t, w); code != "template_file_rejected" {
			t.Fatalf("save(%q) error code = %q, want template_file_rejected", body, code)
		}
		if got := store.ObjectCount(); got != before {
			t.Fatalf("object count = %d, want %d (zero write on reject)", got, before)
		}
	}

	// The previously stored content is unchanged.
	if got := readStored(t, store, "asset/ads/banner.js"); got != "safe" {
		t.Fatalf("stored content after reject = %q, want %q (unchanged)", got, "safe")
	}
}

func testV40633InvalidName(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	// Single-segment invalid names (the name param cannot carry a '/', so
	// traversal is unreachable at the router; the service-level test covers it).
	// The names are URL-path-escaped so a space/non-ASCII name still reaches the
	// handler as a decoded single segment and is rejected by the service
	// whitelist (validation_failed) rather than by the HTTP request parser.
	names := []string{"a.b", "bad..name", "bad name", "café", strings.Repeat("a", 61)}
	for _, name := range names {
		before := store.ObjectCount()
		w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/ads/"+url.PathEscape(name), `{"content":"x"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("save(%q) status = %d, want 422 (body %s)", name, w.Code, w.Body.String())
		}
		if code := decodeErr(t, w); code != "validation_failed" {
			t.Fatalf("save(%q) error code = %q, want validation_failed", name, code)
		}
		if got := store.ObjectCount(); got != before {
			t.Fatalf("object count = %d, want %d (zero write on reject)", got, before)
		}
	}
}

func testV40633BadBody(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	for name, body := range map[string]string{
		"empty":      `{}`,
		"null":       `{"content":null}`,
		"non_string": `{"content":1}`,
		"not_json":   `not-json`,
	} {
		t.Run(name, func(t *testing.T) {
			w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/ads/banner", body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if code := decodeErr(t, w); code != "validation_failed" {
				t.Fatalf("error code = %q, want validation_failed", code)
			}
		})
	}
}

func testV40633StoreFailure(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"asset/ads/banner.js": "v1"})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	// Fail the manifest write of the new version (the step before current.json
	// switches), so the versioned write aborts without touching the pointer.
	store.BeforePut = func(key string) error {
		if strings.Contains(key, "/manifest/") {
			return errors.New("injected object-store failure")
		}
		return nil
	}

	w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/ads/banner", `{"content":"v2"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "internal_error" {
		t.Fatalf("error code = %q, want internal_error", code)
	}

	// The active version is unchanged: the previous content is still readable.
	if got := readStored(t, store, "asset/ads/banner.js"); got != "v1" {
		t.Fatalf("stored content after failed save = %q, want %q (old version intact)", got, "v1")
	}
}

func testV40633Permission(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPut, "/admin/templates/"+testDir+"/ads/banner", `{"content":"y"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

func testV40692Delete(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{
		"index.twig":          "index",
		"asset/ads/banner.js": "banner",
		"asset/ads/popup.js":  "popup",
	})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/templates/"+testDir+"/ads/banner", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	// The deleted entry is gone from the list; the sibling survives.
	items := listAds(t, r)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "popup" {
		t.Fatalf("items = %v, want [popup]", items)
	}
}

func testV40692NotFound(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/templates/"+testDir+"/ads/nope", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "not_found" {
		t.Fatalf("error code = %q, want not_found", code)
	}
}

func testV40692InvalidName(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	before := store.ObjectCount()
	w := do(t, r, http.MethodDelete, "/admin/templates/"+testDir+"/ads/bad..name", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "validation_failed" {
		t.Fatalf("error code = %q, want validation_failed", code)
	}
	if got := store.ObjectCount(); got != before {
		t.Fatalf("object count = %d, want %d (zero write on reject)", got, before)
	}
}

func testV40692Permission(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	installBaseline(t, store, map[string]string{"index.twig": "x"})
	api, _ := newTestAPI(store, testAdsDir, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/templates/"+testDir+"/ads/banner", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}
