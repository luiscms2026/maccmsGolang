package permissions

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	svcperms "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// staticActor is a synthetic ActorResolver returning a fixed permission set and
// optional error, mirroring the test stand-ins of the sibling cmsadmin and
// openapp adapters.
type staticActor struct {
	id  uint
	set *svcperms.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *svcperms.Set, error) {
	return s.id, s.set, s.err
}

// errResolve is a sentinel error for the identity counter-example.
var errResolve = errors.New("permissions: resolve failed")

// newTestCatalog builds the default catalog for tests.
func newTestCatalog(t *testing.T) *svcperms.Catalog {
	t.Helper()
	cat, err := svcperms.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog: %v", err)
	}
	return cat
}

func wildcardSet() *svcperms.Set { return svcperms.NewSet(svcperms.Wildcard) }

// resolveSet resolves point names to a permission set via the default catalog.
func resolveSet(t *testing.T, names ...string) *svcperms.Set {
	t.Helper()
	set, err := newTestCatalog(t).Resolve(names)
	if err != nil {
		t.Fatalf("Resolve(%v): %v", names, err)
	}
	return set
}

func newRouter(api *CatalogApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCatalogRouter(r.Group("/admin"), api)
	return r
}

type catalogEnvelope struct {
	Code int         `json:"code"`
	Data catalogView `json:"data"`
	Msg  string      `json:"msg"`
}

type errEnvelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doGet(t *testing.T, r *gin.Engine, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// TestD01 is the D01 domain entry for the permission-catalog HTTP slice. It
// runs the V06256 acceptance slice (reference/raw/trace.tsv line 61): the
// success structure, the system-group scope expansion, and the identity /
// permission counter-examples.
func TestD01(t *testing.T) {
	t.Run("V06256", func(t *testing.T) {
		t.Run("success_structure", testV06256SuccessStructure)
		t.Run("system_group_expands_registered_scopes", testV06256SystemGroup)
		t.Run("identity_unauthorized", testV06256Unauthorized)
		t.Run("permission_forbidden_without_admin_read", testV06256Forbidden)
		t.Run("default_deny_without_actor", testV06256DefaultDeny)
	})
}

// groupByName returns the group with the given key, failing the test when it is
// missing.
func groupByName(t *testing.T, view catalogView, key string) groupView {
	t.Helper()
	for _, g := range view.Groups {
		if g.Key == key {
			return g
		}
	}
	t.Fatalf("group %q not found in %+v", key, view.Groups)
	return groupView{}
}

// pointNames returns the point identifiers of a group in order.
func pointNames(g groupView) []string {
	names := make([]string, 0, len(g.Points))
	for _, p := range g.Points {
		names = append(names, p.Point)
	}
	return names
}

func testV06256SuccessStructure(t *testing.T) {
	cat := newTestCatalog(t)
	api := NewCatalogApi(cat, staticActor{id: 1, set: wildcardSet()}, []string{"pay", "mail"})
	r := newRouter(api)

	w := doGet(t, r, "/admin/permissions")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var env catalogEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%+v)", env.Code, env)
	}

	// total = 20 default-catalog points (12 base + 4 actor + 4 art) + 2 scope points.
	if env.Data.Total != 22 {
		t.Fatalf("total = %d, want 22 (%+v)", env.Data.Total, env.Data)
	}
	sum := 0
	for _, g := range env.Data.Groups {
		sum += len(g.Points)
	}
	if sum != env.Data.Total {
		t.Fatalf("sum of group points = %d, want total %d", sum, env.Data.Total)
	}

	// Group keys must be sorted and cover admin/config/open_app/options/system/
	// theme_display.
	wantKeys := []string{"actor", "admin", "art", "config", "open_app", "options", "system", "theme_display"}
	gotKeys := make([]string, 0, len(env.Data.Groups))
	for _, g := range env.Data.Groups {
		gotKeys = append(gotKeys, g.Key)
	}
	if !reflect.DeepEqual(gotKeys, wantKeys) {
		t.Fatalf("group keys = %v, want %v", gotKeys, wantKeys)
	}

	admin := groupByName(t, env.Data, "admin")
	if want := []string{"admin.delete", "admin.read", "admin.update"}; !reflect.DeepEqual(pointNames(admin), want) {
		t.Fatalf("admin points = %v, want %v", pointNames(admin), want)
	}
	if admin.Name != "admin" {
		t.Fatalf("admin group name = %q, want fallback %q", admin.Name, "admin")
	}
	for _, p := range admin.Points {
		if p.Name != p.Point {
			t.Fatalf("point %q name = %q, want fallback to point id", p.Point, p.Name)
		}
	}

	system := groupByName(t, env.Data, "system")
	if want := []string{"config_scope.mail", "config_scope.pay"}; !reflect.DeepEqual(pointNames(system), want) {
		t.Fatalf("system points = %v, want %v", pointNames(system), want)
	}
}

