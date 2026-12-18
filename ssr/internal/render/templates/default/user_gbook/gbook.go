// Package usergbook renders the default theme 会员中心「我的留言」page — the
// JavaScript-free first screen of the login-gated GET /user/gbook — as an
// independent Go html/template page that reuses the gbook read model (the
// aggregated own-message list, v11 GbookService::listMine).
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the single render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/gbook.twig driven by
// app/web/controller/UserSocialPage.php:56 gbook(), which reads
// app/common/service/social/GbookService.php:136 listMine()): the first screen
// — document shell, title (我的留言 - site.name), the member-center shell, the
// 我的留言 heading and the list of the member's own messages (content, the
// optional 管理员 reply, the friendly created_at) — is fully server-rendered,
// and the empty list renders 暂无留言. The v11 left-nav toggle, profile
// scripts and the pager jump box are progressive enhancement driven by
// JavaScript and are intentionally absent here so the first screen stays
// readable and navigable without JS.
//
// The listMine aggregation (cross-rid "my messages", ordered created_at/id
// desc, paged) is the data source's job and is pending integration (待联调):
// this slice only renders the already-aggregated page model it receives.
//
// Two structural guarantees, mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so GbookPage has no
//     Canonical field and the template renders none.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     never calls PageCacheGate (opt-in), and /user/gbook is a per-user private
//     list, so this package performs no cache read/write.
//
// Escaping (domain 11-social.md:63 recommendation): v11 stores gbook content
// double-escaped and listMine() returns GbookText::restore() output — text that
// is HTML-escaped exactly once and contains no raw '<'. The template renders
// that text with `|raw` in v11; this package types Content/Reply as
// template.HTML for the same reason: re-escaping through html/template would
// double-escape already-escaped text. The renderer therefore trusts the read
// model's Restore guarantee (no raw '<', no executable tags); a data source
// that passes unescaped user text into these fields would violate the read-model
// contract and is an XSS hole, not a renderer concern. Every other field
// (title, site name, nav labels/URLs, created_at) is a plain string and is
// escaped contextually by html/template, including neutralising unsafe URL
// schemes such as javascript:.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/gbook 302 到 /user/login（v11
//     MemberPageController.requireLogin），不在本切片，由整合人在 SSR
//     路由/守卫层接线。
//  2. 数据源：listMine（聚合本人留言）读模型由整合人在 server 侧实现并把
//     结果经内部页面 API 传入本包的 GbookPage；本包不直连业务库。
//  3. render.Render 的 embed 通配目前不递归 templates/default/user_gbook/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
package usergbook

import (
	"embed"
	"html/template"
	"io"
	"regexp"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed gbook.html
var gbookFS embed.FS

// emRe ports v10 mac_em_replace() (common.php:1012-1015, GbookText::emReplace):
// the [em:数字] emoji code is replaced with a server-generated <img> tag. Only
// digit runs are accepted, so the replacement can never introduce a
// user-controlled attribute or URL. Reply text is not em-replaced (v11
// gbook.twig only applies em_replace to content).
var emRe = regexp.MustCompile(`\[em:(\d*)\]`)

// emReplace rewrites [em:N] codes in restored content into the v11 emoji <img>
// tag. The input is already-restored (single-escaped) text; the output is
// trusted HTML emitted verbatim, exactly like v11's `content|em_replace|raw`.
func emReplace(s template.HTML) template.HTML {
	return template.HTML(emRe.ReplaceAllString(string(s), `<img src="/static/images/face/$1.gif" border=0/>`))
}

var gbookTmpl = template.Must(
	template.New("gbook.html").Funcs(template.FuncMap{
		"emReplace": emReplace,
	}).ParseFS(gbookFS, "gbook.html"),
)

// DefaultPerPage mirrors v11 UserSocialPage::DEFAULT_PER_PAGE: the per-page
// size listMine uses when the caller does not supply one.
const DefaultPerPage = 20

// GbookItem is one aggregated own-message row, mirroring the v11
// GbookService::listMine() item shape ({id, rid, content, status, reply,
// replied_at, created_at}) and the server gbook read-model column types
// (rid int unsigned, status 0/1). Content and Reply are the GbookText::restore()
// output (single-escaped, no raw '<'); the renderer emits them verbatim so the
// browser shows the text without double-escaping.
type GbookItem struct {
	ID        int64         `json:"id"`
	RID       uint32        `json:"rid"`
	Content   template.HTML `json:"content"`
	Status    int8          `json:"status"`
	Reply     template.HTML `json:"reply,omitempty"`
	RepliedAt string        `json:"replied_at,omitempty"` // "" means null (no admin reply yet)
	CreatedAt string        `json:"created_at"`
}

// HasReply reports whether the item has an admin reply to render (v11
// gbook.twig renders the reply block only for a non-empty reply).
func (g GbookItem) HasReply() bool { return g.Reply != "" }

// GbookPage renders GET /user/gbook. It has no Canonical field — see the
// package doc. Every field reaches the browser via html/template contextual
// escaping except Content/Reply (see GbookItem).
type GbookPage struct {
	// SiteName is site.name, the <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 我的留言 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// Items is the member's own-message list (listMine items, cross-rid,
	// created_at/id desc). Empty renders 暂无留言.
	Items []GbookItem `json:"items,omitempty"`

	// Page/PerPage/Total mirror listMine's {page, per_page, total} envelope.
	Page    int `json:"page"`
	PerPage int `json:"per_page"`
	Total   int `json:"total"`
}

// effectivePerPage returns the per-page size, falling back to DefaultPerPage.
func (p GbookPage) effectivePerPage() int {
	if p.PerPage <= 0 {
		return DefaultPerPage
	}
	return p.PerPage
}

// TotalPages returns ceil(Total/PerPage), the v11 _pager.twig pg_count.
func (p GbookPage) TotalPages() int {
	if p.Total <= 0 {
		return 0
	}
	per := p.effectivePerPage()
	return (p.Total + per - 1) / per
}

// HasPager reports whether the pager renders (v11 _pager.twig renders only
// when total pages > 1).
func (p GbookPage) HasPager() bool { return p.TotalPages() > 1 }

// HasPrev reports whether a previous-page link renders.
func (p GbookPage) HasPrev() bool { return p.Page > 1 }

// HasNext reports whether a next-page link renders.
func (p GbookPage) HasNext() bool { return p.Page < p.TotalPages() }

// PrevPage returns the previous page number, clamped to >= 1.
func (p GbookPage) PrevPage() int {
	if p.Page <= 1 {
		return 1
	}
	return p.Page - 1
}

// NextPage returns the next page number, clamped to <= TotalPages().
func (p GbookPage) NextPage() int {
	if tp := p.TotalPages(); p.Page >= tp {
		return tp
	}
	return p.Page + 1
}

// Render executes the default theme 我的留言 template into w.
func Render(w io.Writer, p GbookPage) error {
	return gbookTmpl.Execute(w, p)
}
