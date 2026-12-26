// Package art_read renders the kanju (看剧) theme article reader page
// (`/art/{id}/{page}`, v11 theme/kanju/html/art/read.twig) as a server-side,
// JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/art/read.twig + layout/base.twig +
// widget/unlock_gate.twig + widget/icon.twig + widget/i18n.twig): read.twig
// renders the standalone reader shell — a back bar carrying the article name
// and a link back to the article detail page (url_art(id)), the chapter title
// and the "page / page_count" progress line, and then either the chapter body
// (raw content plus the optional note) or, when the chapter is restricted, the
// unlock gate (v11 widget/unlock_gate.twig with mid=art, id, sid=page, nid=0
// and points=art.purchase.points). A prev/contents/next navigation row closes
// the page. The first screen — document title/SEO meta, the back bar, the
// chapter title, the body/gate and the navigation — is fully server-rendered.
// The theme's interactive behaviour (htmx fragment swaps, rail/tabbar, unlock
// purchase, progress restore) is progressive enhancement and is intentionally
// absent here so the first screen stays readable and navigable without
// JavaScript.
//
// This package is a self-contained feature slice: it owns the typed reader
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// Deliberate, documented divergences from v11:
//
//  1. content image URL resolution is deferred. v11 renders the chapter body
//     through the `content_img_url` filter (ImageProtocol + ExternalImageProxy
//     + relative-path completion + /upload rewrite), which reads site/upload
//     configuration the standalone SSR module cannot access (SSR only talks to
//     the internal page API and holds no config/DB credentials). The internal
//     page API is expected to apply the equivalent resolution to
//     ReadPage.Content before returning this model; this slice emits Content
//     verbatim as trusted HTML (template.HTML), matching v11's `|raw`.
//
//  2. URL generation is owned by the D05 url_rule service in the server module
//     (server/service/ssr/urlrule), which this standalone ssr module cannot
//     import. The back-bar and 目录 links therefore use the factory-default
//     url_rule.art address /art/{id}.html, and the prev/next links use the
//     fixed native read route /art/{id}/{page} (v11 Art::page — no url_rule
//     template exists for "detail + page suffix", per the Art controller doc),
//     built from the art id exactly like v11's `'/art/' ~ _a.id ~ '/' ~
//     _p.prev/_p.next`.
//
// The model reuses the server-side article read model
// (server/service/catalog/art + ArtPublicService::webArtReadPage's `read_page`
// shape). Because the SSR module and the server module are separate Go
// modules, this package re-declares the render-half of that model instead of
// importing it; the integrator maps the `art` object (id/name/tags/purchase)
// and the `read_page` object (page/page_count/title/note/content/restricted/
// prev/next) straight into Page.
package art_read

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed read.html
var readFS embed.FS

