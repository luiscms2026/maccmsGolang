// Package ajaxlogin renders the lulu (噜噜视频) theme login-gate page
// (`GET /user/ajax_login` → UserAuthPage::ajaxLogin →
// theme/lulu/html/user/ajax_login.twig + its partial _auth_gate.twig) as a
// server-side, JavaScript-free first screen.
//
// It is a self-contained feature slice, like the sibling lulu ajax_info /
// ajax_upgrade slices and the other html-*-twig slices: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-ajax_login-twig/*), so the internal page API must
// render this page through this package directly — that wiring is pending
// integration (待联调). It does not touch any public template, registry, route,
// menu or shared model.
//
// Faithful to v11: lulu ajax_login.twig is NOT a login form. It sets
// auth_mode = 'login', overrides the document title to
// "{pt_login} - {_doc_site}" ("登录 - {site}"), marks the <body> with
// data-boost data-k-auth-gate="login", and renders exactly the
// _auth_gate.twig fragment — a per-identity gate:
//
//   - signed-in (user.user_id > 0): a k-auth-panel status block with the
//     "账号登录" heading, the "账号使用中" description and a "首页" link back
//     to the home page;
//   - guest: a k-auth-gate__fallback with the "在弹层中登录或注册；关闭后返回
//     首页。" hint and a "打开登录" button carrying data-k-login
//     data-k-auth-open="login".
//
// The actual 账号/密码 login form lives in widget/overlays.twig
// (data-k-login-form) and is opened by JavaScript from the data-k-login
// button; it is deliberately absent here (no <form>, no <script>, no
// javascript: URLs), so the first screen stays inert-but-readable without
// JavaScript. The login submit, the OAuth authorize handshake and the
// theme-toggle are progressive enhancement pending the integrator's wiring.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; the <a href="/"> and the data-k-auth-open /
// data-k-auth-gate attribute values are literal "login"/"/" constants (never
// model data). The only dynamic attribute is AuthMode (escaped as an HTML
// attribute); SiteName and the i18n labels are escaped as text.
//
// Caching: the page is 会员态/私有 (per-identity, page-matrix.tsv) and
// ajax_* fragments bypass the page cache entirely (05-ssr.md 缓存次序 ② v10
// `ajax_*` 片段 → 只渲染), so it must never enter the page cache; the internal
// page API must serve it with no-store headers. This renderer is stateless and
// performs no cache read/write.
//
// v11 route: GET /user/ajax_login (routes.tsv:964, page-matrix.tsv:316,
// app/web/route/route.php:235 → UserAuthPage::ajaxLogin).
package ajaxlogin

import (
	"embed"
	"html/template"
	"io"
)

//go:embed ajax_login.html
var ajaxLoginFS embed.FS

// ajaxLoginTmpl parses the embedded template; ParseFS names it by its base
// name ("ajax_login.html"), the name the shared renderer must dispatch to once
// the embed glob includes templates/lulu/html-user-ajax_login-twig/*.
var ajaxLoginTmpl = template.Must(template.ParseFS(ajaxLoginFS, "ajax_login.html"))

// zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig). Like every
// sibling lulu slice, this renderer emits the zh-Hans values as injectable
// defaults; the other 8 languages are resolved by the theme/i18n layer or
// pre-resolved by the page API, not by this slice.
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultAuthMode is the value ajax_login.twig sets explicitly
	// (`{% set auth_mode = 'login' %}`), also _auth_gate.twig's default.
	defaultAuthMode = "login"
	// defaultPageTitle is v11 i18n pt_login (zh-Hans) "登录".
	defaultPageTitle = "登录"
	// defaultLoginTitle is v11 i18n login_title (zh-Hans) "账号登录".
	defaultLoginTitle = "账号登录"
	// defaultRailAccActive is v11 i18n rail_acc_active (zh-Hans) "账号使用中".
	defaultRailAccActive = "账号使用中"
	// defaultNavHome is v11 i18n nav_home (zh-Hans) "首页".
	defaultNavHome = "首页"
	// defaultAuthGateHint is v11 i18n auth_gate_hint (zh-Hans).
	defaultAuthGateHint = "在弹层中登录或注册；关闭后返回首页。"
	// defaultAuthOpenLogin is v11 i18n auth_open_login (zh-Hans) "打开登录".
	defaultAuthOpenLogin = "打开登录"
)

