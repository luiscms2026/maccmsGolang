// Package art_detail renders the lulu (噜噜视频) theme novel (art) detail page
// as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. Like the
// sibling lulu vod detail package (templates/lulu/vod_detail), it is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme and page — that wiring is pending integration (待联调).
//
// Faithful to v11 theme/lulu/html/art/detail.twig and its components
// (_compact_detail_bar.twig, _popup_ad.twig): the document title/SEO metadata
// (keywords, description, Open Graph and Twitter cards), the compact back
// bar, the novel hero (cover, name, "小说"/remarks badges, latest chapter /
// update time / hits metadata, intro and the "开始阅读" action), the full
// chapter directory (including its "暂无章节" empty state) and the
// server-rendered popup ad slot are all produced without JavaScript. The
// theme's reader-exit back navigation, popup-close button, cover onerror
// fallback and the hits counter are progressive enhancement and are
// intentionally absent here so the first screen stays readable without JS.
//
// Two deliberate, documented divergences from v11:
//
//  1. v11 renders the missing/nopic cover as a theme SVG asset
//     (asset('images/placeholder/novel-cover.svg')) resolved through the
//     asset()/img_url helpers; the Go renderer emits a text "暂无封面"
//     placeholder instead, because asset URL resolution is owned by the D05/06
//     server-side services this standalone ssr module cannot import. The nopic
//     detection rule itself ([db:, nopic/no_pic filenames) is reproduced in
//     Art.Cover so a stored "no picture" row still falls back to the
//     placeholder.
//
//  2. The read/chapter URLs keep v11's hardcoded "/art/{id}/{page}" form.
//     The raw IDs and page numbers are carried on the model; the provider is
//     responsible for any url_rule normalization. The renderer never invents a
//     URL scheme.
//
// JSON-LD structured data is intentionally omitted: D05 domain note H.3 marks
// whether structured data must land this round as a pending author decision
// (the sibling vod detail package makes the same documented omission).
package art_detail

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
// integer add for the 1-based chapter fallback numbers and the two-digit
// zero-padding v11 applies to chapter numbers below 10.
var detailTmpl = template.Must(i18n.New("detail.html", "lulu").Funcs(template.FuncMap{
	// add is the bounded integer add used to turn the 0-based range index into
	// the v11 loop.index (1-based) chapter fallback number.
	"add": func(a, b int) int { return a + b },
	// pad renders a chapter number with v11's leading zero when below 10
	// (`_pn < 10 ? '0' ~ _pn : _pn`).
	"pad": func(n int) string {
		if n < 10 {
			return "0" + strconv.Itoa(n)
		}
		return strconv.Itoa(n)
	},
}).ParseFS(detailFS, "detail.html"))

// DetailPage is the typed model for the lulu theme novel detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type DetailPage struct {
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 seo_ai.title). When empty, DocTitle
	// falls back to "{name}[_detail_name] - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (also fed to og:url when set).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// DetailName is the SEO title suffix (v11 theme('seos').artd_name),
	// appended as "_detail_name" between the novel name and the site suffix.
	DetailName string `json:"detail_name,omitempty"`
	// BackHref is the compact bar back target (v11 back_href), defaulting to
	// "/art" in the template when empty.
	BackHref string `json:"back_href,omitempty"`

	// Art is the detail novel row.
	Art Art `json:"art"`

	// PopupAds is the 弹窗广告 slot (v11 ad_slot_rows('弹窗广告') fallback
	// 'popup'). Rows without an image are filtered out at render time and only
	// the first image-bearing row is rendered, mirroring v11's `|filter` +
	// `|first` chain.
	PopupAds []AdItem `json:"popup_ads,omitempty"`
}

