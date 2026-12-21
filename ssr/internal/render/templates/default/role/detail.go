package role

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

const (
	// Factory-default url_rule templates (v11
	// ConfigService::factoryDefaults('url_rule')): used only as the fallback
	// when the internal page API has not pre-resolved a URL.
	actorURLFmt = "/actor/%d.html"
	vodURLFmt   = "/vod/%d.html"
	roleURLFmt  = "/role/%d.html"

	// noRoleIntro is the v11 role/detail.twig empty-intro placeholder
	// (ui_44f84de019 暂无角色介绍).
	noRoleIntro = "暂无角色介绍"
	// noData is the v11 string_type_no_data placeholder (暂无), used by the
	// related-role intro when the role list item carries no content.
	noData = "暂无"
)

// DetailPage is the typed model for the default theme role detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page); the detail data lives in Role, the optional
// Vod (所属影片) and RelatedRoles (角色表). The internal page API populates
// Title (v11 title block), Description (v11 role.content striptags + substring
// 150), Canonical (url_rule.role), Alternates and the pre-resolved URLs before
// returning this model.
//
// Faithful to v11 (theme/default/html/role/detail.twig): the first screen — the
// document title ({role.name} - {vod.name} - {site.name}), the SEO meta
// description, the canonical + hreflang alternates, the 所属影片 hero card
// (poster, name, score, year/area/type meta), the role box (角色名, 扮演者 with
// actor link, 剧照 still, 角色介绍), the 角色表 related-role list and the four
// hidden hit-counter markers (issue #827, .mac_hits with data-mid="9") — is
// fully server-rendered and readable without JavaScript.
//
// Deliberate, documented divergences from v11:
//
//  1. Progressive-enhancement widgets are absent: the `ads` include, the JS
//     lazy-load (`data-original`/`lazyload` become plain `<img loading="lazy">`)
//     and the sidebar rank JS fetch are JavaScript-driven and are intentionally
//     not reproduced. The sidebar (rank_list), the 扮演者 actor card (actor) and
//     the 近期作品 list (actor_vods) are never populated by v11's Role
//     controller, so they render nothing here either (modelled as 未接线).
//
//  2. Rich-text escaping: v11 renders `role.content|content_img_url|raw` as
//     trusted HTML. This slice renders it as escaped plain text (like
//     art_detail/vod_detail), so a hostile intro cannot inject markup. The meta
//     description still follows v11's `striptags|substring(150)` derivation.
type DetailPage struct {
	// SiteName is the site.name used as the <title> fallback suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; empty derives from
	// "{role.name} - {vod.name} - {site.name}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description; empty derives from role.content
	// striptags + substring 150 (v11 meta block).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (optional; the v11 detail.twig only
	// sets description).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Role is the role entity rendered on the detail page.
	Role Role `json:"role"`

	// Vod is the 所属影片 card (v11 VodPublicService::cardForRole). Nil when
	// the role has no visible vod (v11 `vod is defined`).
	Vod *Vod `json:"vod,omitempty"`

	// RelatedRoles is the 角色表 list (v11 RolePublicService::latestForVod).
	RelatedRoles []RelatedRole `json:"related_roles,omitempty"`

	// Error is the server-rendered error state. When non-empty the page renders
	// a friendly error notice instead of the detail content.
	Error string `json:"error,omitempty"`
}

// DocumentTitle resolves the document <title>: an explicit Title wins;
// otherwise "{role.name} - {vod.name} - {site.name}" (v11 title block, where
// vod.name is empty when the role has no visible vod).
func (p DetailPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	vodName := ""
	if p.Vod != nil {
		vodName = p.Vod.Name
	}
	return p.Role.Name + " - " + vodName + " - " + p.SiteName
}

// MetaDescription resolves the SEO meta description: the pre-resolved
// Description when set, else role.content stripped of tags and truncated to 150
// runes (v11 `role.content|striptags|substring(150)`).
func (p DetailPage) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return truncateRunes(stripTags(p.Role.Content), 150)
}

// HasError reports whether the page must render the error state.
func (p DetailPage) HasError() bool { return p.Error != "" }

