// Role detail page (v11 theme/lulu/html/role/detail.twig, page matrix row
// `lulu GET /role/:id → Role/show`) rendered as a server-side,
// JavaScript-free first screen.
//
// This file lives in the same `role` package as the index (list) slice
// (role.go / index.html). role/detail.twig extends lulu's shared generic
// detail shell `_generic/detail.twig` and only sets
// `page_title = T.t('pt_role_detail', lang)` ("角色详情"). The controller
// (app/web/controller/Role.php:68 `show()`) passes `role` (the role row from
// RolePublicService::webDetail) plus `vod` (the parent video card from
// VodPublicService::cardForRole) and `related_roles` (latestForVod).
//
// Faithful to _generic/detail.twig's `_it` fallback chain (item/detail/art/
// manga/topic/actor/role/live/website): for the role page `_it = role`, so the
// visible body is the role name (h1/title/alt), the role photo cover, the
// remarks badge and the role content. `role` has no type_id/classes/class/
// year/area/blurb/sub/pic_thumb, so the generic shell's tags block, year·area
// meta line and blurb/sub line are all absent — reproduced verbatim, not a
// silent rewrite. The controller passes `related_roles` (not `related`), which
// _generic/detail.twig does not read, so there is no related grid.
//
// SEO head (lulu seo_meta.twig): the title block is `{role.name} - {site}` (or
// seo_ai.title when set); description/keywords are resolved upstream by the
// internal page API (seo_meta.twig's `_sm_item` loop picks the parent `vod`
// first, falling back to `role`, then the site defaults). The social meta
// (Open Graph / Twitter) is driven by the parent video: lulu's seo_meta.twig
// calls social_meta(`vod`, …) when the parent vod is present, so this slice
// emits `og:type video.other` for the video. `role` is NOT in SocialMeta::KINDS
// (only vod/art/topic/actor are), so a role with no visible parent video emits
// no social meta. JSON-LD is intentionally omitted (D05 H.3, pending author
// decision), matching the sibling lulu actor_detail/vod_detail slices.
//
// Error state: a missing/hidden role is a controller-level `abort(404)` before
// this render slice is ever invoked (Role.php show() returns null → 404).
// The slice therefore has no in-band error field; it only guarantees a valid,
// contextually-escaped document for any model it is handed (including a
// degenerate model with no role and no vod, whose title falls back to
// "角色详情" and whose cover falls back to the placeholder poster).
//
// Divergence from v11, documented not silent: v11 renders `role.content` via
// `|raw` (trusted stored HTML); the Go renderer escapes it so the no-JS first
// screen cannot inject markup.
package role

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

const (
	// defaultDetailPageTitle is v11 i18n pt_role_detail (zh-Hans) "角色详情".
	defaultDetailPageTitle = "角色详情"
	// defaultDetailBackLabel is v11 i18n page_back (zh-Hans) "返回".
	defaultDetailBackLabel = "返回"
	// defaultDetailBackHref is the back-link target. v11 _generic/detail.twig
	// emits href="/" with data-k-safe-back (JS would override it with
	// history.back()); the no-JS adaptation keeps "/" as the literal fallback,
	// matching the lulu actor_detail slice.
	defaultDetailBackHref = "/"
)

// DetailPage is the typed model for the lulu role detail first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the role row and the parent video card are produced by the
// internal page API before rendering (the SSR process never talks to business
// storage).
type DetailPage struct {
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 seo_ai.title). When empty, DocumentTitle
	// falls back to "{role.name} - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des,
	// resolved by the page API from the parent vod/role and site fallbacks).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical); also fed to og:url.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the title-bar text (v11 page_title = T.t('pt_role_detail')
	// = "角色详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// Role is the role detail row (v11 `role`), rendered as _generic/detail's
	// `_it`.
	Role RoleDetail `json:"role"`

	// Vod is the parent video card (v11 `vod` from VodPublicService::cardForRole).
	// It is not rendered in the body (the generic detail `_it` chain does not
	// include `vod`); it drives the social meta only. When nil (no visible parent
	// video) no social meta is emitted — faithful to v11, where seo_meta.twig's
	// `_sm_item` loop then selects `role` and social_meta() for `role` returns
	// nothing (role is not in SocialMeta::KINDS). It is a pointer so that
	// encoding/json's omitempty drops it when absent (a value struct would
	// serialize as an empty object).
	Vod *VodCard `json:"vod,omitempty"`
}

