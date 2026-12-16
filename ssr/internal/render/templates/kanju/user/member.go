// Package user renders the kanju theme member-center page shell as
// server-side, JavaScript-free first screens: /user/index (guest branch),
// /user/login and /user/info.
//
// Faithful to v11 (app/web/controller/UserInfo.php, UserAuthPage.php and the
// theme/kanju/html/user/* templates): member pages carry no page.canonical /
// alternates and are structurally excluded from the page cache, because
// MemberPageController and its subclasses never call PageCacheGate
// (08-member.md E section, G08). The login guard (302 /user/login for
// protected sub-pages) and route registration are out of scope here and left
// to the integrator — this package only provides the typed model and the
// render entrypoints.
//
// The package is self-contained (its own embed and Render functions), like
// lulu/home.go, because the shared render.Render embed glob does not recurse
// into templates/kanju/user/. The internal page API must either render through
// these entrypoints directly or the shared renderer must learn to dispatch by
// theme — that wiring is pending integration (待联调).
package user

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed *.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "*.html"))

// Envelope is the shared member-center page envelope. It deliberately has no
// Canonical/Robots/alternates fields: member pages do not join url_rule and
// are never written to the page cache (08-member.md E section, G08). Title
// mirrors page.Model.Title semantics (site-level SEO envelope); it is the page
// heading, rendered before the site name in <title>.
type Envelope struct {
	SiteName string `json:"site_name,omitempty"`
	Title    string `json:"title,omitempty"`
	Lang     string `json:"lang,omitempty"`
}

// User is the member profile summary shown on /user/index (account overview)
// and /user/info (editable profile). Field names mirror the v11 profile
// summary built in UserInfo::render() (id/name/nick_name/qq/email/phone/
// question + points/group_name/end_time).
type User struct {
	Name      string `json:"name,omitempty"`
	NickName  string `json:"nick_name,omitempty"`
	QQ        string `json:"qq,omitempty"`
	Email     string `json:"email,omitempty"`
	Phone     string `json:"phone,omitempty"`
	Question  string `json:"question,omitempty"`
	Points    int64  `json:"points,omitempty"`
	GroupID   uint16 `json:"group_id,omitempty"`
	GroupName string `json:"group_name,omitempty"`
	EndTime   string `json:"end_time,omitempty"`
}

// ExpireLabel reports the membership expiry shown in the account overview:
// free groups (id < 3) are permanent, paid groups show EndTime (or "—" when
// unset), matching info.twig's member_forever / end_time fallback.
func (u User) ExpireLabel() string {
	if u.GroupID < 3 {
		return "永久有效"
	}
	if u.EndTime == "" {
		return "—"
	}
	return u.EndTime
}

// IndexPage is /user/index. For a guest (User == nil) it renders the
// member-privilege rail (会员专享权益); for a signed-in member it renders the
// account overview stats. Benefits reuses the shared page.Item type — only
// Title is populated because the rail has no per-benefit URL.
type IndexPage struct {
	Envelope
	User     *User       `json:"user,omitempty"`
	Benefits []page.Item `json:"benefits,omitempty"`
	Plans    []Plan      `json:"plans,omitempty"`
}

// Plan is one membership plan card in the guest branch (v11 guest-vip-plan).
type Plan struct {
	Name string `json:"name"`
	Tag  string `json:"tag"`
	Hot  bool   `json:"hot,omitempty"`
}

// LoginPage is /user/login. OAuthProviders lists the configured third-party
// login entries in display order (v11 THEME_OAUTH_PROVIDERS: weixin first,
// then qq). OAuthError carries the localized failure message when a previous
// OAuth callback bounced back with ?oauth_error= (v11 issue #576).
type LoginPage struct {
	Envelope
	OAuthProviders []OAuthProvider `json:"oauth_providers,omitempty"`
	OAuthError     string          `json:"oauth_error,omitempty"`
	InviteCode     string          `json:"invite_code,omitempty"`
}

// OAuthProvider is one third-party login entry. Code is the provider slug used
// in the authorize URL (GET /api/oauth/{code}/authorize); Name is the display
// label.
type OAuthProvider struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// InfoPage is /user/info, the editable profile shown to a signed-in member.
// User is nil only for the empty-state render; the real page is guarded
// (302 /user/login) before this package is reached.
type InfoPage struct {
	Envelope
	User *User `json:"user,omitempty"`
}

// RenderIndex executes the /user/index template into w.
func RenderIndex(w io.Writer, p IndexPage) error {
	return templates.ExecuteTemplate(w, "index.html", p)
}

// RenderLogin executes the /user/login template into w.
func RenderLogin(w io.Writer, p LoginPage) error {
	return templates.ExecuteTemplate(w, "login.html", p)
}

// RenderInfo executes the /user/info template into w.
func RenderInfo(w io.Writer, p InfoPage) error {
	return templates.ExecuteTemplate(w, "info.html", p)
}
