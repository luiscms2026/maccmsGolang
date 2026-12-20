// Package roledetail renders the lulu (噜噜视频) theme role detail page
// (`/role/{id}` and `/{lang}/role/{id}`, v11 `Role::show()`,
// lulu/html/role/detail.twig) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. Like the
// sibling lulu actor detail package (templates/lulu/actor_detail), it is not
// yet wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route or shared model.
//
// Faithful to v11 theme/lulu/html/role/detail.twig, which is a three-line
// override of the shared theme generic detail shell: it extends
// lulu/html/_generic/detail.twig and only sets `page_title =
// T.t('pt_role_detail', lang)` ("角色详情" in zh-Hans). The generic shell
// renders the document title and SEO metadata, the page title bar, the cover,
// the profile body (name, remarks badge, content) and an optional related
// grid. Because a v11 role carries no type_id, no classes/class, no
// year/area/blurb/sub, the generic shell renders no cover aspect-ratio style,
// no tags, no "year · area" meta line and no secondary blurb/sub line for this
// page — only the cover, the <h1> name, the optional remarks badge and the
// optional content block are produced. The theme's htmx fragment swapping,
// theme toggle and popup scripts are progressive enhancement and are
// intentionally absent here so the first screen stays readable and navigable
// without JavaScript.
//
// The v11 Role controller (app/web/controller/Role.php:show) passes `role`,
// `vod` and `related_roles`. The generic shell renders the body from `role`
// (`_it`) and never reads `related_roles` (it renders a `related` variable,
// which Role::show does not pass), so the related grid and the sibling 角色表
// do not render for this page. The `vod` payload is consumed only by the
// head's seo_meta widget: when the owning film is visible, v11's
// seo_meta.twig selects `vod` ahead of `role` and emits the vod Open Graph /
// Twitter social meta (og:type=video.other). This package reproduces that via
// the Vod field — nil (no visible film) renders no social meta, because
// `role` is not in SocialMeta::KINDS (app/common/util/SocialMeta.php).
//
// Two deliberate, documented divergences from v11:
//
//  1. v11 renders role.content via `|raw` (trusted stored HTML); the Go
//     renderer escapes it so the no-JS first screen cannot inject markup.
//
//  2. JSON-LD structured data is intentionally omitted: D05 domain note H.3
//     marks whether structured data (SocialMeta's schema.org JSON-LD) must land
//     this round as a pending author decision. This matches every sibling
//     detail slice (vod_detail / art_detail / actor_detail / topic_detail /
//     manga_detail), which all render the Open Graph / Twitter meta tags but
//     not the JSON-LD.
package roledetail

