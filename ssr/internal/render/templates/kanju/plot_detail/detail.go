// Package plot_detail renders the kanju (看剧) theme plot (episode-guide)
// detail page (v11 theme/kanju/html/plot/detail.twig) as a server-side,
// JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/plot/detail.twig, which is 5 lines and
// overrides no block): the template only sets page_title =
// T.t('pt_plot_detail', lang) ("剧情详情") and item = vod, then inherits
// kanju/html/_generic/detail.twig verbatim. Unlike the default theme (whose
// plot/detail.twig renders an explicit plot list), the kanju theme renders the
// generic detail card — document title, back bar, cover, h1 name, remarks
// badge, tags (≤6), year·area meta, blurb/sub intro and content — and does NOT
// render the episode list (vod.plots), a related grid or a detail_extra block.
// That is the v11 behaviour reproduced here.
//
// Faithful to _generic/detail.twig (+ widget/cover_ratio.twig +
// widget/i18n.twig + layout/base.twig document-shell essentials): the document
// title and SEO metadata, the page title bar, the cover, the detail body and
// the related grid are fully server-rendered. The theme's htmx fragment
// swapping, rail/tabbar, theme toggle and app scripts are progressive
// enhancement and are intentionally absent here so the first screen stays
// readable and navigable without JavaScript (05-ssr.md's no-JS first-screen
// requirement).
//
// The generic detail template renders the related grid only when its `related`
// variable is populated. v11's Plot controller (app/web/controller/Plot.php
// ::show) passes `module`/`vod`/`type` and never `related`, so the kanju plot
// detail page renders no related grid in practice — there is therefore no
// Related field on the model (same decision the sibling lulu plot-detail slice
// takes).
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html without recursing subdirectories), so
// the internal page API must render through this package directly — that
// wiring is pending integration (待联调). It does not touch any public
// template, registry, route or shared model.
//
// Three deliberate, documented divergences from v11:
//
//  1. v11 renders vod.content via `|raw` (trusted stored HTML); the Go
//     renderer escapes it so the no-JS first screen cannot inject markup.
//
//  2. Cover-ratio resolution (cover_ratio.twig → mac_type_cover(type_id)) is
//     owned by the D05 url_rule / type-cover service in the server module,
//     which this standalone ssr module cannot import. The page API therefore
//     pre-resolves the cover into CoverW/CoverH and leaves the raw TypeID on
//     the row for contract completeness.
//
//  3. v11 _generic/detail.twig's back href is `javascript:history.back()`;
//     that requires JavaScript, so the first screen instead renders the
//     server-side plot list address /plot (same adaptation the actor_detail
//     slice makes for /actor).
//
// JSON-LD structured data is intentionally omitted: D05 domain note H.3 marks
// whether structured data must land this round as a pending author decision.
package plot_detail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_plot_detail (zh-Hans) "剧情详情".
	defaultPageTitle = "剧情详情"
	// defaultBackLabel is v11 i18n page_back (zh-Hans) "返回", the back-link
	// aria-label (v11 _generic/detail.twig header bar).
	defaultBackLabel = "返回"
	// defaultBackHref is the no-JS adaptation of the v11
	// `javascript:history.back()` back target: the plot list page /plot
	// (route.php:84 `Route::get('plot', 'Plot/index')`).
	defaultBackHref = "/plot"
	// maxTags is the v11 `_tags|slice(0, 6)` cap on rendered tags.
	maxTags = 6
)

// PlaceholderPoster is the placeholder poster asset rendered when the vod has
// no usable poster image (v11 _generic/detail.twig asset('images/placeholder/
// poster-1.svg') resolved against the built-in kanju pack; the public asset
// lives at public/theme/kanju/asset/images/placeholder/poster-1.svg).
const PlaceholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"

