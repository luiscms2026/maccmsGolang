// Package mangaindex renders the default theme manga pages as server-side,
// JavaScript-free first screens.
//
// manga_show.go renders the 全站漫画筛选列表（`/manga/show` and
// `/:lang/manga/show`，v11 `ModuleShow::manga()`，
// default/html/manga/show.twig which extends type/index.twig）as a self-contained
// feature slice: it owns the typed page model, the embedded html/template and a
// same-package RenderShow entrypoint. Like its mangaindex sibling it is not
// wired into the shared render package yet — that wiring is pending integration
// (待联调) and must dispatch this page type to RenderShow.
//
// Faithful to v11 (theme/default/html/manga/show.twig + type/index.twig +
// widget/vod_box.twig + widget/type_paging.twig): the first screen — document
// title (`漫画 [第N页] - site.name`), the canonical link (`/manga/show` or
// `/{lang}/manga/show` with hreflang alternates built from the enabled
// languages), the sort entry points, the item grid (vod_box cards for mid=12)
// and the no-JS pager — is fully server-rendered. The manga channel show page
// has no SEO keywords/description meta in v11 (the virtual category row carries
// empty seo_key/seo_des), so those are emitted only when the server resolves
// them.
//
// The v11 filter drawer (category chips from `children`, 地区/年份/字母 rows,
// tag wall) is rendered as `<button data-mac-f=... data-href=...>` driven by
// type-filter-extend.js, and the paging-jump / lazy-poster scripts are
// progressive enhancement. They are intentionally absent here: the first screen
// stays readable and navigable without any <script>, and every model field is
// escaped contextually by html/template.
//
// Error state: when Error is non-empty (e.g. the internal page API returned a
// dependency failure), the list and pager are suppressed in favour of a
// role=alert message — mirroring the v11 `mac-catalog-show__error` block.
package mangaindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed manga_show.html
var showFS embed.FS

var showTmpl = template.Must(template.ParseFS(showFS, "manga_show.html"))

// ShowPage is the typed model for the default theme 全站漫画筛选列表 first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
type ShowPage struct {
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
	// Lang is the active URL language (v11 activeLang). Empty means the
	// default language; a non-empty Lang drives the language-prefixed
	// canonical and the data-lang-routed marker.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty.
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates, built by
	// ModuleShow::render for each enabled language).
	Alternates []ShowAlternate `json:"alternates,omitempty"`

	// Items is the server-rendered manga grid (v11 items, a paginated page of
	// MangaPublicService::list results rendered as vod_box cards).
	Items []MangaItem `json:"items,omitempty"`
	// Pager is the module pagination (v11 pagination). Base is the page base
	// path (`/manga/show`), page links are Base + "?page=N".
	Pager ShowPager `json:"pager,omitempty"`

	// Error is the server error message. When non-empty the list and pager are
	// suppressed in favour of a role=alert error block (v11
	// mac-catalog-show__error).
	Error string `json:"error,omitempty"`
}

// ShowAlternate is one hreflang alternate link (v11 page.alternates).
type ShowAlternate struct {
	// Lang is the alternate language code (v11 alt.lang).
	Lang string `json:"lang,omitempty"`
	// Href is the alternate URL (v11 alt.href, `/manga/show` or
	// `/{lang}/manga/show`).
	Href string `json:"href,omitempty"`
}

// ShowPager is the module pagination (v11 pagination).
type ShowPager struct {
	// Page is the current page (1-based).
	Page int `json:"page"`
	// TotalPages is the total number of pages.
	TotalPages int `json:"total_pages"`
	// Total is the total number of entries (v11 pagination.total).
	Total int64 `json:"total"`
	// Base is the page base path (v11 channel_base, `/manga/show`). Page links
	// are built as Base + "?page=N".
	Base string `json:"base,omitempty"`
}

// DocumentTitle returns the document <title>, falling back to the v11
// `漫画 [第N页] - site.name` shape (the 第N页 suffix only when page > 1) and
// finally to the bare heading.
func (p ShowPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	base := "漫画"
	if p.Pager.Page > 1 {
		base = "漫画 - 第" + strconv.Itoa(p.Pager.Page) + "页"
	}
	if p.SiteName != "" {
		return base + " - " + p.SiteName
	}
	return base
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans".
func (p ShowPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return "zh-Hans"
}

// HasLangRouted reports whether the page is language-prefix routed.
func (p ShowPage) HasLangRouted() bool { return p.Lang != "" }

// HasError reports whether the server error block renders.
func (p ShowPage) HasError() bool { return p.Error != "" }

// HasItems reports whether the item grid renders.
func (p ShowPage) HasItems() bool { return len(p.Items) > 0 }

// HasEmptyState reports whether the 暂无内容 empty placeholder renders (no
// error and no items).
func (p ShowPage) HasEmptyState() bool { return !p.HasError() && !p.HasItems() }

// TotalUnit returns the v11 total-count unit text for the manga module.
func (p ShowPage) TotalUnit() string { return " 部漫画" }

// HasPages reports whether the pager must render (more than one page).
func (p ShowPager) HasPages() bool { return p.TotalPages > 1 }

// PrevPage returns the previous page number, clamped to 1.
func (p ShowPager) PrevPage() int {
	if p.Page > 1 {
		return p.Page - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages.
func (p ShowPager) NextPage() int {
	if p.Page < p.TotalPages {
		return p.Page + 1
	}
	return p.TotalPages
}

// Pages returns the page-number window around the current page (v11
// first = max(1, cur-2), last = min(total, cur+2)).
func (p ShowPager) Pages() []int {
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

// ShowFirstGap reports whether an ellipsis precedes the page window.
func (p ShowPager) ShowFirstGap() bool { return p.Page > 3 }

// ShowLastGap reports whether an ellipsis follows the page window.
func (p ShowPager) ShowLastGap() bool { return p.Page+2 < p.TotalPages }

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

// RenderShow executes the default theme 全站漫画筛选列表 template into w.
func RenderShow(w io.Writer, p ShowPage) error {
	return showTmpl.Execute(w, p)
}
