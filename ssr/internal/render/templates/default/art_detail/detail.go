// Package artdetail renders the default theme's 文章详情 (article/novel detail)
// page as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/art/detail.twig + SocialMeta): the first
// screen — document title, SEO description/keywords, the cover hero (type name,
// chapter badge, serial status, title/subtitle, author, hits, date, tags), the
// 开始阅读 CTA, the 简介 blurb, the 最近更新 link and the server-rendered 目录
// (table of contents) with chapter links plus 上一篇/下一篇 siblings — is fully
// server-rendered. The theme's interactive behaviour (rating mount, 收藏/分享/
// 赞 tools, comment section, 猜你喜欢 sidebar with 换一换 refresh, the TOC
// expand/collapse toggle and the marquee) is progressive enhancement driven by
// JavaScript and is intentionally absent here so the first screen stays readable
// and navigable without JavaScript.
//
// Two deliberate, documented divergences from v11:
//
//  1. JSON-LD structured data (SocialMeta's schema.org Article) is intentionally
//     omitted: D05 domain note H.3 marks whether structured data must land this
//     round as a pending author decision. The Open Graph / Twitter Card meta
//     tags are still rendered (og:type=article).
//
//  2. URL generation is owned by the D05 url_rule service in the server module
//     (server/service/ssr/urlrule), which this standalone ssr module cannot
//     import. The detail page's own canonical and the 上一篇/下一篇 siblings
//     arrive pre-resolved (url_art = url_rule.art, factory default
//     /art/{id}.html); the render slice only applies v11's own fallback chain
//     when they are absent. The chapter/read links are the fixed native read
//     route /art/{id}/{page} (v11 Art::page — no url_rule template exists for
//     "detail + page suffix", per the Art controller doc), so they are built
//     from the art id exactly like v11's `'/art/' ~ art.id ~ '/' ~ page`.
//
// The model reuses the server-side article model (server/service/catalog/art:
// Art, Detail, PageBody) and the member-access flag (D08). Because the SSR
// module and the server module are separate Go modules, this package
// re-declares the render-half of that model instead of importing it; the
// integrator maps art.Detail (plus TypeName from D03 type.name, Tags from
// D03 classes+tags, AccessRestricted from D08 member access, UpdatedAt as a
// formatted string, and Prev/Next from the public sibling query) straight into
// DetailPage.
package artdetail

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(i18n.New("detail.html", "default").ParseFS(detailFS, "detail.html"))

