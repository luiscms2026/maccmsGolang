// Package art_detail renders the kanju (看剧) theme article detail page as a
// server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/art/detail.twig + _generic/detail.twig +
// widget/content_card.twig + widget/i18n.twig): art/detail.twig only sets
// page_title=T.t('art_detail'), page_mod/card_module=art and back_href=/art,
// then reuses the generic detail shell (the book cover at 2/3 aspect ratio,
// the title/remarks/tags/blurb body and the optional "related" grid) and adds
// the article-specific 开始阅读 CTA plus the server-rendered 目录 (table of
// contents) with chapter links. The first screen — document title/SEO meta,
// the back bar, the cover, the title and blurb, the read-start button and the
// chapter list — is fully server-rendered. The theme's interactive behaviour
// (htmx fragment swaps, rail/tabbar, theme toggle, progress restore) is
// progressive enhancement and is intentionally absent here so the first screen
// stays readable and navigable without JavaScript.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// Two deliberate, documented divergences from v11:
//
//  1. The article body (`_it.content`) is not rendered: ArtPublicService's web
//     detail shape never populates a `content` field on the art object (the
//     page bodies live under the internal `_page_bodies` key and are only
//     exposed through the separate read page /art/{id}/{page}), so the
//     `k-detail__content` slot is empty in v11 as well and is omitted here.
//
//  2. URL generation is owned by the D05 url_rule service in the server module
//     (server/service/ssr/urlrule), which this standalone ssr module cannot
//     import. The detail page's canonical arrives pre-resolved (url_rule.art,
//     factory default /art/{id}.html); the chapter/read links are the fixed
//     native read route /art/{id}/{page} (v11 Art::page — no url_rule template
//     exists for "detail + page suffix", per the Art controller doc), so they
//     are built from the art id exactly like v11's `'/art/' ~ art.id ~ '/' ~
//     p.page`.
//
// The model reuses the server-side article model (server/service/catalog/art:
// Art, Detail, PageBody). Because the SSR module and the server module are
// separate Go modules, this package re-declares the render-half of that model
// instead of importing it; the integrator maps art.Detail (plus the public-read
// enrichments: classes from D03 content_class, the resolved tags, and the
// related cards from the generic detail shell) straight into DetailPage.
package art_detail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(i18n.New("detail.html", "kanju").Funcs(template.FuncMap{"localizedCard": func(item Item, lang string) any {
	return struct {
		Item
		Lang string
	}{item, lang}
}}).ParseFS(detailFS, "detail.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultBarTitle is T.t('art_detail', 'zh-Hans') — the page-bar title
	// ("文章详情"), also the h1 fallback when the article name is empty.
	DefaultBarTitle = "文章详情"
	// DefaultReadStart is T.t('read_start', 'zh-Hans') ("开始阅读").
	DefaultReadStart = "开始阅读"
	// DefaultTocTitle is T.t('read_toc', 'zh-Hans') ("目录").
	DefaultTocTitle = "目录"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') ("返回").
	DefaultBackLabel = "返回"
	// DefaultRelatedTitle is T.t('ais_related', 'zh-Hans') ("相关结果").
	DefaultRelatedTitle = "相关结果"
	// DefaultChapterTitleFmt is T.t('read_chapter_n', 'zh-Hans') with {n}
	// replaced by the page number ("第%d章").
	DefaultChapterTitleFmt = "第%d章"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when the article has no poster. The real asset URL is theme-pack
	// dependent and is resolved by the internal page API (待联调).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
	// BackHref is the fixed literal back link of the art detail page
	// (v11 `back_href = '/art'`).
	BackHref = "/art"
	// MaxTags is the v11 `_tags|slice(0, 6)` cap on rendered tags.
	MaxTags = 6
	// MaxRelated is the v11 `_rel|slice(0, 12)` cap on rendered related cards.
	MaxRelated = 12
)

// DetailPage is the typed model for the kanju theme art detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page); the detail-specific data lives in Art, and
// the optional related cards in Related. The internal page API is expected to
// populate Description/Keywords (seo_meta: seo_ai, else art.seo_des/seo_key,
// else the site defaults) and the canonical (url_rule.art) before returning
// this model; Related is the generic-detail "相关结果" grid, which
// ArtPublicService does not populate for the art detail page (it stays empty).
type DetailPage struct {
	// SiteName is the site.name used as the <title> suffix fallback.
	SiteName string `json:"site_name,omitempty"`
	// Title is an optional resolved document <title> override; when empty the
	// template falls back to "{name} - {site.name}" (v11 title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, url_rule.art).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for the languages in which the
	// article has a non-empty name translation (v11 page.alternates from
	// ArtPublicService::translatedLangs).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Art is the article entity rendered on the detail page.
	Art Art `json:"art"`

	// Related is the "相关结果" card grid (v11 generic detail `related`).
	// It stays empty for the art detail page (v11 ArtPublicService does not
	// populate it); the section renders only when non-empty.
	Related []Item `json:"related,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// LangOr returns Lang, falling back to DefaultLang.
func (p DetailPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// NameOrBar returns the article name, falling back to the page-bar title when
// empty (v11 `_title` is the name when non-empty, else the page-bar title).
func (p DetailPage) NameOrBar() string {
	if p.Art.Name != "" {
		return p.Art.Name
	}
	return i18n.T("kanju", "art_detail", p.Lang, DefaultBarTitle)
}

// DocTitle returns the document <title>: the explicit Title when set, else
// "{name} - {site.name}" (v11 `{{ _title }} - {{ site.name }}`), else the bare
// title.
func (p DetailPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := p.NameOrBar()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// Poster returns the cover image: Pic, else PicThumb (v11
// `_pic = _it.pic|default(_it.pic_thumb)`).
func (p DetailPage) Poster() string {
	if p.Art.Pic != "" {
		return p.Art.Pic
	}
	return p.Art.PicThumb
}

// BlurbOr returns the sub-line text: Blurb, else Sub (v11
// `_it.blurb|default(_it.sub)`).
func (p DetailPage) BlurbOr() string {
	if p.Art.Blurb != "" {
		return p.Art.Blurb
	}
	return p.Art.Sub
}

// Tags returns the resolved tag list capped at MaxTags (v11 `_tags|slice(0,
// 6)`): the Classes array when non-empty, else the comma-split Class string.
func (p DetailPage) Tags() []string {
	var raw []string
	if len(p.Art.Classes) > 0 {
		raw = p.Art.Classes
	} else if p.Art.Class != "" {
		for _, s := range strings.Split(p.Art.Class, ",") {
			raw = append(raw, strings.TrimSpace(s))
		}
	}
	if len(raw) > MaxTags {
		raw = raw[:MaxTags]
	}
	return raw
}

// Art is the article entity rendered on the detail page. It re-declares the
// render-half of the server-side art.Detail (server/service/catalog/art) plus
// the public-read enrichments the page needs: Classes (D03 content_class
// names) and Pages (the chapter list, page + title).
type Art struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Sub  string `json:"sub,omitempty"`
	Pic  string `json:"pic,omitempty"`
	// PicThumb is the cover fallback (v11 _it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the serial/status text (v11 art.remarks); empty hides the tag.
	Remarks string `json:"remarks,omitempty"`
	// Blurb is the 简介 text, rendered as escaped plain text (v11 art.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Classes is the tag list (v11 art.classes, D03 content_class names).
	Classes []string `json:"classes,omitempty"`
	// Class is the comma-separated tag fallback (v11 _it.class), only used
	// when Classes is empty (not populated for the art web detail shape).
	Class string `json:"class,omitempty"`
	// Pages is the chapter list (v11 art.pages). Each entry carries its page
	// number and optional title; the fixed read link is built from Art.ID.
	Pages []Chapter `json:"pages,omitempty"`
}

// HasPages reports whether the 开始阅读 CTA and 目录 render (v11
// `_pages|length`).
func (a Art) HasPages() bool { return len(a.Pages) > 0 }

// FirstPage returns the first chapter's page number, defaulting to 1 (v11
// `(_pages|first).page`).
func (a Art) FirstPage() int {
	if len(a.Pages) > 0 && a.Pages[0].Page > 0 {
		return a.Pages[0].Page
	}
	return 1
}

// ReadURL is the 开始阅读 link target: the fixed native read route
// /art/{id}/{first_page} (v11 `'/art/' ~ art.id ~ '/' ~ (_pages|first).page`).
func (a Art) ReadURL() string {
	return "/art/" + strconv.FormatInt(a.ID, 10) + "/" + strconv.Itoa(a.FirstPage())
}

// ChapterURL is the fixed native read route for the given 1-based page
// (v11 `'/art/' ~ art.id ~ '/' ~ p.page`).
func (a Art) ChapterURL(page int) string {
	return "/art/" + strconv.FormatInt(a.ID, 10) + "/" + strconv.Itoa(page)
}

// Chapter is one entry of the article table of contents (v11 art.pages item).
type Chapter struct {
	Page  int    `json:"page"`
	Title string `json:"title,omitempty"`
}

// Label returns the chapter link text: the title when set, else "第{page}章"
// (v11 `p.title ?: T.t('read_chapter_n')|replace({'{n}': p.page})`).
func (c Chapter) Label() string {
	if c.Title != "" {
		return c.Title
	}
	return fmt.Sprintf(DefaultChapterTitleFmt, c.Page)
}

// Item is one related content card (v11 content_card.twig with card_module=art).
// It re-declares the shared card shape already used by the kanju art_index
// slice (name/sub/remarks resolved strings; Href overrides the factory-default
// url_art(id) address).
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

// DisplayName returns the resolved display name (v11 _name).
func (it Item) DisplayName() string { return it.Name }

// Poster returns Pic or PicThumb (v11 _pic).
func (it Item) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	return it.PicThumb
}

// CardHref returns the card target (v11 content_card.twig with card_module=art:
// it.url, else url_art(id), else "#").
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultArtURL(it.ID)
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
	if sub != "" && sub != it.Name {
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

// DefaultArtURL returns the factory-default url_rule.art address:
// /art/{id}.html.
func DefaultArtURL(id int64) string {
	return "/art/" + strconv.FormatInt(id, 10) + ".html"
}

// Render executes the kanju art detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}
