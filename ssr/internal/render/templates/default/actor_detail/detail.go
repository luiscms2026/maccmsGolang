// Package actordetail renders the default theme actor detail page (演员详情,
// GET /actor/{id} and GET /:lang/actor/{id}, v11 Actor::show,
// theme/default/html/actor/detail.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed actor-detail
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly (via templates/default/actor) — that wiring is pending
// integration (待联调). It does not touch any public template, registry, route,
// menu or shared model.
//
// Faithful to v11 (theme/default/html/actor/detail.twig): the first screen —
// the document title ({actor.name} - {site.name}), the SEO meta description
// (actor.content striptags + substring 150), the canonical + hreflang
// alternates, the actor hero card (portrait, name, up count, meta line, short
// bio), the 个人资料/相关作品/参演角色 tabs (个人介绍 fields + full bio, the
// 代表作品 text + related-vod card list, the role list) and the four hidden
// hit-counter markers (issue #827, .mac_hits with data-mid="8") — is fully
// server-rendered and readable without JavaScript.
//
// Deliberate, documented divergences from v11:
//
//  1. Progressive-enhancement widgets are absent: the `ads` include (slot all),
//     the JS lazy-load (`data-original`/`lazyload` become plain
//     `<img loading="lazy">`), the mobile back button (MAC.GoBack), the digg
//     like action (href="javascript:;") and the tab radio inputs' JS toggling
//     are JavaScript-driven and are intentionally not reproduced so the first
//     screen stays readable without JavaScript. The digg up-count and the four
//     hit-counter markers are still rendered as static, data-attribute spans.
//
//  2. Rich-text escaping: v11 renders `actor.content|content_img_url|raw` as
//     trusted HTML. This slice renders it as stripped plain text (like the
//     v11 meta/desc `striptags` branches), so a hostile or malformed intro
//     cannot inject markup and no external image is loaded. The meta
//     description still follows v11's `striptags|substring(150)` derivation.
//
//  3. URL generation is owned by the D05 url_rule service in the server module
//     (server/service/ssr/urlrule), which this standalone ssr module cannot
//     import. Links arrive pre-resolved in the model (url_actor/url_vod/
//     url_role); when absent this slice applies the v11 factory-default
//     url_rule templates (/actor/{id}.html, /vod/{id}.html, /role/{id}.html).
package actordetail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(i18n.New("detail.html", "default").ParseFS(detailFS, "detail.html"))

const (
	// Factory-default url_rule templates (v11
	// ConfigService::factoryDefaults('url_rule')): used only as the fallback
	// when the internal page API has not pre-resolved a URL.
	vodURLFmt  = "/vod/%d.html"
	roleURLFmt = "/role/%d.html"

	// noBio is the v11 actor/detail.twig empty-intro placeholder
	// (no_string_vod_jj 暂无简介).
	noBio = "暂无简介"
	// noWorks is the v11 actor/detail.twig empty related-work placeholder
	// (ui_e1e3d5fcea 暂无相关作品).
	noWorks = "暂无相关作品"
	// noRoles is the v11 actor/detail.twig empty role placeholder
	// (ui_07b7ea0c44 暂无参演角色).
	noRoles = "暂无参演角色"
	// unfilled is the v11 `unfilled` placeholder (未填写).
	unfilled = "未填写"
)

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Page is the typed model for the default theme actor detail first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Canonical/Robots/Lang mirror the shared page.Model
// shell (internal/page); the detail data lives in Actor, RelatedVods and Roles.
// The internal page API populates Title (v11 title block), Description (v11
// actor.content striptags + substring 150), Canonical (url_rule.actor),
// Alternates and the pre-resolved URLs before returning this model.
type Page struct {
	BodyHTML template.HTML `json:"-"`
	Social   template.HTML `json:"-"`
	// SiteName is the site.name used as the <title> suffix (v11 title block).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; empty derives from
	// "{actor.name} - {site.name}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description; empty derives from actor.content
	// striptags + substring 150 (v11 meta block).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Actor is the actor entity rendered on the detail page.
	Actor Actor `json:"actor"`

	// RelatedVods is the 相关作品 vod card list (v11 vodPublicService
	// listForActor, rendered as widget/vod_box mid=1).
	RelatedVods []RelatedVod `json:"related_vods,omitempty"`

	// Roles is the 参演角色 list (v11 rolePublicService listForActor, rendered
	// as widget/ranklist rows).
	Roles []Role `json:"roles,omitempty"`

	// Error is the server-rendered error state. When non-empty the page renders
	// a friendly error notice instead of the detail content.
	Error string `json:"error,omitempty"`
}

