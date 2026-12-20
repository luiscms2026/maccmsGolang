// Package mangashow renders the default theme 全站漫画筛选列表（`/manga/show`
// and `/:lang/manga/show`, v11 `ModuleShow::manga()`,
// theme/default/html/manga/show.twig which extends type/index.twig）as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed show page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/manga/show.twig + type/index.twig +
// widget/vod_box.twig + widget/type_paging.twig): the first screen — the
// document title (`漫画 [第N页] - site.name`, the 第N页 suffix only when
// page > 1), the canonical link (`/manga/show` or `/{lang}/manga/show` with
// hreflang alternates built from the enabled languages), the sort entry points
// (最新/人气/评分 as real <a> links so the first screen stays navigable without
// JavaScript), the 共有 N 部漫画 total, the item grid (vod_box cards for
// mid = 12) and the no-JS pager — is fully server-rendered. The manga channel
// show page has no SEO keywords/description meta in v11 (the virtual category
// row carries empty seo_key/seo_des), so those are emitted only when the server
// resolves them.
//
// The v11 filter drawer (category chips from `children`, 地区/年份/字母 rows,
// tag wall) and the paging-jump / lazy-poster scripts are progressive
// enhancement driven by JavaScript and are intentionally absent here: the first
// screen stays readable and navigable without any <script>.
//
// Error state: when Error is non-empty (e.g. the internal page API returned a
// dependency failure), the list and pager are suppressed in favour of a
// role=alert message — mirroring the v11 `mac-catalog-show__error` block.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href/src
// attributes (javascript: becomes #ZgotmplZ). The model re-declares the render
// half of the show page data (the server ModuleShow::manga view) instead of
// importing it because the SSR module and the server module are separate Go
// modules; the integrator maps site.name, page.canonical/alternates, items and
// pagination straight into Page.
package mangashow

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

// ChannelBase is the canonical base path for the manga show page (v11
// channel_base = "/manga/show"; the integrator prefixes "/:lang" for a
// non-default language and makes the canonical absolute).
const ChannelBase = "/manga/show"

// DefaultMangaTitle is the channel heading/title source when Title is empty
// (v11 theme_lang('title_manga', '漫画')).
const DefaultMangaTitle = "漫画"

//go:embed show.html
var showFS embed.FS

var showTmpl = template.Must(template.ParseFS(showFS, "show.html"))

// Alternate is one hreflang alternate link (v11 page.alternates, built by
// ModuleShow::render for each enabled language: href is the default-language
// path /manga/show or the language-prefixed /{lang}/manga/show).
type Alternate struct {
	// Lang is the alternate language code (v11 alt.lang, e.g. zh-Hans/en/ja).
	Lang string `json:"lang,omitempty"`
	// Href is the alternate URL (v11 alt.href).
	Href string `json:"href,omitempty"`
}

// MangaItem is one manga grid card (v11 items, a paginated page of
// MangaPublicService::list results rendered as vod_box cards for mid = 12).
type MangaItem struct {
	// ID is the manga id (v11 item.id).
	ID int64 `json:"id,omitempty"`
	// Title is the manga name (v11 item.name), the card link text and title
	// attribute.
	Title string `json:"title,omitempty"`
	// URL is the resolved url_manga(item.id) link (v11 `url_manga(item.id)`).
	URL string `json:"url,omitempty"`
	// Pic is the cover image URL with img_url already applied (v11
	// item.pic_thumb|default(item.pic)|img_url). Empty means no cover.
	Pic string `json:"pic,omitempty"`
	// Remarks is the status text (v11 item.remarks, e.g. 完结/连载中), the
	// pic_text badge and the subtitle fallback.
	Remarks string `json:"remarks,omitempty"`
	// Sub is the description/summary (v11 item.sub), the preferred subtitle.
	Sub string `json:"sub,omitempty"`
}

// ShowSub returns the vod_box subtitle for a manga grid card (v11
// `item.sub ?: item.remarks ?: 暂无`).
func (m MangaItem) ShowSub() string {
	if m.Sub != "" {
		return m.Sub
	}
	if m.Remarks != "" {
		return m.Remarks
	}
	return "暂无"
}

// HasShowThumb reports whether the grid card has a cover image.
func (m MangaItem) HasShowThumb() bool { return m.Pic != "" }

// Pager is the module pagination (v11 pagination). Base is the page base path
// (v11 channel_base, /manga/show); page links are built as Base + "?page=N".
type Pager struct {
	// Page is the current page (1-based).
	Page int `json:"page"`
	// TotalPages is the total number of pages.
	TotalPages int `json:"total_pages"`
	// Total is the total number of entries (v11 pagination.total).
	Total int64 `json:"total"`
	// Base is the page base path (v11 channel_base, /manga/show).
	Base string `json:"base,omitempty"`
}

