// Package kanjuliveindex renders the kanju theme 直播列表页 (/live) — the
// live channel list — as a server-side, JavaScript-free first screen.
//
// Faithful to v11 theme/kanju/html/live/index.twig (a three-line wrapper over
// kanju/html/_generic/list.twig + widget/i18n.twig): the k-page shell, the
// header bar with the back button, the h1 title (T.t('pt_live', lang) = 直播),
// the live category filter, the content-card grid and the empty state are all
// rendered server-side. The base layout's theme/i18n inline scripts and the
// vod infinite-scroll hook are progressive enhancement and are intentionally
// absent here, so the first screen stays readable and navigable without
// JavaScript.
//
// Behaviour matches the default theme's live_index (app/web/controller/
// Live.php index()): the list is scoped to a live category — the controller
// selects the first enabled category when no cate_id is given (issue #810) —
// paginated 48 per page (v11 Live::LIST_SIZE), ordered sort DESC, id ASC, and
// live does not support multiple languages (page.alternates carries at most
// one entry, the default language). The category filter is rendered in the
// kanju k-chips idiom (the kanju _generic/list.twig category branch renders
// the shared content-type tree, which is a shell/header concern and out of
// scope for this self-contained page slice); the pager preserves the current
// cate_id filter exactly like the default live_index `page_url`
// (`{base}?cate_id={cate}&page={n}`), not the kanju literal `?page={n}` that
// would silently drop the filter.
//
// This package is a self-contained feature slice: it owns the typed page model
// (mirroring the wire contract documented in docs/contracts/theme-data.md
// 「直播列表页」 and the already-delivered public list/category shapes) and the
// render entrypoint. It is not yet wired into the shared render package
// (render.Render drives the minimal page.Model against templates/*.html); that
// dispatch-by-theme wiring is pending integration (待联调). Channel card URLs
// fall back to the factory-default url_rule.live shape (/live/{id}.html); a
// custom url_rule must instead be supplied by the internal page API through
// the optional Href field, and category links use the literal /live?cate_id=
// query form (v11 Live::index buildListQueryString).
package kanjuliveindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed index.html
var pageFS embed.FS

var pageTmpl = template.Must(template.ParseFS(pageFS, "index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first) and the
// v11 live list-page strings.
const (
	// ListSize is v11 Live::LIST_SIZE (48) — the fixed per-page size of the
	// live list page. It is applied by the internal page API, not by this
	// render slice; it is declared here so the contract and its tests stay in
	// one place (the same contract as default live_index).
	ListSize = 48
	// DefaultTitle is T.t('pt_live', 'zh-Hans') — the v11 live list title.
	DefaultTitle = "直播"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultLiveBase is the literal /live path (Live::index path for the
	// default language); the lang-prefixed variant is /{lang}/live.
	DefaultLiveBase = "/live"
	// DefaultEmptyText is the v11 kanju empty-list placeholder (kanju
	// _generic/list.twig `empty_text|default('暂无内容')`).
	DefaultEmptyText = "暂无内容"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when a channel has no poster (content_card.twig fallback). The real
	// asset URL is theme-pack dependent and is resolved by the internal page
	// API (待联调).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// Page is the typed model for the kanju 直播列表页 first screen. Every field
// that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Lang/Canonical/Alternates mirror the shared page.Model shell
// (internal/page); the list-specific data lives in LiveCategories, CateID,
// Items and Pagination.
type Page struct {
	// SiteName is the site.name used as the <title> suffix (v11
	// "{{_title}} - {{site.name}}").
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. Empty falls back to DefaultTitle
	// (v11 T.t('pt_live', lang)).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig fallback to
	// site_config().description for the list page).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig fallback to
	// site_config().keywords for the list page).
	Keywords string `json:"keywords,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the pre-resolved canonical URL (/live or /{lang}/live with
	// the sorted query string from the second page onward).
	Canonical string `json:"canonical,omitempty"`
	// Alternates is the hreflang list. live does not support multiple
	// languages, so it carries at most one entry — the default language —
	// exactly like v11 page.alternates (theme-data.md「直播列表页」).
	Alternates []Alternate `json:"alternates,omitempty"`
	// LiveBase is the category/pagination link base, constant /live for the
	// default language (v11 Live::index live_base). Empty falls back to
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
	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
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

// Render executes the kanju live index template into w.
func Render(w io.Writer, p Page) error {
	return pageTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_live).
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

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p Page) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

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
	if p.Pagination.TotalPages <= 0 || pg >= p.Pagination.TotalPages {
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

// DisplayName returns the channel display name (v11 _name).
func (it LiveItem) DisplayName() string { return it.Name }

// Poster returns the channel poster (v11 _pic; live items have no pic_thumb).
func (it LiveItem) Poster() string { return it.Pic }

// CardHref returns the card target (v11 content_card.twig chain adapted to
// live): it.url when present, else url_live(id) when id > 0, else "#". The
// url_live default is the factory url_rule.live shape /live/{id}.html; a
// custom url_rule must instead be supplied by the internal page API via Href.
// (v11's literal content_card fallback is url_play(id,1,1) — a live bug; this
// slice deliberately follows default live_index's url_live(id) instead.)
func (it LiveItem) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultLiveURL(it.ID)
	}
	return "#"
}

// Meta returns the card sub-line (v11 content_card.twig `_sub`): sub, falling
// back to blurb, omitted when empty or equal to the name. Live items carry no
// year/area, so the year·area derivation never fires.
func (it LiveItem) Meta() string {
	sub := it.Sub
	if sub == "" {
		sub = it.Blurb
	}
	name := it.DisplayName()
	if sub != "" && sub != name {
		return sub
	}
	return ""
}

// DefaultLiveURL returns the factory-default url_rule.live address:
// /live/{id}.html.
func DefaultLiveURL(id uint32) string {
	return "/live/" + strconv.FormatUint(uint64(id), 10) + ".html"
}
