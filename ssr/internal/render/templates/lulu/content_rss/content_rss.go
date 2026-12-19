// Package content_rss renders the lulu (噜噜视频) theme single-content RSS feed
// (`GET /<module>/rss/<id>`, v11 `ContentRss/show`, issue #650 / #696) as a
// server-side RSS 2.0 XML document. It is a self-contained feature slice: it
// owns the typed page model, the embedded template and the render entrypoint.
//
// Faithful to v11 (app/web/controller/ContentRss.php + app/common/service/rss/
// ContentRssService.php + theme/lulu/html/plot/rss.twig, which is the same
// channel shape as theme/default/html/{vod,art,actor,role,topic,website,plot}/
// rss.twig): the document is
//
//	<?xml version="1.0" encoding="UTF-8" ?>
//	<rss version="2.0"><channel>
//	  <title>{{ rss.title }}</title>
//	  <link>{{ rss.link }}</link>
//	  <description>{{ rss.description }}</description>
//	  <language>{{ rss.language }}</language>
//	  <generator>{{ rss.generator }}</generator>
//	  <webmaster>{{ rss.webmaster }}</webmaster>
//	</channel></rss>
//
// where title is the content name, link is the canonical absolute detail URL,
// description is the blurb (or body) stripped of tags and truncated to 200
// characters, language the active language, generator the site base URL and
// webmaster the site email. The fields are XML-text-cleaned and then
// contextually escaped, so the feed stays well-formed even when a title
// contains `<`, `&`, `]]>` or XML 1.0 control characters (v11
// ContentRssService::xmlText + Twig auto-escaping).
//
// v11 theme discrepancy (recorded, not silently rewritten — B02): in the lulu
// theme only `plot/rss.twig` emits a real RSS channel. Every other module's
// `rss.twig` (vod/art/actor/role/topic/website) extends
// `lulu/html/_generic/detail.twig`, whose `_it` fallback chain reads
// `item → detail → art → manga → topic → actor → role → live → website → {}`.
// The controller hands the fetched item over under the module key
// (`vod`/`art`/`actor`/`role`/`topic`/`website`), so for `art/actor/role/
// topic/website` the `_it` chain resolves to the item and those files render
// the HTML detail body; for `vod` (whose key is absent from the chain) they
// render an empty HTML shell. All of them are still served as `text/xml` — a
// v11 legacy placeholder, not a usable feed. The test-verified, contract-level
// behaviour (tests/Feature/Rss/ContentRssIssue650HttpTest.php, which runs the
// default theme where every module emits RSS, and PlotRssIssue696HttpTest.php)
// is the XML feed, so this package reproduces that channel shape and registers
// the lulu non-plot stub as a documented difference rather than recreating an
// HTML detail page mislabelled as XML.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/lulu/*/*.html`，
//     因此本模板尚未进入受信模板集，`render.Render` 以 `rss.html` 查不到它。
//  2. 前台内部页面 API 需在 lulu 主题 `/<module>/rss/<id>` 命中 "miss" 时
//     返回 `template: "rss.html"`（与 ParseFS 基名一致）并携带本包 RssPage
//     的 wire 形状（`rss` 六字段 + `module`/`lang`），且响应 Content-Type 为
//     `text/xml; charset=utf-8`（v11 ContentRss::show）。
//  3. 缺失/未审核/回收站/当前语言不可见 → 内部 API 返回 404，不落到本模板
//     （v11 ContentRssService::page() 返回 null → HttpException(404)）；本包
//     只渲染 API 交给它的 feed，不渲染错误页。
//  4. 描述派生（strip_tags + mb_substr 200）与 XML 1.0 控制字符清洗在 v11
//     属 service 层（ContentRssService::page/xmlText）；本包仅做渲染侧防御
//     （xmlText 再清洗一次，幂等），权威清洗由服务端内部 API 承担。
package content_rss

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed rss.html
var rssFS embed.FS

// rssTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "rss.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/lulu/content_rss/*.html.
var rssTmpl = template.Must(template.ParseFS(rssFS, "rss.html"))

// defaultLanguage is the v11 default enabled language. The page matrix currently
// only enables zh-Hans, so a missing language field falls back to it.
const defaultLanguage = "zh-Hans"

// xmlDecl is the XML declaration emitted before the template body. html/template
// would escape the leading `<?` of a declaration written inside rss.html, so it
// is written verbatim by Render instead (it is a trusted constant, never user
// input).
const xmlDecl = `<?xml version="1.0" encoding="UTF-8" ?>` + "\n"

