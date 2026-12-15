package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/routes"
	"github.com/gin-gonic/gin"
)

// —— test doubles mirroring the lifecycle unit-test harness, but exercised
// through the public API so the adapter's wiring (not the state machine) is
// what fails on a regression.

type hookWhitelist struct{}

func (hookWhitelist) Validate(hs []string) error { return hooks.AssertKnown(hs) }

type recordingMigrator struct {
	upCalls   []string
	downCalls []string
}

func (r *recordingMigrator) MigrateUp(_ context.Context, p *lifecycle.Plugin) error {
	r.upCalls = append(r.upCalls, p.Slug)
	return nil
}

func (r *recordingMigrator) MigrateDown(_ context.Context, p *lifecycle.Plugin) error {
	r.downCalls = append(r.downCalls, p.Slug)
	return nil
}

type recordingConfigDeleter struct {
	scopes []string
}

func (r *recordingConfigDeleter) DeleteScope(_ context.Context, scope string) error {
	r.scopes = append(r.scopes, scope)
	return nil
}

type fixedRouteValidator struct{ err error }

func (f fixedRouteValidator) Validate(context.Context, string, *lifecycle.Plugin) error {
	return f.err
}

type harness struct {
	api      *PluginApi
	manager  *lifecycle.Manager
	store    *lifecycle.MemoryStore
	migrator *recordingMigrator
	configs  *recordingConfigDeleter
	slugs    []string
}

// newHarness builds a lifecycle manager over an in-memory store with the real
// hook whitelist and a recording migrator/config deleter. The route validator
// defaults to a no-op; tests that need a route failure inject one.
func newHarness(reg *lifecycle.Registry, routeErr error) *harness {
	if reg == nil {
		reg = lifecycle.Builtin()
	}
	store := lifecycle.NewMemoryStore()
	migrator := &recordingMigrator{}
	configs := &recordingConfigDeleter{}
	opts := []lifecycle.Option{
		lifecycle.WithHookValidator(hookWhitelist{}),
		lifecycle.WithMigrator(migrator),
		lifecycle.WithConfigDeleter(configs),
	}
	if routeErr != nil {
		opts = append(opts, lifecycle.WithRouteValidator(fixedRouteValidator{err: routeErr}))
	}
	mgr := lifecycle.New(reg, store, opts...)
	return &harness{
		manager:  mgr,
		store:    store,
		migrator: migrator,
		configs:  configs,
		slugs:    reg.Slugs(),
	}
}

func (h *harness) withAuthorizer(points ...string) *PluginApi {
	h.api = NewPluginApi(h.manager, h.slugs, NewPointAuthorizer(points...))
	return h.api
}

func (h *harness) row(slug string) *lifecycle.Row {
	row, err := h.store.FindBySlug(context.Background(), slug)
	if err != nil {
		panic(err)
	}
	return row
}

// installDirect performs the service-level install needed to seed a state
// before exercising an HTTP transition (the HTTP install path is itself
// covered by dedicated tests).
func (h *harness) installDirect(slug string) {
	if _, err := h.manager.Install(context.Background(), slug); err != nil {
		panic(err)
	}
}

func newRouter(api *PluginApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/plugins", api.ListPlugins)
	r.POST("/admin/plugins/:slug/install", api.InstallPlugin)
	r.POST("/admin/plugins/:slug/uninstall", api.UninstallPlugin)
	r.POST("/admin/plugins/:slug/enable", api.EnablePlugin)
	r.POST("/admin/plugins/:slug/disable", api.DisablePlugin)
	return r
}

// envelope is the GVA code/data/msg body. Data is kept raw so both object
// (error envelope) and array (list) payloads decode.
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

func assertError(t *testing.T, w *httptest.ResponseRecorder, env envelope, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("HTTP status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	if env.Code != 7 {
		t.Fatalf("envelope code = %d, want 7", env.Code)
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode error data %q: %v", env.Data, err)
	}
	if data["error"] != code {
		t.Fatalf("machine code = %#v, want %q", data["error"], code)
	}
}

