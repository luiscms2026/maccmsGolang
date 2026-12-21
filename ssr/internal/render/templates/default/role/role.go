// Package role renders the default theme role index page (角色页, `/role`) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed role-index
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme/page — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/role/index.twig +
// widget/pagination.twig + layout/base.twig document-shell essentials): the
// first screen — document title (issue #595: `seo.role.name - site.name`, plus
// a 第N页 suffix when page > 1), SEO keywords/description, the 角色 heading,
// the letter filter bar (A–Z/0-9, issue #809) and the 更新时间/人气热度 sort
// switch, the role card grid (portrait thumb, remarks badge, name and the
// actor_name sub line) and the pager (empty page-number window) — is fully
// server-rendered. The v11 lazy-load, pager-jump box and data-lang runtime
// swap are progressive enhancement driven by JavaScript and are intentionally
// absent here so the first screen stays readable and navigable without
// JavaScript.
//
// The role card link is v11 `url_role(id)`: the factory-default url_rule
// `/role/{id}.html`. The role list item carries no pre-resolved `url`, so when
// URL is empty the card falls back to `url_role(id)` via ID; only a card with
// neither URL nor ID falls back to "#". Because this slice cannot reach the
// server-side url_rule engine, the fallback uses the v11 factory-default rule;
// when a site overrides url_rule the internal page API must pre-resolve the
// card URL (the fallback only applies when URL is empty).
//
// The role list item (RolePublicService::formatListItem) carries id, name,
// name_fallback, actor_name, remarks and pic but no pic_thumb, so the poster
// is `pic_thumb ?? pic` = pic (the adapter resolves it into Thumb).
package role

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

const (
	// defaultRoleName is the v11 seo.role.name factory value (zh-Hans).
	defaultRoleName = "角色首页"
	// defaultEmptyText is the v11 role/index.twig empty-state text.
	defaultEmptyText = "暂无数据"
	// defaultBase is the v11 role index base path for the default language.
	defaultBase = "/role"
)

// letters are the 27 letter filter buckets (v11 role/index.twig A–Z + 0-9).
var letters = []string{
	"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L", "M",
	"N", "O", "P", "Q", "R", "S", "T", "U", "V", "W", "X", "Y", "Z", "0-9",
}

// Page is the typed model for the default theme role index first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/keywords/description/canonical/robots), the
// list query, the card items and the pagination are produced by the internal
// page API before rendering (the SSR process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name shown in the header brand (v11 site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 `seo.role.name [- 第N页] - site.name`,
	// resolved by the server; issue #595).
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 maccms.seo.role.key).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 maccms.seo.role.des).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Base is the role index base path (v11 `_base`: "/role", or
	// "/{lang}/role" when lang differs from the site default language).
	Base string `json:"base,omitempty"`

	// Query is the current role list filter selection (v11 `list_query`): only
	// the letter filter and the by/time|hits sort switch are rendered, and
	// page is carried separately by Pager. Values are single-valued; unknown
	// whitelisted keys (vod_id/rid/level/order/wd) are preserved so they are
	// re-applied by every link.
	Query map[string]string `json:"query,omitempty"`

	// Items is the first-screen role card grid (v11 `items`).
	Items []Item `json:"items,omitempty"`
	// Pager is the role index pagination (v11 `pagination` + widget/pagination
	// with an empty page-number window: only 首页/上一页/下一页/尾页 + tips).
	Pager Pager `json:"pager,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无数据" (v11 ui_21efd88b67).
	EmptyText string `json:"empty_text,omitempty"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the grid or the empty state,
	// still without JavaScript. The list query's 422/404 rejections are still
	// answered by the resolver with the corresponding HTTP status, not this
	// field.
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one role card in the index list. It embeds the shared page.Item so
// the first-screen Title/URL semantics come from the existing model rather
// than a parallel copy, and adds the v11 role-list display fields.
type Item struct {
	page.Item
	// ID is the role id (v11 item.id), used for the url_role link fallback.
	ID int64 `json:"id,omitempty"`
	// ActorName is the card subtitle (v11 item.actor_name, the actor who
	// plays the role).
	ActorName string `json:"actor_name,omitempty"`
	// Thumb is the role photo / cover image URL (v11 `pic_thumb ?? pic`;
	// the role list item has no pic_thumb, so this is the resolved pic).
	// Rendered server-side via a plain <img loading="lazy">, no JavaScript.
	Thumb string `json:"thumb,omitempty"`
	// Remarks is the poster status badge text (v11 item.remarks).
	Remarks string `json:"remarks,omitempty"`
}

// Pager is the role index pagination (v11 pagination + widget/pagination with
// an empty page-number window: only 首页/上一页/下一页/尾页 and the tips).
type Pager struct {
	// Page is the current page (1-based, v11 pagination.page).
	Page int `json:"page"`
	// TotalPages is the total number of pages (v11 pagination.total_pages).
	TotalPages int `json:"total_pages"`
	// Total is the total number of roles (v11 pagination.total).
	Total int64 `json:"total,omitempty"`
}

// Letters returns the 27 v11 letter filter buckets in render order.
func (Page) Letters() []string { return letters }

// DocumentTitle returns the document <title> (v11 title block): Title when
// set, otherwise `seo.role.name [- 第N页] - site.name` (with seo.role.name
// itself defaulting to "角色首页"), and finally the bare name.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	var b strings.Builder
	b.WriteString(defaultRoleName)
	if p.Pager.Page > 1 {
		b.WriteString(" - 第")
		b.WriteString(strconv.Itoa(p.Pager.Page))
		b.WriteString("页")
	}
	if p.SiteName != "" {
		b.WriteString(" - ")
		b.WriteString(p.SiteName)
	}
	return b.String()
}

