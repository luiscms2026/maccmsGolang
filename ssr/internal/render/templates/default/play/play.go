// Package play renders the default theme's 播放页 (Play/show, `/play/{id}/
// {sid}/{nid}`) and 独立播放器页 (Play/player, `/vod/player/{id}/{sid}/{nid}`)
// as server-side, JavaScript-free first screens enhanced by Alpine.js.
//
// Faithful to v11 theme/default/html/vod/play.twig + vod/player.twig. The two
// pages share one typed model (v11 `Play::playData()` output, documented in
// docs/reference/domains/02-vod.md「播放页」/「独立播放器页与独立下载器页」), so
// this package owns a single PlayPage and two render entrypoints:
//
//   - Render renders play.twig's first screen: the document shell (title/
//     description/keywords/canonical/robots), the vod name/meta/剧情介绍, the
//     player area driven by play_gate, the prev/next navigation and the
//     server-rendered 线路 tabs + episode playlist. Line and episode links are
//     pre-resolved by the internal page API (the site's url_rule is owned by
//     the server's D05 UrlRuleService, never by this package); clicking them
//     works without JavaScript. Alpine.js only drives the 简介 expand/collapse
//     and the long-playlist expand/collapse, which have no server-rendered
//     equivalent — everything on the first screen is already in the HTML.
//
//   - RenderPlayer renders player.twig: the standalone, layout-free iframe
//     document (title, canonical, noindex/nofollow) that only carries the
//     player panel plus the试看 (trysee) overlay. It is meant to be embedded by
//     the play page's `embed` gate state and by external sites, so it must not
//     depend on the site chrome.
//
// play_gate (VodPublicService::playPageGate, issue #805) has exactly four
// states — ok / locked / embed / closed — and the template mirrors v11
// play.twig: `closed` renders the copyright notice, `embed` renders the
// standalone-player iframe, `ok` (and only `ok`, or the zero-value default)
// renders the player panel, and every other value — including a locked line
// and any unknown future state — falls through to the 购买/升级 guidance.
// The panel therefore never renders (and never leaks a play URL) for a state
// that is not explicitly playable; this is the deny-by-default behaviour the
// review locked in (r49-228).
//
// This package is a self-contained feature slice (待联调): it is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html only), so the internal page API must dispatch to
// Render / RenderPlayer by theme + page type — that wiring is pending
// integration and is not part of this slice.
//
// The directory is named "default/play" (mirroring theme id + page id), but
// "default" is a Go reserved keyword, so the package is named play (the lulu
// sibling uses package lulu; the default home uses defaulttheme).
package play

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed play.html player.html
var pageFS embed.FS

var playTmpl = template.Must(template.ParseFS(pageFS, "play.html"))
var playerTmpl = template.Must(template.ParseFS(pageFS, "player.html"))

// DefaultLang is the v11 lang.default factory value (zh-Hans first).
const DefaultLang = "zh-Hans"

// Gate state constants mirroring VodPublicService's play gate (docs/reference/domains/02-vod.md
// 「播放页」 issue #805): ok / locked / embed / closed.
const (
	GateOK     = "ok"
	GateLocked = "locked"
	GateEmbed  = "embed"
	GateClosed = "closed"
)