// —— 权限

func TestListDefaultDenyWithoutAuthorizer(t *testing.T) {
	h := newHarness(nil, nil)
	api := NewPluginApi(h.manager, h.slugs, nil) // nil authorizer = default deny
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/plugins", "")
	assertError(t, w, env, http.StatusForbidden, "forbidden")
}

func TestEnableDeniedWithoutStatePointHasNoSideEffect(t *testing.T) {
	h := newHarness(nil, nil)
	h.installDirect("adminloginbg")
	r := newRouter(h.withAuthorizer(PointRead)) // read only: no state

	w, env := do(t, r, http.MethodPost, "/admin/plugins/adminloginbg/enable", "")
	assertError(t, w, env, http.StatusForbidden, "forbidden")

	// 无权限必须无副作用：状态仍为已安装(1)，未启用(2)。
	if got := h.row("adminloginbg"); got == nil || got.Status != lifecycle.StatusInstalled {
		t.Fatalf("denied enable must leave status installed, got %+v", got)
	}
}

func TestInstallDeniedWithoutInstallPointHasNoSideEffect(t *testing.T) {
	h := newHarness(nil, nil)
	r := newRouter(h.withAuthorizer(PointState)) // state only: no install

	w, env := do(t, r, http.MethodPost, "/admin/plugins/socialws/install", "")
	assertError(t, w, env, http.StatusForbidden, "forbidden")

	if h.row("socialws") != nil {
		t.Fatalf("denied install must not write a plugin row")
	}
	if len(h.migrator.upCalls) != 0 {
		t.Fatalf("denied install must not run migrations, got %v", h.migrator.upCalls)
	}
}

