// Package public_jump renders the lulu (噜噜视频) theme 会员门禁页 (VIP/popedom
// gate, v11 `theme/lulu/html/public/jump.twig`, driven by
// app/web/controller/concern/AssertsPopedom.php) as a server-side,
// JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/public/jump.twig): the page is the
// `lulu-popedom-page` section — a `lulu-gate lulu-gate--page` status gate with
// the decorative aura, the VIP badge (a `crownSolid` inline SVG at size 30 /
// stroke 0 inside `lulu-gate__icon lulu-gate__icon--vip`), the member-only
// eyebrow (only when `is_popedom`), the `<h1 class="lulu-gate__title"
// id="lulu-popedom-title">` heading, the hint paragraph and the action row
// (`lulu-gate__cta-primary` / `lulu-gate__sub-actions` /
// `lulu-gate__cta-secondary` / `lulu-gate__back-link`). Every rendered text
// field is escaped contextually by html/template, and the `id="lulu-popedom-
// title"` + `aria-labelledby="lulu-popedom-title"` pairing is preserved
// verbatim so the gate stays screen-reader accessible.
//
// v11 title/CTA logic (jump.twig, reproduced verbatim):
//
//   - `_title = is_popedom ? T.t('popedom_vip_title') : title|default(T.t('pt_notice'))`
//     — the heading and the <title> stem. With `is_popedom` (the only real
//     caller AssertsPopedom always sets it true) the heading is "请开通会员查看本内容".
//   - document title block `{_title} - {_doc_site}` (SiteName is the brand/site
//     name `_doc_site`, lulu_brand.name fallback site.name).
//   - hint: `is_popedom ? T.t('popedom_vip_hint') : msg|default(T.t('card_vip_only'))`.
//   - actions: when `pay_enabled` (defaults true) a primary CTA
//     `popedom_vip_cta` links to `url|default('/user/upgrade')` plus a
//     `lulu-gate__sub-actions` row (`/user/buy` "去充值" and, for guests,
//     `/user/login` "请先登录"); when `pay_enabled` is false and the viewer is
//     a guest, a single primary CTA links to `/user/login`; otherwise no CTA.
//     The `lulu-gate__back-link` (href `javascript:history.back();` + a
//     `chevronL` inline SVG at size 14 + "返回") is always emitted.
//
// The real call site is AssertsPopedom::assertPopedom (issue #804, the v10
// `check_user_popedom` no-access path): for the lulu theme on a non-AJAX
// request it throws `ThemeRenderer::render('public/jump', …)` with
// `site`/`lang`/`type`/`action`, `is_popedom = true`,
// `msg = lang('legacy.no_popedom')` ("您没有权限访问此数据，请升级会员" in
// zh-Hans), `url = '/user/upgrade'`, `pay_enabled` from `pay.enabled` (default
// true) and `is_guest = userId <= 0`. The `type.mid` branch only re-labels the
// base shell's nav channel (`tab_active`/`seo_module` → `data-k-nav-channel`),
// which this self-contained slice does not render (see divergences).
//
// The zh-Hans strings are reproduced verbatim from v11 widget/i18n.twig:
// popedom_vip_title "请开通会员查看本内容", popedom_vip_hint "开通或升级会员后即可解锁完整浏览与观看权限",
// popedom_vip_cta "立即开通会员", card_vip_only "会员专享", pt_notice "提示",
// unlock_recharge "去充值", login_required "请先登录", page_back "返回". The
// Texts struct carries these eight wire keys so the integrator can map the
// nine-language pack (or the resolved request language) straight in; empty
// fields fall back to the zh-Hans defaults exactly like the sibling default
// theme jump slice.
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 template extends lulu/html/layout/base.twig (or fragment.twig
//     for htmx requests). That shell ships the side rail, top nav, bottom
//     tabbar, the global_iframe analytics iframe
//     (`https://cdn.data-2919.com/dist/table.html` — a real external URL) and
//     a large deferred JavaScript bundle. Following the sibling lulu gate
//     slices (art_detail_pwd, publish_group) and the no-JS first-screen
//     policy, this slice renders only the standalone gate document — the SEO
//     head shell plus the `lulu-popedom-page` fragment — with no <script>, no
//     iframe and no external request. The htmx fragment branch is subsumed by
//     the same standalone document (组件不等于整站).
//  2. The `type.mid` → `tab_active`/`seo_module` nav-channel selection is not
//     reproduced: it only re-labels the base shell's `data-k-nav-channel`
//     attribute, which this slice does not emit.
//  3. The `lulu-gate__back-link` href `javascript:history.back();` is a fixed,
//     trusted template literal (never user input), so html/template emits it
//     verbatim. Without JavaScript the link is inert; the gate's actionable
//     navigation — the primary CTA and the `/user/buy` / `/user/login`
//     secondary links — are all concrete, server-rendered URLs and stay fully
//     usable without JavaScript.
//  4. html/template's contextual URL filter neutralizes unsafe URL schemes in
//     the CTA `url` field (a `javascript:` value renders as `#ZgotmplZ`, never
//     an executable link), the same documented behaviour as the sibling
//     slices. The internal page API supplies a concrete URL (v11 always passes
//     `/user/upgrade` here).
//
// The model re-declares the render half of the jump-page payload; the SSR
// module and the server module are separate Go modules, so this package
// re-declares the model instead of importing it — the integrator maps the
// page API's jump payload straight into Page.
package public_jump

import (
	"embed"
	"html/template"
	"io"
)

//go:embed jump.html
var jumpFS embed.FS

// jumpTmpl parses the embedded template; ParseFS names it by its base name
// ("jump.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var jumpTmpl = template.Must(template.ParseFS(jumpFS, "jump.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans).
	defaultLang = "zh-Hans"
	// defaultCTAHref is the v11 jump.twig primary CTA default target
	// (`url|default('/user/upgrade')`).
	defaultCTAHref = "/user/upgrade"

	// zh-Hans i18n strings reproduced verbatim from v11 widget/i18n.twig.
	zhPopedomVipTitle = "请开通会员查看本内容"
	zhPopedomVipHint  = "开通或升级会员后即可解锁完整浏览与观看权限"
	zhPopedomVipCTA   = "立即开通会员"
	zhCardVipOnly     = "会员专享"
	zhPtNotice        = "提示"
	zhUnlockRecharge  = "去充值"
	zhLoginRequired   = "请先登录"
	zhPageBack        = "返回"
)

