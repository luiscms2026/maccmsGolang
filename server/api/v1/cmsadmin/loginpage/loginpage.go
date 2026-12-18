// Package loginpage is the HTTP adapter for the D01 admin login-page slice
// (GET /admin/auth/login-page, docs/reference/domains/01-admin.md A2,
// reference/raw/trace.tsv V05559). It is a public (免鉴权) read-only endpoint
// returning exactly two keys in the admin GVA envelope:
//
//   - captcha_required: whether the login form must show a captcha, derived
//     from config.security.admin_login_verify read through the settings service
//     (read-only security scope). The value is extracted with v11
//     Auth::loginPage's `(bool)($security['admin_login_verify'] ?? false)`
//     semantics: a nil reader, a read error, an absent key or a non-bool value
//     all yield false — fail-open on this UI indicator, never a 500, never a
//     false-positive captcha requirement.
//   - ext: the data contributed by the enabled plugins listening on the
//     admin.login_page.data hook (adminloginbg contributes ext.adminloginbg),
//     assembled by hooks.Dispatcher.Filter. A nil dispatcher, a dispatch error
//     or a non-map payload yields an empty object (never nil, never a 500).
//
// This package only exposes InitLoginPageRouter for mounting and does not
// register into the global router; the /admin prefix and the public group are
// owned by the caller (integrator), mirroring api/v1/cmsadmin/auth's
// InitAuthRouter split. Production wiring injects the concrete *settings.Service
// (whose Get applies the declared admin_login_verify field default, so an empty
// store reads that default) and the enabled-plugin hooks.Dispatcher.
package loginpage

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/gin-gonic/gin"
)

// SettingsReader is the minimal read boundary this adapter needs: read one
// config scope's values. The concrete *settings.Service satisfies it.
type SettingsReader interface {
	Get(ctx context.Context, scope string) (map[string]any, error)
}

// securityScope is the config scope holding the admin login-verify flag.
const securityScope = "security"

// adminLoginVerifyKey is the security-scope key the captcha indicator reads.
const adminLoginVerifyKey = "admin_login_verify"

// Api is the HTTP adapter for GET /admin/auth/login-page.
type Api struct {
	settings SettingsReader
	hooks    *hooks.Dispatcher
}

// NewApi builds the adapter. settings may be nil (captcha_required always
// false); hooks may be nil (ext always empty). Neither nil is a 500.
func NewApi(settings SettingsReader, hooks *hooks.Dispatcher) *Api {
	return &Api{settings: settings, hooks: hooks}
}

// InitLoginPageRouter mounts GET auth/login-page onto group. The caller owns
// the /admin prefix and the public (免鉴权) group, mirroring
// api/v1/cmsadmin/auth.InitAuthRouter's public group. Production mounting
// stays with the integrator.
func InitLoginPageRouter(group *gin.RouterGroup, api *Api) {
	group.GET("auth/login-page", api.LoginPage)
}

// loginPageData is the response body (v11 Auth::loginPage): exactly
// captcha_required and ext, in the admin GVA envelope.
type loginPageData struct {
	CaptchaRequired bool           `json:"captcha_required"`
	Ext             map[string]any `json:"ext"`
}

// LoginPage handles GET /admin/auth/login-page (免鉴权).
func (a *Api) LoginPage(c *gin.Context) {
	response.OkWithData(loginPageData{
		CaptchaRequired: a.captchaRequired(c.Request.Context()),
		Ext:             a.loginPageExt(c.Request.Context()),
	}, c)
}

// captchaRequired reads config.security.admin_login_verify via the settings
// service and reports it as a bool. It mirrors v11 `(bool)($security[
// 'admin_login_verify'] ?? false)`: a nil reader, a read error, an absent key
// or a non-bool value all yield false — never a 500 and never a false-positive
// captcha requirement.
func (a *Api) captchaRequired(ctx context.Context) bool {
	if a.settings == nil {
		return false
	}
	security, err := a.settings.Get(ctx, securityScope)
	if err != nil {
		return false
	}
	v, ok := security[adminLoginVerifyKey]
	if !ok {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

// loginPageExt dispatches the admin.login_page.data hook and returns the
// accumulated ext map. A nil dispatcher, a dispatch error, a dropped payload or
// a non-map ext all yield an empty object (never nil, never a 500).
func (a *Api) loginPageExt(ctx context.Context) map[string]any {
	if a.hooks == nil {
		return map[string]any{}
	}
	res, err := a.hooks.Filter(ctx, hooks.HookAdminLoginPageData, map[string]any{"ext": map[string]any{}})
	if err != nil || res.Payload == nil {
		return map[string]any{}
	}
	if e, ok := res.Payload["ext"]; ok {
		if m, ok := e.(map[string]any); ok {
			return m
		}
	}
	return map[string]any{}
}
