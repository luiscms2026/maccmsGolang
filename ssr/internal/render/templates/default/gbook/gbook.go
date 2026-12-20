// Package gbook renders the default theme public guestbook page
// (留言板, GET /gbook and GET /:lang/gbook, v11 Gbook::index,
// theme/default/html/gbook/index.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/gbook/index.twig + widget/gbook_item.twig
// + widget/gbook_paging.twig): the first screen — document shell, SEO metadata
// (keywords/description from the site config), <title> (gbook board title -
// site.name), canonical + hreflang alternates, the 提交留言 form (textarea,
// content-max-len counter, the captcha block only when gbook.verify is on) and
// the message list (each row: avatar, name, content, optional admin reply,
// time and the #id anchor the v11 reply-notification deep-links to) plus the
// server-side pager — is fully server-rendered and readable without
// JavaScript. When Page.Error is set the page renders a controlled error state
// (role=alert) instead of the form/list/pager, so a failed gbook list query
// still yields a readable first screen. The v11 gbook.js submit interaction,
// the word counter and the captcha refresh are progressive enhancement and are intentionally absent
// here so the first screen stays readable and navigable without JavaScript.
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
// ListItem/ListPage (S61107 复用现有 gbook 读模型): Item mirrors ListItem's
// field names and types (id/rid/user_id/user_name/content/status/reply/
// replied_at/created_at). Because the SSR module and the server module are
// separate Go modules, this package re-declares the model instead of importing
// it; the integrator maps gbook.ListItem/ListPage straight into Item and
// Pagination. TotalPages is not part of ListPage (v11 Gbook::index computes
// ceil(total/per_page)), so Pagination carries it as the render-half field.
package gbook

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

// ChannelBase is the default pager base URL for the public guestbook (v11
// gbook_paging `_base` when the active language is the default). The integrator
// sets Page.ChannelBase to "/:lang/gbook" for a language-prefixed page.
const ChannelBase = "/gbook"

// DefaultGbookTitle is the board heading/title source (v11
// theme('gbook').title ?: 我要留言).
const DefaultGbookTitle = "我要留言"

// DefaultContentMaxLen is the textarea counter fallback (v11 index.twig: a
// zero content_max_len means "unlimited server-side", the counter falls back
// to 200 like the v10 factory template).
const DefaultContentMaxLen = 200

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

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
	// (the counter falls back to DefaultContentMaxLen).
	ContentMaxLen int `json:"content_max_len,omitempty"`
}

