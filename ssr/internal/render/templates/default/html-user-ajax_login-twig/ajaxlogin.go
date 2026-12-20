// Package userajaxlogin renders the default theme 登录弹窗片段（`GET
// /user/ajax_login`, v11 `UserAuthPage::ajaxLogin()`,
// theme/default/html/user/ajax_login.twig + _oauth_login.twig）as a
// server-side, JavaScript-free HTML fragment.
//
// This package is a self-contained feature slice: it owns the typed fragment
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this fragment
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11: the fragment is exactly the popup shell — the
// `#mac-ajax-auth-root` wrapper, the `fm-login` form with the 账号/密码 fields,
// the collapsed invite-code row (its input value carries the server-resolved
// invite code), the 忘记密码 link, the hidden error tip, the 登录 / 注册 submit
// button and the third-party login block (weixin before qq, only the two
// providers v11 renders, the block omitted entirely when none is enabled) —
// all server-rendered and readable without JavaScript. The password-eye toggle,
// the invite-code expand toggle, the OAuth authorize handshake and the
// login/register submit are progressive enhancement driven by JavaScript and
// are intentionally absent here (no <script>, no javascript: URLs), so the
// fragment stays inert-but-readable without JS.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href
// attributes. The only dynamic fields are InviteCode (attribute-escaped) and
// the OAuthProviders whitelist (compared against the two literal providers, so
// no provider name is ever emitted from model data). The SSR module and the
// server module are separate Go modules; the internal page API adapter maps the
// v11 authEnvelope() (invite_code, oauth_providers) into this Page.
package userajaxlogin

import (
	"embed"
	"html/template"
	"io"
)

//go:embed ajaxlogin.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "ajaxlogin.html"))

// Page is the typed model for the default theme 登录弹窗片段 first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// InviteCode is the invite code resolved from the URL query (v11
	// authEnvelope()'s `invite_code`, upper-cased, trimmed, capped at 21
	// characters by the controller). It is rendered into the invite-code input
	// value; empty renders value="".
	InviteCode string `json:"invite_code,omitempty"`

	// OAuthProviders are the enabled third-party providers in v11 order
	// (weixin before qq, see UserAuthPage::THEME_OAUTH_PROVIDERS). Only
	// "weixin" and "qq" are recognized; any other value is skipped, and an
	// empty list omits the whole 第三方登录 block.
	OAuthProviders []string `json:"oauth_providers,omitempty"`
}

// HasOAuth reports whether the 第三方登录 block renders (v11
// `oauth_providers|default([]) is not empty`).
func (p Page) HasOAuth() bool { return len(p.OAuthProviders) > 0 }

// Render executes the default theme 登录弹窗片段 template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "ajaxlogin.html", p)
}
