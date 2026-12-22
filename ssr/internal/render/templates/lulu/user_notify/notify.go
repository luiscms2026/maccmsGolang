// Package user_notify renders the lulu (噜噜视频) theme member-center 站内通知
// page (v11 GET /user/notify → UserNotify::notify(),
// theme/lulu/html/user/notify.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice, like the sibling lulu
// html-*-twig packages: it owns the typed page model, the embedded
// html/template and the render entrypoint. It is not wired into the shared
// render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/user/notify.twig (extending
// lulu/html/layout/base.twig, with fragment.twig for htmx requests): the first
// screen — the document shell (title = `{notify_title} - {_doc_site}`, no
// canonical, no robots — see the member-page rule below), the k-page header bar
// (back-to-home link with the chevronL icon, the 站内通知 heading), the
// k-notify__list of items (each a <strong> title, an optional <p> body and an
// optional <time> stamp) or the k-notify__empty state (bell icon, 暂无新通知
// title and the description) — is fully server-rendered and readable/navigable
// without JavaScript.
//
// Two structural guarantees, both mirroring v11 (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page, so this model has no Canonical field and the template cannot render
//     one. Acceptance G08: a member page must render with no page.canonical.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package performs no cache
//     read/write either; render is stateless.
//
// Member pages also render no robots meta (v11 base.twig seo_meta only emits
// description/keywords; there is no robots tag for these pages) and no social
// cards/JSON-LD (the notify page has no vod/art/… item), so the head only
// carries the document title plus the optional site-level description/keywords
// (v11 seo_meta falls back to site.description/site.keywords).
//
// Escaping contract (v11 notify.twig): every item field reaches the browser
// through html/template's contextual escaping (text context). There is no
// `|raw` on this page — v11 renders the whole page via auto-escape — so no
// model field is trusted HTML. The fallback chains are reproduced exactly:
//
//   - title: it.title, else it.name, else T.t('notify_untitled') → "通知";
//   - body:  it.content, else it.body, and the <p> is omitted when empty;
//   - time:  it.time, else it.created_at, and the <time> is omitted when empty.
//
// The page is login-gated: v11 UserNotify::notify() calls requireLogin() and
// 302-redirects guests to /user/login before rendering. That guard is the
// integrator's wiring (SSR route/guard layer), not this render slice.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/notify 302 到 /user/login
//     （v11 MemberPageGuard::LOGIN_PATH），不在本切片（页壳渲染）。
//  2. render.Render 的 embed 通配不递归 templates/lulu/*.html，本包模板
//     尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部页面 API
//     直接调用本包的 Render。
//  3. 列表数据：v11 由 NotifyService::list() 聚合（定向 + 广播合并时间线、
//     分页、未读筛选）；本切片只消费 items，数据聚合与分页在 SSR 侧内部
//     API / 服务层完成，不在本切片实现。
package user_notify

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

//go:embed notify.html
var notifyFS embed.FS

