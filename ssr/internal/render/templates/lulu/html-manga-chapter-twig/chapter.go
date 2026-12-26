// Package mangachapter renders the lulu (噜噜视频) theme manga chapter reader
// page (`/manga/{id}/{sid}/{nid}`, v11 `Manga::chapter()`,
// lulu/html/manga/chapter.twig) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. Like the sibling lulu
// art detail package (templates/lulu/art_detail), it is not yet wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html), so the internal page API must either render through this
// package directly or the shared renderer must learn to dispatch by theme and
// page — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route or shared model.
//
// Faithful to v11 theme/lulu/html/manga/chapter.twig and its components
// (_reader_tools_manga.twig, _reader_toc_drawer.twig, widget/unlock_gate.twig):
// the compact reader header (back to the manga detail, book name, chapter title
// and the progress placeholder), the chapter <h1>, the manga pages (a stack of
// <img> in reading order) or the unlock gate for a restricted chapter, the
// prev/next bottom bar, the server-rendered chapter目录 drawer and the hidden
// hits counters are all produced without JavaScript. The theme's reader
// prefs/night/toc-drawer/toc-replace/softnav scripts and the progress scroll
// tracking are progressive enhancement and are intentionally absent here so the
// first screen stays readable and navigable (prev/next are real links) without
// JS.
//
// URL shapes are the v11 url_rule factory defaults, reproduced exactly as the
// sibling lulu art detail package does: `url_manga(id)` → `/manga/{id}.html`
// and `url_manga_chapter(id,{sid,nid})` → `/manga/{id}/{sid}/{nid}.html`. The
// raw ids are carried on the model; the provider is responsible for any
// url_rule normalization. The renderer never invents a URL scheme.
//
// One deliberate, documented divergence from v11: `social_meta` in v11 only
// emits Open Graph / Twitter / JSON-LD for the vod/art/topic/actor kinds
// (app/common/util/SocialMeta.php KINDS), and `manga` is not one of them, so
// the chapter page renders no social cards or JSON-LD at all. This package
// reproduces that: only the document title, the description/keywords/canonical/
// robots meta and the hreflang-free canonical are rendered.
package mangachapter

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed chapter.html
var chapterFS embed.FS

// chapterTmpl parses the embedded template with the helpers the v11 chapter
// template needs that html/template does not provide natively: a bounded
// integer add for the 1-based loop position and the two-digit zero-padding v11
// applies to TOC indices below 10.
var chapterTmpl = template.Must(i18n.New("chapter.html", "lulu").Funcs(template.FuncMap{
	// add is the bounded integer add used to turn the 0-based range index into
	// the v11 loop.index (1-based) position.
	"add": func(a, b int) int { return a + b },
	// pad renders a number with v11's leading zero when below 10
	// (`loop.index < 10 ? '0' ~ loop.index : loop.index`).
	"pad": func(n int) string {
		if n < 10 {
			return "0" + strconv.Itoa(n)
		}
		return strconv.Itoa(n)
	},
}).ParseFS(chapterFS, "chapter.html"))

// DefaultLang is the v11 lang.default factory value (zh-Hans first).
const DefaultLang = "zh-Hans"

