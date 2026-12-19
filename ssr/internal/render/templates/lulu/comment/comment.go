// Package comment renders the lulu (噜噜视频) theme standalone public comment
// page (`GET /comment?mid=&rid=[&page=]` and `GET /:lang/comment`, v11
// CommentPage::index, theme/lulu/html/comment/index.twig) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch
// any public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/comment/index.twig + _generic/list.twig +
// layout/base.twig document-shell essentials. The v11 lulu comment template is
// a thin wrapper (`{% extends '_generic/list.twig' %}` with
// `page_title = T.t('pt_comment')`): it renders the list-page shell (back bar,
// "评论" title) and would feed the comment items through the content-card
// partial, which does not match the comment read-model shape. Because the
// first screen must carry the comment list itself (v11 CommentPage::index
// passes the approved comment `items` plus `mid`/`rid`/`content_url` and the
// pagination), this slice renders the comment list directly — top-level
// comments with their 楼中楼 replies — in the lulu page shell, instead of
// reproducing that broken content-card pass-through. This is the same decision
// as the default theme slice (templates/default/comment): the comment list is
// server-rendered; the post/up/down/reply interactions are progressive
// enhancement driven by the theme's public JS and are intentionally not
// scripted here so the first screen stays readable and navigable without
// JavaScript.
//
// Escaping contract (v11 GbookText): v11 stores comment content double-escaped
// and restores one layer on read (GbookText::restore), so the read model
// returns text that is already HTML-entity-escaped and contains no raw `<`.
// v11 renders `{{ item.content|em_replace|raw }}`: the already-escaped text is
// emitted verbatim so the browser shows the author's original text. The Go
// renderer therefore marks content as template.HTML (CommentItem.ContentHTML)
// rather than letting html/template re-escape it (which would double-escape).
// The display name (user_name) is plain text and is escaped once by
// html/template, matching v11's `{{ item.user_name }}`.
//
// Error state (v11 CommentPage::index): the page 404s when the mid/rid cannot
// resolve to a visible content page and 403s (comment_disabled) when the
// comment switch is off. Page.Err renders that controlled state instead of the
// list; the page API owns the HTTP status, this slice only renders the
// user-facing message.
//
// The comment read model this slice reuses is the D11 comment public DTO
// (server/service/social/comment.CommentItem and the API itemDTO): the wire
// field names (id/mid/rid/pid/user_id/user_name/content/up/down/reply_count/
// created_at/replies) and their semantics are mirrored 1:1 here. This
// standalone ssr module cannot import the server module, so CommentItem is
// declared locally with the same JSON shape.
package comment

import (
	"embed"
	"html/template"
	"io"
	"regexp"
	"strconv"
)

//go:embed index.html
var indexFS embed.FS

// indexTmpl parses the embedded template; ParseFS names it by its base name
// ("index.html"), the name the shared renderer must dispatch to once the embed
// glob includes templates/lulu/comment/*.
var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig and
// app/web/controller/CommentPage.php texts).
const (
	defaultLang     = "zh-Hans"
	defaultTitle    = "评论"    // v11 i18n pt_comment
	defaultBack     = "返回内容页" // v11 lang web.comment_page_back
	defaultEmpty    = "暂无留言"  // v11 comment empty placeholder (string_pinglun_zanwu)
	defaultBackHref = "/"     // v11 _generic/list.twig k-page__back target

	// Error-state defaults for the two v11 CommentPage::index failure modes.
	err404Title   = "内容不存在"
	err404Message = "该内容不存在或已下线，无法查看评论。"
	err403Title   = "评论已关闭"
	err403Message = "评论功能已关闭，暂不可评论。"
)

