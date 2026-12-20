// Package vod_role renders the kanju (看剧) theme 影片角色页
// (`GET /vod/role/:id` and `GET /:lang/vod/role/:id`, page matrix row
// `VodRole/show`) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html, whose `//go:embed templates/*.html`
// glob does not recurse into templates/kanju/vod_role/*), so the internal page
// API must either render through this package directly or the shared renderer
// must learn to dispatch by theme/page — that wiring is pending integration
// (待联调). It does not touch any public template, registry, route or shared
// model.
//
// Faithful to v11 theme/kanju/html/vod/role.twig (controller
// app/web/controller/VodRole.php:43): the kanju vod role template is a stub —
// it extends the generic detail shell `kanju/html/_generic/detail.twig` and
// only sets `page_title = T.t('pt_vod_detail')` ("视频详情"). It maps NEITHER
// the parent `vod` NOR the `roles` list into _generic/detail.twig's `_it`
// variable (whose fallback chain is item/detail/art/manga/topic/actor/role/
// live/website), so the visible body is the bare "视频详情" detail shell: a
// title bar with a back link, the placeholder poster and a "视频详情" heading.
// The role list is therefore NOT rendered by v11's kanju theme — unlike the
// default theme's vod/role.twig, which renders the role list with a "暂无角色~~"
// empty state. This is a faithful reproduction of v11's current kanju behavior,
// not a silent rewrite; the Roles/Total fields are carried in the model for the
// wire contract and future wiring.
//
// The document <head> IS still populated from the vod (v11 seo_meta.twig reads
// `vod` for description/keywords, falling back to `type` then the site
// defaults), while the document <title> is the "视频详情" page title (v11's
// _generic/detail.twig title block uses the empty `_it`, so `_title` falls back
// to `page_title`). The description/keywords themselves are resolved upstream
// by the internal page API into Description/Keywords, exactly like the sibling
// kanju actor_detail slice.
//
// Theme difference vs lulu (documented, not a silent rewrite): v11's kanju
// seo_meta.twig does NOT call the `social_meta()` helper (only lulu's
// seo_meta.twig does), so the kanju vod role page emits NO Open Graph / Twitter
// cards and NO JSON-LD. The kanju title block is `{{ _title }} - {{ site.name }}`
// (no seo_ai.title override, no `_doc_site` suffix), so this slice has no Title
// override field either.
//
// Error state: a missing vod (vod id not found / hidden for this identity) is a
// controller-level 404 (`webVodPage` returns null → abort(404)) before this
// render slice is ever invoked, exactly like v11; the render slice itself only
// guarantees a valid, escaped document for any model it is handed (including a
// degenerate model with no vod and no roles, whose title falls back to
// "视频详情" and whose cover falls back to the placeholder poster).
package vod_role

import (
	"embed"
	"html/template"
	"io"
)

//go:embed show.html
var showFS embed.FS

// showTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "show.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/kanju/vod_role/*.html.
var showTmpl = template.Must(template.ParseFS(showFS, "show.html"))

const (
	// defaultLang is the v11 lang.default factory value (the page matrix only
	// enables zh-Hans).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_vod_detail (zh-Hans) "视频详情".
	defaultPageTitle = "视频详情"
	// defaultBackLabel is v11 i18n page_back (zh-Hans) "返回".
	defaultBackLabel = "返回"
	// defaultBackHref is the no-JS adaptation of v11 _generic/detail.twig's
	// `javascript:history.back()` back target: the vod list page. This is the
	// same adaptation the kanju vod_detail slice makes with /vod (and the
	// actor_detail slice with /actor).
	defaultBackHref = "/vod"
	// defaultAssetBase is the built-in kanju theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The poster
	// placeholder image lives under this prefix; the page API should emit the
	// same server-resolved path, this constant is the built-in fallback.
	defaultAssetBase = "/theme/kanju/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when the vod has
// no usable image (v11 asset('images/placeholder/poster-1.svg') resolved
// against the built-in kanju pack). The kanju vod role stub always shows it
// because `_it` is empty (no cover source).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// ShowPage is the typed model for the kanju theme vod role page first screen.
// Every field that reaches the browser is escaped contextually by
// html/template.
//
// SiteName/Description/Keywords/Canonical/Robots/Lang/Alternates mirror the
// shared page.Model shell (internal/page) plus the hreflang alternates; the
// page-specific data lives in Vod, Total and Roles. The internal page API is
// expected to populate Description, Keywords, Canonical and the alternates
// before returning this model.
type ShowPage struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// site.name in the _generic/detail.twig title block).
	SiteName string `json:"site_name,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig, resolved by
	// the page API from vod.seo_des/blurb/content, type.seo_des and the site
	// fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (shared page.Model shell field; the
	// kanju base layout does not emit robots for this page, so it is empty in
	// the faithful render).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the title-bar and heading text (v11 page_title =
	// T.t('pt_vod_detail') = "视频详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// Vod is the parent vod whose role list is shown (v11 `vod` from
	// VodPublicService::webVodPage). It is carried for the wire contract only:
	// unlike the lulu theme, v11's kanju vod role render emits no social meta,
	// so id/name/pic do not drive any visible output here.
	Vod Vod `json:"vod"`
	// Total is the role count (v11 `total` from RolePublicService::listForVod).
	Total int `json:"total,omitempty"`
	// Roles is the role list (v11 `roles`), ordered `sort DESC, id DESC`, up to
	// 999 entries. It is carried for the wire contract only: v11's kanju
	// vod/role.twig does not render it (see the package comment).
	Roles []Role `json:"roles,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Vod is the parent vod referenced by the role page. Only the wire-contract
// fields are carried; the kanju render does not read them (no social meta, no
// vod name in the title).
type Vod struct {
	// ID is the vod id (v11 vod.id).
	ID int64 `json:"id,omitempty"`
	// Name is the vod name (v11 vod.name).
	Name string `json:"name,omitempty"`
	// Pic is the vod poster (v11 vod.pic).
	Pic string `json:"pic,omitempty"`
}

// Role is one entry in the vod role list. It mirrors the fields the default
// theme's vod/role.twig reads (id, name, pic and the optional actor_name
// caption) so the wire contract stays uniform across themes even though the
// kanju render does not draw the list.
type Role struct {
	ID int64 `json:"id"`
	// Name is the role display name (v11 role.name).
	Name string `json:"name"`
	// Pic is the role poster image URL (v11 role.pic).
	Pic string `json:"pic,omitempty"`
	// ActorName is the 扮演者 caption (v11 role.actor_name).
	ActorName string `json:"actor_name,omitempty"`
}

// DocumentTitle returns the document <title> (v11 title block): the page title
// ("视频详情") followed by " - {site}", with the site suffix omitted when
// SiteName is empty. The kanju title block has no seo_ai.title override, so
// there is no explicit Title field on this model.
func (p ShowPage) DocumentTitle() string {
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
// has no usable image (v11 asset() for poster-1.svg). The kanju vod role stub
// always renders it because the generic detail `_it` is empty.
func (ShowPage) PosterPlaceholder() string { return PlaceholderPoster }

// BackHref returns the back link target (/vod, the no-JS adaptation of
// javascript:history.back()).
func (ShowPage) BackHref() string { return defaultBackHref }

// BackLabelOr returns the back link aria-label (page_back = "返回").
func (ShowPage) BackLabelOr() string { return defaultBackLabel }

// Render executes the kanju vod role template into w. The language default is
// applied to a local copy so the embedded template can read it directly.
func Render(w io.Writer, p ShowPage) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return showTmpl.Execute(w, p)
}
