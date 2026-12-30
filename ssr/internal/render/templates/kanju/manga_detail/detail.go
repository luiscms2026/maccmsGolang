// Package manga_detail renders the kanju (看剧) theme manga detail page as a
// server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/manga/detail.twig + _generic/detail.twig +
// widget/content_card.twig + widget/i18n.twig): manga/detail.twig only sets
// page_title=T.t('manga_detail'), page_mod/card_module=manga and
// back_href=/manga, then reuses the generic detail shell (the book cover at 2/3
// aspect ratio, the title/remarks/tags/blurb/正文 body and the optional
// "related" grid) and adds the manga-specific 开始阅读 CTA plus the
// server-rendered 目录 (table of contents) rebuilt from chapter_sources. The
// first screen — document title/SEO meta, the back bar, the cover, the title,
// the remarks badge, the tag row, the blurb and 正文, the read-start button and
// the per-source chapter list — is fully server-rendered. The theme's
// interactive behaviour (htmx fragment swaps, rail/tabbar, theme toggle,
// progress restore) is progressive enhancement and is intentionally absent here
// so the first screen stays readable and navigable without JavaScript.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/kanju/*), so the internal page API must either render through this
// package directly or the shared renderer must learn to dispatch by theme and
// page — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route or shared model.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template. One deliberate, documented divergence from
// v11: the manga 正文 (`manga.content`, the 详细介绍（HTML） column) is rendered
// as escaped plain text instead of v11's `{{ _it.content|raw }}`. This matches
// the sibling kanju/lulu vod_detail and live_detail slices, which escape
// `content` rather than emitting stored HTML, so the no-JS first screen cannot
// be injected through the description body (non-silent divergence, kept for
// first-screen safety). Unsafe URL schemes are neutralized in href/src
// attributes (javascript: becomes #ZgotmplZ).
//
// URL generation is owned by the D05 url_rule service in the server module
// (server/service/ssr/urlrule), which this standalone ssr module cannot import:
// the chapter links are the v11 url_rule factory defaults, reproduced exactly
// as the sibling slices do — url_manga(id) → /manga/{id}.html and
// url_manga_chapter(id,{sid,nid}) → /manga/{id}/{sid}/{nid}.html. The raw ids
// are carried on the model; the provider is responsible for any url_rule
// normalization. The renderer never invents a URL scheme.
//
// The manga detail page does not render a 相关结果 grid: like the sibling
// art detail, the v11 Manga controller's show() action merges only {manga,
// type, seo_ai} and never populates the generic detail's `related` variable, so
// the grid is empty in v11 as well. The Related field is kept for parity with
// the generic shell and stays empty for this page.
//
// The model re-declares the render-half of the server-side manga detail shape
// (server/service/catalog/manga plus MangaPublicService's web detail:
// chapter_sources, classes, remarks, blurb, content) because the SSR module and
// the server module are separate Go modules; the integrator maps
// webMangaPage output straight into DetailPage.
package manga_detail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultBarTitle is T.t('manga_detail', 'zh-Hans') — the page-bar title
	// ("漫画详情"), also the h1 fallback when the manga name is empty.
	DefaultBarTitle = "漫画详情"
	// DefaultReadStart is T.t('read_start', 'zh-Hans') ("开始阅读").
	DefaultReadStart = "开始阅读"
	// DefaultTocTitle is T.t('read_toc', 'zh-Hans') ("目录").
	DefaultTocTitle = "目录"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') ("返回").
	DefaultBackLabel = "返回"
	// DefaultRelatedTitle is T.t('ais_related', 'zh-Hans') ("相关结果").
	DefaultRelatedTitle = "相关结果"
	// DefaultChapterTitleFmt is T.t('read_chapter_n', 'zh-Hans') with {n}
	// replaced by the chapter number ("第%d章").
	DefaultChapterTitleFmt = "第%d章"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when the manga has no poster. The real asset URL is theme-pack
	// dependent and is resolved by the internal page API (待联调).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
	// BackHref is the fixed literal back link of the manga detail page
	// (v11 `back_href = '/manga'`).
	BackHref = "/manga"
	// MaxTags is the v11 `_tags|slice(0, 6)` cap on rendered tags.
	MaxTags = 6
	// MaxRelated is the v11 `_rel|slice(0, 12)` cap on rendered related cards.
	MaxRelated = 12
)

