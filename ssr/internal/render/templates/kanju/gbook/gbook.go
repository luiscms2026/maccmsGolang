// Package gbook renders the kanju (看剧) theme guestbook page
// (`GET /gbook` and `/:lang/gbook`, v11 Gbook::index,
// theme/kanju/html/gbook/index.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/kanju/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route, menu or shared model.
//
// Faithful to v11 gbook/index.twig: the first screen is the compose form (the
// title, hint, textarea with the configured max-length, the optional captcha
// block when `gbook.verify` is on, and the submit button) plus the server-
// rendered message list — each item's author name, created_at, content and the
// optional admin reply. The v11 submit path posts to the existing
// `POST /api/gbook` (and the captcha/字数统计/login prompts) via theme JS, so
// the submit button is rendered as an inert progressive-enhancement hook
// (`data-k-gbook-submit`); the list itself stays readable and navigable without
// JavaScript. The gbook page renders no pager (v11 gbook/index.twig shows only
// the `pagination.total` count in the meta line; page 2..N are a JS fetch).
//
// Escaping contract (v11 GbookText, same as the comment slice): v11 stores
// gbook content double-escaped and restores one layer on read
// (GbookText::restore), so the read model returns text that is already
// HTML-entity-escaped and contains no raw `<`. v11 renders `{{ item.content|
// raw }}` / `{{ item.reply|raw }}`: the already-escaped text is emitted
// verbatim so the browser shows the author's original text. The Go renderer
// therefore marks content/reply as template.HTML (Item.ContentHTML /
// Item.ReplyHTML) rather than letting html/template re-escape them (which
// would double-escape). The display name (user_name) is plain text and is
// escaped once by html/template.
//
// Error state: a disabled guestbook (`gbook.status=false`) makes
// GbookService::list() throw `gbook_disabled` (HTTP 403), mapped by the
// controller to an HttpException; Page.Err renders that controlled state
// instead of the list (the page API owns the HTTP status, this slice only
// renders the user-facing message).
package gbook

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed index.html
var templatesFS embed.FS

var tmpl = template.Must(template.ParseFS(templatesFS, "index.html"))

// Defaults mirroring the v11 zh-Hans i18n labels (widget/i18n.twig) and the
// gbook config fallback.
const (
	// DefaultTitle is T.t('gbook_title', 'zh-Hans') — "留言本".
	DefaultTitle = "留言本"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultHint is T.t('gbook_hint', 'zh-Hans').
	DefaultHint = "欢迎反馈建议与问题，我们会尽快回复。"
	// DefaultContentLabel is T.t('gbook_content_label', 'zh-Hans').
	DefaultContentLabel = "留言内容"
	// DefaultContentPlaceholder is T.t('gbook_content_ph', 'zh-Hans').
	DefaultContentPlaceholder = "写下你的留言…"
	// DefaultRemain is T.t('gbook_remain', 'zh-Hans') ("还可输入").
	DefaultRemain = "还可输入"
	// DefaultCaptchaLabel is T.t('gbook_captcha', 'zh-Hans') ("验证码").
	DefaultCaptchaLabel = "验证码"
	// DefaultSubmit is T.t('gbook_submit', 'zh-Hans') ("提交留言").
	DefaultSubmit = "提交留言"
	// DefaultListTitle is T.t('gbook_list_title', 'zh-Hans') ("最近留言").
	DefaultListTitle = "最近留言"
	// DefaultTotalLabel is T.t('gbook_total', 'zh-Hans') ("共").
	DefaultTotalLabel = "共"
	// DefaultAdminReply is T.t('gbook_admin', 'zh-Hans') ("管理员回复").
	DefaultAdminReply = "管理员回复"
	// DefaultEmpty is T.t('gbook_empty', 'zh-Hans') ("还没有人留言").
	DefaultEmpty = "还没有人留言"
	// DefaultContentMaxLen is the v11 gbook.content_max_len fallback (200).
	DefaultContentMaxLen = 200
)

