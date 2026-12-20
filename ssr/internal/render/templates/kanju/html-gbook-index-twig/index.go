// Package gbook_index renders the kanju (看剧) theme public guestbook page
// (留言板, GET /gbook and GET /:lang/gbook, v11 Gbook::index,
// theme/kanju/html/gbook/index.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/kanju/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/kanju/html/gbook/index.twig + layout/base.twig
// document-shell essentials + widget/i18n.twig): the first screen — the back
// bar, the compose form card (title, hint, textarea with the content-max-len
// counter, the captcha block only when gbook.verify is on, the submit button
// and the inert error slot), the "最近留言 / 共 N" meta line and the message
// list (each row: display name, created_at, content, optional admin reply and
// the #gbook-<id> anchor the v11 reply-notification deep-links to) — is fully
// server-rendered and readable without JavaScript. The v11 forms.js submit
// interaction, the word counter and the captcha refresh are progressive
// enhancement and are intentionally absent here so the first screen stays
// readable and navigable without JavaScript.
//
// Faithful divergence from the default theme: kanju's gbook/index.twig renders
// no server-side pager (unlike theme/default's gbook_paging widget) — it only
// prints the total count from `pagination.total` and the items the service
// returned for the current page. B02 requires reproducing v11's current
// behaviour, so no pager is rendered here either. The admin reply label is
// "管理员回复" (gbook_admin), not the default theme's "管理员", and the board
// title default is "留言本" (gbook_title), not "我要留言".
//
// Escaping contract (v11 GbookText): the server-side gbook read model
// (server/service/social/gbook ListItem) already restores content and reply
// one level (GbookText::restore — never a raw '<' survives), so they are safe
// to render raw and must not be re-escaped by html/template (which would
// double-escape). Member display names (user_id > 0) are plain text resolved
// by the adapter and are auto-escaped; guest names (user_id == 0) are the
// stored already-escaped snapshot and are rendered raw, matching v11's
// `item.user_name|raw` for guests vs auto-escape for members.
//
// The model re-declares the render half of server/service/social/gbook's
// ListItem/ListPage (复用现有 gbook 读模型): Item mirrors ListItem's field
// names and types (id/rid/user_id/user_name/content/status/reply/replied_at/
// created_at). Because the SSR module and the server module are separate Go
// modules, this package re-declares the model instead of importing it; the
// integrator maps gbook.ListItem/ListPage straight into Item and Pagination.
// TotalPages is not part of ListPage (v11 Gbook::index computes
// ceil(total/per_page)), so Pagination carries it as the render-half field
// even though this template does not render a pager.
package gbook_index

