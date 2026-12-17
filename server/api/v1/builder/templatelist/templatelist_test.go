package templatelist

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	templatelistsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatelist"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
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

// fakeLister records List calls so the permission tests can prove the service
// is never reached after a denial (防空跑: the handler must gate before the
// service, not call it and then mask the result).
type fakeLister struct {
	calls int
	names []string
	err   error
}

func (l *fakeLister) List(context.Context) ([]string, error) {
	l.calls++
	return l.names, l.err
}

// failingStore implements storage.ObjectStore with a List that always fails. It
// is fed into the real templatelist.Service to prove the adapter maps an
// object-storage read failure to 500 internal_error instead of an empty list.
type failingStore struct{ err error }

func (f failingStore) Put(context.Context, string, []byte) error    { return nil }
func (f failingStore) Get(context.Context, string) ([]byte, error)  { return nil, nil }
func (f failingStore) Delete(context.Context, string) error         { return nil }
func (f failingStore) Exists(context.Context, string) (bool, error) { return false, nil }
func (f failingStore) List(context.Context, string) ([]string, error) {
	return nil, f.err
}

// ---- helpers ------------------------------------------------------------

// readSet authorizes exactly the template.read action (a role holding the
// point carries this policy).
var readSet = permissions.NewSet(templateListAction)

func newRouter(api *TemplateListApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitTemplateListRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

// errBody is the data.error shape of a failure envelope.
type errBody struct {
	Error string `json:"error"`
}

func do(t *testing.T, r *gin.Engine) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/admin/templates", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// decodeNames decodes the data field as the flat name list.
func decodeNames(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		t.Fatalf("decode data %q: %v", raw, err)
	}
	return names
}

// decodeErr decodes the data field as the error body.
func decodeErr(t *testing.T, raw json.RawMessage) errBody {
	t.Helper()
	var b errBody
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("decode error body %q: %v", raw, err)
	}
	return b
}

// install installs one dynamic package through the real storage write path so
// its provenance + manifest satisfy the InstalledVersion criterion.
func install(t *testing.T, store *storage.MemoryObjectStore, dir string) {
	t.Helper()
	if _, err := storage.New(store).InstallMarketVersion(context.Background(), dir,
		map[string]string{"index.twig": "<h1>" + dir + "</h1>"},
		map[string]any{"name": dir}); err != nil {
		t.Fatalf("install %s: %v", dir, err)
	}
}

// TestD06 is the domain-06 builder entry for the HTTP layer of the template
// list (trace.tsv V39986). The service-level merge/dedup/sort/filter rules are
// covered in service/builder/templatelist; these subtests assert the HTTP
// mapping only: the GVA code/data/msg envelope, the template.read permission
// gate (before any service access) and the object-storage read failure → 500
// no-silent-swallow counter-example.
func TestD06(t *testing.T) {
	t.Run("V39986", func(t *testing.T) {
		t.Run("builtin_plus_installed_merged_sorted", testV39986MergedSorted)
		t.Run("empty_storage_returns_three_builtin", testV39986EmptyStorage)
		t.Run("illegal_dir_name_filtered_no_error", testV39986IllegalDirFiltered)
		t.Run("store_read_failure_explicit_500", testV39986StoreReadFailure)
		t.Run("permission_denied_without_template_read", testV39986PermissionDenied)
		t.Run("unauthorized_on_resolve_error", testV39986Unauthorized)
		t.Run("nil_actor_default_deny", testV39986NilActorDeny)
	})
}

// testV39986MergedSorted verifies the positive case over the real service: the
// three builtin themes plus the installed dynamic packages appear together in
// the GVA data array, deduplicated (a dynamic package named "kanju" must not
// appear twice) and ascending.
func testV39986MergedSorted(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	install(t, store, "mypack")
	install(t, store, "ztheme")
	install(t, store, "kanju") // dynamic override of a builtin name: dedup, not double

	api := NewTemplateListApi(templatelistsvc.New(store), fakeActor{set: readSet})
	r := newRouter(api)

	w, env := do(t, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (body %s)", env.Code, w.Body.String())
	}
	got := decodeNames(t, env.Data)
	want := []string{"default", "kanju", "lulu", "mypack", "ztheme"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("data = %v, want %v", got, want)
	}
}

