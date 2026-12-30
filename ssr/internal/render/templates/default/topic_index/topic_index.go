// Package topicindex renders the default theme 专题列表页 (topic list page,
// GET /topic and GET /:lang/topic, v11 Topic::index,
// theme/default/html/topic/index.twig) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed topic-list
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/topic/index.twig + layout/base.twig
// document-shell essentials + widget/pagination.twig): the first screen — the
// document title (seos.topic_name, else "专题", then " - site.name"), the SEO
// keywords/description (seos.topic_key/topic_des), the mobile app-bar (back
// link + "专题" title), the <h1> "专题", the topic feed-card list (cover,
// name, sub/blurb secondary line and hits/up/fav stats) and the empty state
// ("暂无专题") and the pager (total_pages > 1) — is fully server-rendered.
// The v11 app-bar back button (history.back()), the data-lang/data-aria-label
// i18n attributes, the pager jump box and the base.twig scripts are
// progressive enhancement driven by JavaScript and are intentionally absent
// here so the first screen stays readable and navigable without JavaScript.
//
// Unlike the kanju/lulu topic list (three-line wrappers over their generic
// list shell), the default theme topic list is a dedicated mobile feed. Its
// card stats differ from the generic content card: the eye/hits stat always
// renders, while the like/favourite block renders only when the data defines
// up/fav. TopicPublicService::formatListItem (the GET /api/topics list-item
// shape consumed by Topic::index) carries no `up` and no `fav`, so that block
// is normally absent on this page; the model still supports them (Up/Fav
// pointers) so an adapter-supplied shape renders the same block faithfully.
//
// The card link (url_topic) and cover URL (img_url) are resolved by the
// internal page API before rendering; this package only renders the values it
// receives (with a factory-default url_rule.topic fallback /topic/{id}.html).
package topicindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed topic_index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "topic_index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first) and the v11
// topic list-page strings.
const (
	// DefaultTitle is the v11 topic list title/h1 fallback (theme_lang
	// 'title_topic' / string_topic = "专题").
	DefaultTitle = "专题"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 topic feed empty-state placeholder
	// (string_topic_feed_empty).
	DefaultEmptyText = "暂无专题"
)

