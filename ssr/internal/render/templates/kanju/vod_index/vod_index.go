// Package kanjuvodindex renders the kanju theme 视频频道首页 (/vod) — the
// all-site video browse list — as a server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/vod/index.twig + widget/content_card.twig +
// widget/seo_meta.twig + layout/base.twig): the header bar, h1 title, channel
// navigation, year/channel filter chips, the SEO meta tags (title, description,
// keywords, canonical, hreflang alternates, plus the base-shell referrer and
// theme-color), the content-card grid and the empty/error state are all
// rendered server-side. The
// infinite-scroll hint (data-k-* attributes) and the base layout's theme/i18n
// inline scripts are progressive enhancement and are intentionally absent here,
// so the first screen stays readable and navigable without JavaScript.
//
// This package is a self-contained feature slice: it owns the typed page model
// (mirroring the wire contract documented in docs/contracts/theme-data.md
// 「视频频道首页」) and the render entrypoint. It is not yet wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html); that dispatch-by-theme wiring is pending integration
// (待联调). Card/channel URLs fall back to the factory-default url_rule shapes
// (/type/{en}.html and /play/{id}/1/1.html); a custom url_rule must instead be
// supplied by the internal page API through the optional Href fields.
package kanjuvodindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed index.html
var pageFS embed.FS

