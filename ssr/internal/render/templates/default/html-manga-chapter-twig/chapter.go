// Package mangachapter renders the default theme 漫画阅读页 (`/manga/{id}/{sid}/{nid}`
// and `/:lang/manga/{id}/{sid}/{nid}`, v11 `Manga::chapter()`,
// theme/default/html/manga/chapter.twig) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed chapter
// page model, the embedded html/template and the render entrypoint. It is not
// yet wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11: the first screen — the document title
// (`manga.name - chapter.name - site.name`), the fixed meta description
// (`manga.name chapter.name 在线阅读`), the canonical + hreflang alternates,
// the self-contained reader shell (v11 empties the site header/footer/friend
// link blocks, so this page renders no site chrome), the top bar (back to
// detail, chapter title, 共 N 话 episode count, share hook), the 目录 catalog
// panel (the current source's chapter list with the active chapter marked and
// real chapter links), the reader body (the page images, or the membership
// gate when `chapter.restricted`, or the 本话暂无图片 empty tip), the bottom
// bar (详情 / 上一章 / 下一章 / 收藏 / 目录) and the hidden counter/history
// markers (mac_ulog_set / mac_guest_history / mac_hits) — is fully
// server-rendered and readable/navigable without JavaScript. The catalog
// open/close toggle, the share sheet, the fav action and the lazyload image
// swap are progressive enhancement driven by JavaScript and are intentionally
// rendered inert here (no <script>, no javascript: URLs) so the first screen
// stays readable without JavaScript.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href/src
// attributes (javascript: becomes #ZgotmplZ). URL helpers fall back to the v11
// default url_rule templates (`/manga/{id}.html` for url_manga and
// `/manga/{id}/{sid}/{nid}.html` for url_manga_chapter) when the integrator has
// not resolved an explicit link; the integrator maps manga/chapter/page into
// Page (the SSR module and the server module are separate Go modules).
package mangachapter

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

// DefaultLazyPlaceholder is the v11 default lazyload placeholder image
// (`theme('lazy')` factory fallback, `/theme/default/images/load.gif`).
const DefaultLazyPlaceholder = "/theme/default/images/load.gif"

// v11 default url_rule templates (see ConfigService factory defaults).
const (
	mangaDetailURLFmt  = "/manga/%d.html"
	mangaChapterURLFmt = "/manga/%d/%d/%d.html"
)

//go:embed chapter.html
var chapterFS embed.FS

var chapterTmpl = template.Must(i18n.New("chapter.html", "default").ParseFS(chapterFS, "chapter.html"))

// Alternate is one hreflang alternate link (v11 page.alternates, built by
// Manga::chapter for each enabled + translated language).
type Alternate struct {
	Lang string `json:"lang,omitempty"`
	Href string `json:"href,omitempty"`
}

// Purchase carries the v11 manga purchase state (`manga.purchase`), reduced to
// the single field the chapter gate needs: the unlock point price.
type Purchase struct {
	// Points is the single-chapter unlock price in points
	// (v11 manga.purchase.points); 0 means membership-only (no per-chapter buy).
	Points int64 `json:"points,omitempty"`
}

// CatalogChapter is one chapter row in the 目录 catalog panel (v11
// manga.chapter_sources[].chapters[], which carries only nid/name in the
// presented contract).
type CatalogChapter struct {
	// Nid is the chapter number within the source (v11 ch.nid).
	Nid int64 `json:"nid,omitempty"`
	// Name is the chapter title (v11 ch.name).
	Name string `json:"name,omitempty"`
	// URL is the resolved url_manga_chapter(manga.id, {sid, nid}) link. When
	// empty, CatalogChapterURL falls back to the v11 default URL template.
	URL string `json:"url,omitempty"`
}

