// Package mangadetail renders the lulu (噜噜视频) theme manga (漫画) detail page
// (`/manga/{id}`, v11 `Manga::detail()`, lulu/html/manga/detail.twig) as a
// server-side, JavaScript-free first screen.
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
// Faithful to v11 theme/lulu/html/manga/detail.twig and its components
// (_compact_detail_bar.twig, _popup_ad.twig): the document title/SEO metadata,
// the compact back bar (back to /manga), the novel-style hero (cover, name,
// "漫画"/remarks badges, author / latest chapter / update time / hits metadata,
// intro and the "开始阅读" action) and the per-source chapter directory (one
// section per 来源 that has chapters, each with its own "N / N 话" count) are
// all produced without JavaScript. The theme's reader-exit back navigation,
// popup-close button, cover onerror fallback and the hits counter are
// progressive enhancement and are intentionally absent here so the first
// screen stays readable without JS.
//
// Three deliberate, documented divergences from v11:
//
//  1. v11 renders the missing/nopic cover as a theme SVG asset
//     (asset('images/placeholder/manga-cover.svg')) resolved through the
//     asset()/img_url helpers; the Go renderer emits a text "暂无封面"
//     placeholder instead, because asset URL resolution is owned by the D05/06
//     server-side services this standalone ssr module cannot import. The nopic
//     detection rule itself ([db:, nopic/no_pic filenames) is reproduced in
//     Manga.Cover so a stored "no picture" row still falls back to the
//     placeholder. This is the same documented divergence the sibling art
//     detail package makes.
//
//  2. v11 wraps the fragment in `<div class="novel-inner-page"
//     data-k-novel-css="...">`; the data-k-novel-css value is the asset()-resolved
//     lulu-novels.css URL used by the _novel_softnav script, which is
//     progressive enhancement. The Go renderer uses a `<main class="novel-inner-page">`
//     wrapper and omits the JS-only data attribute, matching the sibling art
//     detail package.
//
//  3. URL shapes are the v11 url_rule factory defaults, reproduced exactly as
//     the sibling lulu manga chapter package does: `url_manga_chapter(id,
//     {sid,nid})` → `/manga/{id}/{sid}/{nid}.html`. The raw ids are carried on
//     the model; the provider is responsible for any url_rule normalization.
//     The renderer never invents a URL scheme.
//
// JSON-LD and Open Graph / Twitter social cards are intentionally omitted:
// v11 social_meta only emits them for the vod/art/topic/actor kinds
// (app/common/util/SocialMeta.php KINDS), and `manga` is not one of them, so
// the manga detail page renders no social cards or JSON-LD at all.
package mangadetail

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed detail.html
var detailFS embed.FS

// detailTmpl parses the embedded template with the helpers the v11 detail
// template needs that html/template does not provide natively: a bounded
// integer add for the 1-based loop position and the two-digit zero-padding v11
// applies to chapter numbers below 10.
var detailTmpl = template.Must(i18n.New("detail.html", "lulu").Funcs(template.FuncMap{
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
}).ParseFS(detailFS, "detail.html"))

// DefaultLang is the v11 lang.default factory value (zh-Hans first).
const DefaultLang = "zh-Hans"

// DetailPage is the typed model for the lulu theme manga detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type DetailPage struct {
	// SiteName is the brand/site name used as the <title> suffix
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title> (v11 seo_ai.title). When empty,
	// DocTitle falls back to "{name}[or 漫画详情] - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des,
	// resolved from the manga seo_des/blurb or the site description).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key, resolved
	// from the manga seo_key/tags or the site keywords).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// BackHref is the compact bar back target (v11 back_href), defaulting to
	// "/manga" in the template when empty.
	BackHref string `json:"back_href,omitempty"`

	// Manga is the comic entity (id, name, cover, remarks, intro, author,
	// hits, updated_at and the chapter sources).
	Manga Manga `json:"manga"`

	// PopupAds is the 弹窗广告 slot (v11 ad_slot_rows('弹窗广告') fallback
	// 'popup'). Rows without an image are filtered out at render time and only
	// the first image-bearing row is rendered, mirroring v11's `|filter` +
	// `|first` chain.
	PopupAds []AdItem `json:"popup_ads,omitempty"`
}

// Manga is the comic entity carried to the detail page. ChapterSources is the
// v11 `chapter_sources` presented shape (sid + name + chapters {nid,name}).
type Manga struct {
	ID             int64           `json:"id"`
	Name           string          `json:"name,omitempty"`
	Pic            string          `json:"pic,omitempty"`
	PicThumb       string          `json:"pic_thumb,omitempty"`
	Remarks        string          `json:"remarks,omitempty"`
	Blurb          string          `json:"blurb,omitempty"`
	Content        string          `json:"content,omitempty"`
	Author         string          `json:"author,omitempty"`
	Writer         string          `json:"writer,omitempty"`
	Hits           int64           `json:"hits,omitempty"`
	UpdatedAt      string          `json:"updated_at,omitempty"`
	ChapterSources []ChapterSource `json:"chapter_sources,omitempty"`
}

// ChapterSource is one manga 来源 (line) with its chapters.
type ChapterSource struct {
	SID      int          `json:"sid"`
	Name     string       `json:"name,omitempty"`
	Chapters []ChapterRef `json:"chapters,omitempty"`
}

// ChapterRef is one chapter reference ({nid, name}) used in the directory.
type ChapterRef struct {
	NID  int    `json:"nid"`
	Name string `json:"name,omitempty"`
}