func testV06256SystemGroup(t *testing.T) {
	cat := newTestCatalog(t)

	t.Run("dedupes_and_sorts_and_drops_empty", func(t *testing.T) {
		view := buildCatalog(cat, []string{"sms", "", "pay", "sms", "mail"})
		system := groupByName(t, view, "system")
		want := []string{"config_scope.mail", "config_scope.pay", "config_scope.sms"}
		if !reflect.DeepEqual(pointNames(system), want) {
			t.Fatalf("system points = %v, want %v", pointNames(system), want)
		}
	})

	t.Run("no_scopes_means_no_system_group", func(t *testing.T) {
		view := buildCatalog(cat, nil)
		for _, g := range view.Groups {
			if g.Key == "system" {
				t.Fatalf("unexpected empty system group: %+v", g)
			}
		}
		if view.Total != 20 {
			t.Fatalf("total with no scopes = %d, want 20", view.Total)
		}
	})
}

func testV06256Unauthorized(t *testing.T) {
	cat := newTestCatalog(t)
	api := NewCatalogApi(cat, staticActor{id: 1, err: errResolve}, []string{"pay"})
	r := newRouter(api)

	w := doGet(t, r, "/admin/permissions")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	var env errEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	if env.Code != 7 || env.Data["error"] != "unauthorized" {
		t.Fatalf("envelope = %+v, want code 7 / error unauthorized", env)
	}
}

func testV06256Forbidden(t *testing.T) {
	cat := newTestCatalog(t)
	// An admin holding only admin.update (or a coarse config.read) must not
	// read the catalog: the admin.read point's actions are not authorized.
	for name, set := range map[string]*svcperms.Set{
		"admin.update only": resolveSet(t, "admin.update"),
		"config.read only":  resolveSet(t, "config.read"),
		"empty set":         svcperms.NewSet(),
	} {
		t.Run(name, func(t *testing.T) {
			api := NewCatalogApi(cat, staticActor{id: 1, set: set}, []string{"pay"})
			r := newRouter(api)
			w := doGet(t, r, "/admin/permissions")
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
			}
			var env errEnvelope
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode %q: %v", w.Body.String(), err)
			}
			if env.Code != 7 || env.Data["error"] != "forbidden" {
				t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
			}
		})
	}

	t.Run("admin.read authorizes", func(t *testing.T) {
		api := NewCatalogApi(cat, staticActor{id: 1, set: resolveSet(t, "admin.read")}, []string{"pay"})
		r := newRouter(api)
		w := doGet(t, r, "/admin/permissions")
		if w.Code != http.StatusOK {
			t.Fatalf("admin.read actor: status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})
}

func testV06256DefaultDeny(t *testing.T) {
	cat := newTestCatalog(t)
	api := NewCatalogApi(cat, nil, []string{"pay"})
	r := newRouter(api)

	w := doGet(t, r, "/admin/permissions")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	var env errEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	if env.Code != 7 || env.Data["error"] != "forbidden" {
		t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
	}
}

// TestBuildCatalogEmptyGroupsNeverNull guards the JSON wire shape: with no
// scopes the groups slice must serialize as [] (not null).
func TestBuildCatalogEmptyGroupsNeverNull(t *testing.T) {
	cat := newTestCatalog(t)
	view := buildCatalog(cat, nil)
	if view.Groups == nil {
		t.Fatal("Groups must be non-nil so JSON renders [] not null")
	}
	body, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(body), `"groups":null`) {
		t.Fatalf("groups must not serialize as null: %s", body)
	}
}