// DocumentTitle resolves the document <title>: an explicit Title wins;
// otherwise "{actor.name} - {site.name}" (v11 title block), then the bare actor
// name, then "演员".
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.Actor.Name != "" {
		if p.SiteName != "" {
			return p.Actor.Name + " - " + p.SiteName
		}
		return p.Actor.Name
	}
	return i18n.T("default", "ui_696204cd45", p.Lang, "演员")
}

// MetaDescription resolves the SEO meta description: the pre-resolved
// Description when set, else actor.content stripped of tags and truncated to 150
// runes (v11 `actor.content|striptags|substring(150)`).
func (p Page) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return truncateRunes(stripTags(p.Actor.Content), 150)
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// NoWorks returns the v11 empty related-work placeholder (暂无相关作品).
func (p Page) NoWorks() string { return i18n.T("default", noWorks, p.Lang) }

// NoRoles returns the v11 empty role placeholder (暂无参演角色).
func (p Page) NoRoles() string { return i18n.T("default", noRoles, p.Lang) }

// Actor is the actor entity rendered on the detail page. It re-declares the
// display half of the shared page.ActorCard projection.
type Actor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// URL is the pre-resolved url_actor(id); used as the hero card's canonical
	// self-link fallback and for the og:url/JSON-LD source (see Page).
	URL string `json:"url,omitempty"`
	// Pic is the portrait image URL (already resolved by img_url).
	Pic string `json:"pic,omitempty"`
	// Content is the 个人介绍 rich text; rendered as stripped plain text (v11
	// `content_img_url|raw` rendered as raw HTML — see package divergence 2).
	Content string `json:"content,omitempty"`

	Sex       string `json:"sex,omitempty"`
	Area      string `json:"area,omitempty"`
	Birthday  string `json:"birthday,omitempty"`
	BirthArea string `json:"birth_area,omitempty"`
	Height    string `json:"height,omitempty"`
	Weight    string `json:"weight,omitempty"`
	Blood     string `json:"blood,omitempty"`
	Starsign  string `json:"starsign,omitempty"`
	School    string `json:"school,omitempty"`
	Alias     string `json:"alias,omitempty"`
	// Works is the 代表作品 text (v11 actor.works).
	Works string `json:"works,omitempty"`
	// Up is the like count (v11 actor.up).
	Up int64 `json:"up,omitempty"`
}

// MetaLine builds the hero card meta line (v11 meta_parts): sex and area render
// bare, the rest render with their label, joined by " / ".
func (a Actor) MetaLine() string { return a.MetaIn("") }
func (a Actor) MetaIn(lang string) string {
	var parts []string
	if a.Sex != "" {
		parts = append(parts, a.Sex)
	}
	if a.Area != "" {
		parts = append(parts, a.Area)
	}
	for _, m := range [][3]string{
		{"生日：", a.Birthday, "sr"},
		{"出生地：", a.BirthArea, "csd"},
		{"身高：", a.Height, "sg"},
		{"体重：", a.Weight, "tz"},
		{"血型：", a.Blood, "xx"},
		{"星座：", a.Starsign, "xz"},
		{"毕业院校：", a.School, "byyx"},
	} {
		if m[1] != "" {
			parts = append(parts, i18n.T("default", "string_actor_"+m[2], lang, m[0])+m[1])
		}
	}
	return strings.Join(parts, " / ")
}

