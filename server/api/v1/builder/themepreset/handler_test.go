package themepreset

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	themedesignsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedesign"
	themepresetsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themepreset"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// fixedBase is the deterministic clock origin; seqClock advances one millisecond
// per call so history timestamps (YmdHis + 3 ms digits) are distinct.
var fixedBase = time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)

type seqClock struct{ t time.Time }

func (c *seqClock) now() time.Time {
	t := c.t
	c.t = c.t.Add(time.Millisecond)
	return t
}

// staticActor is a synthetic ActorResolver returning a fixed permission set and
// optional error, mirroring the test stand-ins of the sibling adapters.
type staticActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, s.err
}

var errResolve = errors.New("themepreset: resolve failed")

func wildcardSet() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func publishSet() *permissions.Set { return permissions.NewSet(themeDesignCreateFromPreset) }

func readSet() *permissions.Set {
	return permissions.NewSet(permissions.Action{Path: "/admin/theme-design/:dir/draft", Method: http.MethodGet})
}

// newService builds a themepreset.Service over an in-memory object store with a
// deterministic clock.
func newService(t *testing.T, opts ...themepresetsvc.Option) (*themepresetsvc.Service, *storage.MemoryObjectStore) {
	t.Helper()
	store := storage.NewMemoryObjectStore()
	clock := &seqClock{t: fixedBase}
	all := append([]themepresetsvc.Option{themepresetsvc.WithClock(clock.now)}, opts...)
	return themepresetsvc.New(store, all...), store
}

// newRouter builds a test engine with the endpoint mounted on the /admin group,
// exactly the prefix the integrator owns.
func newRouter(api *ThemePresetApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitThemePresetRouter(r.Group("/admin"), api)
	return r
}

// seedDir makes a theme dir "exist" by writing a current.json pointer (the
// object-storage existence criterion used by the service's dirExists).
func seedDir(t *testing.T, store *storage.MemoryObjectStore, dir string) {
	t.Helper()
	if err := store.Put(context.Background(), storage.CurrentKey(dir), []byte(`{"version":"seed","published_at":0}`)); err != nil {
		t.Fatal(err)
	}
}

// do drives the real handler through a gin engine with an optional JSON body.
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

const responseERROR = 7

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

// decodeErr decodes an error envelope and returns the v11 machine code.
func decodeErr(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error body %q: %v", w.Body.String(), err)
	}
	if env.Code != responseERROR {
		t.Fatalf("code = %d, want %d (%s)", env.Code, responseERROR, w.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	code, _ := m["error"].(string)
	return code
}

// createResult is the decoded POST create-from-preset payload
// {dir, new_theme, version, history_ts}.
type createResult struct {
	Dir       string `json:"dir"`
	NewTheme  string `json:"new_theme"`
	Version   string `json:"version"`
	HistoryTS string `json:"history_ts"`
}

// decodeCreate decodes a create-from-preset success response body.
func decodeCreate(t *testing.T, w *httptest.ResponseRecorder) createResult {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%s)", env.Code, w.Body.String())
	}
	var p createResult
	if err := json.Unmarshal(env.Data, &p); err != nil {
		t.Fatalf("decode create data %q: %v", env.Data, err)
	}
	return p
}

// draftKeyOf reproduces the service's draft.json object key for a dir.
func draftKeyOf(dir string) string { return storage.DirPrefix(dir) + "/draft.json" }

// presetIDOf reads attributes.preset_id from a stored draft.json.
func presetIDOf(t *testing.T, store *storage.MemoryObjectStore, key string) string {
	t.Helper()
	b, err := store.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("read %s: %v", key, err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal %s: %v", key, err)
	}
	attrs, _ := m["attributes"].(map[string]any)
	s, _ := attrs["preset_id"].(string)
	return s
}

