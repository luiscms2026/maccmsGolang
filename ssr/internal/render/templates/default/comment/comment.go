// Package comment renders the default theme's standalone public comment page
// (`GET /comment?mid=&rid=[&page=]` and `GET /:lang/comment`, v11
// CommentPage::index) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/comment/index.twig + widget/comments.twig
// + widget/pagination.twig): the first screen — the document shell, SEO title
// (`texts.title - site.name`), canonical and hreflang alternates, the back
// link to the commented content, the server-rendered comment list (approved
// top-level comments with their 楼中楼 replies, v11 `ssr_items`), the empty
// placeholder and the pager — is fully server-rendered and readable without
// JavaScript. The post form and the up/down + reply interactions are
// progressive enhancement driven by public/theme/default/js/comments.js and
// are intentionally not scripted here so the first screen stays readable and
// navigable without JavaScript.
//
// Content escaping (avoid double-escaping): v11 stores comment content in a
// double-escaped form and, on read, restores one layer (GbookText::restore), so
// the read model returns text that is already HTML-entity-escaped and contains
// no raw `<` (see app/common/util/GbookText.php and CommentService.php). The
// template renders `{{ item.content|em_replace|raw }}`: it emits that
// already-escaped text verbatim so the browser shows the author's original
// text instead of the escaped entities. The Go renderer therefore marks
// content as template.HTML (via CommentItem.ContentHTML) rather than letting
// html/template re-escape it, which would double-escape (`&lt;` → `&amp;lt;`).
// The display name (user_name), by contrast, is plain text and is escaped once
// by html/template, matching v11's `{{ item.user_name }}`.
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
// glob includes templates/default/comment/*.
var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// Page is the typed model for the default theme standalone comment page first
// screen. Every field that reaches the browser is escaped contextually by
// html/template except CommentItem.Content, which is already entity-escaped and
// emitted verbatim (see the package comment).
type Page struct {
	// SiteName is site.name, used as the <title> suffix (v11
	// `texts.title - site.name`) and the title fallback.
	SiteName string `json:"site_name,omitempty"`
	// Title is texts.title (web.comment_page_title, e.g. "评论"): the page
	// heading and the <title> prefix (v11 CommentPage::index).
	Title string `json:"title,omitempty"`
	// BackText is texts.back (web.comment_page_back, e.g. "返回内容页"): the
	// label of the link back to the commented content (v11 CommentPage::index).
	BackText string `json:"back_text,omitempty"`
	// Lang is the active URL language (v11 ResolvesPageContext::resolveLang);
	// the URL prefix is the single authority, not Accept-Language or a cookie.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is lang.default; used as the <html lang> fallback.
	DefaultLang string `json:"default_lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical:
	// `/comment?mid=…&rid=…[&page=N]` with the active-language prefix when not
	// default).
	Canonical string `json:"canonical,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Mid is the commented content module id (v11 comment.mid).
	Mid int `json:"mid"`
	// Rid is the commented content id within the module (v11 comment.rid).
	Rid int `json:"rid"`
	// ContentURL is the link back to the commented content (v11
	// CommentPageService::contentUrl); the page 404s server-side when this
	// cannot be resolved, so it is always present on a rendered page.
	ContentURL string `json:"content_url,omitempty"`

	// Items is the server-rendered approved comment list: top-level comments,
	// each with its in-thread replies (v11 ssr_items). Empty renders the
	// "暂无留言" placeholder.
	Items []CommentItem `json:"items,omitempty"`

	// Pager is the page pagination (v11 pagination).
	Pager Pager `json:"pager,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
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
// `pagination`). The v11 comment page passes an empty `pages` window to
// widget/pagination.twig, so only the 首页/上一页/下一页/尾页 edges and the
// page tips are rendered — there is no numbered page window.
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

// DocTitle returns the document <title> (v11 `texts.title - site.name`),
// falling back to the title alone when the site name is empty and to the site
// name alone when the title is empty, so no dangling " - " is emitted.
func (p Page) DocTitle() string {
	if p.Title != "" {
		if p.SiteName != "" {
			return p.Title + " - " + p.SiteName
		}
		return p.Title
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
	return "zh-Hans"
}

// TitleOr returns the page heading text, defaulting to "评论" (the zh-Hans
// web.comment_page_title) when empty.
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return "评论"
}

// BackTextOr returns the back-link label, defaulting to "返回内容页" (the
// zh-Hans web.comment_page_back) when empty.
func (p Page) BackTextOr() string {
	if p.BackText != "" {
		return p.BackText
	}
	return "返回内容页"
}

// HasPages reports whether the pager must render (more than one page).
func (p Pager) HasPages() bool { return p.TotalPages > 1 }

// PrevPage returns the previous page number, clamped to 1.
func (p Pager) PrevPage() int {
	if p.Page > 1 {
		return p.Page - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages.
func (p Pager) NextPage() int {
	if p.Page < p.TotalPages {
		return p.Page + 1
	}
	return p.TotalPages
}

// PageURL returns the full URL for the given 1-based page number, appending
// "&page=N" to the base URL (v11 base_url ~ '&page=__PAGE__'). html/template
// escapes the ampersands when it emits the href attribute.
func (p Pager) PageURL(page int) string {
	return p.Base + "&page=" + strconv.Itoa(page)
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

// Render executes the default theme standalone comment page template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
