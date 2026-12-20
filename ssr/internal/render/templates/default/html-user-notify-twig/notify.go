// Package usernotify renders the default theme 消息中心 (message center) member
// page — the JavaScript-free first screen of GET /user/notify — as an
// independent Go html/template page that reuses the D12 notify read model: the
// item shape is byte-for-byte the GET /api/notifications wire item (id, type,
// title, content, link, is_read, is_broadcast, created_at), and the page
// carries the list envelope (items, total, page, per_page) plus the active
// notify_type filter so the internal page API can map NotifyService::list
// output straight in with no per-item reshaping.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/notify.twig, driven by
// app/web/controller/UserNotify.php:36 which renders NotifyService::list — the
// same source as GET /api/notifications): the first screen — the mobile
// sub-page bar (消息中心), the type tab bar (全部/公告/系统/订单/VIP/活动/回复,
// server-side links), the 全部已读 toolbar action, the server-side notify list
// (type label + created_at + title + unread dot + body, body truncated to 120
// runes with an 展开 toggle when longer), the empty placeholder (暂无消息) and
// the page-number pager — is fully server-rendered and readable/navigable
// without JavaScript. The v11 inline pager script, the mark-all-read POST, the
// body expand/collapse toggle, the push-notification subscribe panel and the
// user_scripts includes are progressive enhancement driven by JavaScript and
// are intentionally absent here (no <script>, no javascript: URLs); the pager
// is instead rendered as plain prev/next links so it stays navigable without
// JS.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php), so this model has no
//     Canonical field and the template renders none — a canonical URL is
//     structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package performs no cache
//     read/write.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template. The item link (data-link) is pre-sanitized by
// the server (NotifyLink::sanitize/isAllowed in v11 — empty, an internal path
// or an http(s) URL only), so this package only renders the value it receives;
// it is not a URL-typed attribute and is therefore HTML-attribute escaped, not
// scheme-neutralized (the scheme guarantee is the server's, exactly as in v11).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/notify 由 08-member 的登录守卫 302 到
//     /user/login（v11 MemberPageGuard::LOGIN_PATH）——不在本切片（页壳渲染），
//     由整合人在 SSR 路由/守卫层接线。
//  2. 数据源：本页首屏数据与 GET /api/notifications 同源（NotifyService::list，
//     定向 ∪ 广播合并时间线、created_at DESC,id DESC、统一分页），由整合人把
//     内部 notify 读模型映射进 Items/Total/Page/PerPage/NotifyType；本切片只
//     定义渲染契约。
//  3. 交互：全部已读（POST /api/notifications/read-all）、单条已读
//     （POST /api/notifications/{id}/read）、正文展开/收起、浏览器推送订阅
//     面板与分页 JS 均为渐进增强，需整合人接上前台内部 API 与主题脚本。
//  4. render.Render 的 embed 通配不递归 templates/default/html-user-notify-twig/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
//
// The directory is named "default/html-user-notify-twig" (mirroring the theme
// id and page id); hyphens are not valid Go package identifiers, so the package
// is named usernotify (mirroring the sibling html-*-twig slices).
package usernotify