func TestPointAuthorizerMapping(t *testing.T) {
	cases := []struct {
		name   string
		points []string
		method string
		path   string
		want   int
	}{
		{name: "wildcard_allows_read", points: []string{"*"}, method: http.MethodGet, path: "/admin/plugins", want: http.StatusOK},
		{name: "read_allows_list", points: []string{PointRead}, method: http.MethodGet, path: "/admin/plugins", want: http.StatusOK},
		{name: "update_allows_install", points: []string{PointUpdate}, method: http.MethodPost, path: "/admin/plugins/aivideo/install", want: http.StatusOK},
		{name: "install_allows_install", points: []string{PointInstall}, method: http.MethodPost, path: "/admin/plugins/aivideo/install", want: http.StatusOK},
		// not installed → permission passed, 422 from the state machine.
		{name: "update_allows_uninstall", points: []string{PointUpdate}, method: http.MethodPost, path: "/admin/plugins/aivideo/uninstall", want: http.StatusUnprocessableEntity},
		{name: "uninstall_allows_uninstall", points: []string{PointUninstall}, method: http.MethodPost, path: "/admin/plugins/aivideo/uninstall", want: http.StatusUnprocessableEntity},
		{name: "update_allows_enable", points: []string{PointUpdate}, method: http.MethodPost, path: "/admin/plugins/aivideo/enable", want: http.StatusUnprocessableEntity},
		{name: "state_allows_enable", points: []string{PointState}, method: http.MethodPost, path: "/admin/plugins/aivideo/enable", want: http.StatusUnprocessableEntity},
		{name: "read_does_not_allow_install", points: []string{PointRead}, method: http.MethodPost, path: "/admin/plugins/aivideo/install", want: http.StatusForbidden},
		{name: "install_does_not_allow_uninstall", points: []string{PointInstall}, method: http.MethodPost, path: "/admin/plugins/aivideo/uninstall", want: http.StatusForbidden},
		{name: "empty_points_deny", points: nil, method: http.MethodGet, path: "/admin/plugins", want: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(nil, nil)
			r := newRouter(h.withAuthorizer(tc.points...))
			w, _ := do(t, r, tc.method, tc.path, "")
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// —— 列表

func TestListReturnsAllSevenPlugins(t *testing.T) {
	h := newHarness(nil, nil)
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodGet, "/admin/plugins", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	var list []map[string]any
	if err := json.Unmarshal(env.Data, &list); err != nil {
		t.Fatalf("decode list data %q: %v", env.Data, err)
	}
	if len(list) != 7 {
		t.Fatalf("list length = %d, want 7", len(list))
	}
	want := map[string]bool{}
	for _, slug := range lifecycle.Builtin().Slugs() {
		want[slug] = true
	}
	for _, item := range list {
		slug, _ := item["slug"].(string)
		if !want[slug] {
			t.Fatalf("unexpected slug %q in list", slug)
		}
		if item["source"] != "builtin" {
			t.Fatalf("slug %q source = %#v, want builtin", slug, item["source"])
		}
		if item["status"] != float64(0) {
			t.Fatalf("slug %q status = %#v, want 0", slug, item["status"])
		}
	}
}

// —— 状态机四动作映射

func TestEnableNotInstalledReturns422(t *testing.T) {
	h := newHarness(nil, nil)
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/aivideo/enable", "")
	assertError(t, w, env, http.StatusUnprocessableEntity, lifecycle.CodeNotInstalled)
	if h.row("aivideo") != nil {
		t.Fatalf("rejected enable must not write a row")
	}
}

func TestDisableNotEnabledReturns422(t *testing.T) {
	h := newHarness(nil, nil)
	r := newRouter(h.withAuthorizer("*"))

	// Never installed → disable is plugin_not_enabled.
	w, env := do(t, r, http.MethodPost, "/admin/plugins/socialws/disable", "")
	assertError(t, w, env, http.StatusUnprocessableEntity, lifecycle.CodeNotEnabled)

	// Installed but not enabled (status=1) → still plugin_not_enabled.
	h.installDirect("socialws")
	w, env = do(t, r, http.MethodPost, "/admin/plugins/socialws/disable", "")
	assertError(t, w, env, http.StatusUnprocessableEntity, lifecycle.CodeNotEnabled)
	if got := h.row("socialws"); got == nil || got.Status != lifecycle.StatusInstalled {
		t.Fatalf("rejected disable must leave status installed, got %+v", got)
	}
}

func TestInstallAlreadyInstalledReturns422(t *testing.T) {
	h := newHarness(nil, nil)
	h.installDirect("aicontent")
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/aicontent/install", "")
	assertError(t, w, env, http.StatusUnprocessableEntity, lifecycle.CodeAlreadyInstalled)
	if len(h.migrator.upCalls) != 1 {
		t.Fatalf("rejected re-install must not migrate again, got %v", h.migrator.upCalls)
	}
}

func TestUnknownSlugInstallReturns404(t *testing.T) {
	h := newHarness(nil, nil)
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/does-not-exist/install", "")
	assertError(t, w, env, http.StatusNotFound, lifecycle.CodeNotFound)
}

func TestUnknownHookInstallReturns422AndWritesNothing(t *testing.T) {
	reg := lifecycle.NewRegistry(&lifecycle.Plugin{
		Slug: "badhook", Name: "Bad", Version: "1.0.0", Author: "x",
		Hooks:          []string{"not.a.real.hook"},
		MigrationsPath: "plugin/badhook/migrations",
	})
	h := newHarness(reg, nil)
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/badhook/install", "")
	assertError(t, w, env, http.StatusUnprocessableEntity, lifecycle.CodeUnknownHook)
	if h.row("badhook") != nil {
		t.Fatalf("unknown hook install must not write a plugin row")
	}
	if len(h.migrator.upCalls) != 0 {
		t.Fatalf("unknown hook install must not run migrations, got %v", h.migrator.upCalls)
	}
}

func TestInstallLegalTransition(t *testing.T) {
	h := newHarness(nil, nil)
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/mpt/install", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	if got := h.row("mpt"); got == nil || got.Status != lifecycle.StatusInstalled {
		t.Fatalf("install must persist status=1, got %+v", got)
	}
	if len(h.migrator.upCalls) != 1 || h.migrator.upCalls[0] != "mpt" {
		t.Fatalf("MigrateUp calls = %v, want [mpt]", h.migrator.upCalls)
	}
}

// —— install 请求体校验（v11 Plugin::install）

func TestInstallBodyValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
		code string
	}{
		{name: "empty_body_ok", body: "", want: http.StatusOK},
		{name: "builtin_explicit_ok", body: `{"source":"builtin"}`, want: http.StatusOK},
		{name: "builtin_with_version_rejected", body: `{"source":"builtin","version":"1.0.0"}`, want: http.StatusUnprocessableEntity, code: "validation_failed"},
		{name: "builtin_with_null_version_rejected", body: `{"source":"builtin","version":null}`, want: http.StatusUnprocessableEntity, code: "validation_failed"},
		{name: "unknown_key_rejected", body: `{"foo":"bar"}`, want: http.StatusUnprocessableEntity, code: "validation_failed"},
		{name: "invalid_source_rejected", body: `{"source":"nope"}`, want: http.StatusUnprocessableEntity, code: "validation_failed"},
		{name: "market_without_version_rejected", body: `{"source":"market"}`, want: http.StatusUnprocessableEntity, code: "validation_failed"},
		{name: "market_not_wired", body: `{"source":"market","version":"1.0.0"}`, want: http.StatusUnprocessableEntity, code: "plugin_package_unavailable"},
		{name: "non_object_rejected", body: `[1,2,3]`, want: http.StatusUnprocessableEntity, code: "validation_failed"},
		{name: "malformed_rejected", body: `{"source":`, want: http.StatusUnprocessableEntity, code: "validation_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(nil, nil)
			r := newRouter(h.withAuthorizer("*"))
			w, env := do(t, r, http.MethodPost, "/admin/plugins/kanjutheme/install", tc.body)
			if tc.want == http.StatusOK {
				if w.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
				}
				if env.Code != 0 {
					t.Fatalf("envelope code = %d, want 0", env.Code)
				}
				return
			}
			assertError(t, w, env, tc.want, tc.code)
			if h.row("kanjutheme") != nil {
				t.Fatalf("rejected install must not write a row")
			}
		})
	}
}

