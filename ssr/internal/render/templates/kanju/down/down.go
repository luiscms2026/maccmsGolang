// Package down renders the kanju (看剧) theme "Down/downer" page
// (`/vod/downer/{id}/{sid}/{nid}`) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 (theme/kanju/html/vod/downer.twig +
// theme/kanju/html/vod/downer_pwd.twig + the shared `_generic/detail.twig` /
// `_generic/list.twig` shells): the first screen — document title and the
// video's cover/name/meta, the current episode's download address and the
// same-line episode navigation — is fully server-rendered. The v11 shell's
// htmx/theme/i18n scripts and the password-form submit handler are progressive
// enhancement and are intentionally absent here so the first screen stays
// readable without JavaScript. The `data-k-*` attributes and the password form
// action are inert markup hooks, not executable JavaScript.
//
// v11 correspondence and the one documented difference (差异单列):
//
//   - v11 `Down::downer()` (app/web/controller/Down.php:104) renders the
//     standalone downloader page: GATE_BLOCKED → 404, GATE_PASSWORD →
//     `vod/downer_pwd`, otherwise `vod/downer` with the same `downData()`
//     shape as `/down` (site/lang/page/vod/source/episode/prev/next/down_gate).
//   - v11 kanju `vod/downer.twig` / `vod/downer_pwd.twig` are stubs: they only
//     set `page_title` and extend the generic detail/list shell, so the
//     generic shell's item context (`_it = item|default(detail|…)`) stays
//     empty — the v11 rendered kanju downer page shows an empty detail shell
//     and does not surface `vod`/`source`/`episode`.
//   - This package maps the down data's `vod` into the generic detail item
//     context (cover/name/meta) and renders the downloader purpose — the
//     current episode address plus the same-line episode list — following the
//     v11 default theme `vod/downer.twig` semantics (current address + line
//     navigation). This is the explicit, documented difference from the kanju
//     stub, not a silent rewrite.
//
// Back-link adaptation (no-JS): v11 `_generic/detail.twig` defaults the back
// href to `javascript:history.back()` and `_generic/list.twig` to `/`. Both
// rely on client state or a bare root and are adapted here to the server-side
// `/vod` list address (the same adaptation the sibling kanju `live_detail`
// (`/live`) and `actor_detail` (`/actor`) slices make), so the first screen's
// back control never depends on JavaScript.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoints. It is not yet wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must either render
// through this package directly or the shared renderer must learn to dispatch
// by theme — that wiring is pending integration (待联调).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/kanju/down/*.html`，
//     因此本模板尚未进入受信模板集，render.Render 查不到它。
//  2. 前台内部页面 API 需在 kanju 主题 `/vod/downer/{id}/{sid}/{nid}` 命中
//     "miss" 时返回 `template: "downer.html"`（密码墙返回 `downer_pwd.html`，
//     与 render 的 ParseFS 基名一致）并携带本包 DownerPage / DownerPwdPage 的
//     wire 形状。
//  3. 线路 `show_name`（flag → 下载器字典名）与封面比例 style 需上游内部 API
//     预解析；本包已留 Source.ShowName 字段，缺省时回退显示 flag。
package down

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed downer.html downer_pwd.html
var downFS embed.FS

var (
	downerTmpl    = template.Must(template.ParseFS(downFS, "downer.html"))
	downerPwdTmpl = template.Must(template.ParseFS(downFS, "downer_pwd.html"))
)

// defaultPageTitle is the v11 `T.t('pt_vod_detail', lang)` label for zh-Hans
// (theme/kanju/html/vod/downer.twig). The page matrix currently only enables
// zh-Hans, so the fixed label is faithful; Lang is still carried on the model
// for the <html lang> attribute.
const defaultPageTitle = "视频详情"

// defaultPwdTitle is the v11 `T.t('pt_vod', lang)` label for zh-Hans
// (theme/kanju/html/vod/downer_pwd.twig).
const defaultPwdTitle = "视频"

// defaultEmptyText is the v11 `empty_text|default('暂无内容')` fallback.
const defaultEmptyText = "暂无内容"

// placeholderPoster is the server-rendered poster placeholder. v11 uses
// `asset('images/placeholder/poster-1.svg')`; the SSR process does not resolve
// theme asset packs, so it emits the stable static path.
const placeholderPoster = "/static/images/placeholder/poster-1.svg"

