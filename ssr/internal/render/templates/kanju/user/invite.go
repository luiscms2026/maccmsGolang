// Member "邀请好友" page (v11 GET /user/invite, UserInvitePage::invite,
// theme/kanju/html/user/invite.twig) rendered as a server-side, JavaScript-free
// first screen.
//
// Faithful to v11: the first screen is the back bar ("邀请好友"), the invite
// card (invite code + promote links), the stats section (累计邀请人数 + the
// first-level invitee list, or the empty state). The generate/copy/rewards
// interactions are progressive enhancement (data-k-*) and intentionally absent
// here.
package user

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed invite.html
var inviteFS embed.FS

var inviteTmpl = template.Must(template.ParseFS(inviteFS, "invite.html"))

const (
	// inviteTitle is T.t('inv_title', 'zh-Hans') ("邀请好友").
	inviteTitle = "邀请好友"
)

// InvitePage is the typed model for the "邀请好友" first screen.
type InvitePage struct {
	Envelope
	// InviteCode is the member's invite code; empty renders "—".
	InviteCode string `json:"invite_code,omitempty"`
	// UserID is the member id used in the UID promote link.
	UserID int64 `json:"user_id,omitempty"`
	// SiteURL is the site base URL used to build the promote links.
	SiteURL string `json:"site_url,omitempty"`
	// Total is the 累计邀请人数 (v11 _total).
	Total int `json:"total,omitempty"`
	// Invitees are the first-level invitees.
	Invitees []Invitee `json:"invitees,omitempty"`
}

// Invitee is one invitee entry (v11 invitees.items: id/nick_name/invite_count/
// sub_count/created_at).
type Invitee struct {
	ID          int64  `json:"id,omitempty"`
	NickName    string `json:"nick_name,omitempty"`
	InviteCount int    `json:"invite_count,omitempty"`
	SubCount    int    `json:"sub_count,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// TitleOr returns the page title, defaulting to "邀请好友".
func (p InvitePage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return inviteTitle
}

// CodeOr returns the invite code, "—" when empty.
func (p InvitePage) CodeOr() string {
	if p.InviteCode != "" {
		return p.InviteCode
	}
	return "—"
}

// UIDPath returns the UID promote link (v11 `_site_base ~ '/?uid=' ~ _uid`).
func (p InvitePage) UIDPath() string {
	base := trimSlash(p.SiteURL)
	return base + "/?uid=" + strconv.FormatInt(p.UserID, 10)
}

// CodePath returns the invite-code promote link, "" when no code.
func (p InvitePage) CodePath() string {
	if p.InviteCode == "" {
		return ""
	}
	return trimSlash(p.SiteURL) + "/?invite_code=" + p.InviteCode
}

// DisplayName returns the invitee display name (v11 nick_name or "会员").
func (it Invitee) DisplayName() string {
	if it.NickName != "" {
		return it.NickName
	}
	return "会员"
}

// RenderInvite executes the "邀请好友" template into w.
func RenderInvite(w io.Writer, p InvitePage) error {
	if p.Title == "" {
		p.Title = inviteTitle
	}
	return inviteTmpl.Execute(w, p)
}

func trimSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}