// DetailPage is the typed model for the kanju theme manga detail first screen.
// Every field that reaches the browser is escaped contextually by html/template
// (except Manga.Content, which is trusted HTML — see Manga.ContentHTML).
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page); the detail-specific data lives in Manga,
// and the optional related cards in Related. The internal page API is expected
// to populate Description/Keywords (seo_meta: seo_ai, else the manga blurb/tags,
// else the site defaults) and the canonical (url_rule.manga) before returning
// this model; Related stays empty for the manga detail page (v11 does not
// populate it).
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
	// Canonical is the canonical URL (v11 page.canonical, url_rule.manga).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for the languages in which the
	// manga has a non-empty name translation (v11 page.alternates from
	// MangaPublicService::translatedLangs).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Manga is the manga entity rendered on the detail page.
	Manga Manga `json:"manga"`

	// Related is the "相关结果" card grid (v11 generic detail `related`).
	// It stays empty for the manga detail page (v11 does not populate it);
	// the section renders only when non-empty.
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

// NameOrBar returns the manga name, falling back to the page-bar title when
// empty (v11 `_title` is the name when non-empty, else the page-bar title).
func (p DetailPage) NameOrBar() string {
	if p.Manga.Name != "" {
		return p.Manga.Name
	}
	return DefaultBarTitle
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
	if p.Manga.Pic != "" {
		return p.Manga.Pic
	}
	return p.Manga.PicThumb
}

// BlurbOr returns the sub-line text: Blurb, else Sub (v11
// `_it.blurb|default(_it.sub)`).
func (p DetailPage) BlurbOr() string {
	if p.Manga.Blurb != "" {
		return p.Manga.Blurb
	}
	return p.Manga.Sub
}

// Tags returns the resolved tag list capped at MaxTags (v11 `_tags|slice(0,
// 6)`): the Classes array when non-empty, else the comma-split Class string.
func (p DetailPage) Tags() []string {
	var raw []string
	if len(p.Manga.Classes) > 0 {
		raw = p.Manga.Classes
	} else if p.Manga.Class != "" {
		for _, s := range strings.Split(p.Manga.Class, ",") {
			raw = append(raw, strings.TrimSpace(s))
		}
	}
	if len(raw) > MaxTags {
		raw = raw[:MaxTags]
	}
	return raw
}

// Manga is the manga entity rendered on the detail page. It re-declares the
// render-half of the server-side manga web detail shape (MangaPublicService
// webMangaPage) plus the public-read enrichments the page needs: Classes (D03
// content_class names) and ChapterSources (D03 manga_chapter rebuilt into
// sources).
type Manga struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Sub  string `json:"sub,omitempty"`
	Pic  string `json:"pic,omitempty"`
	// PicThumb is the cover fallback (v11 _it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the serial/status text (v11 manga.remarks, e.g. 连载中/共N话);
	// empty hides the tag.
	Remarks string `json:"remarks,omitempty"`
	// Blurb is the 简介 text, rendered as escaped plain text (v11 manga.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Content is the 详细介绍（HTML） body (v11 manga.content). It is rendered
	// as escaped plain text rather than v11's `|raw` — see the package
	// escaping contract.
	Content string `json:"content,omitempty"`
	// Classes is the tag list (v11 manga.classes, D03 content_class names).
	Classes []string `json:"classes,omitempty"`
	// Class is the comma-separated tag fallback (v11 _it.class), only used
	// when Classes is empty (not populated for the manga web detail shape).
	Class string `json:"class,omitempty"`
	// ChapterSources is the per-source chapter list (v11 manga.chapter_sources).
	ChapterSources []ChapterSource `json:"chapter_sources,omitempty"`
}

