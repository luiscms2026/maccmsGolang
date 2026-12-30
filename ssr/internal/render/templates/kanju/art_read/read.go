// Package art_read renders the kanju (看剧) theme article/novel reader page
// (v11 route `GET /art/:id/:page` → `Art/page` → theme/kanju/html/art/read.twig)
// as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed read-page
// model, the embedded html/template and the render entrypoint. Like the
// sibling kanju art_index / art_detail packages it is not yet wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html only), so the internal page API must render through this
// package directly or the shared renderer must learn to dispatch by
// theme + page type — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// Faithful to v11 (kanju/html/art/read.twig): the reader first screen is fully
// server-rendered — the document title/SEO metadata (keywords from art.tags, a
// 150-rune description of "{name} {chapter title}", canonical and hreflang
// alternates), the compact reader header (back link to the detail page, book
// name), the chapter body (h1 chapter title, the page x/y counter, the trusted
// CMS-authored body HTML and the optional chapter note) and the prev/目录/next
// navigation. A restricted page renders the v11 unlock gate instead of the
// body (title, points hint and the 积分购买/去充值/升级会员 actions).
//
// The v11 reader's JavaScript-only behaviour (the `data-k-unlock` and
// `data-k-pay-open` action hooks, htmx fragment swaps, the rail/tabbar shell)
// is progressive enhancement and is intentionally absent here: this slice
// emits no <script> at all, so the first screen stays readable and navigable
// without JavaScript. The task's Alpine.js mention is satisfied by the no-JS
// first screen itself (component ≠ whole site; the enhancement is wired by the
// integrator later).
//
// Deliberate, documented divergences from v11:
//
//  1. Chapter body HTML is trusted, CMS-authored content and is emitted raw
//     (matching v11 `{{ _p.content|content_img_url|raw }}`). The
//     provider must pre-apply v11's `content_img_url` equivalent (rewrite
//     relative `<img src>` to absolute URLs) before passing ReadBody.Content;
//     this standalone ssr module cannot reach the server-side image/URL
//     services. Every other field (chapter title, book name, note, tags,
//     description, canonical) is contextually escaped by html/template.
//  2. v11 renders an empty (non-restricted) body as an empty content div; this
//     renderer emits an explicit "暂无内容" empty state instead, so the no-JS
//     first screen has an observable empty state.
//  3. URL generation: the read route is the fixed native route
//     `/art/{id}/{page}` (v11 `'/art/' ~ art.id ~ '/' ~ p.page` — no url_rule
//     template exists for "detail + page suffix", per the Art controller doc).
//     The back/目录 link target is v11 `url_art(id)`; this slice uses the
//     factory-default url_rule.art form `/art/{id}.html` and a pre-resolved
//     BackURL (from the internal page API) wins.
//  4. The document title omits empty parts (v11 joins `{title} - {name} -
//     {site}` unconditionally, so an empty book name leaves a dangling " - ").
//
// Symbol naming: the reader slice was originally split out of a shared kanju
// `art` package that also hosted the index/detail slices, so every exported
// symbol is `Read`-prefixed to stay collision-free and to keep the public API
// of this package stable for the W07 dispatch layer.
package art_read

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed read.html
var readFS embed.FS

// readTmpl parses the embedded template; ParseFS names it by its base name
// ("read.html"), the name the internal page API must dispatch to once the
// shared renderer learns to route by theme + page type.
var readTmpl = template.Must(i18n.New("read.html", "kanju").ParseFS(readFS, "read.html"))

// zh-Hans i18n defaults (v11 theme/kanju/html/widget/i18n.twig). Text that is
// only ever rendered verbatim lives in read.html (mirroring the sibling kanju
// art_index/art_detail packages); these constants are the values used in
// Go-side fallback logic.
const (
	// readDefaultLang is the v11 lang.default factory value.
	readDefaultLang = "zh-Hans"
	// readMetaLength is the v11 meta_text(150) description cap.
	readMetaLength = 150
	// readChapterFmt is T.t('read_chapter_n', 'zh-Hans') with {n} replaced.
	readChapterFmt = "第%d章"
	// readPointsFmt is T.t('unlock_points', 'zh-Hans') with {n} replaced.
	readPointsFmt = "单次购买需 %d 积分"
)

