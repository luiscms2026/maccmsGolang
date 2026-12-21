// Role detail page for the kanju (看剧) theme
// (v11 route `GET /role/{id}` → `Role::show` → theme/kanju/html/role/detail.twig)
// rendered as a server-side, JavaScript-free first screen.
//
// This file lives in the same `role` package as the index (list) slice
// (role.go / index.html). role/detail.twig extends the kanju shared generic
// detail shell `_generic/detail.twig` and only sets
// `page_title = T.t('pt_role_detail', lang)` ("角色详情"); it sets no
// page_mod/card_module and no detail_extra. The controller
// (app/web/controller/Role.php:68 `show()`) passes `role` (the role row from
// RolePublicService::webDetail) plus `vod` (VodPublicService::cardForRole) and
// `related_roles` (latestForVod).
//
// Faithful to _generic/detail.twig's `_it` fallback chain (item/detail/art/
// manga/topic/actor/role/live/website): for the role page `_it = role`, so the
// visible body is the role name (h1/title/alt), the role photo cover, the
// remarks badge and the role content. `role` has no type_id/classes/class/
// year/area/blurb/sub/pic_thumb (RolePublicService::formatListItem/buildDetail
// carry only id/vod_id/actor_id/actor_name/name/en/letter/color/remarks/pic/
// sort/score/hits/…/content/jump_url), so the generic shell's tags block,
// year·area meta line and blurb/sub line are all absent — reproduced verbatim,
// not a silent rewrite. The controller passes `vod`/`related_roles` (not the
// `related` variable `_generic/detail.twig` reads), so the "相关结果" related
// grid is empty; `Related` is kept for shell parity and future wiring.
//
// The back bar href in v11 is `javascript:history.back()` (no back_href and no
// book _mod for role); the no-JS first screen instead renders the server-side
// role list address `/role` (same adaptation the kanju actor_detail slice makes
// for `/actor`).
//
// Deliberate, documented divergence from v11: v11 renders `role.content` via
// `|raw` (trusted stored HTML); the Go renderer escapes it so the no-JS first
// screen cannot inject markup. Every other field is contextually escaped by
// html/template.
package role

import (
	"embed"
	"html/template"
	"io"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

const (
	// defaultDetailTitle is v11 i18n pt_role_detail (zh-Hans) "角色详情".
	defaultDetailTitle = "角色详情"
	// defaultDetailBackHref is the no-JS adaptation of the v11
	// `javascript:history.back()` back target: the role list page.
	defaultDetailBackHref = "/role"
	// defaultRelatedTitle is T.t('ais_related', 'zh-Hans') — the related
	// section heading (rendered only when Related is non-empty, which v11
	// never passes for the role detail page).
	defaultRelatedTitle = "相关结果"
)

// DetailPage is the typed model for the kanju role detail first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang/Alternates mirror
// the shared page shell; Role is the role entity and Related is the generic
// detail "相关结果" grid (empty in the faithful render, see the package
// comment). Error renders an in-band controlled error state (role=alert) when
// non-empty, matching the role index slice's error convention.
type DetailPage struct {
	// SiteName is the site name used as the <title> suffix (v11
	// `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is an optional resolved document <title> override; when empty the
	// template falls back to "{role.name} - {site.name}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, url_rule.role).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for the languages in which the
	// role has a non-empty name translation (v11 page.alternates from
	// RolePublicService::translatedLangs).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Role is the role entity rendered as the generic detail `_it`.
	Role RoleDetail `json:"role"`

	// Related is the "相关结果" card grid (v11 generic detail `related`). It
	// stays empty for the role detail page (v11 passes vod/related_roles, not
	// related); the section renders only when non-empty.
	Related []Card `json:"related,omitempty"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the detail body.
	Error string `json:"error,omitempty"`
}

// RoleDetail is the role row consumed by _generic/detail.twig as `_it`. Only
// the fields the generic shell reads are carried: name (title/h1/alt), pic
// (cover), remarks (badge) and content (body). `role` carries no type_id/class/
// year/area/blurb/sub/pic_thumb, so there are no tag/meta/sub fields.
type RoleDetail struct {
	// ID is the role id (v11 role.id), carried for the wire contract.
	ID int64 `json:"id"`
	// Name is the role display name (v11 role.name); drives <title>, <h1> and
	// the cover alt. Empty falls back to "角色详情".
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

// LangOr returns Lang, falling back to DefaultLang.
func (p DetailPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// NameOrBar returns the role name, falling back to "角色详情" when empty (v11
// `_title` is the name when non-empty, else the page-bar title).
func (p DetailPage) NameOrBar() string { return p.Role.Title() }

// DocTitle returns the document <title>: the explicit Title when set, else
// "{name} - {site.name}" (v11 `{{ _title }} - {{ site.name }}`), else the bare
// title.
func (p DetailPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := p.NameOrBar()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// BackHref returns the back-link target (/role).
func (DetailPage) BackHref() string { return defaultDetailBackHref }

// RelatedTitleOr returns the related section heading (ais_related = "相关结果").
func (DetailPage) RelatedTitleOr() string { return defaultRelatedTitle }

// Title returns the role display name, falling back to "角色详情".
func (r RoleDetail) Title() string {
	if r.Name != "" {
		return r.Name
	}
	return defaultDetailTitle
}

// Poster returns the role photo URL (v11 `_pic = _it.pic|default(_it.pic_thumb)`
// with no pic_thumb on role, so pic only). No "no picture" sentinel check is
// applied here: the generic detail cover uses pic verbatim, matching v11.
func (r RoleDetail) Poster() string { return r.Pic }

// RenderDetail executes the kanju role detail template into w. The language
// default is applied to a local copy so the embedded template can read it
// directly without mutating the caller's DetailPage.
func RenderDetail(w io.Writer, p DetailPage) error {
	if p.Lang == "" {
		p.Lang = DefaultLang
	}
	return detailTmpl.Execute(w, p)
}
