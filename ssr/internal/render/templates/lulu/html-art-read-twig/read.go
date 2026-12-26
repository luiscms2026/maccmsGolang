// Package artread renders the lulu (噜噜视频) theme novel (art) reader page
// (v11 GET /art/:id/:page → Art::page(), theme/lulu/html/art/read.twig) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed read-page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch
// any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/art/read.twig + its partials
// _reader_tools.twig / _reader_toc_drawer.twig / _reader_prefs.twig /
// _reader_toc_replace.twig / _novel_softnav.twig and widget/unlock_gate.twig):
// the first screen — the document shell (title = `read_page.title ?: 第{n}章
// - art.name[_artd_name] - site.name`, meta keywords = art.tags joined by
// comma, meta description = `(art.name ~ ' ' ~ ptitle)|meta_text(150)`,
// canonical), the immersive reader top bar (back-to-detail link, book name,
// chapter title, reading progress "0%"), the article body (the chapter heading
// plus either the raw body HTML + note, or the unlock gate when restricted),
// the prev/next chapter nav bar with disabled states, the 目录 chapter list and
// the mac_hits telemetry markers — is fully server-rendered and readable/
// navigable without JavaScript. When the page is restricted the body renders
// the v11 unlock gate (积分购买/去充值/升级会员 actions) instead of content.
//
// Escaping contract (v11 read.twig):
//
//   - `read_page.content|content_img_url|raw` is trusted body HTML. The
//     content_img_url image-URL rewrite is a config-dependent server-side
//     concern (upload.mode / site.url / remoteurl / image protocol / external
//     proxy) that this render slice does not own; the internal page API must
//     apply it (and any other image-URL normalisation) before handing the
//     content over. The renderer then emits the resolved HTML verbatim
//     (Read.ContentHTML) so it is not double-escaped — matching v11's `|raw`.
//   - `read_page.note`, `read_page.title`, `art.name`, `art.tags` and every
//     other field are plain text and are escaped contextually by html/template
//     (text/attribute/URL), matching v11's auto-escape.
//
// Two deliberate, documented divergences from v11:
//
//  1. The 目录 is rendered as a visible, no-JS-accessible <nav> chapter list.
//     v11 renders it inside an `aria-hidden="true"` drawer toggled by the
//     reader script; without that script the drawer is unreachable, which
//     would break the no-JS first-screen navigation this slice guarantees.
//     The chapter links themselves are identical to v11 (the fixed native read
//     route /art/{id}/{page}, which does not vary with url_rule — see the Art
//     controller doc for the deliberate non-participation of the read route in
//     UrlRuleService).
//
//  2. The back button targets url_art(id) (v11), which resolves through the
//     url_rule engine to the factory-default /art/{id}.html. Because this
//     slice cannot reach the server-side url_rule engine, DetailURL returns
//     the factory-default rule; when a site overrides url_rule.art the
//     internal page API must pre-resolve the detail URL (Art.URL is carried
//     for that purpose and wins when set).
//
// Out of scope / not wired here (progressive enhancement driven by JavaScript,
// intentionally absent so the first screen stays readable and navigable without
// JavaScript — they are all deferred to the integrator/theme layer):
//
//   - the reader tools bar (目录 toggle, 字号 A-/A+ controls, 纸张 sheet) and
//     the paper-theme option sheet (_reader_tools.twig / _reader_prefs.twig);
//   - the htmx soft-nav and reader-exit scripts (_reader_toc_replace.twig /
//     _novel_softnav.twig) and the reading-progress scroll computation;
//   - the `lulu-novels.css` peer asset is referenced (data-k-novel-css and the
//     <link> tag) but served by the theme layer, never executed server-side;
//   - the server-side `content_img_url` rewrite itself (see the escaping
//     contract above) and the purchase-state resolution (Read.Restricted and
//     Art.Purchase.Points are pre-resolved by the internal page API / D09
//     ContentUnlockService, not computed here).
//
// The model re-declares the render half of the server-side art read model
// (server/service/catalog/art detail pages + the D09 purchase state + the D08
// member-access restricted flag) instead of importing it, because the SSR
// module and the server module are separate Go modules; the integrator maps
// the page API's read_page payload straight into ReadPage.
package artread

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed read.html
var readFS embed.FS

