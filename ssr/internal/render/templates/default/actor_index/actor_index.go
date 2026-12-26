// Package actorindex renders the default theme actor index page (演员页,
// `/actor`) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed actor-index
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme/page — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/actor/index.twig + widget/vod_box.twig +
// widget/pagination.twig): the first screen — document title (issue #595:
// `seo.actor.name - site.name`, no page suffix), SEO keywords/description, the
// 演员 heading, the actor filter bar (性别/血型/地区/星座/字母, issue #809),
// the actor card grid (vod_box mid=8: portrait, remarks badge and title only —
// no serial badge, hover tags, cast or favourite) and the pager — is fully
// server-rendered. The v11 mobile back button, lazy-loaded portrait, filter
// drawer and pager jump box are progressive enhancement driven by JavaScript
// and are intentionally absent here so the first screen stays readable and
// navigable without JavaScript.
package actorindex

import (
	"embed"
	"html/template"
	"io"
	"net/url"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed actor_index.html
var indexFS embed.FS

var indexTmpl = template.Must(i18n.New("actor_index.html", "default").ParseFS(indexFS, "actor_index.html"))

// Page is the typed model for the default theme actor index first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type Page struct {
	Routing *i18n.Routing `json:"-"`
	// SiteName is the brand/site name shown in the header brand (v11 site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 maccms.seo.actor.name - site.name,
	// resolved by the server; issue #595 adds no page suffix).
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 maccms.seo.actor.key).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 maccms.seo.actor.des).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Base is the actor index base path (v11 `_base`: "/actor", or
	// "/{lang}/actor" when lang differs from the site default language).
	Base string `json:"base,omitempty"`

	// Query is the current actor filter selection (v11 `list_query`): only the
	// whitelisted filter keys sex/blood/area/starsign/letter are rendered, and
	// page is carried separately by Pager. Values are single-valued.
	Query map[string]string `json:"query,omitempty"`

	// Items is the first-screen actor card grid (v11 `items` + widget/vod_box
	// with mid=8, variant=show).
	Items []Item `json:"items,omitempty"`
	// Pager is the actor index pagination (v11 `pagination` + widget/pagination
	// with an empty page-number window).
	Pager Pager `json:"pager,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one actor card in the index list. It embeds the shared page.Item so
// the first-screen Title/URL semantics come from the existing model rather than
// a parallel copy, and adds the v11 vod_box (mid=8) display fields.
type Item struct {
	page.Item
	// Remarks is the poster status badge text (v11 vod_box pic_text).
	Remarks string `json:"remarks,omitempty"`
	// Sub is the card subtitle (v11 vod_box sub).
	Sub string `json:"sub,omitempty"`
	// Thumb is the actor portrait / cover image URL (v11 pic_thumb ?: pic).
	// Rendered server-side via a plain <img loading="lazy">, no JavaScript.
	Thumb string `json:"thumb,omitempty"`
}

// Filter is one actor filter dimension (v11 issue #809 filter bar). The five
// dimensions and their value options are hard-coded in the v11 template; they
// are reproduced here verbatim (labels in zh-Hans, the only enabled language).
type Filter struct {
	// Key is the query key (v11 filter key).
	Key string
	// Label is the filter group label.
	Label string
	// Values are the selectable values, in v11 order.
	Values []string
}

// Filters returns the five v11 actor filter dimensions in render order. The
// value sets (性别/血型/地区/星座/字母) are constants from the v11 template.
func (Page) Filters() []Filter {
	return []Filter{
		{Key: "sex", Label: "性别", Values: []string{"男", "女"}},
		{Key: "blood", Label: "血型", Values: []string{"A", "B", "AB", "O"}},
		{Key: "area", Label: "地区", Values: []string{"中国内地", "中国港台", "韩国", "日本", "新加坡", "美国", "英国", "法国", "德国", "印度", "俄罗斯", "其他"}},
		{Key: "starsign", Label: "星座", Values: []string{"白羊座", "金牛座", "双子座", "巨蟹座", "狮子座", "处女座", "天枰座", "天蝎座", "射手座", "摩羯座", "水瓶座", "双鱼座"}},
		{Key: "letter", Label: "字母", Values: []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L", "M", "N", "O", "P", "Q", "R", "S", "T", "U", "V", "W", "X", "Y", "Z", "0-9"}},
	}
}

// DocumentTitle returns the document <title>, falling back to the v11
// `seo.actor.name - site.name` shape (with seo.actor.name itself falling back
// to "演员") and finally to the bare heading.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		if p.SiteName != "" {
			return p.Title + " - " + p.SiteName
		}
		return p.Title
	}
	if p.SiteName != "" {
		return i18n.T("default", "ui_696204cd45", p.Lang, "演员") + " - " + p.SiteName
	}
	return i18n.T("default", "ui_696204cd45", p.Lang, "演员")
}

// base returns the actor index base path, defaulting to "/actor" (v11 _base).
func (p Page) base() string {
	if p.Base != "" {
		return p.Base
	}
	return "/actor"
}

// HomeHref returns the header brand home link, language-prefixed for a
// non-default language (v11 LangPrefixedLinks: /en/... brand stays on /en/).
func (p Page) HomeHref() string {
	if prefix := p.Routing.Prefix(p.Lang); prefix != "" {
		return prefix
	}
	return "/"
}

// queryValues returns the current filter selection as a sorted query string
// source (v11 `_q`), dropping empty values. Unknown keys are preserved so they
// are re-applied by filter/pager links even though the filter bar only renders
// the five known dimensions.
func (p Page) queryValues() url.Values {
	v := url.Values{}
	for k, val := range p.Query {
		if val == "" {
			continue
		}
		v.Set(k, val)
	}
	return v
}

// queryExcept returns the current filter selection minus one key (v11 `_all`
// for the 全部 link of a filter).
func (p Page) queryExcept(key string) url.Values {
	v := url.Values{}
	for k, val := range p.Query {
		if k == key || val == "" {
			continue
		}
		v.Set(k, val)
	}
	return v
}

// FilterAllURL builds a filter's 全部 link: the base path with the filter key
// removed but all other selections preserved (v11 `_base ~ ?{_all|url_encode}`).
func (p Page) FilterAllURL(f Filter) string {
	q := p.queryExcept(f.Key)
	if len(q) == 0 {
		return p.base()
	}
	return p.base() + "?" + q.Encode()
}

// FilterValueURL builds the link that selects value for filter f, preserving
// every other selection (v11 `_base ~ ?{_all|merge({key: value})|url_encode}`).
func (p Page) FilterValueURL(f Filter, value string) string {
	q := p.queryExcept(f.Key)
	q.Set(f.Key, value)
	return p.base() + "?" + q.Encode()
}

// FilterAllActive reports whether the 全部 link is highlighted (no selection).
func (p Page) FilterAllActive(f Filter) bool {
	cur, ok := p.Query[f.Key]
	return !ok || cur == ""
}

// FilterActive reports whether value is the current selection (v11 hl).
func (p Page) FilterActive(f Filter, value string) bool {
	cur, ok := p.Query[f.Key]
	return ok && cur == value
}

// PageURL builds the no-JS page link: base path plus all current filter
// selections plus page=N (v11 `_base ~ '?' ~ (_q|merge({page: N})|url_encode)`).
func (p Page) PageURL(n int) string {
	q := p.queryValues()
	q.Set("page", strconv.Itoa(n))
	return p.base() + "?" + q.Encode()
}

// Pager is the actor index pagination (v11 pagination + widget/pagination with
// an empty page-number window: only 首页/上一页/下一页/尾页 and the tips).
type Pager struct {
	// Page is the current page (1-based, v11 pagination.page).
	Page int `json:"page"`
	// TotalPages is the total number of pages (v11 pagination.total_pages).
	TotalPages int `json:"total_pages"`
	// Total is the total number of actors (v11 pagination.total).
	Total int64 `json:"total,omitempty"`
}

// totalPages returns the total page count, defaulting to 1 so a pager never
// renders for a page with no pagination data.
func (p Pager) totalPages() int {
	if p.TotalPages < 1 {
		return 1
	}
	return p.TotalPages
}

// HasPages reports whether the pager must render (more than one page).
func (p Pager) HasPages() bool { return p.totalPages() > 1 }

// PrevPage returns the previous page number, clamped to 1.
func (p Pager) PrevPage() int {
	if p.Page > 1 {
		return p.Page - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to the last page.
func (p Pager) NextPage() int {
	if p.Page < p.totalPages() {
		return p.Page + 1
	}
	return p.totalPages()
}

// IsFirst reports whether the current page is the first page (v11 disables
// 首页/上一页 on page 1).
func (p Pager) IsFirst() bool { return p.Page <= 1 }

// IsLast reports whether the current page is the last page (v11 disables
// 下一页/尾页 on the last page).
func (p Pager) IsLast() bool { return p.Page >= p.totalPages() }

// Render executes the default theme actor index template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