// Page is the typed model for the lulu theme standalone comment page first
// screen. Every field that reaches the browser is escaped contextually by
// html/template except CommentItem.Content, which is already entity-escaped and
// emitted verbatim (see the package comment).
type Page struct {
	// SiteName is site.name / lulu_brand.name, used as the <title> suffix
	// (v11 `page_title - _doc_site`).
	SiteName string `json:"site_name,omitempty"`
	// Title is texts.title (web.comment_page_title, e.g. "评论"): the page
	// heading and the <title> prefix (v11 CommentPage::index texts.title).
	Title string `json:"title,omitempty"`
	// BackText is texts.back (web.comment_page_back, e.g. "返回内容页"): the
	// label of the link back to the commented content (v11
	// CommentPage::index texts.back).
	BackText string `json:"back_text,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical:
	// `/comment?mid=…&rid=…[&page=N]` with the active-language prefix when
	// not default).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (v11 seos robots; the error state
	// renders noindex).
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 ResolvesPageContext::resolveLang);
	// the URL prefix is the single authority, not Accept-Language or a cookie.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is lang.default; used as the <html lang> fallback.
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Mid is the commented content module id (v11 comment.mid).
	Mid int `json:"mid"`
	// Rid is the commented content id within the module (v11 comment.rid).
	Rid int `json:"rid"`
	// ContentURL is the link back to the commented content (v11
	// CommentPageService::contentUrl); the page 404s server-side when this
	// cannot be resolved, so it is always present on a rendered list page.
	ContentURL string `json:"content_url,omitempty"`

	// Items is the server-rendered approved comment list: top-level comments,
	// each with its in-thread replies (v11 ssr_items). Empty renders the
	// "暂无留言" placeholder.
	Items []CommentItem `json:"items,omitempty"`

	// Pager is the page pagination (v11 pagination).
	Pager Pager `json:"pager,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无留言".
	EmptyText string `json:"empty_text,omitempty"`

	// Err is the controlled error state (v11 404 for an unresolvable mid/rid,
	// 403 for comment_disabled). When non-nil the renderer emits the error
	// block instead of the comment list.
	Err *Error `json:"err,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Error is the controlled error state of the comment page (v11
// CommentPage::index → HttpException(404) when the content cannot resolve, and
// ApiException(comment_disabled) → 403 when comments are switched off). The
// page API owns the HTTP status; this slice renders the user-facing message.
type Error struct {
	// Status is the HTTP status the page API must return (403 or 404).
	Status int `json:"status"`
	// Title is the error heading; empty falls back by status.
	Title string `json:"title,omitempty"`
	// Message is the error detail; empty falls back by status.
	Message string `json:"message,omitempty"`
}

// TitleOr returns the error heading, falling back to a status-derived zh-Hans
// default ("内容不存在" for 404, "评论已关闭" for 403).
func (e Error) TitleOr() string {
	if e.Title != "" {
		return e.Title
	}
	if e.Status == 403 {
		return err403Title
	}
	return err404Title
}

// MessageOr returns the error detail, falling back to a status-derived zh-Hans
// default.
func (e Error) MessageOr() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Status == 403 {
		return err403Message
	}
	return err404Message
}

// CommentItem mirrors the D11 comment public read model
// (server/service/social/comment.CommentItem and the API itemDTO) field for
// field: id/mid/rid/pid/user_id/user_name/content/up/down/reply_count/
// created_at/replies. Reply items never carry a Replies field (v11
// formatTopLevel). Content holds the v11 read form — already HTML-entity-escaped
// text with no raw `<` — and is emitted verbatim via ContentHTML.
type CommentItem struct {
	ID         int64         `json:"id"`
	Mid        int8          `json:"mid"`
	Rid        int32         `json:"rid"`
	PID        int64         `json:"pid"`
	UserID     int64         `json:"user_id"`
	UserName   string        `json:"user_name"`
	Content    string        `json:"content"`
	Up         int32         `json:"up"`
	Down       int32         `json:"down"`
	ReplyCount int32         `json:"reply_count"`
	CreatedAt  string        `json:"created_at"`
	Replies    []CommentItem `json:"replies,omitempty"`
}

// Pager is the standalone comment page pagination (v11 CommentPage::index
// `pagination`). Page links are built from Base (v11 base_url, e.g.
// `/comment?mid=…&rid=…`) plus "&page=N".
type Pager struct {
	// Page is the current page (1-based).
	Page int `json:"page"`
	// PerPage is the page size (v11 config.comment.pagesize, default 10).
	PerPage int `json:"per_page"`
	// Total is the total number of approved top-level comments.
	Total int `json:"total"`
	// TotalPages is ceil(total/per_page).
	TotalPages int `json:"total_pages"`
	// Base is the page base URL (v11 base_url): `[/lang]/comment?mid=…&rid=…`
	// without the page parameter. Page links are built as Base + "&page=N".
	Base string `json:"base,omitempty"`
}

// DocTitle returns the document <title> (v11 `page_title - site.name`),
// falling back to the title alone when the site name is empty and to the site
// name alone when the title is empty, so no dangling " - " is emitted.
func (p Page) DocTitle() string {
	t := p.TitleOr()
	if t != "" && p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	if t != "" {
		return t
	}
	return p.SiteName
}

// LangOr returns the <html lang>, falling back to the default language and then
// to zh-Hans (the project default).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return defaultLang
}

// TitleOr returns the page heading text, defaulting to "评论" (the zh-Hans
// web.comment_page_title / pt_comment) when empty.
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return defaultTitle
}

// BackTextOr returns the back-link label, defaulting to "返回内容页" (the
// zh-Hans web.comment_page_back) when empty.
func (p Page) BackTextOr() string {
	if p.BackText != "" {
		return p.BackText
	}
	return defaultBack
}

// EmptyTextOr returns the empty-state placeholder, defaulting to "暂无留言".
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmpty
}

// BackHref returns the header back-link target (v11 _generic/list.twig
// k-page__back hardcodes "/"), constant.
func (p Page) BackHref() string { return defaultBackHref }

// HasPages reports whether the pager must render (more than one page).
func (p Pager) HasPages() bool { return p.TotalPages > 1 }

// normalize clamps page and total to a valid [1,total] range (v11
// browse_pager.twig clamps the same way).
func (p Pager) normalize() Pager {
	total := p.TotalPages
	if total < 1 {
		total = 1
	}
	cur := p.Page
	if cur < 1 {
		cur = 1
	}
	if cur > total {
		cur = total
	}
	return Pager{Page: cur, PerPage: p.PerPage, Total: p.Total, TotalPages: total, Base: p.Base}
}

// CurPage returns the clamped current page.
func (p Pager) CurPage() int { return p.normalize().Page }

// TotalPage returns the clamped total page count.
func (p Pager) TotalPage() int { return p.normalize().TotalPages }

// HasPrev reports whether a previous-page link must render.
func (p Pager) HasPrev() bool { return p.normalize().Page > 1 }

// HasNext reports whether a next-page link must render.
func (p Pager) HasNext() bool { n := p.normalize(); return n.Page < n.TotalPages }

// PrevPage returns the previous page number, clamped to 1.
func (p Pager) PrevPage() int {
	n := p.normalize()
	if n.Page > 1 {
		return n.Page - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages.
func (p Pager) NextPage() int {
	n := p.normalize()
	if n.Page < n.TotalPages {
		return n.Page + 1
	}
	return n.TotalPages
}

// PageURL returns the full URL for the given 1-based page number, appending
// "&page=N" to the base URL (v11 base_url ~ '&page=__PAGE__'). html/template
// escapes the ampersands when it emits the href attribute.
func (p Pager) PageURL(page int) string {
	return p.Base + "&page=" + strconv.Itoa(page)
}

// PageLink is one numbered pager entry (the current page has Active set).
type PageLink struct {
	Num    int
	Href   string
	Active bool
}

// PageLinks returns the windowed page-number links (at most 5), faithful to
// lulu browse_pager.twig's non-template window (a window of up to 5 pages
// centered on the current page, clamped to [1,total]).
func (p Pager) PageLinks() []PageLink {
	n := p.normalize()
	if n.TotalPages <= 1 {
		return nil
	}
	from := n.Page - 2
	if from < 1 {
		from = 1
	}
	to := from + 4
	if to > n.TotalPages {
		to = n.TotalPages
	}
	from = to - 4
	if from < 1 {
		from = 1
	}
	out := make([]PageLink, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, PageLink{Num: i, Href: p.PageURL(i), Active: i == n.Page})
	}
	return out
}

// emojiRe matches the v11 `[em:N]` emoji shorthand, mirroring
// GbookText::emReplace()'s `/\[em:(\d{1,})?\]/` (the digit group is optional,
// so a bare `[em:]` yields a `.gif` src exactly like v11).
var emojiRe = regexp.MustCompile(`\[em:(\d*)\]`)

// emReplace mirrors v11 GbookText::emReplace(): `[em:N]` becomes
// `<img src="/static/images/face/N.gif" border=0/>`. It is applied to the
// already-escaped content before it is emitted verbatim.
func emReplace(s string) string {
	return emojiRe.ReplaceAllString(s, `<img src="/static/images/face/$1.gif" border=0/>`)
}

// ContentHTML returns the comment content as safe, already-escaped HTML for
// direct template output, applying the v11 `em_replace` emoji expansion. The
// content field carries v11's read-model form (HTML-entity-escaped text with no
// raw `<`), so emitting it verbatim — rather than letting html/template escape
// it again — avoids double-escaping and matches v11's
// `{{ item.content|em_replace|raw }}`.
func (c CommentItem) ContentHTML() template.HTML {
	return template.HTML(emReplace(c.Content))
}

// Render executes the lulu theme standalone comment page template into w.
// Defaults are applied to a local copy (language, title, back label, empty
// text and page bounds) so the embedded template can read fields directly
// without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.Title == "" {
		p.Title = defaultTitle
	}
	if p.BackText == "" {
		p.BackText = defaultBack
	}
	if p.EmptyText == "" {
		p.EmptyText = defaultEmpty
	}
	if p.Pager.Page < 1 {
		p.Pager.Page = 1
	}
	if p.Pager.TotalPages < 1 {
		p.Pager.TotalPages = 1
	}
	return indexTmpl.Execute(w, p)
}
