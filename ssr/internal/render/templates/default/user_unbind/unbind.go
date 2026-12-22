// Package userunbind renders the default theme「解绑手机号/邮箱」member-center
// page (`GET /user/unbind?ac=phone|email`, v11 `UserBindPage::unbind()`,
// theme/default/html/user/unbind.twig + _user_layout.twig) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/unbind.twig, driven by
// app/web/controller/UserBindPage.php:51-70 `unbind()`): the first screen —
// the member-center document shell, the `<body class="user-info-page-wrap
// user-bind-page-wrap">` (v11 `body_attrs` block), the mobile `.m-nav` back
// header (解绑 + 手机/邮箱), the `.co-right co-right-bg` panel with the
// `.bind-page-title-pc` desktop heading, the `#tab/#listCon` container and the
// `.bind-page-card#userUnbindRoot` card — is fully server-rendered and
// readable/navigable without JavaScript. The card carries the three v11 data
// hooks (`data-url-unbind="/api/user/unbind"`,
// `data-url-bindmsg="/api/user/bind/send-code"`, `data-url-info="/user/info"`)
// and the `#fm` form with the readonly current-contact input (手机/邮箱
// branch), the 当前密码 password field and the inert 确认解绑 submit button.
// The send-code / unbind submit handshake is progressive enhancement driven by
// `/theme/default/js/user-bind-api.js` and is intentionally absent here (no
// <script>, no javascript: URLs), so the first screen stays inert-but-readable
// without JS.
//
// The channel is selected exactly like v11: `ac === 'phone'` renders the 手机
// branch (data-lang `user_phone`, hidden `ac=phone`, value from Phone); any
// other value (including the default `email` and unknown strings) renders the
// 邮箱 branch (data-lang `user_place_email1`, hidden `ac=email`, value from
// Email) — v11 `UserBindPage::unbind()` coerces `$ac = $ac === 'phone'
// ? 'phone' : 'email'`.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page, so no model here has a Canonical field and no template renders one.
//  2. Member-center pages never enter the page cache (v11 member controllers
//     are never opt-in to PageCacheGate), so this package performs no cache
//     read/write.
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 page is rendered inside `default/html/user/_user_layout.twig`
//     (which itself extends `layout/base.twig`): the full hardcoded left-nav
//     (充值中心/每日签到/金币商城/…), the `#ui-nav` mobile nav shell, the
//     `#macUserLeftNav` JS host, the `mac-ssr-user-me` JSON payload, the
//     header/footer/site-nav, the `coop_modal` include and the user-left-nav /
//     user-auth scripts are progressive enhancement. This slice, like the
//     sibling `user` package, emits a simplified member shell: a `Nav []page.Item`
//     desktop left-nav plus a logout link, populated by the integrator.
//  2. The `user_css` block (`css/user-info.css` + `css/user-bind.css`) and the
//     `user_scripts` block (`/theme/default/js/user-bind-api.js`) are omitted:
//     the first screen carries no external stylesheet/script request (无外发),
//     and the bind/unbind client logic is integrator Alpine.js wiring.
//  3. `theme_lang()` is reproduced as zh-Hans fallback text plus the verbatim
//     `data-lang`/`data-value`/`data-placeholder` keys for the content strings
//     (user_unbound / user_phone / user_place_email1 / user_current_pwd /
//     user_place_current_pwd / user_confirm_unbind / ui_6725aff8e1; the
//     language-pack values in public/theme/default/asset/language/
//     strings_zh.properties), not as a server-side translation lookup. The
//     document <title> (`theme_lang('title_user_unbind', '解绑账号') -
//     site.name`) is resolved by the internal page API into Title, and the
//     `user_nav_title` key (`ui_398ad19354`, 解绑账号) belongs to the omitted
//     `#ui-nav` mobile nav shell (see divergence 1) and is not emitted.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href
// attributes. The only dynamic fields are the nav items (Title/URL) and the
// current contact value (Phone/Email), all escaped in their context. The three
// data-url-* attributes and the ac/phone|email literals are fixed, so no model
// data ever reaches a URL attribute. The SSR module and the server module are
// separate Go modules; the internal page API adapter maps v11's `ac`/`phone`/
// `email` envelope into this Page.
package userunbind

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed unbind.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "unbind.html"))

// Page is the typed model for the default theme 解绑账号 member-center page
// (GET /user/unbind?ac=phone|email). Every field that reaches the browser is
// escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11:
	// `theme_lang('title_user_unbind', '解绑账号') - site.name`); the internal
	// page API resolves the full title.
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// AC is the channel to unbind, coerced exactly like v11
	// (`$ac === 'phone' ? 'phone' : 'email'`): only "phone" renders the 手机
	// branch; anything else renders the 邮箱 branch.
	AC string `json:"ac,omitempty"`
	// Phone is the current bound phone (v11 `phone|default('')`).
	Phone string `json:"phone,omitempty"`
	// Email is the current bound email (v11 `email|default('')`).
	Email string `json:"email,omitempty"`
}

// IsPhone reports whether the 手机 branch renders (v11
// `(ac|default('email')) == 'phone'`). Only the literal "phone" is true.
func (p Page) IsPhone() bool { return p.AC == "phone" }

// Render executes the default theme 解绑账号 template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "unbind.html", p)
}