// readTmpl parses the embedded template; ParseFS names it by its base name
// ("read.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page. The FuncMap provides the
// helpers v11 read.twig needs that html/template does not have natively: a
// bounded integer add for the 1-based chapter-number fallback, the two-digit
// zero-padding v11 applies to chapter numbers below 10, and the lulu inline
// SVG icon renderer (widget/icon.twig).
var readTmpl = template.Must(i18n.New("read.html", "lulu").Funcs(template.FuncMap{
	"add":     func(a, b int) int { return a + b },
	"pad":     padChapter,
	"svgIcon": svgIcon,
}).ParseFS(readFS, "read.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// novelCSS is the v11 built-in lulu novels stylesheet URL (read.twig page_css
// block and the novel-reader-page data-k-novel-css attribute:
// asset('css/lulu-novels.css')?v=1794764500).
const novelCSS = defaultAssetBase + "/css/lulu-novels.css?v=1794764500"

// iconBodies maps icon.twig names to their inner SVG path markup. These are
// static, trusted strings (never user input); svgIcon embeds them into the
// fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL":   `<path d="m15 18-6-6 6-6"/>`,
	"sparkle":    `<path fill="currentColor" stroke="none" d="M12 2.5l1.2 3.6h3.8l-3 2.2 1.1 3.7L12 9.9 8.9 12l1.1-3.7-3-2.2h3.8L12 2.5z"/><path fill="currentColor" stroke="none" d="M6.2 14.2l.7 2.1H9l-1.7 1.2.6 2.1-1.7-1.2-1.7 1.2.6-2.1-1.7-1.2h2.1l.7-2.1z"/><path fill="currentColor" stroke="none" d="M17.8 14.2l.7 2.1H20.6l-1.7 1.2.6 2.1-1.7-1.2-1.7 1.2.6-2.1-1.7-1.2h2.1l.7-2.1z"/>`,
	"crownSolid": `<path fill="currentColor" stroke="none" d="M12 2.25 8.8 7.1 3.25 5 4.9 16.5h14.2l1.65-11.5-5.55 2.1L12 2.25z"/><path fill="currentColor" stroke="none" d="M5.75 18.25h12.5v2.75H5.75v-2.75z"/>`,
}

// svgIcon renders the lulu icon.twig inline-SVG for the named icon at the given
// size. Unknown names render an empty, aria-hidden SVG body, mirroring the v11
// icon.twig fallback when an icon name is absent.
func svgIcon(name string, size int) template.HTML {
	if size <= 0 {
		size = 20
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, body))
}