// Page is the typed model for the kanju guestbook first screen. Every field
// that reaches the browser is escaped contextually by html/template, except
// Item.Content/Item.Reply which are already entity-escaped (see Item.
// ContentHTML / Item.ReplyHTML).
type Page struct {
	// SiteName is the site name used as the <title> suffix (v11
	// `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (v11 gbook title); empty defaults to "留言本".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (/gbook or /{lang}/gbook with ?rid=/&page=).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`

	// Gbook is the resolved gbook config (login/verify/content_max_len).
	Gbook Config `json:"gbook"`
	// Rid is the current message-board partition (v11 gbook_rid, 0 = 全站).
	Rid int64 `json:"rid,omitempty"`

	// Items are the approved (or the member's own) messages, newest first.
	Items []Item `json:"items,omitempty"`
	// Total is pagination.total (the v11 meta-line count; no pager renders).
	Total int `json:"total,omitempty"`

	// Error is the page-level error message (错误态); when non-empty the page
	// renders a controlled error state instead of the form/list.
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Config is the resolved gbook config consumed by the first screen: Verify
// toggles the captcha block, ContentMaxLen drives the textarea maxlength, and
// Login is the login requirement (carried for the wire contract; the no-JS
// submit hook reads it). audit/status/timespan are JS-only and not modelled.
type Config struct {
	// Login reports whether posting requires login (v11 gbook.login).
	Login bool `json:"login,omitempty"`
	// Verify reports whether the captcha block renders (v11 gbook.verify).
	Verify bool `json:"verify,omitempty"`
	// ContentMaxLen is the textarea maxlength (v11 gbook.content_max_len); 0
	// falls back to DefaultContentMaxLen.
	ContentMaxLen int `json:"content_max_len,omitempty"`
}

// Item is one guestbook message (v11 GbookService::format item shape:
// id/rid/user_id/user_name/content/status/reply/replied_at/created_at).
type Item struct {
	ID     int64 `json:"id"`
	UserID int64 `json:"user_id,omitempty"`
	// UserName is the author display name (plain text, escaped once).
	UserName string `json:"user_name,omitempty"`
	// Content is the already entity-escaped message body (v11 GbookText::restore).
	Content string `json:"content,omitempty"`
	// Reply is the already entity-escaped admin reply, empty when unanswered.
	Reply string `json:"reply,omitempty"`
	// CreatedAt is the display timestamp (v11 created_at).
	CreatedAt string `json:"created_at,omitempty"`
}

// TitleOr returns Title, falling back to DefaultTitle (留言本).
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}".
func (p Page) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// MaxLen returns the textarea maxlength (v11 gbook_max_len).
func (c Config) MaxLen() int {
	if c.ContentMaxLen > 0 {
		return c.ContentMaxLen
	}
	return DefaultContentMaxLen
}

// MaxLenOr returns the page-level maxlength for the textarea.
func (p Page) MaxLenOr() int { return p.Gbook.MaxLen() }

// NeedLogin reports the v11 login requirement as 1/0 (data-need-login).
func (p Page) NeedLogin() int {
	if p.Gbook.Login {
		return 1
	}
	return 0
}

// IsMember reports whether the author is a logged-in member (v11
// `item.user_id > 0`), which switches the name rendering path.
func (it Item) IsMember() bool { return it.UserID > 0 }

// ContentHTML returns the message body as safe, already-escaped HTML for
// direct template output (v11 `{{ item.content|raw }}`). The content field
// carries v11's read-model form (HTML-entity-escaped text with no raw `<`),
// so emitting it verbatim avoids double-escaping.
func (it Item) ContentHTML() template.HTML { return template.HTML(it.Content) }

// ReplyHTML returns the admin reply as safe, already-escaped HTML (v11
// `{{ item.reply|raw }}`).
func (it Item) ReplyHTML() template.HTML { return template.HTML(it.Reply) }

// Render executes the kanju guestbook template into w.
func Render(w io.Writer, p Page) error {
	return tmpl.Execute(w, p)
}

// FormatRid renders the rid partition for the compose form's data-rid hook
// (v11 data-rid="{{ gbook_rid|default(0) }}").
func (p Page) FormatRid() string { return strconv.FormatInt(p.Rid, 10) }