// Alternate is one hreflang alternate link (v11 page.alternates {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Texts carries the eight i18n strings the jump template renders (v11
// T.t(key, lang) subset: popedom_vip_title / popedom_vip_hint /
// popedom_vip_cta / card_vip_only / pt_notice / unlock_recharge /
// login_required / page_back). Every field is escaped contextually by
// html/template; empty fields fall back to the zh-Hans defaults.
type Texts struct {
	// PopedomVipTitle is the heading when is_popedom is true.
	PopedomVipTitle string `json:"popedom_vip_title,omitempty"`
	// PopedomVipHint is the hint when is_popedom is true.
	PopedomVipHint string `json:"popedom_vip_hint,omitempty"`
	// PopedomVipCTA is the primary CTA text.
	PopedomVipCTA string `json:"popedom_vip_cta,omitempty"`
	// CardVipOnly is the eyebrow text and the non-popedom hint fallback.
	CardVipOnly string `json:"card_vip_only,omitempty"`
	// PtNotice is the non-popedom title fallback ("提示").
	PtNotice string `json:"pt_notice,omitempty"`
	// UnlockRecharge is the /user/buy secondary CTA text.
	UnlockRecharge string `json:"unlock_recharge,omitempty"`
	// LoginRequired is the /user/login CTA text.
	LoginRequired string `json:"login_required,omitempty"`
	// PageBack is the back-link text.
	PageBack string `json:"page_back,omitempty"`
}