// TestD06 is the domain-06 builder entry for the create-from-preset HTTP layer
// (06-builder.md §A5, the new contract; no trace.tsv V number yet). The
// service-level state machine is covered in service/builder/themepreset; these
// subtests assert the HTTP mapping only: the GVA code/data/msg envelope, the
// theme_design.publish permission gate (before any store access), the error-code
// → status mapping (theme_design_dir_exists → 409, validation_failed → 422),
// and the "clone failure leaves no draft" counter-example.
func TestD06(t *testing.T) {
	t.Run("create_from_preset_success_clones_scaffold", testCreateSuccess)
	t.Run("create_from_preset_invalid_dir_422", testCreateInvalidDir)
	t.Run("create_from_preset_reserved_dir_422", testCreateReservedDir)
	t.Run("create_from_preset_existing_dir_409", testCreateExistingDir)
	t.Run("create_from_preset_empty_name_422", testCreateEmptyName)
	t.Run("create_from_preset_bad_body_422", testCreateBadBody)
	t.Run("create_from_preset_permission_publish_required", testCreatePermission)
	t.Run("create_from_preset_clone_failure_500_no_draft", testCreateCloneFailure)
}

// Legal preset clone: 200 with {dir,new_theme,version,history_ts}; draft.json
// carries preset_id; the source package is untouched.
func testCreateSuccess(t *testing.T) {
	svc, store := newService(t)
	api := NewThemePresetApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	const src = "manage"
	const target = "pbfrompre"
	seedDir(t, store, src)
	srcBefore, err := store.Get(context.Background(), storage.CurrentKey(src))
	if err != nil {
		t.Fatalf("read source current.json: %v", err)
	}

	body := `{"preset_id":"preset-clean","new_dir":"pbfrompre","new_name":"From Preset"}`
	w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	res := decodeCreate(t, w)
	if res.Dir != target || res.NewTheme != target {
		t.Fatalf("dir/new_theme = %q/%q, want %q", res.Dir, res.NewTheme, target)
	}
	if res.Version == "" {
		t.Fatal("version = empty, want a new version")
	}
	if len(res.HistoryTS) != 17 {
		t.Fatalf("history_ts = %q, want 17 digits", res.HistoryTS)
	}

	if got := presetIDOf(t, store, draftKeyOf(target)); got != "preset-clean" {
		t.Fatalf("draft.attributes.preset_id = %q, want preset-clean", got)
	}
	// The source package is untouched: no draft.json, current.json byte-identical.
	if _, err := store.Get(context.Background(), draftKeyOf(src)); err == nil {
		t.Fatal("source draft.json created, want source untouched")
	}
	srcAfter, err := store.Get(context.Background(), storage.CurrentKey(src))
	if err != nil || string(srcBefore) != string(srcAfter) {
		t.Fatalf("source current.json changed: before %q after %q (err %v)", srcBefore, srcAfter, err)
	}
}

// Invalid new-dir names (v11 controller-boundary strict regex) → 422 and zero
// store writes.
func testCreateInvalidDir(t *testing.T) {
	svc, store := newService(t)
	api := NewThemePresetApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	cases := []string{
		"a",                           // too short
		"1abc",                        // must start with a letter
		"-abc",                        // must start with a letter
		"_abc",                        // must start with a letter
		"a b",                         // space
		"dir/name",                    // slash
		".hidden",                     // dot
		"PbFromPre",                   // uppercase (v11 validator is strictly lowercase)
		"pb frompre",                  // embedded space
		"a" + strings.Repeat("x", 32), // 33 chars (too long: >32)
	}

	for _, dir := range cases {
		body := `{"preset_id":"preset-clean","new_dir":"` + dir + `","new_name":"N"}`
		w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("dir %q: status = %d, want 422 (body %s)", dir, w.Code, w.Body.String())
		}
		if code := decodeErr(t, w); code != "validation_failed" {
			t.Fatalf("dir %q: error code = %q, want validation_failed", dir, code)
		}
	}
	if keys, _ := store.List(context.Background(), storage.DirPrefix("")+"/"); len(keys) != 0 {
		t.Fatalf("objects written despite invalid dir: %v", keys)
	}
}

