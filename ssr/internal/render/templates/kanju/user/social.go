// Member "我的评论" / "我的留言" pages (v11 routes `/user/comment` and
// `/user/gbook`, UserSocialPage::comment/gbook → theme/kanju/html/user/
// comment.twig + gbook.twig) as server-side, JavaScript-free first screens.
//
// Faithful to v11: user/comment.twig and user/gbook.twig are three-line
// wrappers over _generic/member.twig that only set `page_title` (我的评论 /
// 我的留言). _generic/member.twig renders the member shell — the k-page bar
// with the title — and then the `items` grid, else the `body_html` panel, else
// the empty state. v11's UserSocialPage passes the list under the `comment` /
// `gbook` keys (not the `items`/`body_html` the member shell reads), so in v11
// these pages render the empty state ("这里会显示你的我的评论" / "这里会显示
// 你的我的留言"). This is reproduced verbatim — the member list wiring is a
// v11 gap, not something this slice invents.
//
// The pages are member-only (requireLogin() guards before render; a guest is
// redirected to /user/login), so they carry no SEO/canonical/alternates —
// matching the sibling user/index, user/login and user/info slices, which also
// render only the title + site name in <head>.
package user

import (
	"embed"
	"html/template"
	"io"
)

//go:embed social.html
var socialFS embed.FS

var socialTmpl = template.Must(template.ParseFS(socialFS, "social.html"))

const (
	// defaultCommentsTitle is T.t('pt_my_comments', 'zh-Hans') ("我的评论").
	defaultCommentsTitle = "我的评论"
	// defaultGbookTitle is T.t('pt_my_gbook', 'zh-Hans') ("我的留言").
	defaultGbookTitle = "我的留言"
)

// SocialPage is the typed model for the member "我的评论" / "我的留言" first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
type SocialPage struct {
	Envelope
	// EmptyText overrides the v11 member-shell empty placeholder; empty
	// derives "这里会显示你的{title}".
	EmptyText string `json:"empty_text,omitempty"`
}

// RenderMemberComments executes the member "我的评论" template into w.
func RenderMemberComments(w io.Writer, p SocialPage) error {
	if p.Title == "" {
		p.Title = defaultCommentsTitle
	}
	return socialTmpl.Execute(w, p)
}

// RenderMemberGbook executes the member "我的留言" template into w.
func RenderMemberGbook(w io.Writer, p SocialPage) error {
	if p.Title == "" {
		p.Title = defaultGbookTitle
	}
	return socialTmpl.Execute(w, p)
}

// EmptyTextOr returns the empty-state placeholder: the explicit EmptyText, else
// v11's "这里会显示你的{title}".
func (p SocialPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return "这里会显示你的" + p.TitleOr()
}

// TitleOr returns the resolved page title (set by the render entrypoint).
func (p SocialPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return defaultCommentsTitle
}