// notifyTmpl parses the embedded template with the helpers v11 notify.twig
// needs that html/template does not provide natively: the lulu inline-SVG icon
// renderer (widget/icon.twig).
var notifyTmpl = template.Must(template.New("notify.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(notifyFS, "notify.html"))

// DefaultLang is the v11 lang.default factory value (zh-Hans first).
const DefaultLang = "zh-Hans"

// zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig).
const (
	// defaultPageTitle is T.t('notify_title', 'zh-Hans').
	defaultPageTitle = "站内通知"
	// emptyTitle is T.t('notify_empty', 'zh-Hans').
	emptyTitle = "暂无新通知"
	// emptyDesc is T.t('notify_empty_d', 'zh-Hans').
	emptyDesc = "系统消息与活动提醒会显示在这里。"
	// untitled is T.t('notify_untitled', 'zh-Hans').
	untitled = "通知"
	// backLabel is T.t('page_back', 'zh-Hans').
	backLabel = "返回"
)

// iconBodies maps icon.twig names to their inner SVG path markup. These are
// static, trusted strings (never user input); svgIcon embeds them into the
// fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"bell":     `<path d="M10.268 21a2 2 0 0 0 3.464 0"/><path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>`,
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

// Page is the typed model for the lulu theme member-center 站内通知 first
// screen. Every field that reaches the browser is escaped contextually by
// html/template. It deliberately has no Canonical/Robots field: member pages
// never emit page.canonical or a robots meta (see the package doc).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// PageTitle is the in-page heading and title seed (v11 T.t('notify_title',
	// lang)); empty defaults to "站内通知".
	PageTitle string `json:"page_title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback); empty omits the meta tag.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig site
	// keywords fallback); empty omits the meta tag.
	Keywords string `json:"keywords,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`

	// Items is the merged notification timeline (v11 `list`, the
	// NotifyService::list() items: 定向 + 广播 merged, newest first). Empty
	// renders the k-notify__empty state.
	Items []NotifyItem `json:"items,omitempty"`
}

// NotifyItem is one notification entry (v11 notify.twig `it`). It re-declares
// the render-half of the server-side notify list item (title/content/created_at)
// plus the v11 fallback keys (name/body/time) the template reads for older
// payload shapes. Every field is escaped contextually by html/template.
type NotifyItem struct {
	// Title is the notification title (v11 it.title); empty falls back to Name.
	Title string `json:"title,omitempty"`
	// Name is the v11 fallback title key (it.name).
	Name string `json:"name,omitempty"`
	// Content is the notification body (v11 it.content); empty falls back to
	// Body.
	Content string `json:"content,omitempty"`
	// Body is the v11 fallback body key (it.body).
	Body string `json:"body,omitempty"`
	// Time is the v11 fallback display timestamp key (it.time); empty falls
	// back to CreatedAt.
	Time string `json:"time,omitempty"`
	// CreatedAt is the notification timestamp (v11 it.created_at).
	CreatedAt string `json:"created_at,omitempty"`
}

// LangOr returns the html lang attribute value, defaulting to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// Heading returns the in-page heading (v11 `_title = T.t('notify_title', lang)`):
// the explicit PageTitle, otherwise "站内通知".
func (p Page) Heading() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocTitle returns the document <title> (v11 block title
// `{{ _title }} - {{ _doc_site }}`). v11 always emits the " - " separator,
// even when the site name is empty.
func (p Page) DocTitle() string {
	return p.Heading() + " - " + p.SiteName
}

// BackLabel returns the back-link aria-label (v11 T.t('page_back', 'zh-Hans')).
func (Page) BackLabel() string { return backLabel }

// EmptyTitle returns the empty-state heading (v11 T.t('notify_empty', 'zh-Hans')).
func (Page) EmptyTitle() string { return emptyTitle }

// EmptyDesc returns the empty-state description (v11
// T.t('notify_empty_d', 'zh-Hans')).
func (Page) EmptyDesc() string { return emptyDesc }

// ItemTitle returns the notification display title (v11
// `it.title|default(it.name|default(T.t('notify_untitled')))`): the title, then
// the name, then "通知".
func (i NotifyItem) ItemTitle() string {
	if i.Title != "" {
		return i.Title
	}
	if i.Name != "" {
		return i.Name
	}
	return untitled
}

// ItemContent returns the notification body (v11
// `it.content|default(it.body)`): the content, then the body.
func (i NotifyItem) ItemContent() string {
	if i.Content != "" {
		return i.Content
	}
	return i.Body
}

// HasContent reports whether the body paragraph renders (v11: the content or
// body fallback value is non-empty).
func (i NotifyItem) HasContent() bool { return i.ItemContent() != "" }

// ItemTime returns the notification timestamp (v11
// `it.time|default(it.created_at)`): the time, then the created_at.
func (i NotifyItem) ItemTime() string {
	if i.Time != "" {
		return i.Time
	}
	return i.CreatedAt
}

// HasTime reports whether the <time> element renders (v11: the time or
// created_at fallback value is non-empty).
func (i NotifyItem) HasTime() bool { return i.ItemTime() != "" }

// Render executes the lulu theme member-center 站内通知 template into w.
// Defaults are applied to a local copy (language) so the embedded template can
// read fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = DefaultLang
	}
	return notifyTmpl.Execute(w, p)
}