// Item is one row of the public guestbook list. It mirrors
// server/service/social/gbook.ListItem (S61107 复用现有 gbook 读模型) field
// for field. Content and Reply are the read-model values already restored one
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
// the read model).
type Pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// Page is the typed model for the default theme public guestbook first screen.
// Every field that reaches the browser is escaped contextually by html/template
// except Content/Reply/guest-name, which are already-escaped read-model values
// rendered raw (see the package escaping contract).
type Page struct {
	// SiteName is site.name, the <title> suffix and header brand link text.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; when empty the template falls
	// back to GbookTitleOr() + " - " + SiteName.
	Title string `json:"title,omitempty"`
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

	// GbookTitle is the board heading/title source (v11 theme('gbook').title);
	// empty falls back to DefaultGbookTitle.
	GbookTitle string `json:"gbook_title,omitempty"`
	// Config is the gbook scope the page renders (verify -> captcha block,
	// content_max_len -> counter).
	Config Config `json:"config,omitempty"`
	// RID is the current board partition (v11 gbook_rid, default 0). It drives
	// the form data-rid and the pager rid query parameter.
	RID int64 `json:"rid,omitempty"`
	// ChannelBase is the pager base URL; empty defaults to "/gbook". The
	// integrator sets "/:lang/gbook" for language-prefixed pages.
	ChannelBase string `json:"channel_base,omitempty"`

	// Items is the server-rendered message list (v11 items, ordered
	// created_at desc then id desc by the service).
	Items []Item `json:"items,omitempty"`
	// Pagination is the page metadata (v11 pagination).
	Pagination Pagination `json:"pagination,omitempty"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the submit form, the message
	// list and the pager (v11 surfaces a failed gbook list query as an HTTP
	// error; this slice renders the failure in-band so the first screen stays
	// readable without JavaScript). The list query's 403/404 rejections
	// (gbook_disabled, etc.) are still answered by the resolver with the
	// corresponding HTTP status, not this field.
	Error string `json:"error,omitempty"`
}

// HasError reports whether the page must render the error state instead of the
// form, the message list and the pager (v11 surfaces a failed gbook list query
// as an HTTP error; this slice renders it in-band, role=alert).
func (p Page) HasError() bool { return p.Error != "" }

// IsMember reports whether the row author is a logged-in member (v11
// gbook_item `_uid > 0`). Members' display names are plain text (auto-escaped);
// guests' names are the stored escaped snapshot (raw).
func (i Item) IsMember() bool { return i.UserID > 0 }

// HasReply reports whether an admin reply is present (v11
// gbook_item renders the reply block when item.reply is non-empty).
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
	return "zh-Hans"
}

// GbookTitleOr returns the board heading/title, defaulting to DefaultGbookTitle.
func (p Page) GbookTitleOr() string {
	if p.GbookTitle != "" {
		return p.GbookTitle
	}
	return DefaultGbookTitle
}

// TitleOr returns the document <title>: the resolved Title, or
// "GbookTitleOr - SiteName" (v11 `_gbook_title - site.name`), or just the
// board title when there is no site name.
func (p Page) TitleOr() string {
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

// base returns the pager base URL, defaulting to ChannelBase ("/gbook").
func (p Page) base() string {
	if p.ChannelBase == "" {
		return ChannelBase
	}
	return p.ChannelBase
}

// pageURL builds the no-JS page URL for page n (v11 gbook_paging fallback
// href: base + "?" + [rid=N&] + "page=N").
func (p Page) pageURL(n int) string {
	base := p.base()
	if p.RID > 0 {
		return base + "?rid=" + strconv.FormatInt(p.RID, 10) + "&page=" + strconv.Itoa(n)
	}
	return base + "?page=" + strconv.Itoa(n)
}

// CurrentPage returns the 1-based current page, defaulting to 1.
func (p Page) CurrentPage() int {
	if p.Pagination.Page < 1 {
		return 1
	}
	return p.Pagination.Page
}

// TotalPages returns the total page count, defaulting to 1 so a pager never
// renders for a page with no pagination data (v11 gbook_paging _total).
func (p Page) TotalPages() int {
	if p.Pagination.TotalPages < 1 {
		return 1
	}
	return p.Pagination.TotalPages
}

// HasPager reports whether the pager must render (more than one page).
func (p Page) HasPager() bool { return p.TotalPages() > 1 }

// FirstURL is the link to page 1.
func (p Page) FirstURL() string { return p.pageURL(1) }

// LastURL is the link to the last page.
func (p Page) LastURL() string { return p.pageURL(p.TotalPages()) }

// PrevURL is the link to the previous page (clamped to 1).
func (p Page) PrevURL() string {
	cur := p.CurrentPage()
	if cur > 1 {
		return p.pageURL(cur - 1)
	}
	return p.pageURL(1)
}

// NextURL is the link to the next page (clamped to the last page).
func (p Page) NextURL() string {
	cur := p.CurrentPage()
	if cur < p.TotalPages() {
		return p.pageURL(cur + 1)
	}
	return p.pageURL(p.TotalPages())
}

// PageURL returns the no-JS page URL for page n.
func (p Page) PageURL(n int) string { return p.pageURL(n) }

// PageNumbers returns the window of page numbers shown by the pager, faithful
// to v11 gbook_paging (`_first = max(1, cur-2)`, `_last = min(total, cur+2)`).
// It is empty when there is nothing to page.
func (p Page) PageNumbers() []int {
	total := p.TotalPages()
	if total <= 1 {
		return nil
	}
	cur := p.CurrentPage()
	first := cur - 2
	if first < 1 {
		first = 1
	}
	last := cur + 2
	if last > total {
		last = total
	}
	nums := make([]int, 0, last-first+1)
	for n := first; n <= last; n++ {
		nums = append(nums, n)
	}
	return nums
}

// ShowLeadingEllipsis reports whether a leading "…" must be rendered before
// the page window (v11 `_cur > 3 and _first > 1`).
func (p Page) ShowLeadingEllipsis() bool {
	nums := p.PageNumbers()
	return len(nums) > 0 && nums[0] > 1
}

// ShowTrailingEllipsis reports whether a trailing "…" must be rendered after
// the page window (v11 `_last < _total`).
func (p Page) ShowTrailingEllipsis() bool {
	nums := p.PageNumbers()
	return len(nums) > 0 && nums[len(nums)-1] < p.TotalPages()
}

// Render executes the default theme public guestbook template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
