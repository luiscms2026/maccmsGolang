// Package manga_read renders the kanju (看剧) theme manga chapter reader page
// (`/manga/{id}/{sid}/{nid}` and `/:lang/manga/{id}/{sid}/{nid}`, v11
// `Manga::chapter()`, theme/kanju/html/manga/chapter.twig) as a server-side,
// JavaScript-free first screen.
//
// Faithful to v11 theme/kanju/html/manga/chapter.twig and its components
// (layout/base.twig shell, widget/i18n.twig, widget/icon.twig, widget/
// unlock_gate.twig): the compact back bar (back link to the manga detail, book
// name), the chapter <h1>, the manga pages (a stack of <img> in reading order)
// or the unlock gate for a restricted chapter, and the prev/目录/next bottom
// nav (the 目录 button is a plain link back to the manga detail page — kanju
// has no reader-side chapter TOC drawer) are all produced without JavaScript.
// The theme's htmx fragment swaps, rail/tabbar, theme toggle, progress restore
// and the pay/points unlock scripts are progressive enhancement and are
// intentionally absent here so the first screen stays readable and navigable
// (prev/next are real links) without JS.
//
// This package is a self-contained feature slice: it owns the typed chapter
// model, the embedded html/template and the render entrypoint. Like the
// sibling kanju art detail / vod detail packages, it is not yet wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/kanju/*/*.html), so the internal page API must render through this
// package directly or the shared renderer must learn to dispatch by theme and
// page — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route or shared model.
//
// URL shapes are the v11 url_rule factory defaults (ConfigService 'url_rule'
// scope), reproduced exactly as the sibling kanju art detail / lulu manga
// chapter packages do: `url_manga(id)` → `/manga/{id}.html` and
// `url_manga_chapter(id,{sid,nid})` → `/manga/{id}/{sid}/{nid}.html`. The raw
// ids are carried on the model; the provider is responsible for any url_rule
// normalization. The renderer never invents a URL scheme.
//
// Three deliberate, documented divergences from the other themes' chapter
// pages, all faithful to the kanju twig:
//
//  1. No reader-side chapter TOC drawer: kanju's 目录 button is a plain link to
//     the manga detail page (`url_manga(_m.id)`), where the chapter list lives;
//     `manga.chapter_sources` is therefore not rendered here.
//  2. No hidden hits/history counters (mac_hits / mac_ulog_set /
//     mac_guest_history): the kanju chapter.twig renders none (unlike the
//     default and lulu themes).
//  3. No social cards or JSON-LD: `social_meta` in v11 only emits Open Graph /
//     Twitter / JSON-LD for the vod/art/topic/actor kinds
//     (app/common/util/SocialMeta.php KINDS), and `manga` is not one of them,
//     so the chapter page renders no og:/twitter:/JSON-LD markup at all.
//
// The chapter page images arrive pre-resolved (v11 `chapterFromDetail` maps the
// page URLs through the img-url normalization), so the template renders
// `src="{{page}}"` directly — identical to the lulu/default chapter packages.
package manga_read

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
)

//go:embed chapter.html
var chapterFS embed.FS

// chapterTmpl parses the embedded template with the helper the v11 chapter
// template needs that html/template does not provide natively: a bounded
// integer add for the 1-based loop.index used in the page image alt text.
var chapterTmpl = template.Must(template.New("chapter.html").Funcs(template.FuncMap{
	// add turns the 0-based range index into the v11 loop.index (1-based)
	// position for the page image alt text (`{{ _ctitle }} {{ loop.index }}`).
	"add": func(a, b int) int { return a + b },
}).ParseFS(chapterFS, "chapter.html"))

const (
	// DefaultLang is the v11 lang.default factory value (zh-Hans first).
	DefaultLang = "zh-Hans"
	// ChapterTitleFmt is T.t('read_chapter_n', 'zh-Hans') with {n} replaced by
	// the chapter nid ("第%d章"), the fallback chapter title.
	ChapterTitleFmt = "第%d章"
)

// ChapterPage is the typed model for the kanju theme manga chapter reader first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// SiteName/Description/Keywords/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page) plus the v11 `site.name` and `page.canonical`
// fields the kanju base layout needs. The internal page API is expected to
// populate Description/Keywords (seo_meta) and the canonical (url_rule
// manga_chapter) before returning this model.
type ChapterPage struct {
	// SiteName is site.name, the document <title> suffix (v11 title block).
	SiteName string `json:"site_name,omitempty"`
	// Description is the SEO meta description (v11 seo_meta _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, url_rule manga_chapter).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for the languages in which the
	// manga has a non-empty name translation (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Manga is the comic entity (id, name, purchase points). The reader page
	// renders only the back bar title and the purchase price; the chapter list
	// lives on the manga detail page (kanju has no reader TOC drawer).
	Manga Manga `json:"manga"`
	// Chapter is the current chapter (sid/nid/name/pages/restricted/prev/next).
	Chapter Chapter `json:"chapter"`
}