// ChapterSource is one 漫画来源 (v11 manga.chapter_sources[].sid/name/chapters).
type ChapterSource struct {
	// Sid is the source id (v11 src.sid).
	Sid int64 `json:"sid,omitempty"`
	// Name is the source display name (v11 src.name).
	Name string `json:"name,omitempty"`
	// Chapters is the chapter list for this source (v11 src.chapters).
	Chapters []CatalogChapter `json:"chapters,omitempty"`
}

// Manga is the manga identity for the reader shell (v11 manga.* reduced to the
// fields the chapter page renders).
type Manga struct {
	// ID is the manga id (v11 manga.id), used for URL fallbacks and the
	// counter/history markers.
	ID int64 `json:"id,omitempty"`
	// Name is the manga title (v11 manga.name).
	Name string `json:"name,omitempty"`
	// Pic is the cover image URL with img_url already applied (v11
	// manga.pic|img_url), used by the guest-history marker.
	Pic string `json:"pic,omitempty"`
	// DetailURL is the resolved url_manga(manga.id) back/detail link. When
	// empty, MangaDetailURL falls back to the v11 default URL template.
	DetailURL string `json:"detail_url,omitempty"`
	// ChapterSources is the source list (v11 manga.chapter_sources). The
	// catalog panel renders the source whose sid matches chapter.sid.
	ChapterSources []ChapterSource `json:"chapter_sources,omitempty"`
	// Purchase is the unlock price state (v11 manga.purchase).
	Purchase Purchase `json:"purchase,omitempty"`
}

// ChapterRef is one prev/next chapter pointer (v11 chapter.prev/next).
type ChapterRef struct {
	// Nid is the chapter number (v11 prev/next.nid).
	Nid int64 `json:"nid,omitempty"`
	// Name is the chapter title (v11 prev/next.name).
	Name string `json:"name,omitempty"`
	// URL is the resolved url_manga_chapter link. When empty, PrevURL/NextURL
	// fall back to the v11 default URL template.
	URL string `json:"url,omitempty"`
}

// Chapter is the current chapter (v11 chapter.*).
type Chapter struct {
	// Sid is the current source id (v11 chapter.sid).
	Sid int64 `json:"sid,omitempty"`
	// Nid is the current chapter number (v11 chapter.nid).
	Nid int64 `json:"nid,omitempty"`
	// SourceName is the source display name (v11 chapter.source_name).
	SourceName string `json:"source_name,omitempty"`
	// Name is the chapter title (v11 chapter.name).
	Name string `json:"name,omitempty"`
	// Restricted reports whether this chapter is behind a membership/points
	// gate (v11 chapter.restricted). When true the reader renders the gate
	// instead of the page images.
	Restricted bool `json:"restricted,omitempty"`
	// Pages are the resolved page image URLs (v11 chapter.pages, img_url
	// applied). Empty when restricted or when the chapter has no images.
	Pages []string `json:"pages,omitempty"`
	// Prev is the previous chapter, nil at the first chapter (v11 chapter.prev).
	Prev *ChapterRef `json:"prev,omitempty"`
	// Next is the next chapter, nil at the last chapter (v11 chapter.next).
	Next *ChapterRef `json:"next,omitempty"`
}

// Page is the typed model for the default theme 漫画阅读页 first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, the document <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty it is derived from
	// manga.name - chapter.name - site.name (v11 title block).
	Title string `json:"title,omitempty"`
	// Description is the explicit SEO meta description. When empty it is
	// derived from manga.name chapter.name 在线阅读 (v11 meta block).
	Description string `json:"description,omitempty"`
	// Keywords is an optional SEO meta keywords. The v11 chapter page has no
	// keywords meta; this renders only when the integrator supplies one.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, resolved via
	// UrlRuleService::build('manga_chapter', …)).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (v11 base layout default; the chapter
	// page has no explicit robots block).
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 $activeLang). Empty means the
	// default language; a non-empty Lang drives the data-lang-routed marker.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// LazyPlaceholder is the resolved lazyload placeholder image. When empty,
	// LazySrc falls back to DefaultLazyPlaceholder.
	LazyPlaceholder string `json:"lazy_placeholder,omitempty"`

	// Manga is the manga identity (v11 manga).
	Manga Manga `json:"manga,omitempty"`
	// Chapter is the current chapter (v11 chapter).
	Chapter Chapter `json:"chapter,omitempty"`

	// Error is the server-rendered error state. When non-empty the page renders
	// a friendly error notice instead of the reader (the SSR must not leak
	// internal failure details to the browser).
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans" (v11 base layout `lang|default(site.default_lang)`).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return "zh-Hans"
}