// DetailPage is the typed model for the default theme art detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page); the detail-specific data lives in Art, and
// the optional siblings in Prev/Next. The internal page API is expected to
// populate Title (seo_ai.title, else art name + seos.artd_name suffix + " - " +
// site.name), Description, Keywords, Canonical and the pre-resolved sibling
// URLs before returning this model.
type DetailPage struct {
	// SiteName is the site.name used as the <title> fallback suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (seo_ai.title, else
	// art.name + "_" + seos.artd_name + " - " + site.name).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (seo_ai.description, else
	// seos.artd_des + "," + art.blurb|striptags|slice(0,150)).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (seo_ai.keywords, else
	// seos.artd_key + "," + art.tags|join(',')).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (url_rule.art, also og:url).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Art is the article entity rendered on the detail page.
	Art Art `json:"art"`

	// Prev is the previous sibling article (v11 art_prevnext.prev); nil when
	// there is no previous article.
	Prev *Sibling `json:"prev,omitempty"`
	// Next is the next sibling article (v11 art_prevnext.next); nil when there
	// is no next article.
	Next *Sibling `json:"next,omitempty"`

	// Password is the pending detail-password gate (v11 art/detail_pwd.twig).
	// When non-nil the page renders the password form (系统提示) instead of the
	// detail content; nil renders the normal detail page.
	Password *PasswordGate `json:"password,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// PasswordGate is the pending detail-password gate data (v11
// `password.url` / `password.text` from ArtPublicService::detailPassword).
type PasswordGate struct {
	// URL is the "获取密码" link (v11 password.url); empty hides the link.
	URL string `json:"url,omitempty"`
	// Text is the displayed password (v11 password.text); empty hides it.
	Text string `json:"text,omitempty"`
}

// TitleOr returns the resolved document title, falling back to the art name
// joined with the site name (v11 title block), then the site name alone.
func (p DetailPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	if p.Art.Name != "" {
		if p.SiteName != "" {
			return p.Art.Name + " - " + p.SiteName
		}
		return p.Art.Name
	}
	return p.SiteName
}

// MetaDescription returns the SEO meta description: the pre-resolved
// Description when set, else the art blurb stripped of tags and truncated to
// 150 runes (v11 `art.blurb|striptags|slice(0, 150)`).
func (p DetailPage) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return truncateRunes(stripTags(p.Art.Blurb), 150)
}

// GateTitle returns the pending-password gate document <title> (v11
// vod_pwd_gate title_notice 系统提示 - {art.name} - {site.name}).
func (p DetailPage) GateTitle() string {
	parts := []string{"系统提示"}
	if p.Art.Name != "" {
		parts = append(parts, p.Art.Name)
	}
	if p.SiteName != "" {
		parts = append(parts, p.SiteName)
	}
	return strings.Join(parts, " - ")
}

// Art is the article entity rendered on the detail page. It re-declares the
// render-half of the server-side art.Detail (server/service/catalog/art) plus
// the public-read enrichments the page needs: TypeName (D03 type.name), Tags
// (D03 classes + tags, already deduped/split by the internal page API),
// ChapterCount (page_count), AccessRestricted (D08) and UpdatedAt (formatted).
type Art struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Sub  string `json:"sub,omitempty"`
	Pic  string `json:"pic,omitempty"`
	// TypeName is the category display name (v11 type.name).
	TypeName string `json:"type_name,omitempty"`
	// ChapterCount is the page count (v11 art.page_count); when 0 the template
	// falls back to len(Pages).
	ChapterCount int `json:"chapter_count,omitempty"`
	// Remarks is the serial status text (v11 art.remarks); empty hides the
	// status badge. Ended is derived by the 完结 substring rule.
	Remarks string `json:"remarks,omitempty"`
	Author  string `json:"author,omitempty"`
	Hits    int64  `json:"hits,omitempty"`
	// UpdatedAt is the pre-formatted update time (v11 art.mtime/updated_at).
	UpdatedAt string `json:"updated_at,omitempty"`
	// Tags is the tag list rendered in the detail tag row (v11 content-detail-tags).
	Tags []string `json:"tags,omitempty"`
	// Blurb is the 简介 text, rendered as escaped plain text.
	Blurb string `json:"blurb,omitempty"`
	// AccessRestricted is v11 art.access_restricted: the blurb is replaced by
	// the password gate notice (本文需要密码访问，简介不可见。).
	AccessRestricted bool `json:"access_restricted,omitempty"`
	// Up is the 赞 count (v11 art.up). Carried for contract completeness; the
	// digg tool that displays it is a JS widget and is absent from this slice.
	Up int64 `json:"up,omitempty"`
	// Pages is the chapter list (v11 art.pages). Each entry carries its page
	// number and optional title; the fixed read link is built from Art.ID.
	Pages []Chapter `json:"pages,omitempty"`
}

// PageTotal returns the chapter count, falling back to len(Pages) (v11
// `art.page_count|default(art.pages|length)`).
func (a Art) PageTotal() int {
	if a.ChapterCount > 0 {
		return a.ChapterCount
	}
	return len(a.Pages)
}

// HasChapters reports whether the latest-chapter link must render (page_total > 0).
func (a Art) HasChapters() bool { return a.PageTotal() > 0 }

// HasTOC reports whether the 目录 renders (page_total > 1).
func (a Art) HasTOC() bool { return a.PageTotal() > 1 }

// ReadURL is the 开始阅读 link target: the fixed native read route
// /art/{id}/1 (v11 `'/art/' ~ art.id ~ '/1'`).
func (a Art) ReadURL() string {
	return "/art/" + strconv.FormatInt(a.ID, 10) + "/1"
}

// ChapterURL is the fixed native read route for the given 1-based page
// (v11 `'/art/' ~ art.id ~ '/' ~ p.page`).
func (a Art) ChapterURL(page int) string {
	return "/art/" + strconv.FormatInt(a.ID, 10) + "/" + strconv.Itoa(page)
}

// PasswordAction is the detail-password verify endpoint (v11 vod_pwd_gate
// `_action = '/api/arts/{id}/password'` for dimension=view). The browser POSTs
// the pwd field here; a no-JS <form> submits it with same-origin cookies.
func (a Art) PasswordAction() string {
	return "/api/arts/" + strconv.FormatInt(a.ID, 10) + "/password"
}

// LatestURL is the 最近更新 link target: the last chapter's read route.
func (a Art) LatestURL() string {
	return a.ChapterURL(a.PageTotal())
}

// LatestLabel returns the 最近更新 chapter title: the last page's title, else
// "第{page_total}章" (v11 `_last.title ?: '第' ~ _page_total ~ '章'`).
func (a Art) LatestLabel() string { return a.LatestIn("") }
func (a Art) LatestIn(lang string) string {
	if n := len(a.Pages); n > 0 {
		if a.Pages[n-1].Title != "" {
			return a.Pages[n-1].Title
		}
	}
	return i18n.Chapter("default", lang, "", a.PageTotal())
}

// AuthorOr returns the author, falling back to 佚名 (v11
// `art.author|trim ?: '佚名'`).
func (a Art) AuthorOr() string {
	if strings.TrimSpace(a.Author) != "" {
		return a.Author
	}
	return "佚名"
}

// Ended reports whether the serial status marks the article as finished
// (v11 `_remarks and '完结' in _remarks`).
func (a Art) Ended() bool {
	return a.Remarks != "" && strings.Contains(a.Remarks, "完结")
}

// Chapter is one entry of the article table of contents (v11 art.pages item).
type Chapter struct {
	Page  int    `json:"page"`
	Title string `json:"title,omitempty"`
}

// Label returns the chapter link text: the title when set, else "第{page}章"
// (v11 `p.title ?: '第' ~ p.page ~ '章'`).
func (c Chapter) Label() string {
	if c.Title != "" {
		return c.Title
	}
	return "第" + strconv.Itoa(c.Page) + "章"
}

// Sibling is one 上一篇/下一篇 entry (v11 art_prevnext.prev/next). URL is the
// pre-resolved url_art(prev.id); when empty Href falls back to the factory
// default /art/{id}.html.
type Sibling struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// Href returns the sibling link target: the pre-resolved URL when set, else the
// factory default url_rule.art (/art/{id}.html), else "#" (v11 url_art default
// fallback; a sibling always has an id so "#" is a defensive no-op).
func (s Sibling) Href() string {
	if s.URL != "" {
		return s.URL
	}
	if s.ID <= 0 {
		return "#"
	}
	return "/art/" + strconv.FormatInt(s.ID, 10) + ".html"
}

// Render executes the default theme art detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter, used only to derive the meta description from blurb.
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

// truncateRunes truncates s to at most n runes (v11 `slice(0, 150)`).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