// AdItem is one server-rendered ad row for the popup slot.
type AdItem struct {
	URL   string `json:"url,omitempty"`
	Label string `json:"label,omitempty"`
	Image string `json:"image,omitempty"`
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p DetailPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// DisplayName returns the manga display name, falling back to v11's
// "未命名漫画" for the <h1>/alt attributes.
func (m Manga) DisplayName() string {
	if m.Name != "" {
		return m.Name
	}
	return "未命名漫画"
}

// Cover returns the resolved cover URL: pic, else pic_thumb, else "" when the
// image is absent or matches v11's nopic heuristic (the template then renders
// the server-side "暂无封面" placeholder).
func (m Manga) Cover() string {
	pic := strings.TrimSpace(m.Pic)
	if pic == "" {
		pic = strings.TrimSpace(m.PicThumb)
	}
	if isNoPic(pic) {
		return ""
	}
	return pic
}

// Intro returns the detail intro: blurb, falling back to content (v11
// `_m.blurb|default(_m.content|default(""))`).
func (m Manga) Intro() string {
	if m.Blurb != "" {
		return m.Blurb
	}
	return m.Content
}

// AuthorName returns the manga author: author, falling back to writer (v11
// `_m.author|default(_m.writer|default(""))`).
func (m Manga) AuthorName() string {
	if m.Author != "" {
		return m.Author
	}
	return m.Writer
}

// Sources returns the chapter sources that have at least one chapter (v11
// `chapter_sources|filter(s => s.chapters|length > 0)`).
func (m Manga) Sources() []ChapterSource {
	if len(m.ChapterSources) == 0 {
		return nil
	}
	out := make([]ChapterSource, 0, len(m.ChapterSources))
	for _, s := range m.ChapterSources {
		if len(s.Chapters) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// HasChapters reports whether the manga has at least one source with chapters;
// v11 gates the "开始阅读" action and the directory on this.
func (m Manga) HasChapters() bool { return len(m.Sources()) > 0 }

// LatestTitle returns the latest chapter title of the first chapter source
// (v11 `(_chs|last).name`), or "" when there are no chapters.
func (m Manga) LatestTitle() string {
	srcs := m.Sources()
	if len(srcs) == 0 {
		return ""
	}
	chs := srcs[0].Chapters
	if len(chs) == 0 {
		return ""
	}
	return chs[len(chs)-1].Name
}

// ReadHref returns the "开始阅读" target
// `/manga/{id}/{first_sid}/{first_nid}.html`, or "" when there are no chapters
// (the template then renders a disabled action).
func (m Manga) ReadHref() string {
	srcs := m.Sources()
	if len(srcs) == 0 {
		return ""
	}
	first := srcs[0]
	if len(first.Chapters) == 0 {
		return ""
	}
	return m.ChapterHref(first.SID, first.Chapters[0].Number(1))
}

// ChapterHref returns the v11 `url_manga_chapter(id,{sid,nid})` factory default
// link `/manga/{id}/{sid}/{nid}.html`.
func (m Manga) ChapterHref(sid, nid int) string {
	return "/manga/" + strconv.FormatInt(m.ID, 10) + "/" + strconv.Itoa(sid) + "/" + strconv.Itoa(nid) + ".html"
}

// DirectoryTitle returns the directory section heading: the source name when
// there is more than one source and the source has a name, otherwise the v11
// "全部章节" label.
func (m Manga) DirectoryTitle(src ChapterSource) string {
	if len(m.Sources()) > 1 && src.Name != "" {
		return src.Name
	}
	return "全部章节"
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

// PopAd returns the first image-bearing popup ad, or nil (v11 `_popup_ads`
// filter + first).
func (p DetailPage) PopAd() *AdItem {
	for i := range p.PopupAds {
		if p.PopupAds[i].Image != "" {
			return &p.PopupAds[i]
		}
	}
	return nil
}

// DocTitle returns the document <title>: the explicit Title when set, otherwise
// "{name}[or 漫画详情] - {site}" (v11 title block
// `{{ _name != "" ? _name : page_title }} - {{ _doc_site }}`), where an empty
// name falls back to the page_title "漫画详情" and an empty SiteName omits the
// suffix.
func (p DetailPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Manga.Name
	if name == "" {
		name = i18n.T("lulu", "manga_detail", p.Lang, "漫画详情")
	}
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// isNoPic reproduces v11's `_is_nopic` heuristic: the pic is empty, contains
// "[db:", or its final path segment is the nopic/no_pic placeholder name.
func isNoPic(pic string) bool {
	if pic == "" {
		return true
	}
	lc := strings.ToLower(pic)
	if strings.Contains(lc, "[db:") {
		return true
	}
	name := lastPathSegment(lc)
	if name == "nopic" || name == "no_pic" {
		return true
	}
	if strings.HasPrefix(name, "nopic.") || strings.HasPrefix(name, "no_pic.") {
		return true
	}
	return false
}

// lastPathSegment mirrors v11 `_pic_name`: lower-case, backslashes to slashes,
// strip query/fragment, take the final path segment.
func lastPathSegment(lc string) string {
	lc = strings.ReplaceAll(lc, "\\", "/")
	if i := strings.IndexByte(lc, '?'); i >= 0 {
		lc = lc[:i]
	}
	if i := strings.IndexByte(lc, '#'); i >= 0 {
		lc = lc[:i]
	}
	if i := strings.LastIndexByte(lc, '/'); i >= 0 {
		lc = lc[i+1:]
	}
	return lc
}

// Render executes the lulu manga detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}
