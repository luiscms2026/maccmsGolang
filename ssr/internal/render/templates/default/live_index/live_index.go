// Package liveindex renders the default theme 直播列表页 (/live) — the live
// channel list — as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed list-page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly or the shared renderer must learn to dispatch
// by theme/page — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model (组件不等于整站).
//
// Faithful to v11 (theme/default/html/live/index.twig + widget/pagination.twig):
// the first screen — document shell, SEO metadata (title/keywords/description),
// the h1 直播 heading, the 直播分类 category tabs, the live channel card grid,
// the empty state (暂无直播频道), the controlled error state and the
// server-rendered pager — is fully server-rendered. The v11 HX-Request
// fragment (home-sections.js 抓本页卡片), the pager jump box and the
// paging-jump.js script are progressive enhancement and are intentionally
// absent here so the first screen stays readable and navigable without any
// <script>. The live-show.css asset link and the ads.twig slot are theme
// chrome resolved by the page API/site shell, likewise out of scope for this
// self-contained slice.
//
// Behaviour follows v11 Live::index() (app/web/controller/Live.php): the list
// is scoped to a live category — the controller selects the first enabled
// category when no cate_id is given (issue #810) — paginated 48 per page
// (Live::LIST_SIZE), ordered sort DESC, id ASC, and live does not support
// multiple languages (page.alternates carries at most one entry, the default
// language). The ordering/pagination/visibility rules belong to the server
// live read slice (server/service/live/public) and the page API; this slice
// only renders what it is handed.
//
// URLs are pre-resolved by the internal page API: the canonical/alternates are
// built by UrlRuleService, and the channel detail link is url_live(id). A
// channel whose Href is empty falls back to the v11 factory-default
// url_rule.live shape /live/{id}.html (ConfigService.php:2627,
// ThemeExtension::urlLive) — never the lang-prefixed base, exactly like v11's
// url_live(id). The category filter and pager links are built from the
// pre-resolved live base (default "/live", or "/{lang}/live" on a lang-prefixed
// route) and always preserve the current cate_id filter (v11 page_url
// `{base}?{cate_id=X&}page=__PAGE__`). The document shell fields
// (SiteName/Title/Description/Keywords/Canonical/Robots/Lang/Alternates)
// mirror the shared page.Model shell (internal/page).
package liveindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed live_index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "live_index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first) and the
// v11 live list-page strings.
const (
	// ListSize is v11 Live::LIST_SIZE (48) — the fixed per-page size of the
	// live list page. It is applied by the internal page API, not by this
	// render slice; it is declared here so the contract and its tests stay in
	// one place.
	ListSize = 48
	// DefaultTitle is theme_lang('title_live', '直播') — the v11 live list
	// heading and the <title> fallback.
	DefaultTitle = "直播"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultLiveBase is the literal /live path (Live::index path for the
	// default language); the lang-prefixed variant is /{lang}/live.
	DefaultLiveBase = "/live"
	// DefaultKeywords is theme_lang('seo_live_keywords', '直播,电视直播') —
	// the v11 factory-default live list keywords.
	DefaultKeywords = "直播,电视直播"
	// DefaultEmptyText is the v11 live/empty placeholder (暂无直播频道).
	DefaultEmptyText = "暂无直播频道"
)

// Page is the typed model for the default theme 直播列表页 first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang/Alternates mirror
// the shared page.Model shell (internal/page); the list-specific data lives in
// LiveCategories, CateID, Items and Pagination. Error, when set, switches the
// body to a controlled failure state instead of the grid (错误态).
type Page struct {
	// SiteName is the site.name used as the <title> suffix (v11
	// "{{_title}} - {{site.name}}").
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. Empty falls back to DefaultTitle
	// (v11 theme_lang('title_live', lang)).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 site_config().description).
	Description string `json:"description,omitempty"`
	// Keywords is the pre-resolved SEO meta keywords (v11
	// theme_lang('seo_live_keywords') + optional site keywords). Empty falls
	// back to DefaultKeywords composed with SiteKeywords.
	Keywords string `json:"keywords,omitempty"`
	// SiteKeywords is site_config().keywords, appended to the factory-default
	// keywords exactly like v11 (`~ ',' ~ site_config().keywords`). Ignored
	// when Keywords is already set.
	SiteKeywords string `json:"site_keywords,omitempty"`
	// Canonical is the pre-resolved canonical URL (/live or /{lang}/live with
	// the sorted query string from the second page onward).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang list. live does not support multiple
	// languages, so it carries at most one entry — the default language —
	// exactly like v11 page.alternates.
	Alternates []Alternate `json:"alternates,omitempty"`
	// LiveBase is the category/pagination link base, constant /live for the
	// default language (v11 Live::index path). Empty falls back to
	// DefaultLiveBase.
	LiveBase string `json:"live_base,omitempty"`
	// LiveCategories is the category filter: enabled live categories ordered
	// sort ASC, id ASC (v11 categories(), per_page=100). Shape {id,name,en,pic}
	// — the delivered public live-category shape.
	LiveCategories []LiveCategory `json:"live_categories,omitempty"`
	// CateID is the current category (v11 cate_id): the requested cate_id, or
	// the first enabled category when none was given, or 0 when there is none.
	CateID uint32 `json:"cate_id,omitempty"`
	// Items are the current page's live channels (the GET /api/lives list-item
	// shape).
	Items []LiveItem `json:"items,omitempty"`
	// Pagination is {page, per_page, total, total_pages}.
	Pagination Pagination `json:"pagination,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 live/empty).
	EmptyText string `json:"empty_text,omitempty"`
	// Error switches the body to the controlled failure state when non-empty
	// (v11 has no list-page error state — failures are 404/422/502 at the
	// controller/handler layer; this field lets the page API render a
	// controlled in-page failure without leaking upstream internals).
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item:
// {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// LiveCategory is one category filter entry (v11 live_categories item, the
// public live-category shape: id, name, en, pic).
type LiveCategory struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	En   string `json:"en"`
	Pic  string `json:"pic"`
}

// LiveItem is one live channel card (v11 items item — the GET /api/lives
// list-item shape PublicLiveListItem: id, cate_id, name, sub, en, pic, blurb,
// hits, hits_day, hits_week, hits_month, updated_at). Href, when set by the
// internal page API, overrides the factory-default url_live(id) address.
type LiveItem struct {
	ID        uint32 `json:"id,omitempty"`
	CateID    uint32 `json:"cate_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Sub       string `json:"sub,omitempty"`
	En        string `json:"en,omitempty"`
	Pic       string `json:"pic,omitempty"`
	Blurb     string `json:"blurb,omitempty"`
	Hits      uint32 `json:"hits,omitempty"`
	HitsDay   uint32 `json:"hits_day,omitempty"`
	HitsWeek  uint32 `json:"hits_week,omitempty"`
	HitsMonth uint32 `json:"hits_month,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	// Href is the API-resolved channel detail link (url_live(id)). Empty
	// falls back to DefaultLiveURL(ID).
	Href string `json:"href,omitempty"`
}

// Pagination mirrors v11 pagination[] {page, per_page, total, total_pages}.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// Render executes the default live index template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (v11 title_live).
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// LiveBaseOr returns LiveBase, falling back to DefaultLiveBase.
func (p Page) LiveBaseOr() string {
	if p.LiveBase != "" {
		return p.LiveBase
	}
	return DefaultLiveBase
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// KeywordsOr returns the SEO keywords: the pre-resolved Keywords when set,
// else the factory default "直播,电视直播" composed with SiteKeywords exactly
// like v11 (`theme_lang('seo_live_keywords', …) ~ ',' ~ site_config().keywords`).
func (p Page) KeywordsOr() string {
	if p.Keywords != "" {
		return p.Keywords
	}
	base := DefaultKeywords
	if p.SiteKeywords != "" {
		base += "," + p.SiteKeywords
	}
	return base
}

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p Page) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// HasError reports whether the body must render the controlled failure state.
func (p Page) HasError() bool { return p.Error != "" }

// CategoryHref returns the category filter link: the literal
// `{live_base}?cate_id={id}` form (v11 Live::index tabs). Live categories have
// no url_rule of their own, so the query filter is the only address.
func (p Page) CategoryHref(c LiveCategory) string {
	return p.LiveBaseOr() + "?cate_id=" + strconv.FormatUint(uint64(c.ID), 10)
}

// IsActiveCate reports whether c is the currently selected category (v11
// `cate.id == cate_id`).
func (p Page) IsActiveCate(c LiveCategory) bool {
	return c.ID == p.CateID
}

// HasPager reports whether the pager renders (v11 `pagination.total_pages > 1`).
func (p Page) HasPager() bool {
	return p.Pagination.TotalPages > 1
}

// PageValue returns the current page number, defaulting to 1 (v11
// `_pg.page|default(1)`).
func (p Page) PageValue() int {
	if p.Pagination.Page < 1 {
		return 1
	}
	return p.Pagination.Page
}

// TotalPagesValue returns the total page count, defaulting to 1 so the pager
// never renders for a page with no pagination data.
func (p Page) TotalPagesValue() int {
	if p.Pagination.TotalPages < 1 {
		return 1
	}
	return p.Pagination.TotalPages
}

// PrevPage returns the previous page number, clamped to >= 1.
func (p Page) PrevPage() int {
	if p.PageValue() <= 1 {
		return 1
	}
	return p.PageValue() - 1
}

// NextPage returns the next page number, clamped to <= TotalPages.
func (p Page) NextPage() int {
	pg := p.PageValue()
	if p.TotalPagesValue() <= pg {
		return pg
	}
	return pg + 1
}

// PageURL returns the pager link for page n, preserving the current category
// filter exactly like v11 default live_index's `page_url`:
// `{live_base}?cate_id={cate}&page={n}` when CateID > 0, else
// `{live_base}?page={n}`.
func (p Page) PageURL(n int) string {
	if p.CateID > 0 {
		return p.LiveBaseOr() + "?cate_id=" + strconv.FormatUint(uint64(p.CateID), 10) + "&page=" + strconv.Itoa(n)
	}
	return p.LiveBaseOr() + "?page=" + strconv.Itoa(n)
}

// PageURLTemplate returns the v11 pagination.twig page_url template with the
// `__PAGE__` placeholder intact: `{live_base}?{cate_id=X&}page=__PAGE__`. It is
// emitted as the data-page-url hint used by the (absent, JS-only) pager jump.
func (p Page) PageURLTemplate() string {
	if p.CateID > 0 {
		return p.LiveBaseOr() + "?cate_id=" + strconv.FormatUint(uint64(p.CateID), 10) + "&page=__PAGE__"
	}
	return p.LiveBaseOr() + "?page=__PAGE__"
}

// DisplayName returns the channel display name (v11 _name).
func (it LiveItem) DisplayName() string { return it.Name }

// Poster returns the channel logo (v11 _pic, pre-resolved via img_url; live
// items have no pic_thumb).
func (it LiveItem) Poster() string { return it.Pic }

// CardHref returns the card target (v11 url_live(item.id)): the API-resolved
// Href when present, else the factory url_rule.live shape /live/{id}.html when
// id > 0, else "#".
func (it LiveItem) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultLiveURL(it.ID)
	}
	return "#"
}

// PlaceholderChar returns the first rune of the channel name (v11
// `item.name|slice(0, 1)`), rendered as the card logo placeholder when the
// channel has no picture. An empty name yields an empty placeholder.
func (it LiveItem) PlaceholderChar() string {
	name := it.DisplayName()
	r := []rune(name)
	if len(r) == 0 {
		return ""
	}
	return string(r[0])
}

// DefaultLiveURL returns the factory-default url_rule.live address:
// /live/{id}.html.
func DefaultLiveURL(id uint32) string {
	return "/live/" + strconv.FormatUint(uint64(id), 10) + ".html"
}
