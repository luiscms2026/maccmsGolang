// Package usergbook renders the default theme 会员中心「我的留言」page — the
// JavaScript-free first screen of the login-gated GET /user/gbook — as an
// independent Go html/template page that reuses the gbook read model (the
// aggregated own-message list, v11 GbookService::listMine).
//
// This is the faithful html-*-twig port of v11
// theme/default/html/user/gbook.twig (extending user/_user_layout.twig and
// including user/_pager.twig), driven by app/web/controller/UserSocialPage.php:56
// gbook(), which reads app/common/service/social/GbookService.php:136 listMine().
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11: the first screen — document shell, title (我的留言 -
// site.name), the member-center shell, the 我的留言 heading and the list of
// the member's own messages (content through the em_replace filter, the
// optional 管理员 reply, the friendly created_at), the empty 暂无留言
// placeholder, and the member pager (user/_pager.twig: 首页/上一页/页码/下一页/
// 尾页 with data-member-pager data-page data-pagecount) — is fully
// server-rendered and readable/navigable without JavaScript. The v11
// mac-user-left-nav host, the mac-ssr-user-me JSON payload, the coop_modal and
// the scripts block are progressive enhancement driven by JavaScript and are
// intentionally absent here (no <script>, no javascript: URLs).
//
// The listMine aggregation (cross-rid "my messages", ordered created_at/id
// desc, paged) is the data source's job and is pending integration (待联调):
// this slice only renders the already-aggregated page model it receives.
//
// Two structural guarantees, mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so Page has no
//     Canonical field and the template renders none.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     never calls PageCacheGate (opt-in), and /user/gbook is a per-user private
//     list, so this package performs no cache read/write.
//
// Escaping (domain 11-social.md:63 recommendation): v11 stores gbook content
// double-escaped and listMine() returns GbookText::restore() output — text that
// is HTML-escaped exactly once and contains no raw '<'. The template renders
// that text through the em_replace filter and then `|raw` in v11; this package
// types Content/Reply as template.HTML for the same reason: re-escaping through
// html/template would double-escape already-escaped text. The renderer trusts
// the read model's Restore guarantee (no raw '<', no executable tags); a data
// source that passes unescaped user text into these fields would violate the
// read-model contract and is an XSS hole, not a renderer concern. Every other
// field (title, site name, nav labels/URLs, created_at) is a plain string and
// is escaped contextually by html/template, including neutralising unsafe URL
// schemes such as javascript:.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/gbook 302 到 /user/login（v11
//     MemberPageController.requireLogin），不在本切片，由整合人在 SSR
//     路由/守卫层接线。
//  2. 数据源：listMine（聚合本人留言）读模型由整合人在 server 侧实现并把
//     结果经内部页面 API 传入本包的 Page；本包不直连业务库。
//  3. render.Render 的 embed 通配目前不递归 templates/default/*.html，需
//     整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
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

// emRe ports v11 ThemeExtension::emReplace() (app/common/twig/ThemeExtension.php:1310,
// the `em_replace` TwigFilter the template applies to content): the [em:数字]
// emoji code is replaced with a server-generated <img> tag. Only digit runs are
// accepted, so the replacement can never introduce a user-controlled attribute
// or URL. Reply text is not em-replaced (v11 gbook.twig only applies em_replace
// to content).
var emRe = regexp.MustCompile(`\[em:(\d*)\]`)

// emReplace rewrites [em:N] codes in restored content into the v11 emoji <img>
// tag. The input is already-restored (single-escaped) text; the output is
// trusted HTML emitted verbatim, exactly like v11's `content|em_replace|raw`.
// The replacement string matches ThemeExtension::emReplace (border="0"), the
// filter the template actually invokes.
func emReplace(s template.HTML) template.HTML {
	return template.HTML(emRe.ReplaceAllString(string(s), `<img src="/static/images/face/$1.gif" border="0"/>`))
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
// replied_at, created_at}). Content and Reply are the GbookText::restore()
// output (single-escaped, no raw '<'); the renderer emits them verbatim (through
// em_replace for content) so the browser shows the text without double-escaping.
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

// Pager is the member-center pagination, mirroring v11 listMine's envelope
// (gbook.page/gbook.total/gbook.per_page) and the user/_pager.twig inputs
// (pg_page/pg_count). TotalPages is derived from Total/PerPage.
type Pager struct {
	// Page is the current 1-based page (v11 gbook.page).
	Page int `json:"page"`
	// Total is the total number of the member's messages (v11 gbook.total).
	Total int `json:"total"`
	// PerPage is the page size (v11 gbook.per_page, default 20).
	PerPage int `json:"per_page"`
}

// TotalPages returns the total page count = ceil(Total/PerPage), mirroring the
// twig `(gbook.total / (gbook.per_page ?: 20))|round(0,'ceil')`: a non-positive
// or missing PerPage falls back to DefaultPerPage (20). A missing or
// non-positive Total yields 0 (no pager).
func (p Pager) TotalPages() int {
	if p.Total <= 0 {
		return 0
	}
	per := p.PerPage
	if per <= 0 {
		per = DefaultPerPage
	}
	return (p.Total + per - 1) / per
}

// HasPages reports whether the member pager must render (more than one page),
// mirroring user/_pager.twig's `{% if pg_count > 1 %}` gate.
func (p Pager) HasPages() bool { return p.TotalPages() > 1 }

// CurrentPage returns the current page clamped to [1, TotalPages], defaulting
// to 1 when there is no pagination data.
func (p Pager) CurrentPage() int {
	total := p.TotalPages()
	if total <= 0 {
		return 1
	}
	if p.Page < 1 {
		return 1
	}
	if p.Page > total {
		return total
	}
	return p.Page
}

// PrevPage returns the previous page number, clamped to 1.
func (p Pager) PrevPage() int {
	if cur := p.CurrentPage(); cur > 1 {
		return cur - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages.
func (p Pager) NextPage() int {
	cur := p.CurrentPage()
	if total := p.TotalPages(); cur < total {
		return cur + 1
	}
	return p.TotalPages()
}

// Pages returns the page-number window around the current page, faithful to
// user/_pager.twig: `_from = max(1, cur-2)`, `_to = min(count, _from+4)`,
// then `_from = max(1, _to-4)` — a window of up to five pages clamped so it
// always stays within [1, count]. It is empty when there is nothing to page.
func (p Pager) Pages() []int {
	total := p.TotalPages()
	if total <= 0 {
		return nil
	}
	cur := p.CurrentPage()
	first := cur - 2
	if first < 1 {
		first = 1
	}
	last := first + 4
	if last > total {
		last = total
	}
	first = last - 4
	if first < 1 {
		first = 1
	}
	out := make([]int, 0, last-first+1)
	for n := first; n <= last; n++ {
		out = append(out, n)
	}
	return out
}

// Page renders GET /user/gbook. It has no Canonical field — see the package
// doc. Every field reaches the browser via html/template contextual escaping
// except Content/Reply (see GbookItem).
type Page struct {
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

	// Pager is the member-center pagination (v11 gbook.page/total/per_page).
	Pager Pager `json:"pager,omitempty"`
}

// Render executes the default theme 我的留言 template into w.
func Render(w io.Writer, p Page) error {
	return gbookTmpl.ExecuteTemplate(w, "gbook.html", p)
}
