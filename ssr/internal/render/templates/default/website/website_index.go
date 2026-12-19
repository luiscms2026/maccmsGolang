// Package websiteindex renders the default theme 网址导航列表页 (`/website`)
// — the website (friendly-link/navigation) list — as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/website/index.twig, driven by
// app/web/controller/Website.php::index): the first screen — document shell,
// SEO metadata (title `_wn`, keywords `_wk`, description `_wd`, each resolved
// by the server from theme seos → maccms.seo.website → the "网址首页" fallback),
// canonical + hreflang alternates, the mobile nav bar, the 网址导航 breadcrumb,
// the PC table (最近更新/类型/标签/更新时间 columns) and the mobile card list,
// plus the server-side pager — is fully server-rendered and readable without
// JavaScript. The v11 base layout's scripts, stylesheets, the
// `javascript:MAC.GoBack()` mobile back button, the `mac_referer` telemetry
// span and the pager jump box are progressive enhancement driven by JavaScript
// and are intentionally absent (or reduced to a plain "/" home link) here so
// the first screen stays readable and navigable without JavaScript. The
// "Alpine.js" in the task brief is that progressive-enhancement framework; this
// component introduces no script dependency of any kind.
//
// Empty vs. error state: the empty state (no items / missing data) is rendered
// server-side as the v11 `no_list` placeholder ("暂无内容~~"). The error state
// (an upstream 4xx/5xx, or a 502 when the internal page API is unreachable) is
// NOT this component's concern — it is the SSR handler's reject/controlledError
// path (ssr/internal/ssr.Handler), which renders a generic error page with a
// trace id. This render slice deliberately does not simulate 404/502 pages.
//
// Model shape: field names mirror the v11 index() data contract (site / lang /
// page / items / pagination) and the WebsitePublicService::list() item shape
// (id/name/lang/area/updated_at); the internal page API maps them straight in.
package websiteindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// Defaults mirror the v11 factory configuration (zh-Hans first) and the v11
// website list-page strings.
const (
	// DefaultTitle is the v11 document title / keywords / description fallback:
	// theme_lang('title_website_home', '网址首页').
	DefaultTitle = "网址首页"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 website list empty placeholder (website/index
	// .twig `no_list` → "暂无内容~~").
	DefaultEmptyText = "暂无内容~~"
)

// Page is the typed model for the default theme 网址导航列表页 first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, the header brand link text (v11 site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11 `_wn`:
	// theme seos.website_name → maccms.seo.website.name → "网址首页").
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 `_wk`, same fallback chain).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 `_wd`, same fallback chain).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical: /website or
	// /{lang}/website, plus the sorted query string from the second page on).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang list for every enabled language (v11
	// page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Base is the list base path (v11 page_url prefix): "/website" when lang
	// equals the site default language, otherwise "/{lang}/website". Page URLs
	// are Base + "?page=N".
	Base string `json:"base,omitempty"`
	// Page is the current 1-based page number (v11 pagination.page).
	Page int `json:"page,omitempty"`
	// TotalPages is the total page count (v11 pagination.total_pages).
	TotalPages int `json:"total_pages,omitempty"`
	// Total is the total item count (v11 pagination.total).
	Total int64 `json:"total,omitempty"`
	// PerPage is the page size (v11 pagination.per_page).
	PerPage int `json:"per_page,omitempty"`

	// Items is the current page's website rows (v11 items — the
	// WebsitePublicService::list() list-item shape).
	Items []Website `json:"items,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 no_list text).
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item:
// {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Website is one website row in the index list. It carries the list-item fields
// the v11 website/index.twig actually renders (id/name/lang/area/updated_at);
// the wider WebsitePublicService list-item shape (sub/en/letter/color/pic/
// score/hits…) is not rendered on this page and is deliberately not modelled.
// Href, when set by the internal page API, overrides the factory-default
// url_website(id) address.
type Website struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Lang is the website's own language (v11 item.lang, rendered in the 类型
	// column and the mobile 语言 row).
	Lang string `json:"lang,omitempty"`
	// Area is the website's region (v11 item.area, rendered in the 标签 column
	// and the mobile 地区 row).
	Area string `json:"area,omitempty"`
	// UpdatedAt is the pre-formatted update date (v11
	// item.updated_at|date('Y-m-d')).
	UpdatedAt string `json:"updated_at,omitempty"`
	// Href is the API-resolved website detail link (url_website(id)). Empty
	// falls back to DefaultWebsiteURL(ID).
	Href string `json:"href,omitempty"`
}

// Render executes the default theme website index template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (v11 `_wn`).
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// KeywordsOr returns Keywords, falling back to DefaultTitle (v11 `_wk`).
func (p Page) KeywordsOr() string {
	if p.Keywords != "" {
		return p.Keywords
	}
	return DefaultTitle
}

// DescriptionOr returns Description, falling back to DefaultTitle (v11 `_wd`).
func (p Page) DescriptionOr() string {
	if p.Description != "" {
		return p.Description
	}
	return DefaultTitle
}

// DocumentTitle returns the <title> text (v11 `{% block title %}{{ _wn }}`
// — the website SEO title is used verbatim, without a " - site.name" suffix).
func (p Page) DocumentTitle() string { return p.TitleOr() }

// LangOr returns Lang, falling back to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// base returns the list base path, defaulting to "/website" (v11 page_url
// prefix when lang == site.default_lang).
func (p Page) base() string {
	if p.Base != "" {
		return p.Base
	}
	return "/website"
}

// CurrentPage returns the 1-based current page, defaulting to 1.
func (p Page) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// HasPager reports whether the pager must render (v11 `pagination.total_pages
// > 1`; a page with no pagination data renders no pager).
func (p Page) HasPager() bool { return p.TotalPages > 1 }

// PrevPage returns the previous page number, clamped to 1 (v11 `_page_prev`).
func (p Page) PrevPage() int {
	if p.CurrentPage() <= 1 {
		return 1
	}
	return p.CurrentPage() - 1
}

// NextPage returns the next page number, clamped to the last page (v11
// `_page_next`).
func (p Page) NextPage() int {
	if p.TotalPages <= 0 || p.CurrentPage() >= p.TotalPages {
		return p.TotalPages
	}
	return p.CurrentPage() + 1
}

// IsFirst reports whether the current page is the first page (v11 disables
// 首页/上一页 on page 1).
func (p Page) IsFirst() bool { return p.CurrentPage() <= 1 }

// IsLast reports whether the current page is the last page (v11 disables
// 下一页/尾页 on the last page).
func (p Page) IsLast() bool { return p.TotalPages <= 0 || p.CurrentPage() >= p.TotalPages }

// PageURL builds the no-JS page link for page n (v11 `page_url` with
// `__PAGE__` replaced): Base + "?page=N".
func (p Page) PageURL(n int) string {
	return p.base() + "?page=" + strconv.Itoa(n)
}

// URL returns the website detail link: the API-resolved Href, else the
// factory-default url_website(id) address /website/{id}.html, else "#".
func (w Website) URL() string {
	if w.Href != "" {
		return w.Href
	}
	if w.ID > 0 {
		return DefaultWebsiteURL(w.ID)
	}
	return "#"
}

// DefaultWebsiteURL returns the factory-default url_rule.website address:
// /website/{id}.html (ConfigService.php url_rule.website default). A custom
// url_rule must be supplied by the internal page API via Href.
func DefaultWebsiteURL(id int64) string {
	return "/website/" + strconv.FormatInt(id, 10) + ".html"
}
