package loginpage_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	loginpageapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/loginpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/configschema"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/adminloginbg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/gin-gonic/gin"
)

// fakeSettings is a minimal SettingsReader returning a fixed map or error. It
// simulates the "config missing" (empty map) and "store failure" (error) cases
// at the handler boundary, independently of the settings service's own defaults.
type fakeSettings struct {
	m   map[string]any
	err error
}

func (f *fakeSettings) Get(context.Context, string) (map[string]any, error) {
	return f.m, f.err
}

// body is the decoded admin GVA envelope of GET /admin/auth/login-page.
type body struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// serve builds a test engine with InitLoginPageRouter mounted on a /admin group
// (the caller-owned prefix) and performs GET /admin/auth/login-page, returning
// the decoded 200 body. Any non-200 or non-success envelope is a hard failure.
func serve(t *testing.T, settings loginpageapi.SettingsReader, hooks *hooks.Dispatcher) body {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	loginpageapi.InitLoginPageRouter(r.Group("/admin"), loginpageapi.NewApi(settings, hooks))

	req := httptest.NewRequest(http.MethodGet, "/admin/auth/login-page", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var b body
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if b.Code != 0 {
		t.Fatalf("envelope code = %d, want 0 (body %s)", b.Code, rec.Body.String())
	}
	return b
}

// captchaRequired extracts the bool captcha_required from the decoded body.
func captchaRequired(t *testing.T, b body) bool {
	t.Helper()
	v, ok := b.Data["captcha_required"].(bool)
	if !ok {
		t.Fatalf("captcha_required missing or not bool: %#v", b.Data)
	}
	return v
}

// ext extracts the ext object from the decoded body, failing if it is not an
// object.
func ext(t *testing.T, b body) map[string]any {
	t.Helper()
	v, ok := b.Data["ext"].(map[string]any)
	if !ok {
		t.Fatalf("ext missing or not object: %#v", b.Data)
	}
	return v
}

// bgDispatcher builds a hooks.Dispatcher whose Enabled list is exactly the given
// adminloginbg plugin (enabled). It is the production shape the integrator
// would wire: the dispatcher reads the enabled plugins and fans out the
// admin.login_page.data hook to the adminloginbg listener.
func bgDispatcher(plugin *adminloginbg.Plugin) *hooks.Dispatcher {
	return &hooks.Dispatcher{
		Enabled: func() ([]hooks.Plugin, error) {
			return []hooks.Plugin{plugin}, nil
		},
	}
}

// oneImagePlugin returns an enabled adminloginbg plugin that always contributes
// one background image.
func oneImagePlugin() *adminloginbg.Plugin {
	return adminloginbg.NewPlugin(func(context.Context) (adminloginbg.Result, error) {
		return adminloginbg.Result{Images: []adminloginbg.Image{
			{URL: "https://img.example.test/bg/1.jpg", Copyright: "合成背景"},
		}}, nil
	})
}

// TestLoginPageCaptchaRequiredTrueWithAdminLoginBg covers the positive case:
// admin_login_verify=true → captcha_required=true, and the enabled adminloginbg
// plugin contributes ext.adminloginbg with the image list.
func TestLoginPageCaptchaRequiredTrueWithAdminLoginBg(t *testing.T) {
	b := serve(t, &fakeSettings{m: map[string]any{"admin_login_verify": true}}, bgDispatcher(oneImagePlugin()))

	if got := captchaRequired(t, b); !got {
		t.Fatalf("captcha_required = false, want true")
	}
	e := ext(t, b)
	bg, ok := e["adminloginbg"].(map[string]any)
	if !ok {
		t.Fatalf("ext.adminloginbg missing or wrong type: %#v", e)
	}
	images, ok := bg["images"].([]any)
	if !ok || len(images) != 1 {
		t.Fatalf("ext.adminloginbg.images wrong shape: %#v", bg)
	}
	img, ok := images[0].(map[string]any)
	if !ok {
		t.Fatalf("images[0] not object: %#v", images[0])
	}
	if img["url"] != "https://img.example.test/bg/1.jpg" {
		t.Fatalf("images[0].url = %#v", img["url"])
	}
}

// TestLoginPageCaptchaRequiredFalse covers admin_login_verify=false →
// captcha_required=false (no false positive).
func TestLoginPageCaptchaRequiredFalse(t *testing.T) {
	b := serve(t, &fakeSettings{m: map[string]any{"admin_login_verify": false}}, nil)
	if got := captchaRequired(t, b); got {
		t.Fatalf("captcha_required = true, want false")
	}
}

// TestLoginPageConfigMissingYieldsFalse covers the negative case: config missing
// (reader returns an empty map, i.e. no admin_login_verify key) → no 500 and
// captcha_required=false (v11 `?? false` fallback, never a false positive).
func TestLoginPageConfigMissingYieldsFalse(t *testing.T) {
	b := serve(t, &fakeSettings{m: map[string]any{}}, nil)
	if got := captchaRequired(t, b); got {
		t.Fatalf("captcha_required = true, want false (config missing must not false-report)")
	}
	if got := ext(t, b); len(got) != 0 {
		t.Fatalf("ext = %#v, want empty object", got)
	}
}

// TestLoginPageSettingsErrorYieldsFalse covers the negative case: the settings
// read fails → no 500 and captcha_required=false.
func TestLoginPageSettingsErrorYieldsFalse(t *testing.T) {
	b := serve(t, &fakeSettings{err: errors.New("store down")}, nil)
	if got := captchaRequired(t, b); got {
		t.Fatalf("captcha_required = true, want false (read error must not false-report)")
	}
}

// TestLoginPageNilSettingsYieldsFalse covers the negative case: settings not
// wired → no 500 and captcha_required=false.
func TestLoginPageNilSettingsYieldsFalse(t *testing.T) {
	b := serve(t, nil, nil)
	if got := captchaRequired(t, b); got {
		t.Fatalf("captcha_required = true, want false (nil settings must not false-report)")
	}
}

// TestLoginPageNilDispatcherYieldsEmptyExt covers the negative case: dispatcher
// not wired → no 500 and ext={} (never null).
func TestLoginPageNilDispatcherYieldsEmptyExt(t *testing.T) {
	b := serve(t, &fakeSettings{m: map[string]any{"admin_login_verify": true}}, nil)
	if got := ext(t, b); len(got) != 0 {
		t.Fatalf("ext = %#v, want empty object", got)
	}
	// captcha_required still reflects the settings (no cross-contamination).
	if got := captchaRequired(t, b); !got {
		t.Fatalf("captcha_required = false, want true")
	}
}

// TestLoginPageNoPluginsYieldsEmptyExt covers the negative case: no enabled
// plugin listens on the hook → ext={} (never null, no 500).
func TestLoginPageNoPluginsYieldsEmptyExt(t *testing.T) {
	dispatcher := &hooks.Dispatcher{
		Enabled: func() ([]hooks.Plugin, error) { return nil, nil },
	}
	b := serve(t, &fakeSettings{m: map[string]any{"admin_login_verify": true}}, dispatcher)
	if got := ext(t, b); len(got) != 0 {
		t.Fatalf("ext = %#v, want empty object", got)
	}
}

// TestLoginPagePluginErrorIsolatedYieldsEmptyExt covers the negative case: the
// adminloginbg listener errors → the non-blocking hook isolates the failure and
// the handler returns ext={} (never 500, never a partial/erroring payload).
func TestLoginPagePluginErrorIsolatedYieldsEmptyExt(t *testing.T) {
	failing := adminloginbg.NewPlugin(func(context.Context) (adminloginbg.Result, error) {
		return adminloginbg.Result{}, errors.New("present boom")
	})
	b := serve(t, &fakeSettings{m: map[string]any{"admin_login_verify": true}}, bgDispatcher(failing))
	if got := ext(t, b); len(got) != 0 {
		t.Fatalf("ext = %#v, want empty object (listener error isolated)", got)
	}
}

// TestLoginPageDispatcherEnabledErrorYieldsEmptyExt covers the negative case:
// the dispatcher's Enabled lookup fails → ext={} (never 500).
func TestLoginPageDispatcherEnabledErrorYieldsEmptyExt(t *testing.T) {
	dispatcher := &hooks.Dispatcher{
		Enabled: func() ([]hooks.Plugin, error) { return nil, errors.New("enabled boom") },
	}
	b := serve(t, &fakeSettings{m: map[string]any{"admin_login_verify": true}}, dispatcher)
	if got := ext(t, b); len(got) != 0 {
		t.Fatalf("ext = %#v, want empty object", got)
	}
}

// TestRealSettingsServiceSatisfiesReader verifies the concrete *settings.Service
// satisfies the handler's SettingsReader boundary and that explicit
// admin_login_verify values flow through end-to-end. It pins the "经 settings
// 服务只读 security scope" wiring. (An empty store reads the declared field
// default true via settings.Get's applyDefaults — v11 behaviour — which is
// distinct from the handler's `?? false` fallback tested above with an absent
// key at the boundary.)
func TestRealSettingsServiceSatisfiesReader(t *testing.T) {
	var _ loginpageapi.SettingsReader = (*settings.Service)(nil) // compile-time assert

	svc := settings.New(settings.NewDefinition(configschema.SecurityScope()), settings.NewMemoryStore())

	// admin_login_verify explicitly false → captcha_required=false.
	if _, err := svc.Update(context.Background(), "security", map[string]any{"admin_login_verify": false}); err != nil {
		t.Fatalf("update false: %v", err)
	}
	if got := captchaRequired(t, serve(t, svc, nil)); got {
		t.Fatalf("captcha_required = true, want false (explicit false via settings service)")
	}

	// admin_login_verify explicitly true → captcha_required=true.
	if _, err := svc.Update(context.Background(), "security", map[string]any{"admin_login_verify": true}); err != nil {
		t.Fatalf("update true: %v", err)
	}
	if got := captchaRequired(t, serve(t, svc, nil)); !got {
		t.Fatalf("captcha_required = false, want true (explicit true via settings service)")
	}
}