import (
	"embed"
	"html/template"
	"io"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// zh-Hans i18n defaults (v11 theme/kanju/html/widget/i18n.twig). Only zh-Hans
// is enabled this phase; the fixed form/list labels are emitted verbatim by the
// template, while the board title, the hint and the empty placeholder are
// override-able render-half fields (see Page.Title/Hint/EmptyText).
const (
	// defaultLang is the html lang fallback (the only enabled language).
	defaultLang = "zh-Hans"

	// defaultTitle is T.t('gbook_title', 'zh-Hans') ("留言本"), the board
	// heading/title source when theme('gbook').title is empty.
	defaultTitle = "留言本"
	// defaultHint is T.t('gbook_hint', 'zh-Hans'), the compose-card subtitle.
	defaultHint = "欢迎反馈建议与问题，我们会尽快回复。"
	// defaultEmpty is T.t('gbook_empty', 'zh-Hans'), the empty-list placeholder.
	defaultEmpty = "还没有人留言"
	// defaultErrorTitle is the controlled error-state heading (加载失败).
	defaultErrorTitle = "加载失败"

	// defaultContentMaxLen is the textarea maxlength fallback (v11 index.twig:
	// a zero content_max_len means "unlimited server-side", the counter falls
	// back to 200 like the factory template).
	defaultContentMaxLen = 200
)

// Alternate is one hreflang alternate link (v11 page.alternates, built by
// Gbook::index for each enabled language).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Config is the `gbook` scope the page needs (v11 Gbook::index reads the full
// config.gbook). Only the keys the template renders are carried.
type Config struct {
	// Status is gbook.status (board enabled). The disabled case is handled by
	// the service (gbook_disabled -> 403) before rendering, so the page model
	// is only produced for an enabled board; the field is kept for fidelity.
	Status bool `json:"status,omitempty"`
	// Audit is gbook.audit (submit stores status=0 待审 when true).
	Audit bool `json:"audit,omitempty"`
	// Login is gbook.login (anonymous submitter rejected when true).
	Login bool `json:"login,omitempty"`
	// Verify is gbook.verify (render the captcha block when true).
	Verify bool `json:"verify,omitempty"`
	// Timespan is gbook.timespan (submit cooldown seconds).
	Timespan int `json:"timespan,omitempty"`
	// ContentMaxLen is gbook.content_max_len; 0 means no service-level limit
	// (the counter falls back to defaultContentMaxLen).
	ContentMaxLen int `json:"content_max_len,omitempty"`
}

// Item is one row of the public guestbook list. It mirrors
// server/service/social/gbook.ListItem (复用现有 gbook 读模型) field for
// field. Content and Reply are the read-model values already restored one
// level (safe to render raw); UserName is the display name: for members
// (UserID > 0) the adapter-resolved plain-text name, for guests (UserID == 0)
// the stored already-escaped snapshot.
type Item struct {
	ID        int64  `json:"id"`
	RID       uint32 `json:"rid"`
	UserID    int64  `json:"user_id"`
	UserName  string `json:"user_name"`
	Content   string `json:"content"`
	Status    int8   `json:"status"`
	Reply     string `json:"reply"`
	RepliedAt string `json:"replied_at,omitempty"`
	CreatedAt string `json:"created_at"`
}

// Pagination is the page metadata (v11 pagination): page/per_page/total from
// gbook.ListPage plus total_pages (computed ceil(total/per_page), not part of
// the read model). kanju's gbook/index.twig only reads `pagination.total`
// (there is no server-side pager), but the other fields are carried for the
// wire contract.
type Pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// Page is the typed model for the kanju theme public guestbook first screen.
// Every field that reaches the browser is escaped contextually by html/template
// except Content/Reply/guest-name, which are already-escaped read-model values
// rendered raw (see the package escaping contract).
type Page struct {
	// SiteName is site.name, the <title> suffix (v11
	// `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the board heading/title source (v11
	// theme('gbook').title); empty falls back to defaultTitle ("留言本").
	Title string `json:"title,omitempty"`
	// Hint is the compose-card subtitle (v11 gbook_hint); empty falls back to
	// defaultHint.
	Hint string `json:"hint,omitempty"`
	// Keywords is the SEO meta keywords (v11 site_config().keywords).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 site_config().description).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical: /gbook or
	// /:lang/gbook with the rid/page query tail).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 $activeLang); empty means the
	// default language.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is lang.default, the <html lang> fallback.
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Config is the gbook scope the page renders (verify -> captcha block,
	// content_max_len -> counter, login -> data-need-login).
	Config Config `json:"config,omitempty"`
	// RID is the current board partition (v11 gbook_rid, default 0). It drives
	// the form data-rid attribute.
	RID int64 `json:"rid,omitempty"`

	// Items is the server-rendered message list (v11 items, ordered
	// created_at desc then id desc by the service).
	Items []Item `json:"items,omitempty"`
	// Pagination is the page metadata (v11 pagination). Only Total is rendered
	// (kanju has no server-side pager).
	Pagination Pagination `json:"pagination,omitempty"`

	// EmptyText overrides the empty-list placeholder; empty defaults to
	// defaultEmpty ("还没有人留言").
	EmptyText string `json:"empty_text,omitempty"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state (role=alert) instead of the form, the
	// message list and the meta line, so a failed gbook list query still
	// yields a readable first screen. The list query's 403/404 rejections
	// (gbook_disabled, etc.) are still answered by the resolver with the
	// corresponding HTTP status, not this field.
	Error string `json:"error,omitempty"`
}

// HasError reports whether the page must render the error state instead of the
// form, the message list and the meta line.
func (p Page) HasError() bool { return p.Error != "" }

// IsMember reports whether the row author is a logged-in member (v11
// `(item.user_id|default(0)) > 0`). Members' display names are plain text
// (auto-escaped); guests' names are the stored escaped snapshot (raw).
func (i Item) IsMember() bool { return i.UserID > 0 }

// HasReply reports whether an admin reply is present (v11 index.twig renders
// the reply block when item.reply is non-empty).
func (i Item) HasReply() bool { return i.Reply != "" }

// ContentHTML renders the already-restored content raw (v11 `item.content|raw`),
// avoiding html/template double-escaping. Safe because the read model's
// GbookText::restore never leaves a raw '<'.
func (i Item) ContentHTML() template.HTML { return template.HTML(i.Content) }

// ReplyHTML renders the already-restored admin reply raw (v11 `item.reply|raw`).
func (i Item) ReplyHTML() template.HTML { return template.HTML(i.Reply) }

// NameHTML renders a guest's stored already-escaped name raw (v11
// `item.user_name|raw` for guests). Members must use {{.UserName}} (auto-escaped)
// instead; the template switches on IsMember.
func (i Item) NameHTML() template.HTML { return template.HTML(i.UserName) }

// TitleOr returns the board heading/title, defaulting to defaultTitle (v11
// gbook_title "留言本").
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return defaultTitle
}

// HintOr returns the compose-card subtitle, defaulting to defaultHint (v11
// gbook_hint).
func (p Page) HintOr() string {
	if p.Hint != "" {
		return p.Hint
	}
	return defaultHint
}

// EmptyOr returns the empty-list placeholder, defaulting to defaultEmpty (v11
// gbook_empty "还没有人留言").
func (p Page) EmptyOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmpty
}

// DocumentTitle returns the document <title>: "{TitleOr} - {SiteName}" (v11
// `{% block title %}{{ _title }} - {{ site.name }}{% endblock %}`), and just
// the board title when there is no site name.
func (p Page) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// LangOr returns the <html lang>, falling back to DefaultLang and then zh-Hans.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return defaultLang
}

// MaxLen returns the textarea maxlength/counter value (v11 gbook_max_len):
// content_max_len when positive, otherwise defaultContentMaxLen.
func (p Page) MaxLen() int {
	if p.Config.ContentMaxLen > 0 {
		return p.Config.ContentMaxLen
	}
	return defaultContentMaxLen
}

// Total returns the message count shown in the meta line (v11
// `pagination.total|default(items|length)`): the pagination total when
// positive, otherwise the number of rendered items.
func (p Page) Total() int {
	if p.Pagination.Total > 0 {
		return p.Pagination.Total
	}
	return len(p.Items)
}

// ErrorTitleOr returns the controlled error-state heading ("加载失败").
func (p Page) ErrorTitleOr() string { return defaultErrorTitle }

// Render executes the kanju theme public guestbook template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