var pageTmpl = template.Must(template.ParseFS(pageFS, "index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('pt_vod', 'zh-Hans') — the v11 default browse title.
	DefaultTitle = "视频"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultChannelBase is the constant channel_base for /vod (Vod.php index()).
	DefaultChannelBase = "/vod"
	// DefaultEmptyText is the v11 empty-list placeholder.
	DefaultEmptyText = "暂无内容"
	// DefaultPerPage is the v11 PC per_page for the channel list.
	DefaultPerPage = 20
	// PlaceholderPoster is the built-in kanju placeholder poster asset path used
	// when an item has no poster. The real asset URL is theme-pack dependent and
	// is resolved by the internal page API (待联调).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// Page is the typed model for the kanju 视频频道首页 first screen. Every field
// that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// "{{_title}} - {{site.name}}").
	SiteName string `json:"site_name,omitempty"`
	// Title is the browse page title (_title); v11 default T.t('pt_vod', lang).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig:
	// maccms.seo.vod.des, falling back to site.description).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig:
	// maccms.seo.vod.key, falling back to site.keywords).
	Keywords string `json:"keywords,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the fixed literal /vod or /{lang}/vod (with ?page=N from the
	// second page onward). It is not resolved through UrlRuleService (B02).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`
	// ChannelBase is the link base for filter/pagination, constant /vod.
	ChannelBase string `json:"channel_base,omitempty"`
	// Children are the filter/navigation categories (flattened top + child
	// categories, ≤16), shape {id, en, name}.
	Children []Channel `json:"children,omitempty"`
	// Years are the year filter options, descending from the current year.
	Years []int `json:"years,omitempty"`
	// Items are the current page content cards.
	Items []Item `json:"items,omitempty"`
	// Pagination is {page, per_page, total, total_pages}.
	Pagination Pagination `json:"pagination,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the grid or the empty state.
	// v11 surfaces a failed vod list query as an HTTP error rather than
	// in-band; this slice renders the failure in-band so the first screen
	// stays readable, and the list query's HTTP rejections are still answered
	// by the resolver with the corresponding status, not this field.
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Channel is one filter/navigation category (v11 children[] {id, en, name}).
// Href, when set by the internal page API, overrides the factory-default
// url_type address derived from En.
type Channel struct {
	ID   int64  `json:"id"`
	En   string `json:"en,omitempty"`
	Name string `json:"name"`
	Href string `json:"href,omitempty"`
}

// Item is one content card (v11 content_card.twig, fed by the GET /api/vods
// list-item shape). The v11 list item carries name/sub/remarks as resolved
// strings (name_fallback/sub_fallback/remarks_fallback are boolean flags, not
// display values), so only the resolved fields are modelled here. Href, when
// set by the internal page API, overrides the factory-default url_play(id,1,1)
// address.
type Item struct {
	ID           int64  `json:"id,omitempty"`
	Name         string `json:"name,omitempty"`
	Pic          string `json:"pic,omitempty"`
	PicThumb     string `json:"pic_thumb,omitempty"`
	Remarks      string `json:"remarks,omitempty"`
	Sub          string `json:"sub,omitempty"`
	Blurb        string `json:"blurb,omitempty"`
	Year         int    `json:"year,omitempty"`
	Area         string `json:"area,omitempty"`
	VipExclusive int    `json:"type_is_vip_exclusive,omitempty"`
	PointsPlay   int    `json:"vod_points_play,omitempty"`
	Points       int    `json:"vod_points,omitempty"`
	Href         string `json:"href,omitempty"`
}

// Pagination mirrors v11 pagination[] {page, per_page, total, total_pages}.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// Render executes the kanju vod index template into w.
func Render(w io.Writer, p Page) error {
	return pageTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle.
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

// BaseOr returns ChannelBase, falling back to DefaultChannelBase.
func (p Page) BaseOr() string {
	if p.ChannelBase != "" {
		return p.ChannelBase
	}
	return DefaultChannelBase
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

// HasInfinite reports whether the grid carries the infinite-scroll hint
// (v11 _inf_on = total_pages > 1).
func (p Page) HasInfinite() bool {
	return p.Pagination.TotalPages > 1
}

// PerPageOr returns PerPage, falling back to DefaultPerPage.
func (p Pagination) PerPageOr() int {
	if p.PerPage > 0 {
		return p.PerPage
	}
	return DefaultPerPage
}

// HrefOr returns the channel navigation address: the API-resolved Href, else
// the factory-default url_type({en}) when En is non-empty, else the ?tid query
// form on base (v11: url_type({en}) / {{_base}}?tid={{id}}).
func (c Channel) HrefOr(base string) string {
	if c.Href != "" {
		return c.Href
	}
	if c.En != "" {
		return DefaultTypeURL(c.En)
	}
	if c.ID > 0 {
		return base + "?tid=" + strconv.FormatInt(c.ID, 10)
	}
	return base
}

// DisplayName returns the resolved display name (v11 _name).
func (it Item) DisplayName() string { return it.Name }

// Poster returns Pic or PicThumb (v11 _pic).
func (it Item) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	return it.PicThumb
}

// CardHref returns the card target (v11: it.url, else url_play(id,1,1), else
// "#").
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultPlayURL(it.ID)
	}
	return "#"
}

// Meta returns the card sub-line (v11 _sub; when absent or equal to the name,
// derives "year · area" from Year/Area).
func (it Item) Meta() string {
	sub := it.Sub
	if sub == "" {
		sub = it.Blurb
	}
	name := it.DisplayName()
	if sub != "" && sub != name {
		return sub
	}
	switch {
	case it.Year != 0 && it.Area != "":
		return strconv.Itoa(it.Year) + " · " + it.Area
	case it.Year != 0:
		return strconv.Itoa(it.Year)
	case it.Area != "":
		return it.Area
	default:
		return ""
	}
}

// HasVip reports the vip-exclusive lock (v11 type_is_vip_exclusive).
func (it Item) HasVip() bool { return it.VipExclusive != 0 }

// CoinPrice returns the displayed coin price (v11: vod_points_play fallback
// vod_points).
func (it Item) CoinPrice() int {
	if it.PointsPlay != 0 {
		return it.PointsPlay
	}
	return it.Points
}

// HasLock reports whether any lock badge renders (vip or coins).
func (it Item) HasLock() bool { return it.HasVip() || it.CoinPrice() > 0 }

// DefaultPlayURL returns the factory-default url_rule.play address for
// sid=1/nid=1: /play/{id}/1/1.html.
func DefaultPlayURL(id int64) string {
	return "/play/" + strconv.FormatInt(id, 10) + "/1/1.html"
}

// DefaultTypeURL returns the factory-default url_rule.type address:
// /type/{en}.html.
func DefaultTypeURL(en string) string {
	return "/type/" + en + ".html"
}

// YearFilter returns the v11 year filter range: the current year descending
// ten years inclusive (range(now, now-9)).
func YearFilter(now int) []int {
	years := make([]int, 0, 10)
	for y := now; y >= now-9; y-- {
		years = append(years, y)
	}
	return years
}