// ChapterPage is the typed model for the lulu theme manga chapter reader first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
type ChapterPage struct {
	// SiteName is the brand/site name used as the <title> suffix
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Description is the SEO meta description (v11 seo_meta _sm_des, resolved
	// from the manga blurb or the site description by the provider).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta _sm_key, resolved from
	// the manga tags or the site keywords by the provider).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`

	// Manga is the comic entity (id, name, purchase points and the chapter
	// sources used to build the TOC drawer).
	Manga Manga `json:"manga"`
	// Chapter is the current chapter (sid/nid/name/pages/restricted/prev/next).
	Chapter Chapter `json:"chapter"`
}

// Manga is the comic entity carried to the reader. ChapterSources is the v11
// `chapter_sources` presented shape (sid + name + chapters {nid,name}).
type Manga struct {
	ID             int64           `json:"id"`
	Name           string          `json:"name,omitempty"`
	Pic            string          `json:"pic,omitempty"`
	Points         int             `json:"points,omitempty"`
	ChapterSources []ChapterSource `json:"chapter_sources,omitempty"`
}

// ChapterSource is one manga 来源 (line) with its chapters.
type ChapterSource struct {
	SID      int          `json:"sid"`
	Name     string       `json:"name,omitempty"`
	Chapters []ChapterRef `json:"chapters,omitempty"`
}

// ChapterRef is one chapter reference ({nid, name}) used in the TOC drawer and
// the prev/next navigation.
type ChapterRef struct {
	NID  int    `json:"nid"`
	Name string `json:"name,omitempty"`
}

// Chapter is the current chapter row (v11 `chapter` from
// MangaPublicService::chapterFromDetail).
type Chapter struct {
	SID        int         `json:"sid"`
	NID        int         `json:"nid"`
	Name       string      `json:"name,omitempty"`
	SourceName string      `json:"source_name,omitempty"`
	Pages      []string    `json:"pages,omitempty"`
	Restricted bool        `json:"restricted,omitempty"`
	Prev       *ChapterRef `json:"prev,omitempty"`
	Next       *ChapterRef `json:"next,omitempty"`
}

// SIDOr returns the resolved chapter 来源 id (v11 `_c.sid|default(1)`).
func (c Chapter) SIDOr() int {
	if c.SID > 0 {
		return c.SID
	}
	return 1
}

// NIDOr returns the resolved chapter 序号 (v11 `_c.nid|default(1)`).
func (c Chapter) NIDOr() int {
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
	return "第" + strconv.Itoa(c.NIDOr()) + "章"
}

// Number returns the chapter reference's display number: c.NID when positive,
// otherwise the 1-based fallback (v11 `ch.nid|default(loop.index)`).
func (c ChapterRef) Number(fallback int) int {
	if c.NID > 0 {
		return c.NID
	}
	return fallback
}

// Title returns the chapter reference label: the explicit name when set,
// otherwise v11's "第{n}章" fallback for the resolved number n.
func (c ChapterRef) Title(n int) string {
	if c.Name != "" {
		return c.Name
	}
	return "第" + strconv.Itoa(n) + "章"
}

// ChapterTitle returns the current chapter display title (v11 `_ctitle`).
func (p ChapterPage) ChapterTitle() string {
	return i18n.Chapter("lulu", p.Lang, p.Chapter.Name, p.Chapter.NIDOr())
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p ChapterPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// DocTitle returns the document <title>: "{chapter} - {manga} - {site}",
// joining only the non-empty parts (v11 title block
// `{{ _ctitle }} - {{ _m.name }} - {{ _doc_site }}`). An empty manga name and
// site still leave the chapter title (第{n}章) as the fallback.
func (p ChapterPage) DocTitle() string {
	parts := make([]string, 0, 3)
	if t := p.ChapterTitle(); t != "" {
		parts = append(parts, t)
	}
	if p.Manga.Name != "" {
		parts = append(parts, p.Manga.Name)
	}
	if p.SiteName != "" {
		parts = append(parts, p.SiteName)
	}
	return strings.Join(parts, " - ")
}

// MangaHref returns the manga detail link (v11 `url_manga(_m.id)` factory
// default `/manga/{id}.html`).
func (m Manga) Href() string {
	return "/manga/" + strconv.FormatInt(m.ID, 10) + ".html"
}

// ChapterHref returns the v11 `url_manga_chapter(id,{sid,nid})` factory default
// link `/manga/{id}/{sid}/{nid}.html`.
func (p ChapterPage) ChapterHref(sid, nid int) string {
	return "/manga/" + strconv.FormatInt(p.Manga.ID, 10) + "/" + strconv.Itoa(sid) + "/" + strconv.Itoa(nid) + ".html"
}

// TocSID returns the 来源 id the TOC drawer links into (v11 `_sid`).
func (p ChapterPage) TocSID() int { return p.Chapter.SIDOr() }

// Chapters returns the chapter list the TOC drawer renders: the chapters of the
// source matching the current sid, falling back to the first source's chapters
// when the matching source is absent or empty (v11 `_chapters` resolution).
func (p ChapterPage) Chapters() []ChapterRef {
	sid := p.Chapter.SIDOr()
	for _, src := range p.Manga.ChapterSources {
		if src.SID == sid {
			if len(src.Chapters) > 0 {
				return src.Chapters
			}
			break
		}
	}
	if len(p.Manga.ChapterSources) > 0 {
		return p.Manga.ChapterSources[0].Chapters
	}
	return nil
}

// ChapterCount returns the number of chapters in the TOC (v11 `_count`).
func (p ChapterPage) ChapterCount() int { return len(p.Chapters()) }

// ChapterIndex returns the 1-based position of the current chapter within the
// TOC list, or 0 when the current nid is not in the list (v11 `_idx`).
func (p ChapterPage) ChapterIndex() int {
	nid := p.Chapter.NID
	for i, ch := range p.Chapters() {
		if ch.NID == nid {
			return i + 1
		}
	}
	return 0
}

// PrevHref returns the previous chapter link, or "" when there is no previous
// chapter (v11 `_c.prev` guard).
func (p ChapterPage) PrevHref() string {
	if p.Chapter.Prev == nil {
		return ""
	}
	return p.ChapterHref(p.Chapter.SIDOr(), p.Chapter.Prev.NID)
}

// NextHref returns the next chapter link, or "" when there is no next chapter
// (v11 `_c.next` guard).
func (p ChapterPage) NextHref() string {
	if p.Chapter.Next == nil {
		return ""
	}
	return p.ChapterHref(p.Chapter.SIDOr(), p.Chapter.Next.NID)
}

// HasHits reports whether the hidden hits counters render (v11
// `_m.id|default(0) > 0`).
func (p ChapterPage) HasHits() bool { return p.Manga.ID > 0 }

// HasRestricted reports whether the current chapter renders the unlock gate
// instead of the pages (v11 `_c.restricted|default(false)`).
func (p ChapterPage) HasRestricted() bool { return p.Chapter.Restricted }

// HasPages reports whether the current chapter has at least one page image.
func (p ChapterPage) HasPages() bool { return len(p.Chapter.Pages) > 0 }

// UnlockPoints returns the per-purchase points for the unlock gate (v11
// `_m.purchase.points|default(0)`).
func (p ChapterPage) UnlockPoints() int {
	if p.Manga.Points > 0 {
		return p.Manga.Points
	}
	return 0
}

// Render executes the lulu manga chapter template into w.
func Render(w io.Writer, p ChapterPage) error {
	return chapterTmpl.Execute(w, p)
}
