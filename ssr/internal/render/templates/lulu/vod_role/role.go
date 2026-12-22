// Package vod_role renders the lulu (噜噜视频) theme 影片角色页
// (`GET /vod/role/:id` and `GET /:lang/vod/role/:id`, page matrix row
// `VodRole/show`, v11 theme/lulu/html/vod/role.twig) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html, whose `//go:embed templates/*.html`
// glob does not recurse into templates/lulu/html-vod-role-twig/*), so the
// internal page API must render through this package directly — that wiring is
// pending integration (待联调). It does not touch any public template,
// registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/vod/role.twig (controller
// app/web/controller/VodRole.php:43): the lulu vod role template is a stub —
// it extends the generic detail shell `lulu/html/_generic/detail.twig` and
// only sets `page_title = T.t('pt_vod_detail')` ("视频详情"). It maps NEITHER
// the parent `vod` NOR the `roles` list into _generic/detail.twig's `_it`
// variable (whose fallback chain is item/detail/art/manga/topic/actor/role/
// live/website), so the visible body is the bare "视频详情" detail shell: a
// title bar with a back link, the placeholder poster and a "视频详情" heading.
// The role list is therefore NOT rendered by v11's lulu theme — unlike the
// default theme's vod/role.twig, which renders the role list with a "暂无角色~~"
// empty state. This is a faithful reproduction of v11's current lulu behavior,
// not a silent rewrite; the Roles/Total fields are carried in the model for the
// wire contract and future wiring.
//
// The document <head> IS still populated from the vod (v11 seo_meta.twig reads
// `vod` for description/keywords and social_meta reads vod.name/vod.pic for the
// Open Graph/Twitter cards), while the document <title> is the "视频详情" page
// title (v11's _generic/detail.twig title block uses the empty `_it`, so
// `_title` falls back to `page_title`). The description/keywords themselves are
// resolved upstream by the internal page API into Description/Keywords, exactly
// like the sibling lulu actor_detail slice. The social cards are emitted only
// when the vod row is present and named (v11 seo_meta.twig gates on
// `vod.id` truthiness and SocialMeta::render returns nothing for an empty
// title), reproduced here via HasSocialMeta.
//
// Error state: a missing vod (vod id not found / hidden for this identity) is a
// controller-level 404 (`webVodPage` returns null → abort(404)) before this
// render slice is ever invoked, exactly like v11; the render slice itself only
// guarantees a valid, escaped document for any model it is handed (including a
// degenerate model with no vod and no roles, whose title falls back to
// "视频详情" and whose cover falls back to the placeholder poster).
//
// JSON-LD structured data is intentionally omitted: D05 domain note H.3 marks
// whether structured data must land this round as a pending author decision
// (the same deliberate omission as the sibling lulu slices).
package vod_role

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed role.html
var roleFS embed.FS

// roleTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "role.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/lulu/html-vod-role-twig/*.html.
var roleTmpl = template.Must(template.New("role.html").ParseFS(roleFS, "role.html"))