// —— 卸载 drop_data 严格布尔（v11 Plugin::uninstall，取舍 1 + issue #1097）

func TestUninstallDropDataStringTrueReturns422(t *testing.T) {
	h := newHarness(nil, nil)
	h.installDirect("mpt")
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/mpt/uninstall", `{"drop_data":"true"}`)
	assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	// 字符串 "true" 不是显式布尔真值，不得删除数据或配置。
	if len(h.migrator.downCalls) != 0 {
		t.Fatalf("string drop_data must not migrate down, got %v", h.migrator.downCalls)
	}
	if len(h.configs.scopes) != 0 {
		t.Fatalf("string drop_data must not delete config, got %v", h.configs.scopes)
	}
	if got := h.row("mpt"); got == nil || got.Status != lifecycle.StatusInstalled {
		t.Fatalf("string drop_data must leave status unchanged, got %+v", got)
	}
}

func TestUninstallDropDataNonBoolReturns422(t *testing.T) {
	for _, body := range []string{`{"drop_data":1}`, `{"drop_data":null}`, `{"drop_data":"false"}`, `{"drop_data":"1"}`} {
		t.Run(body, func(t *testing.T) {
			h := newHarness(nil, nil)
			h.installDirect("aicontent")
			r := newRouter(h.withAuthorizer("*"))
			w, env := do(t, r, http.MethodPost, "/admin/plugins/aicontent/uninstall", body)
			assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
			if len(h.migrator.downCalls) != 0 {
				t.Fatalf("non-bool drop_data must not migrate down, got %v", h.migrator.downCalls)
			}
		})
	}
}