// Reserved dirs (np2-starter / pb-starter / starter) → 422 validation_failed.
func testCreateReservedDir(t *testing.T) {
	svc, store := newService(t)
	api := NewThemePresetApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	for _, dir := range []string{"np2-starter", "pb-starter", "starter"} {
		body := `{"preset_id":"preset-clean","new_dir":"` + dir + `","new_name":"N"}`
		w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("reserved dir %q: status = %d, want 422 (body %s)", dir, w.Code, w.Body.String())
		}
		if code := decodeErr(t, w); code != "validation_failed" {
			t.Fatalf("reserved dir %q: error code = %q, want validation_failed", dir, code)
		}
	}
	if keys, _ := store.List(context.Background(), storage.DirPrefix("")+"/"); len(keys) != 0 {
		t.Fatalf("objects written despite reserved dir: %v", keys)
	}
}

// An existing target dir → 409 theme_design_dir_exists, and no draft is written.
func testCreateExistingDir(t *testing.T) {
	svc, store := newService(t)
	api := NewThemePresetApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	const target = "existing"
	seedDir(t, store, target)

	body := `{"preset_id":"preset-clean","new_dir":"existing","new_name":"N"}`
	w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", body)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "theme_design_dir_exists" {
		t.Fatalf("error code = %q, want theme_design_dir_exists", code)
	}
	if _, err := store.Get(context.Background(), draftKeyOf(target)); err == nil {
		t.Fatal("draft.json written for conflicting target, want none")
	}
}

// An empty/whitespace name → 422 validation_failed.
func testCreateEmptyName(t *testing.T) {
	svc, store := newService(t)
	api := NewThemePresetApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	for _, name := range []string{"", "   "} {
		body := `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":"` + name + `"}`
		w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("name %q: status = %d, want 422 (body %s)", name, w.Code, w.Body.String())
		}
		if code := decodeErr(t, w); code != "validation_failed" {
			t.Fatalf("name %q: error code = %q, want validation_failed", name, code)
		}
	}
	if keys, _ := store.List(context.Background(), storage.DirPrefix("")+"/"); len(keys) != 0 {
		t.Fatalf("objects written despite empty name: %v", keys)
	}
}

// Bad body shapes (absent/null/wrong-type/over-long required fields) → 422.
func testCreateBadBody(t *testing.T) {
	svc, store := newService(t)
	api := NewThemePresetApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	for name, body := range map[string]string{
		"empty":          `{}`,
		"missing_preset": `{"new_dir":"newtheme","new_name":"N"}`,
		"null_preset":    `{"preset_id":null,"new_dir":"newtheme","new_name":"N"}`,
		"empty_preset":   `{"preset_id":"","new_dir":"newtheme","new_name":"N"}`,
		"long_preset":    `{"preset_id":"` + strings.Repeat("p", 65) + `","new_dir":"newtheme","new_name":"N"}`,
		"missing_dir":    `{"preset_id":"preset-clean","new_name":"N"}`,
		"null_dir":       `{"preset_id":"preset-clean","new_dir":null,"new_name":"N"}`,
		"empty_dir":      `{"preset_id":"preset-clean","new_dir":"","new_name":"N"}`,
		"missing_name":   `{"preset_id":"preset-clean","new_dir":"newtheme"}`,
		"null_name":      `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":null}`,
		"empty_name":     `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":""}`,
		"long_name":      `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":"` + strings.Repeat("n", 101) + `"}`,
		"long_intro":     `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":"N","new_intro":"` + strings.Repeat("i", 501) + `"}`,
		"non_string_dir": `{"preset_id":"preset-clean","new_dir":1,"new_name":"N"}`,
		"base_dir_set":   `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":"N","base_dir":"manage"}`,
		"not_json":       `not-json`,
	} {
		t.Run(name, func(t *testing.T) {
			w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if code := decodeErr(t, w); code != "validation_failed" {
				t.Fatalf("error code = %q, want validation_failed", code)
			}
		})
	}
	if keys, _ := store.List(context.Background(), storage.DirPrefix("")+"/"); len(keys) != 0 {
		t.Fatalf("objects written despite bad body: %v", keys)
	}
}

