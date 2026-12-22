// Package website_detail renders the lulu (噜噜视频) theme website (网址导航)
// detail page (v11 theme/lulu/html/website/detail.twig) as a server-side,
// JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed detail model, the
// embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// v11's website detail page is only a thin override of the shared generic
// detail template: it sets page_title to T.t('pt_website_detail', lang)
// (网址详情) and inherits _generic/detail.twig verbatim, with _it resolved to
// the `website` variable passed by Website::show
// (app/web/controller/Website.php:70). That renders the generic detail card —
// document title, back bar, cover, h1 name, remarks badge, tags, area meta,
// blurb/sub intro and content — and does NOT render a related grid (Website::
// show passes no `related`) or any detail_extra block. That is the v11
// behaviour reproduced here (lulu website/detail.twig is 3 lines and overrides
// no block).
//
// Faithful to _generic/detail.twig (+ widget/cover_ratio.twig +
// layout/base.twig document-shell essentials): the document title and SEO
// metadata, the page title bar, the cover, the detail body are fully
// server-rendered. The theme's htmx fragment swapping, theme toggle and popup
// scripts are progressive enhancement and are intentionally absent here so the
// first screen stays readable and navigable without JavaScript.
//
// The website detail row (WebsitePublicService::webDetail) carries `name`,
// `pic`, `classes` (resolved class names), `area`, `remarks`, `blurb`, `sub`
// and `content`, but NO `pic_thumb`, NO `class` string and NO `year`. The
// generic detail template reads `_it.classes` (array) before `_it.class`, so
// the website detail tags come from Classes alone; the meta line is Area alone
// (the `year` slot is always empty). There is therefore no Class, PicThumb or
// Year field on the model, and no Related field (Website::show never passes
// `related`).
//
// Open Graph / Twitter social cards and JSON-LD structured data are
// intentionally omitted: v11 SocialMeta only emits them for the
// vod/art/topic/actor kinds (app/common/util/SocialMeta.php KINDS), and
// `website` is not one of them, so the website detail page renders no social
// cards or JSON-LD at all.
//
// Two deliberate, documented divergences from v11:
//
//  1. v11 renders website.content via `|raw` (trusted stored HTML); the Go
//     renderer escapes it so the no-JS first screen cannot inject markup.
//
//  2. Cover-ratio resolution (cover_ratio.twig → mac_type_cover(type_id)) is
//     owned by the D05 url_rule / type-cover service in the server module,
//     which this standalone ssr module cannot import. The page API therefore
//     pre-resolves the cover into CoverW/CoverH and leaves the raw TypeID on
//     the row for contract completeness.
package website_detail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_website_detail (zh-Hans) "网址详情".
	defaultPageTitle = "网址详情"
	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The poster
	// placeholder image lives under this prefix; the page API should emit the
	// same server-resolved path, this constant is the built-in fallback.
	defaultAssetBase = "/theme/lulu/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when the website