// PlayPage is the typed model for the default theme play page and standalone
// player page first screen. Every field that reaches the browser is escaped
// contextually by html/template. The internal page API is expected to populate
// Title/Description/Keywords/Canonical and every pre-resolved URL before
// returning this model; nothing here builds a route.
type PlayPage struct {
	// SiteName is the site.name used as the <title> fallback suffix.
	SiteName string `json:"site_name,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// Title is the resolved document <title> (seo_ai.title, else
	// vod.name + episode.name + play_name + " - " + site.name).
	Title string `json:"title,omitempty"`
	// PlayName is the SEO play_name suffix (v11 seos.play_name) appended to
	// the resolved title (e.g. "在线播放").
	PlayName string `json:"play_name,omitempty"`
	// Description is the SEO meta description (seo_ai.description, else
	// play_des + vod.content stripped and truncated to 150 runes). The API
	// resolves the fallback; this package renders whatever it is given.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (seo_ai.keywords, else play_key + ","
	// + vod.tags joined by ","). The API resolves the fallback.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the pre-resolved canonical URL (page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive; the standalone player page forces
	// "noindex,nofollow" regardless of this value.
	Robots string `json:"robots,omitempty"`

	// Vod is the film entity rendered on the play page.
	Vod Vod `json:"vod"`
	// Source is the current 线路 (the play_sources item matching the path
	// `sid`; empty line when `sid` is missing — issue #1089).
	Source Source `json:"source"`
	// Episode is the current 集 (the source.episodes item matching the path
	// `nid`; empty when `nid` is missing).
	Episode Episode `json:"episode"`
	// Prev is the previous episode in the current line ({nid, name}); nil when
	// the current episode is the first one.
	Prev *Episode `json:"prev,omitempty"`
	// Next is the next episode in the current line ({nid, name}); nil when the
	// current episode is the last one.
	Next *Episode `json:"next,omitempty"`

	// Gate is play_gate ({state, reason, code, points, trysee, player_url}).
	Gate Gate `json:"play_gate"`
	// PlayerJS is the player adapter path (/player/{flag}.js); empty when the
	// line was filtered out (issue #1089).
	PlayerJS string `json:"player_js,omitempty"`

	// Error is an optional whole-page error state (role=alert) that suppresses
	// the normal content. The shared SSR handler's own 4xx/5xx error page is
	// separate; this field is for a page the internal API resolves but cannot
	// render (for example a transient dependency failure on the play page).
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TitleOr returns the resolved document title, falling back to
// vod.name + episode.name + play_name + " - " + site.name (v11 play.twig
// title block), then to site.name alone.
func (p PlayPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	var sb strings.Builder
	sb.WriteString(p.Vod.Name)
	if p.Episode.Name != "" {
		sb.WriteString(p.Episode.Name)
	}
	if p.PlayName != "" {
		sb.WriteString(p.PlayName)
	}
	if p.SiteName != "" {
		if sb.Len() > 0 {
			sb.WriteString(" - ")
		}
		sb.WriteString(p.SiteName)
	}
	return sb.String()
}

// SocialTitleOr returns the social/OG/Twitter title (v11 play.twig
// social_meta: vod.name, plus " · episode.name" when the episode has a name).
// It returns "" when there is no vod name so the caller renders no og/twitter
// title tag at all.
func (p PlayPage) SocialTitleOr() string {
	if p.Vod.Name == "" {
		return ""
	}
	if p.Episode.Name == "" {
		return p.Vod.Name
	}
	return p.Vod.Name + " · " + p.Episode.Name
}

// PlayerTitleOr returns the standalone player page <title>
// (vod.name - episode.name - site.name), joining only the non-empty parts.
func (p PlayPage) PlayerTitleOr() string {
	var parts []string
	if p.Vod.Name != "" {
		parts = append(parts, p.Vod.Name)
	}
	if p.Episode.Name != "" {
		parts = append(parts, p.Episode.Name)
	}
	if p.SiteName != "" {
		parts = append(parts, p.SiteName)
	}
	return strings.Join(parts, " - ")
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p PlayPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// Vod is the film entity rendered on the play page (the detail-shape vod with
// the play-page extras). Only the fields play.twig actually renders are kept.
type Vod struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Pic   string  `json:"pic,omitempty"`
	Year  string  `json:"year,omitempty"`
	Area  string  `json:"area,omitempty"`
	Score float64 `json:"score,omitempty"`
	// Classes is the vod classification list (v11 vod.classes).
	Classes []string `json:"classes,omitempty"`
	// Director / Actor are the flattened 导演/主演 strings (v11
	// `vod.director` / `vod.actor`, back-filled from persons by the API).
	Director string `json:"director,omitempty"`
	Actor    string `json:"actor,omitempty"`
	// Content is the 剧情介绍 rich text; rendered as escaped plain text.
	Content string `json:"content,omitempty"`
	// TypeName is the resolved category display name (type.name/type_name).
	TypeName string `json:"type_name,omitempty"`
	// Trysee is vod.trysee_minutes (试看截断分钟数).
	Trysee int `json:"trysee_minutes,omitempty"`
	// PlayPoints is vod.purchase.play.points (按集/整片计价点数).
	PlayPoints int `json:"play_points,omitempty"`
	// Tags is vod.tags (the keywords fallback source, resolved by the API).
	Tags []string `json:"tags,omitempty"`

	// PlaySources is every 线路 (tab source) of the film; the active tab is
	// the one whose SID equals PlayPage.Source.SID.
	PlaySources []Source `json:"play_sources,omitempty"`
	// DownSources is the download 线路 list; non-empty renders the 下载 link.
	DownSources []DownSource `json:"down_sources,omitempty"`
}

// ClassesText joins the vod classes with spaces (v11 vod.classes|join(' ')).
func (v Vod) ClassesText() string { return strings.Join(v.Classes, " ") }

// Source is one play 线路 (line) with its episodes (v11
// PublicVodPlaySourceItem + the current-line extras server/tip).
type Source struct {
	SID      int    `json:"sid"`
	ShowName string `json:"show_name,omitempty"`
	// From is the player flag (v11 source.flag).
	From string `json:"from,omitempty"`
	// Server is the play server code (v11 source.server).
	Server string `json:"server,omitempty"`
	// Note is the line note (v11 source.note).
	Note string `json:"note,omitempty"`
	// Tip is the line tip text (v11 source.tip).
	Tip string `json:"tip,omitempty"`
	// Href is the API-resolved tab link (url_play(id, sid, first-or-current
	// nid)); rendered as the non-active 线路 tab href.
	Href string `json:"href,omitempty"`
	// Episodes is the line's episode list (v11 source.urls).
	Episodes []Episode `json:"episodes,omitempty"`
}

// ShowNameOr returns the display name, falling back to From (v11
// show_name|default(from)).
func (s Source) ShowNameOr() string {
	if s.ShowName != "" {
		return s.ShowName
	}
	return s.From
}

// TabHrefOr returns the tab href, defaulting to "#" so the no-JS tab link is
// always present and inert when the API did not pre-resolve a route.
func (s Source) TabHrefOr() string {
	if s.Href != "" {
		return s.Href
	}
	return "#"
}

// DownSource is one download 线路 (v11 PublicVodDownSourceItem).
type DownSource struct {
	SID      int    `json:"sid"`
	ShowName string `json:"show_name,omitempty"`
	From     string `json:"from,omitempty"`
	// Href is the API-resolved 下载页 link (url_down(id, sid, 1)); empty when
	// not pre-resolved.
	Href string `json:"href,omitempty"`
}

// HrefOr returns the download page href, defaulting to "#" when the API did
// not pre-resolve a route.
func (d DownSource) HrefOr() string {
	if d.Href != "" {
		return d.Href
	}
	return "#"
}

// Episode is one play episode (v11 source.urls[] item {nid, name, url}, with
// the per-episode pricing `locked` flag and the SSR pre-resolved page href).
type Episode struct {
	NID  int    `json:"nid"`
	Name string `json:"name,omitempty"`
	// URL is the media play address (v11 episode.url); it is player-only data,
	// never rendered as a first-screen link.
	URL string `json:"url,omitempty"`
	// Href is the API-resolved 播放页 link (url_play(id, sid, nid)); rendered
	// as the playlist / prev / next href. Empty falls back to "#".
	Href string `json:"href,omitempty"`
	// Locked marks a per-episode-priced episode that is not yet purchased
	// (v11 episode.locked, issue #10): the address is empty and the page still
	// renders for the purchase prompt.
	Locked bool `json:"locked,omitempty"`
}

// HrefOr returns the episode page href, defaulting to "#" so the no-JS link is
// always present and inert when the API did not pre-resolve a route.
func (e Episode) HrefOr() string {
	if e.Href != "" {
		return e.Href
	}
	return "#"
}

// Gate is play_gate ({state, reason, code, points, trysee, player_url}),
// mirroring VodPublicService's play page gate (issue #805).
type Gate struct {
	// State is ok / locked / embed / closed; empty renders as ok.
	State string `json:"state"`
	// Reason refines the state (group/points/mpt/copyright/detail_password/
	// play_password/trysee).
	Reason string `json:"reason,omitempty"`
	// Code mirrors v10 (会员组不放行 3001，积分未购 3003).
	Code int `json:"code,omitempty"`
	// Points is the unlock price for the `locked`/`points` state.
	Points int `json:"points,omitempty"`
	// Trysee is the试看分钟数 for the `trysee` reason.
	Trysee int `json:"trysee,omitempty"`
	// PlayerURL is the iframe target for the `embed` state (the standalone
	// player page address).
	PlayerURL string `json:"player_url,omitempty"`
}

// IsClosed reports the copyright-closed state ("应版权方要求…已关闭").
func (g Gate) IsClosed() bool { return g.State == GateClosed }

// IsEmbed reports the iframe state (password / copyright_status=4 / trysee).
func (g Gate) IsEmbed() bool { return g.State == GateEmbed }

// IsLocked reports the purchase/upgrade-guidance state.
func (g Gate) IsLocked() bool { return g.State == GateLocked }

// IsOK reports the playable state (only the explicit `ok` state, or the
// zero-value default). Every other value — including `locked` and any unknown
// future state — is not playable; the template treats not-ok as restricted
// (deny by default), matching v11 `_play_allowed = _gate.state == 'ok'`.
func (g Gate) IsOK() bool { return g.State == "" || g.State == GateOK }

// IsRestricted reports a non-playable, non-closed, non-embed gate — the branch
// that renders the 购买/升级 guidance. It is true for `locked` and for any
// unknown state, so the player panel is never rendered for an unexpected value.
func (g Gate) IsRestricted() bool { return !g.IsOK() && !g.IsClosed() && !g.IsEmbed() }

// Render executes the default theme 播放页 (play.html) into w.
func Render(w io.Writer, p PlayPage) error {
	return playTmpl.Execute(w, p)
}

// RenderPlayer executes the default theme 独立播放器页 (player.html) into w.
func RenderPlayer(w io.Writer, p PlayPage) error {
	return playerTmpl.Execute(w, p)
}