// defaultRobots is the standalone downloader page's robots directive. The v11
// default theme downer page is noindex,nofollow (it is an iframe target, not a
// crawlable content page); this is applied when Robots is empty.
const defaultRobots = "noindex,nofollow"

// DefaultBackHref is the no-JS adaptation of the v11 back control (the
// `_generic/detail.twig` `javascript:history.back()` default and the
// `_generic/list.twig` `/` root): the video list page. Both the ok state and
// the password wall share it so neither first screen depends on JavaScript.
const DefaultBackHref = "/vod"

// DownerPage is the typed model for the kanju Down/downer first screen (the
// `ok` gate state). Every field that reaches the browser is escaped
// contextually by html/template.
type DownerPage struct {
	// Title is the document <title>; when empty it falls back to
	// "{vod.name} - {episode.name} - {site_name}" (see DocTitle).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive; empty defaults to "noindex,nofollow".
	Robots string `json:"robots,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// SiteName is the site/brand name appended to the document <title>.
	SiteName string `json:"site_name,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Vod is the video being downloaded (v11 vod).
	Vod Vod `json:"vod"`
	// Source is the current download line (v11 source, matched by sid).
	Source Source `json:"source"`
	// Episode is the current episode (v11 episode, matched by nid).
	Episode Episode `json:"episode"`

	// EmptyText overrides the "暂无内容" empty placeholder for the download
	// address area.
	EmptyText string `json:"empty_text,omitempty"`
}

// DownerPwdPage is the typed model for the kanju Down/downer download-password
// wall (the GATE_PASSWORD state, v11 `vod/downer_pwd`).
type DownerPwdPage struct {
	// Title is the document <title>; when empty it falls back to
	// "系统提示 - {vod.name} - {site_name}".
	Title string `json:"title,omitempty"`
	// Description is the optional SEO meta description. v11's password gate
	// does not emit one, but the shared SEO shell (and the ok-state downer
	// page) does, so the field is carried for the internal page API to fill.
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive; empty defaults to "noindex,nofollow".
	Robots string `json:"robots,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// SiteName is the site name appended to the title.
	SiteName string `json:"site_name,omitempty"`

	// Vod is the video the password guards (v11 gate.vod).
	Vod Vod `json:"vod"`
	// Sid / Nid locate the requested episode (v11 sid/nid).
	Sid int `json:"sid,omitempty"`
	Nid int `json:"nid,omitempty"`

	// Password carries the get-password link and/or the plaintext hint
	// (v11 password.url / password.text).
	Password Password `json:"password"`
}

// Vod is the video content shown on the downloader page. It mirrors the
// present() fields the down page template consumes.
type Vod struct {
	ID      int64    `json:"id,omitempty"`
	Name    string   `json:"name,omitempty"`
	Pic     string   `json:"pic,omitempty"`
	Year    string   `json:"year,omitempty"`
	Area    string   `json:"area,omitempty"`
	Content string   `json:"content,omitempty"` // plain-text synopsis (tags already stripped)
	Remarks string   `json:"remarks,omitempty"`
	Tags    []string `json:"tags,omitempty"` // class split on comma, trimmed
}

// Source is one download line (v11 source). ShowName is the flag→downloader
// dictionary display name resolved upstream; when empty the template falls back
// to Flag.
type Source struct {
	SID      int       `json:"sid,omitempty"`
	Flag     string    `json:"flag,omitempty"`
	ShowName string    `json:"show_name,omitempty"`
	URLs     []Episode `json:"urls,omitempty"`
}

// Episode is one episode entry (v11 episode / source.urls row / prev / next).
// NID is the episode number; URL is the resolved download address.
type Episode struct {
	NID  int    `json:"nid,omitempty"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates row).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Password carries the v11 password gate's get-password link and plaintext
// hint. The controller blanks the plaintext hint when a link exists
// (`password.text` is only set when `password.url` is empty), but the template
// renders whichever field is present.
type Password struct {
	URL  string `json:"url,omitempty"`
	Text string `json:"text,omitempty"`
}

// Render executes the kanju Down/downer (ok state) template into w.
func Render(w io.Writer, p DownerPage) error {
	return downerTmpl.Execute(w, p)
}