import (
	"embed"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"unicode/utf8"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

// The static zh-Hans text (消息中心/全部已读/暂无消息/公告、订单和系统提醒都会
// 出现在这里, the seven tab labels and the type labels) is hardcoded in
// notify.html as the v11 data-lang fallback text; the theme re-translates it on
// the client via theme_lang/data-lang.
const (
	// bodyLimit is the v11 notify.twig `_body_limit` rune count above which the
	// body renders as a truncated preview (120 runes + …) with an 展开 toggle.
	bodyLimit = 120
)

//go:embed notify.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "notify.html"))

// Item is one entry in the message-center list, mirroring the D12 notify read
// model (GET /api/notifications item, NotifyService::formatItem) exactly:
// id/type/title/content/link/is_read/is_broadcast/created_at. Every field
// reaches the browser via html/template contextual escaping. IsBroadcast is
// part of the wire shape but is not rendered by this template (the read/unread
// rendering only needs is_read); it is kept so the internal page API can map
// NotifyService::list output in without reshaping.
type Item struct {
	// ID is the notify row id (v11 item.id).
	ID int64 `json:"id"`
	// Type is the registered notify type (v11 item.type, e.g. system.broadcast,
	// comment.reply, trade.vip, points.register).
	Type string `json:"type"`
	// Title is the notify title (v11 item.title).
	Title string `json:"title"`
	// Content is the notify body text (v11 item.content); empty omits the body.
	Content string `json:"content"`
	// Link is the pre-sanitized target link (v11 item.link; empty means no
	// link). The server guarantees it is empty, an internal path or an http(s)
	// URL (NotifyLink::sanitize), so this package renders it as received.
	Link string `json:"link"`
	// IsRead reports whether the member has read this notify (v11 item.is_read).
	IsRead bool `json:"is_read"`
	// IsBroadcast reports whether this is a site-wide broadcast (v11
	// item.is_broadcast, notify.user_id=0). Not rendered, kept for contract.
	IsBroadcast bool `json:"is_broadcast"`
	// CreatedAt is the v11 `date('Y-m-d H:i:s')` display time.
	CreatedAt string `json:"created_at"`
}

// v11 notify.twig `_type_text` map: type → zh-Hans display label. The keys are
// the short-form tab aliases plus the registered NotifyTypeRegistry types; an
// unregistered type falls back to its raw value (v11 `_type_text[item.type]|
// default(item.type)`).
var typeText = map[string]string{
	"announce":          "公告",
	"system":            "系统",
	"system.broadcast":  "公告",
	"order":             "订单",
	"vip":               "VIP",
	"user.vip_expiring": "VIP",
	"trade.vip":         "VIP",
	"trade.order":       "订单",
	"activity":          "活动",
	"system.activity":   "活动",
	"reply":             "回复",
	"comment.reply":     "回复",
	"comment.approved":  "回复",
	"gbook.reply":       "回复",
	"pm":                "私信",
	"pm.new":            "私信",
	"follow":            "关注",
	"follow.new":        "关注",
	"points.register":   "积分",
}

// v11 notify.twig `_type_lang` map: type → data-lang i18n key. An unregistered
// type yields "" (v11 `_type_lang[item.type]` defaulting to the empty string).
var typeLang = map[string]string{
	"announce":          "notify_type_announce",
	"system":            "notify_type_system",
	"system.broadcast":  "notify_type_announce",
	"order":             "notify_type_order",
	"vip":               "notify_type_vip",
	"user.vip_expiring": "notify_type_vip",
	"trade.vip":         "notify_type_vip",
	"trade.order":       "notify_type_order",
	"activity":          "notify_type_activity",
	"system.activity":   "notify_type_activity",
	"reply":             "notify_type_reply",
	"comment.reply":     "notify_type_reply",
	"comment.approved":  "notify_type_reply",
	"gbook.reply":       "notify_type_reply",
	"pm":                "notify_type_pm",
	"pm.new":            "notify_type_pm",
	"follow":            "notify_type_follow",
	"follow.new":        "notify_type_follow",
	"points.register":   "notify_type_points",
}

// TypeLabel returns the zh-Hans display label for the item type, falling back
// to the raw type for an unregistered value (v11 `_type_text[item.type]|
// default(item.type)`).
func (it Item) TypeLabel() string {
	if l, ok := typeText[it.Type]; ok {
		return l
	}
	return it.Type
}

// TypeLang returns the data-lang i18n key for the item type, or "" when the
// type is unregistered (v11 `_type_lang[item.type]` defaulting to the empty
// string).
func (it Item) TypeLang() string {
	return typeLang[it.Type]
}

// HasBody reports whether the item has a non-empty body (v11 `_body is not
// empty`).
func (it Item) HasBody() bool { return it.Content != "" }

// HasLongBody reports whether the body exceeds bodyLimit runes (v11
// `_body|length > _body_limit`).
func (it Item) HasLongBody() bool {
	return utf8.RuneCountInString(it.Content) > bodyLimit
}

// Body returns the visible body text: the full content when short, otherwise
// the first bodyLimit runes + "…" (v11 `_body|slice(0, _body_limit) ~ '…'`).
// When the body is long this same value is rendered both as the visible text
// and the data-preview attribute (the data-full attribute carries the full
// content for the JS expand toggle).
func (it Item) Body() string {
	r := []rune(it.Content)
	if len(r) <= bodyLimit {
		return it.Content
	}
	return string(r[:bodyLimit]) + "…"
}

// Tab is one message-center type filter tab (v11 notify.twig `_tabs`).
type Tab struct {
	// Key is the query value (?type=key); empty means 全部 (no filter).
	Key string
	// Label is the zh-Hans tab label (v11 `_tabs[].label`).
	Label string
	// Lang is the data-lang i18n key (v11 `_tabs[].lang`).
	Lang string
}

// Href returns the server-side tab link (v11 `/user/notify[?type=key]`).
func (t Tab) Href() string {
	if t.Key == "" {
		return "/user/notify"
	}
	return "/user/notify?type=" + t.Key
}

// notifyTabs is the fixed v11 tab set (全部/公告/系统/订单/VIP/活动/回复).
var notifyTabs = []Tab{
	{Key: "", Label: "全部", Lang: "string_all"},
	{Key: "announce", Label: "公告", Lang: "notify_type_announce"},
	{Key: "system", Label: "系统", Lang: "notify_type_system"},
	{Key: "order", Label: "订单", Lang: "notify_type_order"},
	{Key: "vip", Label: "VIP", Lang: "notify_type_vip"},
	{Key: "activity", Label: "活动", Lang: "notify_type_activity"},
	{Key: "reply", Label: "回复", Lang: "notify_type_reply"},
}

// Page renders GET /user/notify. It has no Canonical field — see the package
// doc. The page is login-gated; the integrator's page guard 302-redirects
// guests to /user/login before this render runs.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 消息中心 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the active UI language (v11 lang from the content_lang cookie);
	// empty falls back to DefaultLang and then "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// NotifyType is the active type filter ('' for 全部, or announce/system/
	// order/vip/activity/reply). It drives the is-active tab and the pager link
	// query string.
	NotifyType string `json:"notify_type,omitempty"`
	// Items is the first-screen notify list (the GET /api/notifications items).
	// It may be empty (renders the empty state).
	Items []Item `json:"items,omitempty"`
	// Total is the merged timeline total count (v11 notify.total).
	Total int `json:"total,omitempty"`
	// Page is the current 1-based page number (v11 notify.page).
	Page int `json:"page,omitempty"`
	// PerPage is the page size (v11 notify.per_page, default 20, max 100).
	PerPage int `json:"per_page,omitempty"`
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans" (v11 base layout `lang|default(site.default_lang)`).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return "zh-Hans"
}