// Page is the typed model for the default theme 专题列表页 first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Keywords/Description/Canonical/Robots/Lang mirror the shared
// document-shell contract (internal/page) and the v11 base.twig essentials; the
// list-specific data lives in Items and Pager.
type Page struct {
	// SiteName is site.name, the <title> suffix and back/header brand.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11:
	// (seos.topic_name ?: "专题") + " - " + site.name). Empty falls back to
	// "{Heading} - {SiteName}".
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 seos.topic_key).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 seos.topic_des).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical: /topic or
	// /{lang}/topic + optional sorted query string).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Heading is the app-bar title and <h1> text (v11 string_topic = "专题").
	// Empty falls back to DefaultTitle.
	Heading string `json:"heading,omitempty"`

	// Items is the current page's topic feed cards (v11 items — the
	// GET /api/topics list-item shape, TopicPublicService::formatListItem).
	Items []Item `json:"items,omitempty"`
	// Pager is the topic list pagination (v11 pagination).
	Pager Pager `json:"pager,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one topic feed card in the list. It embeds the shared page.Item
// (Title = the topic name, URL = the resolved url_topic link) so the
// first-screen title/link semantics come from the existing model rather than a
// parallel copy, and adds the v11 topic feed-card display fields.
type Item struct {
	page.Item
	// ID is the topic id, used for the url_topic link fallback.
	ID int64 `json:"id,omitempty"`
	// Pic is the resolved cover image URL (v11 item.pic|img_url). Empty means
	// no cover is rendered (v11 `if item.pic`).
	Pic string `json:"pic,omitempty"`
	// Sub is the secondary line (v11 item.sub), falling back to Blurb.
	Sub string `json:"sub,omitempty"`
	// Blurb is the secondary-line fallback (v11 item.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Hits is the view count (v11 item.hits).
	Hits int64 `json:"hits,omitempty"`
	// Up is the like count (v11 item.up); nil means "not defined", matching the
	// v11 `item.up is defined` guard. The list API does not populate it.
	Up *int64 `json:"up,omitempty"`
	// Fav is the favourite count (v11 item.fav); nil means "not defined",
	// matching the v11 `item.fav is defined` guard. The list API does not
	// populate it.
	Fav *int64 `json:"fav,omitempty"`
}

// Pager is the topic list pagination (v11 pagination).
type Pager struct {
	// Page is the current page (1-based).
	Page int `json:"page,omitempty"`
	// TotalPages is the total number of pages.
	TotalPages int `json:"total_pages,omitempty"`
	// Total is the total number of topics (v11 pagination.total).
	Total int64 `json:"total,omitempty"`
	// Base is the page base path (v11 page_url prefix: "/topic", or
	// "/{lang}/topic" when lang differs from the site default language). Page
	// links are built as Base + "?page=N".
	Base string `json:"base,omitempty"`
}

// Render executes the default theme topic list template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}

// DocumentTitle returns the document <title> (v11 block title): Title
// (seos.topic_name, already combined with site.name by the server) when set,
// otherwise "{Heading} - {SiteName}", otherwise Heading alone.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	h := p.HeadingOr()
	if p.SiteName != "" {
		return h + " - " + p.SiteName
	}
	return h
}

// HeadingOr returns the app-bar title and <h1> text, falling back to
// DefaultTitle (v11 string_topic "专题").
func (p Page) HeadingOr() string {
	if p.Heading != "" {
		return p.Heading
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

// CardHref returns the card target: the API-resolved URL, else the
// factory-default url_topic(id) address, else "#". The url_topic default is the
// factory url_rule.topic shape /topic/{id}.html; a custom url_rule must be
// supplied by the internal page API via URL.
func (i Item) CardHref() string {
	if i.URL != "" {
		return i.URL
	}
	if i.ID > 0 {
		return DefaultTopicURL(i.ID)
	}
	return "#"
}

// Meta returns the secondary line (v11 `item.sub ?: item.blurb`), omitted when
// both are empty.
func (i Item) Meta() string {
	if i.Sub != "" {
		return i.Sub
	}
	return i.Blurb
}

// HasMeta reports whether the secondary line renders (v11
// `item.sub or item.blurb`).
func (i Item) HasMeta() bool { return i.Meta() != "" }

// HasUpFav reports whether the like/favourite stat block renders (v11
// `item.up is defined or item.fav is defined`).
func (i Item) HasUpFav() bool { return i.Up != nil || i.Fav != nil }

// UpVal returns the like count, defaulting to 0 (v11 `item.up|default(0)`).
func (i Item) UpVal() int64 {
	if i.Up != nil {
		return *i.Up
	}
	return 0
}

// FavVal returns the favourite count, defaulting to 0 (v11
// `item.fav|default(0)`).
func (i Item) FavVal() int64 {
	if i.Fav != nil {
		return *i.Fav
	}
	return 0
}

// DefaultTopicURL returns the factory-default url_rule.topic address:
// /topic/{id}.html.
func DefaultTopicURL(id int64) string {
	return "/topic/" + strconv.FormatInt(id, 10) + ".html"
}

// HasPages reports whether the pager renders (v11 pagination.total_pages > 1).
func (p Pager) HasPages() bool { return p.TotalPages > 1 }

// PrevPage returns the previous page number, clamped to >= 1.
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

// IsFirst reports whether the current page is the first page (v11 disables
// 首页/上一页 on page 1).
func (p Pager) IsFirst() bool { return p.Page <= 1 }

// IsLast reports whether the current page is the last page (v11 disables
// 下一页/尾页 on the last page).
func (p Pager) IsLast() bool { return p.Page >= p.TotalPages }

// PageURL builds a page link: Base + "?page=N" (v11 paging.page_url with
// __PAGE__ replaced).
func (p Pager) PageURL(n int) string {
	return p.Base + "?page=" + strconv.Itoa(n)
}

// PageURLPattern returns the pager's page_url template (v11 paging.page_url
// with the __PAGE__ placeholder intact), rendered on the data-page-url
// attribute for the pager's progressive-enhancement hook.
func (p Pager) PageURLPattern() string {
	return p.Base + "?page=__PAGE__"
}
