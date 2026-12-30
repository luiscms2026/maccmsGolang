// Package lulu renders the lulu (噜噜视频) theme homepage as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed homepage
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/lulu/html/index/index.twig + widget/top_nav.twig +
// widget/bottom_tabbar.twig): the first screen (title, navigation, section
// rails and their items) is fully server-rendered. The theme's FOUC/theme
// toggle and i18n-routing inline scripts are progressive enhancement and are
// intentionally absent here so the first screen stays readable without JS.
package lulu

import (
	"embed"
	"html/template"
	"io"
)

//go:embed home.html
var homeFS embed.FS

var homeTmpl = template.Must(template.ParseFS(homeFS, "home.html"))

// HomePage is the typed model for the lulu theme homepage first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type HomePage struct {
	Keywords           string        `json:"-"`
	ChannelNav         template.HTML `json:"-"`
	Prev, Next, Prefix string        `json:"-"`
	// SiteName is the brand/site name shown in the header brand and used as the
	// <title> fallback (v11: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty it falls back to SiteName.
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta index_des).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// LiveEnabled is the lulu 直播 navigation switch (issue #2322).
	//
	// v11: LuluThemePlugin.live_enabled defaults to true and only controls
	// whether the 直播 entry appears in the theme navigation; /live and
	// /live/:id stay routable regardless. A nil pointer means "not configured"
	// and, matching the Twig guard "lulu_live_enabled is not defined or
	// lulu_live_enabled", the entry is shown. Use LiveOn/LiveOff to set an
	// explicit value, or LiveShown to read the resolved value.
	LiveEnabled *bool `json:"live_enabled,omitempty"`

	// Channels are the header channel navigation entries (video categories).
	Channels []NavItem `json:"channels,omitempty"`

	// Sections are the home content rails rendered in order (series/hot/today/
	// movie/short in v11, resolved server-side into title + more link + items).
	Sections []Section `json:"sections,omitempty"`
}

// NavItem is one header channel link.
type NavItem struct {
	Name string `json:"name"`
	Href string `json:"href"`
}

// Section is one home content rail: a title, an optional "更多" link and a
// server-rendered item list.
type Section struct {
	Title string `json:"title"`
	// MoreHref, when non-empty, renders a "更多" link (v11 lulu-sec__more).
	MoreHref string `json:"more_href,omitempty"`
	Items    []Item `json:"items,omitempty"`
}

// Item is one entry in a section list.
type Item struct {
	Pic   string `json:"-"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

// LiveShown reports whether the 直播 navigation entry must be rendered.
// A nil LiveEnabled means "not configured" and defaults to shown, matching the
// v11 live_enabled default of true.
func (p HomePage) LiveShown() bool {
	return p.LiveEnabled == nil || *p.LiveEnabled
}

// LiveOn returns a non-nil pointer to true (直播 entry shown).
func LiveOn() *bool { b := true; return &b }

// LiveOff returns a non-nil pointer to false (直播 entry hidden).
func LiveOff() *bool { b := false; return &b }

// Render executes the lulu homepage template into w.
func Render(w io.Writer, p HomePage) error {
	return homeTmpl.Execute(w, p)
}