// testV39986EmptyStorage verifies the boundary case: an empty object store
// yields exactly the three builtin themes through the handler envelope.
func testV39986EmptyStorage(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	api := NewTemplateListApi(templatelistsvc.New(store), fakeActor{set: readSet})
	r := newRouter(api)

	w, env := do(t, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	got := decodeNames(t, env.Data)
	want := []string{"default", "kanju", "lulu"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("data = %v, want %v", got, want)
	}
}

// testV39986IllegalDirFiltered verifies the negative case: object keys whose
// dir-name segment is illegal are silently dropped (no error, 200), while a
// valid installed package alongside them is still returned.
func testV39986IllegalDirFiltered(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	// Fully-installed dirs (provenance + manifest) with illegal names, plus a
	// path-traversal segment, written raw to bypass the write path's own guard.
	for _, dir := range []string{"bad name", "a.b", "中文"} {
		for _, key := range []string{
			"templates/" + dir + "/provenance/v1.json",
			"templates/" + dir + "/manifest/v1.json",
		} {
			if err := store.Put(context.Background(), key, []byte("{}")); err != nil {
				t.Fatalf("seed %s: %v", key, err)
			}
		}
	}
	if err := store.Put(context.Background(), "templates/../evil/current.json", []byte("{}")); err != nil {
		t.Fatalf("seed traversal: %v", err)
	}
	install(t, store, "mypack")

	api := NewTemplateListApi(templatelistsvc.New(store), fakeActor{set: readSet})
	r := newRouter(api)

	w, env := do(t, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (illegal names filtered, not an error)", env.Code)
	}
	got := decodeNames(t, env.Data)
	want := []string{"default", "kanju", "lulu", "mypack"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("data = %v, want %v", got, want)
	}
}

// testV39986StoreReadFailure verifies the fail-explicit rule: an object-storage
// read failure must surface as 500 internal_error, never a silent empty list.
// The underlying error text must not leak into the response.
func testV39986StoreReadFailure(t *testing.T) {
	secret := "synthetic store failure: dial tcp 10.0.0.1:3306"
	api := NewTemplateListApi(
		templatelistsvc.New(failingStore{err: errors.New(secret)}),
		fakeActor{set: readSet},
	)
	r := newRouter(api)

	w, env := do(t, r)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 {
		t.Fatalf("code = %d, want 7", env.Code)
	}
	if b := decodeErr(t, env.Data); b.Error != "internal_error" {
		t.Fatalf("data.error = %q, want internal_error", b.Error)
	}
	body := w.Body.String()
	for _, frag := range []string{"synthetic", "dial tcp", "10.0.0.1", "3306"} {
		if strings.Contains(body, frag) {
			t.Fatalf("internal detail leaked into response: %s", body)
		}
	}
}

// testV39986PermissionDenied verifies the authorization boundary: an admin
// without the template.read action gets 403 and the service is never reached.
func testV39986PermissionDenied(t *testing.T) {
	lister := &fakeLister{names: []string{"default", "kanju", "lulu"}}
	api := NewTemplateListApi(lister, fakeActor{set: permissions.NewSet()})
	r := newRouter(api)

	w, env := do(t, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 {
		t.Fatalf("code = %d, want 7", env.Code)
	}
	if b := decodeErr(t, env.Data); b.Error != "forbidden" {
		t.Fatalf("data.error = %q, want forbidden", b.Error)
	}
	if lister.calls != 0 {
		t.Fatalf("service.List called %d times, want 0 (permission must gate before service)", lister.calls)
	}
}

// testV39986Unauthorized verifies that an actor whose identity cannot be
// resolved is mapped to 401, not 403.
func testV39986Unauthorized(t *testing.T) {
	lister := &fakeLister{names: []string{"default", "kanju", "lulu"}}
	api := NewTemplateListApi(lister, fakeActor{err: errors.New("invalid token")})
	r := newRouter(api)

	w, env := do(t, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "unauthorized" {
		t.Fatalf("data.error = %q, want unauthorized", b.Error)
	}
	if lister.calls != 0 {
		t.Fatalf("service.List called %d times, want 0", lister.calls)
	}
}

// testV39986NilActorDeny verifies default deny: a nil ActorResolver must reject
// the request (the adapter can never surface the list without a wired
// authorizer) and must not reach the service.
func testV39986NilActorDeny(t *testing.T) {
	lister := &fakeLister{names: []string{"default", "kanju", "lulu"}}
	api := NewTemplateListApi(lister, nil)
	r := newRouter(api)

	w, env := do(t, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "forbidden" {
		t.Fatalf("data.error = %q, want forbidden", b.Error)
	}
	if lister.calls != 0 {
		t.Fatalf("service.List called %d times, want 0", lister.calls)
	}
}
