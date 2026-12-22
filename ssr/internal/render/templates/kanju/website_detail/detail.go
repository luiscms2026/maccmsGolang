// Package website_detail renders the kanju (看剧) theme website (friendly-link
// / navigation) detail page (v11 route `GET /website/{id}` → `Website::show` →
// theme/kanju/html/website/detail.twig) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 (theme/kanju/html/website/detail.twig): a three-line wrapper
// that only sets `page_title = T.t('pt_website_detail', lang)` ("网址详情") over
// the kanju generic detail shell `_generic/detail.twig`. The controller
// (app/web/controller/Website.php:79 `show()`) passes only `website`
// (WebsitePublicService::webDetail), so the visible body is exactly what
// `_it = website` provides: cover (pic), name (h1), remarks badge, class tags
// (≤6, from content_class), the year·area meta line (year is always empty for a
// website, so area alone), the blurb/sub line and the content. The generic
// shell's "相关结果" `related` grid is never populated (Website::show passes no
// related), so this slice has no related field — matching the lulu website
// detail precedent.
//
// The back bar href in v11 is `javascript:history.back()` (no back_href and no
// book _mod for website); the no-JS first screen instead renders the
// server-side website list address `/website`.
//
// Deliberate, documented divergence from v11: v11 renders `website.content`
// via `|raw` (trusted stored HTML); the Go renderer escapes it so the no-JS
// first screen cannot inject markup. Every other field is contextually escaped
// by html/template.
package website_detail

import (
	"embed"
	"html/template"
	"io"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// defaultLang is the v11 lang.default factory value.
	defaultLang = "zh-Hans"
	// defaultBarTitle is T.t('pt_website_detail', 'zh-Hans') — the back-bar
	// title ("网址详情"), also the h1 fallback when the website name is empty.
	defaultBarTitle = "网址详情"
	// defaultBackHref is the no-JS adaptation of the v11
	// `javascript:history.back()` back target: the website list page.
	defaultBackHref = "/website"
	// maxTags is the v11 `_tags|slice(0, 6)` cap on rendered tags.
	maxTags = 6
	// PlaceholderPoster is the built-in kanju placeholder poster asset path.
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// Page is the typed model for the kanju website detail first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the site name used as the <title> suffix (v11
	// `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is an optional resolved document <title> override; when empty the
	// template falls back to "{name} - {site.name}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta, resolved from
	// website.seo_des/blurb/content and the site fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta, resolved from
	// website.seo_key/tags and the site fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, url_rule.website).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for the languages in which the
	// website has a non-empty name translation (v11 page.alternates from
	// WebsitePublicService::translatedLangs).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Website is the website entity rendered as the generic detail `_it`.
	Website Website `json:"website"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the detail body.
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Website is the website entity rendered on the detail page. It carries the
// fields _generic/detail.twig reads: name, pic, classes (tags), area (meta),
// remarks, blurb/sub and content. The website detail row has no `pic_thumb`
// and no `class` string, so pic and classes are the only cover/tag sources.
type Website struct {
	ID   int64  `json:"id"`
	Name string `json:"name,omitempty"`
	Pic  string `json:"pic,omitempty"`
	// Classes are the resolved class tags (v11 _it.classes, from content_class).
	Classes []string `json:"classes,omitempty"`
	// Area is the meta line (v11 _it.area; the website has no year). "0" and
	// empty are filtered out.
	Area string `json:"area,omitempty"`
	// Remarks is the corner badge (v11 _it.remarks); empty hides the tag.
	Remarks string `json:"remarks,omitempty"`
	// Blurb is the secondary intro line, rendered as escaped plain text; Sub is
	// the fallback (v11 `_it.blurb|default(_it.sub)`).
	Blurb string `json:"blurb,omitempty"`
	Sub   string `json:"sub,omitempty"`
	// Content is the website body text (v11 website.content); escaped on render.
	Content string `json:"content,omitempty"`
}

// LangOr returns Lang, falling back to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// NameOrBar returns the website name, falling back to "网址详情" when empty
// (v11 `_title` is the name when non-empty, else the page-bar title).
func (p Page) NameOrBar() string { return p.Website.Title() }

// DocTitle returns the document <title>: the explicit Title when set, else
// "{name} - {site.name}", else the bare title.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := p.NameOrBar()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// Poster returns the cover image (v11 `_pic = _it.pic|default(_it.pic_thumb)`
// with no pic_thumb on website, so pic only).
func (p Page) Poster() string { return p.Website.Pic }

// Tags returns the class tags (v11 `_tags`): Classes (the website detail row
// has no `class` string, so Classes is the only source).
func (w Website) Tags() []string { return w.Classes }

// TagList returns up to maxTags (6) tags (v11 `_tags|slice(0, 6)`).
func (w Website) TagList() []string {
	return limitStrings(w.Tags(), maxTags)
}

// Meta returns the website meta line (v11 `_meta`): the non-empty area ("0"
// and empty filtered out); the website has no year.
func (w Website) Meta() string {
	if w.Area != "" && w.Area != "0" {
		return w.Area
	}
	return ""
}

// Subtext returns the secondary intro line (v11 `_it.blurb|default(_it.sub)`).
func (w Website) Subtext() string {
	if w.Blurb != "" {
		return w.Blurb
	}
	return w.Sub
}

// BackHref returns the back-link target (/website).
func (Page) BackHref() string { return defaultBackHref }

// Title returns the website display name, falling back to "网址详情".
func (w Website) Title() string {
	if w.Name != "" {
		return w.Name
	}
	return defaultBarTitle
}

// limitStrings truncates s to at most n leading elements (nil-safe, matching
// v11 slice semantics of returning the whole list when shorter than n).
func limitStrings(s []string, n int) []string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:n]
}

// Render executes the kanju website detail template into w. The language
// default is applied to a local copy so the embedded template can read it
// directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return detailTmpl.Execute(w, p)
}