// A read-only actor is denied (403) and the service is never reached.
func testCreatePermission(t *testing.T) {
	svc, store := newService(t)
	seedDir(t, store, "manage")
	r := newRouter(NewThemePresetApi(svc, staticActor{id: 1, set: readSet()}))

	w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":"N"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
	if keys, _ := store.List(context.Background(), storage.DirPrefix("newtheme")+"/"); len(keys) != 0 {
		t.Fatalf("objects written despite permission denial: %v", keys)
	}
}

// Fault injection: a clone failure surfaces as 500 internal_error and leaves no
// draft.json (the design blobs are written only after a successful version
// write).
func testCreateCloneFailure(t *testing.T) {
	failing := themedesignsvc.ClonerFunc(func(context.Context, string, string, map[string]string, map[string]any) (*string, error) {
		return nil, errors.New("injected clone failure: secret detail")
	})
	svc, store := newService(t, themepresetsvc.WithCloner(failing))
	api := NewThemePresetApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":"N"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "internal_error" {
		t.Fatalf("error code = %q, want internal_error", code)
	}
	if strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
	if keys, _ := store.List(context.Background(), storage.DirPrefix("newtheme")+"/"); len(keys) != 0 {
		t.Fatalf("objects written despite clone failure: %v", keys)
	}
}

// --- identity / default-deny counter-examples ------------------------------

// TestD06DenyNilActorAndResolveError covers the two remaining authorization
// boundaries shared by the endpoint: a nil actor (default deny → 403) and an
// unresolvable identity (401).
func TestD06DenyNilActorAndResolveError(t *testing.T) {
	svc, store := newService(t)
	seedDir(t, store, "manage")

	r := newRouter(NewThemePresetApi(svc, nil))
	w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":"N"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("nil-actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}

	r2 := newRouter(NewThemePresetApi(svc, staticActor{id: 1, err: errResolve}))
	w2 := do(t, r2, http.MethodPost, "/admin/theme-design/create-from-preset", `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":"N"}`)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("resolve-error status = %d, want 401 (body %s)", w2.Code, w2.Body.String())
	}
	if code := decodeErr(t, w2); code != "unauthorized" {
		t.Fatalf("error code = %q, want unauthorized", code)
	}
}

// failingListStore wraps an ObjectStore and injects a List failure, proving the
// adapter maps an object-storage read failure (the service's dir-existence
// probe) to 500 internal_error without leaking the underlying error text.
type failingListStore struct {
	inner storage.ObjectStore
	err   error
}

func (f failingListStore) Put(ctx context.Context, k string, c []byte) error {
	return f.inner.Put(ctx, k, c)
}
func (f failingListStore) Get(ctx context.Context, k string) ([]byte, error) {
	return f.inner.Get(ctx, k)
}
func (f failingListStore) Delete(ctx context.Context, k string) error { return f.inner.Delete(ctx, k) }
func (f failingListStore) Exists(ctx context.Context, k string) (bool, error) {
	return f.inner.Exists(ctx, k)
}
func (f failingListStore) List(context.Context, string) ([]string, error) { return nil, f.err }

// TestD06StoreReadFailureNoLeak is the fault-injection counter-example: an
// object-storage List failure (the first store access of the dir-existence
// check) must surface as 500 internal_error, never a silent success, and the
// underlying error text must never leak into the response.
func TestD06StoreReadFailureNoLeak(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	seedDir(t, store, "manage")
	secret := "synthetic store failure: dial tcp 10.0.0.1:3306"
	failing := failingListStore{inner: store, err: errors.New(secret)}
	clock := &seqClock{t: fixedBase}
	svc := themepresetsvc.New(failing, themepresetsvc.WithClock(clock.now))
	r := newRouter(NewThemePresetApi(svc, staticActor{id: 1, set: wildcardSet()}))

	w := do(t, r, http.MethodPost, "/admin/theme-design/create-from-preset", `{"preset_id":"preset-clean","new_dir":"newtheme","new_name":"N"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "internal_error" {
		t.Fatalf("error code = %q, want internal_error", code)
	}
	body := w.Body.String()
	for _, frag := range []string{"synthetic", "dial tcp", "10.0.0.1", "3306"} {
		if strings.Contains(body, frag) {
			t.Fatalf("internal detail leaked into response: %s", body)
		}
	}
}