// Manga is the comic entity carried to the reader. Points is the v11
// `manga.purchase.points` per-chapter unlock price (0 means membership-only).
type Manga struct {
	// ID is the manga id (v11 manga.id), used for URL fallbacks.
	ID int64 `json:"id"`
	// Name is the manga title (v11 manga.name).
	Name string `json:"name,omitempty"`
	// Points is the single-chapter unlock price in points (v11
	// manga.purchase.points); 0 means membership-only (no per-chapter buy).
	Points int64 `json:"points,omitempty"`
}

// Chapter is the current chapter row (v11 `chapter` from
// MangaPublicService::chapterFromDetail).
type Chapter struct {
	// SID is the current source id (v11 chapter.sid).
	SID int64 `json:"sid"`
	// NID is the current chapter number (v11 chapter.nid).
	NID int64 `json:"nid"`
	// Name is the chapter title (v11 chapter.name).
	Name string `json:"name,omitempty"`
	// Pages are the resolved page image URLs (v11 chapter.pages, img-url
	// normalization applied). Empty when restricted or when the chapter has no
	// images.
	Pages []string `json:"pages,omitempty"`
	// Restricted reports whether this chapter is behind a membership/points
	// gate (v11 chapter.restricted). When true the reader renders the unlock
	// gate instead of the page images.
	Restricted bool `json:"restricted,omitempty"`
	// Prev is the previous chapter, nil at the first chapter (v11 chapter.prev).
	Prev *ChapterRef `json:"prev,omitempty"`
	// Next is the next chapter, nil at the last chapter (v11 chapter.next).
	Next *ChapterRef `json:"next,omitempty"`
}

// ChapterRef is one prev/next chapter pointer (v11 chapter.prev/next).
type ChapterRef struct {
	// NID is the chapter number (v11 prev/next.nid).
	NID int64 `json:"nid"`
	// Name is the chapter title (v11 prev/next.name). The kanju chapter page
	// does not render prev/next names; the field is carried for wire parity
	// with the default/lulu chapter models.
	Name string `json:"name,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p ChapterPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// NIDOr returns the resolved chapter 序号 (v11 `_c.nid|default(1)`).
func (c Chapter) NIDOr() int64 {
	if c.NID > 0 {
		return c.NID
	}
	return 1
}

// Title returns the chapter display title: the explicit name, otherwise v11's
// `T.t('read_chapter_n')` 第{n}章 fallback for the resolved nid.
func (c Chapter) Title() string {
	if c.Name != "" {
		return c.Name
	}
	return fmt.Sprintf(ChapterTitleFmt, c.NIDOr())
}

// ChapterTitle returns the current chapter display title (v11 `_ctitle`).
func (p ChapterPage) ChapterTitle() string { return p.Chapter.Title() }

// DocTitle returns the document <title>: the v11 title block
// `{{ _ctitle }} - {{ _m.name }} - {{ site.name }}` joined with literal " - "
// separators (faithful to the twig, which always emits all three parts even
// when the manga name is empty).
func (p ChapterPage) DocTitle() string {
	return p.ChapterTitle() + " - " + p.Manga.Name + " - " + p.SiteName
}

// MangaHref returns the manga detail link (v11 `url_manga(_m.id)` factory
// default `/manga/{id}.html`).
func (p ChapterPage) MangaHref() string {
	return "/manga/" + strconv.FormatInt(p.Manga.ID, 10) + ".html"
}

// ChapterHref returns the v11 `url_manga_chapter(_m.id, {sid, nid})` factory
// default link `/manga/{id}/{sid}/{nid}.html` using the current chapter's sid.
func (p ChapterPage) ChapterHref(nid int64) string {
	return "/manga/" + strconv.FormatInt(p.Manga.ID, 10) + "/" +
		strconv.FormatInt(p.Chapter.SID, 10) + "/" + strconv.FormatInt(nid, 10) + ".html"
}

// PrevHref returns the previous chapter link, or "" when there is no previous
// chapter (v11 `_c.prev` guard).
func (p ChapterPage) PrevHref() string {
	if p.Chapter.Prev == nil {
		return ""
	}
	return p.ChapterHref(p.Chapter.Prev.NID)
}

// NextHref returns the next chapter link, or "" when there is no next chapter
// (v11 `_c.next` guard).
func (p ChapterPage) NextHref() string {
	if p.Chapter.Next == nil {
		return ""
	}
	return p.ChapterHref(p.Chapter.Next.NID)
}

// HasRestricted reports whether the current chapter renders the unlock gate
// instead of the pages (v11 `_c.restricted|default(false)`).
func (p ChapterPage) HasRestricted() bool { return p.Chapter.Restricted }

// HasPages reports whether the current chapter has at least one page image
// (v11 the reader renders the pages div whenever not restricted).
func (p ChapterPage) HasPages() bool { return len(p.Chapter.Pages) > 0 }

// UnlockPoints returns the per-chapter unlock price for the gate (v11
// `_m.purchase.points|default(0)`), clamped to 0.
func (p ChapterPage) UnlockPoints() int64 {
	if p.Manga.Points > 0 {
		return p.Manga.Points
	}
	return 0
}

// Render executes the kanju manga chapter template into w.
func Render(w io.Writer, p ChapterPage) error {
	return chapterTmpl.Execute(w, p)
}
