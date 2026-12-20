// Package gbookindex renders the lulu (噜噜视频) theme public guestbook page
// (留言板, GET /gbook and GET /:lang/gbook, v11 Gbook::index,
// theme/lulu/html/gbook/index.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch
// any public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/gbook/index.twig (the `block fragment`
// content; the base.twig document shell is reduced to its SEO essentials and
// the FOUC/i18n-routing/htmx inline scripts are progressive enhancement,
// intentionally absent so the first screen stays readable and navigable
// without JavaScript): the back bar with the chevronL icon, the board title
// (theme('gbook').title ?: i18n gbook_title), the compose form (k-formcard,
// textarea with the content-max-len counter, the captcha block only when
// gbook.verify is on, the submit button), the message meta (list title +
// total count) and the message list (each row: author name, time, content,
// optional admin reply) plus the empty placeholder. The v11 gbook submit,
// word counter and captcha refresh are driven by forms.js and are progressive
// enhancement, so the first screen stays readable without them.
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
// integrator maps gbook.ListItem/ListPage straight into Item and Total. The
// lulu template shows only pagination.total (no pager), matching v11
// gbook/index.twig's `pagination.total|default(items|length)`.
package gbookindex

import (
	"embed"
	"html/template"
	"io"
)

//go:embed index.html
var indexFS embed.FS

// indexTmpl parses the embedded template; ParseFS names it by its base name
// ("index.html"), the name the shared renderer must dispatch to once the embed
// glob includes templates/lulu/html-gbook-index-twig/*.
var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// Defaults mirroring v11 (zh-Hans) i18n and template constants.
const (
	// DefaultLang is the <html lang> fallback (v11 site.default_lang project
	// default).
	DefaultLang = "zh-Hans"
	// DefaultGbookTitle is the board heading/title fallback (v11 i18n
	// gbook_title, theme('gbook').title is empty by default).
	DefaultGbookTitle = "留言本"
	// DefaultContentMaxLen is the textarea counter fallback (v11 index.twig:
	// a zero content_max_len means "unlimited server-side", the counter falls
	// back to 200).
	DefaultContentMaxLen = 200
	// DefaultBackHref is the header back-link target (v11 k-page__back
	// hardcodes "/").
	DefaultBackHref = "/"
)

// Alternate is one hreflang alternate link (v11 page.alternates, built by
// Gbook::index for each enabled language).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Config mirrors the `gbook` scope keys the lulu template renders (v11
// Gbook::index passes status/audit/login/verify/timespan/content_max_len; only
// login/verify/content_max_len reach the first screen). Status/Audit/Timespan
// are consumed by the service, not the template, so they are omitted here.
type Config struct {
	// Login is gbook.login (anonymous submitter rejected when true); rendered
	// as the form's data-need-login.
	Login bool `json:"login,omitempty"`
	// Verify is gbook.verify (render the captcha block when true).
	Verify bool `json:"verify,omitempty"`
	// ContentMaxLen is gbook.content_max_len; 0 means no service-level limit
	// (the counter falls back to DefaultContentMaxLen).
	ContentMaxLen int `json:"content_max_len,omitempty"`
}

// Item is one row of the public guestbook list. It mirrors
// server/service/social/gbook.ListItem field for field. Content and Reply are
// the read-model values already restored one level (safe to render raw);
// UserName is the display name: for members (UserID > 0) the adapter-resolved
// plain-text name, for guests (UserID == 0) the stored already-escaped
// snapshot.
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

// Page is the typed model for the lulu theme public guestbook first screen.
// Every field that reaches the browser is escaped contextually by html/template
// except Content/Reply/guest-name, which are already-escaped read-model values
// rendered raw (see the package escaping contract).
type Page struct {
	// SiteName is lulu_brand.name ?: site.name, the <title> suffix (v11
	// `_title - _doc_site`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; when empty the template falls
	// back to GbookTitleOr() + " - " + SiteName.
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig).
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

	// GbookTitle is the board heading/title source (v11 theme('gbook').title);
	// empty falls back to DefaultGbookTitle.
	GbookTitle string `json:"gbook_title,omitempty"`
	// Config is the gbook scope the page renders (verify -> captcha block,
	// login -> data-need-login, content_max_len -> counter).
	Config Config `json:"config,omitempty"`
	// RID is the current board partition (v11 gbook_rid, default 0). It drives
	// the form data-rid.
	RID int64 `json:"rid,omitempty"`

	// Items is the server-rendered message list (v11 items, ordered
	// created_at desc then id desc by the service).
	Items []Item `json:"items,omitempty"`
	// Total is pagination.total (v11 `pagination.total|default(items|length)`).
	Total int `json:"total,omitempty"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the compose form, the message
	// meta and the message list (v11 surfaces a failed gbook list query as an
	// HTTP error; this slice renders the failure in-band so the first screen
	// stays readable without JavaScript). The list query's 403/404 rejections
	// (gbook_disabled, etc.) are still answered by the resolver with the
	// corresponding HTTP status, not this field.
	Error string `json:"error,omitempty"`
}

// HasError reports whether the page must render the error state instead of the
// form, the message meta and the message list (v11 surfaces a failed gbook
// list query as an HTTP error; this slice renders it in-band, role=alert).
func (p Page) HasError() bool { return p.Error != "" }

// IsMember reports whether the row author is a logged-in member (v11
// `(item.user_id|default(0)) > 0`). Members' display names are plain text
// (auto-escaped); guests' names are the stored escaped snapshot (raw).
func (i Item) IsMember() bool { return i.UserID > 0 }

// HasReply reports whether an admin reply is present (v11 renders the reply
// block when item.reply is non-empty).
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

// LangOr returns the <html lang>, falling back to DefaultLang and then zh-Hans.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return DefaultLang
}

// GbookTitleOr returns the board heading/title, defaulting to DefaultGbookTitle.
func (p Page) GbookTitleOr() string {
	if p.GbookTitle != "" {
		return p.GbookTitle
	}
	return DefaultGbookTitle
}

// DocTitle returns the document <title>: the resolved Title, or
// "GbookTitleOr - SiteName" (v11 `_title - _doc_site`), or just the board
// title when there is no site name.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	gt := p.GbookTitleOr()
	if p.SiteName != "" {
		return gt + " - " + p.SiteName
	}
	return gt
}

// MaxLen returns the textarea counter value (v11 gbook_max_len): content_max_len
// when positive, otherwise DefaultContentMaxLen.
func (p Page) MaxLen() int {
	if p.Config.ContentMaxLen > 0 {
		return p.Config.ContentMaxLen
	}
	return DefaultContentMaxLen
}

// TotalOr returns the total message count (v11
// `pagination.total|default(items|length)`): Total when positive, otherwise the
// length of Items. Twig's `default` treats 0 as empty, so an unset total falls
// back to the item count; the integrator normally supplies ListPage.Total.
func (p Page) TotalOr() int {
	if p.Total > 0 {
		return p.Total
	}
	return len(p.Items)
}

// BackHref returns the header back-link target (v11 k-page__back hardcodes "/"),
// constant.
func (p Page) BackHref() string { return DefaultBackHref }

// Render executes the lulu theme public guestbook template into w. All
// defaults (language, board title, counter length, total count) are resolved by
// the helper methods, so the embedded template can read fields directly without
// mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