// Tabs returns the fixed v11 type filter tabs.
func (p Page) Tabs() []Tab { return notifyTabs }

// CurrentPage returns the 1-based current page, clamping to at least 1 (v11
// `notify.page|default(1)`).
func (p Page) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// TotalPages returns the total page count (v11
// `_pages = _perPage > 0 ? (_total + _perPage - 1) // _perPage : 1`). With
// total=0 this is 0, matching v11's floor division.
func (p Page) TotalPages() int {
	if p.PerPage <= 0 {
		return 1
	}
	return (p.Total + p.PerPage - 1) / p.PerPage
}

// HasPager reports whether the pager must render (more than one page; v11
// `{% if _pages <= 1 %} hidden {% endif %}`).
func (p Page) HasPager() bool { return p.TotalPages() > 1 }

// HasPrev reports whether a previous page exists (v11 `_page <= 1` disables).
func (p Page) HasPrev() bool { return p.CurrentPage() > 1 }

// HasNext reports whether a next page exists (v11 `_page >= _pages` disables).
func (p Page) HasNext() bool { return p.CurrentPage() < p.TotalPages() }

// PageURL builds the no-JS page URL for page n, preserving the active type
// filter (v11 pager JS `q.set('page', n)` over the current query string).
func (p Page) PageURL(n int) string {
	if p.NotifyType != "" {
		return "/user/notify?type=" + url.QueryEscape(p.NotifyType) + "&page=" + strconv.Itoa(n)
	}
	return "/user/notify?page=" + strconv.Itoa(n)
}

// PrevHref is the no-JS link to the previous page (clamped to 1).
func (p Page) PrevHref() string {
	if p.CurrentPage() > 1 {
		return p.PageURL(p.CurrentPage() - 1)
	}
	return p.PageURL(1)
}

// NextHref is the no-JS link to the next page (clamped to the last page).
func (p Page) NextHref() string {
	if p.CurrentPage() < p.TotalPages() {
		return p.PageURL(p.CurrentPage() + 1)
	}
	return p.PageURL(p.TotalPages())
}

// Render executes the default theme 消息中心 template into w. Write errors
// propagate so the SSR handler can map a non-nil error to the controlled error
// page instead of swallowing it.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "notify.html", p)
}
