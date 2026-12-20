// Package roledetail renders the default theme role detail page (角色详情,
// GET /role/{id} and GET /:lang/role/{id}, v11 Role::show,
// theme/default/html/role/detail.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed role-detail
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/role/detail.twig): the first screen —
// the document title ({role.name} - {vod.name} - {site.name}), the SEO meta
// description (role.content striptags + substring 150), the canonical +
// hreflang alternates, the 所属影片 hero card (poster, name, score, year/area/
// type meta), the role box (角色名, 扮演者 with actor link, 剧照 still, 角色
// 介绍), the 角色表 related-role list, the 近期作品 actor-vod list and the four
// hidden hit-counter markers (issue #827, .mac_hits with data-mid="9") — is
// fully server-rendered and readable without JavaScript.
//
// Deliberate, documented divergences from v11:
//
//  1. Progressive-enhancement widgets are absent: the `ads` include (slot all),
//     the JS lazy-load (`data-original`/`lazyload` become plain
//     `<img loading="lazy">`) and the sidebar rank JS fetch (`<script
//     src="sidebar-rank.js">`) are separate slices / JavaScript-driven and are
//     intentionally not reproduced so the first screen stays readable without
//     JavaScript. The right-column sidebar is server-rendered only when rank
//     items are supplied (rank_list is always empty in v11's role detail
//     wiring).
//
//  2. Rich-text escaping: v11 renders `role.content|content_img_url|raw` as
//     trusted HTML. This slice renders it as escaped plain text (like
//     vod_detail/art_detail do for content/blurb), so a hostile or malformed
//     intro cannot inject markup. The meta description still follows v11's
//     `striptags|substring(150)` derivation from the raw content.
//
//  3. URL generation is owned by the D05 url_rule service in the server module
//     (server/service/ssr/urlrule), which this standalone ssr module cannot
//     import. Links arrive pre-resolved in the model (url_vod/url_play/url_actor/
//     url_role); when absent this slice applies the v11 factory-default
//     url_rule templates (/vod/{id}.html, /play/{id}/1/1.html, /actor/{id}.html,
//     /role/{id}.html). The vod links default to url_vod because the theme
//     `playlink.btn` setting defaults to false (v11
//     `theme('playlink').btn|default(false) ? url_play : url_vod`).
//
// v11's Role controller populates only role (RolePublicService::webDetail),
// the optional vod (VodPublicService::cardForRole) and related_roles
// (RolePublicService::latestForVod); it never sets actor, actor_vods or
// rank_list, so those blocks render nothing in the current v11 behaviour. They
// are modelled here as optional fields so the integrator can wire them later,
// and are recorded as 未接线 (unwired) below.
package roledetail

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

// inc adds one so the 0-based range index becomes the v11 1-based loop.index.
func inc(i int) int { return i + 1 }

var detailTmpl = template.Must(template.New("detail.html").Funcs(template.FuncMap{
	"inc": inc,
}).ParseFS(detailFS, "detail.html"))

const (
	// Factory-default url_rule templates (v11
	// ConfigService::factoryDefaults('url_rule')): used only as the fallback
	// when the internal page API has not pre-resolved a URL.
	vodURLFmt   = "/vod/%d.html"
	playURLFmt  = "/play/%d/1/1.html"
	actorURLFmt = "/actor/%d.html"
	roleURLFmt  = "/role/%d.html"

	// noRoleIntro is the v11 role/detail.twig empty-intro placeholder
	// (ui_44f84de019 暂无角色介绍).
	noRoleIntro = "暂无角色介绍"
	// noData is the v11 string_type_no_data placeholder (暂无).
	noData = "暂无"
	// sidebarTitle is the v11 sidebar_rank.twig default heading
	// (ui_cf666b9dac 影视热播榜).
	sidebarTitle = "影视热播榜"
	// sidebarTitleLang is the v11 sidebar_rank.twig default heading i18n key.
	sidebarTitleLang = "ui_cf666b9dac"
)

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Page is the typed model for the default theme role detail first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page); the detail data lives in Role, Vod,
// RelatedRoles and the optional Actor/ActorVods/RankList. The internal page API
// populates Title (v11 title block), Description (v11 role.content striptags +
// substring 150, or seo override), Keywords, Canonical (url_rule.role),
// Alternates and the pre-resolved URLs before returning this model.
type Page struct {
	// SiteName is the site.name used as the <title> suffix (v11 title block).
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
	// the role has no vod or the vod is not visible (v11 `vod is defined`).
	Vod *Vod `json:"vod,omitempty"`

	// RelatedRoles is the 角色表 list (v11 RolePublicService::latestForVod).
	RelatedRoles []RelatedRole `json:"related_roles,omitempty"`

	// Actor is the actor entity for the 扮演者 card (v11 `actor is defined`).
	// Unwired in v11 (the Role controller never sets it); modelled for future
	// wiring.
	Actor *Actor `json:"actor,omitempty"`

	// ActorVods is the 近期作品 list (v11 `actor_vods is defined`). Unwired in
	// v11; modelled for future wiring.
	ActorVods []ActorVod `json:"actor_vods,omitempty"`

	// RankList is the sidebar 影视热播榜 items (v11 rank_list, always empty in
	// v11's role detail wiring). When non-empty the sidebar renders server-side.
	RankList []RankItem `json:"rank_list,omitempty"`

	// Error is the server-rendered error state. When non-empty the page renders
	// a friendly error notice instead of the detail content.
	Error string `json:"error,omitempty"`
}