// Page is the typed model for the kanju plot detail first screen. Every field
// that reaches the browser is escaped contextually by html/template except
// Vod.Content, which is a documented, escaped divergence from v11's `|raw`
// (see the package comment).
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the vod row and the resolved cover dimensions are produced by
// the internal page API before rendering (the SSR process never talks to
// business storage).
type Page struct {
	// SiteName is the site name used as the <title> suffix fallback
	// (v11 site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> override (v11 seo_ai.title). When empty,
	// DocumentTitle falls back to "{name} - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the title-bar text (v11 page_title = T.t('pt_plot_detail')
	// = "剧情详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// CoverW/CoverH are the resolved cover aspect-ratio dimensions (v11
	// cover_ratio.twig → mac_type_cover(type_id)); when both are positive the
	// cover renders the v11 `aspect-ratio: W / H` style, otherwise no style.
	CoverW int `json:"cover_w,omitempty"`
	CoverH int `json:"cover_h,omitempty"`

	// Vod is the vod detail row consumed by _generic/detail.twig as `_it`.
	Vod Vod `json:"vod"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Vod is the vod detail row consumed by _generic/detail.twig as `_it` (v11
// `item = vod`). It carries exactly the fields _generic/detail.twig reads for
// the vod row; the episode list (vod.plots) is never read by the kanju plot
// detail page.
type Vod struct {
	// ID is the vod id (v11 vod.id), carried for the wire contract.
	ID int64 `json:"id"`
	// TypeID is the vod type id (v11 vod.type_id); the page API resolves it
	// into CoverW/CoverH.
	TypeID int64 `json:"type_id,omitempty"`
	// Name is the vod display name (v11 _name); it drives the <title>, <h1>
	// and document title. Empty falls back to "剧情详情".
	Name string `json:"name,omitempty"`
	// Pic is the poster (v11 _it.pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback (v11 _it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Class is the fallback tag source (v11 _it.class), a comma-separated
	// string split verbatim (no trim) when Classes is empty.
	Class string `json:"class,omitempty"`
	// Classes are the already-resolved tags (v11 _it.classes); they win over
	// Class exactly like the Twig `classes|length` guard.
	Classes []string `json:"classes,omitempty"`
	// Year is the v11 _it.year meta component ("0"/empty are filtered out).
	Year string `json:"year,omitempty"`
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
// back to "剧情详情".
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Vod.Title()
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// BarTitle returns the page title-bar text (v11 page_title), defaulting to
// "剧情详情".
func (p Page) BarTitle() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// BackLabel returns the back-link aria-label (v11 page_back "返回").
func (Page) BackLabel() string { return defaultBackLabel }

// BackHref returns the back-link target (no-JS adaptation of v11's
// `javascript:history.back()`): the plot list page /plot.
func (Page) BackHref() string { return defaultBackHref }

// LangOr returns Lang, falling back to the v11 default "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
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
// poster-1.svg) used when the vod has no usable image.
func (Page) PosterPlaceholder() string { return PlaceholderPoster }

// Title returns the vod display name, falling back to v11's "剧情详情".
func (v Vod) Title() string {
	if v.Name != "" {
		return v.Name
	}
	return defaultPageTitle
}

// Poster returns the vod poster URL: pic, else pic_thumb, else "" (the
// template then renders the server-side placeholder). It mirrors the generic
// detail template's `_pic = _it.pic|default(_it.pic_thumb)`.
func (v Vod) Poster() string {
	if v.Pic != "" {
		return v.Pic
	}
	return v.PicThumb
}

// Tags returns the vod tags (v11 `_tags`): Classes when non-empty, otherwise
// Class split by comma verbatim (no trim, matching Twig's `split(',')`).
func (v Vod) Tags() []string {
	if len(v.Classes) > 0 {
		return v.Classes
	}
	if v.Class != "" {
		return strings.Split(v.Class, ",")
	}
	return nil
}

// TagList returns up to 6 tags (v11 `_tags|slice(0, 6)`).
func (v Vod) TagList() []string {
	tags := v.Tags()
	if len(tags) <= maxTags {
		return tags
	}
	return tags[:maxTags]
}

// Meta joins the non-empty year and area with " · " (v11 `_meta` block,
// filtering empty/"0" values).
func (v Vod) Meta() string {
	var parts []string
	if v.Year != "" && v.Year != "0" {
		parts = append(parts, v.Year)
	}
	if v.Area != "" && v.Area != "0" {
		parts = append(parts, v.Area)
	}
	return strings.Join(parts, " · ")
}

// Subtext returns the secondary intro line (v11 `_it.blurb|default(_it.sub)`).
func (v Vod) Subtext() string {
	if v.Blurb != "" {
		return v.Blurb
	}
	return v.Sub
}

// Render executes the kanju plot detail template into w. The language default
// is applied to a local copy so the embedded template can read it directly.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return detailTmpl.Execute(w, p)
}