// RenderPwd executes the kanju Down/downer password-wall template into w.
func RenderPwd(w io.Writer, p DownerPwdPage) error {
	return downerPwdTmpl.Execute(w, p)
}

// DocTitle returns the document title: the explicit Title, or
// "{name} - {episode} - {site}" when SiteName is present, else just the video
// name — the v11 downer `{% block title %}{{ vod.name }} - {{ episode.name }} -
// {{ site.name }}{% endblock %}` shape.
func (p DownerPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	var b strings.Builder
	b.WriteString(p.Vod.Name)
	if p.Episode.Name != "" {
		b.WriteString(" - ")
		b.WriteString(p.Episode.Name)
	}
	if p.SiteName != "" {
		b.WriteString(" - ")
		b.WriteString(p.SiteName)
	}
	return b.String()
}

// BarTitle returns the top-bar heading: defaultPageTitle, matching the kanju
// `downer.twig` page_title (the v11 shell bar shows "视频详情", not the vod
// name, because the stub never wires `vod` into `_it`).
func (p DownerPage) BarTitle() string {
	return defaultPageTitle
}

// BackHref returns the back-link target (/vod) — the no-JS adaptation of the
// v11 `javascript:history.back()` default (see DefaultBackHref).
func (p DownerPage) BackHref() string {
	return DefaultBackHref
}

// PicValue resolves the poster image (v11 falls back to the placeholder poster
// when pic is empty).
func (v Vod) PicValue() string {
	if v.Pic != "" {
		return v.Pic
	}
	return placeholderPoster
}

// MetaLine joins year/area (v11 `_meta = [year, area]|filter|join(' · ')`).
func (v Vod) MetaLine() string {
	var parts []string
	for _, s := range []string{v.Year, v.Area} {
		if s != "" && s != "0" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}

// ShowNameValue resolves the line display name (flag→dictionary name; fallback
// to the raw flag).
func (s Source) ShowNameValue() string {
	if s.ShowName != "" {
		return s.ShowName
	}
	return s.Flag
}

// EpisodeHref builds the same-line episode navigation link
// (`/vod/downer/{id}/{sid}/{nid}`, v11 downer.twig).
func (p DownerPage) EpisodeHref(e Episode) string {
	return fmt.Sprintf("/vod/downer/%d/%d/%d", p.Vod.ID, p.Source.SID, e.NID)
}

// EmptyValue resolves the download-address empty placeholder.
func (p DownerPage) EmptyValue() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyText
}

// RobotsValue returns the effective robots directive (default noindex,nofollow).
func (p DownerPage) RobotsValue() string {
	if p.Robots != "" {
		return p.Robots
	}
	return defaultRobots
}

// DocTitle returns the password-wall title: explicit Title, or
// "系统提示 - {name} - {site}" (v11 vod_pwd_gate title_notice shape).
func (p DownerPwdPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	var b strings.Builder
	b.WriteString("系统提示")
	if p.Vod.Name != "" {
		b.WriteString(" - ")
		b.WriteString(p.Vod.Name)
	}
	if p.SiteName != "" {
		b.WriteString(" - ")
		b.WriteString(p.SiteName)
	}
	return b.String()
}

// BarTitle returns the top-bar heading: defaultPwdTitle, matching the kanju
// `downer_pwd.twig` page_title (pt_vod).
func (p DownerPwdPage) BarTitle() string {
	return defaultPwdTitle
}

// BackHref returns the back-link target (/vod) — the no-JS adaptation of the
// v11 `_generic/list.twig` `/` root default (see DefaultBackHref).
func (p DownerPwdPage) BackHref() string {
	return DefaultBackHref
}

// RobotsValue returns the effective robots directive (default noindex,nofollow).
func (p DownerPwdPage) RobotsValue() string {
	if p.Robots != "" {
		return p.Robots
	}
	return defaultRobots
}

// PasswordAction returns the password submit endpoint (v11
// POST /api/vods/{id}/down-password). It is an inert form action; the SSR
// first screen does not submit it without JavaScript.
func (p DownerPwdPage) PasswordAction() string {
	return fmt.Sprintf("/api/vods/%d/down-password", p.Vod.ID)
}