// HasLangRouted reports whether the page is language-prefix routed (v11 base
// layout renders data-lang-routed="1" when lang is non-empty).
func (p Page) HasLangRouted() bool { return p.Lang != "" }

// DocumentTitle resolves the document <title>: an explicit Title wins;
// otherwise "{manga.name} - {chapter.name} - {site.name}" (v11 title block).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Manga.Name
	chapter := p.Chapter.Name
	switch {
	case name != "" && chapter != "":
		return name + " - " + chapter + " - " + p.SiteName
	case name != "":
		return name + " - " + p.SiteName
	case chapter != "":
		return chapter + " - " + p.SiteName
	}
	return i18n.T("default", "pt_manga", p.LangOr(), "漫画") + " - " + p.SiteName
}

// MetaDescription resolves the SEO meta description (v11
// `manga.name chapter.name 在线阅读` when the integrator supplies none).
func (p Page) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return p.Manga.Name + " " + p.Chapter.Name + " " + i18n.T("default", "在线阅读", p.LangOr())
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// LazySrc resolves the lazyload placeholder <img src> (v11
// `theme('lazy') ? theme('lazy') : '/theme/default/images/load.gif'`).
func (p Page) LazySrc() string {
	if p.LazyPlaceholder != "" {
		return p.LazyPlaceholder
	}
	return DefaultLazyPlaceholder
}

// MangaDetailURL resolves the detail/back link (v11 url_manga(manga.id)): the
// explicit resolved URL wins, otherwise the v11 default /manga/{id}.html.
func (p Page) MangaDetailURL() string {
	if p.Manga.DetailURL != "" {
		return p.Manga.DetailURL
	}
	if p.Manga.ID != 0 {
		return fmt.Sprintf(mangaDetailURLFmt, p.Manga.ID)
	}
	return "#"
}

// CurrentSource returns the chapter source whose sid matches the current
// chapter (v11 `manga.chapter_sources|filter(s => s.sid == chapter.sid)|first`).
// nil means the catalog has no matching source.
func (p Page) CurrentSource() *ChapterSource {
	for i := range p.Manga.ChapterSources {
		if p.Manga.ChapterSources[i].Sid == p.Chapter.Sid {
			return &p.Manga.ChapterSources[i]
		}
	}
	return nil
}

// EpTotal returns the 共 N 话 episode count (v11 `_ep_total`, the current
// source's chapter count). It is 0 when there is no matching source.
func (p Page) EpTotal() int {
	if s := p.CurrentSource(); s != nil {
		return len(s.Chapters)
	}
	return 0
}

// CatalogChapters returns the current source's chapter list for the 目录 panel
// (v11 renders only the source whose sid == chapter.sid).
func (p Page) CatalogChapters() []CatalogChapter {
	if s := p.CurrentSource(); s != nil {
		return s.Chapters
	}
	return nil
}

// IsActiveChapter reports whether ch is the current chapter (v11
// `ch.nid == chapter.nid` marks the active catalog item).
func (p Page) IsActiveChapter(ch CatalogChapter) bool {
	return ch.Nid == p.Chapter.Nid
}

// CatalogChapterURL resolves one catalog chapter link (v11
// url_manga_chapter(manga.id, {sid, nid})): the explicit URL wins, otherwise
// the v11 default /manga/{id}/{sid}/{nid}.html.
func (p Page) CatalogChapterURL(ch CatalogChapter) string {
	if ch.URL != "" {
		return ch.URL
	}
	if p.Manga.ID != 0 {
		return fmt.Sprintf(mangaChapterURLFmt, p.Manga.ID, p.Chapter.Sid, ch.Nid)
	}
	return "#"
}