// padChapter renders a chapter number with v11's leading zero when below 10
// (_reader_toc_drawer.twig `_pn < 10 ? '0' ~ _pn : _pn`).
func padChapter(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// ReadPage is the typed model for the lulu theme novel reader first screen.
// Every field that reaches the browser is escaped contextually by html/template
// except Read.Content, which is trusted, already-resolved body HTML emitted
// verbatim (see Read.ContentHTML and the package escaping contract).
type ReadPage struct {
	// Title is the explicit SEO title (v11 seo_ai.title); when empty DocTitle
	// falls back to "{chapter}[_detail_name] - {site}".
	Title string `json:"title,omitempty"`
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// DetailName is the SEO title suffix (v11 theme('seos').artd_name),
	// appended as "_detail_name" to the art name in the fallback title.
	DetailName string `json:"detail_name,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, the fixed native read
	// route /art/{id}/{page} with an optional /:lang prefix).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Art is the article entity rendered on the read page.
	Art Art `json:"art"`
	// Read is the current page body (v11 read_page).
	Read Read `json:"read"`
}

// Art is the article entity rendered on the read page. It re-declares the
// render-half of the server-side art detail (server/service/catalog/art) plus
// the read-page enrichments: Pages (the 目录), Purchase (the D09 view-purchase
// state used by the unlock gate) and Tags (the meta keywords source).
type Art struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Tags is the tag name list (v11 art.tags), joined by comma for the meta
	// keywords.
	Tags []string `json:"tags,omitempty"`
	// URL is the pre-resolved detail URL (v11 url_art(id)); it always wins over
	// the factory-default DetailURL fallback.
	URL string `json:"url,omitempty"`
	// Purchase is the D09 view-purchase state (v11 art.purchase).
	Purchase Purchase `json:"purchase,omitempty"`
	// Pages is the chapter list (v11 art.pages). Each entry carries its page
	// number and optional title; the fixed read link is built from Art.ID.
	Pages []Chapter `json:"pages,omitempty"`
}

// Purchase is the article view-purchase state used by the unlock gate
// (v11 art.purchase, a subset of D09 ContentUnlockService::purchaseState).
type Purchase struct {
	// Points is the view price (v11 art.purchase.points); 0 means "member-only,
	// no single-view buy" and hides the 积分购买 action.
	Points int64 `json:"points,omitempty"`
}

// Chapter is one entry of the article table of contents (v11 art.pages item).
type Chapter struct {
	Page  int    `json:"page"`
	Title string `json:"title,omitempty"`
}

// Read is the current page body (v11 read_page: the GET /api/arts/{id}/pages/{page}
// payload shape). Content is the trusted body HTML after the server applied
// content_img_url; Note is plain text.
type Read struct {
	// Page is the current page number (1-based).
	Page int `json:"page"`
	// PageCount is the total page count (v11 read_page.page_count).
	PageCount int `json:"page_count"`
	// Title is the chapter title (v11 read_page.title); empty renders the
	// 第{page}章 fallback.
	Title string `json:"title,omitempty"`
	// Note is the chapter note (v11 read_page.note), rendered as escaped plain
	// text after the body when present and not restricted.
	Note string `json:"note,omitempty"`
	// Content is the chapter body HTML (v11 read_page.content), already
	// content_img_url-resolved by the internal page API; emitted verbatim.
	Content string `json:"content,omitempty"`
	// Restricted reports whether the body must render the unlock gate instead
	// of the content (v11 read_page.restricted, resolved by the D08/D09 access
	// + password checks).
	Restricted bool `json:"restricted,omitempty"`
	// Prev is the previous chapter number; 0 means "no previous" (page 1).
	Prev int `json:"prev,omitempty"`
	// Next is the next chapter number; 0 means "no next" (last page).
	Next int `json:"next,omitempty"`
}

// ChapterLabel returns the chapter heading text: the title when set, else
// "第{page}章" (v11 `read_page.title ?: T.t('read_chapter_n')` with n =
// read_page.page|default(1)). The page number defaults to 1 so a read page
// never renders an empty heading, matching v11's `_p.page|default(1)`.
func (p ReadPage) ChapterLabel() string {
	if p.Read.Title != "" {
		return p.Read.Title
	}
	n := p.Read.Page
	if n < 1 {
		n = 1
	}
	return i18n.Chapter("lulu", p.Lang, "", n)
}

// DocTitle returns the document <title> (v11
// `seo_ai.title ?: (_ptitle ~ ' - ' ~ art.name ~ (_adn) ~ ' - ' ~ _doc_site)`).
// The _artd_name suffix is appended to the art name with an underscore when
// non-empty; empty components are omitted so a missing name/site never leaves a
// dangling separator.
func (p ReadPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	parts := make([]string, 0, 3)
	if cl := p.ChapterLabel(); cl != "" {
		parts = append(parts, cl)
	}
	name := p.Art.Name
	if p.DetailName != "" {
		name += "_" + p.DetailName
	}
	if name != "" {
		parts = append(parts, name)
	}
	if p.SiteName != "" {
		parts = append(parts, p.SiteName)
	}
	return strings.Join(parts, " - ")
}

// MetaKeywords returns the SEO meta keywords (v11 `art.tags|join(',')`),
// empty when there are no tags (the meta tag is then omitted).
func (p ReadPage) MetaKeywords() string {
	return strings.Join(p.Art.Tags, ",")
}

// MetaDescription returns the SEO meta description (v11
// `(art.name ~ ' ' ~ _ptitle)|meta_text(150)`): the art name and chapter label
// joined by a space, tags stripped, whitespace collapsed/trimmed and truncated
// to 150 runes (SocialMeta::plain).
func (p ReadPage) MetaDescription() string {
	return metaText(p.Art.Name+" "+p.ChapterLabel(), 150)
}

// NovelCSS returns the data-k-novel-css asset URL (v11 read.twig page_css).
func (ReadPage) NovelCSS() string { return novelCSS }

// HasCatalog reports whether the 目录 renders (there is at least one chapter).
func (p ReadPage) HasCatalog() bool { return len(p.Art.Pages) > 0 }

// HasPoints reports whether the unlock gate renders the 积分购买 action (the
// view price is positive, v11 unlock_gate `_points > 0`).
func (p ReadPage) HasPoints() bool { return p.Art.Purchase.Points > 0 }

// TocTotal returns the 目录 chapter count (v11 _reader_toc_drawer.twig
// `toc_items|length` with a `toc_fallback_total` fallback to page_count).
func (p ReadPage) TocTotal() int {
	if n := len(p.Art.Pages); n > 0 {
		return n
	}
	return p.Read.PageCount
}

// GateIcon returns the unlock gate icon name: "sparkle" for a points gate,
// "crownSolid" for a member-only gate (v11 unlock_gate `_points > 0 ? 'sparkle'
// : 'crownSolid'`).
func (p ReadPage) GateIcon() string {
	if p.HasPoints() {
		return "sparkle"
	}
	return "crownSolid"
}

// GateIconSize returns the unlock gate icon size (v11 unlock_gate `_icon ==
// 'crownSolid' ? 26 : 28`).
func (p ReadPage) GateIconSize() int {
	if p.HasPoints() {
		return 28
	}
	return 26
}

// GateHint returns the unlock gate hint text (v11 unlock_gate): the per-view
// points price when positive, else the member-only notice.
func (p ReadPage) GateHint() string {
	if p.HasPoints() {
		return i18n.Count("lulu", "unlock_points", p.Lang, p.Art.Purchase.Points)
	}
	return i18n.T("lulu", "card_vip_only", p.Lang, "会员专享")
}

// DetailURL returns the back-to-detail link target: Art.URL when pre-resolved,
// else the factory-default url_rule.art /art/{id}.html (v11 `url_art(art.id)`).
func (a Art) DetailURL() string {
	if a.URL != "" {
		return a.URL
	}
	return "/art/" + strconv.FormatInt(a.ID, 10) + ".html"
}

// ChapterURL is the fixed native read route for the given 1-based page
// (v11 `'/art/' ~ art.id ~ '/' ~ p.page`; the read route does not vary with
// url_rule, per the Art controller doc).
func (a Art) ChapterURL(page int) string {
	return "/art/" + strconv.FormatInt(a.ID, 10) + "/" + strconv.Itoa(page)
}

// Number returns the chapter's display number: c.Page when positive, otherwise
// the 1-based fallback (v11 `p.page|default(loop.index)`).
func (c Chapter) Number(fallback int) int {
	if c.Page > 0 {
		return c.Page
	}
	return fallback
}

// Label returns the chapter link text: the title when set, else "第{n}章"
// (v11 `p.title ?: '第' ~ _pn ~ '章'`).
func (c Chapter) Label(n int) string {
	if c.Title != "" {
		return c.Title
	}
	return "第" + strconv.Itoa(n) + "章"
}

// HasPrev reports whether the previous-chapter link renders.
func (r Read) HasPrev() bool { return r.Prev > 0 }

// HasNext reports whether the next-chapter link renders.
func (r Read) HasNext() bool { return r.Next > 0 }

// ContentHTML returns the chapter body as trusted, already-resolved HTML for
// direct template output (v11 `read_page.content|content_img_url|raw`). The
// content_img_url rewrite must already have been applied by the internal page
// API; emitting it verbatim here avoids double-escaping and matches v11's
// `|raw`.
func (r Read) ContentHTML() template.HTML { return template.HTML(r.Content) }

// Render executes the lulu theme novel reader template into w.
func Render(w io.Writer, p ReadPage) error {
	return readTmpl.Execute(w, p)
}

// metaText reproduces the lulu widget's `meta_text` filter (v11
// SocialMeta::plain / HtmlSanitizer::purify for plain-text meta): strip HTML
// tags, collapse whitespace runs to a single space, trim and truncate to at
// most n runes.
func metaText(s string, n int) string {
	s = stripTags(s)
	s = collapseSpaces(s)
	s = strings.TrimSpace(s)
	return truncateRunes(s, n)
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter, used only to derive the meta description.
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// collapseSpaces collapses any run of whitespace to a single space (v11
// SocialMeta::plain `preg_replace('/\s+/u', ' ', …)`).
func collapseSpaces(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '\f', '\v':
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		default:
			prevSpace = false
			b.WriteRune(r)
		}
	}
	return b.String()
}

// truncateRunes truncates s to at most n runes (v11 `mb_substr(0, n)`).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