// CardHref resolves the card link following v11 role/index.twig: the explicit
// URL when set, otherwise url_role(id) (the factory-default url_rule
// /role/{id}.html), otherwise "#".
func (it Item) CardHref() string {
	if it.URL != "" {
		return it.URL
	}
	if it.ID != 0 {
		return fmt.Sprintf("/role/%d.html", it.ID)
	}
	return "#"
}

// base returns the role index base path, defaulting to "/role" (v11 _base).
func (p Page) base() string {
	if p.Base != "" {
		return p.Base
	}
	return defaultBase
}

// queryValues returns the current filter selection as a sorted query string
// source (v11 `_q`), dropping empty values. Unknown keys are preserved so they
// are re-applied by filter/sort/pager links.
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

// queryExcept returns the current filter selection minus one key (v11
// `_noLetter` for the letter filter 全部 link).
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

// LetterAllActive reports whether the 全部 link is highlighted (no selection).
func (p Page) LetterAllActive() bool {
	cur, ok := p.Query["letter"]
	return !ok || cur == ""
}

// LetterActive reports whether v is the current letter selection (v11 hl).
func (p Page) LetterActive(v string) bool {
	cur, ok := p.Query["letter"]
	return ok && cur == v
}

// LetterAllURL builds the letter filter 全部 link: the base path with the
// letter key removed but all other selections preserved (v11 `_noLetter`).
func (p Page) LetterAllURL() string {
	q := p.queryExcept("letter")
	if len(q) == 0 {
		return p.base()
	}
	return p.base() + "?" + q.Encode()
}

// LetterValueURL builds the link that selects letter value v, preserving every
// other selection (v11 `_noLetter|merge({letter: v})`).
func (p Page) LetterValueURL(v string) string {
	q := p.queryExcept("letter")
	q.Set("letter", v)
	return p.base() + "?" + q.Encode()
}

// SortBy returns the current sort selection, defaulting to "time" (v11
// `_q.by ?? 'time'`).
func (p Page) SortBy() string {
	if b, ok := p.Query["by"]; ok && b != "" {
		return b
	}
	return "time"
}

// SortActive reports whether by is the current sort selection (v11 hl_fl).
func (p Page) SortActive(by string) bool { return p.SortBy() == by }

// SortURL builds the sort-switch link for by, preserving every other selection
// (v11 `_q|merge({by: by})`).
func (p Page) SortURL(by string) string {
	q := p.queryValues()
	q.Set("by", by)
	return p.base() + "?" + q.Encode()
}

// PageURL builds the no-JS page link: base path plus all current filter
// selections plus page=N (v11 `_q|merge({page: N})`).
func (p Page) PageURL(n int) string {
	q := p.queryValues()
	q.Set("page", strconv.Itoa(n))
	return p.base() + "?" + q.Encode()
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

// Render executes the default theme role index template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