// ShortBio returns the hero card short intro (v11
// `actor.content|striptags|substring(100)`), falling back to 暂无简介.
func (a Actor) ShortBio() string { return a.BioIn("") }
func (a Actor) BioIn(lang string) string {
	s := truncateRunes(strings.TrimSpace(stripTags(a.Content)), 100)
	if s == "" {
		return i18n.T("default", "no_string_vod_jj", lang, noBio)
	}
	return s
}

// ContentText returns the full 个人介绍 body as stripped plain text (v11
// `actor.content|content_img_url|raw` rendered as raw HTML — see divergence 2).
func (a Actor) ContentText() string {
	return strings.TrimSpace(stripTags(a.Content))
}

// RelatedVod is one 相关作品 card (v11 vodPublicService listForActor item,
// rendered as widget/vod_box mid=1). The Thumb is the resolved poster URL
// (v11 `pic_thumb|default(pic)`).
type RelatedVod struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
	// Thumb is the poster image URL (v11 pic_thumb ?: pic).
	Thumb string `json:"thumb,omitempty"`
	// Remarks is the poster status badge text (v11 pic_text).
	Remarks string `json:"remarks,omitempty"`
	// Sub is the card subtitle (v11 sub).
	Sub string `json:"sub,omitempty"`
}

// Href returns the related-vod link target: the pre-resolved URL, else the
// factory-default url_rule.vod /vod/{id}.html, else "#".
func (v RelatedVod) Href() string {
	if v.URL != "" {
		return v.URL
	}
	if v.ID > 0 {
		return fmt.Sprintf(vodURLFmt, v.ID)
	}
	return "#"
}

// Role is one 参演角色 row (v11 rolePublicService listForActor item, rendered
// as widget/ranklist rows). It re-declares the display fields the row needs.
type Role struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
	// Pic is the role photo URL (already resolved by img_url).
	Pic string `json:"pic,omitempty"`
	// VodName is the owning vod name (v11 r.vod_name, 片名).
	VodName string `json:"vod_name,omitempty"`
	// Remarks is the role summary; empty falls back to Content (striptags).
	Remarks string `json:"remarks,omitempty"`
	// Content is the role intro rich text; used only as the blurb fallback.
	Content string `json:"content,omitempty"`
}

// Href returns the role link target: the pre-resolved URL, else the
// factory-default url_rule.role /role/{id}.html, else "#".
func (r Role) Href() string {
	if r.URL != "" {
		return r.URL
	}
	if r.ID > 0 {
		return fmt.Sprintf(roleURLFmt, r.ID)
	}
	return "#"
}

// TitleOr returns the row link title (v11 `r.vod_name ?: r.name`).
func (r Role) TitleOr() string {
	if r.VodName != "" {
		return r.VodName
	}
	return r.Name
}

// VodNameOr returns the 片名 value, falling back to 未填写 (v11 `r.vod_name ?:
// 未填写`).
func (r Role) VodNameOr() string {
	if r.VodName != "" {
		return r.VodName
	}
	return unfilled
}

// Blurb returns the 简介 value (v11 `r.remarks ?: r.content|striptags|trim|
// substring(220)`), falling back to 未填写 when both are empty.
func (r Role) Blurb() string { return r.BlurbIn("") }
func (r Role) BlurbIn(lang string) string {
	if strings.TrimSpace(r.Remarks) != "" {
		return r.Remarks
	}
	s := truncateRunes(strings.TrimSpace(stripTags(r.Content)), 220)
	if s == "" {
		return i18n.T("default", "unfilled", lang, unfilled)
	}
	return s
}

// Render executes the default theme actor detail template into w.
func Render(w io.Writer, p Page) error {
	return detailTmpl.Execute(w, p)
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter, used only to derive the meta description, the short bio and
// the role blurb from rich text.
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