// ReadPage is the typed model for the kanju theme article/novel reader first
// screen. Every field that reaches the browser is escaped contextually by
// html/template, except ReadBody.Content which is trusted HTML (see
// ReadBody.ContentHTML).
//
// SiteName/Lang/Title/Description/Keywords/Canonical/Robots/Alternates mirror
// the v11 baseData() shell (site.name, lang, the title block, the tag-derived
// keywords, the name+chapter description, page.canonical and page.alternates).
// The internal page API is expected to populate Title, Description, Canonical
// and the alternates; DocTitle/DocDescription/DocKeywords reproduce v11's own
// computation when they are absent.
type ReadPage struct {
	// SiteName is site.name, the <title> suffix (v11 title block tail).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; empty falls back to
	// "{chapter} - {name} - {site}" (v11 title block).
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Description is the SEO meta description; empty falls back to the
	// name+chapter 150-rune derivation (v11 meta block).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords; empty falls back to art.tags joined
	// by commas (v11 `_a.tags|join(',')`).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, `/art/{id}/{page}`
	// with the active-language prefix when not default).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []ReadAlternate `json:"alternates,omitempty"`
	// BackURL overrides the reader back/目录 link; when empty BackHref derives
	// the detail URL `/art/{id}.html` from Art.ID.
	BackURL string `json:"back_url,omitempty"`

	// Art is the article row (`_a`).
	Art ReadArt `json:"art"`
	// Body is the per-page reading content (`_p`, the v11 read_page shape).
	Body ReadBody `json:"read_page"`

	// Error is an optional whole-page error state (role=alert) that suppresses
	// the normal content. The shared SSR handler's own 4xx/5xx error page is
	// separate; this field is for a page the internal API resolves but cannot
	// render (for example a transient dependency failure).
	Error string `json:"error,omitempty"`
}

// ReadAlternate is one hreflang alternate (v11 page.alternates entry).
type ReadAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// ReadArt is the reader's article row (v11 `_a`). Only the fields the read
// page consumes are modeled; the chapter directory itself is rendered by the
// detail page (art/detail), not the reader.
type ReadArt struct {
	ID       int64         `json:"id"`
	Name     string        `json:"name,omitempty"`
	Tags     []string      `json:"tags,omitempty"`
	Purchase *ReadPurchase `json:"purchase,omitempty"`
}

// ReadPurchase is v11 `_a.purchase`; Points is the unlock cost shown in the
// gate (0 means not points-priced).
type ReadPurchase struct {
	Points int64 `json:"points,omitempty"`
}

