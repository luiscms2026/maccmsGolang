// Package user_reward renders the lulu (噜噜视频) theme member-center 下线奖励
// (downline-reward) page (GET /user/reward, v11 UserInvitePage::reward(),
// theme/lulu/html/user/reward.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-reward-twig/*), so the internal page API must render
// this page through this package directly — that wiring is pending integration
// (待联调). It does not touch any public template, registry, route, menu or
// shared model.
//
// Faithful to v11: theme/lulu/html/user/reward.twig is a three-line child of
// theme/lulu/html/_generic/member.twig — it only sets
// `page_title = T.t('pt_reward', lang)` = "奖励" (the generic member shell
// also defaults `nav_active = 'history'`, `tab_active = 'history'` and
// `hide_site_ads = true`, and its title block renders "{page_title} -
// {_doc_site}"). The member shell renders a k-page with a title bar
// (k-page__bar-title only — no back link and no <h1>, unlike _generic/list.twig
// and _generic/detail.twig) and then one of three body branches: an items grid
// of content cards, a raw body_html panel, or the empty state
// (`empty_text|default('这里会显示你的' ~ _title)`).
//
// v11 actual behaviour (B02 按 v11 现状复现): UserInvitePage::reward() builds
// the envelope plus `level` and `invitees` (the paginated downline-user list
// for level 1/2/3) — it never sets `items` or `body_html`, which are the only
// body keys _generic/member.twig reads. Consequently the lulu /user/reward
// page always renders the empty state "这里会显示你的奖励". This is a known
// v11 theme gap: the default theme's reward.twig renders the full downline
// table (编号/会员/时间 with level tabs and pagination, see
// WebUserCenterPagesIssue816HttpTest "验收 2"), while the lulu/kanju reward
// stubs fall through to the empty generic member shell. It is reproduced here
// as-is rather than silently "fixed". The level/invitees → items mapping is
// 未接线 (not wired): the member shell's `items` branch renders content cards
// (vod/art/manga), which is semantically unrelated to the downline-user list,
// so there is no faithful lulu rendering of the invitees data in v11 — the
// downline list for lulu would require a new template, not this stub.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php), so this model has no
//     Canonical field and the template renders none — a canonical URL is
//     structurally impossible. Member pages also emit no robots meta and no
//     hreflang alternates (the base meta block is never overridden).
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package performs no cache
//     read/write either; render is stateless.
//
// Escaping contract: every field that reaches the browser — the title bar, the
// site name, the SEO description/keywords, the empty text and the optional
// error notice — is plain text and is escaped contextually by html/template
// (text/attribute), matching v11's auto-escape. The model deliberately has no
// raw-HTML field (the lulu reward stub never reaches the member shell's
// `body_html|raw` branch).
//
// Deliberate, documented divergences from v11 (matching the sibling lulu
// html-*-twig slices):
//
//   - The full layout/base.twig chrome (side rail, top nav, bottom tabbar,
//     theme scripts and the lulu stylesheet links) is progressive enhancement
//     and is intentionally absent, so the first screen is a standalone document
//     with the k-page shell only. The `nav_active`/`tab_active = 'history'`
//     markers and `hide_site_ads = true` of member.twig only affect that
//     chrome/ads layer, so they are recorded here and deferred to the
//     integrator's theme layer.
//   - i18n is the zh-Hans first screen only (D2 "先做 zh-Hans"); the pt_reward
//     string is a fixed zh-Hans constant and the multi-language T.t() lookup is
//     out of scope.
//
// The model is self-contained (the SSR and server modules are separate Go
// modules): the integrator maps the server member-page envelope (site name,
// site description/keywords, lang) straight into this Page. The downline list
// fields (level, invitees) are intentionally absent from the render model
// because the v11 lulu reward stub never renders them.
package user_reward

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_reward (zh-Hans) "奖励", the page_title
	// the lulu reward stub sets.
	defaultPageTitle = "奖励"
	// defaultEmptyText is v11 member.twig empty_text default
	// ('这里会显示你的' ~ _title) for _title = "奖励".
	defaultEmptyText = "这里会显示你的奖励"
)

//go:embed reward.html
var rewardFS embed.FS

// rewardTmpl mirrors the future render.Render lookup: ParseFS names the
// template by the file's base name, so "reward.html" is the name the internal
// page API must put in page.Model.Template once the render embed glob includes
// templates/lulu/html-user-reward-twig/*.html.
var rewardTmpl = template.Must(template.ParseFS(rewardFS, "reward.html"))

// Page is the typed model for the lulu theme /user/reward first screen. Every
// field that reaches the browser is escaped contextually by html/template.
// The resolved SEO fields are produced by the internal page API before
// rendering (the SSR process never talks to business storage).
//
// Member-center pages structurally never emit page.canonical/hreflang
// alternates/robots (v11 MemberPageController.baseEnvelope() omits the page
// key; 08-member.md E + G08), so this model has no Canonical/Alternates/
// Robots fields. The description/keywords fall back to the site config via
// seo_meta.twig.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 member.twig title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig site keywords
	// fallback).
	Keywords string `json:"keywords,omitempty"`
	// Lang is the html lang attribute; empty defaults to defaultLang.
	Lang string `json:"lang,omitempty"`

	// PageTitle is the k-page bar title (v11 page_title = T.t('pt_reward',
	// lang) = "奖励" in zh-Hans); empty defaults to "奖励".
	PageTitle string `json:"page_title,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "这里会显示你的奖励" (v11 member.twig empty_text default).
	EmptyText string `json:"empty_text,omitempty"`

	// Error is an optional whole-page error state (role=alert) that replaces
	// the normal empty-state shell. The shared SSR handler's own 4xx/5xx error
	// page is separate; this field is for a page the internal API resolves but
	// cannot render (for example a transient dependency failure).
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "奖励" (v11 pt_reward).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// EmptyTextOr returns the empty-state placeholder, defaulting to "这里会显示
// 你的奖励" (v11 member.twig empty_text default).
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyText
}

// DocumentTitle returns the document <title> (v11 member.twig title block
// "{page_title} - {_doc_site}"): Title when set, otherwise "{PageTitle} -
// {SiteName}", otherwise PageTitle alone (PageTitle defaults to "奖励" when
// empty).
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

// HasError reports whether the whole-page error state should render instead of
// the normal empty-state shell.
func (p Page) HasError() bool { return p.Error != "" }

// Render executes the lulu /user/reward template into w. Defaults are applied
// to a local copy (language, page title and empty text) so the embedded
// template can read fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	if p.EmptyText == "" {
		p.EmptyText = defaultEmptyText
	}
	return rewardTmpl.Execute(w, p)
}