// has no usable poster image (v11 _generic/detail.twig asset('images/
// placeholder/poster-1.svg') resolved against the built-in lulu pack).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// Page is the typed model for the lulu website detail first screen. Every
// field that reaches the browser is escaped contextually by html/template
// except Website.Content, which is a documented, escaped divergence from v11's
// `|raw` (see the package comment).
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the website row and the resolved cover dimensions are produced
// by the internal page API before rendering (the SSR process never talks to
// business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 seo_ai.title). When empty, DocTitle
	// falls back to "{name} - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des,
	// resolved from the website seo_des/blurb/remarks or the site description).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key, resolved
	// from the website seo_key/tags or the site keywords).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the title-bar text (v11 page_title = T.t('pt_website_detail')
	// = "网址详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// CoverW/CoverH are the resolved cover aspect-ratio dimensions (v11
	// cover_ratio.twig → mac_type_cover(type_id)); when both are positive the
	// cover renders the v11 `aspect-ratio: W / H` style, otherwise no style.
	CoverW int `json:"cover_w,omitempty"`
	CoverH int `json:"cover_h,omitempty"`

	// Website is the website detail row consumed by _generic/detail.twig as
	// `_it` (v11 `website`).
	Website Website `json:"website"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Website is the website detail row consumed by _generic/detail.twig as `_it`
// (v11 `website`). It carries exactly the fields _generic/detail.twig reads
// for the website row; the website row has no pic_thumb, no `class` string and
// no `year`, so those slots are intentionally absent (see the package
// comment).
type Website struct {
	// ID is the website id (v11 website.id), carried for the wire contract.
	ID int64 `json:"id"`
	// TypeID is the website type id (v11 website.type_id); the page API
	// resolves it into CoverW/CoverH.
	TypeID int64 `json:"type_id,omitempty"`
	// Name is the website display name (v11 _name); it drives the <title>,
	// <h1> and the cover alt text. Empty falls back to "网址详情".
	Name string `json:"name,omitempty"`
	// Pic is the poster/screenshot (v11 _it.pic). The website row has no
	// pic_thumb, so this is the only poster source.
	Pic string `json:"pic,omitempty"`
	// Classes are the already-resolved tags (v11 _it.classes); the website
	// detail row has no `class` string, so Classes is the only tag source.
	Classes []string `json:"classes,omitempty"`
	// Area is the v11 _it.area meta component ("0"/empty are filtered out).
	Area string `json:"area,omitempty"`
	// Remarks is the corner badge (v11 _it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Blurb is the secondary intro line (v11 _it.blurb, wins over Sub).
	Blurb string `json:"blurb,omitempty"`
	// Sub is the secondary intro line fallback (v11 _it.sub).
	Sub string `json:"sub,omitempty"`
	// Content is the intro text (v11 _it.content); escaped on render (v11
	// uses |raw).
	Content string `json:"content,omitempty"`
}

// DocumentTitle returns the document <title> (v11 title block): the explicit
// Title (seo_ai.title) when set, otherwise "{name} - {site}" with name falling
// back to "网址详情". The website detail page sets no seo_seos override, so
// there is no seos_name suffix.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Website.Title()
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// BarTitle returns the page title-bar text (v11 page_title), defaulting to
// "网址详情".
func (p Page) BarTitle() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// CoverStyleAttr returns the resolved cover aspect-ratio style attribute value
// (v11 cover_ratio.twig `style_attr`), or "" when the dimensions are not both
// positive (no style attribute is rendered then). It is composed only from the
// numeric CoverW/CoverH dimensions, so it is returned as a template.CSS
// (trusted CSS) to avoid html/template's CSS-value escaping neutralizing the
// `/` in the `W / H` ratio.
func (p Page) CoverStyleAttr() template.CSS {
	if p.CoverW <= 0 || p.CoverH <= 0 {
		return ""
	}
	return template.CSS(fmt.Sprintf("aspect-ratio: %d / %d; --k-cover-ratio: %d / %d; height: auto;", p.CoverW, p.CoverH, p.CoverW, p.CoverH))
}

// PosterPlaceholder returns the placeholder poster asset URL (v11 asset() for
// poster-1.svg) used when the website has no usable image.
func (Page) PosterPlaceholder() string { return PlaceholderPoster }

// Title returns the website display name, falling back to v11's "网址详情".
func (w Website) Title() string {
	if w.Name != "" {
		return w.Name
	}
	return defaultPageTitle
}

// Poster returns the website poster URL (v11 `_pic = _it.pic`, the website row
// has no pic_thumb). An empty string makes the template render the server-side
// placeholder. There is no "no pic" sentinel check (the sentinel check is only
// applied by content_card.twig, not by _generic/detail.twig).
func (w Website) Poster() string {
	return w.Pic
}

// Tags returns the website tags (v11 `_tags`): Classes (the website detail row
// has no `class` string, so Classes is the only source).
func (w Website) Tags() []string {
	return w.Classes
}

// TagList returns up to 6 tags (v11 `_tags|slice(0, 6)`).
func (w Website) TagList() []string {
	return limitStrings(w.Tags(), 6)
}

// Meta returns the website meta line (v11 `_meta` block). The website row has
// no `year`, so the line is the non-empty area ("0"/empty filtered out).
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

// limitStrings truncates s to at most n leading elements (nil-safe, matches
// v11 slice semantics of returning the whole list when it is shorter than n).
func limitStrings(s []string, n int) []string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:n]
}

// Render executes the lulu website detail template into w. The language
// default is applied to a local copy so the embedded template can read it
// directly.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return detailTmpl.Execute(w, p)
}
