// Package artread renders the default theme 文章阅读页 (article/novel reader,
// GET /art/:id/:page and GET /:lang/art/:id/:page, v11 `Art::page()`,
// theme/default/html/art/read.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed read-page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/art/read.twig + widget/popedom_gate.twig):
// the first screen — the document shell (title = `read_page.title ?: 第{n}章
// - art.name - site.name`, meta description = `art.blurb|striptags|slice(0,150)`,
// canonical), the reader top bar (back-to-detail link, book title, chapter
// title + 页码 `page/page_count`), the server-rendered 目录 (chapter list with
// per-chapter read links and the 正在读 marker), the meta line (source name,
// 阅读 count, update date), the article body (raw, pre-resolved HTML) and the
// prev/next chapter nav bar with disabled states — is fully server-rendered
// and readable/navigable without JavaScript. When the page is restricted the
// body renders the v11 popedom gate (会员观看 notice, the optional per-view
// points price and the 确认购买/升级会员 links) instead of the content.
//
// Escaping contract (v11 read.twig):
//
//   - `read_page.content|content_img_url|raw` is trusted body HTML. The
//     content_img_url image-URL rewrite is a config-dependent server-side
//     concern (upload.mode / site.url / remoteurl / image protocol / external
//     proxy) that this render slice does not own; the internal page API must
//     apply it (and any other image-URL normalisation) before handing the
//     content over, exactly like the `img_url`/`mac_url_img` pre-resolution
//     the sibling art_index / art_detail / live_index slices rely on. The
//     renderer then emits the resolved HTML verbatim (ContentHTML) so it is
//     not double-escaped — matching v11's `|raw`.
//   - `read_page.note`, `read_page.title`, `art.name`, `art.source_name` and
//     every other field are plain text and are escaped contextually by
//     html/template (text/attribute/URL), matching v11's auto-escape.
//
// Two deliberate, documented divergences from v11:
//
//  1. The 目录 is rendered as a visible, no-JS-accessible <nav> chapter list.
//     v11 renders it inside an `aria-hidden="true"` drawer toggled by
//     novel-reader.js; without that script the drawer is not reachable, which
//     would break the no-JS first-screen navigation this slice guarantees.
//     The chapter links themselves are identical to v11 (the fixed native read
//     route /art/{id}/{page}, which does not vary with url_rule — see the Art
//     controller doc for the deliberate non-participation of the read route in
//     UrlRuleService).
//
//  2. The v11 popedom gate widget renders rich popedom-upgrade-gate markup with
//     the JS buy/upgrade data attributes (js-popedom-buy-btn); this slice
//     renders the same notice text, the optional points price and the
//     确认购买 (/user/index) / 升级会员 (/user/upgrade) links as a static
//     role=alert block, following the established restricted-gate convention of
//     the default play slice (play.html lock_tips).
//
// Out of scope / not wired here (progressive enhancement driven by JavaScript,
// intentionally absent so the first screen stays readable and navigable without
// JavaScript — they are all deferred to the integrator/theme layer):
//
//   - the reader settings sheet (字号/font controls), the catalog toggle
//     button, the reading-progress / continue buttons and the recharge modal
//     (recharge_modal.twig, a separate widget slice);
//   - the reading-record telemetry spans (mac_ulog_set type=4, mac_guest_history,
//     mac_hits counter marks) — they exist only to be read by
//     mac-ulog-set.js / guest-play-history.js / mac-counter.js and have no
//     first-screen effect without those scripts;
//   - the `art-read.css` / `novel-reader.js` / `guest-play-history.js` peer
//     assets (static resources served by the theme layer, never executed
//     server-side);
//   - the hreflang `page.alternates` set that v11 base.twig emits: this slice
//     keeps the canonical/title/description shell minimal like the sibling
//     art_detail slice, so the integrator may add alternates when the page API
//     supplies them;
//   - the server-side `content_img_url` rewrite itself (see the escaping
//     contract above) and the purchase-state resolution (Read.Restricted and
//     Art.Purchase.Points are pre-resolved by the internal page API / D09
//     ContentUnlockService, not computed here).
//
// The model re-declares the render half of the server-side art read model
// (server/service/catalog/art: Art detail pages + the D09 purchase state +
// the D08 member-access restricted flag) instead of importing it, because the
// SSR module and the server module are separate Go modules; the integrator
// maps the page API's read_page payload straight into ReadPage.
package artread

