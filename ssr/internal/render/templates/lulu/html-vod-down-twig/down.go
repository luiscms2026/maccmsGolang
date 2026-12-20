// Package voddown renders the lulu (噜噜视频) theme vod download page first
// screen (GET /down/{id}/{sid}/{nid} and GET /:lang/down/{id}/{sid}/{nid},
// v11 `Down::show` → `ThemeRenderer::render('vod/down', ...)`,
// `theme/lulu/html/vod/down.twig`) as a server-side, JavaScript-free first
// screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into templates/lulu/*),
// so the internal page API must render this page through this package directly
// — that wiring is pending integration (待联调). It does not touch any public
// template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/vod/down.twig — a three-line template that
// extends lulu/html/_generic/detail.twig and sets
// page_title = T.t('pt_vod_detail', lang) = "视频详情" in zh-Hans): the first
// screen — the document shell (<title> "{视频详情} - {site}", SEO
// description/keywords resolved by seo_meta.twig from the vod row falling back
// to the site config, canonical `/down/{id}/{sid}/{nid}` + hreflang
// alternates), the k-page back bar, and the generic detail card — is fully
// server-rendered and readable without JavaScript.
//
// The critical v11 fidelity point is that `Down::show`
// (app/web/controller/Down.php:64) passes `vod`/`source`/`episode`/`prev`/
// `next`/`down_gate` but never `item`; unlike the lulu plot detail template
// (which sets `{% set item = vod|default({}) %}`), down.twig sets no item. The
// generic detail template resolves its row from `item|detail|art|manga|topic|
// actor|role|live|website`, none of which the down page supplies, so the row
// is empty: the detail card renders the page-title bar "视频详情", the
// placeholder poster, and an <h1> "视频详情" with no remarks badge, tags,
// year·area meta, blurb/sub intro, content or related grid. The download
// payload (`source` download lines, `episode`, `prev`/`next` navigation and
// `down_gate` closed/locked/embed) is NOT rendered — unlike the default theme's
// down.twig, the lulu theme carries no download-url list, no episode
// navigation and no down_gate panel. This is reproduced verbatim per B02 按
// v11 现状复现; the un-rendered download list is a known lulu theme behaviour,
// listed here rather than silently "fixed".
//
// The og:/twitter: social-meta surface that v11's base seo_meta.twig emits for
// a named vod (`social_meta('vod', name, desc, pic)`) IS reproduced: the down
// page passes a full public `vod` row (with name/pic), and seo_meta.twig reads
// `vod` (not the empty generic-detail item), so og:type=video.other,
// og:title/og:image from vod.name/vod.pic, and the matching twitter card are
// emitted even though the generic detail body does not render the vod. This
// mirrors the integrated sibling lulu down/downer slice.
//
// Two deliberate, documented divergences from v11:
//
//  1. The back bar renders the accessible text label "返回" (v11 page_back)
//     instead of the chevronL icon. This matches the established convention of
//     the sibling _generic/detail.twig slices (copyright, plot detail, actor
//     detail, down/downer) and keeps the no-JS first screen readable; the
//     aria-label stays "返回" and the `data-k-safe-back` attribute is
//     preserved.
//
//  2. URL/canonical generation is owned by the D05 url_rule service in the
//     server module, which this standalone ssr module cannot import. The page
//     API therefore pre-resolves Canonical/Alternates (v11 page.canonical =
//     `/down/{id}/{sid}/{nid}`, alternates over the vod's translated
//     languages) and leaves them as strings.
//
// JSON-LD structured data is intentionally omitted: D05 domain note H.3 marks
// whether structured data must land this round as a pending author decision.
//
// Caching: v11 `Down::show` wraps the render in `PageCacheGate` for anonymous
// viewers when the vod has no view/download password (`vod_pages=["down"]`);
// logged-in viewers are never read/written from page cache (download URLs vary
// by purchase/member group and a download record is written). The integrator
// should key that cache by identity exactly like the Play controller; the HTML
// itself carries no robots meta by default because the lulu stub never
// overrides the base meta block (unlike the default theme).
//
// v11 route: GET /down/:id/:sid/:nid and GET /:lang/down/:id/:sid/:nid ->
// Down::show (app/web/route/route.php:115-116, app/web/controller/Down.php:64,
// docs/reference/raw/page-matrix.tsv 169/172「lulu /down/:id/:sid/:nid」).
package voddown

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_vod_detail (zh-Hans) "视频详情", the
	// page_title the lulu vod down stub sets.
	defaultPageTitle = "视频详情"
	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The poster
	// placeholder image lives under this prefix; the page API should emit the
	// same server-resolved path, this constant is the built-in fallback.
	defaultAssetBase = "/theme/lulu/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when the empty