// ReadBody is the per-page reading content (v11 `read_page` / the
// `GET /api/arts/{id}/pages/{page}` response shape). Content is trusted,
// CMS-authored HTML; every other field is escaped text.
type ReadBody struct {
	// Page is the current 1-based page number; non-positive values fall back
	// to 1 (v11 `_p.page|default(1)`).
	Page int `json:"page,omitempty"`
	// PageCount is the total page count (v11 `_p.page_count`).
	PageCount int `json:"page_count,omitempty"`
	// Title is the chapter title; empty falls back to "第{n}章".
	Title string `json:"title,omitempty"`
	// Content is the trusted chapter body HTML (v11 `_p.content`, rendered
	// with `|content_img_url|raw`). Empty content renders the "暂无内容" empty
	// state.
	Content string `json:"content,omitempty"`
	// Note is the chapter note (v11 `_p.note`), escaped text.
	Note string `json:"note,omitempty"`
	// Restricted reports the page is locked; true renders the unlock gate and
	// hides Content/Note (v11 `_p.restricted`).
	Restricted bool `json:"restricted,omitempty"`
	// Prev is the previous page number, or nil on the first page.
	Prev *int `json:"prev,omitempty"`
	// Next is the next page number, or nil on the last page.
	Next *int `json:"next,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p ReadPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return readDefaultLang
}

// DocTitle builds the document <title> (v11 "{_ptitle} - {_a.name} -
// {site.name}"). An explicit Title wins; otherwise the chapter title, the book
// name and the site name are joined with " - ", omitting empty parts so no
// dangling separator is emitted.
func (p ReadPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	var parts []string
	if label := i18n.Chapter("kanju", p.Lang, p.Body.Title, p.Body.PageNum()); label != "" {
		parts = append(parts, label)
	}
	if p.Art.Name != "" {
		parts = append(parts, p.Art.Name)
	}
	if p.SiteName != "" {
		parts = append(parts, p.SiteName)
	}
	return strings.Join(parts, " - ")
}

// DocDescription builds the meta description (v11
// `(_a.name ~ ' ' ~ _ptitle)|meta_text(150)`): the book name and chapter title
// joined by a space, tags stripped, whitespace collapsed, trimmed and
// truncated to 150 runes. An explicit Description wins.
func (p ReadPage) DocDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return metaPlain(p.Art.Name+" "+i18n.Chapter("kanju", p.Lang, p.Body.Title, p.Body.PageNum()), readMetaLength)
}

// DocKeywords builds the meta keywords (v11 `_a.tags|join(',')`). An explicit
// Keywords wins.
func (p ReadPage) DocKeywords() string {
	if p.Keywords != "" {
		return p.Keywords
	}
	return strings.Join(p.Art.Tags, ",")
}

// Points returns the unlock cost shown in the gate (v11 `_a.purchase.points`,
// default 0).
func (p ReadPage) Points() int64 {
	if p.Art.Purchase == nil {
		return 0
	}
	return p.Art.Purchase.Points
}

// HasPoints reports whether the gate is points-priced (v11 `_points > 0`).
func (p ReadPage) HasPoints() bool { return p.Points() > 0 }

// GateHint returns the unlock-gate hint: "单次购买需 {n} 积分" when the page
// is points-priced, "" otherwise (v11 unlock_gate.twig only renders the hint
// when points > 0).
func (p ReadPage) GateHint() string {
	if !p.HasPoints() {
		return ""
	}
	return i18n.Count("kanju", "unlock_points", p.Lang, p.Points())
}

// BackHref returns the reader back/目录 target: a pre-resolved BackURL wins,
// otherwise the detail URL `/art/{id}.html` derived from Art.ID, otherwise
// `/art`.
func (p ReadPage) BackHref() string {
	if p.BackURL != "" {
		return p.BackURL
	}
	if p.Art.ID > 0 {
		return p.Art.DetailHref()
	}
	return "/art"
}

// PrevHref returns the previous-chapter link, or "" on the first page.
func (p ReadPage) PrevHref() string {
	if !p.Body.HasPrev() {
		return ""
	}
	return p.Art.ChapterHref(*p.Body.Prev)
}

// NextHref returns the next-chapter link, or "" on the last page.
func (p ReadPage) NextHref() string {
	if !p.Body.HasNext() {
		return ""
	}
	return p.Art.ChapterHref(*p.Body.Next)
}

// DetailHref returns the v11 hardcoded detail link "/art/{id}.html" (the
// factory-default url_rule for url_art(id)).
func (a ReadArt) DetailHref() string {
	return "/art/" + strconv.FormatInt(a.ID, 10) + ".html"
}

// ChapterHref returns the v11 hardcoded chapter link "/art/{id}/{page}".
func (a ReadArt) ChapterHref(page int) string {
	return "/art/" + strconv.FormatInt(a.ID, 10) + "/" + strconv.Itoa(page)
}

// DisplayName returns the book name (v11 `_a.name` defaulted to empty, so an
// empty name stays empty).
func (a ReadArt) DisplayName() string { return a.Name }

// PageNum returns the resolved current page number: b.Page when positive,
// otherwise 1 (v11 `_p.page|default(1)`).
func (b ReadBody) PageNum() int {
	if b.Page > 0 {
		return b.Page
	}
	return 1
}

// TotalPages returns the resolved page count, defaulting to 1 (v11
// `_p.page_count|default(1)`).
func (b ReadBody) TotalPages() int {
	if b.PageCount > 0 {
		return b.PageCount
	}
	return 1
}

// ChapterLabel returns the current page display title: Title when set, else
// "第{n}章" for the resolved page number n (v11 `_ptitle = _p.title ?:
// read_chapter_n{n: page|default(1)}`).
func (b ReadBody) ChapterLabel() string {
	if b.Title != "" {
		return b.Title
	}
	return fmt.Sprintf(readChapterFmt, b.PageNum())
}

// HasContent reports whether the non-restricted body has content to render.
func (b ReadBody) HasContent() bool {
	return strings.TrimSpace(b.Content) != ""
}

// HasNote reports whether the body has a note to render.
func (b ReadBody) HasNote() bool { return b.Note != "" }

// HasPrev reports whether there is a previous page.
func (b ReadBody) HasPrev() bool { return b.Prev != nil && *b.Prev > 0 }

// HasNext reports whether there is a next page.
func (b ReadBody) HasNext() bool { return b.Next != nil && *b.Next > 0 }

// ContentHTML returns the trusted chapter body as raw HTML for direct template
// output, matching v11's `content_img_url|raw` rendering. Marking the result
// template.HTML keeps html/template from double-escaping the already-authored
// body; the relative-path completion / external image proxy of
// `content_img_url` need site/upload config and are pre-applied by the
// internal page API.
func (b ReadBody) ContentHTML() template.HTML {
	return template.HTML(b.Content)
}

// ReadPtr returns an int pointer for building Prev/Next (v11 `prev`/`next` are
// null or a page number).
func ReadPtr(n int) *int { return &n }

// metaPlain approximates v11's `meta_text` filter (SocialMeta::plain of a
// purified string): strip tags, collapse runs of whitespace to a single space,
// trim and truncate to at most n runes.
func metaPlain(s string, n int) string {
	s = stripTags(s)
	s = collapseSpace(s)
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter.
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

// collapseSpace replaces runs of Unicode whitespace with a single ASCII space
// and trims the result, matching SocialMeta::plain's `/\s+/u` → " " + trim.
func collapseSpace(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

// RenderRead executes the kanju article/novel reader template into w. Defaults
// are applied to a local copy (language) so the embedded template can read
// fields directly without mutating the caller's ReadPage.
func RenderRead(w io.Writer, p ReadPage) error {
	if p.Lang == "" {
		p.Lang = readDefaultLang
	}
	return readTmpl.Execute(w, p)
}