// RoleDetail is the role row consumed by _generic/detail.twig as `_it`. Only
// the fields the generic shell reads are carried: name (title/h1/alt), pic
// (cover), remarks (badge) and content (body). `role` carries no type_id/class/
// year/area/blurb/sub/pic_thumb, so there are no tag/meta/sub fields.
type RoleDetail struct {
	// ID is the role id (v11 role.id), carried for the wire contract.
	ID int64 `json:"id"`
	// Name is the role display name (v11 role.name); it drives the <title>,
	// <h1>, cover alt and social-meta fallback. Empty falls back to "角色详情".
	Name string `json:"name,omitempty"`
	// Pic is the role photo (v11 role.pic), the only cover source (role has no
	// pic_thumb).
	Pic string `json:"pic,omitempty"`
	// Remarks is the corner badge (v11 role.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Content is the role introduction text (v11 role.content); escaped on
	// render (v11 uses |raw).
	Content string `json:"content,omitempty"`
}

// VodCard is the parent video card that drives the social meta (v11
// seo_meta.twig `_sm_item = vod` → social_meta('vod') → og:type video.other).
// Only the fields social_meta reads are carried: name (og/twitter title) and
// pic (og/twitter image). The full card (type_name, etc.) is resolved upstream.
type VodCard struct {
	// ID is the parent video id (v11 vod.id), carried for the wire contract.
	ID int64 `json:"id,omitempty"`
	// Name is the parent video title (v11 vod.name); non-empty means the social
	// meta block renders.
	Name string `json:"name,omitempty"`
	// Pic is the parent video poster (v11 vod.pic) for og:image/twitter:image.
	Pic string `json:"pic,omitempty"`
}

// DocumentTitle returns the document <title> (v11 title block): the explicit
// Title (seo_ai.title) when set, otherwise "{role.name} - {site}", with the
// role name falling back to "角色详情".
func (p DetailPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Role.Title()
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// BarTitle returns the page title-bar text (v11 page_title), defaulting to
// "角色详情".
func (p DetailPage) BarTitle() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultDetailPageTitle
}

// PosterPlaceholder returns the placeholder poster asset URL (v11 asset() for
// poster-1.svg) used when the role has no photo.
func (DetailPage) PosterPlaceholder() string { return PlaceholderPoster }

// BackHref returns the back-link target (v11 _generic/detail.twig href="/").
func (DetailPage) BackHref() string { return defaultDetailBackHref }

// BackLabelOr returns the back-link aria-label (page_back = "返回").
func (DetailPage) BackLabelOr() string { return defaultDetailBackLabel }

// Title returns the role display name, falling back to v11's "角色详情".
func (r RoleDetail) Title() string {
	if r.Name != "" {
		return r.Name
	}
	return defaultDetailPageTitle
}

// Poster returns the role photo URL (v11 `_pic = _it.pic|default(_it.pic_thumb)`
// with no pic_thumb on role, so pic only). No "no picture" sentinel check is
// applied here: the generic detail cover uses pic verbatim, matching v11 (the
// sentinel check is only applied by content_card.twig, not the detail cover).
func (r RoleDetail) Poster() string {
	return r.Pic
}

// Poster returns the parent video poster for the social meta (v11
// social_meta's `_sm_item.pic`), trimmed; empty yields no og/twitter image.
func (v VodCard) Poster() string {
	return strings.TrimSpace(v.Pic)
}

// RenderDetail executes the lulu role detail template into w. The language
// default is applied to a local copy so the embedded template can read it
// directly.
func RenderDetail(w io.Writer, p DetailPage) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return detailTmpl.Execute(w, p)
}