// FilteredSources returns the chapter sources that carry at least one chapter
// (v11 `manga.chapter_sources|filter(s => s.chapters|length > 0)`).
func (m Manga) FilteredSources() []ChapterSource {
	var out []ChapterSource
	for _, s := range m.ChapterSources {
		if len(s.Chapters) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// HasChapters reports whether any source carries a chapter (v11 `_srcs|length`),
// driving the 开始阅读 CTA and the per-source 目录 sections.
func (m Manga) HasChapters() bool { return len(m.FilteredSources()) > 0 }

// MultiSource reports whether more than one non-empty source exists (v11
// `_srcs|length > 1`), which suffixes each 目录 title with the source name.
func (m Manga) MultiSource() bool { return len(m.FilteredSources()) > 1 }

// ReadURL is the 开始阅读 link target: the first non-empty source's first
// chapter (v11 `url_manga_chapter(manga.id, {sid: _first.sid, nid:
// (_first.chapters|first).nid})`). It returns "#" when no chapter exists.
func (m Manga) ReadURL() string {
	srcs := m.FilteredSources()
	if len(srcs) == 0 || len(srcs[0].Chapters) == 0 {
		return "#"
	}
	return m.ChapterURL(srcs[0].SID, srcs[0].Chapters[0].NID)
}

// ChapterURL returns the v11 `url_manga_chapter(id,{sid,nid})` factory default
// link `/manga/{id}/{sid}/{nid}.html`.
func (m Manga) ChapterURL(sid, nid int) string {
	return fmt.Sprintf(DefaultChapterURLFmt, m.ID, sid, nid)
}

// ChapterSource is one chapter source (线路) with its chapters (v11
// manga.chapter_sources item: sid, name, chapters).
type ChapterSource struct {
	SID      int          `json:"sid"`
	Name     string       `json:"name,omitempty"`
	Chapters []ChapterRef `json:"chapters,omitempty"`
}

// TocTitle returns the 目录 section title: "目录", suffixed with " · {name}"
// when there is more than one non-empty source and this source has a name
// (v11 read_toc, plus the " · " ~ name suffix when _srcs|length > 1 and
// src.name is non-empty).
func (s ChapterSource) TocTitle(multi bool) string {
	if multi && s.Name != "" {
		return DefaultTocTitle + " · " + s.Name
	}
	return DefaultTocTitle
}

// ChapterRef is one chapter reference ({nid, name}) used in the TOC list.
type ChapterRef struct {
	NID  int    `json:"nid"`
	Name string `json:"name,omitempty"`
}

// Label returns the chapter link text: the explicit name when set, otherwise
// v11's "第{n}章" fallback (T.t('read_chapter_n')|replace({'{n}': ch.nid})).
func (c ChapterRef) Label() string {
	if c.Name != "" {
		return c.Name
	}
	return fmt.Sprintf(DefaultChapterTitleFmt, c.NID)
}

// Item is one related content card (v11 content_card.twig with card_module=manga).
// It re-declares the shared card shape already used by the kanju art_index and
// art_detail slices (name/sub/remarks resolved strings; Href overrides the
// factory-default url_manga(id) address).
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

// CardHref returns the card target (v11 content_card.twig with card_module=manga:
// it.url, else url_manga(id), else "#").
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultMangaURL(it.ID)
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

// DefaultChapterURLFmt is the v11 factory url_rule.manga_chapter template
// (`/manga/{id}/{sid}/{nid}.html`, ConfigService.php), reproduced exactly as
// the sibling lulu manga chapter slice.
const DefaultChapterURLFmt = "/manga/%d/%d/%d.html"

// DefaultMangaURL returns the factory-default url_rule.manga address:
// /manga/{id}.html.
func DefaultMangaURL(id int64) string {
	return "/manga/" + strconv.FormatInt(id, 10) + ".html"
}

// Render executes the kanju manga detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}
