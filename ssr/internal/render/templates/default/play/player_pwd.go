package play

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

//go:embed player_pwd.html
var playerPwdFS embed.FS

var playerPwdTmpl = template.Must(template.ParseFS(playerPwdFS, "player_pwd.html"))

// pwdTitleNotice / pwdHint / defaultLang mirror the downer_pwd slice's constants
// (v11 vod_pwd_gate.twig 系统提示 + 访问密码提示).
const (
	pwdTitleNotice = "系统提示"
	pwdHint        = "亲爱的，访问此数据需要密码哦"
	defaultLang    = "zh-Hans"
)

// PlayerPwdPage is the typed model for the default theme 播放密码墙
// (`/vod/player/{id}/{sid}/{nid}` password state, v11 Play::player →
// vod/player_pwd.twig → widget/vod_pwd_gate.twig with dimension=play). Every
// field that reaches the browser is escaped contextually by html/template.
type PlayerPwdPage struct {
	// Title is the document <title>; empty falls back to
	// "系统提示 - {vod.name} - {site.name}".
	Title string `json:"title,omitempty"`
	// Description is the optional SEO meta description (v11 gate does not emit
	// one; carried for the internal page API).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive; empty defaults to "noindex,nofollow".
	Robots string `json:"robots,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// SiteName is site.name appended to the title.
	SiteName string `json:"site_name,omitempty"`

	// Vod is the video the password guards (v11 gate.vod).
	Vod PlayerPwdVod `json:"vod"`
	// Sid / Nid locate the requested episode (v11 sid/nid path parameters).
	Sid int `json:"sid,omitempty"`
	Nid int `json:"nid,omitempty"`

	// Dimension is the password verification type (v11 gate.dimension: view |
	// play); empty defaults to "play".
	Dimension string `json:"dimension,omitempty"`

	// Password carries the get-password link and/or the plaintext hint
	// (v11 password.url / password.text).
	Password PlayerPwdPassword `json:"password"`
}

// PlayerPwdVod is the video subset rendered on the password wall.
type PlayerPwdVod struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// PlayerPwdPassword carries the v11 password gate's get-password link and
// plaintext hint.
type PlayerPwdPassword struct {
	URL  string `json:"url,omitempty"`
	Text string `json:"text,omitempty"`
}

// LangValue returns the effective <html lang> attribute (default zh-Hans).
func (p PlayerPwdPage) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// RobotsValue returns the effective robots directive (default noindex,nofollow).
func (p PlayerPwdPage) RobotsValue() string {
	if p.Robots != "" {
		return p.Robots
	}
	return "noindex,nofollow"
}

// DimensionValue returns the verification type (default play).
func (p PlayerPwdPage) DimensionValue() string {
	if p.Dimension == "" {
		return "play"
	}
	return p.Dimension
}

// DocTitle returns the password-wall title: the explicit Title, or
// "系统提示 - {vod.name} - {site.name}".
func (p PlayerPwdPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	s := pwdTitleNotice
	if p.Vod.Name != "" {
		s += " - " + p.Vod.Name
	}
	if p.SiteName != "" {
		s += " - " + p.SiteName
	}
	return s
}

// PasswordAction returns the password submit endpoint (v11 vod_pwd_gate:
// view → /api/vods/{id}/password, play → /api/vods/{id}/play-password).
func (p PlayerPwdPage) PasswordAction() string {
	if p.DimensionValue() == "view" {
		return fmt.Sprintf("/api/vods/%d/password", p.Vod.ID)
	}
	return fmt.Sprintf("/api/vods/%d/play-password", p.Vod.ID)
}

// Hint returns the v11 访问密码提示文案.
func (p PlayerPwdPage) Hint() string { return pwdHint }

// RenderPlayerPwd executes the default theme 播放密码墙 template into w.
func RenderPlayerPwd(w io.Writer, p PlayerPwdPage) error {
	return playerPwdTmpl.Execute(w, p)
}