// User is the signed-in member envelope, reduced to the single field this
// template reads. v11 ThemeRenderer always injects a user array; a guest is
// `['user_id' => 0]`, a member carries the full MemberTwigUser shape, and
// _auth_gate.twig only branches on `user.user_id|default(0) > 0`.
type User struct {
	// UserID is v11 user.user_id; 0 (or a nil User) means guest.
	UserID int `json:"user_id"`
}

// Page is the typed model for the lulu theme ajax_login gate page. Every field
// that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/lang) and the per-identity
// verdict are produced by the internal page API before rendering (the SSR
// process never talks to business storage). Labels default to the v11 zh-Hans
// values on Render.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 title block).
	Title string `json:"title,omitempty"`
	// PageTitle is the document-title head (v11 page_title = pt_login =
	// "登录"); empty defaults to "登录".
	PageTitle string `json:"page_title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback); rendered only when non-empty.
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// AuthMode is the gate mode rendered into data-k-auth-gate and
	// data-k-auth-open; empty defaults to "login" (ajax_login.twig always
	// sets it to login).
	AuthMode string `json:"auth_mode,omitempty"`

	// The five i18n labels this template resolves; each defaults to its
	// zh-Hans value.
	LoginTitle    string `json:"login_title,omitempty"`
	RailAccActive string `json:"rail_acc_active,omitempty"`
	NavHome       string `json:"nav_home,omitempty"`
	AuthGateHint  string `json:"auth_gate_hint,omitempty"`
	AuthOpenLogin string `json:"auth_open_login,omitempty"`

	// User is the optional signed-in member; nil (or UserID <= 0) renders the
	// guest fallback, otherwise the already-signed-in status panel.
	User *User `json:"user,omitempty"`
}

// IsUser reports whether the signed-in status panel renders (v11
// `user.user_id|default(0) > 0`).
func (p Page) IsUser() bool { return p.User != nil && p.User.UserID > 0 }

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// AuthModeOr returns the gate mode, defaulting to "login".
func (p Page) AuthModeOr() string {
	if p.AuthMode != "" {
		return p.AuthMode
	}
	return defaultAuthMode
}

// PageTitleOr returns the document-title head, defaulting to "登录".
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// LoginTitleOr returns the signed-in heading, defaulting to "账号登录".
func (p Page) LoginTitleOr() string {
	if p.LoginTitle != "" {
		return p.LoginTitle
	}
	return defaultLoginTitle
}

// RailAccActiveOr returns the signed-in description, defaulting to "账号使用中".
func (p Page) RailAccActiveOr() string {
	if p.RailAccActive != "" {
		return p.RailAccActive
	}
	return defaultRailAccActive
}

// NavHomeOr returns the home link label, defaulting to "首页".
func (p Page) NavHomeOr() string {
	if p.NavHome != "" {
		return p.NavHome
	}
	return defaultNavHome
}

// AuthGateHintOr returns the guest hint, defaulting to the v11 zh-Hans copy.
func (p Page) AuthGateHintOr() string {
	if p.AuthGateHint != "" {
		return p.AuthGateHint
	}
	return defaultAuthGateHint
}

// AuthOpenLoginOr returns the guest button label, defaulting to "打开登录".
func (p Page) AuthOpenLoginOr() string {
	if p.AuthOpenLogin != "" {
		return p.AuthOpenLogin
	}
	return defaultAuthOpenLogin
}

// DocumentTitle returns the document <title> (v11 title block): Title when
// set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle alone
// (PageTitle defaults to "登录"). Unlike v11's unconditional
// "{pt_login} - {_doc_site}", the trailing " - " is omitted when SiteName is
// empty — the same minor cleanup the sibling slices apply.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitleOr()
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// Render executes the lulu ajax_login template into w. Defaults are applied to
// a local copy (language, auth mode and the i18n labels) so the embedded
// template can read fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.AuthMode == "" {
		p.AuthMode = defaultAuthMode
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	if p.LoginTitle == "" {
		p.LoginTitle = defaultLoginTitle
	}
	if p.RailAccActive == "" {
		p.RailAccActive = defaultRailAccActive
	}
	if p.NavHome == "" {
		p.NavHome = defaultNavHome
	}
	if p.AuthGateHint == "" {
		p.AuthGateHint = defaultAuthGateHint
	}
	if p.AuthOpenLogin == "" {
		p.AuthOpenLogin = defaultAuthOpenLogin
	}
	return ajaxLoginTmpl.Execute(w, p)
}