// RssPage is the typed model for the lulu single-content RSS feed. It mirrors
// the v11 template data: the `rss` channel block (ContentRssService::page())
// plus the resolved `module` and `lang`.
type RssPage struct {
	// Module is the content module key (vod/art/actor/role/topic/website/plot),
	// used only for diagnostics and the wire contract; the RSS channel does not
	// depend on it.
	Module string `json:"module,omitempty"`
	// Lang is the active language; used as the <language> fallback when
	// RSS.Language is empty. Empty defaults to defaultLanguage.
	Lang string `json:"lang,omitempty"`
	// RSS carries the precomputed channel fields supplied by the internal page
	// API (v11 rss.* from ContentRssService::page()).
	RSS Channel `json:"rss"`
}

// Channel is the RSS 2.0 channel block (v11 `rss` template data).
type Channel struct {
	// Title is the content name (v11 rss.title).
	Title string `json:"title,omitempty"`
	// Link is the canonical absolute detail URL (v11 rss.link).
	Link string `json:"link,omitempty"`
	// Description is the blurb-or-body synopsis, tags stripped and truncated to
	// 200 characters (v11 ContentRssService::DESCRIPTION_LENGTH).
	Description string `json:"description,omitempty"`
	// Language is the active language tag (v11 rss.language).
	Language string `json:"language,omitempty"`
	// Generator is the site base URL (v11 rss.generator).
	Generator string `json:"generator,omitempty"`
	// Webmaster is the site email (v11 rss.webmaster).
	Webmaster string `json:"webmaster,omitempty"`
}

// Title returns the channel title with XML 1.0-invalid code points removed.
func (p RssPage) Title() string { return xmlText(p.RSS.Title) }

// Link returns the canonical channel link with XML 1.0-invalid code points
// removed.
func (p RssPage) Link() string { return xmlText(p.RSS.Link) }

// Description returns the channel description with XML 1.0-invalid code points
// removed. Truncation and tag stripping are the internal API's responsibility
// (v11 ContentRssService::page()); this method only guarantees XML validity.
func (p RssPage) Description() string { return xmlText(p.RSS.Description) }

// Generator returns the generator URL with XML 1.0-invalid code points removed.
func (p RssPage) Generator() string { return xmlText(p.RSS.Generator) }

// Webmaster returns the webmaster email with XML 1.0-invalid code points
// removed.
func (p RssPage) Webmaster() string { return xmlText(p.RSS.Webmaster) }

// Language returns the channel language: RSS.Language, then Lang, then the
// fixed zh-Hans default (v11 rss.language = active lang). The resolved value is
// passed through xmlText so that a control character in the configured language
// cannot break the XML document (v11 guards this with a route language
// whitelist; this is the renderer-side defensive equivalent).
func (p RssPage) Language() string {
	lang := p.RSS.Language
	if lang == "" {
		lang = p.Lang
	}
	if lang == "" {
		lang = defaultLanguage
	}
	return xmlText(lang)
}

// Missing reports whether the feed has no content identity: both the channel
// title and link are empty. This is the renderer-side signal of the v11
// "content not found" condition (ContentRssService::page() returns null and the
// controller 404s). The SSR handler must turn this into a 404 before calling
// Render; Render itself always emits a well-formed feed for whatever the
// internal API returned.
func (p RssPage) Missing() bool {
	return p.RSS.Title == "" && p.RSS.Link == ""
}

// Render executes the lulu single-content RSS template into w, first emitting
// the XML declaration. Every field that reaches the response is escaped
// contextually by html/template, so the feed is well-formed XML and free of
// injected markup.
func Render(w io.Writer, p RssPage) error {
	if _, err := io.WriteString(w, xmlDecl); err != nil {
		return err
	}
	return rssTmpl.Execute(w, p)
}

// xmlText replicates v11 ContentRssService::xmlText(): keep only the code
// points allowed in XML 1.0 text — U+0009 (tab), U+000A (LF), U+000D (CR),
// U+0020..U+D7FF, U+E000..U+FFFD and U+10000..U+10FFFF — dropping the rest
// (control characters, surrogates and U+FFFE/U+FFFF). Go's range over a string
// already maps invalid UTF-8 bytes to U+FFFD, mirroring v11's mb_scrub.
func xmlText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(r)
		case r >= 0x20 && r <= 0xD7FF:
			b.WriteRune(r)
		case r >= 0xE000 && r <= 0xFFFD:
			b.WriteRune(r)
		case r >= 0x10000 && r <= 0x10FFFF:
			b.WriteRune(r)
		}
	}
	return b.String()
}