// HasPages reports whether the pager must render (more than one page).
func (p Pager) HasPages() bool { return p.TotalPages > 1 }

// PrevPage returns the previous page number, clamped to 1.
func (p Pager) PrevPage() int {
	if p.Page > 1 {
		return p.Page - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages.
func (p Pager) NextPage() int {
	if p.Page < p.TotalPages {
		return p.Page + 1
	}
	return p.TotalPages
}

// Pages returns the page-number window around the current page (v11
// first = max(1, cur-2), last = min(total, cur+2)).
func (p Pager) Pages() []int {
	first := p.Page - 2
	if first < 1 {
		first = 1
	}
	last := p.Page + 2
	if last > p.TotalPages {
		last = p.TotalPages
	}
	if last < first {
		last = first
	}
	out := make([]int, 0, last-first+1)
	for i := first; i <= last; i++ {
		out = append(out, i)
	}
	return out
}

// ShowFirstGap reports whether an ellipsis precedes the page window (v11
// _cur > 3 and _first > 1).
func (p Pager) ShowFirstGap() bool { return p.Page > 3 }

// ShowLastPage reports whether the explicit last-page link renders after the
// page window (v11 `_last < _total`, i.e. cur+2 < total).
func (p Pager) ShowLastPage() bool { return p.Page+2 < p.TotalPages }

// ShowLastGap reports whether an ellipsis separates the page window from the
// explicit last-page link (v11 `_last < _total - 1`, i.e. cur+2 < total-1;
// when cur+2 == total-1 the last page link is adjacent and no ellipsis
// renders).
func (p Pager) ShowLastGap() bool { return p.Page+2 < p.TotalPages-1 }

// Page is the typed model for the default theme 全站漫画筛选列表 first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, the header brand link text and the <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11:
	// `漫画 [第N页] - site.name`, resolved by the internal page API). When
	// empty, DocumentTitle falls back to the same shape.
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords. The v11 manga show page has no
	// keywords meta (virtual category row seo_key is empty); rendered only
	// when the server resolves one.
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description. The v11 manga show page has no
	// description meta (virtual category row seo_des is empty); rendered only
	// when the server resolves one.
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, fixed literal
	// `/manga/show` or `/{lang}/manga/show`).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 $activeLang). Empty means the
	// default language; a non-empty Lang drives the language-prefixed
	// canonical and the data-lang-routed marker.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates, built by
	// ModuleShow::render for each enabled language).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Items is the server-rendered manga grid (v11 items, a paginated page of
	// MangaPublicService::list results rendered as vod_box cards).
	Items []MangaItem `json:"items,omitempty"`
	// Pager is the module pagination (v11 pagination). Base is the page base
	// path (`/manga/show`), page links are Base + "?page=N".
	Pager Pager `json:"pager,omitempty"`

	// Error is the server error message. When non-empty the list and pager are
	// suppressed in favour of a role=alert error block (v11
	// mac-catalog-show__error).
	Error string `json:"error,omitempty"`
}

// DocumentTitle returns the document <title>, falling back to the v11
// `漫画 [第N页] - site.name` shape (the 第N页 suffix only when page > 1) and
// finally to the bare heading.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	base := DefaultMangaTitle
	if p.Pager.Page > 1 {
		base = DefaultMangaTitle + " - 第" + strconv.Itoa(p.Pager.Page) + "页"
	}
	if p.SiteName != "" {
		return base + " - " + p.SiteName
	}
	return base
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans" (v11 base layout `lang|default(site.default_lang)`).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return "zh-Hans"
}

// HasLangRouted reports whether the page is language-prefix routed (v11 base
// layout renders data-lang-routed="1" when lang is non-empty).
func (p Page) HasLangRouted() bool { return p.Lang != "" }

// HasError reports whether the server error block renders.
func (p Page) HasError() bool { return p.Error != "" }

// HasItems reports whether the item grid renders.
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// HasEmptyState reports whether the 暂无内容 empty placeholder renders (no
// error and no items).
func (p Page) HasEmptyState() bool { return !p.HasError() && !p.HasItems() }

// TotalUnit returns the v11 total-count unit text for the manga module.
func (p Page) TotalUnit() string { return " 部漫画" }

// Render executes the default theme 全站漫画筛选列表 template into w.
func Render(w io.Writer, p Page) error {
	return showTmpl.Execute(w, p)
}
