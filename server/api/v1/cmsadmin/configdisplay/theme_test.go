package configdisplay

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedisplay"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// staticActor is a synthetic ActorResolver returning a fixed permission set and
// optional error, mirroring the test stand-ins of the sibling cmsadmin
// adapters.
type staticActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, s.err
}

// errResolve is a sentinel error for the identity counter-example.
var errResolve = errors.New("configdisplay: resolve failed")

// resolveSet resolves permission-point names to a permission set via the
// default catalog.
func resolveSet(t *testing.T, names ...string) *permissions.Set {
	t.Helper()
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog: %v", err)
	}
	set, err := cat.Resolve(names)
	if err != nil {
		t.Fatalf("Resolve(%v): %v", names, err)
	}
	return set
}

func wildcardSet() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func newRouter(api *ThemeDisplayApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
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

// newMemoryAPI builds an adapter over a shared MemoryStore + MemoryCache (the
// per-request Service is constructed fresh by the handler, so the store and
// cache model cross-request persistence).
func newMemoryAPI(actor ActorResolver) *ThemeDisplayApi {
	return NewThemeDisplayApi(themedisplay.NewMemoryStore(), themedisplay.NewMemoryCache(), actor)
}

// groupNum reads a nested numeric field from a decoded public config.
func groupNum(t *testing.T, data map[string]any, group, key string) float64 {
	t.Helper()
	m, ok := data[group].(map[string]any)
	if !ok {
		t.Fatalf("group %q = %T, want object", group, data[group])
	}
	v, ok := m[key]
	if !ok {
		t.Fatalf("group %q missing key %q", group, key)
	}
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	default:
		t.Fatalf("group %q key %q = %T, want number", group, key, v)
		return -1
	}
}

func groupStr(t *testing.T, data map[string]any, group, key string) string {
	t.Helper()
	m, ok := data[group].(map[string]any)
	if !ok {
		t.Fatalf("group %q = %T, want object", group, data[group])
	}
	v, ok := m[key]
	if !ok {
		t.Fatalf("group %q missing key %q", group, key)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("group %q key %q = %T, want string", group, key, v)
	}
	return s
}

// TestD01 is the D01 domain entry for the theme-display-config HTTP slice. It
// runs the V09474 (GET) and V09503 (PUT) acceptance slices
// (reference/raw/trace.tsv lines 95–96): success structure, partial update with
// uncommitted groups preserved, and the identity / permission / validation
// counter-examples.
func TestD01(t *testing.T) {
	t.Run("V09474", func(t *testing.T) {
		t.Run("success_returns_34_groups", testV09474Success)
		t.Run("identity_unauthorized", testV09474Unauthorized)
		t.Run("permission_forbidden_without_read", testV09474Forbidden)
		t.Run("default_deny_without_actor", testV09474DefaultDeny)
	})
	t.Run("V09503", func(t *testing.T) {
		t.Run("put_then_get_consistent", testV09503PutThenGet)
		t.Run("uncommitted_group_preserved", testV09503UncommittedPreserved)
		t.Run("unknown_group_422_no_write", testV09503UnknownGroup)
		t.Run("invalid_scalar_column_422", testV09503InvalidColumn)
		t.Run("malformed_json_422", testV09503MalformedJSON)
		t.Run("permission_forbidden_without_update", testV09503Forbidden)
		t.Run("default_deny_without_actor", testV09503DefaultDeny)
	})
}

func testV09474Success(t *testing.T) {
	api := newMemoryAPI(staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/config-display/theme", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%+v)", env.Code, env)
	}
	if len(env.Data) != 34 {
		t.Fatalf("data groups = %d, want 34", len(env.Data))
	}
	for _, g := range themedisplay.Groups {
		if _, ok := env.Data[g]; !ok {
			t.Errorf("missing group %q", g)
		}
	}
	// Scalar-wrapped shapes ({text}/{url}/{hnum}).
	if got := groupStr(t, env.Data, "head", "text"); got != "" {
		t.Fatalf("head.text = %q, want default empty", got)
	}
	if groupNum(t, env.Data, "vod", "hnum") != 6 {
		t.Fatalf("vod.hnum = %v, want default 6", groupNum(t, env.Data, "vod", "hnum"))
	}
}

func testV09474Unauthorized(t *testing.T) {
	api := newMemoryAPI(staticActor{id: 1, err: errResolve})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/config-display/theme", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || env.Data["error"] != "unauthorized" {
		t.Fatalf("envelope = %+v, want code 7 / error unauthorized", env)
	}
}