// down row has no usable image (v11 _generic/detail.twig
// asset('images/placeholder/poster-1.svg') resolved against the built-in lulu
// pack).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

//go:embed down.html
var downFS embed.FS

// downTmpl parses the embedded template; ParseFS names it by its base name
// ("down.html"), the name the shared renderer must dispatch to once the embed
// glob includes templates/lulu/html-vod-down-twig/*.
var downTmpl = template.Must(template.ParseFS(downFS, "down.html"))

// Alternate is one hreflang alternate link (v11 page.alternates {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Vod is the resolved vod row consumed by seo_meta.twig for this page. Only
// the fields the page metadata actually reads are kept.
type Vod struct {
	// ID is the vod id (v11 vod.id), carried for the wire contract.
	ID int64 `json:"id"`
	// Name is the vod title (v11 vod.name), used for og:title / twitter:title.
	Name string `json:"name,omitempty"`
	// Pic is the poster (v11 vod.pic), used for og:image / twitter:image.
	Pic string `json:"pic,omitempty"`
	// PicThumb is the poster thumbnail fallback (v11 vod.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
}

// Page is the typed model for the lulu theme vod download first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates) are produced by the internal page API before rendering (the SSR
// process never talks to business storage). PageTitle defaults to the v11
// zh-Hans value ("视频详情") on Render.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11 seo_ai.title). When empty,
	// DocumentTitle falls back to "{PageTitle} - {SiteName}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig
	// resolution from the vod row, site description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig resolution
	// from the vod row, site keywords fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /down/{id}/{sid}/
	// {nid} or /{lang}/down/{id}/{sid}/{nid}).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive. The v11 lulu down stub renders none
	// (it never overrides the base meta block), so this is normally empty; it
	// is carried for wire parity with the sibling lulu slices and rendered
	// only when non-empty.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates over the
	// vod's translated languages).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the k-page bar title and <h1> text (v11 page_title =
	// T.t('pt_vod_detail', lang) = "视频详情" in zh-Hans); empty defaults to
	// "视频详情".
	PageTitle string `json:"page_title,omitempty"`

	// Vod is the resolved public vod row. The generic detail body does not
	// render it (v11 _generic/detail.twig reads item/detail/…, not vod), but
	// it drives the video.other social meta (og:title / og:image) exactly like
	// seo_meta.twig reads vod.name / vod.pic.
	Vod Vod `json:"vod"`

	// Error is the optional server-side error state. When non-empty the
	// normal empty-state shell is replaced by a single escaped, role=alert
	// notice, so the integrator can render a friendly first screen for a
	// failed down-page render instead of a bare HTTP error. The shared SSR
	// handler's own 4xx/5xx error page is separate; this field is for a page
	// the internal API resolves but cannot render (for example a transient
	// dependency failure).
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "视频详情" (v11
// pt_vod_detail).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 detail.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "视频详情" when empty).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitleOr()
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// HasError reports whether the whole-page error state should render instead of
// the normal empty-state shell.
func (p Page) HasError() bool { return p.Error != "" }

// PosterPlaceholder returns the placeholder poster asset URL (v11 asset() for
// poster-1.svg) rendered by the empty-item cover.
func (Page) PosterPlaceholder() string { return PlaceholderPoster }

// Poster returns the vod poster URL for the social meta: pic, else pic_thumb,
// else "" (seo_meta.twig reads pic; pic_thumb is kept as the sibling lulu
// packages' fallback).
func (v Vod) Poster() string {
	if v.Pic != "" {
		return v.Pic
	}
	return v.PicThumb
}

// Render executes the lulu vod download template into w. Defaults are applied
// to a local copy (language and page title) so the embedded template can read
// fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return downTmpl.Execute(w, p)
}