const (
	// defaultLang is the v11 lang.default factory value (the page matrix only
	// enables zh-Hans).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_vod_detail (zh-Hans) "视频详情".
	defaultPageTitle = "视频详情"
	// defaultBackHref is v11 _generic/detail.twig's back target for lulu: "/"
	// (the `data-k-safe-back` hook intercepts this in JavaScript; without JS
	// it navigates home). Unlike the kanju shell (javascript:history.back()),
	// the lulu shell links the back control to the home page.
	defaultBackHref = "/"
	// defaultBackLabel is v11 i18n page_back (zh-Hans) "返回".
	defaultBackLabel = "返回"
	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The poster
	// placeholder image lives under this prefix; the page API should emit the
	// same server-resolved path, this constant is the built-in fallback.
	defaultAssetBase = "/theme/lulu/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when the vod has
// no usable image (v11 asset('images/placeholder/poster-1.svg') resolved
// against the built-in lulu pack). The lulu vod role stub always shows it
// because `_it` is empty (no cover source).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// ShowPage is the typed model for the lulu theme vod role page first screen.
// Every field that reaches the browser is escaped contextually by
// html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang/Alternates mirror
// the shared page.Model shell (internal/page) plus the hreflang alternates; the
// page-specific data lives in Vod, Total and Roles. The internal page API is
// expected to populate Title, Description, Keywords, Canonical and the
// alternates before returning this model.
type ShowPage struct {
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11 lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11 seo_ai.title); when empty,
	// DocumentTitle falls back to "{page_title} - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (also fed to og:url when set).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the title-bar and heading text (v11 page_title =
	// T.t('pt_vod_detail') = "视频详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// Vod is the parent vod whose role list is shown (v11 `vod` from
	// VodPublicService::webVodPage). Only id/name/pic are read by this render:
	// id gates the social meta (v11 seo_meta.twig emits it only when vod.id is
	// truthy), name/pic drive og:title/og:image via SocialMeta.
	Vod Vod `json:"vod"`
	// Total is the role count (v11 `total` from RolePublicService::listForVod).
	Total int `json:"total,omitempty"`
	// Roles is the role list (v11 `roles`), ordered `sort DESC, id DESC`, up to
	// 999 entries. It is carried for the wire contract only: v11's lulu
	// vod/role.twig does not render it (see the package comment).
	Roles []Role `json:"roles,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Vod is the parent vod referenced by the role page. Only the fields the v11
// lulu render (seo_meta.twig + SocialMeta) reads are carried.
type Vod struct {
	// ID is the vod id (v11 vod.id); it gates the social meta exactly like
	// seo_meta.twig's `vod.id|default(0)` truthiness check.
	ID int64 `json:"id,omitempty"`
	// Name is the vod name (v11 vod.name), used for og:title/twitter:title.
	Name string `json:"name,omitempty"`
	// Pic is the vod poster (v11 vod.pic), used for og:image/twitter:image.
	Pic string `json:"pic,omitempty"`
}

// Role is one entry in the vod role list. It mirrors the fields the default
// theme's vod/role.twig reads (id, name, pic and the optional actor_name
// caption) so the wire contract stays uniform across themes even though the
// lulu render does not draw the list.
type Role struct {
	ID int64 `json:"id"`
	// Name is the role display name (v11 role.name).
	Name string `json:"name"`
	// Pic is the role poster image URL (v11 role.pic).
	Pic string `json:"pic,omitempty"`
	// ActorName is the 扮演者 caption (v11 role.actor_name).
	ActorName string `json:"actor_name,omitempty"`
}

// DocumentTitle returns the document <title> (v11 title block): the explicit
// Title (seo_ai.title) when set, otherwise "{page_title} - {site}" with the
// page title defaulting to "视频详情" and the site suffix omitted when
// SiteName is empty.
func (p ShowPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	bar := p.BarTitle()
	if p.SiteName != "" {
		return bar + " - " + p.SiteName
	}
	return bar
}

// BarTitle returns the title-bar and heading text (v11 page_title), defaulting
// to "视频详情".
func (p ShowPage) BarTitle() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// PosterPlaceholder returns the placeholder poster asset URL used when the vod
// has no usable image (v11 asset() for poster-1.svg). The lulu vod role stub
// always renders it because the generic detail `_it` is empty.
func (ShowPage) PosterPlaceholder() string { return PlaceholderPoster }

// BackHref returns the back link target ("/" — v11 lulu _generic/detail.twig's
// back control links home, with the data-k-safe-back JS hook).
func (ShowPage) BackHref() string { return defaultBackHref }

// BackLabelOr returns the back link aria-label (page_back = "返回").
func (ShowPage) BackLabelOr() string { return defaultBackLabel }

// HasSocialMeta reports whether the vod-derived Open Graph / Twitter cards must
// be emitted: v11 seo_meta.twig gates on the vod id being truthy (so `_sm_item`
// is set) and SocialMeta::render returns nothing for an empty (or
// whitespace-only) title. The name here is already plain-ed upstream by the
// page API; the TrimSpace check reproduces the empty-title short-circuit.
func (p ShowPage) HasSocialMeta() bool {
	return p.Vod.ID != 0 && strings.TrimSpace(p.Vod.Name) != ""
}

// Render executes the lulu vod role template into w. The language default is
// applied to a local copy so the embedded template can read it directly.
func Render(w io.Writer, p ShowPage) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return roleTmpl.Execute(w, p)
}