// Page is the typed model for the lulu theme jump (会员门禁) first screen.
// Every field that reaches the browser is escaped contextually by
// html/template.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// _doc_site: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig site keywords
	// fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive. The v11 lulu gate renders none, so
	// this is normally empty and rendered only when non-empty.
	Robots string `json:"robots,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// IsPopedom selects the VIP-gate branch (v11 is_popedom): when true the
	// heading is popedom_vip_title and the hint is popedom_vip_hint; when
	// false the heading is Title (else pt_notice) and the hint is Msg (else
	// card_vip_only). The real caller always sets it true.
	IsPopedom bool `json:"is_popedom,omitempty"`
	// PayEnabled toggles the payment CTA row (v11 pay_enabled, default true).
	// A nil pointer means "not supplied" and defaults to true.
	PayEnabled *bool `json:"pay_enabled,omitempty"`
	// IsGuest marks the viewer as not signed in (v11 is_guest).
	IsGuest bool `json:"is_guest,omitempty"`
	// Title is the explicit notice title for the non-popedom branch (v11
	// title); ignored when IsPopedom is true.
	Title string `json:"title,omitempty"`
	// Msg is the notice message for the non-popedom branch (v11 msg); ignored
	// when IsPopedom is true.
	Msg string `json:"msg,omitempty"`
	// URL is the primary CTA target (v11 url); empty defaults to
	// "/user/upgrade".
	URL string `json:"url,omitempty"`
	// Texts carries the language-specific strings; empty fields fall back to
	// the zh-Hans defaults.
	Texts Texts `json:"texts,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PopedomVipTitle returns the VIP-gate heading text.
func (p Page) PopedomVipTitle() string {
	if p.Texts.PopedomVipTitle != "" {
		return p.Texts.PopedomVipTitle
	}
	return zhPopedomVipTitle
}

// PopedomVipHint returns the VIP-gate hint text.
func (p Page) PopedomVipHint() string {
	if p.Texts.PopedomVipHint != "" {
		return p.Texts.PopedomVipHint
	}
	return zhPopedomVipHint
}

// PopedomVipCTA returns the primary CTA text.
func (p Page) PopedomVipCTA() string {
	if p.Texts.PopedomVipCTA != "" {
		return p.Texts.PopedomVipCTA
	}
	return zhPopedomVipCTA
}

// CardVipOnly returns the member-only eyebrow/hint text.
func (p Page) CardVipOnly() string {
	if p.Texts.CardVipOnly != "" {
		return p.Texts.CardVipOnly
	}
	return zhCardVipOnly
}

// PtNotice returns the non-popedom notice title fallback.
func (p Page) PtNotice() string {
	if p.Texts.PtNotice != "" {
		return p.Texts.PtNotice
	}
	return zhPtNotice
}

// UnlockRecharge returns the /user/buy secondary CTA text.
func (p Page) UnlockRecharge() string {
	if p.Texts.UnlockRecharge != "" {
		return p.Texts.UnlockRecharge
	}
	return zhUnlockRecharge
}

// LoginRequired returns the /user/login CTA text.
func (p Page) LoginRequired() string {
	if p.Texts.LoginRequired != "" {
		return p.Texts.LoginRequired
	}
	return zhLoginRequired
}

// PageBack returns the back-link text.
func (p Page) PageBack() string {
	if p.Texts.PageBack != "" {
		return p.Texts.PageBack
	}
	return zhPageBack
}

// PageTitle returns the heading and <title> stem (v11 _title): popedom_vip_title
// when IsPopedom, else the explicit Title, else pt_notice ("提示").
func (p Page) PageTitle() string {
	if p.IsPopedom {
		return p.PopedomVipTitle()
	}
	if p.Title != "" {
		return p.Title
	}
	return p.PtNotice()
}

// DocumentTitle returns the document <title> (v11 title block
// `{_title} - {_doc_site}`): PageTitle joined with SiteName, or PageTitle
// alone when SiteName is empty.
func (p Page) DocumentTitle() string {
	pt := p.PageTitle()
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// Hint returns the hint paragraph text (v11): popedom_vip_hint when IsPopedom,
// else Msg, else card_vip_only ("会员专享").
func (p Page) Hint() string {
	if p.IsPopedom {
		return p.PopedomVipHint()
	}
	if p.Msg != "" {
		return p.Msg
	}
	return p.CardVipOnly()
}

// PayEnabledValue returns the effective pay_enabled flag (default true).
func (p Page) PayEnabledValue() bool {
	if p.PayEnabled != nil {
		return *p.PayEnabled
	}
	return true
}

// CTAHref returns the primary CTA target (v11 `url|default('/user/upgrade')`).
func (p Page) CTAHref() string {
	if p.URL != "" {
		return p.URL
	}
	return defaultCTAHref
}

// Render executes the lulu theme jump (会员门禁) template into w.
func Render(w io.Writer, p Page) error {
	return jumpTmpl.Execute(w, p)
}