// DocumentTitle resolves the document <title>: an explicit Title wins;
// otherwise "{role.name} - {vod.name} - {site.name}" (v11 title block, where
// vod.name is empty when the role has no visible vod).
func (p Page) DocumentTitle() string {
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
func (p Page) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return truncateRunes(stripTags(p.Role.Content), 150)
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// SidebarTitle returns the v11 sidebar_rank.twig default heading (影视热播榜).
func (Page) SidebarTitle() string { return sidebarTitle }

// SidebarTitleLang returns the v11 sidebar_rank.twig heading i18n key.
func (Page) SidebarTitleLang() string { return sidebarTitleLang }

// Role is the role entity rendered on the detail page. It re-declares the
// render-half of the server-side RolePublicService::webDetail shape.
type Role struct {
	ID int64 `json:"id"`
	// VodID is the owning vod id (v11 role.vod_id); drives the vod hero block
	// and the url_play/url_vod link fallback.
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

// StillVars is the JSON value of the v11 `data-lang-vars` attribute on the
// 剧照 link ({name: role.name}|json_encode); html/template escapes it in the
// attribute context.
func (r Role) StillVars() string {
	b, _ := json.Marshal(map[string]string{"name": r.Name})
	return string(b)
}

// PlayedByVars is the JSON value of the v11 `data-lang-vars` attribute on the
// 扮演者 card ({actor: role.actor_name, name: role.name}|json_encode).
func (r Role) PlayedByVars() string {
	b, _ := json.Marshal(map[string]string{"actor": r.ActorName, "name": r.Name})
	return string(b)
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
	// URL is the pre-resolved vod link (url_play or url_vod, decided by the
	// theme playlink setting server-side); empty falls back to /vod/{id}.html.
	URL string `json:"url,omitempty"`
}

// Href returns the vod link target: the pre-resolved URL, else the
// factory-default url_rule.vod /vod/{id}.html, else "#" (v11
// `theme('playlink').btn|default(false) ? url_play : url_vod`, default
// url_vod).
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
// v11's list item carries no content field, so Content is always empty there
// and the intro line renders 暂无; the field is kept for future wiring.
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
// string_type_no_data). v11's role list item never includes content, so this is
// 暂无 in practice.
func (r RelatedRole) ContentText() string {
	if strings.TrimSpace(r.Content) == "" {
		return noData
	}
	return truncateRunes(stripTags(r.Content), 50)
}

// Actor is the actor entity for the 扮演者 card (unwired in v11). Pic is the
// actor photo (already resolved by img_url).
type Actor struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Pic  string `json:"pic,omitempty"`
}

// ActorVod is one 近期作品 entry (unwired in v11). URL is the pre-resolved
// play/vod link; empty falls back to /vod/{id}.html.
type ActorVod struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Year int    `json:"year,omitempty"`
	// Actor is the 主演 list text (v11 v.actor); rendered as escaped plain text.
	Actor string `json:"actor,omitempty"`
	URL   string `json:"url,omitempty"`
}

// Href returns the actor-vod link target: the pre-resolved URL, else the
// factory-default url_rule.vod /vod/{id}.html, else "#".
func (v ActorVod) Href() string {
	if v.URL != "" {
		return v.URL
	}
	if v.ID > 0 {
		return fmt.Sprintf(vodURLFmt, v.ID)
	}
	return "#"
}

// RankItem is one sidebar 影视热播榜 entry (v11 rank_list item, always empty in
// v11's role detail wiring). It re-declares the display fields the
// sidebar_rank.twig widget renders server-side.
type RankItem struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Pic      string  `json:"pic,omitempty"`
	Score    float64 `json:"score,omitempty"`
	Year     string  `json:"year,omitempty"`
	Area     string  `json:"area,omitempty"`
	TypeName string  `json:"type_name,omitempty"`
	Remarks  string  `json:"remarks,omitempty"`
	IsEnd    bool    `json:"is_end,omitempty"`
	Hits     int64   `json:"hits,omitempty"`
	URL      string  `json:"url,omitempty"`
}

// Href returns the rank item link: the pre-resolved URL, else the
// factory-default url_rule.vod /vod/{id}.html, else "#".
func (r RankItem) Href() string {
	if r.URL != "" {
		return r.URL
	}
	if r.ID > 0 {
		return fmt.Sprintf(vodURLFmt, r.ID)
	}
	return "#"
}

// ScoreText renders the rating suffix: "8.5分" when Score is set, otherwise the
// empty string (v11 sidebar_rank `score|default(0)`).
func (r RankItem) ScoreText() string {
	if r.Score <= 0 {
		return ""
	}
	return strconv.FormatFloat(r.Score, 'f', -1, 64) + "分"
}

// YearText renders the year, falling back to 暂无 when empty (v11 year
// default).
func (r RankItem) YearText() string {
	if r.Year == "" {
		return noData
	}
	return r.Year
}

// AreaText renders the area, falling back to 暂无 when empty (v11 area
// default).
func (r RankItem) AreaText() string {
	if r.Area == "" {
		return noData
	}
	return r.Area
}

// TypeText renders the type name, falling back to 暂无 when empty (v11
// type_name default).
func (r RankItem) TypeText() string {
	if r.TypeName == "" {
		return noData
	}
	return r.TypeName
}

// StatusText mirrors v11 `remarks|default(已完结)` for the status line.
func (r RankItem) StatusText() string {
	if r.Remarks != "" {
		return r.Remarks
	}
	if r.IsEnd {
		return "已完结"
	}
	return "连载中"
}

// Render executes the default theme role detail template into w.
func Render(w io.Writer, p Page) error {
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
