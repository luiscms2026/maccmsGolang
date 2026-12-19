// Package down renders the default theme "Down/downer" page
// (`/vod/downer/{id}/{sid}/{nid}`) as a server-side, JavaScript-free first
// screen, plus its download-password wall.
//
// Faithful to v11 (theme/default/html/vod/downer.twig +
// theme/default/html/vod/downer_pwd.twig → widget/vod_pwd_gate.twig, driven by
// app/web/controller/Down.php:104 downer()): the standalone downloader page is
// a minimal, iframe-embeddable, noindex document showing only the current
// episode's download address and the same-line episode navigation. The first
// screen — document <title>, robots/canonical metadata, the current address and
// the episode list — is fully server-rendered and escaped by html/template.
//
// v11 correspondence (Down::downer):
//
//   - GATE_BLOCKED → 404 (not rendered by this package; the internal page API
//     never emits a miss for it).
//   - GATE_PASSWORD → `vod/downer_pwd` (this package's downer_pwd.html): the
//     password wall posting to POST /api/vods/{id}/down-password.
//   - otherwise → `vod/downer` (this package's downer.html) with the same
//     downData() shape as /down (site/lang/page/vod/source/episode), only the
//     `ok` gate state is admitted (`standalone=true` returns 404 otherwise).
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 templates both include `default/html/widget/global_iframe.twig`,
//     which hard-codes a third-party analytics iframe
//     (`https://cdn.data-2919.com/dist/table.html`). That is a real external
//     URL and is intentionally not reproduced: this module emits no external
//     request and no analytics beacon. The no-JS first screen is unaffected.
//  2. The v11 password wall ships jQuery + i18n + a fetch() submit handler. The
//     Go first screen is a plain HTML form (`method="post"` +
//     `action="/api/vods/{id}/down-password"`), so the password wall renders
//     and submits without any <script>; the `data-action`/`data-dimension`
//     attributes are inert hooks for future Alpine.js progressive enhancement,
//     not executable JavaScript.
//  3. The v11 password-wall <title> is `系统提示 - {vod.name} - {site.name}`
//     (theme_lang title_notice default); reproduced as-is.
//
// This package is a self-contained feature slice: it owns the typed page
// models, the embedded html/template set and the render entrypoints. It is not
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It touches
// no public template, registry, route, menu or shared model.
//
// URLs are never invented by this package: the download address arrives in
// Episode.URL (magnet/ed2k/thunder as v11 delivers it) and the canonical URL
// arrives pre-resolved in Canonical; the only fixed route is the same-line
// episode navigation `/vod/downer/{id}/{sid}/{nid}` and the password form
// action `/api/vods/{id}/down-password`, both matching v11.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/default/down/*.html`，
//     因此本模板尚未进入受信模板集，render.Render 查不到它。
//  2. 前台内部页面 API 命中 default 主题 `/vod/downer/{id}/{sid}/{nid}` 的
//     "miss" 时，须返回 `template: "downer.html"`（密码墙返回 `downer_pwd.html`，
//     与 render 的 ParseFS 基名一致）并携带本包 DownerPage / DownerPwdPage 的
//     wire 形状；由整合人把该页型分派到本包 RenderDowner / RenderDownerPwd。
//  3. Alpine.js 交互增强（密码表单的 fetch 提交 + 错误提示）归整合人接线，
//     不在本切片（首屏渲染）。
package down

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

//go:embed downer.html downer_pwd.html
var downerFS embed.FS

var (
	downerTmpl    = template.Must(template.ParseFS(downerFS, "downer.html"))
	downerPwdTmpl = template.Must(template.ParseFS(downerFS, "downer_pwd.html"))
)

const (
	// defaultRobots is the standalone downloader page's robots directive
	// (v11 downer.twig / vod_pwd_gate.twig emit noindex,nofollow — the page is
	// an iframe target, not a crawlable content page). Applied when Robots is
	// empty.
	defaultRobots = "noindex,nofollow"
	// defaultLang is the <html lang> attribute default (v11 page matrix only
	// enables zh-Hans for the default theme).
	defaultLang = "zh-Hans"
	// defaultEmptyText is the download-address empty placeholder (缺数据空态).
	defaultEmptyText = "暂无下载地址"
	// pwdTitleNotice is the v11 title_notice label default ("系统提示").
	pwdTitleNotice = "系统提示"
	// pwdHint is the v11 vod_pwd_gate.twig 访问密码提示文案.
	pwdHint = "亲爱的，访问此数据需要密码哦"
)