// Art is the detail novel row. Pages is the chapter list (each page carries its
// own number and title; the provider has already resolved the v11 page/title
// columns).
type Art struct {
	ID        int64  `json:"id"`
	Name      string `json:"name,omitempty"`
	Pic       string `json:"pic,omitempty"`
	PicThumb  string `json:"pic_thumb,omitempty"`
	Remarks   string `json:"remarks,omitempty"`
	Blurb     string `json:"blurb,omitempty"`
	Hits      int64  `json:"hits,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Pages     []Page `json:"pages,omitempty"`
}

// Page is one chapter in the directory.
type Page struct {
	// Page is the chapter number; when it is not positive the renderer falls
	// back to the 1-based loop position (v11 `p.page|default(loop.index)`).
	Page  int    `json:"page,omitempty"`
	Title string `json:"title,omitempty"`
}

// AdItem is one server-rendered ad row for the popup slot.
type AdItem struct {
	URL   string `json:"url,omitempty"`
	Label string `json:"label,omitempty"`
	Image string `json:"image,omitempty"`
}

// DisplayName returns the novel display name, falling back to v11's
// "未命名小说" for the <h1>/alt attributes.
func (a Art) DisplayName() string {
	if a.Name != "" {
		return a.Name
	}
	return "未命名小说"
}

// Cover returns the resolved cover URL: pic, else pic_thumb, else "" when the
// image is absent or matches v11's nopic heuristic (the template then renders
// the server-side "暂无封面" placeholder).
func (a Art) Cover() string {
	pic := strings.TrimSpace(a.Pic)
	if pic == "" {
		pic = strings.TrimSpace(a.PicThumb)
	}
	if isNoPic(pic) {
		return ""
	}
	return pic
}

// PageCount returns the number of chapters (v11 `_pages|length`).
func (a Art) PageCount() int {
	return len(a.Pages)
}

// HasPages reports whether the novel has at least one chapter; v11 gates the
// "开始阅读" action and the directory body on `_count > 0`.
func (a Art) HasPages() bool {
	return len(a.Pages) > 0
}

// LatestTitle returns the last chapter title (v11 `(pages|last).title`), or ""
// when the novel has no chapters.
func (a Art) LatestTitle() string {
	if n := len(a.Pages); n > 0 {
		return a.Pages[n-1].Title
	}
	return ""
}

// FirstPage returns the first chapter's number, or 1 when there are none
// (v11 `(pages|first).page|default(1)`).
func (a Art) FirstPage() int {
	if len(a.Pages) > 0 {
		return a.Pages[0].Number(1)
	}
	return 1
}

// ReadHref returns the "开始阅读" target: "/art/{id}/{first_page}", or "" when
// the novel has no chapters (the template then renders a disabled action).
func (a Art) ReadHref() string {
	if !a.HasPages() {
		return ""
	}
	return a.ChapterHref(a.FirstPage())
}

// ChapterHref returns the v11 hardcoded chapter link "/art/{id}/{page}".
func (a Art) ChapterHref(page int) string {
	return "/art/" + strconv.FormatInt(a.ID, 10) + "/" + strconv.Itoa(page)
}

// Number returns the chapter's display number: p.Page when it is positive,
// otherwise the 1-based fallback (v11 `p.page|default(loop.index)`).
func (p Page) Number(fallback int) int {
	if p.Page > 0 {
		return p.Page
	}
	return fallback
}

// ChapterTitle returns the chapter label: the explicit title when set,
// otherwise v11's "第{n}章" fallback for the resolved number n.
func (p Page) ChapterTitle(n int) string {
	if p.Title != "" {
		return p.Title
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

// DocTitle returns the document title: the explicit Title when set, otherwise
// "{name}[_detail_name] - {site}" (v11 title block), where an empty name falls
// back to the page_title "文章详情" and an empty SiteName omits the suffix.
func (p DetailPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Art.Name
	if name == "" {
		name = i18n.T("lulu", "art_detail", p.Lang, "文章详情")
	}
	if p.DetailName != "" {
		name += "_" + p.DetailName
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

// Render executes the lulu art detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}
