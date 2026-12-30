// Package searchhub renders the default theme 搜索中心/搜索落地页
// (`GET /search/hub` and `GET /:lang/search/hub`, v11 Search::hub()) as a
// server-rendered, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed search
// landing page model, the embedded html/template and the render entrypoint. It
// is not wired into the shared render package (render.Render drives the
// minimal page.Model against templates/*.html), so the internal page API must
// render through this package directly — that wiring is pending integration
// (待联调). It touches no public template, registry, route, menu or shared
// model.
//
// Faithful to v11 (theme/default/html/vod/search_hub.twig + widget/search_meta
// .twig): the first screen — the document shell, the SEO title
// (title_search「搜索」- site.name), keywords/description meta, canonical, the
// GET search form (wd input +「问AI」checkbox + 搜索 button), the hidden
// 搜索历史 section and the 热词 chips — is fully server-rendered and readable
// without JavaScript. The only JavaScript is progressive enhancement: the
// `#searchHubHistory` section is populated by search-history.js from local
// storage, and the「问AI」checkbox submit override is bound by search-hub.js,
// which is emitted only when ask_ai is present (v11 `{% if ask_ai %}`).
//
// Empty state: with no hot words the `.search-hub-hot` rail is omitted (v11
// `{% if hot_words %}`); the form still renders. Error state (search disabled
// → 404/403) is thrown by the v11 controller (`Search::hub()` → HttpException),
// so it is handled by the SSR handler's reject/controlledError path — the
// template renders no extra error state that v11 does not have.
package searchhub

import (
	"embed"
	"html/template"
	"io"
)

//go:embed search_hub.html
var hubFS embed.FS

var hubTmpl = template.Must(template.ParseFS(hubFS, "search_hub.html"))

// SearchHubPage is the typed model for the default theme search landing page
// first screen. Every field that reaches the browser is escaped contextually
// by html/template. The shell SEO fields mirror ssr/internal/page.Model's SEO
// semantics and are produced by the frontend internal page API on a "miss";
// this package never talks to business storage itself.
type SearchHubPage struct {
	// SiteName is site.name, used as the <title> suffix fallback.
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 title_search「搜索」- site.name).
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/search_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 seo_search_desc).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// SearchAction is the GET search form action (v11 action="/search" with
	// the language/install-dir prefix applied by the internal page API).
	SearchAction string `json:"search_action,omitempty"`
	// Placeholder is the wd input placeholder copy (v11 搜索影片、文章、漫画).
	Placeholder string `json:"placeholder,omitempty"`
	// SubmitLabel is the submit button copy (v11 string_search「搜索」).
	SubmitLabel string `json:"submit_label,omitempty"`

	// AskAI is the「问AI」entry (v11 ask_ai = {url, label}), present only when
	// ai_search.enabled; zero value means the entry is absent.
	AskAI AskAI `json:"ask_ai,omitempty"`

	// HotWords are the server-rendered hot search words (v11 hot_words).
	HotWords []HotWord `json:"hot_words,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// AskAI is the「问AI」entry payload (v11 ask_ai). URL is the AI chat link with
// the same language prefix as the page (v11 `/ai-chat` or `/:lang/ai-chat`);
// Label is the `search_hub.ui_ask_ai` copy shown next to the checkbox.
type AskAI struct {
	URL   string `json:"url,omitempty"`
	Label string `json:"label,omitempty"`
}

// HotWord is one server-rendered hot search word chip (v11 hot_words entry).
type HotWord struct {
	// Keyword is the display text (v11 w.keyword, escaped in text context).
	Keyword string `json:"keyword,omitempty"`
	// Href is the ready-made search URL (`/search?wd=<urlencoded keyword>`)
	// built by the internal page API.
	Href string `json:"href,omitempty"`
}

// LangOr returns the <html lang>, defaulting to zh-Hans (the project default).
func (p SearchHubPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// TitleOr returns the document title, falling back to the v11 default
// (`title_search「搜索」- site.name`) so no dangling " - " is emitted when the
// site name is empty.
func (p SearchHubPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return "搜索 - " + p.SiteName
	}
	return "搜索"
}

// SearchActionOr returns the search form action, defaulting to the v11
// hardcoded "/search".
func (p SearchHubPage) SearchActionOr() string {
	if p.SearchAction != "" {
		return p.SearchAction
	}
	return "/search"
}

// PlaceholderOr returns the wd input placeholder, defaulting to the v11 copy
// 搜索影片、文章、漫画.
func (p SearchHubPage) PlaceholderOr() string {
	if p.Placeholder != "" {
		return p.Placeholder
	}
	return "搜索影片、文章、漫画"
}

// SubmitLabelOr returns the submit button label, defaulting to the v11
// string_search「搜索」.
func (p SearchHubPage) SubmitLabelOr() string {
	if p.SubmitLabel != "" {
		return p.SubmitLabel
	}
	return "搜索"
}

// HasAskAI reports whether the「问AI」entry is present (v11 `{% if ask_ai %}`):
// any of url/label set means the controller passed a non-null ask_ai array.
func (p SearchHubPage) HasAskAI() bool {
	return p.AskAI.URL != "" || p.AskAI.Label != ""
}

// Render executes the default theme search landing page template into w.
func Render(w io.Writer, p SearchHubPage) error {
	return hubTmpl.Execute(w, p)
}