// readTmpl parses the embedded template; ParseFS names it by its base name
// ("read.html"), the name the shared renderer must dispatch to once the embed
// glob includes templates/kanju/html-art-read-twig/*.
var readTmpl = template.Must(i18n.New("read.html", "kanju").ParseFS(readFS, "read.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultChapterTitleFmt is T.t('read_chapter_n', 'zh-Hans') with {n}
	// replaced by the page number ("第%d章").
	DefaultChapterTitleFmt = "第%d章"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') ("返回"), the back-link
	// aria-label (v11 read.twig header bar).
	DefaultBackLabel = "返回"
	// DefaultPrevLabel is T.t('read_prev', 'zh-Hans') ("上一章").
	DefaultPrevLabel = "上一章"
	// DefaultTocLabel is T.t('read_toc', 'zh-Hans') ("目录").
	DefaultTocLabel = "目录"
	// DefaultNextLabel is T.t('read_next', 'zh-Hans') ("下一章").
	DefaultNextLabel = "下一章"
	// DefaultUnlockFail is T.t('unlock_fail', 'zh-Hans') ("解锁失败，请稍后重试"),
	// the data-k-fail attribute of the unlock gate.
	DefaultUnlockFail = "解锁失败，请稍后重试"
	// DefaultUnlockTitle is T.t('unlock_title', 'zh-Hans')
	// ("这部分内容需要解锁后才能阅读").
	DefaultUnlockTitle = "这部分内容需要解锁后才能阅读"
	// DefaultUnlockPointsFmt is T.t('unlock_points', 'zh-Hans') with {n}
	// replaced by the point price ("单次购买需 %d 积分").
	DefaultUnlockPointsFmt = "单次购买需 %d 积分"
	// DefaultUnlockBuy is T.t('unlock_buy', 'zh-Hans') ("积分购买").
	DefaultUnlockBuy = "积分购买"
	// DefaultUnlockRecharge is T.t('unlock_recharge', 'zh-Hans') ("去充值").
	DefaultUnlockRecharge = "去充值"
	// DefaultUnlockUpgrade is T.t('unlock_upgrade', 'zh-Hans') ("升级会员").
	DefaultUnlockUpgrade = "升级会员"
	// MetaDescriptionLength is the v11 `|meta_text(150)` cap on the SEO meta
	// description (mb_substr length in UTF-8 code points).
	MetaDescriptionLength = 150
	// UnlockMid is the fixed mid passed to widget/unlock_gate.twig by read.twig
	// (article content unlock uses mid=art).
	UnlockMid = "art"
	// UnlockDimension is the fixed dimension of the article reader unlock gate
	// (v11 widget/unlock_gate.twig data-dimension="view").
	UnlockDimension = "view"
	// UnlockNid is the fixed nid passed to the unlock gate by read.twig (the
	// article reader has no episode number).
	UnlockNid = 0
)

// Page is the typed model for the kanju theme article reader first screen.
// Every field that reaches the browser is escaped contextually by
// html/template except ReadPage.Content, which is trusted HTML emitted verbatim
// (v11 `content|content_img_url|raw`).
//
// Field names mirror the wire contract the controller (Art::page) supplies:
// site.name, lang, page.canonical, page.alternates, art (id/name/tags/purchase)
// and read_page (page/page_count/title/note/content/restricted/prev/next).
type Page struct {
	// SiteName is the site name used as the <title> suffix (v11
	// `{{ _ptitle }} - {{ _a.name|default('') }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Lang is the active URL language; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical: `/art/{id}/{page}` or
	// `/{lang}/art/{id}/{page}`).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for the enabled languages that
	// still have this page (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// Art is the article entity the chapter belongs to.
	Art Art `json:"art"`
	// ReadPage is the single chapter body (v11 `read_page`, the
	// ArtPublicService::webArtReadPage `page` shape).
	ReadPage ReadPage `json:"read_page"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Art is the article entity rendered on the reader page. It re-declares the
// render-half of the server-side art web detail (server/service/catalog/art)
// restricted to the fields read.twig consumes: id (link building), name (bar
// title / document title / SEO description) and tags (SEO keywords), plus the
// purchase state that feeds the unlock gate's point price.
type Art struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Tags is the resolved tag-name list (v11 art.tags, D03 content_tag
	// names), joined with "," for the SEO keywords meta.
	Tags []string `json:"tags,omitempty"`
	// Purchase is the content-unlock purchase state (v11 art.purchase from
	// ArtPublicService::present()).
	Purchase Purchase `json:"purchase"`
}

// Purchase is the article purchase state (v11 ContentUnlockService::
// purchaseState). read.twig only reads points (the one-time point price, 0 when
// the chapter requires no purchase or is unlocked).
type Purchase struct {
	Points int `json:"points"`
}

// ReadPage is the single chapter body of the reader page (v11 `read_page`).
// Page/PageCount are 1-based; Prev/Next are the adjacent chapter numbers or
// nil (v11 `prev`/`next` are null at the first/last chapter).
type ReadPage struct {
	// Page is the current 1-based chapter number (v11 page).
	Page int `json:"page"`
	// PageCount is the total chapter count (v11 page_count).
	PageCount int `json:"page_count"`
	// Title is the chapter title; empty falls back to "第{page}章" (v11
	// `_p.title` and the read_chapter_n fallback).
	Title string `json:"title,omitempty"`
	// Note is the chapter note, rendered as escaped plain text (v11 _p.note).
	Note string `json:"note,omitempty"`
	// Content is the chapter body HTML (v11 _p.content); emitted verbatim as
	// trusted HTML (template.HTML) after the internal page API applies the
	// content_img_url equivalent (see the package comment).
	Content string `json:"content,omitempty"`
	// Restricted gates the body: true renders the unlock gate and hides
	// content/note (v11 _p.restricted).
	Restricted bool `json:"restricted"`
	// Prev is the previous chapter number, nil at the first chapter
	// (v11 _p.prev).
	Prev *int `json:"prev"`
	// Next is the next chapter number, nil at the last chapter (v11 _p.next).
	Next *int `json:"next"`
}

// LangOr returns Lang, falling back to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// PageOr returns the current chapter number, defaulting to 1 (v11
// `_p.page|default(1)`).
func (r ReadPage) PageOr() int {
	if r.Page < 1 {
		return 1
	}
	return r.Page
}

// PageCountOr returns the chapter count, defaulting to 1 (v11
// `_p.page_count|default(1)`).
func (r ReadPage) PageCountOr() int {
	if r.PageCount < 1 {
		return 1
	}
	return r.PageCount
}

// TitleOr returns the chapter title, falling back to "第{page}章" (v11
// `_p.title ?: T.t('read_chapter_n')|replace({'{n}': _p.page|default(1)})`).
func (r ReadPage) TitleOr() string {
	if r.Title != "" {
		return r.Title
	}
	return fmt.Sprintf(DefaultChapterTitleFmt, r.PageOr())
}

// PageTitleOr returns the chapter title used by the page (delegates to
// ReadPage.TitleOr).
func (p Page) PageTitleOr() string {
	return i18n.Chapter("kanju", p.Lang, p.ReadPage.Title, p.ReadPage.PageOr())
}

// DocTitle returns the document <title>: `{chapter title} - {art name} -
// {site name}` (v11 title block). The name/site parts are always joined with
// " - " even when empty, matching v11's unconditional
// `{{ _ptitle }} - {{ _a.name }} - {{ site.name }}` (the name defaults to an
// empty string via Twig's `default` filter).
func (p Page) DocTitle() string {
	return strings.Join([]string{p.PageTitleOr(), p.Art.Name, p.SiteName}, " - ")
}

// Keywords returns the SEO keywords meta value: the art tags joined with ","
// (v11 `_a.tags|join(',')`), or "" when there are no tags (the meta is then
// omitted by the template).
func (p Page) Keywords() string {
	return strings.Join(p.Art.Tags, ",")
}

// metaWS collapses any whitespace run to a single space (v11 meta_text's
// `preg_replace('/\s+/u', ' ', …)`).
var metaWS = regexp.MustCompile(`\s+`)

// MetaDescription returns the SEO meta description: `(art.name + ' ' +
// chapter title)` collapsed to single spaces, trimmed and truncated to
// MetaDescriptionLength runes (v11 `…|meta_text(150)`). The inputs are plain
// text, so strip_tags/entity-decode from v11's SocialMeta::plain are no-ops
// here.
func (p Page) MetaDescription() string {
	return metaText(p.Art.Name+" "+p.PageTitleOr(), MetaDescriptionLength)
}

func metaText(s string, n int) string {
	s = strings.TrimSpace(metaWS.ReplaceAllString(s, " "))
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// ArtURL returns the back-bar/目录 link target: the factory-default url_rule.art
// address /art/{id}.html (v11 `url_art(_a.id)`).
func (p Page) ArtURL() string {
	return DefaultArtURL(p.Art.ID)
}

// PrevURL returns the previous-chapter link target: the fixed native read route
// /art/{id}/{prev} (v11 `'/art/' ~ _a.id ~ '/' ~ _p.prev`), or "" when Prev is
// nil.
func (p Page) PrevURL() string {
	if p.ReadPage.Prev == nil {
		return ""
	}
	return ChapterURL(p.Art.ID, *p.ReadPage.Prev)
}

// NextURL returns the next-chapter link target: /art/{id}/{next}, or "" when
// Next is nil.
func (p Page) NextURL() string {
	if p.ReadPage.Next == nil {
		return ""
	}
	return ChapterURL(p.Art.ID, *p.ReadPage.Next)
}

// ContentHTML returns the chapter body as trusted HTML for direct template
// output (v11 `_p.content|content_img_url|raw`). The content field carries the
// article body HTML with image URLs already resolved by the internal page API;
// emitting it verbatim — rather than letting html/template escape it — matches
// v11's `|raw`.
func (r ReadPage) ContentHTML() template.HTML {
	return template.HTML(r.Content)
}

// UnlockPointsText returns the unlock hint text ("单次购买需 {points} 积分") or
// "" when the chapter is free (points == 0), matching v11's `_points > 0`
// guard that renders the hint and the buy button only for paid chapters.
func (p Page) UnlockPointsText() string {
	if p.Art.Purchase.Points <= 0 {
		return ""
	}
	return i18n.Count("kanju", "unlock_points", p.Lang, p.Art.Purchase.Points)
}

// DefaultArtURL returns the factory-default url_rule.art address:
// /art/{id}.html.
func DefaultArtURL(id int64) string {
	return "/art/" + strconv.FormatInt(id, 10) + ".html"
}

// ChapterURL returns the fixed native read route for the given 1-based page
// (v11 `'/art/' ~ id ~ '/' ~ page`).
func ChapterURL(id int64, page int) string {
	return "/art/" + strconv.FormatInt(id, 10) + "/" + strconv.Itoa(page)
}

// Render executes the kanju article reader template into w.
func Render(w io.Writer, p Page) error {
	return readTmpl.Execute(w, p)
}
