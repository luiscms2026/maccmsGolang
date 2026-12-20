// Package vodplayerpwd renders the lulu (噜噜视频) theme standalone player
// password gate first screen (影片播放密码门闸, the page shown at
// `GET /vod/player/{id}/{sid}/{nid}` while the content/play dimension has a
// password set and the current identity has not unlocked it — v11
// `Play::player()` → `ThemeRenderer::render('vod/player_pwd', …)`,
// `theme/lulu/html/vod/player_pwd.twig`) as a server-side, JavaScript-free
// first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into templates/lulu/*),
// so the internal page API must render this page through this package directly
// — that wiring is pending integration (待联调). It does not touch any public
// template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/vod/player_pwd.twig — a three-line template
// that extends lulu/html/_generic/list.twig and sets
// page_title = T.t('pt_vod', lang) = "视频" in zh-Hans): the first screen — the
// document shell (<title> "{视频} - {site}", the SEO description/keywords from
// the base seo_meta.twig resolution falling back to the site config, canonical
// + hreflang alternates), the k-page back bar, the k-page__title heading and
// the server-rendered empty state (暂无内容) — is fully server-rendered and
// readable without JavaScript. Unlike the default theme (which renders a
// `vod_pwd_gate.twig` password form), the lulu player password gate is a
// placeholder: it does NOT render a password input, a "获取密码" link or the
// plaintext password hint, even though `Play::player` passes `vod`/`sid`/`nid`/
// `dimension`/`password` (url/text/type) into the theme context (the lulu gate
// template ignores them all and falls through to the generic list shell, which
// has no items for the gate — the controller passes no `items`/`children`/
// `module` — hence the empty state). This is reproduced verbatim per B02
// 按 v11 现状复现 — the password verification and unlock semantics themselves
// live server-side (`VodPublicService::playerGate` + the unlock API), and this
// package only renders the faithful lulu gate shell; the un-rendered password
// data is a known v11 theme gap, listed here rather than silently "fixed".
//
// The og:/twitter: social-meta surface that v11's base seo_meta.twig would
// also emit for the protected vod item is intentionally not reproduced here:
// the sibling lulu gate slices render only the title/description/keywords/
// canonical/robots/alternates shell, and the full vod social-meta for the
// unlocked page is owned by the sibling vod_detail/player slices. The internal
// page API must therefore keep feeding the password gate the same SEO shell
// fields it feeds the gate slices, and must not expose the protected vod name/
// pic through this renderer.
//
// Caching: the password gate is per-identity (the unlock state differs per
// visitor), so v11 never writes it to PageCache. The integrator must serve
// this page with no-store headers; the HTML itself carries no robots meta by
// default because the lulu stub never overrides the base meta block (unlike the
// default theme's vod_pwd_gate, which sets noindex,nofollow).
//
// v11 route: GET /vod/player/{id}/{sid}/{nid} -> Play::player
// (app/web/controller/Play.php:165,195; docs/reference/raw/page-matrix.tsv
// 「lulu Play/player」). The `/play` page (`Play::show`) does not render
// player_pwd directly: it swaps the player area for an iframe pointing at this
// standalone player page when the dimension is password-gated.
package vodplayerpwd

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_vod (zh-Hans) "视频", the page_title the
	// lulu vod player password-gate stub sets.
	defaultPageTitle = "视频"
	// defaultEmptyText is v11 _generic/list.twig empty_text default.
	defaultEmptyText = "暂无内容"
)

//go:embed player_pwd.html
var playerPwdFS embed.FS

// playerPwdTmpl parses the embedded template; ParseFS names it by its base
// name ("player_pwd.html"), the name the shared renderer must dispatch to once
// the embed glob includes templates/lulu/html-vod-player_pwd-twig/*.
var playerPwdTmpl = template.Must(template.ParseFS(playerPwdFS, "player_pwd.html"))

// Alternate is one hreflang alternate link (v11 page.alternates {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Page is the typed model for the lulu theme vod player password-gate first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates) are produced by the internal page API before rendering (the SSR
// process never talks to business storage). PageTitle and EmptyText default to
// the v11 zh-Hans values on Render.
//
// The v11 controller also passes `vod`/`sid`/`nid`/`dimension`/`password`
// (url/text/type) into the theme context, but the lulu player_pwd template
// ignores them all, so they are intentionally not part of this model (see the
// package comment).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 list.twig title block:
	// "{page_title} - {_doc_site}").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig
	// resolution, site description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig resolution,
	// site keywords fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /vod/player/{id}/
	// {sid}/{nid} or /{lang}/vod/player/{id}/{sid}/{nid}).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive. The v11 lulu gate renders none (its
	// stub never overrides the base meta block), so this is normally empty;
	// it is carried for wire parity with the sibling lulu slices and rendered
	// only when non-empty.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates; the
	// password gate page lists only the default language).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the k-page bar title and <h1> text (v11 page_title =
	// T.t('pt_vod', lang) = "视频" in zh-Hans); empty defaults to "视频".
	PageTitle string `json:"page_title,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无内容" (v11 _generic/list.twig empty_text).
	EmptyText string `json:"empty_text,omitempty"`

	// Error is the optional server-side error state. When non-empty the
	// heading + empty state are replaced by a single escaped error notice, so
	// the integrator can render a friendly first screen for a failed gate
	// render instead of a bare HTTP error. The v11 lulu gate has no error
	// branch (the gate is either served or the player page is), so this is a
	// render-half convenience carried for parity with the sibling slices.
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "视频" (v11 pt_vod).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 list.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "视频" when empty).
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

// EmptyTextOr returns the empty-state placeholder, defaulting to "暂无内容".
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyText
}

// Render executes the lulu vod player password-gate template into w. Defaults
// are applied to a local copy (language, page title and empty text) so the
// embedded template can read fields directly without mutating the caller's
// Page.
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
	return playerPwdTmpl.Execute(w, p)
}
