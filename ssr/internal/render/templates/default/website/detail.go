package websiteindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// DetailPage is the typed model for the default theme 网址导航详情页 first
// screen (GET /website/{id}, v11 Website::show, theme/default/html/website/
// detail.twig). Every field that reaches the browser is escaped contextually
// by html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang mirror the shared
// page.Model shell; the detail data lives in Website. The internal page API is
// expected to populate Title ({name} - {site.name}), Description
// (remarks ?: name), Keywords (tags joined by ",") and the pre-resolved
// Canonical before returning this model.
//
// Faithful to v11: the first screen — the document title/description/keywords,
// the canonical + hreflang alternates, the breadcrumb, the hero (logo, name,
// the meta line area/lang/score/remarks, the 浏览 hits line, the 访问网站
// jump_url button), the 标签 tag wall, the 站点介绍 content and the 网站快照
// screenshot strip plus the four hidden hit-counter markers (data-mid="11") —
// is fully server-rendered and readable without JavaScript.
//
// Deliberate, documented divergences from v11:
//
//  1. The rating widget (rating.twig), the 我要收藏/分享 JS tools, the comment
//     section and the visit-tracking fetch are JavaScript-driven and are
//     intentionally absent here. The 访问网站 button is rendered as a plain
//     <a target="_blank" rel="noopener nofollow"> (no JS visit counter).
//
//  2. The 站点介绍 content is rendered as escaped plain text, not the v11
//     `content|content_img_url|raw` raw-HTML output (matches the default
//     art_detail/vod_detail convention of keeping the first screen free of
//     admin-authored raw HTML).
//
//  3. The 标签 wall renders tags as escaped plain text, not v11's
//     `url_search({wd: t})` links: the search url_rule is a server-side concern
//     (D05 url_rule) that this standalone ssr module cannot import. The
//     integrator may add a per-tag search URL field when the page API supplies
//     it (recorded as 未接线).
type DetailPage struct {
	// SiteName is site.name, the document <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11 `{website.name} - {site.name}`).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11
	// `website.remarks|default(website.name)`).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 `website.tags|join(',')`).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Website is the website entity rendered on the detail page.
	Website WebsiteDetail `json:"website"`

	// Error is the server-rendered error state. When non-empty the page renders
	// a friendly error notice instead of the detail content.
	Error string `json:"error,omitempty"`
}

// WebsiteDetail is the website entity rendered on the detail page. It
// re-declares the render-half of WebsitePublicService::buildDetail plus the
// public-read enrichments the page needs.
type WebsiteDetail struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Logo is the logo image URL (v11 website.logo|img_url).
	Logo string `json:"logo,omitempty"`
	// Area is the region (v11 website.area).
	Area string `json:"area,omitempty"`
	// Lang is the website's own language (v11 website.lang).
	Lang string `json:"lang,omitempty"`
	// Score is the rating (v11 website.score); > 0 renders the 评分 meta.
	Score float64 `json:"score,omitempty"`
	// Remarks is the status remark (v11 website.remarks); also the meta
	// description fallback.
	Remarks string `json:"remarks,omitempty"`
	// Hits is the view count (v11 website.hits).
	Hits int64 `json:"hits,omitempty"`
	// JumpURL is the outbound site address (v11 website.jump_url); rendered as
	// the 访问网站 button when non-empty.
	JumpURL string `json:"jump_url,omitempty"`
	// Tags is the tag list (v11 website.tags).
	Tags []string `json:"tags,omitempty"`
	// Content is the 站点介绍 rich text; rendered as escaped plain text.
	Content string `json:"content,omitempty"`
	// PicScreenshot is the 网站快照 image list (v11 website.pic_screenshot).
	PicScreenshot []string `json:"pic_screenshot,omitempty"`
}

// DocumentTitle returns the document <title>: the pre-resolved Title when set,
// else "{Name} - {SiteName}" (v11 title block), else the bare name.
func (p DetailPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.Website.Name != "" {
		if p.SiteName != "" {
			return p.Website.Name + " - " + p.SiteName
		}
		return p.Website.Name
	}
	return p.SiteName
}

// MetaDescription returns the SEO meta description: the pre-resolved
// Description when set, else remarks ?: name (v11
// `website.remarks|default(website.name)`).
func (p DetailPage) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	if p.Website.Remarks != "" {
		return p.Website.Remarks
	}
	return p.Website.Name
}

// MetaKeywords returns the SEO meta keywords: the pre-resolved Keywords when
// set, else the tags joined by "," (v11 `website.tags|join(',')`).
func (p DetailPage) MetaKeywords() string {
	if p.Keywords != "" {
		return p.Keywords
	}
	return strings.Join(p.Website.Tags, ",")
}

// LangOr returns Lang, falling back to DefaultLang.
func (p DetailPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// HasError reports whether the page must render the error state.
func (p DetailPage) HasError() bool { return p.Error != "" }

// HasTags reports whether the 标签 wall renders (v11 `website.tags|length > 0`).
func (w WebsiteDetail) HasTags() bool { return len(w.Tags) > 0 }

// HasContent reports whether the 站点介绍 block renders (v11 `website.content`).
func (w WebsiteDetail) HasContent() bool { return strings.TrimSpace(w.Content) != "" }

// HasScreenshots reports whether the 网站快照 block renders.
func (w WebsiteDetail) HasScreenshots() bool { return len(w.PicScreenshot) > 0 }

// HasJumpURL reports whether the 访问网站 button renders (v11 `website.jump_url`).
func (w WebsiteDetail) HasJumpURL() bool { return w.JumpURL != "" }

// MetaLine builds the hero meta line (v11 meta_parts): area, lang, 评分 score
// and remarks, joined by " / ".
func (w WebsiteDetail) MetaLine() string {
	var parts []string
	if w.Area != "" {
		parts = append(parts, w.Area)
	}
	if w.Lang != "" {
		parts = append(parts, w.Lang)
	}
	if w.Score > 0 {
		parts = append(parts, "评分 "+strconv.FormatFloat(w.Score, 'f', -1, 64))
	}
	if w.Remarks != "" {
		parts = append(parts, w.Remarks)
	}
	return strings.Join(parts, " / ")
}

// RenderDetail executes the default theme website detail template into w.
func RenderDetail(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}