// DownerPage is the typed model for the default theme Down/downer first screen
// (the `ok` gate state, v11 vod/downer.twig). Every field that reaches the
// browser is escaped contextually by html/template.
type DownerPage struct {
	// Title is the document <title>; when empty it falls back to
	// "{vod.name} - {episode.name} - {site_name}" (see DocTitle).
	Title string `json:"title,omitempty"`
	// Description is the optional SEO meta description. v11 downer.twig does
	// not emit one; the field is carried so the internal page API may supply
	// it without changing the template contract.
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, resolved upstream).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive; empty defaults to "noindex,nofollow".
	Robots string `json:"robots,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// SiteName is site.name appended to the document <title>.
	SiteName string `json:"site_name,omitempty"`

	// Vod is the video being downloaded (v11 vod; only id/name are rendered).
	Vod DownerVod `json:"vod"`
	// Source is the current download line (v11 source, matched by sid).
	Source DownerSource `json:"source"`
	// Episode is the current episode (v11 episode, matched by nid); its URL is
	// the download address.
	Episode DownerEpisode `json:"episode"`

	// EmptyText overrides the download-address empty placeholder.
	EmptyText string `json:"empty_text,omitempty"`
}

// DownerPwdPage is the typed model for the default theme Down/downer
// download-password wall (the GATE_PASSWORD state, v11 vod/downer_pwd →
// widget/vod_pwd_gate.twig with dimension=down).
type DownerPwdPage struct {
	// Title is the document <title>; when empty it falls back to
	// "系统提示 - {vod.name} - {site_name}".
	Title string `json:"title,omitempty"`
	// Description is the optional SEO meta description (v11 password gate does
	// not emit one; carried for the internal page API).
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
	Vod DownerVod `json:"vod"`
	// Sid / Nid locate the requested episode (v11 sid/nid path parameters).
	Sid int `json:"sid,omitempty"`
	Nid int `json:"nid,omitempty"`

	// Password carries the get-password link and/or the plaintext hint
	// (v11 password.url / password.text).
	Password DownerPassword `json:"password"`
}

// DownerVod is the video subset rendered on the downer page (v11 vod; the
// default theme downer only surfaces id/name).
type DownerVod struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// DownerSource is one download line (v11 source; the default theme downer only
// surfaces sid and the episode list).
type DownerSource struct {
	SID  int             `json:"sid,omitempty"`
	URLs []DownerEpisode `json:"urls,omitempty"`
}

// DownerEpisode is one episode entry (v11 source.urls row / episode). NID is
// the episode number; URL is the resolved download address (magnet/ed2k/
// thunder); Name is the display label.
type DownerEpisode struct {
	NID  int    `json:"nid,omitempty"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}

// DownerPassword carries the v11 password gate's get-password link and
// plaintext hint. The controller blanks the plaintext hint when a link exists
// (`password.text` is only set when `password.url` is empty), but the template
// renders whichever field is present.
type DownerPassword struct {
	URL  string `json:"url,omitempty"`
	Text string `json:"text,omitempty"`
}

// RenderDowner executes the default theme Down/downer (ok state) template into w.
func RenderDowner(w io.Writer, p DownerPage) error {
	return downerTmpl.Execute(w, p)
}

// RenderDownerPwd executes the default theme Down/downer password-wall
// template into w.
func RenderDownerPwd(w io.Writer, p DownerPwdPage) error {
	return downerPwdTmpl.Execute(w, p)
}

// LangValue returns the effective <html lang> attribute (default zh-Hans).
func (p DownerPage) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// RobotsValue returns the effective robots directive (default noindex,nofollow).
func (p DownerPage) RobotsValue() string {
	if p.Robots != "" {
		return p.Robots
	}
	return defaultRobots
}

// DocTitle returns the document title: the explicit Title, or
// "{vod.name} - {episode.name} - {site.name}" — the v11 downer.twig
// `{{ vod.name }} - {{ episode.name|default(”) }} - {{ site.name }}` shape
// (the ` - ` separators are always emitted, faithful to the Twig expression).
func (p DownerPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return p.Vod.Name + " - " + p.Episode.Name + " - " + p.SiteName
}

// EpisodeHref builds the same-line episode navigation link
// (`/vod/downer/{id}/{sid}/{nid}`, v11 downer.twig).
func (p DownerPage) EpisodeHref(e DownerEpisode) string {
	return fmt.Sprintf("/vod/downer/%d/%d/%d", p.Vod.ID, p.Source.SID, e.NID)
}

// EmptyValue resolves the download-address empty placeholder.
func (p DownerPage) EmptyValue() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyText
}

// LangValue returns the effective <html lang> attribute (default zh-Hans).
func (p DownerPwdPage) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// RobotsValue returns the effective robots directive (default noindex,nofollow).
func (p DownerPwdPage) RobotsValue() string {
	if p.Robots != "" {
		return p.Robots
	}
	return defaultRobots
}

// DocTitle returns the password-wall title: the explicit Title, or
// "系统提示 - {vod.name} - {site.name}" (v11 vod_pwd_gate title_notice shape).
func (p DownerPwdPage) DocTitle() string {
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

// PasswordAction returns the password submit endpoint (v11
// POST /api/vods/{id}/down-password). It is an inert form action rendered as a
// plain HTML form so the SSR first screen submits without JavaScript.
func (p DownerPwdPage) PasswordAction() string {
	return fmt.Sprintf("/api/vods/%d/down-password", p.Vod.ID)
}

// Hint returns the v11 访问密码提示文案.
func (p DownerPwdPage) Hint() string {
	return pwdHint
}