// HasPrev reports whether the 上一章 button renders as a link (v11 chapter.prev).
func (p Page) HasPrev() bool { return p.Chapter.Prev != nil }

// HasNext reports whether the 下一章 button renders as a link (v11 chapter.next).
func (p Page) HasNext() bool { return p.Chapter.Next != nil }

// PrevURL resolves the 上一章 link (v11
// url_manga_chapter(manga.id, {sid, chapter.prev.nid})): the explicit URL wins,
// otherwise the v11 default template.
func (p Page) PrevURL() string {
	if p.Chapter.Prev == nil {
		return "#"
	}
	if p.Chapter.Prev.URL != "" {
		return p.Chapter.Prev.URL
	}
	if p.Manga.ID != 0 {
		return fmt.Sprintf(mangaChapterURLFmt, p.Manga.ID, p.Chapter.Sid, p.Chapter.Prev.Nid)
	}
	return "#"
}

// NextURL resolves the 下一章 link (v11
// url_manga_chapter(manga.id, {sid, chapter.next.nid})): the explicit URL wins,
// otherwise the v11 default template.
func (p Page) NextURL() string {
	if p.Chapter.Next == nil {
		return "#"
	}
	if p.Chapter.Next.URL != "" {
		return p.Chapter.Next.URL
	}
	if p.Manga.ID != 0 {
		return fmt.Sprintf(mangaChapterURLFmt, p.Manga.ID, p.Chapter.Sid, p.Chapter.Next.Nid)
	}
	return "#"
}

// PageN returns the 1-based page index for the page at slice index i (v11
// `loop.index` in the page loop).
func (p Page) PageN(i int) int { return i + 1 }

// HasPages reports whether the reader renders the page image list (v11
// `chapter.restricted` is false and `chapter.pages` is non-empty).
func (p Page) HasPages() bool {
	return !p.Chapter.Restricted && len(p.Chapter.Pages) > 0
}

// HasEmptyTip reports whether the reader renders the 本话暂无图片 empty tip
// (v11: not restricted and no pages).
func (p Page) HasEmptyTip() bool {
	return !p.Chapter.Restricted && len(p.Chapter.Pages) == 0
}

// GatePoints returns the unlock point price for the membership gate (v11
// popedom_gate points = manga.purchase.points|default(0)).
func (p Page) GatePoints() int64 { return p.Manga.Purchase.Points }

// HasBuy reports whether the gate renders the per-chapter 确认购买 action (v11
// popedom_gate `_buy = points > 0`).
func (p Page) HasBuy() bool { return p.GatePoints() > 0 }

// pageAltJSON is the JSON shape of the v11 data-lang-vars attribute
// (`{name: chapter.name, n: loop.index}|json_encode`), kept in v11 key order.
type pageAltJSON struct {
	Name string `json:"name"`
	N    int    `json:"n"`
}

// PageAltJSON returns the JSON-encoded {name, n} for a reader page's
// data-lang-vars attribute (v11 json_encode). n is the 1-based page index. The
// attribute is escaped contextually by html/template; the browser entity-decodes
// it back into valid JSON for the i18n script.
func (p Page) PageAltJSON(n int) string {
	b, err := json.Marshal(pageAltJSON{Name: p.Chapter.Name, N: n})
	if err != nil {
		return "{}"
	}
	return string(b)
}

// Render executes the default theme 漫画阅读页 template into w.
func Render(w io.Writer, p Page) error {
	if p.Chapter.Name == "" && p.Chapter.Nid > 0 {
		p.Chapter.Name = i18n.Chapter("default", p.LangOr(), "", p.Chapter.Nid)
	}
	return chapterTmpl.Execute(w, p)
}