import (
	"embed"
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
// shared renderer learns to route per theme/page.
var readTmpl = template.Must(i18n.New("read.html", "default").ParseFS(readFS, "read.html"))

// ReadPage is the typed model for the default theme 文章阅读页 first screen.
// Every field that reaches the browser is escaped contextually by html/template
// except Read.Content, which is trusted, already-resolved body HTML emitted
// verbatim (see Read.ContentHTML and the package escaping contract).
type ReadPage struct {
	// SiteName is site.name, used as the <title> fallback suffix.
	SiteName string `json:"site_name,omitempty"`
	// Description is the pre-resolved SEO meta description; empty falls back to
	// Art.Blurb stripped of tags and truncated to 150 runes (v11
	// `art.blurb|striptags|slice(0, 150)`).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, the fixed native
	// read route /art/{id}/{page} with an optional /:lang prefix).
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
// state used by the popedom gate) and UpdatedAt as a pre-formatted date.
type Art struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Blurb is the 简介 text, the source of the derived meta description.
	Blurb string `json:"blurb,omitempty"`
	// SourceName is the content source label (v11 art.source_name); empty
	// renders the 网络 fallback.
	SourceName string `json:"source_name,omitempty"`
	// Hits is the read count (v11 art.hits).
	Hits int64 `json:"hits,omitempty"`
	// UpdatedAt is the pre-formatted update date (v11 art.updated_at|date('Y-m-d')).
	UpdatedAt string `json:"updated_at,omitempty"`
	// Purchase is the D09 view-purchase state (v11 art.purchase).
	Purchase Purchase `json:"purchase,omitempty"`
	// Pages is the chapter list (v11 art.pages). Each entry carries its page
	// number and optional title; the fixed read link is built from Art.ID.
	Pages []Chapter `json:"pages,omitempty"`
}

// Purchase is the article view-purchase state used by the popedom gate
// (v11 art.purchase, a subset of D09 ContentUnlockService::purchaseState).
type Purchase struct {
	// Points is the view price (v11 art.purchase.points); 0 means "member-only,
	// no single-view buy" and hides the 确认购买 link.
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
	// Restricted reports whether the body must render the popedom gate instead
	// of the content (v11 read_page.restricted, resolved by the D08/D09 access
	// + password checks).
	Restricted bool `json:"restricted,omitempty"`
	// Prev is the previous chapter number; 0 means "no previous" (page 1).
	Prev int `json:"prev,omitempty"`
	// Next is the next chapter number; 0 means "no next" (last page).
	Next int `json:"next,omitempty"`
}

// ChapterLabel returns the chapter heading text: the title when set, else
// "第{page}章" (v11 `read_page.title ?: '第' ~ read_page.page ~ '章'`), or ""
// when there is no page number (defensive empty state).
func (p ReadPage) ChapterLabel() string {
	if p.Read.Title != "" {
		return p.Read.Title
	}
	if p.Read.Page > 0 {
		return i18n.Chapter("default", p.Lang, "", p.Read.Page)
	}
	return ""
}

// TitleOr returns the document <title> (v11
// `read_page.title ?: 第{n}章 - art.name - site.name`). It joins the non-empty
// components (chapter label, art name, site name) with " - " so a missing
// component never leaves a dangling separator.
func (p ReadPage) TitleOr() string {
	parts := make([]string, 0, 3)
	if cl := p.ChapterLabel(); cl != "" {
		parts = append(parts, cl)
	}
	if p.Art.Name != "" {
		parts = append(parts, p.Art.Name)
	}
	if p.SiteName != "" {
		parts = append(parts, p.SiteName)
	}
	return strings.Join(parts, " - ")
}

// MetaDescription returns the SEO meta description: the pre-resolved
// Description when set, else the art blurb stripped of tags and truncated to
// 150 runes (v11 `art.blurb|striptags|slice(0, 150)`).
func (p ReadPage) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return truncateRunes(stripTags(p.Art.Blurb), 150)
}

// HasCatalog reports whether the 目录 renders (there is at least one chapter).
func (p ReadPage) HasCatalog() bool { return len(p.Art.Pages) > 0 }

// HasPoints reports whether the popedom gate renders the 确认购买 link (the
// view price is positive, v11 popedom_gate `_buy = _points > 0`).
func (p ReadPage) HasPoints() bool { return p.Art.Purchase.Points > 0 }

// DetailURL is the back-to-detail link target: the fixed native detail route
// /art/{id} (v11 `'/art/' ~ art.id` in the back button).
func (a Art) DetailURL() string {
	return "/art/" + strconv.FormatInt(a.ID, 10)
}

// ChapterURL is the fixed native read route for the given 1-based page
// (v11 `'/art/' ~ art.id ~ '/' ~ p.page`; the read route does not vary with
// url_rule, per the Art controller doc).
func (a Art) ChapterURL(page int) string {
	return "/art/" + strconv.FormatInt(a.ID, 10) + "/" + strconv.Itoa(page)
}

// SourceNameOr returns the meta-line source label, falling back to 网络
// (v11 `art.source_name|default('网络')`).
func (a Art) SourceNameOr() string {
	if a.SourceName != "" {
		return a.SourceName
	}
	return "网络"
}

// Label returns the chapter link text: the title when set, else "第{page}章"
// (v11 `p.title ?: '第' ~ p.page ~ '章'`).
func (c Chapter) Label() string {
	if c.Title != "" {
		return c.Title
	}
	return "第" + strconv.Itoa(c.Page) + "章"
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

// Render executes the default theme 文章阅读页 template into w.
func Render(w io.Writer, p ReadPage) error {
	return readTmpl.Execute(w, p)
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter, used only to derive the meta description from blurb.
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

// truncateRunes truncates s to at most n runes (v11 `slice(0, 150)`).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
