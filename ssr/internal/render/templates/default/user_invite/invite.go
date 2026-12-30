// Package userinvite renders the default theme 邀请推广 page (`/user/invite`,
// v11 UserInvitePage::invite, theme/default/html/user/invite.twig) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/default/html/user/invite.twig): the first screen — the
// document title (邀请推广 - site.name), the 邀请码 + 推广链接(UID/邀请码), the
// 累计邀请人数, the invitee table (UID/账号/邀请人数/二级下线/注册时间, with the
// sub-invitee list as a no-JS <details>) and the pager — is fully server-rendered.
// The 复制链接/生成邀请码 buttons are JavaScript-driven (user-invite-api.js) and
// are rendered as inert data-invite-copy / id hooks.
//
// The member-page envelope deliberately carries no Canonical/Robots/alternates
// (v11 user/_user_layout.twig sets no page.canonical/page.alternates).
package userinvite

import (
	"embed"
	"html/template"
	"io"
	"net/url"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed invite.html
var inviteFS embed.FS

var inviteTmpl = template.Must(template.ParseFS(inviteFS, "invite.html"))

// defaultTitle is the v11 title_user_invite fallback (邀请推广).
const defaultTitle = "邀请推广"

// Page is the typed model for the default theme 邀请推广 first screen.
type Page struct {
	// SiteName is site.name, the document <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; empty falls back to
	// "邀请推广 - {SiteName}".
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation.
	Nav []page.Item `json:"nav,omitempty"`

	// InviteCode is the member's invite code (v11 summary.invite_code); empty
	// renders "—" and shows the 生成邀请码 hook.
	InviteCode string `json:"invite_code,omitempty"`
	// UserID is the member's own uid (v11 user_id), used in the UID 推广链接.
	UserID int64 `json:"user_id,omitempty"`
	// SiteURL is the site base URL (v11 site_url), prefixed to the UID link.
	SiteURL string `json:"site_url,omitempty"`

	// Total is the cumulative invitee count (v11 invitees.total).
	Total int `json:"total,omitempty"`
	// Items are the current page invitee rows (v11 invitees.items).
	Items []Invitee `json:"items,omitempty"`
	// Page is the current 1-based page (v11 invitees.page).
	Page int `json:"page,omitempty"`
	// PageCount is the total page count (v11 invitees.pagecount).
	PageCount int `json:"pagecount,omitempty"`

	// Error is the page-level error message (错误态).
	Error string `json:"error,omitempty"`
}

// Invitee is one 一级下线 row (v11 UserInviteService::invitePageList item).
type Invitee struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	InviteCount int    `json:"invite_count"`
	SubCount    int    `json:"sub_count"`
	// SubInvitees is the 二级下线 list.
	SubInvitees []SubInvitee `json:"sub_invitees,omitempty"`
	CreatedAt   string       `json:"created_at,omitempty"`
}

// SubInvitee is one 二级下线 entry.
type SubInvitee struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// InviteCodeOr returns the invite code, falling back to "—".
func (p Page) InviteCodeOr() string {
	if p.InviteCode == "" {
		return "—"
	}
	return p.InviteCode
}

// HasInviteCode reports whether an invite code is present.
func (p Page) HasInviteCode() bool { return p.InviteCode != "" }

// UIDLink returns the UID 推广链接 (v11 `site_url ~ '/user/reg?uid=' ~ user_id`).
func (p Page) UIDLink() string {
	return p.SiteURL + "/user/reg?uid=" + strconv.FormatInt(p.UserID, 10)
}

// CodeLink returns the 邀请码 推广链接 target (v11
// `/user/reg?invite_code={code|url_encode}`); empty when no code.
func (p Page) CodeLink() string {
	if p.InviteCode == "" {
		return ""
	}
	return "/user/reg?invite_code=" + url.QueryEscape(p.InviteCode)
}

// DocTitle returns the document <title>.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultTitle + " - " + p.SiteName
	}
	return defaultTitle
}

// LangOr returns the html lang, defaulting to zh-Hans.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// HasItems reports whether the invitee table renders.
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// HasPager reports whether the pager renders.
func (p Page) HasPager() bool { return p.PageCount > 1 }

// CurrentPage returns the 1-based current page, clamped to at least 1.
func (p Page) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// PagerURL builds the no-JS page link (/user/invite?page=N).
func (p Page) PagerURL(n int) string {
	return "/user/invite?page=" + strconv.Itoa(n)
}

// HasPrev / HasNext report pager edges.
func (p Page) HasPrev() bool { return p.CurrentPage() > 1 }
func (p Page) HasNext() bool { return p.CurrentPage() < p.PageCount }

// PrevPage / NextPage clamp the pager edges.
func (p Page) PrevPage() int {
	if p.CurrentPage() > 1 {
		return p.CurrentPage() - 1
	}
	return 1
}
func (p Page) NextPage() int {
	if p.CurrentPage() < p.PageCount {
		return p.CurrentPage() + 1
	}
	return p.PageCount
}

// Render executes the default theme 邀请推广 template into w.
func Render(w io.Writer, p Page) error {
	return inviteTmpl.Execute(w, p)
}
