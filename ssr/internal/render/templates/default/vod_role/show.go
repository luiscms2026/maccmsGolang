// Package vodrole renders the default theme's 影片角色页 (`GET /vod/role/:id`
// and `GET /:lang/vod/role/:id`, page matrix row `VodRole/show`) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html, whose `//go:embed templates/*.html`
// glob does not recurse into templates/default/vod_role/*), so the internal
// page API must either render through this package directly or the shared
// renderer must learn to dispatch by theme/page — that wiring is pending
// integration (待联调). It does not touch any public template, registry, route
// or shared model.
//
// Faithful to v11 (theme/default/html/vod/role.twig, controller
// app/web/controller/VodRole.php:43): the first screen — the document title
// (`{vod.name} 角色 - {site.name}`), the panel heading (`{vod.name} 角色（N）`
// with a link back to the vod detail page) and the server-rendered role list
// (each role's poster, name and optional "饰 {actor_name}" caption, linking to
// the role detail page) — is fully server-rendered and readable without
// JavaScript. The empty list renders the v11 `暂无角色~~` placeholder.
//
// Error state: a missing vod (vod id not found / hidden for this identity) is
// a controller-level 404 (`webVodPage` returns null → abort(404)) before this
// render slice is ever invoked, exactly like v11; the render slice itself only
// guarantees a valid, escaped document for any model it is handed (including a
// degenerate model with no roles and an empty vod name, whose title falls back
// to "角色").
//
// URLs: the role detail link is the fixed native route `/role/{id}` — v11's
// vod/role.twig hard-codes `href="/role/{{ role.id }}"` and does not use the
// `url_role` helper (unlike role/index.twig and role/detail.twig). The vod
// detail link arrives pre-resolved in Vod.URL (url_vod, owned by the server's
// D05 UrlRuleService); when absent the render slice falls back to the factory
// default `/vod/{id}.html`. Poster images render only when Pic is non-empty
// (the v11 template always emits the <img>, but with an empty `src` when the
// role has no poster; omitting it is the same convention this module's
// actor_index/vod_detail slices already use, and avoids a broken-image <img>).
package vodrole

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed show.html
var showFS embed.FS

// showTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "show.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/default/vod_role/*.html.
var showTmpl = template.Must(template.ParseFS(showFS, "show.html"))

// DefaultLang is the v11 lang.default factory value (the page matrix only
// enables zh-Hans).
const DefaultLang = "zh-Hans"

// ShowPage is the typed model for the default theme vod role page first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page); the page-specific data lives in Vod, Total
// and Roles. The internal page API is expected to populate Title, Description,
// Canonical and the pre-resolved Vod.URL before returning this model.
type ShowPage struct {
	// SiteName is the site.name used as the <title> suffix (v11 title block).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (`{vod.name} 角色 - {site.name}`).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Vod is the parent vod whose role list is shown (v11 `vod` from
	// VodPublicService::webVodPage).
	Vod Vod `json:"vod"`
	// Total is the role count (v11 `total` from RolePublicService::listForVod).
	Total int `json:"total,omitempty"`
	// Roles is the role list (v11 `roles`), ordered `sort DESC, id DESC`, up to
	// 999 entries.
	Roles []Role `json:"roles,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Vod is the parent vod referenced by the role page. Only the fields the v11
// vod/role.twig reads are carried: id (for the fallback link), name (heading
// and title) and the pre-resolved detail URL.
type Vod struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// URL is the pre-resolved vod detail link (v11 url_vod, factory default
	// `/vod/{id}.html`); when empty Href falls back to that default.
	URL string `json:"url,omitempty"`
}

// Role is one entry in the vod role list. Only the fields v11's vod/role.twig
// reads are carried: id, name, pic and the optional actor_name caption.
type Role struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Pic is the role poster image URL (v11 `role.pic|img_url`); the <img> is
	// rendered only when non-empty.
	Pic string `json:"pic,omitempty"`
	// ActorName is the 扮演者 caption (v11 `role.actor_name`), rendered as
	// "饰 {actor_name}" when non-empty.
	ActorName string `json:"actor_name,omitempty"`
}

// TitleOr returns the resolved document title, falling back to the v11 title
// block `{vod.name} 角色 - {site.name}`, then `角色 - {site.name}`, then the
// bare "角色" heading.
func (p ShowPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Vod.Name
	switch {
	case name != "" && p.SiteName != "":
		return name + " 角色 - " + p.SiteName
	case name != "":
		return name + " 角色"
	case p.SiteName != "":
		return "角色 - " + p.SiteName
	default:
		return "角色"
	}
}

// LangOr returns Lang, falling back to DefaultLang.
func (p ShowPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// Href returns the vod detail link target: the pre-resolved URL when set, else
// the factory default url_rule.vod (/vod/{id}.html), else "#" (a defensive
// no-op for a degenerate model with no vod id).
func (v Vod) Href() string {
	if v.URL != "" {
		return v.URL
	}
	if v.ID <= 0 {
		return "#"
	}
	return "/vod/" + strconv.FormatInt(v.ID, 10) + ".html"
}

// URL returns the role detail link target: the fixed native route `/role/{id}`
// (v11 vod/role.twig hard-codes it; the role page has no url_rule dependency
// in this template).
func (r Role) URL() string {
	return "/role/" + strconv.FormatInt(r.ID, 10)
}

// Render executes the default theme vod role template into w.
func Render(w io.Writer, p ShowPage) error {
	return showTmpl.Execute(w, p)
}