import (
	"embed"
	"html/template"
	"io"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_role_detail (zh-Hans) "角色详情".
	defaultPageTitle = "角色详情"
	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The poster
	// placeholder image lives under this prefix; the page API should emit the
	// same server-resolved path, this constant is the built-in fallback.
	defaultAssetBase = "/theme/lulu/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when the role has
// no usable image (v11 asset('images/placeholder/poster-1.svg') resolved
// against the built-in lulu pack).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// Page is the typed model for the lulu role detail first screen. Every field
// that reaches the browser is escaped contextually by html/template except
// Role.Content, which is a documented, escaped divergence from v11's `|raw`
// (see the package comment).
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the role row and the optional owning-film card are produced by
// the internal page API before rendering (the SSR process never talks to
// business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 seo_ai.title). When empty, DocTitle
	// falls back to "{name} - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des),
	// resolved by the provider: when the owning film (Vod) is absent, _sm_des
	// falls back to role.content (meta_text-truncated) then the site
	// description; when Vod is present, seo_meta.twig selects the vod list
	// item first, which carries no seo_des/blurb/content, so _sm_des falls
	// back to the site description. It is also the social-meta description.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key, resolved
	// by the provider).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, also og:url).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates; only the
	// languages with a translated role name are listed).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the title-bar text (v11 page_title =
	// T.t('pt_role_detail', lang) = "角色详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// Role is the role detail row consumed by _generic/detail.twig as `_it`.
	Role Role `json:"role"`

	// Vod is the owning film card (v11 Role::show `vod`,
	// VodPublicService::cardForRole), present only when the film is visible.
	// It drives the conditional Open Graph / Twitter social meta
	// (og:type=video.other); nil renders none (role itself is not in
	// SocialMeta::KINDS). The lulu generic shell never renders the vod in the
	// page body — only the head's social meta reads it.
	Vod *Vod `json:"vod,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Role is the role detail row consumed by _generic/detail.twig as `_it`. Only
// the fields the generic shell reads are rendered (name, pic, remarks,
// content); the remaining fields are carried for the wire contract and for the
// provider-side url_rule / related wiring. A v11 role has no type_id, no
// classes/class, no year/area/blurb/sub and no pic_thumb, so those fields are
// intentionally absent from this model. The PublicRole fields the lulu generic
// shell never reads — name_fallback/remarks_fallback/content_fallback, letter,
// color, sort, score, hits*/up/down/score_num, jump_url and updated_at — are
// likewise omitted: this slice models exactly what the shell consumes plus the
// identifying keys (id/vod_id/actor_id/actor_name/en) the provider needs.
type Role struct {
	// ID is the role id (v11 role.id), carried for the wire contract.
	ID int64 `json:"id"`
	// VodID is the owning vod id (v11 role.vod_id), carried for the wire
	// contract (the default theme links back to it; the lulu generic shell
	// does not render it).
	VodID int64 `json:"vod_id,omitempty"`
	// ActorID is the performer id (v11 role.actor_id, 0 = name-only).
	ActorID int64 `json:"actor_id,omitempty"`
	// ActorName is the performer name (v11 role.actor_name), carried for the
	// wire contract (the default theme renders it; the lulu generic shell
	// does not).
	ActorName string `json:"actor_name,omitempty"`
	// Name is the role display name (v11 _name); it drives the <title> and
	// <h1>. Empty falls back to "角色详情".
	Name string `json:"name,omitempty"`
	// En is the role alias (v11 role.en), carried for the provider-side
	// url_rule('role', …) resolution; the generic shell does not render it.
	En string `json:"en,omitempty"`
	// Remarks is the corner badge (v11 _it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Pic is the role photo (v11 _it.pic). The role row has no pic_thumb.
	Pic string `json:"pic,omitempty"`
	// Content is the role introduction (v11 _it.content); escaped on render
	// (v11 uses |raw).
	Content string `json:"content,omitempty"`
}

// Vod is the owning film card consumed by the head's social meta. It re-declares
// only the fields v11's seo_meta.twig reads from the vod list item — id (the
// selection guard), name (the social-meta title) and pic (the social-meta
// image) — plus the key the provider maps from VodPublicService::cardForRole.
// The lulu generic detail shell never renders any of it in the body.
type Vod struct {
	// ID is the vod id (v11 vod.id); non-zero marks the film as present.
	ID int64 `json:"id"`
	// Name is the film title (v11 vod.name), the social-meta og:title /
	// twitter:title. Empty renders no social meta (SocialMeta::render returns
	// "" for an empty title).
	Name string `json:"name,omitempty"`
	// Pic is the film poster (v11 vod.pic, img_url-resolved by the provider),
	// the social-meta og:image / twitter:image. Empty renders no image meta.
	Pic string `json:"pic,omitempty"`
}

// DocTitle returns the document <title> (v11 title block): the explicit Title
// (seo_ai.title) when set, otherwise "{name} - {site}" with name falling back
// to "角色详情".
func (p Page) DocTitle() string {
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
func (p Page) BarTitle() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// PosterPlaceholder returns the placeholder poster asset URL (v11 asset() for
// poster-1.svg) used when the role has no usable image.
func (Page) PosterPlaceholder() string { return PlaceholderPoster }

// Title returns the role display name, falling back to v11's "角色详情".
func (r Role) Title() string {
	if r.Name != "" {
		return r.Name
	}
	return defaultPageTitle
}

// Poster returns the role photo URL: pic, else "" (the template then renders
// the server-side placeholder). It mirrors the generic detail template's
// `_pic = _it.pic|default(_it.pic_thumb)` with the role's absent pic_thumb
// resolving to "".
func (r Role) Poster() string {
	return r.Pic
}

// Render executes the lulu role detail template into w. The language default
// is applied to a local copy so the embedded template can read it directly.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return detailTmpl.Execute(w, p)
}