func testV09474Forbidden(t *testing.T) {
	// An admin holding only theme_display.update (or config.read) must not
	// read the theme config.
	for name, set := range map[string]*permissions.Set{
		"theme_display.update only": resolveSet(t, "theme_display.update"),
		"config.read only":          resolveSet(t, "config.read"),
		"empty set":                 permissions.NewSet(),
	} {
		t.Run(name, func(t *testing.T) {
			api := newMemoryAPI(staticActor{id: 1, set: set})
			r := newRouter(api)
			w, env := do(t, r, http.MethodGet, "/admin/config-display/theme", "")
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
			}
			if env.Code != 7 || env.Data["error"] != "forbidden" {
				t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
			}
		})
	}

	t.Run("theme_display.read authorizes", func(t *testing.T) {
		api := newMemoryAPI(staticActor{id: 1, set: resolveSet(t, "theme_display.read")})
		r := newRouter(api)
		w, _ := do(t, r, http.MethodGet, "/admin/config-display/theme", "")
		if w.Code != http.StatusOK {
			t.Fatalf("theme_display.read actor: status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})
}

func testV09474DefaultDeny(t *testing.T) {
	api := newMemoryAPI(nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/config-display/theme", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || env.Data["error"] != "forbidden" {
		t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
	}
}

func testV09503PutThenGet(t *testing.T) {
	api := newMemoryAPI(staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"vod":{"hnum":8}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if groupNum(t, env.Data, "vod", "hnum") != 8 {
		t.Fatalf("PUT response vod.hnum = %v, want 8", groupNum(t, env.Data, "vod", "hnum"))
	}

	// GET must reflect the update (same store/cache, fresh per-request Service).
	w2, env2 := do(t, r, http.MethodGet, "/admin/config-display/theme", "")
	if w2.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	if groupNum(t, env2.Data, "vod", "hnum") != 8 {
		t.Fatalf("GET vod.hnum = %v, want 8", groupNum(t, env2.Data, "vod", "hnum"))
	}
}

func testV09503UncommittedPreserved(t *testing.T) {
	api := newMemoryAPI(staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	// Seed two groups.
	if w, _ := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"vod":{"hnum":8},"head":{"text":"hello"}}`); w.Code != http.StatusOK {
		t.Fatalf("seed PUT status = %d (body %s)", w.Code, w.Body.String())
	}
	// Partial update: only vod changes; head must keep its stored value.
	w, env := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"vod":{"hnum":9}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d (body %s)", w.Code, w.Body.String())
	}
	if groupNum(t, env.Data, "vod", "hnum") != 9 {
		t.Fatalf("vod.hnum = %v, want 9", groupNum(t, env.Data, "vod", "hnum"))
	}
	if groupStr(t, env.Data, "head", "text") != "hello" {
		t.Fatalf("head.text = %q, want preserved hello", groupStr(t, env.Data, "head", "text"))
	}

	// GET agrees.
	_, env2 := do(t, r, http.MethodGet, "/admin/config-display/theme", "")
	if groupNum(t, env2.Data, "vod", "hnum") != 9 || groupStr(t, env2.Data, "head", "text") != "hello" {
		t.Fatalf("GET inconsistent: vod.hnum=%v head.text=%q", groupNum(t, env2.Data, "vod", "hnum"), groupStr(t, env2.Data, "head", "text"))
	}
}

func testV09503UnknownGroup(t *testing.T) {
	api := newMemoryAPI(staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"nope":{"x":1}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || env.Data["error"] != "validation_failed" {
		t.Fatalf("envelope = %+v, want code 7 / error validation_failed", env)
	}

	// Zero write: vod.hnum stays default 6.
	_, env2 := do(t, r, http.MethodGet, "/admin/config-display/theme", "")
	if groupNum(t, env2.Data, "vod", "hnum") != 6 {
		t.Fatalf("vod.hnum after reject = %v, want 6 (no write)", groupNum(t, env2.Data, "vod", "hnum"))
	}
}

func testV09503InvalidColumn(t *testing.T) {
	api := newMemoryAPI(staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	// vod is a scalar-wrapped group; hnum must be numeric.
	w, env := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"vod":{"hnum":"not-a-number"}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || env.Data["error"] != "validation_failed" {
		t.Fatalf("envelope = %+v, want code 7 / error validation_failed", env)
	}
	// Non-object value for a JSON group is also rejected.
	w2, env2 := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"logo":"not-an-object"}`)
	if w2.Code != http.StatusUnprocessableEntity || env2.Data["error"] != "validation_failed" {
		t.Fatalf("logo scalar: status=%d envelope=%+v, want 422 validation_failed", w2.Code, env2)
	}
}

func testV09503MalformedJSON(t *testing.T) {
	api := newMemoryAPI(staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	for _, body := range []string{`[1,2,3]`, `{"vod":`} {
		w, env := do(t, r, http.MethodPut, "/admin/config-display/theme", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d for %q, want 422 (body %s)", w.Code, body, w.Body.String())
		}
		if env.Code != 7 || env.Data["error"] != "validation_failed" {
			t.Fatalf("envelope = %+v for %q, want code 7 / error validation_failed", env, body)
		}
	}
}

func testV09503Forbidden(t *testing.T) {
	for name, set := range map[string]*permissions.Set{
		"theme_display.read only": resolveSet(t, "theme_display.read"),
		"config.update only":      resolveSet(t, "config.update"),
		"empty set":               permissions.NewSet(),
	} {
		t.Run(name, func(t *testing.T) {
			api := newMemoryAPI(staticActor{id: 1, set: set})
			r := newRouter(api)
			w, env := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"vod":{"hnum":8}}`)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
			}
			if env.Code != 7 || env.Data["error"] != "forbidden" {
				t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
			}
		})
	}

	t.Run("theme_display.update authorizes", func(t *testing.T) {
		api := newMemoryAPI(staticActor{id: 1, set: resolveSet(t, "theme_display.update")})
		r := newRouter(api)
		w, _ := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"vod":{"hnum":8}}`)
		if w.Code != http.StatusOK {
			t.Fatalf("theme_display.update actor: status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})
}

func testV09503DefaultDeny(t *testing.T) {
	api := newMemoryAPI(nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"vod":{"hnum":8}}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || env.Data["error"] != "forbidden" {
		t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
	}
}

// TestGormStoreRoundTrip exercises the handler over the real GORM adapter
// (themedisplay.NewStore, store.go) against SQLite: partial update persists,
// uncommitted columns keep their stored value, and the singleton row stays
// exactly one row. All data is synthetic and the DB lives in t.TempDir().
func TestGormStoreRoundTrip(t *testing.T) {
	db := newTestDB(t)
	api := NewThemeDisplayApi(themedisplay.NewStore(db), themedisplay.NewMemoryCache(), staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"vod":{"hnum":8},"head":{"text":"hello"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d (body %s)", w.Code, w.Body.String())
	}
	if groupNum(t, env.Data, "vod", "hnum") != 8 || groupStr(t, env.Data, "head", "text") != "hello" {
		t.Fatalf("PUT response wrong: %+v", env.Data)
	}

	// Partial update over the GORM adapter: only vod changes.
	w2, env2 := do(t, r, http.MethodPut, "/admin/config-display/theme", `{"vod":{"hnum":9}}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("PUT status = %d (body %s)", w2.Code, w2.Body.String())
	}
	if groupNum(t, env2.Data, "vod", "hnum") != 9 {
		t.Fatalf("vod.hnum = %v, want 9", groupNum(t, env2.Data, "vod", "hnum"))
	}
	if groupStr(t, env2.Data, "head", "text") != "hello" {
		t.Fatalf("head.text = %q, want preserved hello", groupStr(t, env2.Data, "head", "text"))
	}

	// Singleton invariant holds through the HTTP path.
	var count int64
	if err := db.Table("theme_display_config").Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("row count = %d, want exactly 1", count)
	}
}

// newTestDB opens a temp-file SQLite database and creates the
// theme_display_config table with the v11 column shape (same DDL the
// themedisplay package asserts). All data is synthetic.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "configdisplay.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	stmts := []string{
		`CREATE TABLE theme_display_config (
			id INTEGER PRIMARY KEY,
			logo_json TEXT,
			lazy TEXT NOT NULL DEFAULT '',
			head_text TEXT,
			foot_text TEXT,
			contact_url TEXT NOT NULL DEFAULT '',
			site_card_json TEXT,
			app_dl_json TEXT,
			home_types_json TEXT,
			vod_hnum INTEGER NOT NULL DEFAULT 6,
			hotvod_json TEXT,
			manga_json TEXT,
			art_json TEXT,
			topic_json TEXT,
			actor_json TEXT,
			rank_json TEXT,
			links_json TEXT,
			banner_json TEXT,
			theme_play_json TEXT,
			show_filter TEXT NOT NULL DEFAULT 'a|b|c|d|e',
			playlink_btn INTEGER NOT NULL DEFAULT 0,
			nav_json TEXT,
			allmenu_json TEXT,
			bnav_json TEXT,
			list_cover_json TEXT,
			color_json TEXT,
			gbook_title TEXT NOT NULL DEFAULT '留言',
			user_title TEXT NOT NULL DEFAULT '会员',
			seos_json TEXT,
			ads_json TEXT,
			cover_ratio_json TEXT,
			badge_json TEXT,
			ad_slots_json TEXT,
			homemenu_json TEXT,
			live_json TEXT,
			created_at DATETIME,
			updated_at DATETIME
		)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	return db
}