func TestUninstallDefaultKeepsData(t *testing.T) {
	h := newHarness(nil, nil)
	h.installDirect("adminloginbg")
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/adminloginbg/uninstall", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	row := h.row("adminloginbg")
	if row == nil || row.Status != lifecycle.StatusNotInstalled {
		t.Fatalf("default uninstall must keep row at status 0, got %+v", row)
	}
	if len(h.migrator.downCalls) != 0 {
		t.Fatalf("default uninstall must not migrate down, got %v", h.migrator.downCalls)
	}
	if len(h.configs.scopes) != 0 {
		t.Fatalf("default uninstall must not delete config, got %v", h.configs.scopes)
	}
}

func TestUninstallDropDataTrueDropsDataAndConfig(t *testing.T) {
	h := newHarness(nil, nil)
	h.installDirect("mpt")
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/mpt/uninstall", `{"drop_data":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	row := h.row("mpt")
	if row == nil || row.Status != lifecycle.StatusNotInstalled {
		t.Fatalf("drop_data uninstall must set status 0, got %+v", row)
	}
	if len(h.migrator.downCalls) != 1 || h.migrator.downCalls[0] != "mpt" {
		t.Fatalf("drop_data must migrate down once, got %v", h.migrator.downCalls)
	}
	if len(h.configs.scopes) != 1 || h.configs.scopes[0] != "plugin.mpt" {
		t.Fatalf("drop_data must delete plugin.mpt scope, got %v", h.configs.scopes)
	}
}

func TestUninstallNotInstalledReturns422(t *testing.T) {
	h := newHarness(nil, nil)
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/aicontent/uninstall", "")
	assertError(t, w, env, http.StatusUnprocessableEntity, lifecycle.CodeNotInstalled)
}

// —— 路由错误映射

func TestEnableRouteInvalidReturns422(t *testing.T) {
	h := newHarness(nil, &routes.Violation{Code: routes.CodeInvalid, Details: []string{"PUT /demo/x"}})
	h.installDirect("kanjutheme")
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/kanjutheme/enable", "")
	assertError(t, w, env, http.StatusUnprocessableEntity, routes.CodeInvalid)
	if got := h.row("kanjutheme"); got == nil || got.Status != lifecycle.StatusInstalled {
		t.Fatalf("route invalid must leave status installed, got %+v", got)
	}
}

func TestEnableRouteConflictReturns422(t *testing.T) {
	h := newHarness(nil, &routes.Violation{Code: routes.CodeConflict, Details: []string{"GET /short-drama"}})
	h.installDirect("kanjutheme")
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/kanjutheme/enable", "")
	assertError(t, w, env, http.StatusUnprocessableEntity, routes.CodeConflict)
	if got := h.row("kanjutheme"); got == nil || got.Status != lifecycle.StatusInstalled {
		t.Fatalf("route conflict must leave status installed, got %+v", got)
	}
}

// —— 启用/停用合法转移

func TestEnableDisableLegalTransitions(t *testing.T) {
	h := newHarness(nil, nil)
	h.installDirect("lulutheme")
	r := newRouter(h.withAuthorizer("*"))

	w, env := do(t, r, http.MethodPost, "/admin/plugins/lulutheme/enable", "")
	if w.Code != http.StatusOK {
		t.Fatalf("enable status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("enable envelope code = %d, want 0", env.Code)
	}
	if got := h.row("lulutheme"); got == nil || got.Status != lifecycle.StatusEnabled {
		t.Fatalf("enable must persist status=2, got %+v", got)
	}

	w, env = do(t, r, http.MethodPost, "/admin/plugins/lulutheme/disable", "")
	if w.Code != http.StatusOK {
		t.Fatalf("disable status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("disable envelope code = %d, want 0", env.Code)
	}
	if got := h.row("lulutheme"); got == nil || got.Status != lifecycle.StatusInstalled {
		t.Fatalf("disable must persist status=1, got %+v", got)
	}
}