// NoRoleIntro returns the v11 role/detail.twig empty-intro placeholder
// (暂无角色介绍).
func (DetailPage) NoRoleIntro() string { return noRoleIntro }

// Role is the role entity rendered on the detail page. It re-declares the
// render-half of the server-side RolePublicService::webDetail shape.
type Role struct {
	ID int64 `json:"id"`
	// VodID is the owning vod id (v11 role.vod_id); drives the vod hero block.
	VodID int64 `json:"vod_id,omitempty"`
	// ActorID is the actor id (v11 role.actor_id); > 0 renders the actor link.
	ActorID int64 `json:"actor_id,omitempty"`
	// ActorName is the 扮演者 name (v11 role.actor_name).
	ActorName string `json:"actor_name,omitempty"`
	Name      string `json:"name"`
	// Pic is the 剧照 still image URL (v11 role.pic, already resolved by
	// img_url by the internal page API).
	Pic string `json:"pic,omitempty"`
	// Content is the 角色介绍 rich text; rendered as escaped plain text (v11
	// `content_img_url|raw` rendered as raw HTML — see package divergence 2).
	Content string `json:"content,omitempty"`
	// ActorURL is the pre-resolved url_actor(actor_id); empty falls back to
	// /actor/{id}.html.
	ActorURL string `json:"actor_url,omitempty"`
}

// ActorHref returns the actor link target: the pre-resolved ActorURL, else the
// factory-default url_rule.actor /actor/{id}.html, else "#".
func (r Role) ActorHref() string {
	if r.ActorURL != "" {
		return r.ActorURL
	}
	if r.ActorID > 0 {
		return fmt.Sprintf(actorURLFmt, r.ActorID)
	}
	return "#"
}

// Vod is the 所属影片 card (v11 VodPublicService::cardForRole: a vod list item
// plus type_name). It carries the display fields the hero card needs.
type Vod struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Pic  string `json:"pic,omitempty"`
	// Score is the rating (v11 vod.score); > 0 renders the score line.
	Score float64 `json:"score,omitempty"`
	// Year is the release year (v11 vod.year); > 0 renders the 年份 meta.
	Year int    `json:"year,omitempty"`
	Area string `json:"area,omitempty"`
	// TypeName is the category display name (v11 vod.type_name).
	TypeName string `json:"type_name,omitempty"`
	// URL is the pre-resolved vod link (url_vod, decided by the theme playlink
	// setting server-side); empty falls back to /vod/{id}.html.
	URL string `json:"url,omitempty"`
}

// Href returns the vod link target: the pre-resolved URL, else the
// factory-default url_rule.vod /vod/{id}.html, else "#".
func (v Vod) Href() string {
	if v.URL != "" {
		return v.URL
	}
	if v.ID > 0 {
		return fmt.Sprintf(vodURLFmt, v.ID)
	}
	return "#"
}

// RelatedRole is one 角色表 entry (v11 RolePublicService::latestForVod item).
type RelatedRole struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ActorName string `json:"actor_name,omitempty"`
	Pic       string `json:"pic,omitempty"`
	Content   string `json:"content,omitempty"`
	// URL is the pre-resolved url_role(id); empty falls back to /role/{id}.html.
	URL string `json:"url,omitempty"`
}

// Href returns the related-role link target: the pre-resolved URL, else the
// factory-default url_rule.role /role/{id}.html, else "#".
func (r RelatedRole) Href() string {
	if r.URL != "" {
		return r.URL
	}
	if r.ID > 0 {
		return fmt.Sprintf(roleURLFmt, r.ID)
	}
	return "#"
}

// ContentText mirrors v11 `r.content|striptags|substring(50)` with the 暂无
// fallback: an empty content renders the 暂无 placeholder (v11
// string_type_no_data).
func (r RelatedRole) ContentText() string {
	if strings.TrimSpace(r.Content) == "" {
		return noData
	}
	return truncateRunes(stripTags(r.Content), 50)
}

// RenderDetail executes the default theme role detail template into w.
func RenderDetail(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter, used only to derive the meta description and the related
// role intro from rich text.
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// truncateRunes truncates s to at most n runes (v11 `substring(0, n)`).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
